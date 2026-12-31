package release

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

//go:embed platforms.json
var platformTable []byte

var errEmptyMatrix = errors.New("release needs at least one platform")

type matrixTarget struct {
	OS        string `json:"goos"`
	Arch      string `json:"goarch"`
	Runner    string `json:"runner"`
	Container string `json:"container"`
	CC        string `json:"cc"`
	CXX       string `json:"cxx"`
	Suffix    string `json:"module_suffix"`
}

type platformMatrix struct {
	Include []matrixTarget `json:"include"`
}

// Matrix returns GitHub Actions jobs for a list of release platforms.
//
// Compile and package jobs share a module suffix for artifact names.
// A native macOS runner replaces Darwin cross compilation.
//
// Example output for linux/amd64:
//
//	{"include":[{"goos":"linux","goarch":"amd64","runner":"ubuntu-24.04",
//	"container":"","cc":"","cxx":"","module_suffix":""}]}
func Matrix(platforms, directory, darwinRunner string) (string, error) {
	targets := strings.Fields(platforms)
	if len(targets) == 0 {
		return "", errEmptyMatrix
	}

	var available struct {
		DarwinContainer string                  `json:"darwin_container"`
		Targets         map[string]matrixTarget `json:"targets"`
	}
	if err := json.Unmarshal(platformTable, &available); err != nil {
		slog.Error("decode release platforms", slog.Any("err", err))

		return "", fmt.Errorf("decode release platforms: %w", err)
	}

	suffix := moduleSuffix(directory)
	matrix := platformMatrix{Include: make([]matrixTarget, 0, len(targets))}
	for _, platform := range targets {
		row, ok := available.Targets[platform]
		if !ok {
			return "", fmt.Errorf("%w: %s", errMalformedPlatform, platform)
		}

		row.OS, row.Arch, _ = strings.Cut(platform, "/")
		row.Suffix = suffix
		if row.OS == darwinOSName {
			row.Container = available.DarwinContainer
			if darwinRunner != "" {
				row.Runner = darwinRunner
				row.Container, row.CC, row.CXX = "", "", ""
			}
		}

		matrix.Include = append(matrix.Include, row)
	}

	data, err := json.Marshal(matrix)
	if err != nil {
		slog.Error("encode release matrix", slog.Any("err", err))

		return "", fmt.Errorf("encode release matrix: %w", err)
	}

	return string(data), nil
}
