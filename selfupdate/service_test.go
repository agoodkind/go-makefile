package selfupdate_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/selfupdate"
)

func TestRenderLaunchdPlistIncludesProgramArguments(t *testing.T) {
	rendered, err := selfupdate.RenderLaunchdPlist(selfupdate.LaunchdServiceOptions{
		Label:       "io.goodkind.go-mk.selfupdate",
		ProgramPath: "/usr/local/bin/go-mk",
		Arguments:   []string{"selfupdate", "watch"},
		PlistPath:   "/tmp/io.goodkind.go-mk.selfupdate.plist",
		LogPath:     "/tmp/go-mk-selfupdate.log",
		RunAtLoad:   true,
		KeepAlive:   true,
	})
	if err != nil {
		t.Fatalf("RenderLaunchdPlist() error: %v", err)
	}

	for _, want := range []string{
		"<string>/usr/local/bin/go-mk</string>",
		"<string>selfupdate</string>",
		"<string>watch</string>",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("launchd plist missing %q\n%s", want, rendered)
		}
	}
}

func TestInstallLaunchdServiceSkipsRestartWhenPlistUnchangedAndLoaded(t *testing.T) {
	commandLog := recordServiceCommands(t, "launchctl")
	tempDir := t.TempDir()
	plistPath := filepath.Join(tempDir, "io.goodkind.demo.plist")
	logPath := filepath.Join(tempDir, "demo.log")
	options := selfupdate.LaunchdServiceOptions{
		Label:       "io.goodkind.demo",
		ProgramPath: "/usr/local/bin/demo",
		PlistPath:   plistPath,
		LogPath:     logPath,
		RunAtLoad:   true,
		KeepAlive:   true,
		Environment: []selfupdate.EnvironmentPair{{Name: "GK_MODE", Value: "test"}},
	}
	rendered, err := selfupdate.RenderLaunchdPlist(options)
	if err != nil {
		t.Fatalf("RenderLaunchdPlist() error: %v", err)
	}

	if err := os.WriteFile(plistPath, []byte(rendered), 0o644); err != nil {
		t.Fatalf("write plist: %v", err)
	}

	var stdout bytes.Buffer
	options.Stdout = &stdout

	err = selfupdate.InstallLaunchdService(options)
	if err != nil {
		t.Fatalf("InstallLaunchdService() error: %v", err)
	}

	calls := readServiceCommands(t, commandLog)
	wantCalls := []string{fmt.Sprintf("launchctl print gui/%d/io.goodkind.demo", os.Getuid())}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}

	if !strings.Contains(stdout.String(), "unchanged and loaded; skipping bootout/bootstrap") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestInstallSystemdUserServiceRestartsWhenUnitChanged(t *testing.T) {
	commandLog := recordServiceCommands(t, "systemctl")
	tempDir := t.TempDir()
	unitPath := filepath.Join(tempDir, "demo.service")
	options := selfupdate.SystemdUserServiceOptions{
		Unit:          "demo.service",
		ProgramPath:   "/usr/local/bin/demo",
		Arguments:     []string{"serve"},
		UnitPath:      unitPath,
		Description:   "Demo Service",
		Documentation: "https://example.invalid/demo",
		Restart:       "always",
		RestartSec:    "5",
		Environment:   []selfupdate.EnvironmentPair{{Name: "GK_MODE", Value: "test"}},
	}
	var stdout bytes.Buffer
	options.Stdout = &stdout

	err := selfupdate.InstallSystemdUserService(options)
	if err != nil {
		t.Fatalf("InstallSystemdUserService() error: %v", err)
	}

	calls := readServiceCommands(t, commandLog)
	wantCalls := []string{
		"systemctl --user daemon-reload",
		"systemctl --user enable demo.service",
		"systemctl --user restart demo.service",
	}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}

	unitBytes, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("ReadFile() unit error: %v", err)
	}

	unit := string(unitBytes)

	for _, want := range []string{
		"Description=Demo Service",
		"Documentation=https://example.invalid/demo",
		"ExecStart=/usr/local/bin/demo serve",
		"Restart=always",
		"RestartSec=5",
		`Environment="GK_MODE=test"`,
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit missing %q\n%s", want, unit)
		}
	}

	if !strings.Contains(stdout.String(), "installed: "+unitPath) {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestParseEnvironmentPairs(t *testing.T) {
	pairs, err := selfupdate.ParseEnvironmentPairs([]string{"GK_MODE=test", "EMPTY="})
	if err != nil {
		t.Fatalf("ParseEnvironmentPairs() error: %v", err)
	}

	wantPairs := []selfupdate.EnvironmentPair{
		{Name: "GK_MODE", Value: "test"},
		{Name: "EMPTY", Value: ""},
	}
	if !slices.Equal(pairs, wantPairs) {
		t.Fatalf("pairs = %#v, want %#v", pairs, wantPairs)
	}
}

func recordServiceCommands(t *testing.T, command string) string {
	t.Helper()
	dir := t.TempDir()
	probe, err := os.ReadFile(filepath.Join("testdata", "record-service.sh"))
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, command), probe, 0o700); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(dir, "commands")
	t.Setenv("SELFUPDATE_TEST_SERVICE_LOG", logPath)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	return logPath
}

func readServiceCommands(t *testing.T, logPath string) []string {
	t.Helper()
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}

	return strings.Split(strings.TrimSuffix(string(log), "\n"), "\n")
}
