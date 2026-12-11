package gomakecmd_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/notice/history"
)

const (
	historyTestPreparation           = "preparation"
	historyTestCapture               = "capture"
	historyTestSourceAnalyzer        = "source analyzer"
	historyTestFindingsFilename      = "current-findings.txt"
	historyTestCurrentFinding        = "fixture.go:3:1: duplicate (dupl)\n"
	historyTestGolangciBinary        = "golangci-lint"
	historyTestStaticcheckBinary     = "staticcheck-extra"
	historyTestGolangciGate          = "golangci"
	historyTestPathEnv               = "PATH"
	historyTestMakefileEnv           = "GO_MK_NOTICE_MAKEFILE"
	historyTestRootEnv               = lint.ConsumerRootEnv
	historyTestStaticcheckBinEnv     = lint.StaticcheckBinaryEnv
	historyTestGolangciEnv           = lint.GolangciBinaryEnv
	historyTestStaticcheckInstallEnv = lint.StaticcheckInstallEnv
	historyTestStaticcheckRepoEnv    = lint.StaticcheckBuildRepoEnv
	historyTestAnalyzerSpec          = "example.com/analyzer/cmd/staticcheck-extra@v1.2.3"
)

func TestHistoryRestoresDirectoryAndEnvironmentAfterFailures(t *testing.T) {
	for _, scenario := range []string{
		historyTestPreparation,
		historyTestCapture,
		historyTestSourceAnalyzer,
	} {
		t.Run(
			scenario,
			func(t *testing.T) {
				consumer := historyFailureConsumer(t, scenario)
				writeConsumerFile(
					t,
					consumer,
					historyTestFindingsFilename,
					historyTestCurrentFinding,
				)

				aliases := t.TempDir()
				executable, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}

				for _, name := range []string{
					historyTestGolangciBinary,
					historyTestStaticcheckBinary,
				} {
					if err := os.Symlink(executable, filepath.Join(aliases, name)); err != nil {
						t.Fatal(err)
					}
				}

				t.Setenv(
					historyTestPathEnv,
					aliases+string(os.PathListSeparator)+os.Getenv(historyTestPathEnv),
				)
				t.Setenv(historyTestMakefileEnv, "")
				t.Setenv(historyTestRootEnv, consumer)
				t.Setenv(historyTestStaticcheckBinEnv, historyTestStaticcheckBinary)
				t.Setenv(historyTestGolangciEnv, historyTestGolangciBinary)
				t.Chdir(consumer)
				managedGolangci, err := lint.ManagedGolangciPath(t.Context())
				if err != nil {
					t.Fatal(err)
				}

				linkNoticeTestBinary(t, managedGolangci, executable)

				var managedStaticcheck string
				if scenario == historyTestSourceAnalyzer {
					t.Setenv(historyTestStaticcheckBinEnv, "")
					t.Setenv(historyTestStaticcheckInstallEnv, historyTestAnalyzerSpec)
					t.Setenv(historyTestStaticcheckRepoEnv, "")
					managedStaticcheck, err = lint.ManagedPackagePath(historyTestAnalyzerSpec)
					if err != nil {
						t.Fatal(err)
					}

					linkNoticeTestBinary(t, managedStaticcheck, executable)
				}

				workingDirectory, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}

				introduced, err := time.Parse(time.RFC3339, "2026-11-07T14:59:16-08:00")
				if err != nil {
					t.Fatal(err)
				}

				captureFailure := errors.New("analyzer failed in the historical checkout")
				capture := func(_, _ string) error {
					directory, err := os.Getwd()
					if err != nil {
						t.Fatal(err)
					}

					if directory == workingDirectory {
						t.Error("capture ran in the current checkout")
					}

					if got := os.Getenv(historyTestGolangciEnv); got != managedGolangci {
						t.Errorf(
							"historical golangci-lint = %q, want current consumer's executable %q",
							got,
							managedGolangci,
						)
					}

					if managedStaticcheck != "" &&
						os.Getenv(historyTestStaticcheckBinEnv) != managedStaticcheck {
						t.Errorf(
							"historical staticcheck-extra did not use the current consumer's executable %q",
							managedStaticcheck,
						)
					}

					return captureFailure
				}
				if scenario == historyTestSourceAnalyzer {
					err = history.RestrictUpgradeFindings(
						t.Context(),
						filepath.Join(consumer, historyTestFindingsFilename),
						historyTestStaticcheckBinary,
						"",
						historyGitOutput,
						capture,
						func() error { return nil },
					)
				} else {
					err = history.RestrictFindings(
						t.Context(),
						filepath.Join(consumer, historyTestFindingsFilename),
						introduced,
						historyTestGolangciGate,
						"",
						historyGitOutput,
						capture,
					)
				}

				if err == nil {
					t.Fatal("historical preparation/capture failure did not fail restriction")
				}

				if scenario == historyTestPreparation &&
					!strings.Contains(
						err.Error(),
						"prepare source before the notice effective date",
					) {
					t.Fatalf("preparation failure changed its stage: %v", err)
				}

				if scenario == historyTestCapture &&
					!errors.Is(err, captureFailure) {
					t.Fatalf("capture failure was not returned: %v", err)
				}

				if current, err := os.Getwd(); err != nil || current != workingDirectory {
					t.Fatalf("historical failure did not restore the current directory: %v", err)
				}

				current := readConsumerFile(t, consumer, historyTestFindingsFilename)
				if current != historyTestCurrentFinding {
					t.Fatalf("historical failure changed the current findings: %q", current)
				}

				expectedStaticcheck := historyTestStaticcheckBinary
				if managedStaticcheck != "" {
					expectedStaticcheck = ""
				}

				for name, expected := range map[string]string{
					historyTestRootEnv:           consumer,
					historyTestStaticcheckBinEnv: expectedStaticcheck,
					historyTestGolangciEnv:       historyTestGolangciBinary,
				} {
					if value, exists := os.LookupEnv(name); !exists || value != expected {
						t.Fatalf("historical failure did not restore %s", name)
					}
				}
			},
		)
	}
}

func linkNoticeTestBinary(t *testing.T, path string, executable string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(executable, path); err != nil {
		t.Fatal(err)
	}
}

func historyGitOutput(_ string, arguments ...string) (string, error) {
	command := exec.CommandContext(context.Background(), "git", arguments...)
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("query real historical Git source: %w", err)
	}

	return strings.TrimSpace(string(output)), nil
}
