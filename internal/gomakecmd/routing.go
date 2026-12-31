package gomakecmd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/google/shlex"
)

const disableAutoShadowEnv = "GO_MK_WORKSPACE_NO_AUTOSHADOW"

const workspaceUseEnv = "GO_MK_WORKSPACE_USE"

func runMakeWorkspace() int {
	root, err := os.Getwd()
	if err != nil {
		return statusFromError(recordOperationError("locate workspace root", err))
	}

	declared, err := shlex.Split(os.Getenv(workspaceUseEnv))
	if err != nil {
		return statusFromError(recordOperationError("parse "+workspaceUseEnv, err))
	}

	return statusFromError(prepareWorkspace(root, declared))
}

func prepareWorkspace(root string, declared []string) error {
	path := filepath.Join(root, goWorkspaceFilename)
	_, err := os.Stat(path)
	if err == nil {
		return pruneWorkspace(path, declared)
	}

	if !errors.Is(err, os.ErrNotExist) {
		return recordOperationError("inspect go.work", err)
	}

	if len(declared) > 0 {
		writeStdout("go-mk-workspace: creating go.work (use " + strings.Join(declared, " ") + ")\n")

		return initWorkspace(path, declared)
	}

	inherited, err := goEnvPath("GOWORK")
	if err != nil {
		return err
	}

	if inherited == "" || inherited == "off" || strings.HasPrefix(inherited, root+"/") {
		return nil
	}

	// A nested checkout may sit outside the parent workspace's module list.
	slog.Info("check parent workspace coverage", "workspace", inherited)
	command := exec.CommandContext(context.Background(), "go", goListSubcommand, allGoPackages)
	output, listErr := command.CombinedOutput()
	if listErr == nil {
		return nil
	}

	slog.Warn("go list failed in parent workspace", "err", listErr, "output", string(output))
	if os.Getenv(disableAutoShadowEnv) != "" {
		writeStdout(
			"go-mk-workspace: inherited go.work at " + inherited +
				" does not cover this module. Run 'go work init .' or set GOWORK=off\n",
		)

		return nil
	}

	writeStdout(
		"go-mk-workspace: shadowing inherited go.work (" + inherited +
			") with local 'go work init .'\n",
	)

	return initWorkspace(path, []string{"."})
}

func pruneWorkspace(path string, declared []string) error {
	slog.Info("read local workspace", "workspace", path)
	command := exec.CommandContext(context.Background(), "go", "work", "edit", "-json", path)
	command.Stderr = os.Stderr
	command.Env = append(os.Environ(), "GOWORK="+path)
	body, err := command.Output()
	if err != nil {
		return recordOperationError("inspect local workspace modules", err)
	}

	var workspace struct {
		Use []struct {
			DiskPath string `json:"DiskPath"`
		} `json:"Use"`
	}
	if err := json.Unmarshal(body, &workspace); err != nil {
		return recordOperationError("read go work edit output", err)
	}

	// A generator may create a declared module after this command runs.
	keep := make(map[string]bool, len(declared))
	for _, module := range declared {
		keep[filepath.Clean(module)] = true
	}

	var drops []string

	for _, use := range workspace.Use {
		module := use.DiskPath
		if keep[filepath.Clean(module)] {
			continue
		}

		_, statErr := os.Stat(filepath.Join(module, goModuleFilename))
		if statErr == nil {
			continue
		}

		if !errors.Is(statErr, os.ErrNotExist) {
			return recordOperationError("inspect workspace module", statErr)
		}

		writeStdout("go-mk-workspace: dropping " + module + " from go.work (missing go.mod)\n")
		drops = append(drops, "-dropuse="+module)
	}

	if len(drops) == 0 {
		return nil
	}

	args := append([]string{"work", "edit"}, drops...)

	return runProcess("go", args, []string{"GOWORK=" + path})
}

func initWorkspace(path string, modules []string) error {
	args := append([]string{"work", "init", "--"}, modules...)

	return runProcess("go", args, []string{"GOWORK=" + path})
}
