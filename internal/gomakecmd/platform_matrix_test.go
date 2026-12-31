package gomakecmd_test

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestReleaseMatrix(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name, platforms, directory, darwinRunner string
		want                                     []string
	}{
		{
			name:      "cross compilation",
			platforms: "linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 freebsd/amd64 freebsd/arm64",
			directory: "./tools/my_provider",
			want: []string{
				"linux/amd64 ubuntu-24.04 -tools-my-provider",
				"linux/arm64 ubuntu-24.04-arm -tools-my-provider",
				"darwin/amd64 ubuntu-24.04 -tools-my-provider o64-clang o64-clang++",
				"darwin/arm64 ubuntu-24.04 -tools-my-provider oa64-clang oa64-clang++",
				"freebsd/amd64 ubuntu-24.04 -tools-my-provider",
				"freebsd/arm64 ubuntu-24.04 -tools-my-provider",
			},
		},
		{
			name:         "native macOS",
			platforms:    "darwin/arm64",
			directory:    ".",
			darwinRunner: "macos-26",
			want:         []string{"darwin/arm64 macos-26"},
		},
		{name: "empty", directory: "."},
		{name: "unsupported", directory: ".", platforms: "linux/amd64 invalid"},
	} {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				cmd := exec.CommandContext(
					t.Context(),
					"jq",
					"-erf",
					"platforms.jq",
					"platforms.json",
				)
				cmd.Dir = filepath.Join(
					gomk.TestRepositoryRoot(t),
					".github",
					"actions",
					"release-matrix",
				)
				cmd.Env = []string{
					"PLATFORMS=" + test.platforms,
					"WORKING_DIRECTORY=" + test.directory,
					"DARWIN_RUNNER=" + test.darwinRunner,
				}
				raw, err := cmd.Output()
				if test.want == nil {
					if err == nil || len(raw) != 0 {
						t.Fatalf("expected rejection without partial output, got %q", raw)
					}

					return
				}
				if err != nil {
					t.Fatal(err)
				}

				var matrix struct {
					Include []map[string]string
				}
				payload, ok := strings.CutPrefix(string(raw), "matrix=")
				if !ok || json.Unmarshal(
					[]byte(payload),
					&matrix,
				) != nil || len(matrix.Include) != len(test.want) {
					t.Fatalf("invalid release matrix: %s", raw)
				}

				for i, row := range matrix.Include {
					fields := []string{
						row["goos"] + "/" + row["goarch"],
						row["runner"],
						row["module_suffix"],
						row["cc"],
						row["cxx"],
					}
					got := strings.TrimSpace(strings.Join(fields, " "))
					if got != test.want[i] || (row["container"] != "") != (row["cc"] != "") {
						t.Errorf("got %v, want %s", row, test.want[i])
					}
				}
			},
		)
	}
}
