# go-makefile's own Makefile. This repo is the source of the central
# pipeline every other repo consumes. It eats its own dog food by running
# go.mk against itself. Run `make help` for the canonical entry points
# (build/lint/fmt) and per-linter sub-targets.
#
GO_MK := .make/go.mk
GO_MK_LOCAL_BIN := $(CURDIR)/.make/go-mk
GO_MK_VERSION_PKG := goodkind.io/go-makefile/internal/version
GO_MK_RELEASE_BINS := go-mk:./cmd/go-mk go-mk-install:./cmd/go-mk-install staticcheck-extra:./staticcheck/cmd/staticcheck-extra
GO_MK_INSTALL_BINS := $(GO_MK_RELEASE_BINS)
GO_TEST_FLAGS ?= -timeout=20m
GO_TEST_TARGETS ?= ./...

# Canonical golangci config lives in this repo at golangci.yml.
ROOT_LINT_ARGS  := GOLANGCI_LINT_FLAGS="-c .make/golangci.yml" GOLANGCI_LINT_TARGETS=". ./staticcheck/..."
ROOT_LINT_ARGS += GO_MK_NOTICE_MAKEFILE=$(GO_MK)

# Dog-food: build the staticcheck-extra binary from this checkout instead of
# `go install ...@latest`, so analyzer changes are exercised before push.
STATICCHECK_EXTRA_LOCAL_ARGS := \
	STATICCHECK_EXTRA_BUILD_REPO="$(CURDIR)" \
	STATICCHECK_EXTRA_BUILD_PKG=./staticcheck/cmd/staticcheck-extra
ROOT_LINT_ARGS  += $(STATICCHECK_EXTRA_LOCAL_ARGS)

# Dog-food the go-mk engine binary from this checkout so engine changes are
# exercised before push without resolving @main over the network.
GO_MK_LOCAL_ARGS := \
	GO_MK_BIN="$(GO_MK_LOCAL_BIN)" \
	GO_MK_DEV_DIR="$(CURDIR)" \
	GO_MK_BUILD_REPO="$(CURDIR)" \
	GO_MK_BUILD_PKG=./cmd/go-mk
ROOT_LINT_ARGS  += $(GO_MK_LOCAL_ARGS)

ROOT_GO_MK   := $(MAKE) -f $(GO_MK) $(ROOT_LINT_ARGS)
ROOT_RELEASE_GO_MK := $(ROOT_GO_MK) GO_MK_MODULES=go-release.mk BINARY=go-mk CMD=./cmd/go-mk VPKG=$(GO_MK_VERSION_PKG) RELEASE_BINS="$(GO_MK_RELEASE_BINS)" INSTALL_BINS="$(GO_MK_INSTALL_BINS)"

.DEFAULT_GOAL := help

.PHONY: go-mk-local-bundle
go-mk-local-bundle:
	@mkdir -p .make
	@CGO_ENABLED=0 go build -o "$(GO_MK_LOCAL_BIN)" ./cmd/go-mk
	@GO_MK_DIR=.make GO_MK_MODULES="go-build.mk go-release.mk" "$(GO_MK_LOCAL_BIN)" provision-bundle

.PHONY: build release release-tag release-compile release-sign install-quill release-package release-dmg release-publish release-verify go-mk-release-assets check lint fmt fix vet test mutation govulncheck go-version-check build-check ci-changed go-mk-cache-manifest go-mk-ci-job-layout go-mk-ci-release-detect go-mk-quality-gate-manifest go-mk-golangci-cache-save-decision go-mk-generate \
        lint-tools lint-golangci lint-files lint-diff lint-format lint-gocyclo lint-deadcode lint-make-vars staticcheck-extra \
        lint-golangci-baseline lint-golangci-baseline-prune-fixed lint-golangci-baseline-remove-fixed lint-golangci-baseline-accept-new \
        lint-gocyclo-baseline lint-gocyclo-baseline-prune-fixed lint-gocyclo-baseline-remove-fixed lint-gocyclo-baseline-accept-new \
        lint-deadcode-baseline lint-deadcode-baseline-prune-fixed lint-deadcode-baseline-remove-fixed lint-deadcode-baseline-accept-new \
        staticcheck-extra-baseline staticcheck-extra-baseline-prune-fixed staticcheck-extra-baseline-remove-fixed staticcheck-extra-baseline-accept-new \
        baseline baseline-prune-fixed baseline-remove-fixed baseline-accept-new baseline-add-new \
        go-mk-sync update-go-mk smoke-fetch help help-examples

.PHONY: go-mk-workspace go-mk-cgo-deps

go-mk-workspace go-mk-cgo-deps: go-mk-local-bundle
	$(ROOT_GO_MK) $@

build: go-mk-local-bundle
	$(ROOT_GO_MK) build

release release-tag release-compile release-sign install-quill release-package release-dmg release-publish release-verify: go-mk-local-bundle
	$(ROOT_RELEASE_GO_MK) $@

go-mk-release-assets: go-mk-local-bundle
	@$(ROOT_RELEASE_GO_MK) go-mk-release-assets

build-check: go-mk-local-bundle
	$(ROOT_GO_MK) build-check

lint:
	$(error make lint is not supported. Run make build directly.)

lint-tools: go-mk-local-bundle
	$(ROOT_GO_MK) lint-tools

lint-golangci: go-mk-local-bundle
	$(ROOT_GO_MK) lint-golangci

lint-golangci-baseline:
	$(ROOT_GO_MK) lint-golangci-baseline

lint-golangci-baseline-prune-fixed:
	$(ROOT_GO_MK) lint-golangci-baseline-prune-fixed

lint-golangci-baseline-remove-fixed: lint-golangci-baseline-prune-fixed

lint-golangci-baseline-accept-new:
	$(ROOT_GO_MK) lint-golangci-baseline-accept-new

lint-files: go-mk-local-bundle
	$(ROOT_GO_MK) lint-files

lint-diff: go-mk-local-bundle
	$(ROOT_GO_MK) lint-diff

lint-format: go-mk-local-bundle
	$(ROOT_GO_MK) lint-format

lint-gocyclo: go-mk-local-bundle
	$(ROOT_GO_MK) lint-gocyclo

lint-gocyclo-baseline:
	$(ROOT_GO_MK) lint-gocyclo-baseline

lint-gocyclo-baseline-prune-fixed:
	$(ROOT_GO_MK) lint-gocyclo-baseline-prune-fixed

lint-gocyclo-baseline-remove-fixed: lint-gocyclo-baseline-prune-fixed

lint-gocyclo-baseline-accept-new:
	$(ROOT_GO_MK) lint-gocyclo-baseline-accept-new

lint-deadcode: go-mk-local-bundle
	$(ROOT_GO_MK) lint-deadcode

lint-deadcode-baseline:
	$(ROOT_GO_MK) lint-deadcode-baseline

lint-deadcode-baseline-prune-fixed:
	$(ROOT_GO_MK) lint-deadcode-baseline-prune-fixed

lint-deadcode-baseline-remove-fixed: lint-deadcode-baseline-prune-fixed

lint-deadcode-baseline-accept-new:
	$(ROOT_GO_MK) lint-deadcode-baseline-accept-new

staticcheck-extra: go-mk-local-bundle
	$(ROOT_GO_MK) staticcheck-extra

staticcheck-extra-baseline:
	$(ROOT_GO_MK) staticcheck-extra-baseline

staticcheck-extra-baseline-prune-fixed:
	$(ROOT_GO_MK) staticcheck-extra-baseline-prune-fixed

staticcheck-extra-baseline-remove-fixed: staticcheck-extra-baseline-prune-fixed

staticcheck-extra-baseline-accept-new:
	$(ROOT_GO_MK) staticcheck-extra-baseline-accept-new

fmt: go-mk-local-bundle
	$(ROOT_GO_MK) fmt

fix: go-mk-local-bundle
	$(ROOT_GO_MK) fix

vet: go-mk-local-bundle
	$(ROOT_GO_MK) vet

test: go-mk-local-bundle
	$(ROOT_GO_MK) GO_TEST_FLAGS="$(GO_TEST_FLAGS)" GO_TEST_TARGETS="$(GO_TEST_TARGETS)" test

# mutation runs against the root module. Limit the run with
# MUTATION_PACKAGES="internal/gate internal/lint".
mutation: go-mk-local-bundle
	$(ROOT_GO_MK) mutation

govulncheck: go-mk-local-bundle
	$(ROOT_GO_MK) govulncheck

go-version-check: go-mk-local-bundle
	$(ROOT_GO_MK) go-version-check

# ci-changed runs once against the root module. The detector diffs the whole repo
# and its source-extension fast path catches a .go change in either module, so a
# single invocation decides for the whole checkout.
ci-changed: go-mk-local-bundle
	$(ROOT_GO_MK) ci-changed

go-mk-cache-manifest: go-mk-local-bundle
	$(ROOT_GO_MK) go-mk-cache-manifest

go-mk-ci-job-layout: go-mk-local-bundle
	$(ROOT_GO_MK) go-mk-ci-job-layout

go-mk-ci-release-detect: go-mk-local-bundle
	$(ROOT_GO_MK) go-mk-ci-release-detect

go-mk-quality-gate-manifest: go-mk-local-bundle
	$(ROOT_GO_MK) go-mk-quality-gate-manifest

go-mk-platforms: go-mk-local-bundle
	$(ROOT_GO_MK) go-mk-platforms

go-mk-golangci-cache-save-decision: go-mk-local-bundle
	$(ROOT_GO_MK) go-mk-golangci-cache-save-decision

go-mk-generate: go-mk-local-bundle
	$(ROOT_GO_MK) go-mk-generate

baseline: go-mk-local-bundle
	$(ROOT_GO_MK) baseline

baseline-prune-fixed:
	$(ROOT_GO_MK) baseline-prune-fixed

baseline-remove-fixed: baseline-prune-fixed

baseline-accept-new:
	$(ROOT_GO_MK) baseline-accept-new

baseline-add-new: baseline-accept-new

go-mk-sync update-go-mk:
	$(ROOT_GO_MK) update-go-mk

smoke-fetch:
	$(ROOT_GO_MK) smoke-fetch

# A rename that moves a definition without moving its uses leaves the uses
# expanding to nothing, which make reports as a recipe running an empty
# command rather than as an error. Only this repo owns these files, so the
# check lives here rather than in the pipeline every consumer fetches.
lint-make-vars: go-mk-local-bundle
	@perl scripts/dangling-make-vars.pl .make/go.mk go-build.mk go-release.mk go-service.mk bootstrap.mk

check:
	$(error make check is not supported. Run make build directly.)

help: go-mk-local-bundle
	$(ROOT_GO_MK) help

help-examples: go-mk-local-bundle
	@$(ROOT_GO_MK) help-examples
