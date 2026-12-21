package history_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"goodkind.io/go-makefile/internal/notice/history"
)

func TestPreparationMakefileKeepsTheLinkPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	target := filepath.Join(root, "real checkout")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(target, "go.mk"), []byte("all:\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	makefile := filepath.Join(link, "go.mk")
	got, err := history.PreparationMakefile(makefile)
	if err != nil {
		t.Fatal(err)
	}

	if got != makefile {
		t.Fatalf("PreparationMakefile(%q) = %q, want the link path", makefile, got)
	}
}

func TestPreparationMakefileRejectsADirectory(t *testing.T) {
	t.Parallel()

	directory := filepath.Join(t.TempDir(), "go.mk")
	if err := os.Mkdir(directory, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := history.PreparationMakefile(directory)
	if !errors.Is(err, history.ErrMakefileType) {
		t.Fatalf(
			"PreparationMakefile(%q) error = %v, want %v",
			directory,
			err,
			history.ErrMakefileType,
		)
	}
}
