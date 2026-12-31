package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	gpgPrivateKeyEnv = "GPG_PRIVATE_KEY"
	gpgPassphraseEnv = "GPG_PASSPHRASE"
)

const (
	gpgFingerprintHexLen = 40
	gpgKeyIDHexLen       = 16
	gpgColonFprField     = 9
	gpgHomeMode          = 0o700
)

var (
	errGPGPrivateKeyMissing = errors.New(
		"release: GPG signing required but GPG_PRIVATE_KEY is unset",
	)
	errGPGFingerprintNotFound = errors.New(
		"release: no 40-character gpg fingerprint found after import",
	)
)

// GPGSignature stores the detached signature and public key metadata from GPG.
type GPGSignature struct {
	SignaturePath string
	KeyID         string
	Fingerprint   string
	ASCIIArmor    string
}

// SignChecksumsGPG creates a detached binary GPG signature for checksumsPath.
//
// Signing reads GPG_PRIVATE_KEY and optional GPG_PASSPHRASE from the env.
// When GPG_PRIVATE_KEY is empty and cfg.RequireGPGSign is false, it returns
// an empty GPGSignature and a nil error.
//
// A successful signature records the path of the new file.
//
//	sig, err := release.SignChecksumsGPG(ctx, cfg, "dist/checksums.txt")
//	if err == nil && sig.SignaturePath != "" {
//	    fmt.Println(sig.SignaturePath) // dist/checksums.txt.sig
//	}
func SignChecksumsGPG(
	ctx context.Context,
	cfg releaseconfig.Config,
	checksumsPath string,
) (GPGSignature, error) {
	var empty GPGSignature

	privateKey := strings.TrimSpace(os.Getenv(gpgPrivateKeyEnv))
	if privateKey == "" {
		if cfg.RequireGPGSign {
			return empty, errGPGPrivateKeyMissing
		}

		slog.Info("release skip gpg signing", slog.String("reason", "GPG_PRIVATE_KEY unset"))

		return empty, nil
	}

	passphrase := os.Getenv(gpgPassphraseEnv)

	return signFileWithArmoredKey(ctx, checksumsPath, privateKey, passphrase)
}

func signFileWithArmoredKey(
	ctx context.Context,
	targetPath string,
	privateKey string,
	passphrase string,
) (GPGSignature, error) {
	var empty GPGSignature

	gnupgHome, err := makeShortTempDir("go-mk-gpg-*")
	if err != nil {
		slog.Error("release create gpg home failed", slog.Any("error", err))

		return empty, fmt.Errorf("release: create gpg home: %w", err)
	}

	defer func() { _ = os.RemoveAll(gnupgHome) }()

	if err := os.Chmod(gnupgHome, gpgHomeMode); err != nil {
		slog.Error("release chmod gpg home failed", slog.Any("error", err))

		return empty, fmt.Errorf("release: chmod gpg home: %w", err)
	}

	gpgEnv := append(os.Environ(), "GNUPGHOME="+gnupgHome)
	if _, err := runGPG(ctx, gpgEnv, privateKey, "--batch", "--import"); err != nil {
		slog.Error("release import gpg key failed", slog.Any("error", err))

		return empty, fmt.Errorf("release: import gpg key: %w", err)
	}

	fingerprint, err := readPrimaryFingerprint(ctx, gpgEnv)
	if err != nil {
		return empty, err
	}

	publicArmor, err := runGPG(ctx, gpgEnv, "", "--batch", "--armor", "--export", fingerprint)
	if err != nil {
		slog.Error("release export gpg public key failed", slog.Any("error", err))

		return empty, fmt.Errorf("release: export gpg public key: %w", err)
	}

	sigPath := targetPath + ".sig"
	signArgs := []string{
		"--batch",
		"--yes",
		"--local-user",
		fingerprint,
		"--output",
		sigPath,
		"--detach-sign",
	}

	stdinPayload := ""
	if passphrase != "" {
		signArgs = append(signArgs, "--pinentry-mode", "loopback", "--passphrase-fd", "0")
		stdinPayload = passphrase + "\n"
	}

	signArgs = append(signArgs, targetPath)
	if _, err := runGPG(ctx, gpgEnv, stdinPayload, signArgs...); err != nil {
		slog.Error(
			"release gpg detach-sign failed",
			slog.String("target", filepath.Base(targetPath)),
			slog.Any("error", err),
		)

		return empty, fmt.Errorf("release: gpg detach-sign %s: %w", filepath.Base(targetPath), err)
	}

	keyID := fingerprint[len(fingerprint)-gpgKeyIDHexLen:]
	slog.Info(
		"release signed checksums",
		slog.String("path", sigPath),
		slog.String("key_id", keyID),
	)

	return GPGSignature{
		SignaturePath: sigPath,
		KeyID:         keyID,
		Fingerprint:   fingerprint,
		ASCIIArmor:    strings.TrimSpace(publicArmor),
	}, nil
}

func readPrimaryFingerprint(ctx context.Context, gpgEnv []string) (string, error) {
	colons, err := runGPG(ctx, gpgEnv, "", "--batch", "--with-colons", "--list-secret-keys")
	if err != nil {
		slog.Error("release list gpg secret keys failed", slog.Any("error", err))

		return "", fmt.Errorf("release: list gpg secret keys: %w", err)
	}

	for line := range strings.SplitSeq(colons, "\n") {
		if !strings.HasPrefix(line, "fpr:") {
			continue
		}

		fields := strings.Split(line, ":")
		if len(fields) <= gpgColonFprField {
			continue
		}

		candidate := strings.TrimSpace(fields[gpgColonFprField])
		if len(candidate) == gpgFingerprintHexLen {
			return candidate, nil
		}
	}

	return "", errGPGFingerprintNotFound
}

func runGPG(ctx context.Context, env []string, stdin string, args ...string) (string, error) {
	slog.Debug("release exec gpg", slog.Int("arg_count", len(args)))

	cmd := exec.CommandContext(ctx, "gpg", args...)
	cmd.Env = env

	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}

	var stdout bytes.Buffer

	var stderr bytes.Buffer

	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		slog.Error("release gpg command failed", slog.Any("error", err))

		return "", fmt.Errorf(
			"gpg %s: %w (%s)",
			strings.Join(args, " "),
			err,
			strings.TrimSpace(stderr.String()),
		)
	}

	return stdout.String(), nil
}

// makeShortTempDir creates a short temporary directory under /tmp when
// available so gpg-agent Unix domain sockets stay within macOS sun_path limits.
func makeShortTempDir(pattern string) (string, error) {
	base := ""
	if info, err := os.Stat("/tmp"); err == nil && info.IsDir() {
		base = "/tmp"
	}

	dir, err := os.MkdirTemp(base, pattern)
	if err != nil {
		slog.Error("release make temp dir failed", slog.Any("error", err))

		return "", fmt.Errorf("release: create temp dir: %w", err)
	}

	return dir, nil
}
