package gomakecmd

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"text/template"

	gomakefile "goodkind.io/go-makefile"
	"goodkind.io/go-makefile/internal/version"
)

//go:embed bundle/go.mk.tmpl
var makeRulesTemplate string

type bundledGoCommandSpec struct {
	Prefix         string
	DefaultTargets string
}

type bundledGoMKData struct {
	TestAndScanCommands []bundledGoCommandSpec
	DeadcodeCommands    []bundledGoCommandSpec
}

var bundledGoMKSchema = bundledGoMKData{
	TestAndScanCommands: []bundledGoCommandSpec{
		{Prefix: "GO_TEST", DefaultTargets: allGoPackages},
		{Prefix: "GO_VET", DefaultTargets: allGoPackages},
		{Prefix: "GOVULNCHECK", DefaultTargets: allGoPackages},
	},
	DeadcodeCommands: []bundledGoCommandSpec{
		{Prefix: "DEADCODE", DefaultTargets: allGoPackages},
	},
}

func renderBundledGoMK() ([]byte, error) {
	tmpl := template.New("bundle/go.mk.tmpl").Delims("[[", "]]").Option("missingkey=error")
	tmpl, err := tmpl.Parse(makeRulesTemplate)
	if err != nil {
		return nil, recordOperationError("parse bundled go.mk template", err)
	}

	var rendered bytes.Buffer
	if err := tmpl.Execute(&rendered, bundledGoMKSchema); err != nil {
		return nil, recordOperationError("render bundled go.mk template", err)
	}

	return rendered.Bytes(), nil
}

const bundleLintConfig = "golangci.yml"

const errUnknownModule sentinelError = "unsupported GO_MK_MODULES entry"

func runProvisionBundle() int {
	return statusFromError(provisionBundle(loadProvisionConfig()))
}

func provisionBundle(cfg provisionConfig) error {
	slog.Info("install bundled Make rules", slog.Any("modules", cfg.modules))
	if err := ensureMakeDir(); err != nil {
		return err
	}

	unlock, err := acquireProvisionLock()
	if err != nil {
		return err
	}
	defer unlock()

	for _, module := range cfg.modules {
		if !slices.Contains([]string{"go-build.mk", "go-release.mk", "go-service.mk"}, module) {
			return commandError{
				kind:    errUnknownModule,
				message: fmt.Sprintf("%s: %s", errUnknownModule, module),
			}
		}
	}

	// A cached archive validator must never validate files from a release.
	if !cfg.provisioned {
		if err := os.Remove(provisionStateFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return recordOperationError("clear source archive state", err)
		}
	}

	for _, name := range []string{
		bundleLintConfig,
		"notices.txt",
		provisionSelfAsset,
		"go-build.mk",
		"go-release.mk",
	} {
		body, readErr := gomakefile.Assets.ReadFile(name)
		if readErr != nil {
			return recordOperationError("read release asset", readErr)
		}

		if err := publishBundleFile(name, body, cfg.provisioned); err != nil {
			return err
		}
	}

	if !cfg.provisioned {
		if revision := bundleRevision(); revision != "" {
			if err := publishBundleFile(".go-mk-commit", []byte(revision+"\n"), false); err != nil {
				return err
			}
		} else if err := os.Remove(
			provisionCommitFile(),
		); err != nil && !errors.Is(err, os.ErrNotExist) {
			return recordOperationError("clear stale release commit", err)
		}
	}

	makeRules, err := renderBundledGoMK()
	if err != nil {
		return err
	}

	// A direct include must keep the file that starts the next upgrade.
	if os.Getenv(bootstrapDirectModeEnv) == "1" {
		if err := publishBundleFile("direct.mk", makeRules, cfg.provisioned); err != nil {
			return err
		}

		writeStdout("bundle\n")

		return nil
	}

	return publishBundleFile("go.mk", makeRules, cfg.provisioned)
}

// The release linker stamps the short commit. CI verifies the full revision.
func bundleRevision() string {
	if commitIDPattern.MatchString(version.Commit) {
		return version.Commit
	}

	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && strings.HasPrefix(setting.Value, version.Commit) &&
				commitIDPattern.MatchString(setting.Value) {
				return setting.Value
			}
		}
	}

	return ""
}

// Preserve modification times when Make parses the same rules again.
func publishBundleFile(name string, body []byte, offline bool) error {
	path := filepath.Join(activeMakeDir(), name)
	mode := os.FileMode(workspaceFileMode)
	if name == provisionSelfAsset {
		mode = workspaceExecutableMode
	}

	info, err := os.Lstat(path)
	if err == nil && info.Mode().IsRegular() {
		current, readErr := os.ReadFile(path)
		if readErr != nil {
			return recordOperationError("read cached release file", readErr)
		}

		// Online runs rewrite a cached file when its permissions do not match (such as
		// mode 0600 from an older release). Offline runs refuse to write files, so they
		// accept matching bytes instead of failing on stale permissions.
		if bytes.Equal(current, body) && (offline || info.Mode().Perm() == mode) {
			return nil
		}
	}

	if offline {
		return commandError{
			kind:    errMissingProvisionedAsset,
			message: "go-mk: missing or outdated " + path + ". Run make once online.",
		}
	}

	slog.Info("install bundled asset", slog.String("path", path))

	return writeAtomicFile(path, body, mode)
}
