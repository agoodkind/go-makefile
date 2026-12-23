package gomakecmd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestServiceTargetsKeepAnUnchangedDaemonRunning(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "service home")
	file := filepath.Join(root, "installed service")
	template := filepath.Join(root, "template")
	log := filepath.Join(root, "calls")
	program := filepath.Join(root, "bin", "widget")
	logPath := filepath.Join(root, "logs", "widget.log")
	manager := "systemctl"
	reload := "systemctl --user restart widget.service"
	check := "systemctl --user is-active widget.service"
	if runtime.GOOS == "darwin" {
		manager = "launchctl"
		reload = "launchctl bootstrap gui/123 " + file
		check = "launchctl print gui/123/widget"
	}

	probe := filepath.Join(
		gomk.TestRepositoryRoot(t),
		"selfupdate",
		"testdata",
		"record-service.sh",
	)
	if err := gomk.CopyFixtureFile(probe, filepath.Join(root, manager)); err != nil {
		t.Fatal(err)
	}

	// Only the recording script and its interpreter can run in the test home.
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(bash, filepath.Join(root, "bash")); err != nil {
		t.Fatal(err)
	}

	gomk.WriteFixtureFile(t, template, "@@BIN_PATH@@|@@HOME@@|@@LABEL@@|@@LOG_PATH@@\n")
	env := gomk.TestTestProcessEnvironment(map[string]string{
		"PATH":                        root,
		"HOME":                        root,
		"BINARY":                      "widget",
		"CMD":                         ".",
		"GO_MK_MODULES":               "go-build.mk go-service.mk",
		"INSTALL_DIR":                 filepath.Dir(program),
		"LOG_PATH":                    logPath,
		"LAUNCHD_LABEL":               "widget",
		"LAUNCHD_DOMAIN":              "gui/123",
		"LAUNCHD_PLIST":               file,
		"LAUNCHD_TEMPLATE":            template,
		"SYSTEMD_UNIT":                "widget.service",
		"SYSTEMD_TEMPLATE":            template,
		"SYSTEMD_USER_UNIT":           file,
		"SELFUPDATE_TEST_SERVICE_LOG": log,
	})
	run := func(target string) {
		t.Helper()
		command := exec.Command(gomk.BuiltTestEngine(t), "make", target)
		command.Dir = root
		command.Env = env
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", target, err, output)
		}
	}

	run("service-install")
	run("service-install")
	gomk.AssertFixtureFileText(t, file, program+"|"+root+"|widget|"+logPath+"\n")
	calls := gomk.ReadFixtureFile(t, log)
	if strings.Count(calls, reload) != 1 || !strings.Contains(calls, check) {
		t.Fatalf("expected one service start and a state check, got:\n%s", calls)
	}

	run("service-uninstall")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("service-uninstall left its service file or failed to inspect it: %v", err)
	}
}
