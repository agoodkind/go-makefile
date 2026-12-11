package checkrun

import (
	"log/slog"
	"strings"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"goodkind.io/go-makefile/internal/report"
)

// stepView is one row's live state: its name, whether it has resolved, and its
// resolved result.
type stepView struct {
	name   string
	done   bool
	result report.StepResult
}

// gateDoneMsg reports that the check at index resolved to result.
type gateDoneMsg struct {
	index  int
	result report.StepResult
}

// runFinishedMsg reports that every check finished, carrying the aggregate exit
// status.
type runFinishedMsg int

// checkModel is the Bubble Tea model for a check run.
type checkModel struct {
	title   string
	width   int
	steps   []stepView
	spinner spinner.Model
}

// newCheckModel builds the model with every step pending and a spinner ready on
// the first step.
func newCheckModel(title string, width int, checks []Check) *checkModel {
	steps := make([]stepView, len(checks))
	for index, current := range checks {
		steps[index] = stepView{
			name: current.Name,
			done: false,
			result: report.StepResult{
				Name:        "",
				Status:      report.StatusOK,
				Note:        "",
				Findings:    nil,
				Remediation: "",
			},
		}
	}

	spin := spinner.New()
	spin.Spinner = spinner.MiniDot

	return &checkModel{title: title, width: width, steps: steps, spinner: spin}
}

// Init starts the spinner animation.
//
// Bubble Tea invokes this method before processing model updates.
//
//	model := newCheckModel("lint", 0, nil)
//	command := model.Init()
//	command() // Result: a spinner tick message.
func (m *checkModel) Init() tea.Cmd {
	return m.spinner.Tick
}

// Update advances the spinner, records each resolved step, and quits once the
// run reports it finished or the user interrupts.
//
// Each completion message updates one row before the final message quits.
//
//	model := newCheckModel("lint", 4, []Check{{Name: "vet"}})
//	result := report.StepResult{Name: "vet", Status: report.StatusFailed}
//	model.Update(gateDoneMsg{index: 0, result: result})
//	// Effect: the first check row displays FAILED.
func (m *checkModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch message := msg.(type) {
	case gateDoneMsg:
		if message.index >= 0 && message.index < len(m.steps) {
			m.steps[message.index].done = true
			m.steps[message.index].result = message.result
		}

		return m, nil
	case runFinishedMsg:
		return m, tea.Quit
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(message)

		return m, cmd
	default:
		return m, nil
	}
}

// View renders the title and one status row per step. A finished view keeps the
// same height as the live view so findings cannot push the live rows into
// scrollback and leave a duplicate table behind.
//
// The view includes the title and status rows without completion findings.
//
//	model := newCheckModel("lint", 0, nil)
//	model.View().Content == "lint"
func (m *checkModel) View() tea.View {
	var builder strings.Builder
	builder.WriteString(m.title)
	builder.WriteString("\n\n")

	running := m.firstPendingIndex()
	for index, step := range m.steps {
		builder.WriteString(strings.TrimRight(m.row(index, step, running), " "))
		builder.WriteString("\n")
	}

	return tea.NewView(strings.TrimRight(builder.String(), "\n"))
}

// row renders one status row: the resolved label for a done step, the spinner
// for the running step, or a blank cell for a pending step.
func (m *checkModel) row(index int, step stepView, running int) string {
	if step.done {
		return report.StepRow(m.width, step.result)
	}

	if index == running {
		return report.Row(m.width, step.name, m.spinner.View())
	}

	return report.Row(m.width, step.name, "")
}

// firstPendingIndex returns the first pending step index, or -1 after every
// step finishes.
func (m *checkModel) firstPendingIndex() int {
	for index, step := range m.steps {
		if !step.done {
			return index
		}
	}

	return -1
}

// runChecksTUI runs the checks under a Bubble Tea progress display and returns
// the aggregate exit status. The checks run exactly once in a goroutine that
// feeds the model each result and records it for the fallback. When Bubble Tea
// cannot drive the terminal (no usable TTY), the run still completes and the
// report is printed through report.Render, so the output is never lost and the
// checks are never run twice.
func runChecksTUI(
	title string,
	checks []Check,
	stdout func(string),
) int {
	width := NameWidth(checks)
	model := newCheckModel(title, width, checks)
	// Standard input/output: Bubble Tea must read the terminal so it consumes the
	// replies to the capability queries it emits at startup (synchronized-output
	// and keyboard-protocol probes). Disabling input leaves those replies
	// unconsumed, and they leak onto the shell as stray bytes after the program
	// exits. When stdout is not a terminal the caller uses the streamed path
	// instead, and if Bubble Tea cannot open the terminal here, Run returns an
	// error and this function falls back to printing the report below.
	program := tea.NewProgram(model)
	results := make([]report.StepResult, len(checks))
	done := make(chan int, 1)
	go func() {
		status := 1
		defer func() {
			if r := recover(); r != nil {
				slog.Error("build-check progress runner panicked", slog.Any("err", r))
			}

			safeSend(program, runFinishedMsg(status))
			done <- status
		}()
		status = Execute(
			checks,
			func(index int, result report.StepResult) {
				results[index] = result
				safeSend(program, gateDoneMsg{index: index, result: result})
			},
		)
	}()
	_, err := program.Run()
	status := <-done
	if err != nil {
		stdout(
			report.Render(report.Report{
				Title: title,
				Steps: results,
			}),
		)
	} else {
		stdout(checkCompletionDetails(results))
	}

	return status
}

// checkCompletionDetails renders only findings and the verdict after the live
// table has settled. Omitting status rows keeps each check visible once.
func checkCompletionDetails(results []report.StepResult) string {
	var builder strings.Builder

	for _, result := range results {
		builder.WriteString(report.FindingsBlock(result))
	}

	builder.WriteString(report.Footer(FailedNames(results), AdvisoryCount(results)))

	return builder.String()
}

// safeSend delivers a message to the program, recovering if the program has
// already stopped. The check runner can finish after Bubble Tea ends early.
func safeSend(program *tea.Program, msg tea.Msg) {
	defer func() { _ = recover() }()
	program.Send(msg)
}
