# go-makefile agent notes

Unpinned projects that run the bootstrap helper use the latest published
go-mk binary. Test release changes with the bundled rules and test older
consumers with the source archive. Keep the committed bootstrap compatible
with both paths. A local checkout override builds the engine with Go.

The reusable CI pipeline (prepare, compile and quality in parallel, then the
release dry run) is described in [docs/ci/overview.md](docs/ci/overview.md). The
grants and `secrets: inherit` a consumer's `ci.yml` must set to call it are in
[docs/ci/caller.md](docs/ci/caller.md).

## GitHub YAML files (`.github/**/*.yml` and `.github/**/*.yaml`)

Do not add `if:` conditionals or shell `if` / `||` branches to any `.yml` or `.yaml` file under `.github/`, including workflows, reusable workflows, and composite actions. Split distinct triggers, platforms, or build modes into separate workflow files or separate composite actions (for example `compile-go` versus `compile-cgo`, or `setup-cgo-linux` versus `setup-cgo-darwin`) so every step in a file runs unconditionally.

## Local `replace` directives in `go.mod`

The shared `golangci.yml` enables `gomoddirectives.replace-local: true` so
multi-module monorepos can link internal sibling modules with committed relative
`replace` directives instead of `go.work`. Follow these rules when using local
`replace` directives:

- Point every local `replace` at a sibling module inside the same repository.
  Never commit a path outside the repository root.
- Keep externally consumed modules (`go get` and `go install` targets) free of
  local `replace` directives, because Go rejects remote installation of modules
  with relative replacements.
- In multi-module repositories, run `make -C <module> test` and `go mod tidy`
  inside each affected module directory. Running `go test ./...` at the
  repository root skips nested `go.mod` modules.

## Legacy compatibility scripts

`scripts/go-mk-bin.sh`, `scripts/go-mk-sync.sh`, and `scripts/go-mk-fetch-one.sh`
are legacy compatibility shims retained only for older source-archive `go.mk`
consumers. Current consumers run those operations inside the `go-mk` binary
(`resolve-bin` and `provision`). Do not add new features to those scripts.
