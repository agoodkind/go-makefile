package release_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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

type capturedUpdateRequest struct {
	Draft *bool `json:"draft"`
}

type fakeGitHubReleaseServer struct {
	server        *httptest.Server
	mu            sync.Mutex
	authHeader    string
	createPath    string
	createCount   int
	createPayload capturedReleaseRequest
	updateCount   int
	updatePath    string
	updateDraft   *bool
	deleteCount   int
	deletePath    string
	failUploadFor string
	events        []string
	uploadedNames []string
	uploadedBody  map[string]string
}

func newFakeGitHubReleaseServer(t *testing.T) *fakeGitHubReleaseServer {
	t.Helper()

	recorder := &fakeGitHubReleaseServer{
		uploadedBody: make(map[string]string),
	}

	releasePath := fmt.Sprintf("/repos/%s/releases/%d", testGitHubRepository, testReleaseID)
	recorder.server = httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			recorder.mu.Lock()
			defer recorder.mu.Unlock()

			recorder.authHeader = req.Header.Get("Authorization")
			switch {
			case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/releases"):
				recorder.createCount++
				recorder.createPath = req.URL.Path
				recorder.events = append(recorder.events, "POST "+req.URL.Path)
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
				recorder.events = append(recorder.events, "UPLOAD "+name)
				if recorder.failUploadFor != "" && name == recorder.failUploadFor {
					writer.WriteHeader(http.StatusInternalServerError)

					return
				}

				body, err := io.ReadAll(req.Body)
				if err != nil {
					writer.WriteHeader(http.StatusInternalServerError)

					return
				}

				recorder.uploadedNames = append(recorder.uploadedNames, name)
				recorder.uploadedBody[name] = string(body)
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"id":   len(recorder.uploadedNames),
					"name": name,
				})
			case req.Method == http.MethodPatch && req.URL.Path == releasePath:
				recorder.updateCount++
				recorder.updatePath = req.URL.Path
				recorder.events = append(recorder.events, "PATCH "+req.URL.Path)
				var payload capturedUpdateRequest
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					writer.WriteHeader(http.StatusBadRequest)

					return
				}

				recorder.updateDraft = payload.Draft
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(writer).Encode(map[string]any{
					"id":    testReleaseID,
					"draft": false,
				})
			case req.Method == http.MethodDelete && req.URL.Path == releasePath:
				recorder.deleteCount++
				recorder.deletePath = req.URL.Path
				recorder.events = append(recorder.events, "DELETE "+req.URL.Path)
				writer.WriteHeader(http.StatusNoContent)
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

				if recorder.updateCount != 0 {
					t.Fatalf("update release count = %d, want 0", recorder.updateCount)
				}

				if recorder.deleteCount != 0 {
					t.Fatalf("delete release count = %d, want 0", recorder.deleteCount)
				}

				if recorder.authHeader != "Bearer "+testGitHubToken {
					t.Fatalf(
						"Authorization = %q, want Bearer %s",
						recorder.authHeader,
						testGitHubToken,
					)
				}

				if recorder.createPath != "/repos/"+testGitHubRepository+"/releases" {
					t.Fatalf("create path = %q", recorder.createPath)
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
		func(string, string, string) error {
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

	if recorder.updateCount != 0 {
		t.Fatalf("update release count = %d, want 0", recorder.updateCount)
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

func TestBinaryPublishStageUploadsAssetsToDraftBeforePublishing(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	recorder := newFakeGitHubReleaseServer(t)

	if err := os.MkdirAll(testDistDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}

	archivePath := filepath.Join(testDistDir, "widget_linux_amd64.tar.gz")
	bundlePath := archivePath + ".sigstore.json"
	if err := os.WriteFile(archivePath, []byte("archive-bytes"), 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	if err := os.WriteFile(bundlePath, []byte("bundle-bytes"), 0o644); err != nil {
		t.Fatalf("write bundle: %v", err)
	}

	runner := release.New(
		nil,
		nil,
		nil,
		nil,
		nil,
		func(name string, _ []string, _ []string) error {
			t.Fatalf("unexpected subprocess call %q during binary publish", name)

			return nil
		},
		func(string) {},
	)

	cfg := releaseconfig.Config{
		Binary:    "widget",
		DistDir:   testDistDir,
		Tag:       testLibraryTag,
		TargetSHA: testLibraryTargetSHA,
	}
	if err := runner.Run("publish", cfg); err != nil {
		t.Fatalf("runner.Run(publish) error = %v", err)
	}

	wantPayload := capturedReleaseRequest{
		TagName:              testLibraryTag,
		TargetCommitish:      testLibraryTargetSHA,
		Name:                 "widget " + testLibraryTag,
		Draft:                true,
		Prerelease:           false,
		GenerateReleaseNotes: true,
	}
	if recorder.createPayload != wantPayload {
		t.Fatalf("create payload = %+v, want %+v", recorder.createPayload, wantPayload)
	}

	wantAssets := []string{
		"widget_linux_amd64.tar.gz",
		"widget_linux_amd64.tar.gz.sigstore.json",
		"checksums.txt",
	}
	if !slices.Equal(recorder.uploadedNames, wantAssets) {
		t.Fatalf("uploaded assets = %q, want %q", recorder.uploadedNames, wantAssets)
	}

	if recorder.updateCount != 1 || recorder.updateDraft == nil || *recorder.updateDraft {
		t.Fatalf(
			"updateCount = %d, updateDraft = %v, want 1 with false",
			recorder.updateCount,
			recorder.updateDraft,
		)
	}

	if recorder.deleteCount != 0 {
		t.Fatalf("deleteCount = %d, want 0", recorder.deleteCount)
	}

	wantEvents := []string{
		"POST /repos/" + testGitHubRepository + "/releases",
		"UPLOAD widget_linux_amd64.tar.gz",
		"UPLOAD widget_linux_amd64.tar.gz.sigstore.json",
		"UPLOAD checksums.txt",
		fmt.Sprintf("PATCH /repos/%s/releases/%d", testGitHubRepository, testReleaseID),
	}
	if !slices.Equal(recorder.events, wantEvents) {
		t.Fatalf("events = %q, want %q", recorder.events, wantEvents)
	}

	if recorder.uploadedBody["widget_linux_amd64.tar.gz"] != "archive-bytes" {
		t.Fatalf("uploaded archive body = %q", recorder.uploadedBody["widget_linux_amd64.tar.gz"])
	}
}

func TestBinaryPublishStageDeletesDraftWhenAssetUploadFails(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	recorder := newFakeGitHubReleaseServer(t)
	recorder.failUploadFor = "checksums.txt"

	if err := os.MkdirAll(testDistDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}

	archivePath := filepath.Join(testDistDir, "widget_linux_amd64.tar.gz")
	if err := os.WriteFile(archivePath, []byte("archive-bytes"), 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	runner := release.New(
		nil,
		nil,
		nil,
		nil,
		nil,
		func(name string, _ []string, _ []string) error {
			t.Fatalf("unexpected subprocess call %q during failed publish", name)

			return nil
		},
		func(string) {},
	)

	cfg := releaseconfig.Config{
		Binary:    "widget",
		DistDir:   testDistDir,
		Tag:       testLibraryTag,
		TargetSHA: testLibraryTargetSHA,
	}
	err := runner.Run("publish", cfg)
	if err == nil {
		t.Fatal("runner.Run(publish) error = nil, want upload error")
	}

	if !strings.Contains(err.Error(), "upload GitHub release asset checksums.txt") {
		t.Fatalf("runner.Run(publish) error = %v, want checksums upload error", err)
	}

	if recorder.createCount != 1 || !recorder.createPayload.Draft {
		t.Fatalf(
			"createCount = %d, draft = %t, want 1 draft",
			recorder.createCount,
			recorder.createPayload.Draft,
		)
	}

	if recorder.updateCount != 0 {
		t.Fatalf("updateCount = %d, want 0 after failed upload", recorder.updateCount)
	}

	if recorder.deleteCount != 1 {
		t.Fatalf("deleteCount = %d, want 1 draft cleanup", recorder.deleteCount)
	}

	wantEvents := []string{
		"POST /repos/" + testGitHubRepository + "/releases",
		"UPLOAD widget_linux_amd64.tar.gz",
		"UPLOAD checksums.txt",
		fmt.Sprintf("DELETE /repos/%s/releases/%d", testGitHubRepository, testReleaseID),
	}
	if !slices.Equal(recorder.events, wantEvents) {
		t.Fatalf("events = %q, want %q", recorder.events, wantEvents)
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
					func(string, string, string) error {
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
