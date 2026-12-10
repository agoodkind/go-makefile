package staticcheckresult

import (
	"regexp"

	"goodkind.io/go-makefile/internal/lintgate"
)

// Evaluate compares observed diagnostics with the configured baseline and
// filters.
//
// An incomplete analysis still fails after matching every observed finding.
// Unseen baseline rows cannot prove that source findings were fixed.
//
// An incomplete run with matching findings still fails:
//
//	result := Result{Status: 1}
//	Evaluate(result, baseline, exclude, scope, "Fix the analyzer error.").Passed == false
func Evaluate(
	result Result,
	baseline []string,
	exclude *regexp.Regexp,
	scope *regexp.Regexp,
	remediation string,
) lintgate.GateResult {
	gate := lintgate.Evaluate(
		"staticcheck-extra",
		result.Findings,
		baseline,
		exclude,
		scope,
		remediation,
	)
	if !result.Complete() {
		gate.Passed = false
		gate.GoneCount = 0
		gate.SuppressFixedCount = true
	}

	return gate
}
