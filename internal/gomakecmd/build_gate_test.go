package gomakecmd_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestBuildGateRunsCheckLocally(t *testing.T) {
	engine := gomk.BuiltTestEngine(t)
	directory := t.TempDir()
	linter := filepath.Join(directory, "missing-golangci-lint")
	command := exec.Command(engine, "build-gate")
	command.Dir = directory
	command.Env = gomk.IsolatedTestEnvironment(
		directory,
		map[string]string{
			"GOLANGCI_LINT": linter,
		},
	)
	output, err := command.CombinedOutput()
	exitError, ok := err.(*exec.ExitError)
	if !ok || exitError.ExitCode() != 1 {
		t.Fatalf("build-gate error = %v, want exit status 1\n%s", err, output)
	}

	if !strings.Contains(string(output), "GOLANGCI_LINT is not executable: "+linter) {
		t.Fatalf("build-gate output = %q, want build-check setup error", output)
	}
}

func TestBuildGateSkipsCheckWithValidProof(t *testing.T) {
	now := time.Date(2026, time.June, 16, 12, 0, 0, 0, time.UTC)
	key := testRSAKey(t)
	token := signedTestOIDCToken(t, key, testKeyID, defaultTestClaims(now))
	server := testOIDCServer(t, token, testOIDCKeySet{Keys: []testOIDCKey{testJWK(key, testKeyID)}})
	defer server.Close()
	configureTestCIProof(t, server)

	directory := t.TempDir()
	t.Chdir(directory)
	t.Setenv("GO_MK_LOG", "")
	t.Setenv("GOLANGCI_LINT", filepath.Join(directory, "missing-golangci-lint"))
	t.Setenv("_GO_MK_NOTICES_FILE", filepath.Join(directory, "notices.txt"))

	var output strings.Builder
	status := gomk.RunBuildGateWithFixture(
		server.Client(),
		server.URL+"/jwks",
		now,
		func(text string) { output.WriteString(text) },
	)
	if status != 0 {
		t.Fatalf("status = %d, want 0", status)
	}

	if !strings.Contains(output.String(), "OIDC proof verified") {
		t.Fatalf("output = %q, want OIDC proof note", output.String())
	}
}

func TestBuildGateRunsCheckWhenProofInvalid(t *testing.T) {
	now := time.Date(2026, time.June, 16, 12, 0, 0, 0, time.UTC)
	key := testRSAKey(t)
	claims := withAudience(defaultTestClaims(now), "unrelated-workflow")
	token := signedTestOIDCToken(t, key, testKeyID, claims)
	server := testOIDCServer(t, token, testOIDCKeySet{Keys: []testOIDCKey{testJWK(key, testKeyID)}})
	defer server.Close()
	configureTestCIProof(t, server)

	directory := t.TempDir()
	t.Chdir(directory)
	t.Setenv("GO_MK_LOG", "")
	t.Setenv("GOLANGCI_LINT", filepath.Join(directory, "missing-golangci-lint"))
	t.Setenv("_GO_MK_NOTICES_FILE", filepath.Join(directory, "notices.txt"))

	var output strings.Builder
	status := gomk.RunBuildGateWithFixture(
		server.Client(),
		server.URL+"/jwks",
		now,
		func(text string) { output.WriteString(text) },
	)
	if status != 1 {
		t.Fatalf("status = %d, want 1 from build-check", status)
	}

	if strings.Contains(output.String(), "OIDC proof verified") {
		t.Fatalf("build-gate accepted unrelated OIDC proof: %q", output.String())
	}
}

func TestLegacyBypassNamesRemovedFromBlockingGateSurfaces(t *testing.T) {
	legacyNames := []string{
		"BYPASS" + "_LINT",
		"BYPASS" + "_CONFIRM",
		"BYPASS" + "_TOKEN_CMD",
	}

	paths := []string{
		"verification.go",
		"quality.go",
		filepath.Join(gomk.TestRepositoryRoot(t), "go.mk"),
	}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}

		for _, legacyName := range legacyNames {
			if strings.Contains(string(body), legacyName) {
				t.Fatalf("%s still references %s", path, legacyName)
			}
		}
	}
}
