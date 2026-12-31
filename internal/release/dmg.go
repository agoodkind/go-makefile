package release

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	dmgLayoutEnv           = "RELEASE_DMG_LAYOUT"
	releasePlatformsEnv    = "RELEASE_PLATFORMS"
	notaryIssuerEnv        = "APPLE_NOTARY_ISSUER_ID"
	notaryKeyIDEnv         = "APPLE_NOTARY_KEY_ID"
	notaryKeyEnv           = "APPLE_NOTARY_KEY_BASE64"
	developerIDP12Env      = "APPLE_DEVELOPER_ID_P12_BASE64"
	developerIDPasswordEnv = "APPLE_DEVELOPER_ID_P12_PASSWORD"

	developerProfile = "apple_certificate_profile: developer-id-application"
	ticketSlot       = "- slot: Ticket (65538)"
)

var (
	entryName        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	errLayout        = errors.New("invalid disk image layout")
	errUnsigned      = errors.New("missing valid Developer ID Application signature")
	errMissingTicket = errors.New("missing notarization ticket")
	errMissingInput  = errors.New("missing disk image signing input")
	errNoDarwin      = errors.New("include a macOS target in " + releasePlatformsEnv)
)

type diskLayout struct {
	Name     string            `json:"name"`
	Binaries map[string]string `json:"binaries"`
	Links    map[string]string `json:"links"`
}

type diskSigner struct {
	certificatePath string
	passwordPath    string
	apiKeyPath      string
}

type diskTool func(context.Context, string, ...string) ([]byte, error)

// DiskImages creates one signed disk image for each macOS release platform.
//
// The release job downloads the archives before it invokes this command.
// The command verifies Apple's ticket before the job uploads any images.
//
// For example, packaging the tool for Apple silicon creates this file:
//
//	Output: dist/dmg/tool_darwin_arm64.dmg
func DiskImages(ctx context.Context, run diskTool) error {
	work, err := os.MkdirTemp("", "go-mk-dmg-*")
	if err != nil {
		slog.ErrorContext(ctx, "create disk image workspace", "err", err)
		return fmt.Errorf("create disk image workspace: %w", err)
	}
	defer os.RemoveAll(work)

	return buildImages(ctx, work, run)
}

func buildImages(ctx context.Context, work string, run diskTool) error {
	var layout diskLayout
	if err := json.Unmarshal([]byte(os.Getenv(dmgLayoutEnv)), &layout); err != nil {
		slog.ErrorContext(ctx, "decode disk image layout", "err", err)

		return fmt.Errorf("decode %s: %w", dmgLayoutEnv, err)
	}

	if err := layout.validate(); err != nil {
		return err
	}

	signer, err := loadDiskSigner(ctx, work, run)
	if err != nil {
		return err
	}

	if err := os.MkdirAll("dist", 0o755); err != nil {
		return fmt.Errorf("create release directory: %w", err)
	}

	if err := os.Mkdir("dist/dmg", 0o755); err != nil {
		return fmt.Errorf("create images directory: %w", err)
	}

	built := false

	for _, platform := range strings.Fields(os.Getenv(releasePlatformsEnv)) {
		arch, darwin := strings.CutPrefix(platform, "darwin/")
		if !darwin {
			continue
		}

		if !entryName.MatchString(arch) {
			return fmt.Errorf("%w: %s", errMalformedPlatform, platform)
		}

		name := layout.Name + "_darwin_" + arch
		folder := filepath.Join(work, name)
		if err := layout.stage(ctx, folder, arch, run); err != nil {
			return err
		}

		if err := signer.create(ctx, folder, run); err != nil {
			return err
		}

		built = true
	}

	if !built {
		return errNoDarwin
	}

	return nil
}

func (layout diskLayout) validate() error {
	if !entryName.MatchString(layout.Name) || len(layout.Binaries) == 0 {
		return errLayout
	}

	files := make(map[string]bool)

	for source, target := range layout.Binaries {
		if !entryName.MatchString(source) || !entryName.MatchString(target) || files[target] {
			slog.Error("invalid disk image binary", "source", source, "err", errLayout)

			return fmt.Errorf("%w: binary %q as %q", errLayout, source, target)
		}

		files[target] = true
	}

	for link, target := range layout.Links {
		if !entryName.MatchString(link) || files[link] || !files[target] {
			return fmt.Errorf("%w: link %q to %q", errLayout, link, target)
		}
	}

	return nil
}

func (layout diskLayout) stage(ctx context.Context, folder, arch string, run diskTool) error {
	if err := os.Mkdir(folder, 0o755); err != nil {
		slog.ErrorContext(ctx, "create disk image payload", "err", err)

		return fmt.Errorf("create payload: %w", err)
	}

	for source, target := range layout.Binaries {
		archive := filepath.Join("archives", source+"_darwin_"+arch+".tar.gz")
		binary := filepath.Join(folder, target)
		if err := extractBinary(archive, source, binary); err != nil {
			return fmt.Errorf("extract %s from %s: %w", source, archive, err)
		}

		if _, err := run(ctx, "rcodesign", "verify", binary); err != nil {
			return err
		}

		if err := verifySignature(ctx, run, binary); err != nil {
			return err
		}
	}

	for link, target := range layout.Links {
		if err := os.Symlink(target, filepath.Join(folder, link)); err != nil {
			return fmt.Errorf("link %s: %w", link, err)
		}
	}

	return nil
}

func extractBinary(archive, source, target string) error {
	file, err := os.Open(archive)
	if err != nil {
		slog.Error("open disk image input", "archive", archive, "err", err)

		return fmt.Errorf("open archive: %w", err)
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return os.ErrNotExist
		}

		if err != nil {
			return fmt.Errorf("read tar header: %w", err)
		}

		if header.Name != source {
			continue
		}

		if header.Typeflag != tar.TypeReg {
			return fmt.Errorf("%w: expected a regular file", errLayout)
		}

		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
		if err != nil {
			return fmt.Errorf("create executable: %w", err)
		}

		_, copyErr := io.CopyN(output, reader, header.Size)

		return errors.Join(copyErr, output.Close())
	}
}

func loadDiskSigner(ctx context.Context, work string, run diskTool) (diskSigner, error) {
	signer := diskSigner{
		certificatePath: filepath.Join(work, "certificate.p12"),
		passwordPath:    filepath.Join(work, "password"),
		apiKeyPath:      filepath.Join(work, "notary.json"),
	}
	privateKey := filepath.Join(work, "notary.p8")
	issuer := os.Getenv(notaryIssuerEnv)
	keyID := os.Getenv(notaryKeyIDEnv)
	password := os.Getenv(developerIDPasswordEnv)
	if issuer == "" || keyID == "" || password == "" {
		slog.ErrorContext(ctx, "check Apple signing inputs", "err", errMissingInput)

		return diskSigner{}, fmt.Errorf(
			"%w: set %s, %s and %s",
			errMissingInput,
			notaryIssuerEnv,
			notaryKeyIDEnv,
			developerIDPasswordEnv,
		)
	}

	if err := writeDecodedFile(developerIDP12Env, signer.certificatePath); err != nil {
		return diskSigner{}, err
	}

	if err := writeDecodedFile(notaryKeyEnv, privateKey); err != nil {
		return diskSigner{}, err
	}

	if err := os.WriteFile(signer.passwordPath, []byte(password), 0o600); err != nil {
		return diskSigner{}, fmt.Errorf("write certificate password: %w", err)
	}

	_, err := run(
		ctx,
		"rcodesign",
		"encode-app-store-connect-api-key",
		"--output-path",
		signer.apiKeyPath,
		issuer,
		keyID,
		privateKey,
	)

	return signer, err
}

func writeDecodedFile(variable, path string) error {
	data, err := base64.StdEncoding.DecodeString(os.Getenv(variable))
	if err != nil {
		slog.Error("decode Apple signing input", "variable", variable, "err", err)
		return fmt.Errorf("decode %s: %w", variable, err)
	}

	if len(data) == 0 {
		return fmt.Errorf("%w: set %s", errMissingInput, variable)
	}

	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", variable, err)
	}

	return nil
}

func (signer diskSigner) create(ctx context.Context, folder string, run diskTool) error {
	name := filepath.Base(folder)
	iso := folder + ".iso"
	image := filepath.Join("dist/dmg", name+".dmg")
	if _, err := run(
		ctx,
		"xorriso",
		"-as",
		"mkisofs",
		"-R",
		"-hfsplus",
		"-V",
		name,
		"-o",
		iso,
		folder,
	); err != nil {
		return err
	}

	if _, err := run(ctx, "dmg", "dmg", iso, image); err != nil {
		return err
	}

	if _, err := run(
		ctx,
		"rcodesign",
		"sign",
		"--binary-identifier",
		name,
		"--p12-file",
		signer.certificatePath,
		"--p12-password-file",
		signer.passwordPath,
		image,
	); err != nil {
		return err
	}

	if _, err := run(
		ctx,
		"rcodesign",
		"notary-submit",
		"--api-key-file",
		signer.apiKeyPath,
		"--staple",
		image,
	); err != nil {
		return err
	}

	return verifySignature(ctx, run, image)
}

// rcodesign verifies Mach-O files directly. Its signature report also
// exposes the certificate profile and the ticket slot in a signed DMG.
func verifySignature(ctx context.Context, run diskTool, path string) error {
	output, err := run(ctx, "rcodesign", "print-signature-info", path)
	if err != nil {
		return err
	}

	var developer, valid, ticket bool

	for line := range strings.Lines(string(output)) {
		switch strings.TrimSpace(line) {
		case developerProfile:
			developer = true
		case "signature_verifies: true":
			valid = true
		case "signature_verifies: false":
			return errUnsigned
		case ticketSlot:
			ticket = true
		}
	}

	if !developer || !valid {
		slog.ErrorContext(ctx, "verify Developer ID signature", "path", path, "err", errUnsigned)
		return fmt.Errorf("%w: %s", errUnsigned, path)
	}

	if filepath.Ext(path) == ".dmg" && !ticket {
		return fmt.Errorf("%w: %s", errMissingTicket, path)
	}

	return nil
}
