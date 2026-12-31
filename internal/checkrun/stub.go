package checkrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sort"
	"strings"

	"goodkind.io/go-makefile/internal/report"
)

const optionalPlatformStubEnv = "GO_MK_PLATFORM_STUB_OPTIONAL"

const (
	minimumStubPlatforms   = 2
	initialPackageCapacity = 64
)

var (
	errCgoRequired           = errors.New("CGO_ENABLED=0 but the build graph requires cgo")
	errMalformedStubPlatform = errors.New("platform-stub: malformed platform")
	errStubPlatformSplit     = errors.New(
		"first-party package(s) compile cgo on some release platforms and a pure-Go sibling on others",
	)
)

// CgoStub checks dependencies when cgo is disabled.
//
// A package that requires cgo fails the check and marks a rule violation.
// An error from package discovery fails the check on its own.
//
//	CgoStub(true, []string{"./cmd/app"}, requiringPackages)
//	// Result: a failed cgo-stub check when app requires go-sqlite3.
func CgoStub(
	disabled bool,
	targets []string,
	requiringPackages func([]string) ([]string, error),
) (report.StepResult, int) {
	const name = "cgo-stub"
	if !disabled {
		return stubCheckStep(name, nil)
	}

	packages, err := requiringPackages(targets)
	if err != nil || len(packages) == 0 {
		return stubCheckStep(name, err)
	}

	MarkQualityViolation()

	return stubCheckStep(
		name,
		fmt.Errorf(
			"%w: %s. "+
				"Building these with cgo disabled ships a stubbed or non-functional binary. "+
				"Enable cgo (pass cgo: true to the release workflow, or set CGO_ENABLED=1), "+
				"or list a package in GO_MK_CGO_OPTIONAL when its pure-Go fallback is intended",
			errCgoRequired,
			strings.Join(packages, ", "),
		),
	)
}

// PlatformStub finds packages with cgo on only some release platforms.
//
// GO_MK_PLATFORM_STUB_OPTIONAL allows packages with a deliberate split.
//
//	PlatformStub([]string{"linux/amd64"}, environment)
//	// Result: exit status 0 because a single platform cannot have a split.
func PlatformStub(
	platforms []string,
	environment func([]string, string, string) []string,
) (report.StepResult, int) {
	const name = "platform-stub"
	if len(platforms) < minimumStubPlatforms {
		return stubCheckStep(name, nil)
	}

	presence := map[string]*platformCgoPresence{}

	for _, platform := range platforms {
		goos, goarch, ok := strings.Cut(platform, "/")
		if !ok {
			return stubCheckStep(
				name,
				fmt.Errorf("%w %q (want os/arch)", errMalformedStubPlatform, platform),
			)
		}

		packages, err := firstPartyPackages(goos, goarch, environment)
		if err != nil {
			return stubCheckStep(name, err)
		}

		recordPlatformPresence(presence, packages)
	}

	flagged := flagPlatformSplitPackages(presence, platformStubAllowlist())
	if len(flagged) == 0 {
		return stubCheckStep(name, nil)
	}

	MarkQualityViolation()

	return stubCheckStep(
		name,
		fmt.Errorf(
			"%w: %s. "+
				"Every platform without the cgo build gets a silently non-functional implementation. "+
				"Provide a real implementation for every release platform, "+
				"or list the package in GO_MK_PLATFORM_STUB_OPTIONAL when the split is deliberate",
			errStubPlatformSplit,
			strings.Join(flagged, ", "),
		),
	)
}

func stubCheckStep(name string, err error) (report.StepResult, int) {
	if err == nil {
		return report.StepResult{
			Name:        name,
			Status:      report.StatusOK,
			Note:        "",
			Findings:    nil,
			Remediation: "",
		}, 0
	}

	return report.StepResult{
		Name:        name,
		Status:      report.StatusFailed,
		Note:        "",
		Remediation: "",
		Findings:    strings.Split(strings.TrimSuffix(err.Error(), "\n"), "\n"),
	}, 1
}

// platformListPackage describes which Go and cgo files each platform
// can build. The fields match the output of go list -json.
type platformListPackage struct {
	ImportPath string   `json:"ImportPath"`
	Standard   bool     `json:"Standard"`
	GoFiles    []string `json:"GoFiles"`
	CgoFiles   []string `json:"CgoFiles"`
}

// platformCgoPresence records, across the compared platforms, whether a package
// is present as a cgo build on at least one and as a non-cgo build on at least
// one other. Both true is the platform-stub pattern.
type platformCgoPresence struct {
	withCgo    bool
	withoutCgo bool
}

// platformStubAllowlist parses GO_MK_PLATFORM_STUB_OPTIONAL into a set of
// first-party import paths a consumer asserts are a deliberate platform split.
func platformStubAllowlist() map[string]bool {
	allow := map[string]bool{}

	for importPath := range strings.FieldsSeq(os.Getenv(optionalPlatformStubEnv)) {
		allow[importPath] = true
	}

	return allow
}

// firstPartyPackages lists the module's source files for one platform.
// The command enables cgo and asks Go to report files even when loading fails.
func firstPartyPackages(
	goos string,
	goarch string,
	environment func([]string, string, string) []string,
) ([]platformListPackage, error) {
	slog.Info("platform-stub run go list", slog.String("goos", goos), slog.String("goarch", goarch))
	cmd := exec.CommandContext(context.Background(), "go", "list", "-e", "-json", "./...")
	cmd.Env = environment(os.Environ(), goos, goarch)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		wrapped := fmt.Errorf(
			"platform-stub: go list %s/%s failed: %w: %s",
			goos,
			goarch,
			err,
			strings.TrimSpace(errBuf.String()),
		)
		slog.Error("platform-stub go list failed", slog.Any("err", wrapped))

		return nil, wrapped
	}

	return decodePlatformPackages(&out)
}

// decodePlatformPackages decodes the concatenated JSON objects `go list -json`
// writes, the same stream shape the cgo-stub check reads.
func decodePlatformPackages(reader *bytes.Buffer) ([]platformListPackage, error) {
	packages := make([]platformListPackage, 0, initialPackageCapacity)

	decoder := json.NewDecoder(reader)
	for decoder.More() {
		var pkg platformListPackage
		if err := decoder.Decode(&pkg); err != nil {
			wrapped := fmt.Errorf("platform-stub: decode go list output: %w", err)
			slog.Error("platform-stub decode failed", slog.Any("err", wrapped))

			return nil, wrapped
		}

		packages = append(packages, pkg)
	}

	return packages, nil
}

// recordPlatformPresence folds one platform's package listing into the running
// presence map. A package with no matched files is absent on that platform and
// contributes nothing; a package built with cgo files sets withCgo, otherwise
// withoutCgo.
func recordPlatformPresence(
	presence map[string]*platformCgoPresence,
	packages []platformListPackage,
) {
	for _, pkg := range packages {
		if pkg.Standard {
			continue
		}

		if len(pkg.GoFiles)+len(pkg.CgoFiles) == 0 {
			continue
		}

		state := presence[pkg.ImportPath]
		if state == nil {
			state = &platformCgoPresence{withCgo: false, withoutCgo: false}
			presence[pkg.ImportPath] = state
		}

		if len(pkg.CgoFiles) > 0 {
			state.withCgo = true
		} else {
			state.withoutCgo = true
		}
	}
}

// flagPlatformSplitPackages sorts packages that mix cgo and pure Go
// across platforms. It skips allowlisted packages.
func flagPlatformSplitPackages(
	presence map[string]*platformCgoPresence,
	allow map[string]bool,
) []string {
	flagged := make([]string, 0, len(presence))
	for importPath, state := range presence {
		if allow[importPath] {
			continue
		}

		if state.withCgo && state.withoutCgo {
			flagged = append(flagged, importPath)
		}
	}

	sort.Strings(flagged)

	return flagged
}
