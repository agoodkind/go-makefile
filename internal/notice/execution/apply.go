package execution

import (
	"context"
	"os"

	"goodkind.io/go-makefile/internal/baseline"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/notice/history"
)

func (runner *Runner) apply(
	ctx context.Context,
	options settings,
	current record,
	value directive,
	appliedFile string,
	applied map[string]bool,
	changes *appliedChanges,
) {
	if value.gate != "golangci" && value.gate != staticcheckGate {
		stderr(
			"go-makefile notice #" + current.id + ": unsupported auto-baseline gate '" + value.gate + "'; skipping\n",
		)

		return
	}

	stderr(
		"go-makefile notice #" + current.id + ": auto-baselining existing findings for " + current.directive + "\n",
	)
	code := runner.applyScope(ctx, options, value)
	if code != 0 {
		reportCaptureFailure(current.id, value.gate)

		return
	}

	if err := appendApplied(appliedFile, current.id); err != nil {
		reportAppliedFailure(current.id, value.gate, appliedFile)

		return
	}

	applied[current.id] = true
	baselinePath := envDefault("GOLANGCI_LINT_BASELINE", ".golangci-lint-baseline.txt")
	if value.gate == staticcheckGate {
		baselinePath = envDefault("STATICCHECK_EXTRA_BASELINE", ".staticcheck-extra-baseline.txt")
	}

	changes.add(current.id, appliedFile, baselinePath)
}

func (runner *Runner) applyScope(ctx context.Context, options settings, value directive) int {
	if value.policy == history.Upgrade {
		if err := runner.format(); err != nil {
			return failureStatus(err)
		}
	}

	if value.gate == staticcheckGate {
		previous, had := os.LookupEnv(lint.StaticcheckScopePatternEnv)
		_ = os.Setenv(lint.StaticcheckScopePatternEnv, value.pattern)
		defer restoreEnv(lint.StaticcheckScopePatternEnv, previous, had)
		component, code := runner.planStaticcheck(
			ctx,
			value.gate,
			value.rule,
			value.introduced,
			options.staticcheckExclude,
			value.policy,
		)
		if code != 0 {
			return code
		}

		return runner.flush(component)
	}

	previousLinter, hadLinter := os.LookupEnv(lint.ScopeLinterEnv)
	previousRule, hadRule := os.LookupEnv(lint.ScopeRuleEnv)
	previousPattern, hadPattern := os.LookupEnv(lint.GolangciScopePatternEnv)
	_ = os.Setenv(lint.ScopeLinterEnv, value.linter)
	_ = os.Setenv(lint.ScopeRuleEnv, value.rule)
	_ = os.Setenv(lint.GolangciScopePatternEnv, value.pattern)
	defer func() {
		restoreEnv(lint.ScopeLinterEnv, previousLinter, hadLinter)
		restoreEnv(lint.ScopeRuleEnv, previousRule, hadRule)
		restoreEnv(lint.GolangciScopePatternEnv, previousPattern, hadPattern)
	}()
	component, code := runner.planGolangci(
		ctx,
		value.gate,
		value.rule,
		value.introduced,
		options.golangciExclude,
		value.policy,
	)
	if code != 0 {
		return code
	}

	return runner.flush(component)
}

func (runner *Runner) flush(component baseline.Component) int {
	return failureStatus(
		runner.write(
			baseline.Manifest{
				Now:        "",
				Components: []baseline.Component{component},
			},
			false,
		),
	)
}

func reportCaptureFailure(noticeID, gate string) {
	if gate == staticcheckGate {
		stderr(
			"go-makefile notice #" + noticeID + ": auto-baseline failed; it runs again on the next build\n",
		)

		return
	}

	stderr(
		"go-makefile notice #" + noticeID + ": auto-baseline failed; run it manually with the scoped baseline target\n",
	)
}

func reportAppliedFailure(noticeID, gate, path string) {
	if gate == staticcheckGate {
		stderr(
			"go-makefile notice #" + noticeID + ": could not record applied notice in " + path +
				"; the auto-baseline runs again on the next build\n",
		)

		return
	}

	reportCaptureFailure(noticeID, gate)
}
