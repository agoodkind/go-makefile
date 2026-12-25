package release_test

import (
	"slices"
	"testing"

	"goodkind.io/go-makefile/internal/release"
	"goodkind.io/go-makefile/internal/releaseconfig"
)

type signedBinaryCall struct {
	bin          string
	identity     string
	entitlements string
}

func TestSignDarwinPassesResolvedSigningIdentityPerBinary(t *testing.T) {
	t.Setenv("QUILL_SIGN_P12", "base64-p12")

	var calls []signedBinaryCall
	runner := release.New(
		nil,
		nil,
		nil,
		func() (string, error) { return "/usr/local/bin/quill", nil },
		func(quill string, bin string, identity string, entitlements string) error {
			if quill != "/usr/local/bin/quill" {
				t.Fatalf("quill = %q, want /usr/local/bin/quill", quill)
			}

			calls = append(
				calls,
				signedBinaryCall{
					bin:          bin,
					identity:     identity,
					entitlements: entitlements,
				},
			)

			return nil
		},
		nil,
		func(string) {},
	)

	cfg := releaseconfig.Config{
		Binary:   "go-mk",
		BundleID: "io.goodkind.go-mk",
		Binaries: []releaseconfig.Binary{
			{Name: "go-mk", MainPkg: "./cmd/go-mk"},
			{Name: "go-mk-install", MainPkg: "./cmd/go-mk-install"},
		},
		Platforms:    []string{"darwin/arm64", "linux/amd64"},
		DistDir:      "dist",
		Entitlements: "entitlements.plist",
	}
	if err := runner.SignDarwin(cfg); err != nil {
		t.Fatalf("SignDarwin() error = %v", err)
	}

	want := []signedBinaryCall{
		{
			bin:          "dist/go-mk_darwin_arm64/go-mk",
			identity:     "io.goodkind.go-mk",
			entitlements: "entitlements.plist",
		},
		{
			bin:          "dist/go-mk-install_darwin_arm64/go-mk-install",
			identity:     "io.goodkind.go-mk-install",
			entitlements: "entitlements.plist",
		},
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("SignDarwin calls = %#v, want %#v", calls, want)
	}
}
