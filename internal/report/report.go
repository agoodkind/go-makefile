// Package report renders lint and build-check results.
//
// The status table and findings use outcomes from the caller. Interactive
// and noninteractive output share the same table and findings format.
package report

import (
	"fmt"
	"strings"
)

// Status is a check's outcome. The report never computes it; the caller sets it
// from the gate's own verdict so detection logic stays in the gate.
type Status int

const (
	// StatusOK marks a passing check.
	StatusOK Status = iota
	// StatusFailed marks a failing check whose findings are shown in full.
	StatusFailed
	// StatusAdvisory marks a visible, non-blocking check outcome.
	StatusAdvisory
)

// StepResult is one check's outcome. Findings holds the pre-formatted display
// lines (for example findings.Print output split into lines) shown for failures
// and advisories; Note is the short parenthetical after the status label;
// Remediation is the caller's fix hint printed under the findings.
type StepResult struct {
	Name        string
	Status      Status
	Note        string
	Findings    []string
	Remediation string
}

// Report is the whole run.
type Report struct {
	Title string
	Steps []StepResult
}

// GateMarker records the lint gate verdict, new findings, and remediation.
// Findings on a passing gate are advisory.
type GateMarker struct {
	Name        string
	Passed      bool
	Findings    []string
	Remediation string
}

func (step StepResult) failed() bool {
	return step.Status == StatusFailed
}

func (step StepResult) showsFindings() bool {
	return step.Status == StatusFailed || step.Status == StatusAdvisory
}

// Render formats the complete check report.
//
// It returns the status table, visible findings, and verdict with a final
// newline.
//
//	rep := Report{
//	    Title: "Build",
//	    Steps: []StepResult{{Name: "vet", Status: StatusOK}},
//	}
//	fmt.Print(Render(rep))
//	// Output:
//	// Build
//	//
//	//   vet  ok
//	//
//	//   All checks passed.
func Render(rep Report) string {
	var builder strings.Builder
	if rep.Title != "" {
		builder.WriteString(rep.Title)
		builder.WriteString("\n\n")
	}

	nameWidth := NameWidth(rep.Steps)

	failedNames := make([]string, 0, len(rep.Steps))
	advisoryCount := 0

	for _, step := range rep.Steps {
		builder.WriteString(StepRow(nameWidth, step))
		builder.WriteString("\n")
		if step.failed() {
			failedNames = append(failedNames, step.Name)
		}

		if step.Status == StatusAdvisory {
			advisoryCount++
		}
	}

	for _, step := range rep.Steps {
		builder.WriteString(FindingsBlock(step))
	}

	builder.WriteString(Footer(failedNames, advisoryCount))

	return builder.String()
}

// NameWidth computes the width of the step name column.
//
// It uses the longest name to align rows in batch and streaming reports.
//
//	steps := []StepResult{{Name: "vet"}, {Name: "staticcheck"}}
//	fmt.Println(NameWidth(steps)) // 11
func NameWidth(steps []StepResult) int {
	width := 0

	for _, step := range steps {
		if len(step.Name) > width {
			width = len(step.Name)
		}
	}

	return width
}

// Row formats one status row.
//
// It pads the step name to the column width and omits the trailing newline.
//
//	fmt.Printf("%q", Row(5, "vet", "OK")) // "  vet    OK"
func Row(width int, name, statusCell string) string {
	return fmt.Sprintf("  %-*s  %s", width, name, statusCell)
}

// StepRow formats one completed step.
//
// It uses the resolved status and optional note from the step and omits the
// trailing newline.
//
//	step := StepResult{Name: "vet", Status: StatusFailed, Note: "1 finding"}
//	fmt.Printf("%q", StepRow(3, step)) // "  vet  FAILED  (1 finding)"
func StepRow(width int, step StepResult) string {
	return Row(width, step.Name, StatusLabel(step))
}

// FindingsBlock formats a step's visible findings.
//
// It separates successive detail blocks with a leading blank line. A step
// with no visible findings returns an empty string.
//
//	step := StepResult{
//	    Name: "vet", Status: StatusFailed,
//	    Findings: []string{"unused result"}, Remediation: "use the result",
//	}
//	fmt.Printf("%q", FindingsBlock(step))
//	// Output: "\n  vet\n  unused result\n    Fix: use the result\n"
func FindingsBlock(step StepResult) string {
	if !step.showsFindings() || len(step.Findings) == 0 {
		return ""
	}

	var builder strings.Builder
	builder.WriteString("\n  ")
	builder.WriteString(step.Name)
	builder.WriteString("\n")

	for _, line := range step.Findings {
		builder.WriteString("  ")
		builder.WriteString(line)
		builder.WriteString("\n")
	}

	if step.Remediation != "" {
		builder.WriteString("    Fix: ")
		builder.WriteString(step.Remediation)
		builder.WriteString("\n")
	}

	return builder.String()
}

// Footer formats the final verdict.
//
// It uses the failed step names and advisory count to select the verdict
// line.
//
//	fmt.Printf("%q", Footer(nil, 1)) // "\n  All blocking checks passed.\n"
func Footer(failedNames []string, advisoryCount int) string {
	if len(failedNames) == 0 {
		if advisoryCount > 0 {
			return "\n  All blocking checks passed.\n"
		}

		return "\n  All checks passed.\n"
	}

	return fmt.Sprintf(
		"\n  %d check%s failed: %s\n",
		len(failedNames),
		plural(len(failedNames)),
		strings.Join(failedNames, ", "),
	)
}

// StatusLabel formats a step's status cell.
//
// It adds a parenthetical note when the step supplies one.
//
//	step := StepResult{Status: StatusAdvisory, Note: "2 findings"}
//	fmt.Println(StatusLabel(step)) // ADVISORY  (2 findings)
func StatusLabel(step StepResult) string {
	if step.Status == StatusAdvisory {
		if step.Note == "" {
			return "ADVISORY"
		}

		return "ADVISORY  (" + step.Note + ")"
	}

	if step.Status == StatusOK {
		return "ok"
	}

	if step.Note == "" {
		return "FAILED"
	}

	return "FAILED  (" + step.Note + ")"
}

// plural returns "s" for any count other than one.
func plural(count int) string {
	if count == 1 {
		return ""
	}

	return "s"
}
