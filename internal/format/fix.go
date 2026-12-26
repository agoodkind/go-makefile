package format

import (
	"os"
	"slices"
	"strings"

	"goodkind.io/go-makefile/internal/lint"
)

const defaultFixBranch = "main"

// Fix applies the automatic golangci-lint fixes to changed code.
//
// Changed code differs from the point where the branch left FIX_BASE, and it
// includes uncommitted edits. Findings in unchanged code stay in the baseline.
// Findings without an automatic fix do not fail the command, because the lint
// gates enforce them.
//
// Example result for a missing blank line before a return statement:
//
//	unchanged since origin/main: not fixed
//	added on the branch:         fixed
func Fix(prepare func() error, run func(string, []string) error) error {
	if err := prepare(); err != nil {
		return err
	}

	base := os.Getenv(lint.FixBaseEnv)
	if base == "" {
		branch := os.Getenv(lint.DefaultBranchEnv)
		if branch == "" {
			branch = defaultFixBranch
		}

		base = "origin/" + branch
	}

	binary := os.Getenv(lint.GolangciBinaryEnv)
	if binary == "" {
		binary = lint.DefaultGolangciBinary
	}

	targets := strings.Fields(os.Getenv(lint.GolangciTargetsEnv))
	if len(targets) == 0 {
		targets = []string{"./..."}
	}

	args := []string{"run", "--fix", "--issues-exit-code=0", "--new-from-merge-base=" + base}
	flags := strings.Fields(os.Getenv(lint.GolangciFlagsEnv))
	if err := run(binary, slices.Concat(args, flags, targets)); err != nil {
		return failure("apply lint fixes", err)
	}

	return nil
}
