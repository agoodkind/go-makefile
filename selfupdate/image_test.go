package selfupdate_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"goodkind.io/go-makefile/selfupdate"
)

const testImageName = "tools_darwin_arm64.dmg"

func TestSharedDiskImage(t *testing.T) {
	fixture := newReleaseFixture(t, nil)
	fixture.archives[testImageName] = []byte("signed image")
	target := t.TempDir()
	options := fixture.options(t, "cli", target, t.TempDir(), "version")
	var calls []string

	run := func(_ context.Context, tool string, args ...string) error {
		calls = append(calls, filepath.Base(tool)+" "+args[0])
		switch args[0] {
		case "attach":
			if !slices.Contains(args, "-readonly") {
				t.Fatal("expected a read-only mount")
			}

			mount := args[len(args)-2]
			if err := os.Mkdir(mount, 0o700); err != nil {
				t.Fatal(err)
			}

			for _, name := range []string{"client-full", "daemon"} {
				if err := os.WriteFile(
					filepath.Join(mount, name),
					[]byte(name),
					0o755,
				); err != nil {
					t.Fatal(err)
				}
			}

			if err := os.Symlink("daemon", filepath.Join(mount, "link")); err != nil {
				t.Fatal(err)
			}
		case "detach":
			if err := os.RemoveAll(args[1]); err != nil {
				t.Fatal(err)
			}
		}

		return nil
	}

	extract, closeImages := selfupdate.ImageOperationsForTest(t, options, fixtureAttestation, run)
	cfg := options.Config
	cfg.DarwinImage = "tools"
	cfg.MaxBinaryBytes = 100
	cfg.DarwinMember = "client-full"
	for _, name := range []string{"client-full", "daemon"} {
		candidate, cleanup, err := extract(cfg, target)
		if err != nil {
			t.Fatal(err)
		}

		selfupdate.AssertFileBytesForTest(t, candidate, []byte(name))
		cleanup()
		cfg.Binary = "daemon"
		cfg.DarwinMember = ""
	}

	for _, invalid := range []string{"link", "../daemon", "missing"} {
		cfg.DarwinMember = invalid
		if _, _, err := extract(cfg, target); err == nil {
			t.Fatalf("accepted invalid member %q", invalid)
		}
	}

	cfg.DarwinMember = "daemon"
	cfg.MaxBinaryBytes = 1
	if _, _, err := extract(cfg, target); err == nil {
		t.Fatal("accepted oversized executable")
	}

	if err := closeImages(); err != nil {
		t.Fatal(err)
	}

	want := []string{"codesign --verify", "spctl --assess", "hdiutil attach", "hdiutil detach"}
	if !slices.Equal(calls, want) {
		t.Fatalf("commands = %v, want %v", calls, want)
	}
}

func TestGatekeeperRejectionStopsUpdateBeforeMount(t *testing.T) {
	fixture := newReleaseFixture(t, nil)
	fixture.archives[testImageName] = []byte("rejected image")
	target := t.TempDir()
	options := fixture.options(t, "cli", target, t.TempDir(), "version")
	options.Config.DarwinImage = "tools"
	rejection := errors.New("Gatekeeper rejected image")

	run := func(_ context.Context, tool string, _ ...string) error {
		switch filepath.Base(tool) {
		case "spctl":
			return rejection
		case "hdiutil":
			t.Fatal("mounted rejected image")
		}

		return nil
	}

	extract, _ := selfupdate.ImageOperationsForTest(t, options, fixtureAttestation, run)
	if _, _, err := extract(options.Config, target); !errors.Is(err, rejection) {
		t.Fatalf("expected Gatekeeper rejection, got %v", err)
	}
}
