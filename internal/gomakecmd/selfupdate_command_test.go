package gomakecmd_test

import (
	"context"
	"io"
	"testing"

	"github.com/spf13/cobra"
	"goodkind.io/go-makefile/internal/gomakecmd"
	"goodkind.io/go-makefile/selfupdate"
)

func TestSelfUpdateCommandRunsOneShotWithGoMkIdentity(t *testing.T) {
	var gotOptions selfupdate.Options
	var gotArgs []string
	runCommand := func(
		_ context.Context,
		options selfupdate.Options,
		args []string,
		_ io.Writer,
		_ io.Writer,
	) int {
		gotOptions = options
		gotArgs = append([]string{}, args...)

		return 0
	}

	root := &cobra.Command{Use: "go-mk"}
	gomakecmd.RegisterSelfUpdateForTest(root, runCommand, nil)
	root.SetArgs([]string{"selfupdate", "--check"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("ExecuteContext() error: %v", err)
	}

	if status := gomakecmd.SelfUpdateExitStatusForTest(); status != 0 {
		t.Fatalf("selfupdate exit status = %d, want 0", status)
	}

	if gotOptions.Config.Repo != "agoodkind/go-makefile" {
		t.Fatalf("Repo = %q", gotOptions.Config.Repo)
	}

	if gotOptions.Config.Binary != "go-mk" {
		t.Fatalf("Binary = %q", gotOptions.Config.Binary)
	}

	if gotOptions.Config.CurrentVersion == "" {
		t.Fatal("CurrentVersion is empty")
	}

	if gotOptions.Config.CurrentCommit == "" {
		t.Fatal("CurrentCommit is empty")
	}

	if gotOptions.Config.CurrentBuildHash == "" {
		t.Fatal("CurrentBuildHash is empty")
	}

	if len(gotArgs) != 1 || gotArgs[0] != "--check" {
		t.Fatalf("args = %#v, want --check", gotArgs)
	}
}

func TestSelfUpdateWatchRunsSchedulerInApplyMode(t *testing.T) {
	t.Setenv("GO_MK_SELFUPDATE_ENABLED", "")
	t.Setenv("GO_MK_SELFUPDATE_MODE", "")
	var gotHooks selfupdate.SchedulerHooks
	runScheduler := func(_ context.Context, hooks selfupdate.SchedulerHooks) {
		gotHooks = hooks
	}

	root := &cobra.Command{Use: "go-mk"}
	gomakecmd.RegisterSelfUpdateForTest(root, nil, runScheduler)
	root.SetArgs([]string{"selfupdate", "watch"})
	if err := root.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("ExecuteContext() error: %v", err)
	}

	if status := gomakecmd.SelfUpdateExitStatusForTest(); status != 0 {
		t.Fatalf("selfupdate watch exit status = %d, want 0", status)
	}

	if gotHooks.Enabled == nil || !gotHooks.Enabled() {
		t.Fatal("scheduler Enabled hook is missing or false")
	}

	if gotHooks.Mode == nil {
		t.Fatal("scheduler Mode hook is missing")
	}

	if gotHooks.Mode() != selfupdate.ModeApply {
		t.Fatalf("scheduler mode = %q, want apply", gotHooks.Mode())
	}

	if gotHooks.Options == nil {
		t.Fatal("scheduler Options hook is missing")
	}

	if gotHooks.Options().Config.Binary != "go-mk" {
		t.Fatalf("scheduler binary = %q", gotHooks.Options().Config.Binary)
	}
}

func TestSelfUpdateInstallServiceRendersLaunchdWatchService(t *testing.T) {
	var got selfupdate.LaunchdServiceOptions
	install := func(options selfupdate.LaunchdServiceOptions) error {
		got = options

		return nil
	}

	err := gomakecmd.InstallDarwinSelfUpdateServiceForTest(
		"/usr/local/bin/go-mk",
		"/tmp/io.goodkind.go-mk.selfupdate.plist",
		"/tmp/go-mk-selfupdate.log",
		[]string{"GO_MK_SELFUPDATE_MODE=check"},
		install,
	)
	if err != nil {
		t.Fatalf("runSelfUpdateInstallServiceCommand() error: %v", err)
	}

	if got.Label != "io.goodkind.go-mk.selfupdate" {
		t.Fatalf("Label = %q", got.Label)
	}

	if got.ProgramPath != "/usr/local/bin/go-mk" {
		t.Fatalf("ProgramPath = %q", got.ProgramPath)
	}

	if len(got.Arguments) != 2 || got.Arguments[0] != "selfupdate" || got.Arguments[1] != "watch" {
		t.Fatalf("Arguments = %#v", got.Arguments)
	}

	if len(got.Environment) != 1 || got.Environment[0].Name != "GO_MK_SELFUPDATE_MODE" ||
		got.Environment[0].Value != "check" {
		t.Fatalf("Environment = %#v", got.Environment)
	}

	if !got.RunAtLoad || !got.KeepAlive {
		t.Fatalf("RunAtLoad=%t KeepAlive=%t, want true/true", got.RunAtLoad, got.KeepAlive)
	}
}
