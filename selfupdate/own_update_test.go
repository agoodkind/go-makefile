package selfupdate

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// TestSchedulerStopsOnlyAfterItsOwnUpdate checks that a saved result from an earlier
// process does not stop the daemon.
func TestSchedulerStopsOnlyAfterItsOwnUpdate(t *testing.T) {
	const updateChecks = 3

	for name, example := range map[string]struct {
		enabled bool
		applied bool
		stops   int
	}{
		"updates off":     {false, false, 0},
		"already current": {true, false, 0},
		"new release":     {true, true, 1},
	} {
		statePath := filepath.Join(t.TempDir(), "update.json")

		var state State

		state.LastResult = "applied"
		if err := SaveState(statePath, state); err != nil {
			t.Fatal(err)
		}

		synctest.Test(
			t,
			func(t *testing.T) {
				var hooks SchedulerHooks

				stops := 0
				hooks.Enabled = func() bool { return example.enabled }
				hooks.Mode = func() string { return ModeApply }
				hooks.StopForRelaunch = func() { stops++ }
				hooks.Options = func() Options {
					var options Options

					options.StatePath = statePath
					options.Config.CurrentVersion = "v1"

					return options
				}
				apply := func(context.Context, Options) (ApplyResult, error) {
					var result ApplyResult

					result.Applied = example.applied

					return result, nil
				}

				ctx, cancel := context.WithTimeout(
					t.Context(),
					updateChecks*updateDisabledPollInterval+time.Second,
				)
				defer cancel()

				runSchedulerLoop(ctx, hooks, slog.New(slog.NewTextHandler(io.Discard, nil)), apply)

				if stops != example.stops {
					t.Errorf("%s: stops = %d, want %d", name, stops, example.stops)
				}
			},
		)
	}
}
