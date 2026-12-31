# Installer

go-makefile ships one root Go module. The `selfupdate` package lives at [selfupdate](../../selfupdate), and consumers import it as `goodkind.io/go-makefile/selfupdate` from the same module that builds [cmd/go-mk](../../cmd/go-mk) and [cmd/go-mk-install](../../cmd/go-mk-install).

## Binaries

`go-mk` is the build, lint, release, scaffold, and self-update engine. Its command tree includes `selfupdate`, `selfupdate watch`, and `selfupdate install-service` in [internal/gomakecmd/selfupdate_command.go](../../internal/gomakecmd/selfupdate_command.go). The one-shot command calls `selfupdate.RunUpdateCommand`; the watch command calls `selfupdate.RunScheduler`; the service command installs a launchd or systemd user service that runs `go-mk selfupdate watch`.

`go-mk-install` is the standalone first-install bootstrapper. The [installer](../../internal/installer/installer.go) accepts `--repo OWNER/NAME`, `--binary NAME`, `--bin-dir DIR`, `--version TAG`, and post-install arguments after `--`. It uses `selfupdate.InstallReleaseBinary` to resolve the release and install the binary. It then runs the installed binary if the command includes post-install arguments.

## Hosted Script

The hosted [install.sh](../../install.sh) fetches `go-mk-install_<os>_<arch>.tar.gz` and `checksums.txt` from the latest non-draft `agoodkind/go-makefile` release. It verifies the installer asset with `gh release verify-asset` when `gh` is available, falls back to SHA-256 verification when attestation is not required, extracts `go-mk-install`, and passes the consumer install request to it.

With `--version TAG`, the script writes a hidden receipt file beside the installed binary. The receipt records the repository, the tag, and the SHA-256 digest of the binary. When the receipt matches the requested release and the binary, the script uses the installed binary and runs any post-install arguments. Otherwise, it downloads, verifies, and installs the release. GitHub Actions workflows can cache the install directory and run the script in every job.

`GITHUB_TOKEN` is used for GitHub API and asset downloads. The same token is also exposed to `gh` as `GH_TOKEN` when the script verifies the release asset.

## Trust Chain

The first hop trusts the `go-mk-install` release asset from `agoodkind/go-makefile`. The hosted script verifies that asset with GitHub's stable release identity when possible and otherwise requires a checksum match from the same release. Passing `--require-attestation` makes the script fail instead of using the checksum fallback.

Pass `--darwin-image tools` to install the requested binary from the macOS disk image when the release lists its checksum. The image must contain a regular file at its root with the name given by `--binary`. Other platforms and earlier releases use archives.

The installer verifies the checksum and the signed build record in the Sigstore bundle. On macOS, Gatekeeper checks the disk image before the installer mounts it read-only and verifies the extracted executable’s signature. If verification fails, the installer keeps the current executable.

## Release Assets

Each release includes archives for `go-mk` and `go-mk-install`. The package workflow creates a Sigstore bundle for each archive. The release publisher uploads each archive with its bundle.
