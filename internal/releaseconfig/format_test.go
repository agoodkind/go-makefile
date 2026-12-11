package releaseconfig_test

import (
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

func TestSemverTagGeneration(t *testing.T) {
	t.Setenv("BINARY", "widget")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_TAG", "")
	t.Setenv("RELEASE_TAG_FORMAT", "semver")
	t.Setenv("GITHUB_REF", "refs/heads/main")
	t.Setenv("GITHUB_REF_NAME", "main")

	cases := []struct {
		name    string
		initial string
		tags    string
		want    string
	}{
		{
			name:    "default initial with no tags",
			initial: "",
			tags:    "",
			want:    "v0.1.0",
		},
		{
			name:    "custom initial with no tags",
			initial: "v0.5.0",
			tags:    "",
			want:    "v0.5.0",
		},
		{
			name:    "increments highest stable patch and ignores prereleases",
			initial: "v0.1.0",
			tags: strings.Join(
				[]string{
					"v0.1.2",
					"v0.1.10",
					"v0.1.9",
					"v0.2.0-rc1",
					"v1.0.0+build1",
					"vbad",
				},
				"\n",
			),
			want: "v0.1.11",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				t.Setenv("RELEASE_SEMVER_INITIAL", testCase.initial)

				gitStub := func(args ...string) (string, error) {
					if len(args) > 0 && args[0] == "tag" {
						return testCase.tags, nil
					}

					return "abcdef1", nil
				}

				cfg, err := releaseconfig.Load(gitStub, defaultPlatforms)
				if err != nil {
					t.Fatalf("releaseconfig.Load() error = %v", err)
				}

				if cfg.Tag != testCase.want {
					t.Fatalf("cfg.Tag = %q, want %q", cfg.Tag, testCase.want)
				}
			},
		)
	}
}

func TestSemverTagRejectsInvalidSettings(t *testing.T) {
	t.Setenv("BINARY", "widget")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_TAG", "")
	t.Setenv("GITHUB_REF", "refs/heads/main")
	t.Setenv("GITHUB_REF_NAME", "main")

	t.Run(
		"unknown tag format",
		func(t *testing.T) {
			t.Setenv("RELEASE_TAG_FORMAT", "calendar")

			if _, err := releaseconfig.Load(
				gitRevision,
				defaultPlatforms,
			); err == nil || !strings.Contains(err.Error(), "unknown RELEASE_TAG_FORMAT") {
				t.Fatalf("releaseconfig.Load() error = %v, want unknown RELEASE_TAG_FORMAT", err)
			}
		},
	)

	t.Run(
		"invalid initial semver",
		func(t *testing.T) {
			t.Setenv("RELEASE_TAG_FORMAT", "semver")
			t.Setenv("RELEASE_SEMVER_INITIAL", "1.0.0")

			if _, err := releaseconfig.Load(
				gitRevision,
				defaultPlatforms,
			); err == nil || !strings.Contains(err.Error(), "invalid RELEASE_SEMVER_INITIAL") {
				t.Fatalf(
					"releaseconfig.Load() error = %v, want invalid RELEASE_SEMVER_INITIAL",
					err,
				)
			}
		},
	)
}

func TestArchiveAndChecksumsFormatting(t *testing.T) {
	t.Setenv("BINARY", "widget")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_TAG", "v0.1.11")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64 darwin/arm64")
	t.Setenv("RELEASE_ARCHIVE_FORMAT", "zip")
	t.Setenv("RELEASE_ARCHIVE_INCLUDE_VERSION", "1")
	t.Setenv("RELEASE_BINARY_INCLUDE_VERSION", "1")
	t.Setenv("RELEASE_CHECKSUMS_FILE", "{binary}_{version}_SHA256SUMS")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load() error = %v", err)
	}

	if cfg.ArchiveFormat != releaseconfig.ArchiveFormatZip {
		t.Fatalf("ArchiveFormat = %q, want %q", cfg.ArchiveFormat, releaseconfig.ArchiveFormatZip)
	}

	if got := cfg.ArchiveMemberName("widget"); got != "widget_v0.1.11" {
		t.Fatalf("ArchiveMemberName() = %q, want widget_v0.1.11", got)
	}

	if got := cfg.ChecksumsFileName(); got != "widget_0.1.11_SHA256SUMS" {
		t.Fatalf("ChecksumsFileName() = %q, want widget_0.1.11_SHA256SUMS", got)
	}

	wantAssets := "widget_0.1.11_linux_amd64.zip\nwidget_0.1.11_darwin_arm64.zip\n"
	if got := cfg.AssetNames(); got != wantAssets {
		t.Fatalf("AssetNames() = %q, want %q", got, wantAssets)
	}
}

func TestRejectsUnknownArchiveFormat(t *testing.T) {
	t.Setenv("BINARY", "widget")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")
	t.Setenv("RELEASE_ARCHIVE_FORMAT", "rar")

	if _, err := releaseconfig.Load(
		gitRevision,
		defaultPlatforms,
	); err == nil || !strings.Contains(err.Error(), "unknown RELEASE_ARCHIVE_FORMAT") {
		t.Fatalf("releaseconfig.Load() error = %v, want unknown RELEASE_ARCHIVE_FORMAT", err)
	}
}

func TestRegistryConfigLoading(t *testing.T) {
	t.Setenv("BINARY", "widget")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")
	t.Setenv("RELEASE_TAG", "v0.2.0")
	t.Setenv("GITHUB_REPOSITORY", "acme/widget")
	t.Setenv("RELEASE_REGISTRY_URL", "https://registry.example.com/")
	t.Setenv("RELEASE_REGISTRY_ORG_ID", "org-123")
	t.Setenv("RELEASE_REGISTRY_PACKAGE_NAME", "widget")
	t.Setenv("RELEASE_REGISTRY_PACKAGE_DESCRIPTION", "Widget package")
	t.Setenv("RELEASE_REGISTRY_PROTOCOLS", "6.0")
	t.Setenv("RELEASE_REGISTRY_TOKEN", "test-token")
	t.Setenv("RELEASE_DOWNLOAD_BASE_URL", "")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load() error = %v", err)
	}

	if !cfg.Registry.Enabled() {
		t.Fatal("cfg.Registry.Enabled() = false, want true")
	}

	if cfg.Registry.URL != "https://registry.example.com" {
		t.Fatalf("Registry.URL = %q, want trailing slash trimmed", cfg.Registry.URL)
	}

	wantBase := "https://github.com/acme/widget/releases/download/v0.2.0"
	if cfg.Registry.DownloadBaseURL != wantBase {
		t.Fatalf("Registry.DownloadBaseURL = %q, want %q", cfg.Registry.DownloadBaseURL, wantBase)
	}

	if cfg.Registry.Source != "acme/widget" {
		t.Fatalf("Registry.Source = %q, want acme/widget", cfg.Registry.Source)
	}

	if cfg.Registry.SourceURL != "https://github.com/acme/widget" {
		t.Fatalf(
			"Registry.SourceURL = %q, want https://github.com/acme/widget",
			cfg.Registry.SourceURL,
		)
	}

	if cfg.Registry.TrustSignature != "" {
		t.Fatalf("Registry.TrustSignature = %q, want empty", cfg.Registry.TrustSignature)
	}
}

func TestBooleanReleaseEnvStrings(t *testing.T) {
	t.Setenv("BINARY", "widget")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")

	cases := []struct {
		name   string
		envVar string
		read   func(releaseconfig.Config) bool
	}{
		{
			name:   "RELEASE_ARCHIVE_INCLUDE_VERSION",
			envVar: "RELEASE_ARCHIVE_INCLUDE_VERSION",
			read: func(cfg releaseconfig.Config) bool {
				return cfg.ArchiveIncludeVersion
			},
		},
		{
			name:   "RELEASE_BINARY_INCLUDE_VERSION",
			envVar: "RELEASE_BINARY_INCLUDE_VERSION",
			read: func(cfg releaseconfig.Config) bool {
				return cfg.BinaryIncludeVersion
			},
		},
		{
			name:   "RELEASE_REQUIRE_GPG_SIGN",
			envVar: "RELEASE_REQUIRE_GPG_SIGN",
			read: func(cfg releaseconfig.Config) bool {
				return cfg.RequireGPGSign
			},
		},
		{
			name:   "REQUIRE_DARWIN_CODESIGN",
			envVar: "REQUIRE_DARWIN_CODESIGN",
			read: func(cfg releaseconfig.Config) bool {
				return cfg.RequireDarwinCodesign
			},
		},
	}

	values := []struct {
		raw  string
		want bool
	}{
		{raw: "true", want: true},
		{raw: "false", want: false},
	}

	for _, testCase := range cases {
		for _, valueCase := range values {
			t.Run(
				testCase.name+"/"+valueCase.raw,
				func(t *testing.T) {
					t.Setenv(testCase.envVar, valueCase.raw)

					cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
					if err != nil {
						t.Fatalf("releaseconfig.Load() error = %v", err)
					}

					if got := testCase.read(cfg); got != valueCase.want {
						t.Fatalf("%s = %t, want %t", testCase.envVar, got, valueCase.want)
					}
				},
			)
		}
	}
}
