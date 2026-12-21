package gomakecmd

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// testCheckoutRoot is the go-makefile checkout path that the tests use.
//
// TestMain sets it before any test runs. The path does not contain spaces.
var testCheckoutRoot string

// TestMain runs the package tests from a checkout path without spaces.
//
// Make splits an include path at every space, and these tests write the
// absolute checkout path into Makefiles. When the checkout path contains a
// space, TestMain links the checkout from a temporary directory and runs the
// tests from that link. Go returns PWD as the working directory when PWD
// points to the current directory. After the change, filepath.Abs returns
// paths under the link.
//
// Checkout path for a checkout at "/Volumes/External Storage/go-makefile":
//
//	/var/folders/xy/T/go-makefile-tests-123/go-makefile
func TestMain(m *testing.M) {
	os.Exit(runFromPathWithoutSpaces(m))
}

func runFromPathWithoutSpaces(m *testing.M) int {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		fmt.Fprintln(os.Stderr, "read the test source file path from runtime.Caller")

		return 1
	}

	checkout := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "..", ".."))
	if !strings.ContainsAny(checkout, " \t") {
		testCheckoutRoot = checkout

		return m.Run()
	}

	linkDir, err := os.MkdirTemp("", "go-makefile-tests-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create a directory for the checkout link: %v\n", err)

		return 1
	}

	defer func() { _ = os.RemoveAll(linkDir) }()

	if strings.ContainsAny(linkDir, " \t") {
		fmt.Fprintf(os.Stderr, "set TMPDIR to a path without spaces: %s\n", linkDir)

		return 1
	}

	link := filepath.Join(linkDir, "go-makefile")
	if err := os.Symlink(checkout, link); err != nil {
		fmt.Fprintf(os.Stderr, "link the checkout without spaces: %v\n", err)

		return 1
	}

	linkedWorkDir := filepath.Join(link, "internal", "gomakecmd")
	if err := os.Chdir(linkedWorkDir); err != nil {
		fmt.Fprintf(os.Stderr, "change to the linked checkout: %v\n", err)

		return 1
	}

	if err := os.Setenv("PWD", linkedWorkDir); err != nil {
		fmt.Fprintf(os.Stderr, "set PWD to the linked checkout: %v\n", err)

		return 1
	}

	testCheckoutRoot = link

	return m.Run()
}
