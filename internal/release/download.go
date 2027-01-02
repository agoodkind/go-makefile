package release

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"goodkind.io/go-makefile/internal/cioutput"
)

// PlanArtifactDownload writes download settings to GitHub Actions.
//
// GitHub extracts one match directly and creates subdirectories for multiple
// matches. A single pattern gets a parent directory for both layouts.
// For multiple patterns, publication checks each requested directory.
//
// Example outputs for a single pattern:
//
//	pattern=deb-*
//	directory=selected
func PlanArtifactDownload() int {
	if err := planArtifactDownload(); err != nil {
		slog.Error("plan release artifact download", slog.Any("err", err))

		return 1
	}

	return 0
}

func planArtifactDownload() error {
	patterns := parseArtifactList(os.Getenv(additionalArtifactsEnv))

	for _, pattern := range patterns {
		if strings.ContainsAny(pattern, ",{}\r") || strings.ContainsAny(pattern[:1], "!#") {
			return fmt.Errorf("%w: %q", errInvalidArtifactGlob, pattern)
		}
	}

	root, err := os.MkdirTemp("", "release-assets-*")
	if err != nil {
		slog.Error("create release staging directory", slog.Any("err", err))

		return fmt.Errorf("create release staging directory: %w", err)
	}

	output := "root=" + root + "\n"

	switch len(patterns) {
	case 0:
		// Older callers omit additional artifacts. An empty filter downloads
		// everything, so exclude both ordinary and dot-prefixed names.
		output += "pattern=!{*,.*}\n"
	case 1:
		output += "pattern=" + patterns[0] + "\ndirectory=selected\n"
	default:
		output += "pattern={" + strings.Join(patterns, ",") + "}\n"
	}

	return cioutput.Write(os.Getenv(githubOutputEnv), output)
}
