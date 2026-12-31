package gomakecmd_test

import (
	"path/filepath"
	"testing"

	gomk "goodkind.io/go-makefile/internal/gomakecmd"
)

func TestReleaseAssetsListsEveryBinaryAndPlatform(t *testing.T) {
	t.Parallel()

	repoRoot := gomk.TestRepositoryRoot(t)

	consumerDir := newReleaseMakeFixture(t)
	bundledGoMK := writeBundledGoMKFixture(t, consumerDir)
	copyMakeContractFile(
		t,
		filepath.Join(repoRoot, "go-release.mk"),
		filepath.Join(consumerDir, ".make", "go-release.mk"),
	)
	makefile := "GO_MK_DEV_DIR := " + repoRoot + "\n_GO_MK_PROVISIONED := 1\n" +
		"GO_MK_BIN := $(CURDIR)/.make/go-mk\n" +
		"GO_MK_MODULES := go-release.mk\n" +
		"BINARY := widget\nCMD := ./widget\n" +
		"RELEASE_BINS := widget:./widget widget-cgo:./widget:cgo=1,platforms=linux/amd64\n" +
		"include " + bundledGoMK + "\n"
	writeConsumerFile(t, consumerDir, "Makefile", makefile)

	output, err := runConsumerMake(
		consumerDir,
		"--silent",
		"go-mk-release-assets",
		"RELEASE_PLATFORMS=linux/amd64 linux/arm64",
	)
	if err != nil {
		t.Fatalf("make go-mk-release-assets: %v\n%s", err, output)
	}

	want := "widget_linux_amd64.tar.gz\nwidget_linux_arm64.tar.gz\nwidget-cgo_linux_amd64.tar.gz\n"
	if output != want {
		t.Fatalf("output = %q, want %q", output, want)
	}
}

func newReleaseMakeFixture(t *testing.T) string {
	t.Helper()

	consumerDir := t.TempDir()
	runConsumerGit(t, consumerDir, afterNoticeDate, "init", "--quiet", "--initial-branch=main")
	runConsumerGit(
		t,
		consumerDir,
		afterNoticeDate,
		"commit",
		"--quiet",
		"--allow-empty",
		"-m",
		"Add release fixture",
	)
	gomk.SeedTestEngine(t, consumerDir)
	writeConsumerFile(t, consumerDir, ".make/golangci.yml", "version: \"2\"\n")

	return consumerDir
}
