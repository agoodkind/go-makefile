// Package gosdk locates the Go standard library for command entry analysis.
package gosdk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/build"
	"log/slog"
	"os/exec"
	"strings"
)

// ErrUnavailable reports a missing Go standard library.
var ErrUnavailable = errors.New(
	"commandentry requires Go standard-library sources; install Go on PATH or set GOROOT",
)

// BuildContext locates the Go SDK used for command entry analysis.
//
// BuildContext uses the embedded SDK when that SDK contains the standard
// library. It runs go env GOROOT when it needs to locate the installed SDK.
//
//	sdk, err := gosdk.BuildContext()
//	if err != nil {
//		return false, err
//	}
//	metadata, err := sdk.Import(importPath, "", build.FindOnly)
//	if err != nil {
//		return false, err
//	}
//	return metadata.Goroot, nil
func BuildContext() (build.Context, error) {
	return Resolve(build.Default, installedGoRoot)
}

// Resolve checks a Go build context for standard library sources.
//
// Resolve calls lookupRoot when the context has an empty GOROOT or Go cannot
// load the standard library from that GOROOT. The callback can select an
// installation independently of the one embedded by the compiler.
//
//	configured := build.Default
//	configured.GOROOT = ""
//	sdk, err := gosdk.Resolve(configured, func() (string, error) {
//		return installDirectory, nil
//	})
//	if err != nil {
//		return "", fmt.Errorf("verify Go installation: %w", err)
//	}
//	return sdk.GOROOT, nil
func Resolve(
	buildContext build.Context,
	lookupRoot func() (string, error),
) (build.Context, error) {
	if buildContext.GOROOT != "" && standardLibraryAvailable(buildContext) {
		return buildContext, nil
	}

	slog.Debug("resolve installed Go SDK for commandentry")
	root, err := lookupRoot()
	if err != nil {
		failure := fmt.Errorf("%w: %w", ErrUnavailable, err)
		slog.Error("resolve commandentry Go SDK failed", "err", failure)

		return buildContext, failure
	}

	buildContext.GOROOT = strings.TrimSpace(root)
	if buildContext.GOROOT == "" {
		slog.Error("commandentry Go SDK root is empty", "err", ErrUnavailable)

		return buildContext, ErrUnavailable
	}

	metadata, err := buildContext.Import("fmt", "", build.FindOnly)
	if err != nil || !metadata.Goroot {
		failure := errors.Join(ErrUnavailable, err)
		slog.Error(
			"commandentry Go SDK standard library is unavailable",
			"goroot",
			buildContext.GOROOT,
			"err",
			failure,
		)

		return buildContext, failure
	}

	return buildContext, nil
}

func installedGoRoot() (string, error) {
	command := exec.CommandContext(context.Background(), "go", "env", "GOROOT")
	var stderr bytes.Buffer
	command.Stderr = &stderr

	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("go env GOROOT: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	return string(output), nil
}

func standardLibraryAvailable(buildContext build.Context) bool {
	metadata, err := buildContext.Import("fmt", "", build.FindOnly)

	return err == nil && metadata.Goroot
}
