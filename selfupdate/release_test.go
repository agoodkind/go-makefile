package selfupdate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goodkind.io/go-makefile/selfupdate"
)

func newReleaseServer(t *testing.T, archives []string) *httptest.Server {
	t.Helper()
	checksums := strings.Builder{}

	for _, name := range archives {
		checksums.WriteString("deadbeef  " + name + "\n")
	}

	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path != "/agoodkind/agent-gate/releases/download/v1.2.3/checksums.txt" {
				http.NotFound(writer, request)

				return
			}

			_, _ = writer.Write([]byte(checksums.String()))
		}),
	)
	t.Cleanup(server.Close)

	return server
}

func requiredAssetOptions(
	server *httptest.Server,
	t *testing.T,
	required []string,
) selfupdate.Options {
	t.Helper()

	return selfupdate.Options{
		Config: selfupdate.Config{
			Repo:       "agoodkind/agent-gate",
			Binary:     "agent-gate",
			WebBaseURL: server.URL,
		},
		Client:         server.Client(),
		CacheDir:       t.TempDir(),
		RequiredAssets: required,
	}
}

func TestVerifyReleaseAssetsRequiresEveryListedAsset(t *testing.T) {
	server := newReleaseServer(t, []string{"agent-gate_linux_amd64.tar.gz"})
	options := requiredAssetOptions(
		server,
		t,
		[]string{"agent-gate_linux_amd64.tar.gz", "agent-gate_linux_arm64.tar.gz"},
	)

	err := selfupdate.VerifyReleaseAssets(context.Background(), options, "v1.2.3")
	if err == nil {
		t.Fatal("VerifyReleaseAssets() error = nil, want missing required asset error")
	}

	if !strings.Contains(err.Error(), "agent-gate_linux_arm64.tar.gz") {
		t.Fatalf("VerifyReleaseAssets() error = %v, want the missing arm64 archive", err)
	}

	if strings.Contains(err.Error(), "agent-gate_linux_amd64.tar.gz") {
		t.Fatalf("VerifyReleaseAssets() error = %v, reports a present archive as missing", err)
	}
}

func TestVerifyReleaseAssetsReportsRequiredAssetsBeforeTheBinaryCheck(t *testing.T) {
	server := newReleaseServer(t, []string{})
	options := requiredAssetOptions(
		server,
		t,
		[]string{"agent-gate_linux_amd64.tar.gz", "agent-gate_linux_arm64.tar.gz"},
	)

	err := selfupdate.VerifyReleaseAssets(context.Background(), options, "v1.2.3")
	if err == nil {
		t.Fatal("VerifyReleaseAssets() error = nil, want missing required assets error")
	}

	if !strings.Contains(err.Error(), "lacks required assets") {
		t.Fatalf("VerifyReleaseAssets() error = %v, want the required assets error", err)
	}

	if strings.Contains(err.Error(), "no release assets matched") {
		t.Fatalf(
			"VerifyReleaseAssets() error = %v, want the required assets error before the binary error",
			err,
		)
	}

	for _, name := range options.RequiredAssets {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("VerifyReleaseAssets() error = %v, want it to list %s", err, name)
		}
	}
}

func TestVerifyReleaseAssetsSupportsZipAndCustomChecksums(t *testing.T) {
	linuxPayload := []byte("linux-zip-bytes")
	darwinPayload := []byte("darwin-zip-bytes")
	linuxSum := sha256.Sum256(linuxPayload)
	darwinSum := sha256.Sum256(darwinPayload)

	checksums := strings.Join(
		[]string{
			hex.EncodeToString(linuxSum[:]) + "  widget_0.1.11_linux_amd64.zip",
			hex.EncodeToString(darwinSum[:]) + "  widget_0.1.11_darwin_arm64.zip",
			"",
		},
		"\n",
	)

	files := map[string][]byte{
		"/acme/widget/releases/download/v0.1.11/widget_0.1.11_SHA256SUMS":       []byte(checksums),
		"/acme/widget/releases/download/v0.1.11/widget_0.1.11_linux_amd64.zip":  linuxPayload,
		"/acme/widget/releases/download/v0.1.11/widget_0.1.11_darwin_arm64.zip": darwinPayload,
	}

	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			payload, ok := files[request.URL.Path]
			if !ok {
				http.NotFound(writer, request)

				return
			}

			_, _ = writer.Write(payload)
		}),
	)
	t.Cleanup(server.Close)

	options := selfupdate.Options{
		Config: selfupdate.Config{
			Repo:       "acme/widget",
			Binary:     "widget",
			WebBaseURL: server.URL,
		},
		Client:         server.Client(),
		CacheDir:       t.TempDir(),
		ChecksumsAsset: "widget_0.1.11_SHA256SUMS",
		RequiredAssets: []string{
			"widget_0.1.11_linux_amd64.zip",
			"widget_0.1.11_darwin_arm64.zip",
		},
	}

	err := selfupdate.VerifyReleaseAssets(context.Background(), options, "v0.1.11")
	if err == nil {
		t.Fatal("VerifyReleaseAssets() error = nil, want provenance bundle error")
	}

	wantErr := "download build provenance bundle widget_0.1.11_linux_amd64.zip.sigstore.json"
	if !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("VerifyReleaseAssets() error = %v, want %q", err, wantErr)
	}
}
