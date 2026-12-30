//go:build darwin

// Package dirhide applies platform-native hidden attributes to generated build
// directories without failing builds when flags cannot be changed.
package dirhide

import (
	"log/slog"

	"golang.org/x/sys/unix"
)

// Hide sets the macOS UF_HIDDEN flag on dir so Finder and macOS tools hide the
// generated build directory.
//
// Hide preserves existing file flags and ignores errors so builds continue on
// filesystems that do not support BSD flags.
//
// Example:
//
//	".make" (flags 0x0 -> flags 0x8000 with UF_HIDDEN)
func Hide(dir string) {
	var stat unix.Stat_t
	if err := unix.Stat(dir, &stat); err != nil {
		slog.Debug(
			"stat build cache directory for hidden flag",
			slog.String("dir", dir),
			slog.Any("err", err),
		)

		return
	}

	if stat.Flags&unix.UF_HIDDEN != 0 {
		return
	}

	if err := unix.Chflags(dir, int(stat.Flags|unix.UF_HIDDEN)); err != nil {
		slog.Debug(
			"set hidden flag on build cache directory",
			slog.String("dir", dir),
			slog.Any("err", err),
		)
	}
}
