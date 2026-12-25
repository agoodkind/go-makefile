package release_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	testLibraryTargetSHA = "0123456789abcdef0123456789abcdef01234567"
	testLibraryTag       = "v0.5.1"
	testDistDir          = "dist"
	testGitHubRepository = "acme/example-lib"
	testGitHubToken      = "test-release-token"
	testReleaseID        = 42
)

type capturedReleaseRequest struct {
	TagName              string `json:"tag_name"`
	TargetCommitish      string `json:"target_commitish"`
	Name                 string `json:"name"`
	Draft                bool   `json:"draft"`
	Prerelease           bool   `json:"prerelease"`
	GenerateReleaseNotes bool   `json:"generate_release_notes"`
}

type fakeGitHubReleaseServer struct {
	server        *httptest.Server
	mu            sync.Mutex
	createCount   int
	createPayload capturedReleaseRequest
	uploadedNames []string
}

func newFakeGitHubReleaseServer(t *testing.T) *fakeGitHubReleaseServer {
	t.Helper()

	recorder := &fakeGitHubReleaseServer{}
	recorder.server = httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			recorder.mu.Lock()
			defer recorder.mu.Unlock()

			switch {
			case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/releases"):
				recorder.createCount++
				if err := json.NewDecoder(req.Body).Decode(&recorder.createPayload); err != nil {
					writer.WriteHeader(http.StatusBadRequest)

					return
				}

				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"id":       testReleaseID,
					"tag_name": recorder.createPayload.TagName,
					"draft":    recorder.createPayload.Draft,
				})
			case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/assets"):
				name := req.URL.Query().Get("name")
				recorder.uploadedNames = append(recorder.uploadedNames, name)
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"id":   len(recorder.uploadedNames),
					"name": name,
				})
			default:
				writer.WriteHeader(http.StatusNotFound)
			}
		}),
	)
	t.Cleanup(recorder.server.Close)

	t.Setenv("GH_TOKEN", testGitHubToken)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GITHUB_REPOSITORY", testGitHubRepository)
	t.Setenv("GITHUB_API_URL", recorder.server.URL)
	t.Setenv("GITHUB_UPLOAD_URL", recorder.server.URL)

	return recorder
}

func TestLibraryTagStageWritesTagOutput(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "github-output")
	t.Setenv("GITHUB_OUTPUT", outputPath)

	var stdout strings.Builder
	writeOut := func(text string) { stdout.WriteString(text) }
	runner := release.New(nil, nil, nil, nil, nil, nil, writeOut)

	cfg := releaseconfig.Config{
		Library: true,
		Tag:     testLibraryTag,
	}
	if err := runner.Run("tag", cfg); err != nil {
		t.Fatalf("runner.Run(tag) error = %v", err)
	}

	if stdout.String() != testLibraryTag+"\n" {
		t.Fatalf("stdout = %q, want %s\\n", stdout.String(), testLibraryTag)
	}

	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read GITHUB_OUTPUT: %v", err)
	}

	got := string(content)
	if !strings.Contains(got, "tag="+testLibraryTag+"\n") {
		t.Fatalf("GITHUB_OUTPUT missing tag=%s:\n%s", testLibraryTag, got)
	}
}

func TestLibraryPublishStagePublishesTagOnlyRelease(t *testing.T) {
	cases := []struct {
		name       string
		prerelease bool
	}{
		{name: "stable", prerelease: false},
		{name: "prerelease", prerelease: true},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				workDir := t.TempDir()
				t.Chdir(workDir)
				recorder := newFakeGitHubReleaseServer(t)

				runner := release.New(
					nil,
					nil,
					nil,
					nil,
					nil,
					func(name string, _ []string, _ []string) error {
						t.Fatalf("unexpected subprocess call %q during publish", name)

						return nil
					},
					func(string) {},
				)

				cfg := releaseconfig.Config{
					Library:    true,
					DistDir:    testDistDir,
					Tag:        testLibraryTag,
					TargetSHA:  testLibraryTargetSHA,
					Prerelease: testCase.prerelease,
				}
				if err := runner.Run("publish", cfg); err != nil {
					t.Fatalf("runner.Run(publish) error = %v", err)
				}

				if recorder.createCount != 1 {
					t.Fatalf("create release count = %d, want 1", recorder.createCount)
				}

				want := capturedReleaseRequest{
					TagName:              testLibraryTag,
					TargetCommitish:      testLibraryTargetSHA,
					Name:                 testLibraryTag,
					Draft:                false,
					Prerelease:           testCase.prerelease,
					GenerateReleaseNotes: true,
				}
				if recorder.createPayload != want {
					t.Fatalf("create payload = %+v, want %+v", recorder.createPayload, want)
				}

				if len(recorder.uploadedNames) != 0 {
					t.Fatalf("uploaded assets = %q, want empty", recorder.uploadedNames)
				}

				if _, err := os.Stat(filepath.Join(workDir, testDistDir)); !os.IsNotExist(err) {
					t.Fatalf("dist dir stat error = %v, want missing dist dir", err)
				}
			},
		)
	}
}

func TestLibraryExecuteReleasePublishesTagOnlyAndEmitsTagOutput(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	recorder := newFakeGitHubReleaseServer(t)
	outputPath := filepath.Join(t.TempDir(), "github-output")
	t.Setenv("GITHUB_OUTPUT", outputPath)

	var stdout strings.Builder
	runner := release.New(
		func(releaseconfig.Config) error {
			t.Fatal("checkReleaseCgoStub called in library mode")

			return nil
		},
		func(string, string) (string, error) {
			t.Fatal("provisionCgoDeps called in library mode")

			return "", nil
		},
		nil,
		func() (string, error) {
			t.Fatal("resolveQuill called in library mode")

			return "", nil
		},
		func(string, string, string, string) error {
			t.Fatal("signAndNotarizeDarwinBinary called in library mode")

			return nil
		},
		func(name string, _ []string, _ []string) error {
			t.Fatalf("unexpected subprocess call %q in library mode", name)

			return nil
		},
		func(text string) { stdout.WriteString(text) },
	)

	cfg := releaseconfig.Config{
		Library:   true,
		DistDir:   testDistDir,
		Tag:       testLibraryTag,
		TargetSHA: testLibraryTargetSHA,
	}
	if err := runner.Run("", cfg); err != nil {
		t.Fatalf("runner.Run() error = %v", err)
	}

	if recorder.createCount != 1 {
		t.Fatalf("create release count = %d, want 1", recorder.createCount)
	}

	if recorder.createPayload.Draft {
		t.Fatal("library release created as draft, want non-draft")
	}

	if len(recorder.uploadedNames) != 0 {
		t.Fatalf("uploaded assets = %q, want empty", recorder.uploadedNames)
	}

	if stdout.String() != testLibraryTag+"\n" {
		t.Fatalf("stdout = %q, want %s\\n", stdout.String(), testLibraryTag)
	}

	content, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read GITHUB_OUTPUT: %v", err)
	}

	if !strings.Contains(string(content), "tag="+testLibraryTag+"\n") {
		t.Fatalf("GITHUB_OUTPUT missing tag=%s:\n%s", testLibraryTag, string(content))
	}

	if _, err := os.Stat(filepath.Join(workDir, testDistDir)); !os.IsNotExist(err) {
		t.Fatalf("dist dir stat error = %v, want missing dist dir", err)
	}
}

func TestLibraryCompileAndPackageStagesAreNoOps(t *testing.T) {
	for _, stage := range []string{"compile", "package", "build"} {
		t.Run(
			stage,
			func(t *testing.T) {
				workDir := t.TempDir()
				t.Chdir(workDir)

				runner := release.New(
					func(releaseconfig.Config) error {
						t.Fatalf("checkReleaseCgoStub called during %s", stage)

						return nil
					},
					func(string, string) (string, error) {
						t.Fatalf("provisionCgoDeps called during %s", stage)

						return "", nil
					},
					nil,
					func() (string, error) {
						t.Fatalf("resolveQuill called during %s", stage)

						return "", nil
					},
					func(string, string, string, string) error {
						t.Fatalf("signAndNotarizeDarwinBinary called during %s", stage)

						return nil
					},
					func(name string, _ []string, _ []string) error {
						t.Fatalf("runProcess(%q) called during %s", name, stage)

						return nil
					},
					func(string) {},
				)

				cfg := releaseconfig.Config{
					Library:   true,
					DistDir:   testDistDir,
					Platforms: []string{"darwin/arm64", "linux/amd64"},
				}
				if err := runner.Run(stage, cfg); err != nil {
					t.Fatalf("runner.Run(%q) error = %v", stage, err)
				}

				if _, err := os.Stat(filepath.Join(workDir, testDistDir)); !os.IsNotExist(err) {
					t.Fatalf("dist dir stat error = %v, want missing dist dir", err)
				}
			},
		)
	}
}
