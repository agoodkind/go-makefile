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
