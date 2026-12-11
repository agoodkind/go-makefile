package checkrun

import "sync/atomic"

const ruleHelp = "Run make help-examples to list rules, or make help-examples RULE=<rule> to see good and bad examples."

var ruleViolation atomic.Bool

// MarkQualityViolation records a blocking rule violation.
//
// Each command collects violations from all gates and platforms.
//
// When a formatter finds a source change:
//
//	MarkQualityViolation()
//	// Effect: WithRuleHelp prints the rule help when the command finishes.
func MarkQualityViolation() {
	ruleViolation.Store(true)
}

// WithRuleHelp runs a command and reports where to find rule examples.
//
// The command records each blocking violation before returning its exit status.
//
// For example, when run records 2 blocking rule violations, WithRuleHelp writes
// the help-examples hint to stdout once and returns the status from run, such as 1.
func WithRuleHelp(
	run func() int,
	stdout func(string),
) int {
	ruleViolation.Store(false)
	status := run()
	if ruleViolation.Load() {
		stdout("\n" + ruleHelp + "\n")
	}

	return status
}
