# go-mk release wrapper
# Make runs project prerequisites. The release binary runs each shared command.

# Project modules

GO_MK_MODULES ?=
LIBRARY ?=
export LIBRARY
export _GO_MK_MODULES := $(GO_MK_MODULES)

__build_module := $(filter go-build.mk,$(GO_MK_MODULES))
__release_module := $(filter go-release.mk,$(GO_MK_MODULES))
__service_module := $(filter go-service.mk,$(GO_MK_MODULES))
__library_mode := $(filter 1,$(strip $(LIBRARY)))

# Use the project's default goal when it already has one.
ifdef __build_module
.DEFAULT_GOAL := $(or $(.DEFAULT_GOAL),help)
else
.DEFAULT_GOAL := $(or $(.DEFAULT_GOAL),build)
endif

# Shared commands

__commands := help help-examples build build-check build-gate check lint
__commands += test vet fmt govulncheck go-version-check mutation

# Engine selection

GO_MK_BASE_URL ?= https://raw.githubusercontent.com/agoodkind/go-makefile/main
GO_MK_API_REPO ?= agoodkind/go-makefile
GO_MK_API_REF ?= main
GO_MK_CODELOAD_BASE ?= https://codeload.github.com

# Escape spaces only for Make's file lookups.
__go_mk_space := $(subst ,, )
__go_mk_exists = $(wildcard $(subst $(__go_mk_space),\ ,$(1)))

GO_MK_BIN ?=
__local_engine := $(and $(GO_MK_DEV_DIR),$(call __go_mk_exists,$(GO_MK_DEV_DIR)/cmd/go-mk))
ifdef __local_engine
GO_MK_BUILD_REPO ?= $(GO_MK_DEV_DIR)
endif
GO_MK_BUILD_PKG ?= $(if $(GO_MK_BUILD_REPO),./cmd/go-mk)
GO_MK_RELEASE_BASE_URL ?=
__GO_MK_ENGINE := $(if $(strip $(GO_MK_BIN)),$(GO_MK_BIN),$(CURDIR)/.make/go-mk)

export _GO_MK_ROOT := $(CURDIR)
export _GO_MK_SELF := $(lastword $(MAKEFILE_LIST))
export GO_MK_DEV_DIR GO_MK_NOTICE_MAKEFILE GO_MK_BASE_URL GO_MK_API_REPO GO_MK_API_REF
export GO_MK_BIN GO_MK_BUILD_REPO GO_MK_BUILD_PKG GO_MK_RELEASE_BASE_URL

__commands += go-mk-bin go-mk-notice go-mk-sync update-go-mk
__direct := $(filter .make/direct.mk,$(_GO_MK_SELF))
go-mk-sync update-go-mk: export _GO_MK_DIRECT := $(and $(__direct),1)

# Verify a fresh download without replacing the working binary.
.PHONY: smoke-fetch
smoke-fetch: export _GO_MK_PROVISIONED := $(_GO_MK_PROVISIONED)
smoke-fetch: export GO_MK_SKIP_FETCH := $(GO_MK_SKIP_FETCH)
smoke-fetch:
	@bash .make/scripts/go-mk-bootstrap.sh smoke-fetch

# Code generation and workspaces

# Projects supply generation targets. CI caches their outputs.
export GO_MK_GENERATE ?=
export GO_MK_GENERATE_INPUTS ?=
export GO_MK_GENERATE_OUTPUTS ?=

# Run generators before Go looks for workspace modules.
export GO_MK_WORKSPACE_USE ?=
export GO_MK_WORKSPACE_NO_AUTOSHADOW ?=

.PHONY: go-mk-generate go-mk-workspace
go-mk-generate: | $(GO_MK_GENERATE)

go-mk-workspace: | $(GO_MK_GENERATE)
	@"$(__GO_MK_ENGINE)" make go-mk-workspace

# C libraries

# Each dependency needs a go-mk-cgo-dep-<name> target in the project.
export GO_MK_CGO_DEPS ?=
export GO_MK_CGO_CACHE_VERSIONS ?=
export GO_MK_CGO_CACHE_INPUTS ?=
export GO_MK_TARGET_GOOS ?=
export GO_MK_TARGET_GOARCH ?=

# Use the host only when the caller omits both parts of the target.
__GO_MK_CGO_TARGET = $(GO_MK_TARGET_GOOS)-$(GO_MK_TARGET_GOARCH)
__GO_MK_CGO_HOST = $(__GO_MK_HOST_GOOS)-$(__GO_MK_HOST_GOARCH)
__GO_MK_HAS_TARGET = $(strip $(GO_MK_TARGET_GOOS)$(GO_MK_TARGET_GOARCH))
__GO_MK_CGO_PLATFORM = $(if $(__GO_MK_HAS_TARGET),$(__GO_MK_CGO_TARGET),$(__GO_MK_CGO_HOST))
GO_MK_CGO_PREFIX ?= $(CURDIR)/.make/cgo/$(__GO_MK_CGO_PLATFORM)

.PHONY: go-mk-cgo-deps

ifdef GO_MK_CGO_DEPS
__GO_MK_HOST_GOOS := $(shell go env GOOS)
__GO_MK_HOST_GOARCH := $(shell go env GOARCH)

# Dependency recipes and Go tools must find the same pkg-config files.
__GO_MK_PKG_CONFIG := $(GO_MK_CGO_PREFIX)/lib/pkgconfig
ifdef PKG_CONFIG_PATH
__GO_MK_PKG_CONFIG := $(__GO_MK_PKG_CONFIG):$(PKG_CONFIG_PATH)
endif
export PKG_CONFIG_PATH := $(__GO_MK_PKG_CONFIG)

go-mk-cgo-deps: export GO_MK_TARGET_GOOS := $(GO_MK_TARGET_GOOS)
go-mk-cgo-deps: export GO_MK_TARGET_GOARCH := $(GO_MK_TARGET_GOARCH)
go-mk-cgo-deps: export GO_MK_CGO_PREFIX := $(GO_MK_CGO_PREFIX)
go-mk-cgo-deps: export PKG_CONFIG_PATH := $(__GO_MK_PKG_CONFIG)

ifdef GO_MK_CC
go-mk-cgo-deps: export CC := $(GO_MK_CC)
endif
ifdef GO_MK_CXX
go-mk-cgo-deps: export CXX := $(GO_MK_CXX)
endif

go-mk-cgo-deps: $(addprefix go-mk-cgo-dep-,$(GO_MK_CGO_DEPS))
endif
go-mk-cgo-deps:
	@:

# Build prerequisites

# Run generators before commands that load Go packages.
GO_MK_PREREQS := go-mk-workspace $(GO_MK_GENERATE)
ifdef GO_MK_CGO_DEPS
GO_MK_PREREQS += go-mk-cgo-deps
endif

build build-check fmt vet test mutation govulncheck: | $(GO_MK_PREREQS)
lint-golangci lint-deadcode staticcheck-extra: | $(GO_MK_PREREQS)

ifdef GO_MK_WORKSPACE_USE
lint-format: | go-mk-workspace
endif

# Build and installation

GO_BUILD_OUTPUT ?= $(if $(strip $(CMD)),$(BINARY))
GO_BUILD_FLAGS ?=
GO_BUILD_OUTPUT_FLAGS ?= $(if $(strip $(GO_BUILD_OUTPUT)),-o "$(GO_BUILD_OUTPUT)")
GO_BUILD_TARGETS ?= $(if $(strip $(CMD)),$(CMD),./...)
GO_INSTALL_FLAGS ?= $(filter-out -o %,$(GO_BUILD_FLAGS))
GO_INSTALL_TARGET ?= $(CMD)

ifndef __build_module
__commands += deploy clean

# Keep these inputs private when Make runs a project's prerequisites.
build: export _GO_MK_INPUT_GO_BUILD_OUTPUT_FLAGS = $(GO_BUILD_OUTPUT_FLAGS)
build: export _GO_MK_INPUT_GO_BUILD_FLAGS = $(GO_BUILD_FLAGS)
build: export _GO_MK_INPUT_GO_BUILD_TARGETS = $(GO_BUILD_TARGETS)
deploy: export _GO_MK_INPUT_GO_INSTALL_FLAGS = $(GO_INSTALL_FLAGS)
deploy: export _GO_MK_INPUT_GO_INSTALL_TARGET = $(GO_INSTALL_TARGET)
clean: export _GO_MK_INPUT_BINARY = $(BINARY)
else
__commands += install uninstall clean-dist version-info
GO_MK_REUSE_OUTPUTS ?= 1
export GO_MK_REUSE_OUTPUTS

.PHONY: deploy
deploy: install
install: | $(GO_MK_PREREQS)
endif

# Binary projects

__binary_project := $(if $(__library_mode),,$(__build_module))
ifdef __binary_project
__required_binary := $(or $(strip $(BINARY)),$(error go-build.mk: BINARY is not set))
__required_cmd := $(or $(strip $(CMD)),$(error go-build.mk: CMD is not set))

DIST_DIR ?= dist
DIST_BIN := $(DIST_DIR)/$(BINARY)
INSTALL_DIR ?= $(or $(XDG_BIN_HOME),$(HOME)/.local/bin)
INSTALL_BIN := $(INSTALL_DIR)/$(BINARY)
INSTALL_BINS ?=
RELEASE_BINS ?=

# Version stamps

GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
GIT_VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_DIRTY := $(shell git diff --quiet 2>/dev/null && echo false || echo true)
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

GO_BUILD_LDFLAGS ?=
ifdef VPKG
GO_BUILD_LDFLAGS += -X $(VPKG).Commit=$(GIT_COMMIT)
GO_BUILD_LDFLAGS += -X $(VPKG).Version=$(GIT_VERSION)
GO_BUILD_LDFLAGS += -X $(VPKG).Dirty=$(GIT_DIRTY)
GO_BUILD_LDFLAGS += -X $(VPKG).BuildTime=$(BUILD_TIME)
endif

ifdef GKLOG_VPKG
GO_BUILD_LDFLAGS += -X $(GKLOG_VPKG).Version=$(GIT_VERSION)
GO_BUILD_LDFLAGS += -X $(GKLOG_VPKG).Commit=$(GIT_COMMIT)
GO_BUILD_LDFLAGS += -X $(GKLOG_VPKG).Dirty=$(GIT_DIRTY)
GO_BUILD_LDFLAGS += -X $(GKLOG_VPKG).BuildTime=$(BUILD_TIME)
GO_BUILD_LDFLAGS += -X $(GKLOG_VPKG).BinHash=
endif

# Build flags and signing

GO_BUILD_TAGS ?=
GO_BUILD_TAGS_FLAG := $(if $(strip $(GO_BUILD_TAGS)),-tags '$(GO_BUILD_TAGS)',)
GO_BUILD_LDFLAGS_FLAG := $(if $(strip $(GO_BUILD_LDFLAGS)),-ldflags '$(GO_BUILD_LDFLAGS)',)
GO_BUILD_EXTRA_FLAGS ?=

GO_BUILD_FLAGS := $(GO_BUILD_TAGS_FLAG) $(GO_BUILD_LDFLAGS_FLAG) $(GO_BUILD_EXTRA_FLAGS)

BUNDLE_ID ?= io.goodkind.$(BINARY)
CODESIGN_IDENTITY ?= $(or $(CERT_ID),$(shell "$(__GO_MK_ENGINE)" make identity))
CODESIGN_TIMESTAMP ?= none
CODESIGN_ENTITLEMENTS ?=

GO_MK_INSTALL_PRE_CMD ?=
GO_MK_INSTALL_POST_CMD ?=

export BINARY CMD VPKG GKLOG_VPKG DIST_DIR INSTALL_DIR INSTALL_BINS RELEASE_BINS
export GO_BUILD_TAGS GO_BUILD_LDFLAGS GO_BUILD_EXTRA_FLAGS BUNDLE_ID CODESIGN_IDENTITY
export CODESIGN_TIMESTAMP CODESIGN_ENTITLEMENTS GO_MK_INSTALL_PRE_CMD
export GO_MK_INSTALL_POST_CMD
endif

# Tests and vulnerability checks

export GO_TEST_TARGETS ?= ./...
export GO_TEST_LDFLAGS ?=
export GO_VET_TARGETS ?= ./...
export GOVULNCHECK_TARGETS ?= ./...
export GOVULNCHECK_INSTALL ?= golang.org/x/vuln/cmd/govulncheck@v1.11.0

# Mutation testing

export MUTATION_INSTALL ?= github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0
export MUTATION_PACKAGES ?= .
export MUTATION_FLAGS ?=
# Gremlins multiplies the coverage run time by this value for each mutant.
export MUTATION_TIMEOUT_COEFFICIENT ?= 20
export MUTATION_MIN_SCORE ?=
export MUTATION_REPORT ?= .make/mutation-report.json
export MUTATION_SUMMARY ?= .make/mutation-summary.md

# Formatting and lint checks

__commands += lint-tools lint-files lint-diff lint-format
__commands += lint-golangci lint-golangci-scope lint-gocyclo lint-deadcode

export LINT_GATES := lint-golangci lint-format lint-gocyclo lint-deadcode staticcheck-extra
export LINT_CONCURRENCY ?= auto
export LINTER ?=
export RULE ?=
GOFUMPT ?= gofumpt
GOIMPORTS ?= goimports

export LINT_FILES
export GOFUMPT_INSTALL GOIMPORTS_INSTALL

# Golangci-lint

GO_MK_GOLANGCI_CONFIG ?= .make/golangci.yml
export GOLANGCI_LINT ?= golangci-lint
export GOLANGCI_LINT_TARGETS ?= ./...
export GOLANGCI_LINT_FLAGS ?= -c $(GO_MK_GOLANGCI_CONFIG)
export GOLANGCI_LINT_BASELINE ?= .golangci-lint-baseline.txt
export GOLANGCI_LINT_BASELINE_RUNS ?= 3
export GOLANGCI_LINT_DEFAULT_EXCLUDE_PATHS ?=
export GOLANGCI_LINT_EXCLUDE_PATHS ?=
export GOLANGCI_LINT_BASELINE_SCOPE_PATTERN ?=
export GOLANGCI_FMT_FILES ?=

# Let the linter choose its own concurrency for auto and zero.
__GO_MK_LINT_JOBS = $(filter-out 0 auto,$(strip $(LINT_CONCURRENCY)))
__parallel = $(if $(__GO_MK_LINT_JOBS),--concurrency=$(LINT_CONCURRENCY))
export GOLANGCI_LINT_RUN_FLAGS ?= $(GOLANGCI_LINT_FLAGS) --allow-parallel-runners $(__parallel)
export GOLANGCI_LINT_INSTALL

# Complexity checks

__exclude_dirs := -not -path './vendor/*' -not -path './gen/*' -not -path './third_party/*'
export GOCYCLO_TARGETS ?= $$(find . -name '*.go' -not -name '*_test.go' $(__exclude_dirs))
export GOCYCLO_OVER ?= 30
export GOCYCLO_INSTALL ?= github.com/fzipp/gocyclo/cmd/gocyclo@latest
export GOCYCLO_BASELINE ?= .gocyclo-baseline.txt
export GOCYCLO_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
export GOCYCLO_EXCLUDE_PATHS ?=

# Unused code

export DEADCODE_INSTALL ?= golang.org/x/tools/cmd/deadcode@latest
export DEADCODE_TARGETS ?= ./...
export DEADCODE_BASELINE ?= .deadcode-baseline.txt
export DEADCODE_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
export DEADCODE_EXCLUDE_PATHS ?=

# Custom analyzers

__commands += staticcheck-extra staticcheck-extra-bin

export STATICCHECK_EXTRA_BIN ?=
__GO_MK_ANALYZER = $(call __go_mk_exists,$(GO_MK_DEV_DIR)/staticcheck/cmd/staticcheck-extra)
__local_analyzer := $(and $(GO_MK_DEV_DIR),$(__GO_MK_ANALYZER))
ifdef __local_analyzer
STATICCHECK_EXTRA_BUILD_REPO ?= $(GO_MK_DEV_DIR)/staticcheck
endif
export STATICCHECK_EXTRA_BUILD_PKG ?= $(if $(STATICCHECK_EXTRA_BUILD_REPO),./cmd/staticcheck-extra)
export STATICCHECK_EXTRA_INSTALL ?=
export STATICCHECK_EXTRA_RELEASE_BASE_URL ?=

# Projects can combine these lists or supply their own flags.
define __go_mk_core_flags
-slog_error_without_err -banned_direct_output -hot_loop_info_log
-missing_boundary_log -no_any_or_empty_interface
endef

define __go_mk_strict_flags
-commandentry -filenameprefix -multiline_call_arguments
-wrapped_error_without_slog -os_exit_outside_main -context_todo_in_production
-time_sleep_in_production -panic_in_production -goroutine_without_recover
-grpc_handler_missing_peer_enrichment -nolint_ban -string_switch_should_be_enum
-thin_wrapper_to_launderable_call -rta_throwaway_registration
-rta_synthetic_marker_call -rta_slog_field_bypass -lifecycle_noop_closer
-lifecycle_silent_close_err -no_tilde_path_literal -env_key_constants
-doc_structure
endef

STATICCHECK_EXTRA_CORE_FLAGS ?= $(strip $(__go_mk_core_flags))
STATICCHECK_EXTRA_STRICT_FLAGS ?= $(strip $(__go_mk_strict_flags))
export STATICCHECK_EXTRA_FLAGS ?= $(STATICCHECK_EXTRA_CORE_FLAGS) $(STATICCHECK_EXTRA_STRICT_FLAGS)
export STATICCHECK_EXTRA_TEST_FLAGS ?=
export STATICCHECK_EXTRA_TARGETS ?= ./...
export STATICCHECK_EXTRA_BASELINE ?= .staticcheck-extra-baseline.txt
export STATICCHECK_EXTRA_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
export STATICCHECK_EXTRA_EXCLUDE_PATHS ?=

export STATICCHECK_EXTRA_BUILD_REPO

# Baseline maintenance

__commands += baseline-bin baseline-add-new
__commands += lint-golangci-baseline-scope lint-golangci-baseline-scope-accept-new
__baselines := baseline lint-golangci-baseline lint-deadcode-baseline
__baselines += lint-gocyclo-baseline staticcheck-extra-baseline
__commands += $(__baselines) $(addsuffix -prune-fixed,$(__baselines))
__commands += $(addsuffix -remove-fixed,$(__baselines)) $(addsuffix -accept-new,$(__baselines))

# Projects can override the command that supplies the daily token.

GO_MK_GATE_TOKEN_CMD ?= curl -fsSL "https://en.wikipedia.org/api/rest_v1/feed/featured/$$(date -u +%Y/%m/%d)" | jq -r '.tfa.titles.canonical'

BASELINE_CONFIRM   ?=
BASELINE_TOKEN     ?=
BASELINE_TOKEN_CMD ?= $(GO_MK_GATE_TOKEN_CMD)
BASELINE_UPDATE_MODE ?= sync

export BASELINE
export BASELINE_CONFIRM
export BASELINE_TOKEN
export BASELINE_TOKEN_CMD
export BASELINE_UPDATE_MODE
export GO_MK_GATE_TOKEN_CMD
# Continuous integration

__commands += ci-changed go-mk-cache-manifest go-mk-ci-job-layout
__commands += go-mk-quality-gate-manifest go-mk-ci-release-detect
__commands += go-mk-golangci-cache-save-decision go-mk-prepare-submodules
__commands += go-mk-platforms

go-mk-quality-gate-manifest: export GO_MK_JOB_LAYOUT := quality-gate
go-mk-platforms: export _GO_MK_INPUT_RELEASE_PLATFORMS = $(RELEASE_PLATFORMS)

# A release can target more platforms than local checks do.
GO_MK_DEFAULT_PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64
__GO_MK_PLATFORMS = $(or $(strip $(GO_MK_PLATFORMS)),$(GO_MK_DEFAULT_PLATFORMS))
GO_MK_RESOLVED_PLATFORMS = $(or $(strip $(RELEASE_PLATFORMS)),$(__GO_MK_PLATFORMS))
export GO_MK_PLATFORMS
export GO_MK_DEFAULT_PLATFORMS

# Releases

ifdef __release_module
__commands += release release-tag release-compile release-package release-publish go-mk-release-assets

ifndef __library_mode
release-compile: | $(GO_MK_PREREQS)
endif

# Only the compile stage needs generated code and C libraries.
__skip_release_build := $(or $(__library_mode),$(filter tag publish package,$(RELEASE_STAGE)))
ifndef __skip_release_build
release: | $(GO_MK_PREREQS)
endif

export RELEASE_PLATFORMS ?=
RELEASE_BINS ?=
export RELEASE_ENTITLEMENTS ?=
export REQUIRE_DARWIN_CODESIGN ?=
export RELEASE_TAG_FORMAT ?=
export RELEASE_SEMVER_INITIAL ?=
export RELEASE_ARCHIVE_FORMAT ?=

# Archive names and checksums
export RELEASE_ARCHIVE_INCLUDE_VERSION ?=
export RELEASE_BINARY_INCLUDE_VERSION ?=
export RELEASE_CHECKSUMS_FILE ?=
export RELEASE_REQUIRE_GPG_SIGN ?=
export RELEASE_DOWNLOAD_BASE_URL ?=

# Package registry
export RELEASE_REGISTRY_URL ?=
export RELEASE_REGISTRY_ORG_ID ?=
export RELEASE_REGISTRY_PACKAGE_NAME ?=
export RELEASE_REGISTRY_PACKAGE_DESCRIPTION ?=
export RELEASE_REGISTRY_PROTOCOLS ?=
export RELEASE_REGISTRY_SOURCE ?=
export RELEASE_REGISTRY_SOURCE_URL ?=
export RELEASE_REGISTRY_TRUST_SIGNATURE ?=

# Make 3.81 left missing inputs undefined when it loaded the release module.
# Preserve that behavior for projects that set defaults after the include.
__release_inputs := BINARY CMD VPKG GKLOG_VPKG DIST_DIR RELEASE_PRERELEASE GO_MK_CGO_OPTIONAL
__make_381 := $(filter 3.81,$(MAKE_VERSION))
ifdef __make_381
__release_inputs := $(filter $(__release_inputs),$(.VARIABLES))
endif
export LIBRARY RELEASE_BINS $(__release_inputs)
endif

# User services

ifdef __service_module
__service_id := $(or $(LAUNCHD_LABEL),$(SYSTEMD_UNIT),$(error Set a service label or unit))

__commands += service-install service-check service-status service-restart service-uninstall
.PHONY: service-render

# macOS uses a launch agent. Linux uses a systemd user unit.
LAUNCHD_PLIST ?= $(HOME)/Library/LaunchAgents/$(LAUNCHD_LABEL).plist
LAUNCHD_TEMPLATE ?= packaging/macos/$(LAUNCHD_LABEL).plist.in
LAUNCHD_DOMAIN ?= gui/$(shell id -u)

SYSTEMD_USER_DIR ?= $(HOME)/.config/systemd/user
SYSTEMD_USER_UNIT ?= $(SYSTEMD_USER_DIR)/$(SYSTEMD_UNIT)
SYSTEMD_TEMPLATE ?= packaging/systemd/$(SYSTEMD_UNIT).in
LOG_PATH ?= $(HOME)/Library/Logs/$(BINARY).log

# Project recipes can read the service paths without exporting them.
__services := $(filter service-%,$(__commands))
$(__services): export _GO_MK_INPUT_LAUNCHD_LABEL = $(LAUNCHD_LABEL)
$(__services): export _GO_MK_INPUT_LAUNCHD_PLIST = $(LAUNCHD_PLIST)
$(__services): export _GO_MK_INPUT_LAUNCHD_TEMPLATE = $(LAUNCHD_TEMPLATE)
$(__services): export _GO_MK_INPUT_LAUNCHD_DOMAIN = $(LAUNCHD_DOMAIN)
$(__services): export _GO_MK_INPUT_SYSTEMD_UNIT = $(SYSTEMD_UNIT)
$(__services): export _GO_MK_INPUT_SYSTEMD_USER_DIR = $(SYSTEMD_USER_DIR)
$(__services): export _GO_MK_INPUT_SYSTEMD_USER_UNIT = $(SYSTEMD_USER_UNIT)
$(__services): export _GO_MK_INPUT_SYSTEMD_TEMPLATE = $(SYSTEMD_TEMPLATE)
$(__services): export _GO_MK_INPUT_LOG_PATH = $(LOG_PATH)
$(__services): export _GO_MK_INPUT_INSTALL_BIN = $(INSTALL_BIN)
endif

# Command execution

.PHONY: $(__commands)
$(__commands):
	@"$(__GO_MK_ENGINE)" make "$@"

# Check for duplicate recipes without running the project's commands.
__go_mk_pid := $(shell echo $$PPID)
__go_mk_check := "$(__GO_MK_ENGINE)" validate-make
__go_mk_check += --make-pid $(__go_mk_pid)
__go_mk_check += --shared-file "$(_GO_MK_SELF)"
__go_mk_valid := $(or $(filter 1,$(_GO_MK_VALIDATE_PARSE)),$(shell $(__go_mk_check)))
__go_mk_verified := $(or $(__go_mk_valid),$(error go-makefile recipe validation failed))
