# Projects that include this file directly can use the release binary.
# Older binaries and source pins still need the archive rules below.

# Source selection

GO_MK_BASE_URL      ?= https://raw.githubusercontent.com/agoodkind/go-makefile/main
GO_MK_API_REPO      ?= agoodkind/go-makefile
GO_MK_API_REF       ?= main
GO_MK_CODELOAD_BASE ?= https://codeload.github.com
GO_MK_MODULES       ?=
GO_MK_GOLANGCI_CONFIG ?= .make/golangci.yml

# Direct downloads

# Keep the loader on disk. The helper installs the release rules beside it.
define __go_mk_direct
	helper=.make/scripts/go-mk-bootstrap.sh;
	if [ ! -s "$$helper" ]; then
		test -z "$(filter 1,$(_GO_MK_PROVISIONED) $(GO_MK_SKIP_FETCH))" || exit 1;
		mkdir -p .make/scripts || exit 1;
		tmp=$$(mktemp "$$helper.tmp.XXXXXX") || exit 1;
		trap 'rm -f "$$tmp"' EXIT;
		curl -fsSL --connect-timeout 5 --max-time 15 --speed-limit 1024 --speed-time 10 --retry 3 --retry-delay 2 --retry-max-time 30 "$(GO_MK_BASE_URL)/scripts/go-mk-bootstrap.sh" -o "$$tmp" &&
			test -s "$$tmp" && mv "$$tmp" "$$helper" || exit 1;
	fi;
	export _GO_MK_DIRECT=1 GO_MK_MODULES="$(GO_MK_MODULES)" GO_MK_API_REPO="$(GO_MK_API_REPO)";
	export _GO_MK_PROVISIONED="$(_GO_MK_PROVISIONED)" GO_MK_SKIP_FETCH="$(GO_MK_SKIP_FETCH)";
	bash "$$helper" || echo failed
endef

# A project that already ran the helper must not start it again.
__offline := $(filter 1,$(_GO_MK_PROVISIONED) $(GO_MK_SKIP_FETCH))
__source_ready := $(strip $(GO_MK_PROVISION)$(GO_MK_DEV_DIR))
__pinned_ref := $(filter-out main,$(GO_MK_API_REF))
__custom_source := $(filter-out https://codeload.github.com,$(GO_MK_CODELOAD_BASE))
__use_archive := $(or $(__source_ready),$(__pinned_ref),$(__custom_source))

ifndef __use_archive
__direct_file := $(filter .make/go.mk,$(lastword $(MAKEFILE_LIST)))
__entry := $(and $(__direct_file),$(shell $(__go_mk_direct)))
__failed := $(filter failed,$(__entry))
ifdef __failed
$(error Failed to prepare the go-mk release)
endif
__bundled := $(filter bundle,$(__entry))
endif

ifdef __bundled
include .make/direct.mk
else

# Archive compatibility

_GO_MK_SCRIPT_FILES := scripts/go-mk-fetch-one.sh scripts/go-mk-bin.sh
_GO_MK_SCRIPT_FILES += scripts/go-mk-sync.sh notices.txt

# Install the helpers before Make caches the directory listing.
__GO_MK_ARCHIVE := $(GO_MK_CODELOAD_BASE)/$(GO_MK_API_REPO)/tar.gz/$(GO_MK_API_REF)
define __go_mk_prime
	tmp=$$(mktemp -d "$${TMPDIR:-/tmp}/go-mk.XXXXXXXX") || exit 1;
	if curl -fsSL --connect-timeout 5 --max-time 30 --retry 3 --retry-delay 2 "$(__GO_MK_ARCHIVE)" -o "$$tmp/archive.tar.gz" &&
		tar -xzf "$$tmp/archive.tar.gz" -C "$$tmp" --strip-components 1; then
		mkdir -p .make/scripts;
		for asset in $(_GO_MK_SCRIPT_FILES); do
			if [ -f "$$tmp/$$asset" ]; then
				cp "$$tmp/$$asset" ".make/$$asset";
				case "$$asset" in *.sh) chmod +x ".make/$$asset" ;; esac;
			fi;
		done;
	else
		echo "go-makefile: archive unavailable. Checking cached helpers." >&2;
	fi;
	rm -rf "$$tmp"
endef

__skip_archive := $(or $(__offline),$(__source_ready))
ifndef __skip_archive
$(shell mkdir -p .make && { $(__go_mk_prime); } 1>&2)
endif

# Helper paths

# Make needs escaped spaces only for file lookups.
__go_mk_space := $(subst ,, )
__go_mk_exists = $(wildcard $(subst $(__go_mk_space),\ ,$(1)))

# Make removes the escapes from include paths in MAKEFILE_LIST.
# If the last word is only part of a path, find the complete file name.
_GO_MK_SELF := $(lastword $(MAKEFILE_LIST))
__known_file := $(call __go_mk_exists,$(_GO_MK_SELF))
ifndef __known_file
define __go_mk_find_self
	file='$(subst ','"'"',$(MAKEFILE_LIST))';
	while [ ! -f "$$file" ]; do
		case "$$file" in
			*" "*) file=$${file#* } ;;
			*) exit 1 ;;
		esac;
	done;
	printf '%s' "$$file"
endef
_GO_MK_SELF := $(shell $(__go_mk_find_self))
ifndef _GO_MK_SELF
$(error Cannot locate go.mk in $(MAKEFILE_LIST))
endif
endif
_GO_MK_SELF_DIR := $(shell dirname "$(_GO_MK_SELF)")
__GO_MK_ASSET_DIR := $(or $(GO_MK_DEV_DIR),$(_GO_MK_SELF_DIR))

__GO_MK_FETCHED_SCRIPT_DIR := .make/scripts
_GO_MK_HELPER_DIR := $(__GO_MK_FETCHED_SCRIPT_DIR)
__local_helpers := $(call __go_mk_exists,$(__GO_MK_ASSET_DIR)/scripts/go-mk-bin.sh)
ifdef __local_helpers
_GO_MK_HELPER_DIR := $(__GO_MK_ASSET_DIR)/scripts
endif

_GO_MK_NOTICES_FILE := .make/notices.txt
__local_notices := $(call __go_mk_exists,$(__GO_MK_ASSET_DIR)/notices.txt)
ifdef __local_notices
_GO_MK_NOTICES_FILE := $(__GO_MK_ASSET_DIR)/notices.txt
endif

# Missing files

# Install the fetch script before requesting any other files.
__GO_MK_FETCH_SCRIPT := $(_GO_MK_HELPER_DIR)/go-mk-fetch-one.sh
define __go_mk_install_fetcher
	mkdir -p .make/scripts || exit 1;
	dest="$(__GO_MK_FETCH_SCRIPT)";
	source="$(GO_MK_DEV_DIR)/scripts/go-mk-fetch-one.sh";
	if [ -n "$(GO_MK_DEV_DIR)" ] && [ -f "$$source" ]; then
		cp "$$source" "$$dest" || exit 1;
		chmod +x "$$dest" || exit 1;
	elif [ ! -s "$$dest" ]; then
		tmp=$$(mktemp "$$dest.tmp.XXXXXX") || exit 1;
		trap 'rm -f "$$tmp"' EXIT;
		url="$(GO_MK_BASE_URL)/scripts/go-mk-fetch-one.sh";
		if ! curl -fsSL --connect-timeout 5 --max-time 10 "$$url?v=$$(date +%s)" -o "$$tmp"; then
			echo "go-makefile: retrying $$url without the timestamp" >&2;
			curl -fsSL --connect-timeout 5 --max-time 10 "$$url" -o "$$tmp" || exit 1;
		fi;
		test -s "$$tmp" || exit 1;
		chmod +x "$$tmp" || exit 1;
		mv "$$tmp" "$$dest" || exit 1;
	fi;
	test -s "$$dest" && echo ok
endef

define __go_mk_fetch
	mkdir -p .make &&
	bash "$(__GO_MK_FETCH_SCRIPT)" "$(1)" ".make/$(1)" "$(GO_MK_DEV_DIR)" > .make/go-mk-fetch.log 2>&1 &&
	test -s ".make/$(1)" && echo ok
endef

define __go-mk-fetch-one
$(if $(shell $(call __go_mk_fetch,$(1))),,$(error Failed to fetch $(1). See .make/go-mk-fetch.log))
endef

define __go-mk-require-one
$(if $(call __go_mk_exists,$(1)),,$(error go-makefile expected $(1); rerun without _GO_MK_PROVISIONED))
endef

__cached_helpers := $(filter $(__GO_MK_FETCHED_SCRIPT_DIR),$(_GO_MK_HELPER_DIR))
ifdef __cached_helpers
ifdef __offline
$(foreach s,$(_GO_MK_SCRIPT_FILES),$(call __go-mk-require-one,.make/$(s)))
else
__fetcher_ready := $(filter ok,$(shell $(__go_mk_install_fetcher)))
ifndef __fetcher_ready
$(error go-makefile failed to install $(__GO_MK_FETCH_SCRIPT))
endif
$(foreach s,$(_GO_MK_SCRIPT_FILES),$(if $(call __go_mk_exists,.make/$(s)),,$(call __go-mk-fetch-one,$(s))))
endif
endif

# Check local modules when the helper already installed them.
__local_modules := $(filter 1,$(GO_MK_BOOTSTRAP_FETCHED) $(__offline))
ifdef __local_modules
$(foreach m,$(GO_MK_MODULES),$(call __go-mk-require-one,.make/$(m)))
$(call __go-mk-require-one,$(GO_MK_GOLANGCI_CONFIG))
else
$(foreach m,$(GO_MK_MODULES),$(call __go-mk-fetch-one,$(m)))
$(call __go-mk-fetch-one,golangci.yml)
endif

# Build and test defaults

LIBRARY               ?=
GO_BUILD_OUTPUT       ?= $(if $(strip $(CMD)),$(BINARY))
GO_BUILD_FLAGS        ?=
GO_BUILD_OUTPUT_FLAGS ?= $(if $(strip $(GO_BUILD_OUTPUT)),-o "$(GO_BUILD_OUTPUT)")
GO_BUILD_TARGETS      ?= $(if $(strip $(CMD)),$(CMD),./...)
GO_INSTALL_FLAGS      ?= $(filter-out -o %,$(GO_BUILD_FLAGS))
GO_INSTALL_TARGET     ?= $(CMD)
GO_TEST_TARGETS       ?= ./...
GO_TEST_LDFLAGS       ?=
GO_VET_TARGETS        ?= ./...
GOVULNCHECK_TARGETS   ?= ./...
GOVULNCHECK_INSTALL   ?= golang.org/x/vuln/cmd/govulncheck@v1.11.0

export LIBRARY GO_TEST_TARGETS GO_TEST_LDFLAGS GO_VET_TARGETS
export GOVULNCHECK_TARGETS GOVULNCHECK_INSTALL

# Release platforms take precedence over the project's analysis platforms.
GO_MK_DEFAULT_PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64
__GO_MK_PLATFORMS = $(or $(strip $(GO_MK_PLATFORMS)),$(GO_MK_DEFAULT_PLATFORMS))
GO_MK_RESOLVED_PLATFORMS = $(or $(strip $(RELEASE_PLATFORMS)),$(__GO_MK_PLATFORMS))
export GO_MK_PLATFORMS
export GO_MK_DEFAULT_PLATFORMS

# Lint and formatting

LINT_GATES := lint-golangci lint-format lint-gocyclo lint-deadcode staticcheck-extra
LINT_CONCURRENCY ?= auto
LINTER ?=
RULE ?=
GOFUMPT ?= gofumpt
GOIMPORTS ?= goimports

export LINT_GATES LINT_CONCURRENCY LINT_FILES LINTER RULE
export GOFUMPT_INSTALL GOIMPORTS_INSTALL

GOLANGCI_LINT         ?= golangci-lint
GOLANGCI_LINT_TARGETS ?= ./...
GOLANGCI_LINT_FLAGS   ?= -c $(GO_MK_GOLANGCI_CONFIG)
__GO_MK_LINT_JOBS = $(filter-out 0 auto,$(strip $(LINT_CONCURRENCY)))
__GO_MK_LINT_PARALLEL = $(if $(__GO_MK_LINT_JOBS),--concurrency=$(LINT_CONCURRENCY))
GOLANGCI_LINT_RUN_FLAGS ?= $(GOLANGCI_LINT_FLAGS) --allow-parallel-runners $(__GO_MK_LINT_PARALLEL)
GOLANGCI_LINT_BASELINE ?= .golangci-lint-baseline.txt
GOLANGCI_LINT_BASELINE_RUNS ?= 3
GOLANGCI_LINT_DEFAULT_EXCLUDE_PATHS ?=
GOLANGCI_LINT_EXCLUDE_PATHS ?=
GOLANGCI_LINT_BASELINE_SCOPE_PATTERN ?=
GOLANGCI_FMT_FILES ?=

export GOLANGCI_LINT GOLANGCI_LINT_INSTALL GOLANGCI_LINT_TARGETS GOLANGCI_FMT_FILES
export GOLANGCI_LINT_FLAGS GOLANGCI_LINT_RUN_FLAGS
export GOLANGCI_LINT_BASELINE GOLANGCI_LINT_BASELINE_RUNS GOLANGCI_LINT_BASELINE_SCOPE_PATTERN
export GOLANGCI_LINT_DEFAULT_EXCLUDE_PATHS GOLANGCI_LINT_EXCLUDE_PATHS

__GO_MK_EXCLUDE_DIRS := -not -path './vendor/*' -not -path './gen/*' -not -path './third_party/*'
GOCYCLO_TARGETS ?= $$(find . -name '*.go' -not -name '*_test.go' $(__GO_MK_EXCLUDE_DIRS))
GOCYCLO_OVER ?= 30
GOCYCLO_INSTALL ?= github.com/fzipp/gocyclo/cmd/gocyclo@latest
GOCYCLO_BASELINE ?= .gocyclo-baseline.txt
GOCYCLO_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
GOCYCLO_EXCLUDE_PATHS ?=

export GOCYCLO_TARGETS GOCYCLO_OVER GOCYCLO_INSTALL GOCYCLO_BASELINE
export GOCYCLO_DEFAULT_EXCLUDE_PATHS GOCYCLO_EXCLUDE_PATHS

DEADCODE_INSTALL ?= golang.org/x/tools/cmd/deadcode@latest
DEADCODE_TARGETS ?= ./...
DEADCODE_BASELINE ?= .deadcode-baseline.txt
DEADCODE_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
DEADCODE_EXCLUDE_PATHS ?=

export DEADCODE_INSTALL DEADCODE_TARGETS DEADCODE_BASELINE
export DEADCODE_DEFAULT_EXCLUDE_PATHS DEADCODE_EXCLUDE_PATHS

# Static analysis

STATICCHECK_EXTRA_BIN ?=
__GO_MK_ANALYZER = $(call __go_mk_exists,$(GO_MK_DEV_DIR)/staticcheck/cmd/staticcheck-extra)
__local_analyzer := $(and $(GO_MK_DEV_DIR),$(__GO_MK_ANALYZER))
ifdef __local_analyzer
STATICCHECK_EXTRA_BUILD_REPO ?= $(GO_MK_DEV_DIR)/staticcheck
endif
STATICCHECK_EXTRA_BUILD_PKG ?= $(if $(STATICCHECK_EXTRA_BUILD_REPO),./cmd/staticcheck-extra)
STATICCHECK_EXTRA_INSTALL ?=
STATICCHECK_EXTRA_RELEASE_BASE_URL ?=

define __go_mk_core_flags
-slog_error_without_err
-banned_direct_output
-hot_loop_info_log
-missing_boundary_log
-no_any_or_empty_interface
endef

define __go_mk_strict_flags
-commandentry
-filenameprefix
-multiline_call_arguments
-wrapped_error_without_slog
-os_exit_outside_main
-context_todo_in_production
-time_sleep_in_production
-panic_in_production
-goroutine_without_recover
-grpc_handler_missing_peer_enrichment
-nolint_ban
-string_switch_should_be_enum
-thin_wrapper_to_launderable_call
-rta_throwaway_registration
-rta_synthetic_marker_call
-rta_slog_field_bypass
-lifecycle_noop_closer
-lifecycle_silent_close_err
-no_tilde_path_literal
-env_key_constants
-doc_structure
endef

STATICCHECK_EXTRA_CORE_FLAGS ?= $(strip $(__go_mk_core_flags))
STATICCHECK_EXTRA_STRICT_FLAGS ?= $(strip $(__go_mk_strict_flags))
STATICCHECK_EXTRA_FLAGS ?= $(STATICCHECK_EXTRA_CORE_FLAGS) $(STATICCHECK_EXTRA_STRICT_FLAGS)
# The engine always appends the test flags, including for custom flag lists.
STATICCHECK_EXTRA_TEST_FLAGS ?=
STATICCHECK_EXTRA_TARGETS ?= ./...
STATICCHECK_EXTRA_BASELINE ?= .staticcheck-extra-baseline.txt
STATICCHECK_EXTRA_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
STATICCHECK_EXTRA_EXCLUDE_PATHS ?=

export STATICCHECK_EXTRA_BIN STATICCHECK_EXTRA_BUILD_REPO STATICCHECK_EXTRA_BUILD_PKG
export STATICCHECK_EXTRA_INSTALL STATICCHECK_EXTRA_RELEASE_BASE_URL
export STATICCHECK_EXTRA_FLAGS STATICCHECK_EXTRA_TEST_FLAGS STATICCHECK_EXTRA_TARGETS
export STATICCHECK_EXTRA_BASELINE STATICCHECK_EXTRA_DEFAULT_EXCLUDE_PATHS
export STATICCHECK_EXTRA_EXCLUDE_PATHS

# Baseline updates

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

# Mutation testing

MUTATION_INSTALL ?= github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0
MUTATION_PACKAGES ?= .
MUTATION_FLAGS ?=
# Gremlins multiplies the coverage run time by this value for each mutant.
MUTATION_TIMEOUT_COEFFICIENT ?= 20
MUTATION_MIN_SCORE ?=
MUTATION_REPORT ?= .make/mutation-report.json
MUTATION_SUMMARY ?= .make/mutation-summary.md

export MUTATION_INSTALL MUTATION_PACKAGES MUTATION_FLAGS
export MUTATION_TIMEOUT_COEFFICIENT MUTATION_MIN_SCORE MUTATION_REPORT MUTATION_SUMMARY

# Engine selection

GO_MK_BIN ?=
__local_engine := $(and $(GO_MK_DEV_DIR),$(call __go_mk_exists,$(GO_MK_DEV_DIR)/cmd/go-mk))
ifdef __local_engine
GO_MK_BUILD_REPO ?= $(GO_MK_DEV_DIR)
endif
GO_MK_BUILD_PKG ?= $(if $(GO_MK_BUILD_REPO),./cmd/go-mk)
GO_MK_RELEASE_BASE_URL ?=
__GO_MK_ENGINE := $(if $(strip $(GO_MK_BIN)),$(GO_MK_BIN),$(CURDIR)/.make/go-mk)

export _GO_MK_ROOT := $(CURDIR)
export _GO_MK_SELF _GO_MK_SELF_DIR _GO_MK_HELPER_DIR _GO_MK_NOTICES_FILE _GO_MK_SCRIPT_FILES
export GO_MK_DEV_DIR GO_MK_NOTICE_MAKEFILE GO_MK_BASE_URL GO_MK_API_REPO GO_MK_API_REF
export GO_MK_BIN GO_MK_BUILD_REPO GO_MK_BUILD_PKG GO_MK_RELEASE_BASE_URL

# Build and installation

.PHONY: build deploy clean
__build_module := $(filter go-build.mk,$(GO_MK_MODULES))
ifndef __build_module
build: go-mk-bin
	@"$(__GO_MK_ENGINE)" build-gate
	go build $(GO_BUILD_OUTPUT_FLAGS) $(GO_BUILD_FLAGS) $(GO_BUILD_TARGETS)

deploy:
	@if [ -z "$(strip $(GO_INSTALL_TARGET))" ]; then echo "deploy: GO_INSTALL_TARGET is not set"; exit 1; fi
	@printf 'deploy: installing %s\n' '$(GO_INSTALL_TARGET)'
	go install $(GO_INSTALL_FLAGS) $(GO_INSTALL_TARGET)

clean:
	@if [ -z "$(strip $(BINARY))" ]; then echo "clean: BINARY is not set (skipped)"; exit 0; fi
	rm -f -- "$(BINARY)"
endif

# Help

.PHONY: help
__GO_MK_HELP_ROW := printf '  %-40s %s\n'
help:
	@printf '%s\n' 'Canonical entry points:'
	@$(__GO_MK_HELP_ROW) 'help-examples [LINTER=... RULE=...]' 'list choices; narrow to one rule to print its examples'
	@$(__GO_MK_HELP_ROW) 'build' 'local build-check, then compile; CI skips inline gate only with OIDC proof'
	@$(__GO_MK_HELP_ROW) 'check' 'unsupported; run make build directly'
	@$(__GO_MK_HELP_ROW) 'lint' 'unsupported; run make build directly'
	@$(__GO_MK_HELP_ROW) 'build-check' 'vet + lint + Go version'
	@$(__GO_MK_HELP_ROW) 'govulncheck' 'run vulnerability scanning explicitly'
	@$(__GO_MK_HELP_ROW) 'fmt' 'apply configured Go formatters'
	@$(__GO_MK_HELP_ROW) 'fix [FIX_BASE=...]' 'apply automatic lint fixes to changed code'
	@$(__GO_MK_HELP_ROW) 'test' 'go test ./...'
	@$(__GO_MK_HELP_ROW) 'mutation MUTATION_PACKAGES=...' 'mutation tests; report and summary under .make'
	@$(__GO_MK_HELP_ROW) 'go-version-check' 'report whether go.mod tracks the latest Go release'
	@printf '\n%s\n' 'Scoped iteration:'
	@$(__GO_MK_HELP_ROW) 'lint-diff' 'run scoped lint against staged Go files'
	@$(__GO_MK_HELP_ROW) 'lint-files LINT_FILES=...' 'run scoped lint against listed files'
	@$(__GO_MK_HELP_ROW) 'lint-golangci-scope LINTER=.. RULE=..' 'run one golangci linter or rule against its baseline slice'
	@printf '\n%s\n' 'Lint sub-targets:'
	@$(__GO_MK_HELP_ROW) 'lint-tools' 'install golangci-lint, gofumpt, and goimports'
	@$(__GO_MK_HELP_ROW) 'lint-golangci' 'golangci-lint with baseline gate'
	@$(__GO_MK_HELP_ROW) 'lint-format' 'formatter diff gate'
	@$(__GO_MK_HELP_ROW) 'lint-gocyclo' 'gocyclo with baseline gate'
	@$(__GO_MK_HELP_ROW) 'lint-deadcode' 'deadcode with baseline gate'
	@$(__GO_MK_HELP_ROW) 'staticcheck-extra' 'custom analyzers with baseline gate'
	@printf '\n%s\n' 'Baseline maintenance (maintainer use, guarded by BASELINE_CONFIRM and BASELINE_TOKEN):'
	@$(__GO_MK_HELP_ROW) 'baseline' 'refresh the recorded baselines'
	@$(__GO_MK_HELP_ROW) 'lint-golangci-baseline-scope LINTER=.. RULE=..' 'baseline only one golangci linter or rule slice'
	@printf '\n%s\n' 'Pipeline maintenance:'
	@$(__GO_MK_HELP_ROW) 'go-mk-sync / update-go-mk' 'refresh go.mk, helper scripts, modules, and golangci.yml'
	@$(__GO_MK_HELP_ROW) 'smoke-fetch' 'force a fetch-path smoke run'

# Commands that share their name with the engine command

__GO_MK_COMMANDS := build-check build-gate fmt fix vet test mutation govulncheck go-version-check
__GO_MK_COMMANDS += help-examples ci-changed lint-tools lint-files lint-diff lint-golangci-scope
__GO_MK_COMMANDS += lint-golangci lint-format lint-gocyclo lint-deadcode
__GO_MK_COMMANDS += staticcheck-extra staticcheck-extra-bin

.PHONY: $(__GO_MK_COMMANDS)
$(__GO_MK_COMMANDS): go-mk-bin
	@"$(__GO_MK_ENGINE)" $@

.PHONY: check lint
check lint:
	$(error make $@ is not supported. Run make build directly.)

# CI commands

.PHONY: go-mk-cache-manifest go-mk-ci-job-layout go-mk-ci-release-detect
.PHONY: go-mk-quality-gate-manifest go-mk-golangci-cache-save-decision
.PHONY: go-mk-prepare-submodules go-mk-platforms

go-mk-cache-manifest: go-mk-bin
	@"$(__GO_MK_ENGINE)" cache-manifest

go-mk-ci-job-layout: go-mk-bin
	@"$(__GO_MK_ENGINE)" ci-job-layout

go-mk-ci-release-detect: go-mk-bin
	@"$(__GO_MK_ENGINE)" ci-release-detect

go-mk-quality-gate-manifest: go-mk-bin
	@GO_MK_JOB_LAYOUT=quality-gate "$(__GO_MK_ENGINE)" ci-job-layout

go-mk-golangci-cache-save-decision: go-mk-bin
	@"$(__GO_MK_ENGINE)" golangci-cache-save-decision

go-mk-prepare-submodules: go-mk-bin
	@"$(__GO_MK_ENGINE)" prepare-generated-submodules

# CI reads the platform list before the engine exists.
go-mk-platforms:
	@printf '%s\n' '$(GO_MK_RESOLVED_PLATFORMS)'
	@if [ -n "$${GITHUB_OUTPUT:-}" ]; then echo 'platforms=$(GO_MK_RESOLVED_PLATFORMS)' >> "$$GITHUB_OUTPUT"; fi

# Baseline maintenance

.PHONY: baseline baseline-prune-fixed baseline-remove-fixed baseline-accept-new baseline-add-new
baseline: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline all

baseline-prune-fixed: go-mk-bin
	@BASELINE_UPDATE_MODE=prune-fixed "$(__GO_MK_ENGINE)" baseline all

baseline-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline all

baseline-remove-fixed: baseline-prune-fixed
baseline-add-new: baseline-accept-new

# Each analyzer supports the same operations on its own baseline.
define __go_mk_baseline_targets
.PHONY: $(1)-baseline $(1)-baseline-prune-fixed
.PHONY: $(1)-baseline-remove-fixed $(1)-baseline-accept-new

$(1)-baseline: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline $(2)

$(1)-baseline-prune-fixed: go-mk-bin
	@BASELINE_UPDATE_MODE=prune-fixed "$(__GO_MK_ENGINE)" baseline $(2)

$(1)-baseline-remove-fixed: $(1)-baseline-prune-fixed

$(1)-baseline-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline $(2)
endef

$(eval $(call __go_mk_baseline_targets,lint-golangci,golangci))
$(eval $(call __go_mk_baseline_targets,lint-gocyclo,gocyclo))
$(eval $(call __go_mk_baseline_targets,lint-deadcode,deadcode))
$(eval $(call __go_mk_baseline_targets,staticcheck-extra,staticcheck-extra))

.PHONY: lint-golangci-baseline-scope lint-golangci-baseline-scope-accept-new
lint-golangci-baseline-scope: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline golangci-scope

lint-golangci-baseline-scope-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline golangci-scope

# Engine and helper maintenance

.PHONY: baseline-bin go-mk-bin go-mk-notice go-mk-sync update-go-mk smoke-fetch
baseline-bin go-mk-bin:
	@bash "$(_GO_MK_HELPER_DIR)/go-mk-bin.sh" bin

# A notice failure does not block the build.
go-mk-notice: go-mk-bin
	@"$(__GO_MK_ENGINE)" notice || true

update-go-mk go-mk-sync:
	@bash "$(_GO_MK_HELPER_DIR)/go-mk-sync.sh" update

smoke-fetch:
	@bash "$(_GO_MK_HELPER_DIR)/go-mk-sync.sh" smoke-fetch

# Generated files and Go workspaces

# Projects supply generation targets. CI caches their outputs.
GO_MK_GENERATE ?=
GO_MK_GENERATE_INPUTS ?=
GO_MK_GENERATE_OUTPUTS ?=
export GO_MK_GENERATE GO_MK_GENERATE_INPUTS GO_MK_GENERATE_OUTPUTS

# Code generation can create modules that go work init needs to find.
GO_MK_WORKSPACE_USE ?=
GO_MK_WORKSPACE_NO_AUTOSHADOW ?=
export GO_MK_WORKSPACE_USE GO_MK_WORKSPACE_NO_AUTOSHADOW

.PHONY: go-mk-generate go-mk-workspace
go-mk-generate: | $(GO_MK_GENERATE)

go-mk-workspace: | $(GO_MK_GENERATE)
	@bash "$(_GO_MK_HELPER_DIR)/go-mk-sync.sh" workspace

# C libraries

# Each dependency needs a go-mk-cgo-dep-<name> target in the project.
GO_MK_CGO_DEPS ?=
GO_MK_CGO_CACHE_VERSIONS ?=
GO_MK_CGO_CACHE_INPUTS ?=
GO_MK_TARGET_GOOS ?=
GO_MK_TARGET_GOARCH ?=
export GO_MK_CGO_DEPS GO_MK_CGO_CACHE_VERSIONS GO_MK_CGO_CACHE_INPUTS
export GO_MK_TARGET_GOOS GO_MK_TARGET_GOARCH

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

# Only targets that load packages need the full set of prerequisites.
GO_MK_PREREQS := go-mk-workspace $(GO_MK_GENERATE)
ifdef GO_MK_CGO_DEPS
GO_MK_PREREQS += go-mk-cgo-deps
endif
build build-check fmt fix vet test mutation govulncheck: | $(GO_MK_PREREQS)
lint-golangci lint-deadcode staticcheck-extra: | $(GO_MK_PREREQS)

ifdef GO_MK_WORKSPACE_USE
lint-format: | go-mk-workspace
endif

# Recipe validation

# Load project modules before checking for duplicate recipes.
$(foreach m,$(GO_MK_MODULES),$(eval -include .make/$(m)))

_GO_MK_VALIDATE_PARSE ?=
__validation_pass := $(filter 1,$(_GO_MK_VALIDATE_PARSE))
ifndef __validation_pass
__GO_MK_VALIDATE_PID := $(shell echo $$PPID)
__GO_MK_VALIDATE_ENV := GO_MK_BIN="$(GO_MK_BIN)"
__GO_MK_VALIDATE_ENV += GO_MK_BUILD_REPO="$(GO_MK_BUILD_REPO)"
__GO_MK_VALIDATE_ENV += GO_MK_BUILD_PKG="$(GO_MK_BUILD_PKG)"
__GO_MK_VALIDATE_ENV += GO_MK_API_REPO="$(GO_MK_API_REPO)"
__GO_MK_VALIDATE_ENV += GO_MK_RELEASE_BASE_URL="$(GO_MK_RELEASE_BASE_URL)"

__GO_MK_VALIDATE_CMD := bash "$(_GO_MK_HELPER_DIR)/go-mk-bin.sh" validate-make
__GO_MK_VALIDATE_CMD += --make-pid "$(__GO_MK_VALIDATE_PID)"
__GO_MK_VALIDATE_CMD += --shared-file "$(_GO_MK_SELF)"
__GO_MK_VALIDATE_CMD += $(foreach m,$(GO_MK_MODULES),--shared-file ".make/$(m)")

__GO_MK_VALIDATE_RESULT := $(shell $(__GO_MK_VALIDATE_ENV) $(__GO_MK_VALIDATE_CMD) 2>&1)
__validated := $(filter __GO_MK_VALIDATE_EXIT_0,$(lastword $(__GO_MK_VALIDATE_RESULT)))
ifndef __validated
__GO_MK_VALIDATE_ERROR := $(filter-out __GO_MK_VALIDATE_EXIT_%,$(__GO_MK_VALIDATE_RESULT))
$(error $(or $(__GO_MK_VALIDATE_ERROR),go-makefile recipe validation failed; check engine installation))
endif
endif

endif
