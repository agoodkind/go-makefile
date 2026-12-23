package gomakecmd_test

import (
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

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func seedReleaseEngine(t *testing.T, dir, body string) {
	t.Helper()
	writeAsset(t, dir, "go-mk", body)
	if err := os.Chmod(filepath.Join(dir, ".make", "go-mk"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func runBootstrapRelease(t *testing.T, dir string, env map[string]string) (string, error) {
	t.Helper()

	script := filepath.Join(gomk.TestRepositoryRoot(t), "scripts", "go-mk-bootstrap.sh")
	cmd := exec.Command("bash", script)
	cmd.Dir = dir
	cmd.Env = gomk.TestTestProcessEnvironment(env)
	output, err := cmd.CombinedOutput()

	return string(output), err
}

func TestBootstrapReleaseUpdatesCachedEngine(t *testing.T) {
	t.Parallel()

	stub := gomk.ReadFixtureFile(t, "testdata/release-engine.sh")
	old := strings.Replace(stub, "VERSION=v-test", "VERSION=v-old", 1)
	archive, digest := buildTestReleaseArchive(t, []byte(stub))
	asset := fmt.Sprintf("go-mk_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	wrongVersion, wrongDigest := buildTestReleaseArchive(t, []byte(old))

	for _, test := range []struct {
		name    string
		archive []byte
		digest  string
		missing bool
		want    string
	}{
		{"upgrade", archive, digest, false, "v-test"},
		{"invalid checksum", archive, strings.Repeat("0", 64), false, "v-old"},
		{"wrong version", wrongVersion, wrongDigest, false, "v-old"},
		{"unavailable", archive, digest, true, "v-old"},
	} {
		t.Run(
			test.name,
			func(t *testing.T) {
				dir := t.TempDir()
				seedReleaseEngine(t, dir, old)
				checksums := test.digest + "  " + asset + "\n"
				server := newTestReleaseServer(t, asset, test.archive, checksums, test.missing)
				output, err := runBootstrapRelease(
					t,
					dir,
					map[string]string{
						"GO_MK_RELEASE_BASE_URL": server.URL,
					},
				)
				if err != nil || !strings.HasSuffix(output, test.want+" provision-bundle\n") {
					t.Fatalf("expected bundled release %s: %v\n%s", test.want, err, output)
				}
			},
		)
	}
}

func TestBootstrapReleaseReusesCurrentAndOfflineEngines(t *testing.T) {
	t.Parallel()

	var requests atomic.Int32
	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			requests.Add(1)
			http.Redirect(writer, request, "/releases/tag/v-test", http.StatusFound)
		}),
	)
	t.Cleanup(server.Close)

	dir := t.TempDir()
	env := map[string]string{"GO_MK_RELEASE_BASE_URL": server.URL}
	env["GO_MK_SKIP_FETCH"] = "1"
	if output, err := runBootstrapRelease(t, dir, env); err == nil || requests.Load() != 0 {
		t.Fatalf("empty offline cache should fail without fetching: %v\n%s", err, output)
	}

	stub := gomk.ReadFixtureFile(t, "testdata/release-engine.sh")
	seedReleaseEngine(t, dir, stub)

	for _, flag := range []string{"GO_MK_SKIP_FETCH", "_GO_MK_PROVISIONED"} {
		env[flag] = "1"
		output, err := runBootstrapRelease(t, dir, env)
		if err != nil || requests.Load() != 0 || output != "v-test provision-bundle\n" {
			t.Fatalf("offline bootstrap with %s: %v\n%s", flag, err, output)
		}

		delete(env, flag)
	}

	output, err := runBootstrapRelease(t, dir, env)
	if err != nil || requests.Load() != 1 || output != "v-test provision-bundle\n" {
		t.Fatalf("expected one release check, got %d: %v\n%s", requests.Load(), err, output)
	}
}

func TestBootstrapReleaseUsesExplicitEngine(t *testing.T) {
	t.Parallel()

	external := t.TempDir()
	stub := gomk.ReadFixtureFile(t, "testdata/release-engine.sh")
	seedReleaseEngine(t, external, stub)
	dir := t.TempDir()
	env := map[string]string{
		"GO_MK_BIN":              filepath.Join(external, ".make", "go-mk"),
		"GO_MK_RELEASE_BASE_URL": unreachableCodeloadBase(t),
	}
	output, err := runBootstrapRelease(t, dir, env)
	if err != nil || output != "v-test provision-bundle\n" {
		t.Fatalf("expected explicit go-mk to install the bundle: %v\n%s", err, output)
	}

	env["_GO_MK_PROVISIONED"] = "1"
	writeAsset(t, dir, "go.mk", "help:\n")
	output, err = runBootstrapRelease(t, dir, env)
	if err != nil || output != "v-test provision\n" {
		t.Fatalf("expected explicit go-mk to verify the legacy cache: %v\n%s", err, output)
	}
}
