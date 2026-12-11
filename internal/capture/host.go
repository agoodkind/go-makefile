package capture

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// HostConcurrency estimates the available lint concurrency.
//
// It reads the host CPU count and one-minute load average.
//
// For example, on an 8-CPU host with a load average of 2.0, HostConcurrency
// returns 5 slots for GOMAXPROCS.
func HostConcurrency() int {
	return ResolveConcurrency(hostCPUCount(), hostLoadAverage())
}

// hostCPUCount returns the usable CPU count with a floor of 1, mirroring the
// shell's processor_count guard.
func hostCPUCount() int {
	count := runtime.NumCPU()
	if count < 1 {
		return 1
	}

	return count
}

// hostLoadAverage reads the 1-minute load average, preferring /proc/loadavg on
// Linux and falling back to sysctl -n vm.loadavg on Darwin/BSD. It returns 0
// when no source is readable, mirroring the shell's load_average=0 default.
func hostLoadAverage() float64 {
	raw, readErr := os.ReadFile("/proc/loadavg")
	if readErr == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 0 {
			value, parseErr := strconv.ParseFloat(fields[0], 64)
			if parseErr == nil {
				return value
			}
		}

		slog.Warn("capture.hostLoadAverage could not parse /proc/loadavg", "raw", string(raw))
	}

	out, execErr := exec.CommandContext(context.Background(), "sysctl", "-n", "vm.loadavg").Output()
	if execErr != nil {
		slog.Warn(
			"capture.hostLoadAverage sysctl vm.loadavg failed, defaulting to 0",
			"error",
			execErr,
		)

		return 0
	}

	// sysctl places the opening brace in the first field and the
	// one-minute load average in the second field.
	fields := strings.Fields(string(out))
	if len(fields) > 1 {
		value, parseErr := strconv.ParseFloat(fields[1], 64)
		if parseErr == nil {
			return value
		}
	}

	slog.Warn(
		"capture.hostLoadAverage could not parse sysctl vm.loadavg, defaulting to 0",
		"raw",
		string(out),
	)

	return 0
}
