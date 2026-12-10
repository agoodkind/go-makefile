package release_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

func TestSignChecksumsGPGSkipsWhenUnset(t *testing.T) {
	t.Setenv("GPG_PRIVATE_KEY", "")
	t.Setenv("GPG_PASSPHRASE", "")

	sig, err := release.SignChecksumsGPG(
		context.Background(),
		releaseconfig.Config{RequireGPGSign: false},
		filepath.Join(t.TempDir(), "checksums.txt"),
	)
	if err != nil {
		t.Fatalf("SignChecksumsGPG() error = %v", err)
	}

	if sig.SignaturePath != "" || sig.KeyID != "" {
		t.Fatalf("SignChecksumsGPG() = %#v, want empty signature", sig)
	}
}

func TestSignChecksumsGPGRequiresKey(t *testing.T) {
	t.Setenv("GPG_PRIVATE_KEY", "")
	t.Setenv("GPG_PASSPHRASE", "")

	_, err := release.SignChecksumsGPG(
		context.Background(),
		releaseconfig.Config{RequireGPGSign: true},
		filepath.Join(t.TempDir(), "checksums.txt"),
	)
	if err == nil || !strings.Contains(err.Error(), "GPG_PRIVATE_KEY is unset") {
		t.Fatalf("SignChecksumsGPG() error = %v, want missing GPG_PRIVATE_KEY error", err)
	}
}

func TestSignChecksumsGPGRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("gpg"); err != nil {
		t.Skip("gpg not installed on PATH")
	}

	ctx := context.Background()
	genHome := shortTempDir(t)

	genEnv := append(os.Environ(), "GNUPGHOME="+genHome)
	batch := strings.Join(
		[]string{
			"%no-protection",
			"Key-Type: RSA",
			"Key-Length: 2048",
			"Name-Real: Release Test",
			"Name-Email: release-test@example.invalid",
			"Expire-Date: 0",
			"%commit",
			"",
		},
		"\n",
	)

	genCmd := exec.CommandContext(ctx, "gpg", "--batch", "--gen-key")
	genCmd.Env = genEnv
	genCmd.Stdin = strings.NewReader(batch)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("gpg --gen-key failed: %v (%s)", err, string(out))
	}

	exportCmd := exec.CommandContext(ctx, "gpg", "--batch", "--armor", "--export-secret-keys")
	exportCmd.Env = genEnv
	privateArmor, err := exportCmd.Output()
	if err != nil {
		t.Fatalf("gpg --export-secret-keys failed: %v", err)
	}

	t.Setenv("GPG_PRIVATE_KEY", string(privateArmor))
	t.Setenv("GPG_PASSPHRASE", "")

	checksumsPath := filepath.Join(t.TempDir(), "widget_0.1.0_SHA256SUMS")
	if err := os.WriteFile(
		checksumsPath,
		[]byte("deadbeef  widget_0.1.0_linux_amd64.zip\n"),
		0o644,
	); err != nil {
		t.Fatalf("write checksums: %v", err)
	}

	sig, err := release.SignChecksumsGPG(
		ctx,
		releaseconfig.Config{RequireGPGSign: true},
		checksumsPath,
	)
	if err != nil {
		t.Fatalf("SignChecksumsGPG() error = %v", err)
	}

	if sig.SignaturePath != checksumsPath+".sig" {
		t.Fatalf("SignaturePath = %q, want %q", sig.SignaturePath, checksumsPath+".sig")
	}

	if len(sig.KeyID) != 16 || len(sig.Fingerprint) != 40 {
		t.Fatalf("KeyID=%q Fingerprint=%q, want 16 and 40 hex chars", sig.KeyID, sig.Fingerprint)
	}

	if !strings.HasPrefix(sig.ASCIIArmor, "-----BEGIN PGP PUBLIC KEY BLOCK-----") {
		t.Fatalf("ASCIIArmor missing PGP header")
	}

	verifyHome := shortTempDir(t)

	verifyEnv := append(os.Environ(), "GNUPGHOME="+verifyHome)
	importCmd := exec.CommandContext(ctx, "gpg", "--batch", "--import")
	importCmd.Env = verifyEnv
	importCmd.Stdin = bytes.NewBufferString(sig.ASCIIArmor)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("import public key failed: %v (%s)", err, string(out))
	}

	verifyCmd := exec.CommandContext(
		ctx,
		"gpg",
		"--batch",
		"--verify",
		sig.SignaturePath,
		checksumsPath,
	)
	verifyCmd.Env = verifyEnv
	if out, err := verifyCmd.CombinedOutput(); err != nil {
		t.Fatalf("gpg --verify failed: %v (%s)", err, string(out))
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()

	base := ""
	if info, err := os.Stat("/tmp"); err == nil && info.IsDir() {
		base = "/tmp"
	}

	dir, err := os.MkdirTemp(base, "gpg-test-*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}

	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("chmod temp dir: %v", err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	return dir
}
