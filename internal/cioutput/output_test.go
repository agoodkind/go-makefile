package cioutput_test

import (
	"os"
	"path/filepath"
	"testing"

	"goodkind.io/go-makefile/internal/cioutput"
)

func TestWriteRejectsOutputSymlinkOutsideDirectory(t *testing.T) {
	t.Parallel()

	const original = "unchanged\n"
	target := filepath.Join(t.TempDir(), "unrelated")
	if err := os.WriteFile(target, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	output := filepath.Join(t.TempDir(), "output")
	if err := os.Symlink(target, output); err != nil {
		t.Fatal(err)
	}

	if err := cioutput.Write(output, "changed=true\n"); err == nil {
		t.Error("Write accepted a symbolic link outside the output directory")
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}

	if string(data) != original {
		t.Errorf("unrelated file contains %q, want %q", data, original)
	}
}
