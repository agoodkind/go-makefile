package gomakecmd_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestResolveBinRebuildsWhenSourceNewer(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, ".make", "go-mk")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	if err := os.WriteFile(output, []byte("stale"), 0o755); err != nil {
		t.Fatalf("write stale binary: %v", err)
	}

	staleTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(output, staleTime, staleTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	repo := t.TempDir()
	cmdDir := filepath.Join(repo, "cmd", "go-mk")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatalf("mkdir cmd: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(cmdDir, "main.go"),
		[]byte("package main\nfunc main() {}\n"),
		0o644,
	); err != nil {
		t.Fatalf("write source: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(repo, "go.mod"),
		[]byte("module example.invalid/engine\ngo 1.25\n"),
		0o644,
	); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	t.Setenv("GO_MK_BIN", "")
	t.Setenv("_GO_MK_ROOT", dir)
	t.Setenv("GO_MK_ROOT", "")
	t.Setenv("GO_MK_BUILD_REPO", repo)
	t.Setenv("GO_MK_BUILD_PKG", "./cmd/go-mk")

	if err := gomk.TestResolveEngineBinary(); err != nil {
		t.Fatalf("resolveEngineBinary: %v", err)
	}

	info, err := os.Stat(output)
	if err != nil {
		t.Fatalf("stat rebuilt binary: %v", err)
	}

	if info.Size() == int64(len("stale")) {
		t.Fatalf("cached binary still %d bytes, want a rebuilt go-mk", info.Size())
	}

	if info.ModTime().Equal(staleTime) {
		t.Fatal("cached binary mtime unchanged, want a rebuild from GO_MK_BUILD_REPO")
	}
}

func TestResolveEngineBinaryFailsLoudlyWhenReleaseUnavailable(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, ".make", "go-mk")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	before := []byte("existing-go-mk")
	if err := os.WriteFile(output, before, 0o755); err != nil {
		t.Fatalf("write existing binary: %v", err)
	}

	var sawFeedRequest atomic.Bool
	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/agoodkind/go-makefile/releases.atom" {
				sawFeedRequest.Store(true)
			}

			http.NotFound(writer, request)
		}),
	)
	t.Cleanup(server.Close)

	t.Setenv("GO_MK_BIN", "")
	t.Setenv("GO_MK_BUILD_REPO", "")
	t.Setenv("_GO_MK_ROOT", dir)
	t.Setenv("GO_MK_ROOT", "")
	t.Setenv("GO_MK_API_REPO", "")
	t.Setenv("GO_MK_RELEASE_BASE_URL", server.URL)

	err := gomk.TestResolveEngineBinary()
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("resolveEngineBinary err = %v, want non-nil error containing 404", err)
	}

	if !sawFeedRequest.Load() {
		t.Fatal("release lookup did not request /agoodkind/go-makefile/releases.atom")
	}

	after, readErr := os.ReadFile(output)
	if readErr != nil {
		t.Fatalf("read existing binary: %v", readErr)
	}

	if !bytes.Equal(before, after) {
		t.Fatal("failed release lookup altered existing .make/go-mk")
	}
}

func TestShellScriptsDownloadAndVerifyGoMkRelease(t *testing.T) {
	stubBody := []byte(
		`#!/bin/sh
case "$1" in
    -flags)
        printf 'Name: provision\nName: resolve-bin\nName: validate-make\nName: write-batch\n'
        exit 0
        ;;
    provision|validate-make)
        exit 0
        ;;
    *)
        exit 1
        ;;
esac
`,
	)
	archiveBytes, digest := buildTestReleaseArchive(t, stubBody)
	assetName := fmt.Sprintf("go-mk_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	checksums := fmt.Sprintf("%s  %s\n", digest, assetName)
	server := newTestReleaseServer(t, assetName, archiveBytes, checksums, false)
	repoRoot := gomk.TestRepoRootForTest(t)

	t.Run(
		"go-mk-bootstrap.sh",
		func(t *testing.T) {
			dir := t.TempDir()
			scriptPath := filepath.Join(repoRoot, "scripts", "go-mk-bootstrap.sh")
			command := exec.Command("bash", scriptPath)
			command.Dir = dir
			command.Env = gomk.TestTestProcessEnvironment(map[string]string{
				"GO_MK_API_REPO":         "agoodkind/go-makefile",
				"GO_MK_RELEASE_BASE_URL": server.URL,
			})
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("go-mk-bootstrap.sh failed: %v\n%s", err, output)
			}

			assertInstalledStubBinary(t, filepath.Join(dir, ".make", "go-mk"), stubBody)
		},
	)

	t.Run(
		"go-mk-bin.sh validate-make",
		func(t *testing.T) {
			dir := t.TempDir()
			scriptPath := filepath.Join(repoRoot, "scripts", "go-mk-bin.sh")
			command := exec.Command("bash", scriptPath, "validate-make")
			command.Dir = dir
			command.Env = gomk.TestTestProcessEnvironment(map[string]string{
				"_GO_MK_ROOT":            dir,
				"GO_MK_API_REPO":         "agoodkind/go-makefile",
				"GO_MK_RELEASE_BASE_URL": server.URL,
			})
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("go-mk-bin.sh validate-make failed: %v\n%s", err, output)
			}

			if !strings.Contains(string(output), "__GO_MK_VALIDATE_EXIT_0") {
				t.Fatalf("missing validation exit marker in output:\n%s", output)
			}

			assertInstalledStubBinary(t, filepath.Join(dir, ".make", "go-mk"), stubBody)
		},
	)
}

func TestShellScriptsFailLoudlyOnReleaseVerificationErrors(t *testing.T) {
	stubBody := []byte("#!/bin/sh\nexit 0\n")
	archiveBytes, _ := buildTestReleaseArchive(t, stubBody)
	assetName := fmt.Sprintf("go-mk_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	badChecksums := fmt.Sprintf("%s  %s\n", strings.Repeat("0", 64), assetName)
	repoRoot := gomk.TestRepoRootForTest(t)

	failureCases := []struct {
		name      string
		checksums string
		notFound  bool
	}{
		{
			name:      "checksum mismatch",
			checksums: badChecksums,
			notFound:  false,
		},
		{
			name:      "latest release 404",
			checksums: badChecksums,
			notFound:  true,
		},
	}

	scriptCases := []struct {
		name string
		args []string
	}{
		{
			name: "go-mk-bootstrap.sh",
			args: []string{filepath.Join(repoRoot, "scripts", "go-mk-bootstrap.sh")},
		},
		{
			name: "go-mk-bin.sh",
			args: []string{filepath.Join(repoRoot, "scripts", "go-mk-bin.sh"), "validate-make"},
		},
	}

	for _, failureCase := range failureCases {
		checksums := failureCase.checksums
		notFound := failureCase.notFound
		server := newTestReleaseServer(t, assetName, archiveBytes, checksums, notFound)

		for _, scriptCase := range scriptCases {
			t.Run(
				failureCase.name+"/"+scriptCase.name,
				func(t *testing.T) {
					dir := t.TempDir()
					command := exec.Command("bash", scriptCase.args...)
					command.Dir = dir
					command.Env = gomk.TestTestProcessEnvironment(map[string]string{
						"_GO_MK_ROOT":            dir,
						"GO_MK_API_REPO":         "agoodkind/go-makefile",
						"GO_MK_RELEASE_BASE_URL": server.URL,
					})
					output, err := command.CombinedOutput()
					if err == nil {
						t.Fatalf("%s unexpectedly succeeded:\n%s", scriptCase.name, output)
					}

					_, statErr := os.Lstat(filepath.Join(dir, ".make", "go-mk"))
					if !errors.Is(statErr, os.ErrNotExist) {
						t.Fatalf(".make/go-mk stat err = %v, want not exist after failure", statErr)
					}
				},
			)
		}
	}
}

func buildTestReleaseArchive(t *testing.T, binaryBytes []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gzWriter := gzip.NewWriter(&buf)
	tarWriter := tar.NewWriter(gzWriter)
	header := &tar.Header{
		Name:     "go-mk",
		Mode:     0o755,
		Size:     int64(len(binaryBytes)),
		Typeflag: tar.TypeReg,
	}
	if err := tarWriter.WriteHeader(header); err != nil {
		t.Fatalf("write tar header: %v", err)
	}

	if _, err := tarWriter.Write(binaryBytes); err != nil {
		t.Fatalf("write tar body: %v", err)
	}

	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}

	if err := gzWriter.Close(); err != nil {
		t.Fatalf("close gzip writer: %v", err)
	}

	archiveBytes := buf.Bytes()
	sum := sha256.Sum256(archiveBytes)

	return archiveBytes, hex.EncodeToString(sum[:])
}

func newTestReleaseServer(
	t *testing.T,
	assetName string,
	archiveBytes []byte,
	checksumsBody string,
	latestNotFound bool,
) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch request.URL.Path {
			case "/agoodkind/go-makefile/releases/latest":
				if latestNotFound {
					http.NotFound(writer, request)

					return
				}

				const tagPath = "/agoodkind/go-makefile/releases/tag/v-test"
				http.Redirect(writer, request, tagPath, http.StatusFound)
			case "/agoodkind/go-makefile/releases/download/v-test/checksums.txt":
				_, _ = writer.Write([]byte(checksumsBody))
			case "/agoodkind/go-makefile/releases/download/v-test/" + assetName:
				_, _ = writer.Write(archiveBytes)
			default:
				http.NotFound(writer, request)
			}
		}),
	)
	t.Cleanup(server.Close)

	return server
}

func assertInstalledStubBinary(t *testing.T, path string, wantBody []byte) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}

	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("%s is a symlink, want regular file", path)
	}

	if !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		t.Fatalf("%s mode = %v, want executable regular file", path, info.Mode())
	}

	gotBody, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	if !bytes.Equal(gotBody, wantBody) {
		t.Fatalf("%s contents mismatch", path)
	}
}
