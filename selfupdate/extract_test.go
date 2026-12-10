package selfupdate_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"goodkind.io/go-makefile/selfupdate"
)

func TestValidateCandidateChecksDarwinSignatureBeforeExecution(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin-only candidate validation order test")
	}

	tempDir := t.TempDir()
	markerPath := filepath.Join(tempDir, "executed")
	candidatePath := filepath.Join(tempDir, "agent-gate")
	t.Setenv("SELFUPDATE_TEST_CANDIDATE_MARKER", markerPath)
	content, err := os.ReadFile("testdata/unsigned-candidate.sh")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(candidatePath, content, 0o755); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	err = selfupdate.ValidateCandidateForTest(
		context.Background(),
		selfupdate.Config{Binary: "agent-gate"},
		candidatePath,
	)
	if err == nil {
		t.Fatal("validateCandidate() error = nil, want unsigned candidate failure")
	}

	if !strings.Contains(err.Error(), "codesign verify failed") {
		t.Fatalf("validateCandidate() error = %v", err)
	}

	if _, statErr := os.Stat(markerPath); !os.IsNotExist(statErr) {
		t.Fatalf("candidate executed before signature verification; stat marker = %v", statErr)
	}
}
