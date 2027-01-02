package release_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

type signedBinaryCall struct {
	bin          string
	identity     string
	entitlements string
}

func TestSignDarwinPassesResolvedSigningIdentityPerBinary(t *testing.T) {
	t.Setenv("QUILL_SIGN_P12", "base64-p12")

	var calls []signedBinaryCall
	runner := release.New(
		nil,
		nil,
		nil,
		func() (string, error) { return "/usr/local/bin/quill", nil },
		func(quill string, bin string, identity string, entitlements string) error {
			if quill != "/usr/local/bin/quill" {
				t.Fatalf("quill = %q, want /usr/local/bin/quill", quill)
			}

			calls = append(
				calls,
				signedBinaryCall{
					bin:          bin,
					identity:     identity,
					entitlements: entitlements,
				},
			)

			return nil
		},
		nil,
		func(string) {},
	)

	cfg := releaseconfig.Config{
		Binary:   "go-mk",
		BundleID: "io.goodkind.go-mk",
		Binaries: []releaseconfig.Binary{
			{Name: "go-mk", MainPkg: "./cmd/go-mk"},
			{Name: "go-mk-install", MainPkg: "./cmd/go-mk-install"},
		},
		Platforms:    []string{"darwin/arm64", "linux/amd64"},
		DistDir:      "dist",
		Entitlements: "entitlements.plist",
	}
	if err := runner.SignDarwin(cfg); err != nil {
		t.Fatalf("SignDarwin() error = %v", err)
	}

	want := []signedBinaryCall{
		{
			bin:          "dist/go-mk_darwin_arm64/go-mk",
			identity:     "io.goodkind.go-mk",
			entitlements: "entitlements.plist",
		},
		{
			bin:          "dist/go-mk-install_darwin_arm64/go-mk-install",
			identity:     "io.goodkind.go-mk-install",
			entitlements: "entitlements.plist",
		},
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("SignDarwin calls = %#v, want %#v", calls, want)
	}
}

func TestSignStageSignsWithoutArchivingAndPackageArchivesWithoutSigning(t *testing.T) {
	t.Setenv("QUILL_SIGN_P12", "base64-cert")

	workDir := t.TempDir()
	distDir := filepath.Join(workDir, "dist")
	binDir := filepath.Join(distDir, "tool_darwin_arm64")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("create binary dir: %v", err)
	}

	binPath := filepath.Join(binDir, "tool")
	if err := os.WriteFile(binPath, []byte("binary"), 0o755); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	signCalls := 0
	runner := release.New(
		nil,
		nil,
		nil,
		func() (string, error) { return "/usr/local/bin/quill", nil },
		func(string, string, string, string) error {
			signCalls++

			return nil
		},
		nil,
		func(string) {},
	)
	cfg := releaseconfig.Config{
		Binary:        "tool",
		Binaries:      []releaseconfig.Binary{{Name: "tool", MainPkg: "./cmd/tool"}},
		DistDir:       distDir,
		Platforms:     []string{"darwin/arm64"},
		ArchiveFormat: releaseconfig.ArchiveFormatTarGz,
	}

	if err := runner.Run("sign", cfg); err != nil {
		t.Fatalf("runner.Run(sign) error = %v", err)
	}

	if signCalls != 1 {
		t.Fatalf("sign stage calls = %d, want 1", signCalls)
	}

	archivePath := filepath.Join(distDir, "tool_darwin_arm64.tar.gz")
	if _, err := os.Stat(archivePath); err == nil {
		t.Fatalf("sign stage unexpectedly created archive %s", archivePath)
	}

	if err := runner.Run("package", cfg); err != nil {
		t.Fatalf("runner.Run(package) error = %v", err)
	}

	if signCalls != 1 {
		t.Fatalf("package stage unexpectedly called SignDarwin (total calls = %d)", signCalls)
	}

	if _, err := os.Stat(archivePath); err != nil {
		t.Fatalf("package stage did not create archive %s: %v", archivePath, err)
	}
}
