package logsummary

import "log/slog"

const (
	// ErrorKey identifies the error in a structured log event.
	ErrorKey = "err"

	invocationMessage = "go-mk invoked"
)

// RunCLI sets up logging before running the command.
//
// Capability probes write machine-readable output without log setup.
//
//	RunCLI(func() bool { return true }, setupLogging, func() int { return 7 })
//	// Result: 7. RunCLI skips setupLogging during the probe.
func RunCLI(
	capabilityProbe func() bool,
	setupLogging func(),
	run func() int,
) int {
	if !capabilityProbe() {
		setupLogging()
		slog.Debug(invocationMessage)
	}

	return run()
}
