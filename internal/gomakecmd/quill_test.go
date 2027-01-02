package gomakecmd_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestInstallQuillSkipsWhenSigningDisabled(t *testing.T) {
	t.Parallel()

	called := false
	err := gomk.TestInstallQuillIfNeeded(
		func(string) string { return "" },
		func(string) (string, error) { return t.TempDir(), nil },
		func(string, []string, []string) error {
			called = true

			return nil
		},
	)
	if err != nil {
		t.Fatalf("installQuillIfNeeded() error = %v", err)
	}

	if called {
		t.Fatal("installQuillIfNeeded() ran go install when signing was disabled")
	}
}

func TestInstallQuillSkipsWhenCachedBinaryExists(t *testing.T) {
	t.Parallel()

	gopath := t.TempDir()
	binDir := filepath.Join(gopath, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("create bin dir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(binDir, "quill"), []byte("cached"), 0o755); err != nil {
		t.Fatalf("write cached quill: %v", err)
	}

	called := false
	err := gomk.TestInstallQuillIfNeeded(
		func(key string) string {
			if key == "QUILL_SIGN_P12" {
				return "base64-cert"
			}

			return ""
		},
		func(string) (string, error) { return gopath, nil },
		func(string, []string, []string) error {
			called = true

			return nil
		},
	)
	if err != nil {
		t.Fatalf("installQuillIfNeeded() error = %v", err)
	}

	if called {
		t.Fatal("installQuillIfNeeded() ran go install despite cached quill binary")
	}
}

func TestInstallQuillInstallsPinnedVersionOnMiss(t *testing.T) {
	t.Parallel()

	gopath := t.TempDir()
	var gotCmd string
	var gotArgs []string
	err := gomk.TestInstallQuillIfNeeded(
		func(key string) string {
			switch key {
			case "REQUIRE_DARWIN_CODESIGN":
				return "true"
			case "QUILL_VERSION":
				return "v0.7.1"
			default:
				return ""
			}
		},
		func(string) (string, error) { return gopath, nil },
		func(cmd string, args []string, _ []string) error {
			gotCmd = cmd
			gotArgs = slices.Clone(args)

			return nil
		},
	)
	if err != nil {
		t.Fatalf("installQuillIfNeeded() error = %v", err)
	}

	wantArgs := []string{"install", "github.com/anchore/quill/cmd/quill@v0.7.1"}
	if gotCmd != "go" || !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("go install invocation = %q %v, want %q %v", gotCmd, gotArgs, "go", wantArgs)
	}
}

func TestRunReleaseVerifySkipsWhenBinariesUnset(t *testing.T) {
	t.Setenv("RELEASE_BINARIES", "")
	if status := gomk.TestRunReleaseVerify(); status != 0 {
		t.Fatalf("runReleaseVerify() = %d, want 0", status)
	}
}
