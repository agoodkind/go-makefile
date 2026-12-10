package release_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

type recordedRegistryRequest struct {
	method string
	path   string
	auth   string
	body   map[string]any
}

func TestPublishRegistrySkipsWhenDisabled(t *testing.T) {
	called := false
	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			called = true
			writer.WriteHeader(http.StatusInternalServerError)
		}),
	)
	t.Cleanup(server.Close)

	err := release.PublishRegistry(
		context.Background(),
		server.Client(),
		releaseconfig.Config{},
		nil,
		"",
		release.GPGSignature{},
	)
	if err != nil {
		t.Fatalf("PublishRegistry() error = %v", err)
	}

	if called {
		t.Fatal("registry server was called while disabled")
	}
}

func TestPublishRegistryValidatesInputs(t *testing.T) {
	baseCfg := releaseconfig.Config{
		Binary:    "widget",
		Tag:       "v0.1.0",
		Platforms: []string{"linux/amd64"},
		Registry: releaseconfig.RegistryConfig{
			URL:             "https://registry.example.com",
			OrgID:           "org-1",
			PackageName:     "widget",
			Protocols:       "6.0",
			Token:           "token",
			DownloadBaseURL: "https://downloads.example.com/v0.1.0",
		},
	}
	validSig := release.GPGSignature{
		SignaturePath: "/tmp/SHA256SUMS.sig",
		KeyID:         "0123456789ABCDEF",
		Fingerprint:   "0123456789ABCDEF0123456789ABCDEF01234567",
		ASCIIArmor:    "-----BEGIN PGP PUBLIC KEY BLOCK-----",
	}

	cases := []struct {
		name      string
		wantError string
		mutate    func(*releaseconfig.Config, *release.GPGSignature)
	}{
		{
			name:      "missing org id",
			wantError: "RELEASE_REGISTRY_ORG_ID",
			mutate:    func(cfg *releaseconfig.Config, _ *release.GPGSignature) { cfg.Registry.OrgID = "" },
		},
		{
			name:      "missing package name",
			wantError: "RELEASE_REGISTRY_PACKAGE_NAME",
			mutate:    func(cfg *releaseconfig.Config, _ *release.GPGSignature) { cfg.Registry.PackageName = "" },
		},
		{
			name:      "missing protocols",
			wantError: "RELEASE_REGISTRY_PROTOCOLS",
			mutate:    func(cfg *releaseconfig.Config, _ *release.GPGSignature) { cfg.Registry.Protocols = "" },
		},
		{
			name:      "missing token",
			wantError: "RELEASE_REGISTRY_TOKEN",
			mutate:    func(cfg *releaseconfig.Config, _ *release.GPGSignature) { cfg.Registry.Token = "" },
		},
		{
			name:      "missing download base url",
			wantError: "RELEASE_DOWNLOAD_BASE_URL",
			mutate:    func(cfg *releaseconfig.Config, _ *release.GPGSignature) { cfg.Registry.DownloadBaseURL = "" },
		},
		{
			name:      "missing gpg signature",
			wantError: "GPG_PRIVATE_KEY required",
			mutate:    func(_ *releaseconfig.Config, sig *release.GPGSignature) { sig.SignaturePath = "" },
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				cfg := baseCfg
				sig := validSig
				testCase.mutate(&cfg, &sig)

				if err := release.PublishRegistry(
					context.Background(),
					http.DefaultClient,
					cfg,
					nil,
					"SHA256SUMS",
					sig,
				); err == nil || !strings.Contains(err.Error(), testCase.wantError) {
					t.Fatalf("PublishRegistry() error = %v, want %q", err, testCase.wantError)
				}
			},
		)
	}
}

func TestPublishRegistryCreatesResources(t *testing.T) {
	tmpDir := t.TempDir()
	linuxZip := filepath.Join(tmpDir, "widget_0.1.11_linux_amd64.zip")
	darwinZip := filepath.Join(tmpDir, "widget_0.1.11_darwin_arm64.zip")
	checksumsPath := filepath.Join(tmpDir, "widget_0.1.11_SHA256SUMS")
	sigPath := checksumsPath + ".sig"

	for _, file := range []string{linuxZip, darwinZip, checksumsPath, sigPath} {
		if err := os.WriteFile(file, []byte(filepath.Base(file)), 0o644); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}

	var requests []recordedRegistryRequest

	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			var body map[string]any
			if req.Method == http.MethodPost {
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Errorf("decode request body: %v", err)
				}
			}

			requests = append(
				requests,
				recordedRegistryRequest{
					method: req.Method,
					path:   req.URL.Path,
					auth:   req.Header.Get("Authorization"),
					body:   body,
				},
			)

			writer.Header().Set("Content-Type", "application/vnd.api+json")

			switch {
			case req.Method == http.MethodGet:
				_, _ = writer.Write([]byte(`{"data":[]}`))
			case strings.HasSuffix(req.URL.Path, "/provider"):
				_, _ = writer.Write([]byte(`{"data":{"id":"pkg-1","type":"provider"}}`))
			case strings.HasSuffix(req.URL.Path, "/version"):
				_, _ = writer.Write([]byte(`{"data":{"id":"ver-1","type":"version"}}`))
			case strings.HasSuffix(req.URL.Path, "/implementation"):
				_, _ = writer.Write([]byte(`{"data":{"id":"impl-1","type":"implementation"}}`))
			default:
				http.NotFound(writer, req)
			}
		}),
	)
	t.Cleanup(server.Close)

	cfg := releaseconfig.Config{
		Binary:                "widget",
		Tag:                   "v0.1.11",
		Platforms:             []string{"linux/amd64", "darwin/arm64"},
		ArchiveFormat:         releaseconfig.ArchiveFormatZip,
		ArchiveIncludeVersion: true,
		Registry: releaseconfig.RegistryConfig{
			URL:                server.URL,
			OrgID:              "org-42",
			PackageName:        "widget",
			PackageDescription: "Widget plugin",
			Protocols:          "6.0",
			Token:              "secret-pat",
			DownloadBaseURL:    "https://downloads.example.com/v0.1.11",
			Source:             "acme/widget",
			SourceURL:          "https://github.com/acme/widget",
		},
	}
	gpgSig := release.GPGSignature{
		SignaturePath: sigPath,
		KeyID:         "DD45CAFCF0317355",
		Fingerprint:   "97AFEBD6A3A6CEF5B8150499DD45CAFCF0317355",
		ASCIIArmor:    "-----BEGIN PGP PUBLIC KEY BLOCK-----\ntest\n-----END PGP PUBLIC KEY BLOCK-----",
	}

	err := release.PublishRegistry(
		context.Background(),
		server.Client(),
		cfg,
		[]string{linuxZip, darwinZip},
		checksumsPath,
		gpgSig,
	)
	if err != nil {
		t.Fatalf("PublishRegistry() error = %v", err)
	}

	// Expected sequence:
	// 1. GET /provider, 2. POST /provider
	// 3. GET /version,  4. POST /version
	// 5. GET /implementation, 6. POST /implementation (linux/amd64), 7. POST /implementation (darwin/arm64)
	if len(requests) != 7 {
		t.Fatalf("recorded %d requests, want 7", len(requests))
	}

	for index, recorded := range requests {
		if recorded.auth != "Bearer secret-pat" {
			t.Fatalf("request[%d] auth = %q, want Bearer secret-pat", index, recorded.auth)
		}
	}

	if requests[1].path != "/api/v1/organization/org-42/provider" {
		t.Fatalf("create package path = %q", requests[1].path)
	}

	if requests[3].path != "/api/v1/organization/org-42/provider/pkg-1/version" {
		t.Fatalf("create version path = %q", requests[3].path)
	}

	if requests[5].path != "/api/v1/organization/org-42/provider/pkg-1/version/ver-1/implementation" {
		t.Fatalf("create implementation path = %q", requests[5].path)
	}

	dataMap, ok := requests[5].body["data"].(map[string]any)
	if !ok {
		t.Fatalf("implementation body missing data map: %#v", requests[5].body)
	}

	attrs, ok := dataMap["attributes"].(map[string]any)
	if !ok {
		t.Fatalf("implementation body missing attributes map: %#v", dataMap)
	}

	if got, exists := attrs["trustSignature"]; !exists || got != "" {
		t.Fatalf("trustSignature = %#v (exists=%t), want empty string", got, exists)
	}

	if attrs["source"] != "acme/widget" {
		t.Fatalf("source = %#v, want acme/widget", attrs["source"])
	}

	if attrs["sourceUrl"] != "https://github.com/acme/widget" {
		t.Fatalf("sourceUrl = %#v, want https://github.com/acme/widget", attrs["sourceUrl"])
	}
}

func TestPublishRegistryReusesExistingResources(t *testing.T) {
	tmpDir := t.TempDir()
	linuxZip := filepath.Join(tmpDir, "widget_0.1.11_linux_amd64.zip")
	darwinZip := filepath.Join(tmpDir, "widget_0.1.11_darwin_arm64.zip")
	checksumsPath := filepath.Join(tmpDir, "widget_0.1.11_SHA256SUMS")
	sigPath := checksumsPath + ".sig"

	for _, file := range []string{linuxZip, darwinZip, checksumsPath, sigPath} {
		if err := os.WriteFile(file, []byte(filepath.Base(file)), 0o644); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}

	postPaths := []string{}

	server := httptest.NewServer(
		http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			writer.Header().Set("Content-Type", "application/vnd.api+json")

			if req.Method == http.MethodPost {
				postPaths = append(postPaths, req.URL.Path)
				_, _ = writer.Write([]byte(`{"data":{"id":"new-id","type":"implementation"}}`))

				return
			}

			switch {
			case strings.HasSuffix(req.URL.Path, "/provider"):
				_, _ = writer.Write(
					[]byte(
						`{"data":[{"id":"pkg-existing","type":"provider","attributes":{"name":"widget"}}]}`,
					),
				)
			case strings.HasSuffix(req.URL.Path, "/version"):
				_, _ = writer.Write(
					[]byte(
						`{"data":[{"id":"ver-existing","type":"version","attributes":{"versionNumber":"0.1.11"}}]}`,
					),
				)
			case strings.HasSuffix(req.URL.Path, "/implementation"):
				_, _ = writer.Write(
					[]byte(
						`{"data":[{"id":"impl-existing","type":"implementation","attributes":{"os":"linux","arch":"amd64"}}]}`,
					),
				)
			default:
				http.NotFound(writer, req)
			}
		}),
	)
	t.Cleanup(server.Close)

	cfg := releaseconfig.Config{
		Binary:                "widget",
		Tag:                   "v0.1.11",
		Platforms:             []string{"linux/amd64", "darwin/arm64"},
		ArchiveFormat:         releaseconfig.ArchiveFormatZip,
		ArchiveIncludeVersion: true,
		Registry: releaseconfig.RegistryConfig{
			URL:             server.URL,
			OrgID:           "org-42",
			PackageName:     "widget",
			Protocols:       "6.0",
			Token:           "secret-pat",
			DownloadBaseURL: "https://downloads.example.com/v0.1.11",
		},
	}
	gpgSig := release.GPGSignature{
		SignaturePath: sigPath,
		KeyID:         "DD45CAFCF0317355",
		Fingerprint:   "97AFEBD6A3A6CEF5B8150499DD45CAFCF0317355",
		ASCIIArmor:    "-----BEGIN PGP PUBLIC KEY BLOCK-----",
	}

	err := release.PublishRegistry(
		context.Background(),
		server.Client(),
		cfg,
		[]string{linuxZip, darwinZip},
		checksumsPath,
		gpgSig,
	)
	if err != nil {
		t.Fatalf("PublishRegistry() error = %v", err)
	}

	if len(postPaths) != 1 {
		t.Fatalf("POST count = %d (%v), want 1 (only darwin/arm64)", len(postPaths), postPaths)
	}

	wantPath := "/api/v1/organization/org-42/provider/pkg-existing/version/ver-existing/implementation"
	if postPaths[0] != wantPath {
		t.Fatalf("POST path = %q, want %q", postPaths[0], wantPath)
	}
}
