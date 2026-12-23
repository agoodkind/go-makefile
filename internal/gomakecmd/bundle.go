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

	gomakefile "goodkind.io/go-makefile"
	"goodkind.io/go-makefile/internal/version"
)

//go:embed bundle/go.mk
var makeRules []byte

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
		if err := os.Remove(provisionStatePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return recordOperationError("clear source archive state", err)
		}
	}

	for _, name := range []string{bundleLintConfig, "notices.txt", provisionSelfAsset} {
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
			provisionCommitPath,
		); err != nil && !errors.Is(err, os.ErrNotExist) {
			return recordOperationError("clear stale release commit", err)
		}
	}

	// A direct include must keep the file that starts the next upgrade.
	if os.Getenv("_GO_MK_DIRECT") == "1" {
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
	path := filepath.Join(makeDir, name)
	info, err := os.Lstat(path)
	if err == nil && info.Mode().IsRegular() {
		current, readErr := os.ReadFile(path)
		if readErr != nil {
			return recordOperationError("read cached release file", readErr)
		}

		if bytes.Equal(current, body) {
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
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return recordOperationError("create asset directory", err)
	}

	temp, err := os.CreateTemp(filepath.Dir(path), ".asset-*")
	if err != nil {
		return recordOperationError("stage release asset", err)
	}

	defer func() { _ = os.Remove(temp.Name()) }()
	_, writeErr := temp.Write(body)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return recordOperationError("write release asset", err)
	}

	if name == provisionSelfAsset {
		if err := os.Chmod(temp.Name(), 0o755); err != nil {
			return recordOperationError("mark bootstrap helper executable", err)
		}
	}

	return recordOperationError("install release asset", os.Rename(temp.Name(), path))
}
