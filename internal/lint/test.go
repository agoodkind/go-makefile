package lint

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/google/shlex"
)

const (
	goTestTargetsEnv = "GO_TEST_TARGETS"
	goTestLDFlagsEnv = "GO_TEST_LDFLAGS"
)

const (
	goTestFlagsEnv    = "GO_TEST_FLAGS"
	goTestRunFlagsEnv = "GO_TEST_RUN_FLAGS"
)

// RunTest runs Go tests with module flags, caller run flags, and targets.
//
// The linker flags remain a single argument, including any spaces.
//
// For example, select a package with:
//
//	GO_TEST_FLAGS="-timeout 20m" GO_TEST_RUN_FLAGS="-short -count=1" GO_TEST_TARGETS=./pkg make test
func RunTest(
	expand func([]string) ([]string, error),
	run func(string, []string) error,
) error {
	targets := os.Getenv(goTestTargetsEnv)
	if targets == "" {
		targets = "./..."
	}

	moduleFlags, err := splitFlagWords(goTestFlagsEnv)
	if err != nil {
		return err
	}

	runFlags, err := splitFlagWords(goTestRunFlagsEnv)
	if err != nil {
		return err
	}

	legacyFlags, packageTargets := splitLeadingFlags(strings.Fields(targets))
	if expand != nil && len(packageTargets) > 0 {
		packageTargets, err = expand(packageTargets)
		if err != nil {
			return err
		}
	}

	args := append([]string{"test", "-vet=off"}, testLDFlags()...)
	args = append(args, moduleFlags...)
	args = append(args, runFlags...)
	args = append(args, legacyFlags...)
	args = append(args, packageTargets...)

	return run("go", args)
}

func splitLeadingFlags(words []string) ([]string, []string) {
	for index, word := range words {
		if !strings.HasPrefix(word, "-") {
			return words[:index], words[index:]
		}
	}

	return words, nil
}

func splitFlagWords(envKey string) ([]string, error) {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return nil, nil
	}

	words, err := shlex.Split(raw)
	if err != nil {
		slog.Error("parse flag list failed", slog.String("env", envKey), slog.Any("err", err))

		return nil, fmt.Errorf("parse %s: %w", envKey, err)
	}

	return words, nil
}

func testLDFlags() []string {
	value := strings.TrimSpace(os.Getenv(goTestLDFlagsEnv))
	if value == "" {
		return nil
	}

	return []string{"-ldflags", value}
}
