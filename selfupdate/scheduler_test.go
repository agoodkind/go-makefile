package selfupdate_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"goodkind.io/go-makefile/selfupdate"
)

func TestRunSchedulerRecoversPanicPerIteration(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "update.json")
	synctest.Test(t, func(t *testing.T) { verifySchedulerRecovery(t, statePath) })
}

func verifySchedulerRecovery(t *testing.T, statePath string) {
	t.Helper()
	state := selfupdate.State{NextCheckAt: time.Now().Add(time.Nanosecond)}
	if err := selfupdate.SaveState(statePath, state); err != nil {
		t.Fatalf("SaveState() error: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	secondCall := make(chan struct{})
	var callCount atomic.Int32
	mode := func() string {
		if callCount.Add(1) == 1 {
			panic("scheduled check panic")
		}

		cancel()
		close(secondCall)

		return ""
	}

	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		selfupdate.RunScheduler(
			ctx,
			selfupdate.SchedulerHooks{
				Enabled: func() bool {
					return true
				},
				Mode: mode,
				Options: func() selfupdate.Options {
					return selfupdate.Options{StatePath: statePath}
				},
				Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			},
		)
	}()

	select {
	case <-secondCall:
	case <-schedulerDone:
		t.Fatalf(
			"RunScheduler exited after panic; update calls = %d, want second iteration",
			callCount.Load(),
		)
	case <-time.After(2 * time.Minute):
		t.Fatalf(
			"timed out waiting for second scheduler iteration; update calls = %d",
			callCount.Load(),
		)
	}

	select {
	case <-schedulerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("RunScheduler did not stop after context cancellation")
	}
}
