package installer_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostedScriptSkipsReleaseThatIsAlreadyInstalled(t *testing.T) {
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	binDir := filepath.Join(t.TempDir(), "bin")
	downloadLog := filepath.Join(t.TempDir(), "downloads")
	install := func(version string, wantDownloads int) string {
		t.Helper()

		command := exec.Command(
			"bash",
			filepath.Join("..", "..", "install.sh"),
			"--repo",
			"owner/tool",
			"--binary",
			"tool",
			"--bin-dir",
			binDir,
			"--version",
			version,
			"--",
			"configure",
			"--force",
		)
		command.Env = append(
			os.Environ(),
			"PATH="+filepath.Join(testdata, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
			"FAKE_INSTALLER_DIR="+testdata,
			"FAKE_DOWNLOAD_LOG="+downloadLog,
		)

		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("install %s: %v\n%s", version, err, output)
		}

		downloads, err := os.ReadFile(downloadLog)
		if err != nil {
			t.Fatal(err)
		}

		if got := bytes.Count(downloads, []byte("\n")); got != wantDownloads {
			t.Fatalf("install %s: %d total downloads, want %d", version, got, wantDownloads)
		}

		return string(output)
	}

	// Each full install downloads the installer archive and its checksums.
	install("v1", 2)

	output := install("v1", 2)
	if !strings.Contains(output, "already installed: ") ||
		!strings.Contains(output, "ran: configure --force") {
		t.Fatalf("repeated install output = %q", output)
	}

	install("v2", 4)

	installed := filepath.Join(binDir, "tool")
	if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	install("v2", 6)
}

func TestHostedScriptVerifiesSignedOutInstall(t *testing.T) {
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", filepath.Join(testdata, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_INSTALLER_DIR", testdata)
	t.Setenv("FAKE_DOWNLOAD_LOG", filepath.Join(t.TempDir(), "downloads"))
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	binDir := t.TempDir()
	args := []string{
		filepath.Join("..", "..", "install.sh"),
		"--repo",
		"owner/tool",
		"--binary",
		"tool",
		"--bin-dir",
		binDir,
	}

	t.Setenv("FAKE_BUNDLE", "rejected")
	if output, err := exec.CommandContext(
		t.Context(),
		"bash",
		args...,
	).CombinedOutput(); err == nil || !bytes.Contains(output, []byte("rejected test attestation")) {
		t.Fatalf("expected attestation rejection: %v\n%s", err, output)
	}

	if _, err := os.Stat(filepath.Join(binDir, "tool")); !os.IsNotExist(err) {
		t.Fatalf("expected absent binary after rejection, got %v", err)
	}

	t.Setenv("FAKE_BUNDLE", "valid")
	args = append(args, "--require-attestation")
	output, err := exec.CommandContext(t.Context(), "bash", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("signed-out install: %v\n%s", err, output)
	}

	if _, err := os.Stat(filepath.Join(binDir, "tool")); err != nil {
		t.Fatalf("missing tool after verified install: %v", err)
	}
}
