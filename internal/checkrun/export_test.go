package checkrun

import "goodkind.io/go-makefile/internal/report"

var (
	TestNewCheckModel          = newCheckModel
	TestCheckCompletionDetails = checkCompletionDetails
)

// FinishedCheckForTest provides a completion message for the live model.
func FinishedCheckForTest(index int, result report.StepResult) gateDoneMsg {
	return gateDoneMsg{index: index, result: result}
}
