// Package version contains the build metadata that the linker supplies.
package version

var (
	// Version is the release version. Local builds default to dev.
	Version = "dev"
	// Commit is the Git commit used to build the binary.
	Commit = "unknown"
	// Dirty reports whether the build included uncommitted changes.
	Dirty = "true"
	// BuildTime is the timestamp recorded during the build.
	BuildTime = "unknown"
	// BinHash is the build system's binary hash.
	BinHash = ""
)
