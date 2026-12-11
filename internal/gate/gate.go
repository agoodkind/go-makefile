// Package gate ports the pure decision logic of scripts/go-mk-gate.sh into Go:
// whether a confirm value is affirmative and whether two tokens match after
// slugification. The package never runs the token command, reads, or writes the
// stamp file; the command layer in cmd/go-mk owns those side effects, mirroring
// the internal/findings, internal/capture, internal/lintgate, and internal/lint
// split.
//
// =============================================================================
// gate
// =============================================================================
package gate

import "goodkind.io/go-makefile/internal/lint"

// affirmativeConfirmValues is the set of confirm values the shell case arm
// accepts (1, y, yes, Y, YES). It is a set rather than a switch so the
// bare-string-switch analyzer accepts the same values.
var affirmativeConfirmValues = map[string]struct{}{
	"1":   {},
	"y":   {},
	"yes": {},
	"Y":   {},
	"YES": {},
}

// ConfirmAccepted reports whether the input confirms a baseline update.
//
// It accepts the affirmative values supported by the command.
//
//	fmt.Println(ConfirmAccepted("yes")) // true
//	fmt.Println(ConfirmAccepted("no"))  // false
func ConfirmAccepted(confirmValue string) bool {
	_, ok := affirmativeConfirmValues[confirmValue]

	return ok
}

// TokensMatch compares the expected and supplied tokens.
//
// It normalizes both tokens and requires both normalized values to be
// nonempty and equal.
//
//	fmt.Println(TokensMatch("Release Notes", "release-notes")) // true
func TokensMatch(expectedRaw, actualRaw string) bool {
	expected := lint.Slugify(expectedRaw)
	actual := lint.Slugify(actualRaw)
	if expected == "" || actual == "" {
		return false
	}

	return expected == actual
}
