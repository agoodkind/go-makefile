// Release cgo checks use each binary and platform pair. The build check uses
// the active CGO_ENABLED setting.

package gomakecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"

	"goodkind.io/go-makefile/internal/checkrun"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/releaseconfig"
	"goodkind.io/go-makefile/internal/report"
)

const optionalCgoEnv = "GO_MK_CGO_OPTIONAL"

const (
	goListSubcommand   = "list"
	cgoPackageCapacity = 64
)

// cgoListPackage is the subset of `go list -json` output the check reads.
type cgoListPackage struct {
	ImportPath string   `json:"ImportPath"`
	Standard   bool     `json:"Standard"`
	CgoFiles   []string `json:"CgoFiles"`
}

// cgoDisabled reports whether the build runs with cgo off. Go enables cgo by
// default when CGO_ENABLED is unset, so only an explicit "0" disables it.
func cgoDisabled() bool {
	return strings.TrimSpace(os.Getenv(lint.CGOEnabledEnv)) == "0"
}

// cgoOptionalAllowlist parses GO_MK_CGO_OPTIONAL into a set of import paths the
// consumer asserts are safe to build with cgo disabled, for the rare package
// that ships a working pure-Go fallback rather than a stub.
func cgoOptionalAllowlist() map[string]bool {
	allow := map[string]bool{}

	for importPath := range strings.FieldsSeq(os.Getenv(optionalCgoEnv)) {
		allow[importPath] = true
	}

	return allow
}

// cgoStubTargets returns the packages whose build graph the check inspects: the
// release main package when CMD is set, otherwise the whole module.
func cgoStubTargets() []string {
	if cmd := strings.TrimSpace(os.Getenv(lint.CommandEnv)); cmd != "" {
		return []string{cmd}
	}

	return []string{"./..."}
}

// filterCgoRequiringPackages returns the non-stdlib packages that carry cgo
// files and are not allowlisted. These are the packages that stub or break when
// the binary is built with cgo disabled. Standard-library cgo (net, os/user)
// is excluded because it has a real pure-Go fallback.
func filterCgoRequiringPackages(packages []cgoListPackage, allow map[string]bool) []string {
	found := make([]string, 0, len(packages))
	for _, pkg := range packages {
		if pkg.Standard || len(pkg.CgoFiles) == 0 {
			continue
		}

		if allow[pkg.ImportPath] {
			continue
		}

		found = append(found, pkg.ImportPath)
	}

	return found
}

// cgoRequiringPackages lists the build graph of targets and returns the
// non-stdlib cgo packages in it. It lists with CGO_ENABLED=1 so cgo files are
// visible regardless of the ambient setting, and -e so a partial graph still
// reports.
func cgoRequiringPackages(targets []string) ([]string, error) {
	slog.Info("cgo-stub run go list", slog.Int("targets", len(targets)))
	args := append([]string{goListSubcommand, "-e", "-deps", "-json"}, targets...)
	cmd := exec.CommandContext(context.Background(), "go", args...)
	cmd.Env = append(os.Environ(), lint.CGOEnabledEnv+"=1")
	// Keep stdout and stderr separate: `go list` writes the JSON package stream
	// to stdout, but "go: downloading ..." progress and any diagnostics go to
	// stderr. Merging them corrupts the JSON decode when the module cache is cold
	// (a fresh release runner), so decode stdout alone and report stderr only on
	// failure.
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		wrapped := fmt.Errorf(
			"cgo-stub: go list failed: %w: %s",
			err,
			strings.TrimSpace(errOut.String()),
		)
		slog.Error("cgo-stub go list failed", slog.Any("err", wrapped))

		return nil, wrapped
	}

	packages, err := decodeGoListPackages(&out)
	if err != nil {
		return nil, err
	}

	return filterCgoRequiringPackages(packages, cgoOptionalAllowlist()), nil
}

// decodeGoListPackages decodes the stream of JSON objects that `go list -json`
// writes. The stream contains top-level objects. [json.Decoder] reads
// one object at a time. It returns the decoded
// packages or a wrapped error on malformed output.
func decodeGoListPackages(reader io.Reader) ([]cgoListPackage, error) {
	packages := make([]cgoListPackage, 0, cgoPackageCapacity)

	decoder := json.NewDecoder(reader)
	for decoder.More() {
		var pkg cgoListPackage
		if err := decoder.Decode(&pkg); err != nil {
			wrapped := fmt.Errorf("cgo-stub: decode go list output: %w", err)
			slog.Error("cgo-stub decode failed", slog.Any("err", wrapped))

			return nil, wrapped
		}

		packages = append(packages, pkg)
	}

	return packages, nil
}

// runCgoStubCheckStep checks cgo requirements for the active build.
func runCgoStubCheckStep() (report.StepResult, int) {
	return checkrun.CgoStub(cgoDisabled(), cgoStubTargets(), cgoRequiringPackages)
}

// releaseCgoRequiringPackages lists the non-stdlib cgo packages in one release
// binary's own build graph for one release platform. It lists with
// CGO_ENABLED=1 and GOOS/GOARCH forced to the target through platformListEnv,
// the same override checkPlatformStub uses, so a runner that cross-compiles the
// target (a freebsd release built on a linux runner) is judged against the
// target's graph rather than the runner host's.
func releaseCgoRequiringPackages(mainPkg, goos, goarch string) ([]string, error) {
	slog.Info(
		"cgo-stub run go list for release target",
		slog.String("pkg", mainPkg),
		slog.String("goos", goos),
		slog.String("goarch", goarch),
	)
	args := []string{goListSubcommand, "-e", "-deps", "-json", mainPkg}
	cmd := exec.CommandContext(context.Background(), "go", args...)
	cmd.Env = platformListEnv(os.Environ(), goos, goarch)
	// Keep stdout and stderr separate for the same reason cgoRequiringPackages
	// does: a cold module cache writes "go: downloading ..." progress to stderr,
	// which would corrupt the JSON decode if merged into stdout.
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		wrapped := fmt.Errorf(
			"cgo-stub: go list %s for %s/%s failed: %w: %s",
			mainPkg,
			goos,
			goarch,
			err,
			strings.TrimSpace(errOut.String()),
		)
		slog.Error("cgo-stub go list failed", slog.Any("err", wrapped))

		return nil, wrapped
	}

	packages, err := decodeGoListPackages(&out)
	if err != nil {
		return nil, err
	}

	return filterCgoRequiringPackages(packages, cgoOptionalAllowlist()), nil
}

func checkReleaseCgoStub(cfg releaseconfig.Config) error {
	if err := cfg.CheckCGO(releaseCgoRequiringPackages, writeStderr); err != nil {
		slog.Error("check release cgo requirements", slog.Any("err", err))

		return fmt.Errorf("check release cgo requirements: %w", err)
	}

	return nil
}
