package release_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

// TestCompileRunsMakeTarget checks that a Make target builds a release binary,
// and that a target without an output stops the release.
func TestCompileRunsMakeTarget(t *testing.T) {
	t.Parallel()

	for name, writes := range map[string]bool{"with output": true, "without output": false} {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				dist := t.TempDir()
				output := filepath.Join(dist, "helper_darwin_arm64", "helper")

				var calls []string

				runner := release.New(
					func(releaseconfig.Config) error { return nil },
					func(string, string) (string, error) { return "", nil },
					func(string, string, string, string) []string {
						return []string{
							"CGO_ENABLED=1",
							"GOOS=darwin",
							"GOARCH=arm64",
							"CC=oa64-clang",
						}
					},
					nil,
					nil,
					func(program string, arguments []string, env []string) error {
						if program != "make" {
							return nil
						}

						calls = append(calls, strings.Join(slices.Concat(arguments, env), " "))
						if !writes {
							return nil
						}

						return os.WriteFile(output, []byte("program"), 0o600)
					},
					func(string) {},
				)

				err := runner.Run(
					"compile",
					releaseconfig.Config{
						Binary: "tool",
						Tag:    "v1",
						Binaries: []releaseconfig.Binary{
							{Name: "tool", MainPkg: "./cmd/tool"},
							{Name: "helper", MakeTarget: "build-helper"},
						},
						Platforms: []string{"darwin/arm64"},
						DistDir:   dist,
					},
				)
				if writes != (err == nil) {
					t.Errorf("error = %v, output written = %v", err, writes)
				}

				want := "build-helper GO_MK_TARGET_GOOS=darwin GO_MK_TARGET_GOARCH=arm64 " +
					"GO_MK_RELEASE_OUTPUT=" + output + " GO_MK_RELEASE_VERSION=v1 CC=oa64-clang"
				if !slices.Equal(calls, []string{want}) {
					t.Errorf("make calls = %q, want %q", calls, want)
				}
			},
		)
	}
}
