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

func TestLibraryTagStageWritesTagOutput(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "github-output")
	t.Setenv("GITHUB_OUTPUT", outputPath)

	var stdout strings.Builder
	runner := release.New(
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		func(text string) { stdout.WriteString(text) },
	)

	cfg := releaseconfig.Config{
		Library: true,
		Tag:     "v0.5.1",
	}
	if err := runner.Run("tag", cfg); err != nil {
		t.Fatalf("runner.Run(tag) error = %v", err)
	}

	if stdout.String() != "v0.5.1\n" {
		t.Fatalf("stdout = %q, want v0.5.1\\n", stdout.String())
	}

	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read GITHUB_OUTPUT: %v", err)
	}

	got := string(content)
	if !strings.Contains(got, "tag=v0.5.1\n") {
		t.Fatalf("GITHUB_OUTPUT missing tag=v0.5.1:\n%s", got)
	}
}

func TestLibraryPublishStagePublishesTagOnlyRelease(t *testing.T) {
	const targetSHA = "0123456789abcdef0123456789abcdef01234567"

	cases := []struct {
		name       string
		prerelease bool
		wantArgs   []string
	}{
		{
			name:       "stable",
			prerelease: false,
			wantArgs: []string{
				"release",
				"create",
				"v0.5.1",
				"--target",
				targetSHA,
				"--title",
				"v0.5.1",
				"--generate-notes",
			},
		},
		{
			name:       "prerelease",
			prerelease: true,
			wantArgs: []string{
				"release",
				"create",
				"v0.5.1",
				"--target",
				targetSHA,
				"--title",
				"v0.5.1",
				"--generate-notes",
				"--prerelease",
			},
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				workDir := t.TempDir()
				t.Chdir(workDir)

				var gotCommand string
				var gotArgs []string
				runner := release.New(
					nil,
					nil,
					nil,
					nil,
					nil,
					func(name string, args []string, _ []string) error {
						gotCommand = name
						gotArgs = append([]string(nil), args...)

						return nil
					},
					func(string) {},
				)

				cfg := releaseconfig.Config{
					Library:    true,
					DistDir:    "dist",
					Tag:        "v0.5.1",
					TargetSHA:  targetSHA,
					Prerelease: testCase.prerelease,
				}
				if err := runner.Run("publish", cfg); err != nil {
					t.Fatalf("runner.Run(publish) error = %v", err)
				}

				if gotCommand != "gh" {
					t.Fatalf("command = %q, want gh", gotCommand)
				}

				if !slices.Equal(gotArgs, testCase.wantArgs) {
					t.Fatalf("gh args = %q, want %q", gotArgs, testCase.wantArgs)
				}

				if _, err := os.Stat(filepath.Join(workDir, "dist")); !os.IsNotExist(err) {
					t.Fatalf("dist dir stat error = %v, want missing dist dir", err)
				}
			},
		)
	}
}

func TestLibraryExecuteReleasePublishesTagOnlyWithoutCompiling(t *testing.T) {
	const targetSHA = "0123456789abcdef0123456789abcdef01234567"

	workDir := t.TempDir()
	t.Chdir(workDir)

	var commands []string
	var ghArgs []string
	runner := release.New(
		func(releaseconfig.Config) error {
			t.Fatal("checkReleaseCgoStub called in library mode")

			return nil
		},
		func(string, string) (string, error) {
			t.Fatal("provisionCgoDeps called in library mode")

			return "", nil
		},
		nil,
		func() (string, error) {
			t.Fatal("resolveQuill called in library mode")

			return "", nil
		},
		func(string, string, string) error {
			t.Fatal("signAndNotarizeDarwinBinary called in library mode")

			return nil
		},
		func(name string, args []string, _ []string) error {
			commands = append(commands, name)
			ghArgs = append([]string(nil), args...)

			return nil
		},
		func(string) {},
	)

	cfg := releaseconfig.Config{
		Library:   true,
		DistDir:   "dist",
		Tag:       "v0.5.1",
		TargetSHA: targetSHA,
	}
	if err := runner.Run("", cfg); err != nil {
		t.Fatalf("runner.Run() error = %v", err)
	}

	if !slices.Equal(commands, []string{"gh"}) {
		t.Fatalf("commands = %q, want [gh]", commands)
	}

	wantArgs := []string{
		"release",
		"create",
		"v0.5.1",
		"--target",
		targetSHA,
		"--title",
		"v0.5.1",
		"--generate-notes",
	}
	if !slices.Equal(ghArgs, wantArgs) {
		t.Fatalf("gh args = %q, want %q", ghArgs, wantArgs)
	}

	if _, err := os.Stat(filepath.Join(workDir, "dist")); !os.IsNotExist(err) {
		t.Fatalf("dist dir stat error = %v, want missing dist dir", err)
	}
}

func TestLibraryCompileAndPackageStagesAreNoOps(t *testing.T) {
	for _, stage := range []string{"compile", "package", "build"} {
		t.Run(
			stage,
			func(t *testing.T) {
				workDir := t.TempDir()
				t.Chdir(workDir)

				runner := release.New(
					func(releaseconfig.Config) error {
						t.Fatalf("checkReleaseCgoStub called during %s", stage)

						return nil
					},
					func(string, string) (string, error) {
						t.Fatalf("provisionCgoDeps called during %s", stage)

						return "", nil
					},
					nil,
					func() (string, error) {
						t.Fatalf("resolveQuill called during %s", stage)

						return "", nil
					},
					func(string, string, string) error {
						t.Fatalf("signAndNotarizeDarwinBinary called during %s", stage)

						return nil
					},
					func(name string, _ []string, _ []string) error {
						t.Fatalf("runProcess(%q) called during %s", name, stage)

						return nil
					},
					func(string) {},
				)

				cfg := releaseconfig.Config{
					Library:   true,
					DistDir:   "dist",
					Platforms: []string{"darwin/arm64", "linux/amd64"},
				}
				if err := runner.Run(stage, cfg); err != nil {
					t.Fatalf("runner.Run(%q) error = %v", stage, err)
				}

				if _, err := os.Stat(filepath.Join(workDir, "dist")); !os.IsNotExist(err) {
					t.Fatalf("dist dir stat error = %v, want missing dist dir", err)
				}
			},
		)
	}
}
