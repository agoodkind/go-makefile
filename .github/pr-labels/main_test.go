package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCheckLabels(t *testing.T) {
	directory := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		command := exec.CommandContext(t.Context(), "git", args...)
		command.Dir = directory
		command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	write := func(name string) {
		t.Helper()
		filename := filepath.Join(directory, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() {
		t.Helper()
		git("add", "--all")
		git("commit", "-m", "Update fixture")
	}
	git("init", "--initial-branch=main")
	git("config", "user.name", "PR labels test")
	git("config", "user.email", "pr-labels@example.com")
	write(".old-baseline.txt")
	write("Makefile")
	write("old.txt")
	commit()
	git("branch", "pr")
	write("base-only.mk")
	commit()
	git("switch", "pr")
	git("rm", ".old-baseline.txt")
	git("mv", "Makefile", "renamed.txt")
	git("mv", "old.txt", "renamed.mk")
	write("nested/.lint-baseline.txt")
	write("nested/GNUmakefile")
	write("nested/makefile")
	write("templates/Makefile.tmpl")
	write("testdata/new file.mk")
	write("README.md")
	commit()
	git("switch", "main")
	git("merge", "--no-ff", "--no-edit", "pr")

	baselineError := `Add the allow-baseline-changes label to this PR. Files: ".old-baseline.txt", "nested/.lint-baseline.txt"`
	makefileError := `Add the allow-makefile-changes label to this PR. Files: "Makefile", "nested/GNUmakefile", "nested/makefile", "renamed.mk", "templates/Makefile.tmpl", "testdata/new file.mk"`
	for _, tc := range []struct {
		name   string
		labels map[string]bool
		want   string
	}{
		{name: "neither label", want: baselineError + "\n" + makefileError},
		{name: "baseline label", labels: map[string]bool{baselineLabel: true}, want: makefileError},
		{name: "makefile label", labels: map[string]bool{makefileLabel: true}, want: baselineError},
		{name: "both labels", labels: map[string]bool{baselineLabel: true, makefileLabel: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			if err := checkLabels(t.Context(), directory, tc.labels); err != nil {
				got = err.Error()
			}
			if got != tc.want {
				t.Fatalf("checkLabels() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnrelatedChangesNeedNeitherLabel(t *testing.T) {
	paths := []string{"README.md", "internal/baseline/baseline.go", "nested/makefile.go"}
	if err := missingLabels(paths, nil); err != nil {
		t.Fatal(err)
	}
}
