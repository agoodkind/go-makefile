package releaseconfig_test

import (
	"slices"
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

func gitRevision(...string) (string, error) {
	return "abcdef1", nil
}

func defaultPlatforms() []string {
	return []string{"linux/amd64"}
}

func TestReleaseTagAndChannel(t *testing.T) {
	t.Setenv("BINARY", "example")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_TAG", "")
	t.Setenv("GITHUB_RUN_NUMBER", "16")

	for _, tc := range []struct {
		ref, name, prerelease      string
		wantRefTag, wantPrerelease bool
	}{
		{"refs/heads/main", "main", "", false, false},
		{"refs/heads/victory", "victory", "true", false, true},
		{"refs/tags/v1.0", "v1.0", "", true, false},
		{"refs/tags/v1.0-rc1", "v1.0-rc1", "true", true, true},
		{"refs/tags/custom", "custom", "", false, false},
		{"", "", "", false, false},
	} {
		t.Run(
			tc.ref,
			func(t *testing.T) {
				t.Setenv("GITHUB_REF", tc.ref)
				t.Setenv("GITHUB_REF_NAME", tc.name)
				t.Setenv("RELEASE_PRERELEASE", tc.prerelease)

				cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
				if err != nil {
					t.Fatal(err)
				}

				if tc.wantRefTag && cfg.Tag != tc.name {
					t.Errorf("tag = %q, want %q", cfg.Tag, tc.name)
				}

				if !tc.wantRefTag && !strings.HasSuffix(cfg.Tag, "-10-"+cfg.ShortSHA) {
					t.Errorf("expected a generated tag, got %q", cfg.Tag)
				}

				if cfg.Prerelease != tc.wantPrerelease {
					t.Errorf("prerelease = %t, want %t", cfg.Prerelease, tc.wantPrerelease)
				}
			},
		)
	}
}

func TestReleasePrereleaseSetting(t *testing.T) {
	t.Setenv("BINARY", "example")
	t.Setenv("RELEASE_BINS", "")

	cases := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "one", value: "1", want: true},
		{name: "true", value: "true", want: true},
		{name: "yes", value: "yes", want: true},
		{name: "on", value: "on", want: true},
		{name: "empty", value: "", want: false},
		{name: "zero", value: "0", want: false},
		{name: "false", value: "false", want: false},
	}
	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				t.Setenv("RELEASE_PRERELEASE", testCase.value)

				cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
				if err != nil {
					t.Fatal(err)
				}

				if cfg.Prerelease != testCase.want {
					t.Fatalf("prerelease = %v, want %v", cfg.Prerelease, testCase.want)
				}
			},
		)
	}
}

func TestLoadReleaseConfigDefaultsToSingleBinary(t *testing.T) {
	t.Setenv("BINARY", "agent-gate")
	t.Setenv("CMD", "")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error: %v", err)
	}

	if cfg.Binary != "agent-gate" {
		t.Fatalf("binary = %q, want agent-gate", cfg.Binary)
	}

	if cfg.MainPkg != "." {
		t.Fatalf("mainPkg = %q, want .", cfg.MainPkg)
	}

	wantBinaries := []releaseconfig.Binary{{Name: "agent-gate", MainPkg: "."}}
	if !slices.Equal(cfg.Binaries, wantBinaries) {
		t.Fatalf("binaries = %#v, want %#v", cfg.Binaries, wantBinaries)
	}
}

func TestLoadReleaseConfigParsesReleaseBins(t *testing.T) {
	t.Setenv("BINARY", "agent-gate")
	t.Setenv("CMD", "./cmd/agent-gate")
	t.Setenv("RELEASE_BINS", "agent-gate:./cmd/agent-gate agentctl:./cmd/agentctl")
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error: %v", err)
	}

	wantBinaries := []releaseconfig.Binary{
		{Name: "agent-gate", MainPkg: "./cmd/agent-gate"},
		{Name: "agentctl", MainPkg: "./cmd/agentctl"},
	}
	if !slices.Equal(cfg.Binaries, wantBinaries) {
		t.Fatalf("binaries = %#v, want %#v", cfg.Binaries, wantBinaries)
	}

	if cfg.Binary != "agent-gate" || cfg.MainPkg != "./cmd/agent-gate" {
		t.Fatalf("primary = %s %s, want agent-gate ./cmd/agent-gate", cfg.Binary, cfg.MainPkg)
	}
}

func TestLoadReleaseConfigRejectsMalformedReleaseBins(t *testing.T) {
	t.Setenv("BINARY", "agent-gate")
	t.Setenv("CMD", "./cmd/agent-gate")
	t.Setenv("RELEASE_BINS", "agent-gate:./cmd/agent-gate malformed")

	_, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err == nil {
		t.Fatal(
			"releaseconfig.Load(gitRevision, defaultPlatforms) error = nil, want malformed RELEASE_BINS error",
		)
	}

	if !strings.Contains(err.Error(), `release: malformed RELEASE_BINS entry "malformed"`) {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error = %v", err)
	}
}

func TestLoadReleaseConfigReordersPrimaryBinaryFirst(t *testing.T) {
	t.Setenv("BINARY", "agent-gate")
	t.Setenv("CMD", "./cmd/agent-gate")
	t.Setenv(
		"RELEASE_BINS",
		"agentctl:./cmd/agentctl agent-gate:./cmd/agent-gate helper:./cmd/helper",
	)
	t.Setenv("RELEASE_PLATFORMS", "linux/amd64")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error: %v", err)
	}

	wantBinaries := []releaseconfig.Binary{
		{Name: "agent-gate", MainPkg: "./cmd/agent-gate"},
		{Name: "agentctl", MainPkg: "./cmd/agentctl"},
		{Name: "helper", MainPkg: "./cmd/helper"},
	}
	if !slices.Equal(cfg.Binaries, wantBinaries) {
		t.Fatalf("binaries = %#v, want %#v", cfg.Binaries, wantBinaries)
	}

	if cfg.Binary != "agent-gate" || cfg.MainPkg != "./cmd/agent-gate" {
		t.Fatalf("primary = %s %s, want agent-gate ./cmd/agent-gate", cfg.Binary, cfg.MainPkg)
	}
}

func TestLoadReleaseConfigRejectsReleaseBinsWithoutPrimary(t *testing.T) {
	t.Setenv("BINARY", "agent-gate")
	t.Setenv("CMD", "./cmd/agent-gate")
	t.Setenv("RELEASE_BINS", "agentctl:./cmd/agentctl helper:./cmd/helper")

	_, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err == nil {
		t.Fatal(
			"releaseconfig.Load(gitRevision, defaultPlatforms) error = nil, want missing primary binary error",
		)
	}

	if !strings.Contains(
		err.Error(),
		`release: RELEASE_BINS must include the primary binary "agent-gate"`,
	) {
		t.Fatalf("releaseconfig.Load(gitRevision, defaultPlatforms) error = %v", err)
	}
}

func TestLoadReleaseConfigBundleIDAndExtraLdflags(t *testing.T) {
	t.Setenv("BINARY", "clyde")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("BUNDLE_ID", "")
	t.Setenv(
		"GO_BUILD_CUSTOM_LDFLAGS",
		"-X goodkind.io/clyde/internal/daemonsupervisor.BuildFingerprint=deadbeef",
	)
	t.Setenv("RELEASE_LDFLAGS", "-X example.com/extra.Flag=1")

	cfg, err := releaseconfig.Load(gitRevision, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load() error: %v", err)
	}

	if cfg.BundleID != "io.goodkind.clyde" {
		t.Fatalf("BundleID = %q, want io.goodkind.clyde", cfg.BundleID)
	}

	if got := cfg.SigningIdentity("clyde"); got != "io.goodkind.clyde" {
		t.Fatalf("SigningIdentity(clyde) = %q, want io.goodkind.clyde", got)
	}

	if got := cfg.SigningIdentity("clyde-helper"); got != "io.goodkind.clyde-helper" {
		t.Fatalf("SigningIdentity(clyde-helper) = %q, want io.goodkind.clyde-helper", got)
	}

	wantLdflags := "-X goodkind.io/clyde/internal/daemonsupervisor.BuildFingerprint=deadbeef -X example.com/extra.Flag=1"
	if cfg.ExtraLdflags != wantLdflags {
		t.Fatalf("ExtraLdflags = %q, want %q", cfg.ExtraLdflags, wantLdflags)
	}
}
