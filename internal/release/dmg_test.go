package release_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	dmgLayoutEnv           = "RELEASE_DMG_LAYOUT"
	releasePlatformsEnv    = "RELEASE_PLATFORMS"
	notaryIssuerEnv        = "APPLE_NOTARY_ISSUER_ID"
	notaryKeyIDEnv         = "APPLE_NOTARY_KEY_ID"
	notaryKeyEnv           = "APPLE_NOTARY_KEY_BASE64"
	developerIDP12Env      = "APPLE_DEVELOPER_ID_P12_BASE64"
	developerIDPasswordEnv = "APPLE_DEVELOPER_ID_P12_PASSWORD"
)

func TestDiskImages(t *testing.T) {
	for _, scenario := range []string{
		"accepted",
		"rejected",
		"missing ticket",
		"unsigned executable",
	} {
		t.Run(
			scenario,
			func(t *testing.T) {
				stageDiskTest(t)

				var signed, submitted, checked bool
				err := release.DiskImages(
					t.Context(),
					func(_ context.Context, tool string, args ...string) ([]byte, error) {
						switch tool {
						case "xorriso":
							payload := args[len(args)-1]
							data, readErr := os.ReadFile(filepath.Join(payload, "app"))
							if readErr != nil || string(data) != "binary" {
								t.Fatalf("linked executable: %q, %v", data, readErr)
							}
						case "dmg":
							if args[len(args)-1] != "dist/dmg/app_darwin_arm64.dmg" {
								t.Fatalf("image arguments: %v", args)
							}
						case "rcodesign":
							switch args[0] {
							case "sign":
								signed = true
							case "notary-submit":
								submitted = signed && slices.Contains(args, "--staple")
								if scenario == "rejected" {
									return nil, os.ErrPermission
								}
							case "print-signature-info":
								if scenario == "unsigned executable" {
									return nil, nil
								}

								report := "apple_certificate_profile: developer-id-application\nsignature_verifies: true\n"
								if filepath.Ext(args[1]) == ".dmg" {
									checked = submitted
									if scenario != "missing ticket" {
										report += "- slot: Ticket (65538)\n"
									}
								}

								return []byte(report), nil
							}
						}

						return nil, nil
					},
				)
				switch scenario {
				case "accepted":
					if err != nil || !checked {
						t.Fatalf("image verification: checked=%v err=%v", checked, err)
					}
				case "rejected":
					if !errors.Is(err, os.ErrPermission) || checked {
						t.Fatalf("notarization: checked=%v err=%v", checked, err)
					}
				case "missing ticket":
					if err == nil || !checked {
						t.Fatalf("missing ticket: checked=%v err=%v", checked, err)
					}
				case "unsigned executable":
					if err == nil || signed {
						t.Fatalf("unsigned input: signed=%v err=%v", signed, err)
					}
				}
			},
		)
	}
}

func stageDiskTest(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv(dmgLayoutEnv, `{"name":"app","binaries":{"tool":"daemon"},"links":{"app":"daemon"}}`)
	t.Setenv(releasePlatformsEnv, "linux/amd64 darwin/arm64")
	t.Setenv(developerIDP12Env, "dGVzdA==")
	t.Setenv(developerIDPasswordEnv, "example")
	t.Setenv(notaryKeyEnv, "dGVzdA==")
	t.Setenv(notaryKeyIDEnv, "example")
	t.Setenv(notaryIssuerEnv, "example")
	if err := os.MkdirAll("archives/tool_darwin_arm64", 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("archives/tool_darwin_arm64/tool", []byte("binary"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := release.Archives(releaseconfig.Config{
		Binary:    "tool",
		Binaries:  []releaseconfig.Binary{{Name: "tool", MainPkg: "."}},
		Platforms: []string{"darwin/arm64"},
		DistDir:   "archives",
	})
	if err != nil {
		t.Fatal(err)
	}
}
