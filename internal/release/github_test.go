package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-github/v93/github"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	testReleaseOwner     = "acme"
	testReleaseRepo      = "example"
	testReleaseTag       = "v0.5.1"
	testReleaseTargetSHA = "0123456789abcdef0123456789abcdef01234567"
	testCreatedReleaseID = int64(42)
)

var errStubUploadFailed = errors.New("upload rejected")

type stubReleaseAPI struct {
	failUploadFor string
	calls         []string
	createRequest github.CreateReleaseRequest
	updateRequest github.UpdateReleaseRequest
}

func (stub *stubReleaseAPI) CreateRelease(
	_ context.Context,
	_ string,
	_ string,
	body github.CreateReleaseRequest,
) (*github.RepositoryRelease, *github.Response, error) {
	stub.createRequest = body
	stub.calls = append(
		stub.calls,
		fmt.Sprintf("create:draft=%t", body.Draft != nil && *body.Draft),
	)
	return &github.RepositoryRelease{ID: testCreatedReleaseID}, nil, nil
}

func (stub *stubReleaseAPI) UploadReleaseAsset(
	_ context.Context,
	_ string,
	_ string,
	_ int64,
	opts *github.UploadOptions,
	_ *os.File,
) (*github.ReleaseAsset, *github.Response, error) {
	stub.calls = append(stub.calls, "upload:"+opts.Name)
	if stub.failUploadFor != "" && opts.Name == stub.failUploadFor {
		return nil, nil, errStubUploadFailed
	}

	return &github.ReleaseAsset{}, nil, nil
}

func (stub *stubReleaseAPI) UpdateRelease(
	_ context.Context,
	_ string,
	_ string,
	_ int64,
	body github.UpdateReleaseRequest,
) (*github.RepositoryRelease, *github.Response, error) {
	stub.updateRequest = body
	stub.calls = append(
		stub.calls,
		fmt.Sprintf("update:draft=%t", body.Draft != nil && *body.Draft),
	)

	return &github.RepositoryRelease{}, nil, nil
}

func (stub *stubReleaseAPI) DeleteRelease(
	_ context.Context,
	_ string,
	_ string,
	id int64,
) (*github.Response, error) {
	stub.calls = append(stub.calls, fmt.Sprintf("delete:%d", id))

	return nil, nil
}

func TestPublishGitHubReleaseUploadsAssetsToDraftBeforePublishing(t *testing.T) {
	dir := t.TempDir()
	archivePath := filepath.Join(dir, "widget_linux_amd64.tar.gz")
	checksumsPath := filepath.Join(dir, "checksums.txt")
	if err := os.WriteFile(archivePath, []byte("archive"), 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	if err := os.WriteFile(checksumsPath, []byte("checksums"), 0o644); err != nil {
		t.Fatalf("write checksums: %v", err)
	}

	stub := &stubReleaseAPI{}
	cfg := releaseconfig.Config{
		Binary:    "widget",
		Tag:       testReleaseTag,
		TargetSHA: testReleaseTargetSHA,
	}
	err := publishGitHubReleaseWithAPI(
		context.Background(),
		stub,
		testReleaseOwner,
		testReleaseRepo,
		cfg,
		[]string{archivePath, checksumsPath},
	)
	if err != nil {
		t.Fatalf("publishGitHubReleaseWithAPI() error = %v", err)
	}

	wantCalls := []string{
		"create:draft=true",
		"upload:widget_linux_amd64.tar.gz",
		"upload:checksums.txt",
		"update:draft=false",
	}
	if !slices.Equal(stub.calls, wantCalls) {
		t.Fatalf("calls = %q, want %q", stub.calls, wantCalls)
	}

	if stub.createRequest.TagName != testReleaseTag ||
		stub.createRequest.Name == nil || *stub.createRequest.Name != "widget "+testReleaseTag ||
		stub.createRequest.TargetCommitish == nil || *stub.createRequest.TargetCommitish != testReleaseTargetSHA ||
		stub.createRequest.GenerateReleaseNotes == nil || !*stub.createRequest.GenerateReleaseNotes {
		t.Fatalf("createRequest = %+v", stub.createRequest)
	}
}

func TestPublishGitHubReleaseDeletesDraftWhenAssetUploadFails(t *testing.T) {
	dir := t.TempDir()
	archivePath := filepath.Join(dir, "widget_linux_amd64.tar.gz")
	checksumsPath := filepath.Join(dir, "checksums.txt")
	if err := os.WriteFile(archivePath, []byte("archive"), 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	if err := os.WriteFile(checksumsPath, []byte("checksums"), 0o644); err != nil {
		t.Fatalf("write checksums: %v", err)
	}

	stub := &stubReleaseAPI{failUploadFor: "checksums.txt"}
	cfg := releaseconfig.Config{
		Binary:    "widget",
		Tag:       testReleaseTag,
		TargetSHA: testReleaseTargetSHA,
	}
	err := publishGitHubReleaseWithAPI(
		context.Background(),
		stub,
		testReleaseOwner,
		testReleaseRepo,
		cfg,
		[]string{archivePath, checksumsPath},
	)
	if err == nil {
		t.Fatal("publishGitHubReleaseWithAPI() error = nil, want upload error")
	}

	if !strings.Contains(err.Error(), "upload GitHub release asset checksums.txt") {
		t.Fatalf("publishGitHubReleaseWithAPI() error = %v, want checksums upload error", err)
	}

	wantCalls := []string{
		"create:draft=true",
		"upload:widget_linux_amd64.tar.gz",
		"upload:checksums.txt",
		fmt.Sprintf("delete:%d", testCreatedReleaseID),
	}
	if !slices.Equal(stub.calls, wantCalls) {
		t.Fatalf("calls = %q, want %q", stub.calls, wantCalls)
	}
}

func TestPublishGitHubReleasePublishesDirectlyWithoutAssets(t *testing.T) {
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
				stub := &stubReleaseAPI{}
				cfg := releaseconfig.Config{
					Library:    true,
					Tag:        testReleaseTag,
					TargetSHA:  testReleaseTargetSHA,
					Prerelease: testCase.prerelease,
				}
				err := publishGitHubReleaseWithAPI(
					context.Background(),
					stub,
					testReleaseOwner,
					testReleaseRepo,
					cfg,
					nil,
				)
				if err != nil {
					t.Fatalf("publishGitHubReleaseWithAPI() error = %v", err)
				}

				wantCalls := []string{"create:draft=false"}
				if !slices.Equal(stub.calls, wantCalls) {
					t.Fatalf("calls = %q, want %q", stub.calls, wantCalls)
				}

				if stub.createRequest.Prerelease == nil || *stub.createRequest.Prerelease != testCase.prerelease {
					t.Fatalf(
						"prerelease = %v, want %t",
						stub.createRequest.Prerelease,
						testCase.prerelease,
					)
				}
			},
		)
	}
}
