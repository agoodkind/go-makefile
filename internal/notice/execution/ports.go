// Package execution runs notice workflows through existing tool and file IO.
package execution

import (
	"context"
	"time"

	"goodkind.io/go-makefile/internal/baseline"
	"goodkind.io/go-makefile/internal/notice/history"
)

// Runner connects notice decisions to the engine's execution operations.
//
// The operations acquire tools, capture findings, and write baseline files.
// The runner owns notice parsing, acknowledgment, and automatic scope planning.
//
// The command adapter creates a runner with New.
type Runner struct {
	git         history.GitOutput
	tools       func() error
	analyzer    func() int
	format      func() error
	golangci    history.Capture
	staticcheck history.Capture
	write       func(baseline.Manifest, bool) error
}

type settings struct {
	gate               string
	baselines          []string
	ci                 bool
	golangciExclude    string
	staticcheckExclude string
}

// New connects the existing execution operations to notice processing.
//
// Each operation retains its tool, capture, or file-write responsibility.
// The constructor does not execute an operation.
//
// For example, wiring the CLI tool callbacks through New constructs a Runner;
// calling RunDefault on it with gate "staticcheck-extra" and ciRun false runs
// only matching notices.
func New(
	git history.GitOutput,
	tools func() error,
	analyzer func() int,
	format func() error,
	golangci history.Capture,
	staticcheck history.Capture,
	write func(baseline.Manifest, bool) error,
) *Runner {
	return &Runner{
		git:         git,
		tools:       tools,
		analyzer:    analyzer,
		format:      format,
		golangci:    golangci,
		staticcheck: staticcheck,
		write:       write,
	}
}

// RunDefault executes the notice command with its default entry context.
//
// A gate selects only matching automatic notices. A full pass also announces
// changes and records the highest notice number.
//
// For example, calling RunDefault with gate "" and ciRun false processes every
// pending notice and returns exit status 0 on success.
func (runner *Runner) RunDefault(
	gate string,
	baselines []string,
	ciRun bool,
	golangciExclude string,
	staticcheckExclude string,
) int {
	return runner.run(
		context.Background(),
		settings{
			gate:               gate,
			baselines:          baselines,
			ci:                 ciRun,
			golangciExclude:    golangciExclude,
			staticcheckExclude: staticcheckExclude,
		},
	)
}

// PlanGolangciDefault captures one automatic Golangci scope.
//
// The returned component contains only findings eligible before introduced.
// A nonzero status leaves the caller's collector unchanged.
//
// For example, when planning succeeds, gate "golangci" with rule "revive"
// before "2026-05-25T19:38:46-07:00" returns status 0 and a Component of
// matching rows.
func (runner *Runner) PlanGolangciDefault(
	gate string,
	rule string,
	introduced time.Time,
	exclude string,
) (baseline.Component, int) {
	return runner.planGolangci(
		context.Background(),
		gate,
		rule,
		introduced,
		exclude,
		history.Cutoff,
	)
}

// PlanStaticcheckDefault captures one automatic staticcheck scope.
//
// The returned component contains only findings eligible before introduced.
// A nonzero status leaves the caller's collector unchanged.
//
// For example, planning gate "staticcheck-extra" with pattern "doc_structure:"
// returns status 0 and a Component containing only pre-cutoff findings.
func (runner *Runner) PlanStaticcheckDefault(
	gate string,
	rule string,
	introduced time.Time,
	exclude string,
) (baseline.Component, int) {
	return runner.planStaticcheck(
		context.Background(),
		gate,
		rule,
		introduced,
		exclude,
		history.Cutoff,
	)
}
