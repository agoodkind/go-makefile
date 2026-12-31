package lint_test

import (
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/lint"
)

func TestRunTestCombinesModuleAndCallerFlags(t *testing.T) {
	t.Setenv("GO_TEST_LDFLAGS", "-X main.version=1.0")
	t.Setenv("GO_TEST_FLAGS", "-timeout 20m")
	t.Setenv("GO_TEST_RUN_FLAGS", "-short -count=1 -run 'TestAlpha|TestBeta'")
	t.Setenv("GO_TEST_TARGETS", "./cmd/... ./pkg/...")

	var gotCommand string
	var gotArgs []string

	err := lint.RunTest(
		nil,
		func(command string, args []string) error {
			gotCommand = command
			gotArgs = slices.Clone(args)

			return nil
		},
	)
	if err != nil {
		t.Fatalf("RunTest failed: %v", err)
	}

	wantArgs := []string{
		"test",
		"-vet=off",
		"-ldflags",
		"-X main.version=1.0",
		"-timeout",
		"20m",
		"-short",
		"-count=1",
		"-run",
		"TestAlpha|TestBeta",
		"./cmd/...",
		"./pkg/...",
	}
	if gotCommand != "go" || !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("RunTest ran %s %q, want go %q", gotCommand, gotArgs, wantArgs)
	}
}

func TestRunTestRejectsInvalidQuoting(t *testing.T) {
	t.Setenv("GO_TEST_RUN_FLAGS", "-run 'unterminated")

	err := lint.RunTest(
		nil,
		func(string, []string) error {
			t.Fatal("RunTest should not execute go when flags fail to parse")

			return nil
		},
	)
	if err == nil || !strings.Contains(err.Error(), "GO_TEST_RUN_FLAGS") {
		t.Fatalf("RunTest error = %v, want GO_TEST_RUN_FLAGS parse failure", err)
	}
}
