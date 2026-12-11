package selfupdate_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"goodkind.io/go-makefile/selfupdate"
)

func TestRunUpdateCommandCheckPrintsFacts(t *testing.T) {
	release := newWebRelease(t, webTestRollingTag, webTestStableTag, nil)
	options := webOptions(t, release, true)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := selfupdate.RunUpdateCommand(
		context.Background(),
		options,
		[]string{"--check"},
		&stdout,
		&stderr,
	)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, want 0, stderr %q", exitCode, stderr.String())
	}

	output := stdout.String()

	for _, want := range []string{
		"current: " + webTestOldVersion,
		"latest: " + webTestRollingTag,
		"available: true",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("stdout = %q, want substring %q", output, want)
		}
	}
}

func TestRunUpdateCommandDryRunPrintsApplyFacts(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := selfupdate.RunUpdateCommandWithApply(
		t.Context(),
		selfupdate.Options{},
		[]string{"--dry-run"},
		&stdout,
		&stderr,
		func(_ context.Context, options selfupdate.Options) (selfupdate.ApplyResult, error) {
			if !options.DryRun {
				t.Fatal("update command did not pass the dry-run flag to Apply")
			}

			check := selfupdate.CheckResult{
				CurrentVersion:  webTestOldVersion,
				LatestTag:       webTestRollingTag,
				UpdateAvailable: true,
			}

			return selfupdate.ApplyResult{
				CheckResult:        check,
				Applied:            false,
				DryRun:             options.DryRun,
				LaunchCheckSkipped: true,
			}, nil
		},
	)
	if exitCode != 0 {
		t.Fatalf("exitCode = %d, want 0, stderr %q", exitCode, stderr.String())
	}

	output := stdout.String()

	for _, want := range []string{
		"available: true",
		"applied: false",
		"dry_run: true",
		"launch_check: skipped",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("stdout = %q, want substring %q", output, want)
		}
	}
}

func TestRunUpdateCommandRejectsUnexpectedArgs(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	exitCode := selfupdate.RunUpdateCommand(
		context.Background(),
		selfupdate.Options{},
		[]string{"extra"},
		&stdout,
		&stderr,
	)
	if exitCode != 1 {
		t.Fatalf("exitCode = %d, want 1", exitCode)
	}

	if !strings.Contains(stderr.String(), "unexpected argument") {
		t.Fatalf("stderr = %q, want unexpected argument", stderr.String())
	}
}
