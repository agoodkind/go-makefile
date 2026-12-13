package releaseconfig_test

import (
	"strings"
	"testing"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	testLibraryTargetSHA = "0123456789abcdef0123456789abcdef01234567"
	testLibraryShortSHA  = "0123456"
	testLibraryMainRef   = "refs/heads/main"
	testLibraryMainName  = "main"
	testLibraryNextTag   = "v0.5.1"
	testLibraryInitTag   = "v0.1.0"
	testLibraryCustomTag = "v0.5.0"
)

func TestLoadLibraryConfigAllowsEmptyBinaryAndDefaultsToSemver(t *testing.T) {
	t.Setenv("LIBRARY", "1")
	t.Setenv("BINARY", "")
	t.Setenv("CMD", "")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_PLATFORMS", "")
	t.Setenv("RELEASE_TAG", "")
	t.Setenv("RELEASE_TAG_FORMAT", "")
	t.Setenv("RELEASE_SEMVER_INITIAL", "")
	t.Setenv("GITHUB_REF", testLibraryMainRef)
	t.Setenv("GITHUB_REF_NAME", testLibraryMainName)
	t.Setenv("GITHUB_SHA", testLibraryTargetSHA)

	gitStub := func(args ...string) (string, error) {
		if len(args) > 0 && args[0] == "tag" {
			return "v0.4.0\nv0.5.0\n", nil
		}

		return testLibraryShortSHA, nil
	}

	cfg, err := releaseconfig.Load(gitStub, defaultPlatforms)
	if err != nil {
		t.Fatalf("releaseconfig.Load() error = %v", err)
	}

	if !cfg.Library {
		t.Fatal("cfg.Library = false, want true")
	}

	if cfg.Binary != "" {
		t.Fatalf("cfg.Binary = %q, want empty", cfg.Binary)
	}

	if cfg.MainPkg != "" {
		t.Fatalf("cfg.MainPkg = %q, want empty", cfg.MainPkg)
	}

	if len(cfg.Binaries) != 0 {
		t.Fatalf("cfg.Binaries = %#v, want empty", cfg.Binaries)
	}

	if len(cfg.Platforms) != 0 {
		t.Fatalf("cfg.Platforms = %#v, want empty", cfg.Platforms)
	}

	if cfg.TagFormat != releaseconfig.TagFormatSemver {
		t.Fatalf("cfg.TagFormat = %q, want %q", cfg.TagFormat, releaseconfig.TagFormatSemver)
	}

	if cfg.Tag != testLibraryNextTag {
		t.Fatalf("cfg.Tag = %q, want %s", cfg.Tag, testLibraryNextTag)
	}

	if got := cfg.AssetNames(); got != "" {
		t.Fatalf("cfg.AssetNames() = %q, want empty", got)
	}
}

func TestLoadLibraryConfigHonorsSemverInitialAndExplicitTagFormat(t *testing.T) {
	t.Setenv("LIBRARY", "1")
	t.Setenv("BINARY", "")
	t.Setenv("CMD", "")
	t.Setenv("RELEASE_BINS", "")
	t.Setenv("RELEASE_TAG", "")
	t.Setenv("GITHUB_REF", testLibraryMainRef)
	t.Setenv("GITHUB_REF_NAME", testLibraryMainName)
	t.Setenv("GITHUB_RUN_NUMBER", "16")

	cases := []struct {
		name       string
		tagFormat  string
		initial    string
		tags       string
		wantFormat releaseconfig.TagFormat
		wantTag    string
		wantSuffix string
	}{
		{
			name:       "default initial semver with no tags",
			tagFormat:  "",
			initial:    "",
			tags:       "",
			wantFormat: releaseconfig.TagFormatSemver,
			wantTag:    testLibraryInitTag,
		},
		{
			name:       "explicit semver with custom initial",
			tagFormat:  "semver",
			initial:    testLibraryCustomTag,
			tags:       "",
			wantFormat: releaseconfig.TagFormatSemver,
			wantTag:    testLibraryCustomTag,
		},
		{
			name:       "explicit timestamp override",
			tagFormat:  "timestamp",
			initial:    "",
			tags:       "v0.5.0\n",
			wantFormat: releaseconfig.TagFormatTimestamp,
			wantSuffix: "-10-abcdef1",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				t.Setenv("RELEASE_TAG_FORMAT", testCase.tagFormat)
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

				if cfg.TagFormat != testCase.wantFormat {
					t.Fatalf("cfg.TagFormat = %q, want %q", cfg.TagFormat, testCase.wantFormat)
				}

				if testCase.wantTag != "" && cfg.Tag != testCase.wantTag {
					t.Fatalf("cfg.Tag = %q, want %q", cfg.Tag, testCase.wantTag)
				}

				if testCase.wantSuffix != "" && !strings.HasSuffix(cfg.Tag, testCase.wantSuffix) {
					t.Fatalf("cfg.Tag = %q, want suffix %q", cfg.Tag, testCase.wantSuffix)
				}
			},
		)
	}
}

func TestLoadBinaryConfigStillRequiresBinaryWhenLibraryDisabled(t *testing.T) {
	t.Setenv("BINARY", "")
	t.Setenv("CMD", "")
	t.Setenv("RELEASE_BINS", "")

	for _, value := range []string{"", "0", "false"} {
		t.Run(
			"library="+value,
			func(t *testing.T) {
				t.Setenv("LIBRARY", value)

				_, err := releaseconfig.Load(gitRevision, defaultPlatforms)
				if err == nil {
					t.Fatal("releaseconfig.Load() error = nil, want missing BINARY error")
				}

				if !strings.Contains(err.Error(), "release: BINARY is not set") {
					t.Fatalf("releaseconfig.Load() error = %v, want missing BINARY error", err)
				}
			},
		)
	}
}
