package gomakecmd

import (
	"errors"
	"log/slog"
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

const (
	workspaceFileMode       = 0o644
	workspaceExecutableMode = 0o755
)

func writeConfinedFile(path string, body []byte) error {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return recordOperationError("open output directory", err)
	}

	defer func() { _ = parent.Close() }()

	name := filepath.Base(path)
	if err := parent.WriteFile(name, body, 0o600); err != nil {
		return recordOperationError("write file within output directory", err)
	}

	// Non-secret workspace files must be readable by non-root host processes
	// when go-mk runs inside a root container.
	return recordOperationError(
		"set file permissions within output directory",
		parent.Chmod(name, workspaceFileMode),
	)
}

func writeAtomicFile(path string, body []byte, mode os.FileMode) error {
	slog.Debug("write atomic file", slog.String("path", path))
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, workspaceExecutableMode); err != nil {
		return recordOperationError("create output directory", err)
	}

	temp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return recordOperationError("stage output file", err)
	}

	defer func() { _ = os.Remove(temp.Name()) }()

	_, writeErr := temp.Write(body)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return recordOperationError("write output file", err)
	}

	if err := os.Chmod(temp.Name(), mode); err != nil {
		return recordOperationError("set output file permissions", err)
	}

	return recordOperationError("install output file", os.Rename(temp.Name(), path))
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
