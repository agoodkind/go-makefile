package selfupdate

import (
	"os"
	"path/filepath"
	"runtime"
)

const (
	xdgStateHomeEnv = "XDG_STATE_HOME"
	xdgCacheHomeEnv = "XDG_CACHE_HOME"
	homeEnv         = "HOME"
)

// DefaultStatePath returns the updater state file path.
//
// It places state for the requested binary under the XDG state directory.
//
//	path := DefaultStatePath("go-mk")
//	fmt.Println(filepath.Base(path)) // update-state.json
func DefaultStatePath(binary string) string {
	return filepath.Join(defaultStateBaseDir(), binary, "update-state.json")
}

// DefaultCacheDir returns the updater cache directory.
//
// It uses XDG_CACHE_HOME when set and the platform cache directory otherwise.
//
//	dir := DefaultCacheDir("go-mk")
//	archive := filepath.Join(dir, "go-mk_darwin_arm64.tar.gz")
//	fmt.Println(archive) // The archive stays in the updater cache.
func DefaultCacheDir(binary string) string {
	return filepath.Join(defaultCacheBaseDir(), binary, "update")
}

func defaultStateBaseDir() string {
	if base := os.Getenv(xdgStateHomeEnv); base != "" {
		return base
	}

	return filepath.Join(userHomeDir(), ".local", "state")
}

func defaultCacheBaseDir() string {
	if base := os.Getenv(xdgCacheHomeEnv); base != "" {
		return base
	}

	home := userHomeDir()
	if runtime.GOOS == darwinOS {
		return filepath.Join(home, "Library", "Caches")
	}

	return filepath.Join(home, ".cache")
}

func userHomeDir() string {
	home, err := os.UserHomeDir()
	if err == nil {
		return home
	}

	return os.Getenv(homeEnv)
}
