# go-makefile

The go-mk binary runs shared build, lint, and release commands for Go projects.
Make runs project prerequisites before each command.

## Adopt it in your repo

1. Run from the repo root:
   `curl -fsSL https://raw.githubusercontent.com/agoodkind/go-makefile/main/scaffold.sh | bash -s -- --yes`
2. Commit the generated or repaired `Makefile`, `bootstrap.mk`, `.github/workflows/ci.yml`, and `.gitignore`.
3. CI: scaffold scaffolds `.github/workflows/ci.yml` when none exists, calling `uses: agoodkind/go-makefile/.github/workflows/_ci.yml@main`. When a `ci.yml` already calls that workflow, scaffold repairs the caller job's permissions in place (granting `contents: read`, `id-token: write`, and `attestations: write`) and adds `secrets: inherit`, while preserving the job's inputs, comments, and formatting. See [docs/ci/caller.md](docs/ci/caller.md) for why each grant is required and for the `GH_TOKEN` test-environment note. The scaffolded workflow triggers on `push` to every branch (`branches: ['**']`) with a `concurrency` cancel group, so every branch runs CI exactly once with no duplicate `pull_request` run; same-repo PRs still show these checks because GitHub matches checks to the head commit SHA, and `'**'` excludes tags so releases are untouched. A `ci.yml` that does not call the reusable workflow is left unchanged, so a repo with a fully custom workflow keeps it. A repo that accepts fork PRs can add a fork-guarded `pull_request` trigger.
4. Releases: add a workflow that sets `uses: agoodkind/go-makefile/.github/workflows/_release.yml@main` with `permissions: contents: write, id-token: write, attestations: write` and `secrets: inherit`. A consumer that ships darwin release artifacts and wants the whole release to fail closed when Apple signing material is absent can also pass `with: require_darwin_codesign: true`. Linux-only releases are unaffected because the check only applies when `RELEASE_PLATFORMS` includes `darwin`. Library repositories (`LIBRARY := 1` with `GO_MK_MODULES := go-build.mk go-release.mk`) call `uses: agoodkind/go-makefile/.github/workflows/_release_library.yml@main` with `permissions: contents: write` for tag-only SemVer releases.
5. Run `make` to list targets or `make build` to validate and compile the project.

## Notes

- `scaffold.sh` is a thin wrapper around
  `go run goodkind.io/go-makefile/cmd/go-mk@main scaffold`. Pass
  `--module=<path>` for a new repo when inference from git remote or directory
  name is not enough.
- Existing projects keep their committed Makefiles. On the next source refresh,
  the previous engine installs the updated [bootstrap helper](scripts/go-mk-bootstrap.sh).
  The next Make invocation uses that helper to check the latest release.
  The helper verifies the archive checksum before replacing the cached binary.
  The binary installs its own Make rules, notices, and lint configuration.
- Set `GO_MK_DEV_DIR` to test a local checkout. A source pin other than
  `main` keeps the archive for that revision. Set `_GO_MK_PROVISIONED=1`
  to use a complete cache offline.
- Repos that generate source before compiling (for example a tree-sitter parser
  or proto) set `GO_MK_GENERATE` to the codegen target name(s) before
  `include bootstrap.mk`. go.mk runs them as an order-only prerequisite of every
  build, vet, test, govulncheck, and lint target the CI matrix calls, including
  the split legs `lint-golangci`, `lint-deadcode`, and `staticcheck-extra`, so a
  consumer never threads the prerequisite per leg. The textual legs `lint-format`
  and `lint-gocyclo` are excluded because they never compile a package. If that
  repo wants cheap docs-only skips in reusable CI, set `GO_MK_GENERATE_INPUTS`
  to the repo-relative input dirs whose changes should force the gates (for
  example `shim injector api`). If `GO_MK_GENERATE` is set but
  `GO_MK_GENERATE_INPUTS` is empty, `ci-changed` fails safe to `changed=true`
  and always runs. Multiple targets or dirs are space-separated; unset is a
  no-op.
- Do not commit `go.work`; scaffold gitignores `go.work` and `go.work.sum`.
  When a repo depends on a module the proxy cannot build on its own (for example
  `gksyntax`), set `GO_MK_WORKSPACE_USE` to the workspace use-paths (for example
  `. third_party/gksyntax`) before `include bootstrap.mk`, and go.mk generates a
  gitignored `go.work` from those paths before each build. See
  [docs/workspace/routing.md](docs/workspace/routing.md) for the policy and the
  reasons behind it.
- Repos that link external C libraries through cgo set `GO_MK_CGO_DEPS` to the
  dependency names before `include bootstrap.mk` and define one
  `go-mk-cgo-dep-<dep>` target per name. go.mk provisions the libraries before
  every compile-bearing target, exports `PKG_CONFIG_PATH`, and resolves the
  cross toolchain into `CC`/`CXX` per build target. See
  [docs/cgo/overview.md](docs/cgo/overview.md) for the contract.
- Repos that ship a self-updating binary or daemon use the `selfupdate` library
  to discover, verify, and install their own releases. `go-mk` uses the same
  package for `go-mk selfupdate`, `go-mk selfupdate watch`, and
  `go-mk selfupdate install-service`. A build with uncommitted changes (marked
  `CurrentDirty`) is guarded from auto-update, and each consumer sources its
  build hash from a runtime hash because the stamped `BinHash` is empty. See
  [docs/selfupdate/overview.md](docs/selfupdate/overview.md) for the contract.
- First installs use the hosted [install.sh](install.sh), which fetches
  `go-mk-install` from the latest `agoodkind/go-makefile` release and delegates
  the consumer binary install to the `selfupdate` package. See
  [docs/installer/overview.md](docs/installer/overview.md) for the flow and
  trust chain.
- Do not add Go `tool` directives for managed lint tools (golangci-lint,
  gocyclo, deadcode, govulncheck, gofumpt, goimports, staticcheck-extra),
  because go.mk installs them. Source installs use `.make/lint-bin/` in the
  consumer checkout. Go reuses its normal compilation cache. By default,
  `staticcheck-extra` uses a verified binary from the rolling release.
  Set `STATICCHECK_EXTRA_INSTALL` to build it from source. The [lint tool pins](internal/lint/tools.json)
  set the package versions for golangci-lint, gofumpt, and goimports. Each
  `*_INSTALL` variable overrides its tool's pin. Set `GOLANGCI_LINT` to an
  absolute executable path to use a preinstalled golangci-lint release with
  bundled formatters. Scaffold removes managed tool directives on every run.
  Run `go mod tidy` afterward to prune their dependencies.
- Lint gates diff tool findings against committed baseline files and fail only on
  new findings. Scaffold adds repo-local `.gitignore` allowlist rules for future
  baseline files and `.go-mk-applied-notices`, but it does not create them during
  initial adoption. Commit `.go-mk-applied-notices` only after a notice run creates
  it. Commit baseline files only after a baseline target creates them. Changing a
  baseline requires the token gate.
- The `staticcheck-extra` gate also runs test-habit analyzers over `_test.go`
  files. A notice baselines the existing findings of a consumer once, and a new
  finding fails the gate. See
  [docs/staticcheck/tests.md](docs/staticcheck/tests.md) for each rule and for
  the variable that selects the analyzers.
- `make mutation` runs mutation tests and writes a report and a summary under
  `.make/`. For a weekly run in CI, see
  [docs/ci/mutation.md](docs/ci/mutation.md).
- `make fix` applies the automatic `golangci-lint` fixes to code that differs from
  `origin/main`, and it includes uncommitted edits. Set `FIX_BASE` to compare with
  another revision.
- Local `make build` runs `build-check` before compiling. Reusable CI reports
  each quality gate separately by default. Consumers can select `parallel` (the
  default), `split`, or `single` through `job_layout`. The build job skips inline
  gates only after
  `go-mk` verifies a GitHub Actions OIDC JWT for the current repository and run.
- The reusable CI skips the quality and build work on a push that changes nothing
  the Go build or tests depend on. A `changes` job runs `go-mk ci-changed`, which
  decides from `go list -e -deps -json ./...` (so `go:embed` payloads and cgo
  C sources count by construction, and a missing generated embed target does not
  force codegen first) plus the build-config, submodule, `GO_MK_WORKSPACE_USE`,
  and declared `GO_MK_GENERATE_INPUTS` paths. On pushes to the default branch it
  diffs `github.event.before..HEAD`; on feature-branch pushes it diffs from
  `merge-base(origin/<default>, HEAD)` so every push re-evaluates the full branch
  delta and cannot wrong-skip after earlier runs were cancelled. The quality
  matrix and build jobs still run and report their named checks, so required
  status checks stay green; only their steps are skipped. Detection fails safe to
  running every gate on any uncertainty (new branch on trunk, force push,
  `go list` error, merge-base failure, non-`push` event, or a codegen repo that
  sets `GO_MK_GENERATE` without `GO_MK_GENERATE_INPUTS`). Set
  `skip_unchanged: false` to always run the gates. A consumer's own Go job can
  ride the same signal with `needs: <reusable job>` and
  `if: needs.<job>.outputs.changed == 'true'`.
- Specifics live in source: [internal/gomakecmd/scaffold.go](internal/gomakecmd/scaffold.go) (what scaffold writes),
  `go.mk` (targets and their knobs), `golangci.yml` (lint config),
  `staticcheck/` (bundled analyzers), `.github/workflows/` (CI and release
  jobs).
