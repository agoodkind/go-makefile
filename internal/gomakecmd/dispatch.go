package gomakecmd

import (
	"fmt"
	"log/slog"

	"goodkind.io/go-makefile/internal/checkrun"
	"goodkind.io/go-makefile/internal/report"
)

// gateCollecting reports whether the gate runners should record their verdict
// in-process instead of printing it. The orchestrator sets it for the duration
// of executeChecks; standalone gate commands and the GO_MK_LOG=debug path leave
// it false and keep the per-gate human render.
var gateCollecting bool

// checksToolsPrepared records whether prepareChecks installed every tool.
// The gate and govulncheck runners skip installs when it is set.
var checksToolsPrepared bool

// gateOutcome records the gate verdict or tool failure. found identifies a
// structured verdict. rest contains output from a tool that failed early.
type gateOutcome struct {
	marker report.GateMarker
	rest   []string
	found  bool
}

// collectedGateOutcome holds the most recent gate's recorded outcome. The
// orchestrator resets it before each gate and reads it after, so a gate that
// records a verdict and then a tool failure keeps the terminal failure.
var collectedGateOutcome gateOutcome

// recordGateMarker stores a gate's structured verdict when the run is
// collecting. It replaces the marker line the gate used to print for the parent
// to scrape.
func recordGateMarker(marker report.GateMarker) {
	if gateCollecting {
		collectedGateOutcome = gateOutcome{marker: marker, rest: nil, found: true}
	}
}

// recordGateToolFailure stores the captured lines for a gate that failed before
// producing a verdict, so the orchestrator can show them under the failed step.
func recordGateToolFailure(rest []string) {
	if gateCollecting {
		var marker report.GateMarker
		collectedGateOutcome = gateOutcome{marker: marker, rest: rest, found: false}
	}
}

// runOneGate runs one lint gate while collecting its verdict in-process and
// turns the recorded outcome into a StepResult under the gate-list name.
func runOneGate(
	gateName string,
	runner func() int,
) (report.StepResult, int) {
	var emptyOutcome gateOutcome
	collectedGateOutcome = emptyOutcome
	status := runner()
	outcome := collectedGateOutcome

	return gateStep(gateName, outcome.marker, outcome.found, status, outcome.rest), status
}

// buildCheckChecks delegates the default check plan to the shared runner.
func buildCheckChecks() []checkrun.Check {
	return checkrun.Plan(
		vetChecks(),
		gateChecks(),
		runGoVersionStep,
		runCgoStubCheckStep,
		runPlatformStubCheckStep,
	)
}

// vetChecks delegates platform-specific vet planning to the shared runner.
func vetChecks() []checkrun.Check {
	return checkrun.Vet(platformMatrix(), runVetStep, platformStepCheck)
}

// gateChecks delegates lint planning to the shared runner.
func gateChecks() []checkrun.Check {
	return checkrun.Gates(
		gateRunners(),
		splitWords(lintEnvDefault("LINT_GATES", defaultLintGates)),
		platformMatrix(),
		runOneGate,
		unknownGateStep,
		platformGateCheck,
	)
}

// platformGateCheck delegates platform state changes to the shared runner.
func platformGateCheck(
	gateName string,
	runner func() int,
	target platformTarget,
) checkrun.Check {
	return checkrun.PlatformGate(
		gateName,
		runner,
		target,
		target.label(),
		&activePlatform,
		runOneGate,
	)
}

// platformStepCheck delegates platform state changes to the shared runner.
func platformStepCheck(
	stepName string,
	runner func() (report.StepResult, int),
	target platformTarget,
) checkrun.Check {
	return checkrun.PlatformStep(stepName, runner, target, target.label(), &activePlatform)
}

// prepareChecks delegates tool installation to checkrun.
func prepareChecks(includeGovulncheck bool) error {
	if err := checkrun.PrepareTools(
		includeGovulncheck,
		ensureMakeDir,
		clearFailedGateFile,
		runLintTools,
		lintEnvDefault,
		installGoTool,
		runStaticcheckBin,
		&checksToolsPrepared,
	); err != nil {
		slog.Error("prepare check tools", slog.Any("err", err))

		return fmt.Errorf("prepare check tools: %w", err)
	}

	return nil
}

// runChecks delegates progress reporting to the shared runner.
func runChecks(title string, checks []checkrun.Check) int {
	return checkrun.Run(title, checks, &gateCollecting, writeStdout)
}
