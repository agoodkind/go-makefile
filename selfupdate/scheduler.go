package selfupdate

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

const (
	// ModeCheck makes the scheduler record release availability only.
	ModeCheck = "check"
	// ModeApply makes the scheduler apply a release when one is available.
	ModeApply = "apply"

	updateDisabledPollInterval = time.Minute
	updateInitialDelay         = time.Minute
	updateJitterDivisor        = 10
)

// SchedulerHooks supplies hot-reloadable scheduler behavior.
type SchedulerHooks struct {
	Enabled         func() bool
	Mode            func() string
	Options         func() Options
	StopForRelaunch func()
	Log             *slog.Logger
}

// RunScheduler runs the daemon update loop.
//
// It uses the supplied hooks to check for and apply updates until the caller
// cancels ctx.
//
//	scheduled, cancel := context.WithCancel(ctx)
//	cancel()
//	RunScheduler(scheduled, hooks)
//	// Effect: the scheduler returns without checking a release.
func RunScheduler(ctx context.Context, hooks SchedulerHooks) {
	log := hooks.Log
	if log == nil {
		log = slog.Default()
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			log.ErrorContext(ctx, "update scheduler panic", "err", recovered)
		}
	}()
	runSchedulerLoop(ctx, hooks, log, Apply)
}

// applyUpdate installs an available release.
type applyUpdate func(context.Context, Options) (ApplyResult, error)

func runSchedulerLoop(
	ctx context.Context,
	hooks SchedulerHooks,
	log *slog.Logger,
	apply applyUpdate,
) {
	for {
		options := schedulerOptions(hooks)
		delay := nextUpdateDelay(schedulerEnabled(hooks), options)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()

			return
		case <-timer.C:
		}

		stop := func() bool {
			defer func() {
				if recovered := recover(); recovered != nil {
					log.ErrorContext(ctx, "scheduled update panic", "err", recovered)
				}
			}()

			applied, err := runScheduledUpdate(ctx, hooks, log, apply)
			if err != nil {
				log.WarnContext(ctx, "scheduled update failed", "err", err)

				return false
			}

			// The saved state can have the result of an update before this start.
			if applied {
				schedulerStopForRelaunch(hooks)
			}

			return applied
		}()
		if stop {
			return
		}
	}
}

func nextUpdateDelay(enabled bool, options Options) time.Duration {
	if !enabled {
		return updateDisabledPollInterval
	}

	resolvedOptions := resolveOptions(options)
	state, err := LoadState(resolvedOptions.StatePath)
	if err == nil && !state.NextCheckAt.IsZero() {
		delay := until(state.NextCheckAt)
		if delay > 0 {
			return delay
		}
	}

	return jitterDuration(updateInitialDelay)
}

// runScheduledUpdate reports whether it installed a release.
func runScheduledUpdate(
	ctx context.Context,
	hooks SchedulerHooks,
	log *slog.Logger,
	apply applyUpdate,
) (bool, error) {
	if !schedulerEnabled(hooks) {
		return false, nil
	}

	options := schedulerOptions(hooks)
	options.Log = log.With(slog.String("component", "update"))
	switch schedulerMode(hooks) {
	case ModeCheck:
		_, err := Check(ctx, options)
		if err != nil {
			log.WarnContext(ctx, "scheduled update check failed", "err", err)

			return false, fmt.Errorf("scheduled update check: %w", err)
		}

		return false, nil
	case ModeApply:
		if options.Config.CurrentVersion == "dev" || options.Config.CurrentVersion == "unknown" {
			log.DebugContext(
				ctx,
				"scheduled update apply skipped for development build",
				"version",
				options.Config.CurrentVersion,
				"commit",
				options.Config.CurrentCommit,
			)
			_, err := Check(ctx, options)
			if err != nil {
				log.WarnContext(ctx, "scheduled update fallback check failed", "err", err)

				return false, fmt.Errorf("scheduled update fallback check: %w", err)
			}

			return false, nil
		}

		result, err := apply(ctx, options)
		if err != nil {
			log.WarnContext(ctx, "scheduled update apply failed", "err", err)

			return false, fmt.Errorf("scheduled update apply: %w", err)
		}

		return result.Applied, nil
	default:
		log.WarnContext(
			ctx,
			"scheduled update skipped for unknown mode",
			"mode",
			schedulerMode(hooks),
		)

		return false, nil
	}
}

func jitterDuration(base time.Duration) time.Duration {
	if base <= 0 {
		return base
	}

	maxJitter := int64(base / updateJitterDivisor)
	if maxJitter <= 0 {
		return base
	}

	offset := timeNow().UnixNano() % maxJitter

	return base + time.Duration(offset)
}

func schedulerEnabled(hooks SchedulerHooks) bool {
	if hooks.Enabled == nil {
		return false
	}

	return hooks.Enabled()
}

func schedulerMode(hooks SchedulerHooks) string {
	if hooks.Mode == nil {
		return ""
	}

	return hooks.Mode()
}

func schedulerOptions(hooks SchedulerHooks) Options {
	if hooks.Options == nil {
		var options Options

		return options
	}

	return hooks.Options()
}

func schedulerStopForRelaunch(hooks SchedulerHooks) {
	if hooks.StopForRelaunch != nil {
		hooks.StopForRelaunch()
	}
}
