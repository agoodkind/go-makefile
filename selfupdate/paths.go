package selfupdate

import (
	"os"
	"path/filepath"
	"runtime"
)

// DefaultStatePath returns the updater state file path.
//
// It places state for the requested binary under the XDG state directory.
//
// For example, binary "go-mk" with XDG_STATE_HOME unset and the home
// directory set to "/home/user" resolves to
// "/home/user/.local/state/go-mk/update-state.json".
func DefaultStatePath(binary string) string {
	return filepath.Join(defaultStateBaseDir(), binary, "update-state.json")
}

// DefaultCacheDir returns the updater cache directory.
//
// It uses XDG_CACHE_HOME when set and the platform cache directory otherwise.
//
// For example, binary "go-mk" with XDG_CACHE_HOME="/tmp/cache" returns
// "/tmp/cache/go-mk/update".
func DefaultCacheDir(binary string) string {
	return filepath.Join(defaultCacheBaseDir(), binary, "update")
}

func defaultStateBaseDir() string {
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return base
	}

	return filepath.Join(userHomeDir(), ".local", "state")
}

func defaultCacheBaseDir() string {
	if base := os.Getenv("XDG_CACHE_HOME"); base != "" {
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

	return os.Getenv("HOME")
}
