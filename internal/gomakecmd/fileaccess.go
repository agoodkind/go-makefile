package gomakecmd

import (
	"errors"
	"os"
	"path/filepath"
)

func readConfinedFile(path string) ([]byte, error) {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}

	if err != nil {
		return nil, recordOperationError("open input directory", err)
	}

	defer func() { _ = parent.Close() }()
	body, err := parent.ReadFile(filepath.Base(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}

	return body, recordOperationError("read file within input directory", err)
}

func writeConfinedFile(path string, body []byte) error {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return recordOperationError("open output directory", err)
	}

	defer func() { _ = parent.Close() }()

	err = parent.WriteFile(filepath.Base(path), body, 0o600)

	return recordOperationError("write file within output directory", err)
}

func inspectAuthorizedPath(path string) (os.FileInfo, bool) {
	// Explicit tool paths may point at a package manager's symlink.
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, false
	}

	parent, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return nil, false
	}

	defer func() { _ = parent.Close() }()
	info, err := parent.Stat(filepath.Base(target))

	return info, err == nil
}
