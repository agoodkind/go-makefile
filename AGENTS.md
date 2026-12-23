# go-makefile agent notes

Unpinned projects that run the bootstrap helper use the latest published
go-mk binary. Test release changes with the bundled rules and test older
consumers with the source archive. Keep the committed bootstrap compatible
with both paths. A local checkout override builds the engine with Go.

The reusable CI pipeline (prepare, compile and quality in parallel, then the
release dry run) is described in [docs/ci/overview.md](docs/ci/overview.md). The
grants and `secrets: inherit` a consumer's `ci.yml` must set to call it are in
[docs/ci/caller.md](docs/ci/caller.md).
