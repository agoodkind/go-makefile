//go:build darwin

package dirhide_test

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"goodkind.io/go-makefile/internal/gomakecmd/dirhide"
)

func TestHideSetsHiddenFlagOnDarwin(t *testing.T) {
	target := filepath.Join(t.TempDir(), ".make")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", target, err)
	}

	dirhide.Hide(target)

	var stat unix.Stat_t
	if err := unix.Stat(target, &stat); err != nil {
		t.Fatalf("stat %s: %v", target, err)
	}

	if stat.Flags&unix.UF_HIDDEN == 0 {
		t.Fatalf("%s flags = %#x, want UF_HIDDEN (%#x) set", target, stat.Flags, unix.UF_HIDDEN)
	}
}
