package gomakecmd

import (
	"log/slog"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

// Archive names use RELEASE_BINS and the platform rules from make release.
func runReleaseAssets() int {
	cfg, err := loadReleaseConfig()
	if err != nil {
		slog.Error("release assets config failed", slog.Any("err", err))
		writeStderr("go-mk release-assets: " + err.Error() + "\n")

		return 1
	}

	writeStdout(releaseAssetNames(cfg))

	return 0
}

func releaseAssetNames(cfg releaseconfig.Config) string {
	return cfg.AssetNames()
}
