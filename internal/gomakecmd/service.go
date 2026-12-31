package gomakecmd

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"goodkind.io/go-makefile/selfupdate"
)

const (
	installBinEnv   = "INSTALL_BIN"
	launchdLabelEnv = "LAUNCHD_LABEL"
	systemdUnitEnv  = "SYSTEMD_UNIT"
)

type serviceTarget string

const (
	serviceCheck     serviceTarget = "service-check"
	serviceInstall   serviceTarget = "service-install"
	serviceUninstall serviceTarget = "service-uninstall"
	serviceRestart   serviceTarget = "service-restart"
	serviceStatus    serviceTarget = "service-status"

	launchctlTool      = "launchctl"
	systemctlTool      = "systemctl"
	serviceStatusLines = 20

	errServiceLabel   sentinelError = "set LAUNCHD_LABEL in the project Makefile"
	errServiceUnit    sentinelError = "set SYSTEMD_UNIT in the project Makefile"
	errServiceTarget  sentinelError = "unknown service target"
	errServiceProgram sentinelError = "set BINARY or INSTALL_BIN in the project Makefile"
)

type projectService struct {
	label    string
	unit     string
	domain   string
	template string
	path     string
	home     string
	logPath  string
	program  string
}

func runMakeService(target string) int {
	home, err := os.UserHomeDir()
	if err != nil {
		return statusFromError(recordOperationError("resolve service home", err))
	}

	service, err := loadProjectService(home)
	if err != nil {
		return statusFromError(err)
	}

	return statusFromError(service.execute(serviceTarget(target)))
}

func loadProjectService(home string) (projectService, error) {
	binary := os.Getenv(makeBinaryEnv)
	program := os.Getenv(installBinEnv)
	if program == "" && binary != "" {
		program = filepath.Join(lintEnvDefault(makeInstallDirEnv, defaultInstallDir()), binary)
	}

	var service projectService
	service.home = home
	service.program = program
	service.logPath = lintEnvDefault(
		"LOG_PATH",
		filepath.Join(home, "Library", "Logs", binary+".log"),
	)
	if runtime.GOOS == darwinOS {
		label := os.Getenv(launchdLabelEnv)
		if label == "" {
			return service, errServiceLabel
		}

		service.label = label
		service.domain = lintEnvDefault("LAUNCHD_DOMAIN", "gui/"+strconv.Itoa(os.Getuid()))
		service.path = lintEnvDefault(
			"LAUNCHD_PLIST",
			filepath.Join(home, "Library", "LaunchAgents", label+".plist"),
		)
		service.template = lintEnvDefault(
			"LAUNCHD_TEMPLATE",
			filepath.Join("packaging", "macos", label+".plist.in"),
		)

		return service, nil
	}

	unit := os.Getenv(systemdUnitEnv)
	if unit == "" {
		return service, errServiceUnit
	}

	dir := lintEnvDefault("SYSTEMD_USER_DIR", filepath.Join(home, ".config", "systemd", "user"))
	service.unit = unit
	service.label = strings.TrimSuffix(unit, filepath.Ext(unit))
	service.path = lintEnvDefault("SYSTEMD_USER_UNIT", filepath.Join(dir, unit))
	service.template = lintEnvDefault(
		"SYSTEMD_TEMPLATE",
		filepath.Join("packaging", "systemd", unit+".in"),
	)

	return service, nil
}

func (service projectService) execute(target serviceTarget) error {
	slog.Info("run project service target", "target", target, "path", service.path)
	switch target {
	case serviceCheck, serviceInstall:
		if !fileExists(service.template) {
			return recordOperationError("service-install: "+service.template, os.ErrNotExist)
		}

		if service.unit != "" {
			if _, err := exec.LookPath(systemctlTool); err != nil {
				return recordOperationError("locate systemctl", err)
			}
		}

		if target == serviceCheck {
			return nil
		}

		return service.install()
	case serviceUninstall:
		return service.uninstall()
	case serviceRestart:
		if service.unit != "" {
			return serviceCommand(systemctlTool, "--user", "restart", service.unit)
		}

		return serviceCommand(launchctlTool, "kickstart", "-k", service.domain+"/"+service.label)
	case serviceStatus:
		return service.status()
	}

	return errServiceTarget
}

func (service projectService) install() error {
	if service.program == "" {
		return errServiceProgram
	}

	body, err := readConfinedFile(service.template)
	if err != nil {
		return recordOperationError("read "+service.template, err)
	}

	renderer := strings.NewReplacer(
		"@@BIN_PATH@@",
		service.program,
		"@@HOME@@",
		service.home,
		"@@LABEL@@",
		service.label,
		"@@LOG_PATH@@",
		service.logPath,
	)
	rendered := renderer.Replace(string(body))

	if service.unit == "" {
		var options selfupdate.LaunchdServiceOptions
		options.ProgramPath = service.program
		options.Label = service.label
		options.Domain = service.domain
		options.PlistPath = service.path
		options.LogPath = service.logPath
		options.Stdout = os.Stdout

		err := selfupdate.InstallLaunchdPlist(options, rendered)

		return recordOperationError("install launchd plist", err)
	}

	var options selfupdate.SystemdUserServiceOptions
	options.ProgramPath = service.program
	options.Unit = service.unit
	options.UnitPath = service.path
	options.Stdout = os.Stdout

	err = selfupdate.InstallSystemdUserUnitFile(options, rendered)

	return recordOperationError("install systemd unit", err)
}

func (service projectService) uninstall() error {
	// A stopped service can still have an installed file.
	if service.unit == "" {
		_ = serviceCommand(launchctlTool, "bootout", service.domain, service.path)
	} else {
		if _, err := exec.LookPath(systemctlTool); err != nil {
			return recordOperationError("locate systemctl", err)
		}

		_ = serviceCommand(systemctlTool, "--user", "disable", "--now", service.unit)
	}

	slog.Info("remove installed service", "path", service.path)
	if err := os.Remove(service.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return recordOperationError("remove installed service", err)
	}

	if service.unit != "" {
		if err := serviceCommand(systemctlTool, "--user", "daemon-reload"); err != nil {
			return err
		}
	}

	writeStdout("removed: " + service.path + "\n")

	return nil
}

func (service projectService) status() error {
	if service.unit != "" {
		err := serviceCommand(systemctlTool, "--user", "status", service.unit, "--no-pager")
		if _, exited := errors.AsType[*exec.ExitError](err); exited {
			return nil
		}

		return err
	}

	slog.Info("query launchd service", "label", service.label)
	name := service.domain + "/" + service.label
	output, err := exec.CommandContext(context.Background(), launchctlTool, "print", name).Output()
	if _, exited := errors.AsType[*exec.ExitError](err); exited {
		writeStdout("not loaded: " + service.label + "\n")

		return nil
	}

	if err != nil {
		return recordOperationError("query launchd service", err)
	}

	lines := strings.SplitAfterN(string(output), "\n", serviceStatusLines+1)
	writeStdout(strings.Join(lines[:min(len(lines), serviceStatusLines)], ""))

	return nil
}

func serviceCommand(name string, args ...string) error {
	slog.Info("run service manager", "command", name, "args", args)
	command := exec.CommandContext(context.Background(), name, args...)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr

	return recordOperationError(name+" "+args[0], command.Run())
}
