package selfupdate_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"goodkind.io/go-makefile/selfupdate"
)

func TestDownloadFileDoesNotUseFixedTempPath(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte("downloaded"))
		}),
	)
	t.Cleanup(server.Close)

	targetPath := filepath.Join(t.TempDir(), "asset.tar.gz")
	fixedTempPath := targetPath + ".tmp"
	if err := os.WriteFile(fixedTempPath, []byte("sentinel"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	err := selfupdate.DownloadFileForTest(
		context.Background(),
		server.Client(),
		server.URL,
		targetPath,
		selfupdate.DefaultMaxDownloadBytesForTest,
	)
	if err != nil {
		t.Fatalf("selfupdate.DownloadFileForTest() error: %v", err)
	}

	selfupdate.AssertFileBytesForTest(t, targetPath, []byte("downloaded"))
	selfupdate.AssertFileBytesForTest(t, fixedTempPath, []byte("sentinel"))
}

const (
	retryTestTag       = "v1.2.3"
	retryTestAssetName = "agent-gate_linux_arm64.tar.gz"

	retryTestDownloadPrefix = "/agoodkind/agent-gate/releases/download/" + retryTestTag + "/"

	// truncatedBody in a failure list makes the server announce a
	// Content-Length longer than the body it writes. The client read then
	// fails before the announced end.
	truncatedBody          = 0
	truncatedBodyShortfall = 64
)

// flakyAssetServer serves one release. Its archive download answers with the
// statuses in failures, in order, and then serves body with HTTP 200.
type flakyAssetServer struct {
	server   *httptest.Server
	mutex    sync.Mutex
	failures []int
	body     []byte
	requests int
}

func newFlakyAssetServer(
	t *testing.T,
	archive []byte,
	body []byte,
	failures []int,
) *flakyAssetServer {
	t.Helper()
	flaky := &flakyAssetServer{failures: failures, body: body}
	flaky.server = httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			switch request.URL.Path {
			case retryTestDownloadPrefix + selfupdate.ChecksumsAssetNameForTest:
				_, _ = writer.Write(
					[]byte(testChecksums(map[string][]byte{retryTestAssetName: archive})),
				)
			case retryTestDownloadPrefix + retryTestAssetName:
				flaky.mutex.Lock()
				flaky.requests++
				status := http.StatusOK
				if len(flaky.failures) > 0 {
					status = flaky.failures[0]
					flaky.failures = flaky.failures[1:]
				}

				flaky.mutex.Unlock()
				if status == truncatedBody {
					writer.Header().Set(
						"Content-Length",
						strconv.Itoa(len(flaky.body)+truncatedBodyShortfall),
					)
					_, _ = writer.Write(flaky.body)

					return
				}

				if status != http.StatusOK {
					http.Error(writer, "injected failure", status)

					return
				}

				_, _ = writer.Write(flaky.body)
			default:
				http.NotFound(writer, request)
			}
		}),
	)
	t.Cleanup(flaky.server.Close)

	return flaky
}

func (flaky *flakyAssetServer) downloadRequests() int {
	flaky.mutex.Lock()
	defer flaky.mutex.Unlock()

	return flaky.requests
}

func (flaky *flakyAssetServer) verify(t *testing.T) (string, error) {
	t.Helper()
	cacheDir := t.TempDir()
	err := selfupdate.VerifyReleaseAssets(
		context.Background(),
		selfupdate.Options{
			Config: selfupdate.Config{
				Repo:       "agoodkind/agent-gate",
				Binary:     "agent-gate",
				WebBaseURL: flaky.server.URL,
			},
			Client:   flaky.server.Client(),
			CacheDir: cacheDir,
		},
		retryTestTag,
	)

	return filepath.Join(cacheDir, retryTestAssetName), err
}

func useShortRetryDelay(t *testing.T) {
	t.Helper()
	originalDelay := *selfupdate.DownloadRetryDelayForTest
	t.Cleanup(func() { *selfupdate.DownloadRetryDelayForTest = originalDelay })
	*selfupdate.DownloadRetryDelayForTest = time.Millisecond
}

func TestDownloadRetriesServerErrorThenVerifiesChecksum(t *testing.T) {
	useShortRetryDelay(t)
	archive := []byte("release archive")
	flaky := newFlakyAssetServer(
		t,
		archive,
		archive,
		[]int{http.StatusInternalServerError, http.StatusBadGateway},
	)

	archivePath, err := flaky.verify(t)
	if err == nil || !strings.Contains(err.Error(), "download build provenance bundle") {
		t.Fatalf("VerifyReleaseAssets() = %v, want failure after checksum verification", err)
	}

	if got := flaky.downloadRequests(); got != 3 {
		t.Fatalf("download requests = %d, want 3", got)
	}

	selfupdate.AssertFileBytesForTest(t, archivePath, archive)
}

func TestDownloadStopsAfterBoundedServerErrors(t *testing.T) {
	useShortRetryDelay(t)
	archive := []byte("release archive")
	flaky := newFlakyAssetServer(
		t,
		archive,
		archive,
		[]int{
			http.StatusInternalServerError,
			http.StatusInternalServerError,
			http.StatusInternalServerError,
			http.StatusInternalServerError,
		},
	)

	_, err := flaky.verify(t)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("selfupdate.VerifyReleaseAssets() error = %v, want HTTP 500", err)
	}

	if got := flaky.downloadRequests(); got != selfupdate.DownloadAttemptsForTest {
		t.Fatalf("download requests = %d, want %d", got, selfupdate.DownloadAttemptsForTest)
	}
}

func TestDownloadRetriesTruncatedResponseBody(t *testing.T) {
	useShortRetryDelay(t)
	archive := []byte("release archive")
	flaky := newFlakyAssetServer(t, archive, archive, []int{truncatedBody})

	archivePath, err := flaky.verify(t)
	if err == nil || !strings.Contains(err.Error(), "download build provenance bundle") {
		t.Fatalf("VerifyReleaseAssets() = %v, want failure after checksum verification", err)
	}

	if got := flaky.downloadRequests(); got != 2 {
		t.Fatalf("download requests = %d, want 2", got)
	}

	selfupdate.AssertFileBytesForTest(t, archivePath, archive)
}

func TestDownloadDoesNotRetryClientError(t *testing.T) {
	useShortRetryDelay(t)
	archive := []byte("release archive")
	flaky := newFlakyAssetServer(t, archive, archive, []int{http.StatusNotFound})

	_, err := flaky.verify(t)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("selfupdate.VerifyReleaseAssets() error = %v, want HTTP 404", err)
	}

	if got := flaky.downloadRequests(); got != 1 {
		t.Fatalf("download requests = %d, want 1", got)
	}
}

func TestDownloadAfterRetryStillVerifiesChecksum(t *testing.T) {
	useShortRetryDelay(t)
	archive := []byte("release archive")
	flaky := newFlakyAssetServer(
		t,
		archive,
		[]byte("tampered archive"),
		[]int{http.StatusServiceUnavailable},
	)

	_, err := flaky.verify(t)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("selfupdate.VerifyReleaseAssets() error = %v, want checksum mismatch", err)
	}

	if got := flaky.downloadRequests(); got != 2 {
		t.Fatalf("download requests = %d, want 2", got)
	}
}
