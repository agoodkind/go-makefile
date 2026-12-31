package gomakecmd_test

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

const (
	cgoOnlyPackage = "package cgoonly\n\n// int one(void) { return 1; }\nimport \"C\"\n\nfunc One() int { return int(C.one()) }\n"
	cgoUserPackage = "package user\n\nimport \"example.com/consumer/cgoonly\"\n\nfunc Value() int { return cgoonly.One() }\n"
)

// The notice runs in the freebsd pass on every host. That pass does not build
// the linux test file.
func TestNoticeRecordsTestFindingsInFilesForAnotherPlatform(t *testing.T) {
	t.Parallel()

	consumerDir := newConsumerRepositoryWithNotice(t, "2")
	writeConsumerFile(
		t,
		consumerDir,
		"widget/widget_linux_test.go",
		"//go:build linux\n\npackage widget\n\nimport \"testing\"\n\nfunc TestDoubleOnLinux(t *testing.T) {\n\tif Double(5) != 10 {\n\t\tt.Fatal(\"Double(5) != 10\")\n\t}\n}\n",
	)
	runConsumerGit(t, consumerDir, beforeNoticeDate, "add", "widget/widget_linux_test.go")
	runConsumerGit(
		t,
		consumerDir,
		beforeNoticeDate,
		"commit",
		"--quiet",
		"--message",
		"Add a platform test before the notice",
	)

	output, err := runConsumerMake(
		consumerDir,
		"staticcheck-extra",
		"GO_MK_PLATFORMS=freebsd/amd64 linux/amd64",
		testAnalyzerFlags,
	)
	if err != nil {
		t.Fatalf("gate failed after the notice: %v\n%s", err, output)
	}

	baseline := readConsumerFile(t, consumerDir, baselineFileName)

	for _, want := range []string{olderTestFinding, "widget/widget_linux_test.go:3:9"} {
		if !strings.Contains(baseline, want) {
			t.Fatalf("notice output lacks %s:\n%s", want, baseline)
		}
	}
}

// For another platform, go-mk analyzes with cgo off, and the cgo package does
// not build.
func TestNoticeRecordsNoBuildErrorsFromAnotherPlatform(t *testing.T) {
	t.Parallel()

	consumerDir := newConsumerRepositoryWithNotice(t, "2")
	writeConsumerFile(t, consumerDir, "cgoonly/cgoonly.go", cgoOnlyPackage)
	writeConsumerFile(t, consumerDir, "user/user.go", cgoUserPackage)

	output, err := runConsumerMake(
		consumerDir,
		"staticcheck-extra",
		"GO_MK_PLATFORMS=",
		testAnalyzerFlags,
	)
	if err != nil {
		t.Fatalf("gate failed after the notice: %v\n%s", err, output)
	}

	baseline := readConsumerFile(t, consumerDir, baselineFileName)
	if !strings.Contains(baseline, olderTestFinding) {
		t.Fatalf("notice output lacks %s:\n%s", olderTestFinding, baseline)
	}

	for _, unwanted := range []string{"user/user.go", "build constraints", "analysis skipped"} {
		if strings.Contains(baseline, unwanted) {
			t.Fatalf("notice output contains %q:\n%s", unwanted, baseline)
		}
	}

	if applied := readConsumerFile(t, consumerDir, appliedNoticeFile); applied != "1\n2\n" {
		t.Fatalf("applied notices = %q, want notices 1 and 2", applied)
	}
}

func TestNoticeStopsWhenAnotherPlatformPackageDoesNotBuild(t *testing.T) {
	t.Parallel()

	otherOS := "darwin"
	if runtime.GOOS == "darwin" {
		otherOS = "linux"
	}

	consumerDir := newConsumerRepositoryWithNotice(t, "2")
	writeConsumerFile(t, consumerDir, "cgoonly/cgoonly.go", cgoOnlyPackage)
	writeConsumerFile(t, consumerDir, "user/user.go", cgoUserPackage)
	writeConsumerFile(
		t,
		consumerDir,
		"user/user_other_test.go",
		"//go:build "+otherOS+"\n\npackage user_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/consumer/user\"\n)\n\nfunc TestValue(t *testing.T) {\n\tif user.Value() != 1 {\n\t\tt.Fatal(\"Value() != 1\")\n\t}\n}\n",
	)

	output, _ := runConsumerMake(
		consumerDir,
		"staticcheck-extra",
		"GO_MK_PLATFORMS="+runtime.GOOS+"/"+runtime.GOARCH+" "+otherOS+"/"+runtime.GOARCH,
		testAnalyzerFlags,
	)
	if !strings.Contains(output, "staticcheck-extra cannot build ./user for "+otherOS+"/") {
		t.Fatalf("output lacks the build prerequisite for ./user:\n%s", output)
	}

	if applied := readConsumerFile(t, consumerDir, appliedNoticeFile); applied != "1\n" {
		t.Fatalf("applied notices = %q, want only notice 1", applied)
	}
}

func TestNoticeCommitsFindingsAcrossPlatforms(t *testing.T) {
	t.Parallel()

	const lookup = "package widget\n\nimport \"os\"\n\nfunc mode() string { return os.Getenv(\"APP_MODE\") }\n"
	const example = `package widget

// Mode returns an integer.
//
// Mode always returns one.
//
// Example:
//
//     fmt.Println(Mode()) // 1
func Mode() int { return 1 }
`

	for _, test := range []struct{ id, source, match string }{
		{"24", example, "doc_structure:"},
		{"25", lookup, "env_key_constants:"},
	} {
		t.Run(
			test.id,
			func(t *testing.T) {
				consumer := newConsumerRepositoryWithNotice(t, test.id)
				other := addPlatformSources(t, consumer, test.source)

				platforms := runtime.GOOS + "/" + runtime.GOARCH + " " + other + "/" + runtime.GOARCH
				output, err := runConsumerMake(
					consumer,
					"go-mk-notice",
					"GO_MK_PLATFORMS="+platforms,
					"GIT_CONFIG_GLOBAL="+os.DevNull,
					"GIT_CONFIG_NOSYSTEM=1",
					"GIT_AUTHOR_NAME=Test",
					"GIT_AUTHOR_EMAIL=test@example.com",
					"GIT_COMMITTER_NAME=Test",
					"GIT_COMMITTER_EMAIL=test@example.com",
				)
				if err != nil || !strings.Contains(output, "go-makefile committed") {
					t.Fatalf("notice failed: %v\n%s", err, output)
				}

				for _, file := range []string{"mode.go", "key_" + other + ".go"} {
					pattern := file + ":.*" + test.match
					runConsumerGit(
						t,
						consumer,
						beforeNoticeDate,
						"grep",
						"-q",
						pattern,
						"HEAD",
						"--",
						baselineFileName,
					)
				}

				runConsumerGit(
					t,
					consumer,
					beforeNoticeDate,
					"grep",
					"-q",
					"^"+test.id+"$",
					"HEAD",
					"--",
					appliedNoticeFile,
				)
			},
		)
	}
}

func addPlatformSources(t *testing.T, consumer, source string) string {
	t.Helper()

	other := "linux"
	if runtime.GOOS == other {
		other = "darwin"
	}

	writeConsumerFile(t, consumer, "cgoonly/cgoonly.go", cgoOnlyPackage)
	writeConsumerFile(t, consumer, "user/user.go", cgoUserPackage)
	writeConsumerFile(t, consumer, "user/other_"+other+".go", "package user\n\nfunc other() {}\n")

	writeConsumerFile(t, consumer, "widget/mode.go", source)
	key := strings.NewReplacer("APP_MODE", "APP_KEY", "mode()", "key()", "Mode", "Key")
	writeConsumerFile(t, consumer, "widget/key_"+other+".go", key.Replace(source))
	runConsumerGit(t, consumer, beforeNoticeDate, "add", ".")
	runConsumerGit(
		t,
		consumer,
		beforeNoticeDate,
		"commit",
		"-m",
		"Add cgo dependency and platform sources",
	)

	return other
}
