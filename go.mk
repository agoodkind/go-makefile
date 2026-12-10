.PHONY: build deploy clean help help-examples \
	lint lint-tools lint-golangci lint-golangci-baseline lint-golangci-baseline-prune-fixed lint-golangci-baseline-remove-fixed lint-golangci-baseline-accept-new \
	lint-golangci-scope lint-golangci-baseline-scope lint-golangci-baseline-scope-accept-new \
	lint-files lint-diff lint-format lint-gocyclo lint-gocyclo-baseline lint-gocyclo-baseline-prune-fixed lint-gocyclo-baseline-remove-fixed lint-gocyclo-baseline-accept-new fmt vet test mutation govulncheck build-gate build-check check \
	lint-deadcode lint-deadcode-baseline lint-deadcode-baseline-prune-fixed lint-deadcode-baseline-remove-fixed lint-deadcode-baseline-accept-new \
	staticcheck-extra staticcheck-extra-baseline staticcheck-extra-baseline-prune-fixed staticcheck-extra-baseline-remove-fixed staticcheck-extra-baseline-accept-new staticcheck-extra-bin \
	baseline baseline-bin baseline-prune-fixed baseline-remove-fixed baseline-accept-new baseline-add-new \
	go-mk-sync update-go-mk smoke-fetch go-mk-notice go-version-check go-mk-bin ci-changed go-mk-cache-manifest go-mk-ci-job-layout go-mk-quality-gate-manifest go-mk-platforms go-mk-golangci-cache-save-decision go-mk-prepare-submodules go-mk-generate

GO_MK_BASE_URL  ?= https://raw.githubusercontent.com/agoodkind/go-makefile/main
GO_MK_API_REPO  ?= agoodkind/go-makefile
GO_MK_API_REF   ?= main

_GO_MK_SCRIPT_FILES := \
	scripts/go-mk-fetch-one.sh \
	scripts/go-mk-bin.sh \
	scripts/go-mk-sync.sh \
	notices.txt

# __go_mk_prime downloads the go-makefile archive once and copies only the helper
# scripts and notices this file owns into .make/. It runs before _GO_MK_HELPER_DIR
# below first globs .make/scripts, so make's wildcard cache already holds the files
# and the later require checks find them (a glob of an empty dir is cached for the
# whole run). Only .sh and .txt land in .make/, so no go-makefile source pollutes
# the consumer's find-based lint targets. The gh api contents path was removed; a
# single tarball costs zero GITHUB_TOKEN core-REST.
#
# Nothing is removed before its replacement exists. This used to delete every asset
# up front, so that a failed download could not leave a stale file behind. That is
# the same delete-then-fetch shape this branch exists to remove: with the network
# down, a consumer lost its cached .make/scripts/*.sh and notices.txt and could not
# build until the network returned. An asset now changes only once a verified
# replacement has been extracted, so a failed download leaves the previous files
# exactly as they were. Serving a stale script is the lesser failure, and it is
# bounded anyway, because this path runs only for a consumer whose committed
# bootstrap.mk predates the helper.
#
# The archive host is a variable rather than a literal so a test can point this
# path at a local server. As a literal it always reached production
# codeload.github.com, which made the one test covering this path depend on
# network availability and on whatever was on main rather than on its own
# fixture.
GO_MK_CODELOAD_BASE ?= https://codeload.github.com
define __go_mk_prime
	if [ -n "$(GO_MK_DEV_DIR)" ]; then \
		: ; \
	else \
		tmp=$$(mktemp -d "$${TMPDIR:-/tmp}/go-mk.XXXXXXXX") || exit 0; \
		if curl -fsSL --connect-timeout 5 --max-time 30 --retry 3 --retry-delay 2 "$(GO_MK_CODELOAD_BASE)/$(GO_MK_API_REPO)/tar.gz/$(GO_MK_API_REF)" 2>/dev/null | tar -xzf - -C "$$tmp" --strip-components 1 2>/dev/null; then \
			for asset in $(_GO_MK_SCRIPT_FILES); do \
				if [ -f "$$tmp/$$asset" ]; then \
					mkdir -p "$$(dirname ".make/$$asset")"; \
					cp "$$tmp/$$asset" ".make/$$asset"; \
					case "$$asset" in *.sh) chmod +x ".make/$$asset" ;; esac; \
				fi; \
			done; \
		fi; \
		rm -rf "$$tmp"; \
	fi
endef
# Skip the prime entirely under _GO_MK_PROVISIONED so air-gapped or pre-vendored
# runs never touch the network; the require paths below then fail fast if an
# expected asset is missing.
#
# The bootstrap helper provisions every asset in one extraction, so this prime
# is only for a consumer whose committed bootstrap.mk predates the helper. It
# is removed once the fleet has migrated.
ifneq ($(strip $(_GO_MK_PROVISIONED)),1)
ifeq ($(strip $(GO_MK_PROVISION)),)
$(shell mkdir -p .make && { $(call __go_mk_prime); } 1>&2)
endif
endif

_GO_MK_SELF      := $(lastword $(MAKEFILE_LIST))
_GO_MK_SELF_DIR  := $(patsubst %/,%,$(dir $(abspath $(_GO_MK_SELF))))
__GO_MK_LOCAL_SCRIPT_DIR := $(if $(strip $(GO_MK_DEV_DIR)),$(GO_MK_DEV_DIR)/scripts,$(_GO_MK_SELF_DIR)/scripts)
__GO_MK_FETCHED_SCRIPT_DIR := $(CURDIR)/.make/scripts
_GO_MK_HELPER_DIR := $(if $(wildcard $(__GO_MK_LOCAL_SCRIPT_DIR)/go-mk-bin.sh),$(__GO_MK_LOCAL_SCRIPT_DIR),$(__GO_MK_FETCHED_SCRIPT_DIR))
__GO_MK_FETCH_SCRIPT := $(_GO_MK_HELPER_DIR)/go-mk-fetch-one.sh
__GO_MK_LOCAL_NOTICES := $(if $(strip $(GO_MK_DEV_DIR)),$(GO_MK_DEV_DIR)/notices.txt,$(_GO_MK_SELF_DIR)/notices.txt)
_GO_MK_NOTICES_FILE := $(if $(wildcard $(__GO_MK_LOCAL_NOTICES)),$(__GO_MK_LOCAL_NOTICES),$(CURDIR)/.make/notices.txt)

# go.mk still contains this small bootstrap fetcher because old consumers only
# fetch go.mk first. Once helper scripts are present, every larger shell and
# awk body lives under scripts/. Fetch order: dev override > files __go_mk_prime
# already extracted from one codeload tarball into .make/ > raw URL. The gh api
# contents path was removed; a single tarball costs zero GITHUB_TOKEN core-REST.
define __go_mk_fetch_bootstrap_commands
	if [ -n "$(3)" ] && [ -f "$(3)/$(1)" ]; then \
		mkdir -p "$$(dirname "$(2)")"; \
		cp "$(3)/$(1)" "$(2)"; \
		case "$(2)" in *.sh) chmod +x "$(2)" ;; esac; \
	elif [ -s "$(2)" ]; then \
		: ; \
	else \
		mkdir -p "$$(dirname "$(2)")"; \
		tmp=$$(mktemp "$(2).tmp.XXXXXX") || exit 1; \
		err=$$(mktemp "$(2).err.XXXXXX") || { rm -f "$$tmp"; exit 1; }; \
		if curl -fsSL --connect-timeout 5 --max-time 10 "$(GO_MK_BASE_URL)/$(1)?v=$$(date +%s)" -o "$$tmp" 2>"$$err"; then \
			:; \
		elif curl -fsSL --connect-timeout 5 --max-time 10 "$(GO_MK_BASE_URL)/$(1)" -o "$$tmp" 2>"$$err"; then \
			:; \
		else \
			rm -f "$$tmp" "$$err"; \
			exit 1; \
		fi; \
		if [ -s "$$tmp" ]; then \
			mv "$$tmp" "$(2)"; \
			case "$(2)" in *.sh) chmod +x "$(2)" ;; esac; \
			rm -f "$$err"; \
		else \
			rm -f "$$tmp" "$$err"; \
			exit 1; \
		fi; \
	fi
endef

define __go_mk_fetch_bootstrap
$(shell mkdir -p .make && $(call __go_mk_fetch_bootstrap_commands,$(1),$(2),$(GO_MK_DEV_DIR)) > .make/go-mk-bootstrap-fetch.log)
$(if $(wildcard $(2)),,$(error go-makefile failed to fetch $(1) into $(2)))
endef

ifeq ($(_GO_MK_HELPER_DIR),$(__GO_MK_FETCHED_SCRIPT_DIR))
ifeq ($(strip $(_GO_MK_PROVISIONED)),1)
# Honor _GO_MK_PROVISIONED here too: require the pre-vendored fetcher rather than
# curling GO_MK_BASE_URL, so an offline run stays network-free.
__GO_MK_FETCHED_BOOTSTRAP := $(if $(wildcard $(CURDIR)/.make/scripts/go-mk-fetch-one.sh),,$(error go-makefile expected .make/scripts/go-mk-fetch-one.sh; rerun without _GO_MK_PROVISIONED))
else
__GO_MK_FETCHED_BOOTSTRAP := $(call __go_mk_fetch_bootstrap,scripts/go-mk-fetch-one.sh,.make/scripts/go-mk-fetch-one.sh)
endif
endif

define __go-mk-fetch-one
$(if $(filter ok,$(shell mkdir -p .make && bash "$(__GO_MK_FETCH_SCRIPT)" "$(1)" ".make/$(1)" "$(GO_MK_DEV_DIR)" > .make/go-mk-fetch.log 2>&1; test -s ".make/$(1)" && echo ok)),,$(error go-makefile failed to fetch $(1)))
endef

define __go-mk-require-one
$(if $(wildcard $(1)),,$(error go-makefile expected $(1); rerun without _GO_MK_PROVISIONED))
endef

ifeq ($(_GO_MK_HELPER_DIR),$(__GO_MK_FETCHED_SCRIPT_DIR))
ifeq ($(strip $(_GO_MK_PROVISIONED)),1)
__GO_MK_FETCHED_SCRIPTS := $(foreach s,$(_GO_MK_SCRIPT_FILES),$(call __go-mk-require-one,.make/$(s)))
else
# __go_mk_prime already copied each script from the tarball, so require it when
# present and fall back to a per-file fetch (raw) only when the archive was
# unavailable.
__GO_MK_FETCHED_SCRIPTS := $(foreach s,$(_GO_MK_SCRIPT_FILES),$(if $(wildcard $(CURDIR)/.make/$(s)),$(call __go-mk-require-one,.make/$(s)),$(call __go-mk-fetch-one,$(s))))
endif
endif

# GO_MK_MODULES: project sets a list of sibling .mk files to fetch and include.
# Example: GO_MK_MODULES := go-build.mk go-release.mk go-service.mk
GO_MK_MODULES ?=
ifneq ($(filter 1,$(GO_MK_BOOTSTRAP_FETCHED) $(_GO_MK_PROVISIONED)),)
__GO_MK_FETCHED_MODULES := $(foreach m,$(GO_MK_MODULES),$(call __go-mk-require-one,.make/$(m)))
else
__GO_MK_FETCHED_MODULES := $(foreach m,$(GO_MK_MODULES),$(call __go-mk-fetch-one,$(m)))
endif

# Centralized golangci-lint config. Consumers do not maintain their own copy.
GO_MK_GOLANGCI_CONFIG ?= .make/golangci.yml
ifneq ($(filter 1,$(GO_MK_BOOTSTRAP_FETCHED) $(_GO_MK_PROVISIONED)),)
__GO_MK_FETCHED_GOLANGCI := $(call __go-mk-require-one,$(GO_MK_GOLANGCI_CONFIG))
else
__GO_MK_FETCHED_GOLANGCI := $(call __go-mk-fetch-one,golangci.yml)
endif

GOLANGCI_LINT          ?= golangci-lint
GOLANGCI_LINT_TARGETS  ?= ./...
LINT_CONCURRENCY       ?= auto
__GO_MK_COMMA            := ,
GOLANGCI_LINT_FLAGS    ?= -c $(GO_MK_GOLANGCI_CONFIG)
GOLANGCI_LINT_RUN_FLAGS ?= $(GOLANGCI_LINT_FLAGS) --allow-parallel-runners $(if $(filter-out 0 auto,$(strip $(LINT_CONCURRENCY))),--concurrency=$(LINT_CONCURRENCY))
GOLANGCI_LINT_BASELINE ?= .golangci-lint-baseline.txt
GOLANGCI_LINT_BASELINE_RUNS ?= 3
GOLANGCI_LINT_DEFAULT_EXCLUDE_PATHS ?=
GOLANGCI_LINT_EXCLUDE_PATHS ?=
GOLANGCI_LINT_BASELINE_SCOPE_PATTERN ?=
GOLANGCI_FMT_FILES     ?=
LINTER                 ?=
RULE                   ?=
GOFUMPT                ?= gofumpt
GOIMPORTS              ?= goimports
GOCYCLO_OVER           ?= 30
GOCYCLO_TARGETS        ?= $$(find . -name '*.go' -not -name '*_test.go' -not -path './vendor/*' -not -path './gen/*' -not -path './third_party/*')
GOCYCLO_INSTALL        ?= github.com/fzipp/gocyclo/cmd/gocyclo@latest
GOCYCLO_BASELINE       ?= .gocyclo-baseline.txt
GOCYCLO_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
GOCYCLO_EXCLUDE_PATHS  ?=
# v2.14.0 uses golang.org/x/tools v0.50.0, which reads Go 1.27 export data.
GO_BUILD_OUTPUT        ?= $(if $(strip $(CMD)),$(BINARY),)
GO_BUILD_FLAGS         ?=
GO_BUILD_OUTPUT_FLAGS  ?= $(if $(strip $(GO_BUILD_OUTPUT)),-o $(GO_BUILD_OUTPUT),)
GO_BUILD_TARGETS       ?= $(if $(strip $(CMD)),$(CMD),./...)
GO_TEST_TARGETS        ?= ./...
GO_TEST_LDFLAGS        ?=
GO_VET_TARGETS         ?= ./...
GOVULNCHECK_TARGETS    ?= ./...
# v1.8.0 uses golang.org/x/tools v0.50.0, which handles Go 1.27 type analysis.
GOVULNCHECK_INSTALL    ?= golang.org/x/vuln/cmd/govulncheck@v1.10.0
GO_INSTALL_FLAGS       ?= $(filter-out -o %,$(GO_BUILD_FLAGS))
GO_INSTALL_TARGET      ?= $(CMD)

# Gate tokens default to today's Wikipedia featured article slug, but can be
# swapped to any rotating public or private endpoint that emits one string.
GO_MK_GATE_TOKEN_CMD ?= curl -fsSL "https://en.wikipedia.org/api/rest_v1/feed/featured/$$(date -u +%Y/%m/%d)" | jq -r '.tfa.titles.canonical'

BASELINE_CONFIRM   ?=
BASELINE_TOKEN     ?=
BASELINE_TOKEN_CMD ?= $(GO_MK_GATE_TOKEN_CMD)
BASELINE_UPDATE_MODE ?= sync

LINT_GATES := lint-golangci lint-format lint-gocyclo lint-deadcode staticcheck-extra

# lint-deadcode runs golang.org/x/tools/cmd/deadcode and gates new findings
# against a baseline file.
DEADCODE_INSTALL          ?= golang.org/x/tools/cmd/deadcode@latest
DEADCODE_TARGETS          ?= ./...
DEADCODE_BASELINE         ?= .deadcode-baseline.txt
DEADCODE_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
DEADCODE_EXCLUDE_PATHS    ?=

# staticcheck-extra: AST analyzer pass with a baseline-diff gate so only new
# findings fail the build.
STATICCHECK_EXTRA_BIN           ?=
STATICCHECK_EXTRA_BUILD_REPO    ?= $(if $(and $(GO_MK_DEV_DIR),$(wildcard $(GO_MK_DEV_DIR)/staticcheck/cmd/staticcheck-extra)),$(GO_MK_DEV_DIR)/staticcheck)
STATICCHECK_EXTRA_BUILD_PKG     ?= $(if $(STATICCHECK_EXTRA_BUILD_REPO),./cmd/staticcheck-extra)
STATICCHECK_EXTRA_INSTALL       ?=
STATICCHECK_EXTRA_RELEASE_BASE_URL ?=
STATICCHECK_EXTRA_CORE_FLAGS    ?= \
	-slog_error_without_err \
	-banned_direct_output \
	-hot_loop_info_log \
	-missing_boundary_log \
	-no_any_or_empty_interface
STATICCHECK_EXTRA_STRICT_FLAGS  ?= \
	-commandentry \
	-filenameprefix \
	-multiline_call_arguments \
	-wrapped_error_without_slog \
	-os_exit_outside_main \
	-context_todo_in_production \
	-time_sleep_in_production \
	-panic_in_production \
	-time_now_outside_clock \
	-goroutine_without_recover \
	-grpc_handler_missing_peer_enrichment \
	-nolint_ban \
	-string_switch_should_be_enum \
	-thin_wrapper_to_launderable_call \
	-rta_throwaway_registration \
	-rta_synthetic_marker_call \
	-rta_slog_field_bypass \
	-lifecycle_noop_closer \
	-lifecycle_silent_close_err \
	-no_tilde_path_literal \
	-env_key_constants \
	-doc_structure
# The engine appends these flags even when a consumer overrides
# STATICCHECK_EXTRA_FLAGS.
STATICCHECK_EXTRA_TEST_FLAGS    ?=
STATICCHECK_EXTRA_FLAGS        ?= $(STATICCHECK_EXTRA_CORE_FLAGS) $(STATICCHECK_EXTRA_STRICT_FLAGS)
STATICCHECK_EXTRA_TARGETS       ?= ./...
STATICCHECK_EXTRA_BASELINE      ?= .staticcheck-extra-baseline.txt
STATICCHECK_EXTRA_DEFAULT_EXCLUDE_PATHS ?= _test\.go:
STATICCHECK_EXTRA_EXCLUDE_PATHS ?=

# mutation: mutation tests with gremlins. The target runs the tool once per
# directory in MUTATION_PACKAGES, writes the combined JSON report to
# MUTATION_REPORT and a Markdown summary to MUTATION_SUMMARY, and exits 0. Set
# MUTATION_MIN_SCORE to a percentage from 0 to 100 to fail the target when
# killed / (killed + lived) is below that score. MUTATION_FLAGS passes extra
# flags to `gremlins unleash`, for example --tags or --workers.
MUTATION_INSTALL   ?= github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0
MUTATION_PACKAGES  ?= .
MUTATION_FLAGS     ?=
# The per-mutant timeout is the coverage run time multiplied by this
# coefficient. Timed-out mutants do not count toward the score.
MUTATION_TIMEOUT_COEFFICIENT ?= 20
MUTATION_MIN_SCORE ?=
MUTATION_REPORT    ?= .make/mutation-report.json
MUTATION_SUMMARY   ?= .make/mutation-summary.md

# go-mk engine binary, built on demand from this (root) module. The install
# spec follows GO_MK_API_REF, the same ref the assets under .make came from,
# so the engine and the pipeline it runs are never two different versions.
#
# Pinning this to @main instead would split them for any consumer that pins a
# ref, and it makes testing an unmerged branch report a failure that merging
# would remove: the bootstrap installs the branch's engine, this reinstalls
# main's over the same path, and the next parse execs an engine that predates
# the command the branch's helper calls.
#
# GO_MK_API_REPO is deliberately not woven in. A fork's module path is not
# derivable from its repository path, so a fork that needs its own engine sets
# GO_MK_INSTALL directly.
# bootstrap.mk sets this before including go.mk, so the ?= keeps a consumer's
# value. It is repeated here because this repository runs go.mk directly, with
# no bootstrap.mk, where an undefined ref would build the spec as a bare @.
GO_MK_API_REF      ?= main
GO_MK_BIN          ?=
GO_MK_BUILD_REPO   ?= $(if $(and $(GO_MK_DEV_DIR),$(wildcard $(GO_MK_DEV_DIR)/cmd/go-mk)),$(GO_MK_DEV_DIR))
GO_MK_BUILD_PKG    ?= $(if $(GO_MK_BUILD_REPO),./cmd/go-mk)
# go-mk provision writes .make/.go-mk-commit with the commit of the codeload
# tarball that supplied this go.mk. proxy.golang.org can resolve
# GO_MK_API_REF=main to an older commit for 30 minutes or more after a merge,
# and an engine from that commit fails on commands this go.mk runs. The install
# spec uses the recorded commit. A fork GO_MK_API_REPO does not use the commit:
# goodkind.io/go-makefile does not contain a fork commit.
GO_MK_ENGINE_COMMIT := $(if $(filter agoodkind/go-makefile,$(GO_MK_API_REPO)),$(if $(wildcard .make/.go-mk-commit),$(strip $(shell cat .make/.go-mk-commit))))
GO_MK_INSTALL      ?= goodkind.io/go-makefile/cmd/go-mk@$(or $(GO_MK_ENGINE_COMMIT),$(GO_MK_API_REF))

# Path to the resolved go-mk engine binary. go-mk-bin.sh prints the configured
# GO_MK_BIN or the on-demand .make/go-mk build output. The lint targets depend
# on the go-mk-bin target so the binary is built before they invoke it.
__GO_MK_ENGINE := $(if $(strip $(GO_MK_BIN)),$(GO_MK_BIN),$(CURDIR)/.make/go-mk)

export _GO_MK_ROOT := $(CURDIR)
export _GO_MK_SELF
export _GO_MK_SELF_DIR
export GO_MK_DEV_DIR
export _GO_MK_HELPER_DIR
export _GO_MK_NOTICES_FILE
export GO_MK_NOTICE_MAKEFILE
export _GO_MK_SCRIPT_FILES
export GO_MK_BASE_URL
export GO_MK_API_REPO
export GO_MK_API_REF
export GOLANGCI_LINT
export GOLANGCI_LINT_TARGETS
export GOLANGCI_LINT_FLAGS
export GOLANGCI_LINT_RUN_FLAGS
export GOLANGCI_LINT_BASELINE
export GOLANGCI_LINT_BASELINE_RUNS
export GOLANGCI_LINT_DEFAULT_EXCLUDE_PATHS
export GOLANGCI_LINT_EXCLUDE_PATHS
export GOLANGCI_LINT_BASELINE_SCOPE_PATTERN
export GOLANGCI_FMT_FILES
export LINTER
export RULE
export GOLANGCI_LINT_INSTALL
export GOFUMPT_INSTALL
export GOIMPORTS_INSTALL
export LINT_CONCURRENCY
export LINT_GATES
export LINT_FILES
export BASELINE
export BASELINE_CONFIRM
export BASELINE_TOKEN
export BASELINE_TOKEN_CMD
export BASELINE_UPDATE_MODE
export GO_MK_GATE_TOKEN_CMD
export GOCYCLO_OVER
export GOCYCLO_TARGETS
export GOCYCLO_INSTALL
export GOCYCLO_BASELINE
export GOCYCLO_DEFAULT_EXCLUDE_PATHS
export GOCYCLO_EXCLUDE_PATHS
export GO_TEST_TARGETS
export GO_TEST_LDFLAGS
export GO_VET_TARGETS
export GOVULNCHECK_TARGETS
export GOVULNCHECK_INSTALL
export DEADCODE_INSTALL
export DEADCODE_TARGETS
export DEADCODE_BASELINE
export DEADCODE_DEFAULT_EXCLUDE_PATHS
export DEADCODE_EXCLUDE_PATHS
export STATICCHECK_EXTRA_BIN
export STATICCHECK_EXTRA_BUILD_REPO
export STATICCHECK_EXTRA_BUILD_PKG
export STATICCHECK_EXTRA_INSTALL
export STATICCHECK_EXTRA_RELEASE_BASE_URL
export STATICCHECK_EXTRA_FLAGS
export STATICCHECK_EXTRA_TEST_FLAGS
export STATICCHECK_EXTRA_TARGETS
export STATICCHECK_EXTRA_BASELINE
export STATICCHECK_EXTRA_DEFAULT_EXCLUDE_PATHS
export STATICCHECK_EXTRA_EXCLUDE_PATHS
export MUTATION_INSTALL
export MUTATION_PACKAGES
export MUTATION_FLAGS
export MUTATION_TIMEOUT_COEFFICIENT
export MUTATION_MIN_SCORE
export MUTATION_REPORT
export MUTATION_SUMMARY
export GO_MK_BIN
export GO_MK_BUILD_REPO
export GO_MK_BUILD_PKG
export GO_MK_INSTALL
# GO_MK_PLATFORMS is the optional "goos/goarch ..." matrix. When a consumer sets
# it (for example a daemon built for linux/amd64 and freebsd/amd64), the analysis
# gates and build-check run once per target with GOOS/GOARCH forced, so local and
# CI validate every platform from this one committed declaration. Empty leaves
# the host-only behavior unchanged.
export GO_MK_PLATFORMS
# GO_MK_RESOLVED_PLATFORMS uses RELEASE_PLATFORMS when nonempty,
# otherwise GO_MK_PLATFORMS when nonempty.
# GO_MK_DEFAULT_PLATFORMS is the final fallback.
# The engine also reads GO_MK_DEFAULT_PLATFORMS from the environment.
GO_MK_DEFAULT_PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64
export GO_MK_DEFAULT_PLATFORMS
GO_MK_RESOLVED_PLATFORMS = $(or $(strip $(RELEASE_PLATFORMS)),$(strip $(GO_MK_PLATFORMS)),$(GO_MK_DEFAULT_PLATFORMS))

ifeq ($(filter go-build.mk,$(GO_MK_MODULES)),)
build: go-mk-bin
	@"$(__GO_MK_ENGINE)" build-gate
	go build $(GO_BUILD_OUTPUT_FLAGS) $(GO_BUILD_FLAGS) $(GO_BUILD_TARGETS)

deploy:
	@if [ -z "$(strip $(GO_INSTALL_TARGET))" ]; then echo "deploy: GO_INSTALL_TARGET is not set"; exit 1; fi
	@printf 'deploy: installing %s\n' '$(GO_INSTALL_TARGET)'
	go install $(GO_INSTALL_FLAGS) $(GO_INSTALL_TARGET)

clean:
	@if [ -z "$(strip $(BINARY))" ]; then echo "clean: BINARY is not set (skipped)"; exit 0; fi
	rm -f $(BINARY)
endif

help:
	@printf '%s\n' 'Canonical entry points:'
	@printf '  %-40s %s\n' 'help-examples [LINTER=... RULE=...]' 'list choices; narrow to one rule to print its examples'
	@printf '  %-40s %s\n' 'build' 'local build-check, then compile; CI skips inline gate only with OIDC proof'
	@printf '  %-40s %s\n' 'check' 'unsupported; run make build directly'
	@printf '  %-40s %s\n' 'lint' 'unsupported; run make build directly'
	@printf '  %-40s %s\n' 'build-check' 'vet + lint + Go version'
	@printf '  %-40s %s\n' 'govulncheck' 'run vulnerability scanning explicitly'
	@printf '  %-40s %s\n' 'fmt' 'apply configured Go formatters'
	@printf '  %-40s %s\n' 'test' 'go test ./...'
	@printf '  %-40s %s\n' 'mutation MUTATION_PACKAGES=...' 'mutation tests; report and summary under .make'
	@printf '  %-40s %s\n' 'go-version-check' 'report whether go.mod tracks the latest Go release'
	@printf '\n%s\n' 'Scoped iteration:'
	@printf '  %-40s %s\n' 'lint-diff' 'run scoped lint against staged Go files'
	@printf '  %-40s %s\n' 'lint-files LINT_FILES=...' 'run scoped lint against listed files'
	@printf '  %-40s %s\n' 'lint-golangci-scope LINTER=.. RULE=..' 'run one golangci linter or rule against its baseline slice'
	@printf '\n%s\n' 'Lint sub-targets:'
	@printf '  %-40s %s\n' 'lint-tools' 'install golangci-lint, gofumpt, and goimports'
	@printf '  %-40s %s\n' 'lint-golangci' 'golangci-lint with baseline gate'
	@printf '  %-40s %s\n' 'lint-format' 'formatter diff gate'
	@printf '  %-40s %s\n' 'lint-gocyclo' 'gocyclo with baseline gate'
	@printf '  %-40s %s\n' 'lint-deadcode' 'deadcode with baseline gate'
	@printf '  %-40s %s\n' 'staticcheck-extra' 'custom analyzers with baseline gate'
	@printf '\n%s\n' 'Baseline maintenance (maintainer use, guarded by BASELINE_CONFIRM and BASELINE_TOKEN):'
	@printf '  %-40s %s\n' 'baseline' 'refresh the recorded baselines'
	@printf '  %-40s %s\n' 'lint-golangci-baseline-scope LINTER=.. RULE=..' 'baseline only one golangci linter or rule slice'
	@printf '\n%s\n' 'Pipeline maintenance:'
	@printf '  %-40s %s\n' 'go-mk-sync / update-go-mk' 'refresh go.mk, helper scripts, modules, and golangci.yml'
	@printf '  %-40s %s\n' 'smoke-fetch' 'force a fetch-path smoke run'

help-examples: go-mk-bin
	@"$(__GO_MK_ENGINE)" help-examples

lint:
	$(error make lint is not supported. Run make build directly.)

go-mk-notice: go-mk-bin
	@"$(__GO_MK_ENGINE)" notice || true

lint-tools: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-tools

lint-golangci: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-golangci

lint-format: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-format

lint-gocyclo: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-gocyclo

lint-gocyclo-baseline: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline gocyclo

lint-gocyclo-baseline-prune-fixed: go-mk-bin
	@BASELINE_UPDATE_MODE=prune-fixed "$(__GO_MK_ENGINE)" baseline gocyclo

lint-gocyclo-baseline-remove-fixed: lint-gocyclo-baseline-prune-fixed

lint-gocyclo-baseline-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline gocyclo

lint-files: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-files

lint-diff: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-diff

fmt: go-mk-bin
	@"$(__GO_MK_ENGINE)" fmt

vet: go-mk-bin
	@"$(__GO_MK_ENGINE)" vet

test: go-mk-bin
	@"$(__GO_MK_ENGINE)" test

mutation: go-mk-bin
	@"$(__GO_MK_ENGINE)" mutation

govulncheck: go-mk-bin
	@"$(__GO_MK_ENGINE)" govulncheck

go-version-check: go-mk-bin
	@"$(__GO_MK_ENGINE)" go-version-check

# ci-changed reports whether a CI push touched anything the Go build depends on,
# writing changed=<bool> to GITHUB_OUTPUT. It only runs the go-mk engine, which
# uses `go list -e` plus declared trigger dirs and fails safe to changed=true on
# uncertainty, so detection stays cheap and never runs codegen.
ci-changed: go-mk-bin
	@"$(__GO_MK_ENGINE)" ci-changed

go-mk-cache-manifest: go-mk-bin
	@"$(__GO_MK_ENGINE)" cache-manifest

go-mk-ci-job-layout: go-mk-bin
	@"$(__GO_MK_ENGINE)" ci-job-layout

go-mk-quality-gate-manifest: go-mk-bin
	@GO_MK_JOB_LAYOUT=quality-gate "$(__GO_MK_ENGINE)" ci-job-layout

# The workflows run this target before go-mk-bin. A new engine command here
# fails every consumer until proxy.golang.org serves that engine for @main.
go-mk-platforms:
	@printf '%s\n' '$(GO_MK_RESOLVED_PLATFORMS)'
	@if [ -n "$${GITHUB_OUTPUT:-}" ]; then printf 'platforms=%s\n' '$(GO_MK_RESOLVED_PLATFORMS)' >> "$${GITHUB_OUTPUT}"; fi

go-mk-golangci-cache-save-decision: go-mk-bin
	@"$(__GO_MK_ENGINE)" golangci-cache-save-decision

go-mk-prepare-submodules: go-mk-bin
	@"$(__GO_MK_ENGINE)" prepare-generated-submodules

lint-deadcode: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-deadcode

baseline-bin go-mk-bin:
	@bash "$(_GO_MK_HELPER_DIR)/go-mk-bin.sh" bin

staticcheck-extra-bin: go-mk-bin
	@"$(__GO_MK_ENGINE)" staticcheck-extra-bin

staticcheck-extra: go-mk-bin
	@"$(__GO_MK_ENGINE)" staticcheck-extra

lint-golangci-baseline: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline golangci

lint-golangci-baseline-prune-fixed: go-mk-bin
	@BASELINE_UPDATE_MODE=prune-fixed "$(__GO_MK_ENGINE)" baseline golangci

lint-golangci-baseline-remove-fixed: lint-golangci-baseline-prune-fixed

lint-golangci-baseline-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline golangci

lint-golangci-scope: go-mk-bin
	@"$(__GO_MK_ENGINE)" lint-golangci-scope

lint-golangci-baseline-scope: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline golangci-scope

lint-golangci-baseline-scope-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline golangci-scope

lint-deadcode-baseline: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline deadcode

lint-deadcode-baseline-prune-fixed: go-mk-bin
	@BASELINE_UPDATE_MODE=prune-fixed "$(__GO_MK_ENGINE)" baseline deadcode

lint-deadcode-baseline-remove-fixed: lint-deadcode-baseline-prune-fixed

lint-deadcode-baseline-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline deadcode

staticcheck-extra-baseline: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline staticcheck-extra

staticcheck-extra-baseline-prune-fixed: go-mk-bin
	@BASELINE_UPDATE_MODE=prune-fixed "$(__GO_MK_ENGINE)" baseline staticcheck-extra

staticcheck-extra-baseline-remove-fixed: staticcheck-extra-baseline-prune-fixed

staticcheck-extra-baseline-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline staticcheck-extra

build-check: go-mk-bin
	@"$(__GO_MK_ENGINE)" build-check

build-gate: go-mk-bin
	@"$(__GO_MK_ENGINE)" build-gate

check:
	$(error make check is not supported. Run make build directly.)

baseline: go-mk-bin
	@BASELINE_UPDATE_MODE=sync "$(__GO_MK_ENGINE)" baseline all

baseline-prune-fixed: go-mk-bin
	@BASELINE_UPDATE_MODE=prune-fixed "$(__GO_MK_ENGINE)" baseline all

baseline-remove-fixed: baseline-prune-fixed

baseline-accept-new: go-mk-bin
	@BASELINE_UPDATE_MODE=accept-new "$(__GO_MK_ENGINE)" baseline all

baseline-add-new: baseline-accept-new

update-go-mk go-mk-sync:
	@bash "$(_GO_MK_HELPER_DIR)/go-mk-sync.sh" update

smoke-fetch:
	@bash "$(_GO_MK_HELPER_DIR)/go-mk-sync.sh" smoke-fetch

# GO_MK_GENERATE: opt-in codegen prerequisite. A consumer sets this BEFORE
# `include bootstrap.mk` to the name(s) of codegen target(s) that must run
# before any target loads or compiles packages (for example tree-sitter
# parser generation, proto, or go:embed payloads). Space-separated for
# multiple targets. The codegen target itself is defined in the consumer
# Makefile; go.mk only references it as an order-only prerequisite, so it
# runs first without forcing the .PHONY engine targets to rebuild.
GO_MK_GENERATE ?=

# GO_MK_GENERATE_INPUTS: optional repo-relative directories whose changes force
# ci-changed to run every gate for a codegen repo. Set this with
# GO_MK_GENERATE to earn docs-only skips; leave it empty to fail safe to
# always-run.
GO_MK_GENERATE_INPUTS ?=

# GO_MK_GENERATE_OUTPUTS: optional repo-relative generated paths that the
# reusable GitHub workflows may restore and save. These paths are the cache
# payload only; they are not freshness inputs. Use only ignored generated files,
# not tracked sources that checkout already owns.
GO_MK_GENERATE_OUTPUTS ?=

# GO_MK_WORKSPACE_USE: opt-in go.work routing. A consumer sets this BEFORE
# `include bootstrap.mk` to the use-paths of a workspace whose modules the
# proxy cannot build on their own (for example a submodule-vendored module
# whose C sources are absent from its module zip). go-mk-workspace then
# materializes a gitignored go.work from those paths before any compile, so a
# fresh checkout, worktree, or CI run routes the modules without a committed
# go.work or a go.mod replace (the latter is rejected by gomoddirectives). An
# existing go.work is left untouched, so a developer override survives.
GO_MK_WORKSPACE_USE ?=

# GO_MK_WORKSPACE_NO_AUTOSHADOW: opt-out for the inherited-go.work self-heal. When
# a repo declares no GO_MK_WORKSPACE_USE but its working directory sits inside a
# parent checkout that has a go.work (a worktree nested under a primary), Go
# discovers that parent go.work and turns workspace mode on, and the parent's
# use-paths do not list this module, so every compile-bearing gate fails with
# "directory prefix . does not contain modules listed in go.work". By default
# go-mk-workspace materializes a local `go work init .` that shadows the parent so
# the module resolves. Set this to 1 to skip the shadow and only print the cause.
GO_MK_WORKSPACE_NO_AUTOSHADOW ?=

# Exported so the ci-changed engine command treats the workspace use-paths (the
# vendored modules whose inputs go list cannot see on their own) as relevant.
export GO_MK_GENERATE
export GO_MK_GENERATE_INPUTS
export GO_MK_GENERATE_OUTPUTS
export GO_MK_WORKSPACE_USE
export GO_MK_WORKSPACE_NO_AUTOSHADOW

# GO_MK_CGO_DEPS: opt-in, space-separated list of external C library dependency
# names a consumer links through cgo. A consumer sets this BEFORE
# `include bootstrap.mk` and, for each <dep>, defines a target go-mk-cgo-dep-<dep>
# that builds the library into GO_MK_CGO_PREFIX and installs a pkg-config .pc file
# under $(GO_MK_CGO_PREFIX)/lib/pkgconfig. go-makefile names no specific library;
# only the consumer does. Empty (the default) is a complete no-op: go-mk-cgo-deps
# is never invoked and the build environment is unchanged.
GO_MK_CGO_DEPS ?=

# GO_MK_CGO_CACHE_VERSIONS: optional space-separated dep=version pairs that
# become part of the cgo dependency output cache key. Consumers should list the
# external library versions their go-mk-cgo-dep-<dep> targets build, for example
# pcre2=10.45. Empty is allowed and only makes the cache key less specific.
GO_MK_CGO_CACHE_VERSIONS ?=

# GO_MK_CGO_CACHE_INPUTS: optional space-separated script or recipe input paths
# whose file hashes become part of the cgo dependency output cache key. Use this
# for helper scripts that build the C libraries. Empty is allowed and only makes
# the cache key less specific.
GO_MK_CGO_CACHE_INPUTS ?=

# GO_MK_TARGET_GOOS / GO_MK_TARGET_GOARCH: the os/arch currently being built. The
# release command sets these per platform so a consumer's go-mk-cgo-dep-<dep>
# target provisions the right library for a darwin cross build or a linux native
# build. They are empty for a plain host build.
GO_MK_TARGET_GOOS   ?=
GO_MK_TARGET_GOARCH ?=

# GO_MK_CGO_PREFIX: absolute per-target install prefix, keyed by os/arch so a
# darwin cross build and a linux native build never share artifacts. The release
# command overrides this with the same path it adds to PKG_CONFIG_PATH for
# `go build`; the default keeps a direct `make go-mk-cgo-deps` self-consistent.
# An empty target tuple (a plain host build) falls back to the os/arch that
# `go build` targets by default (go env GOOS/GOARCH, the host unless the caller
# exports an override), so host artifacts land under .make/cgo/<goos>-<goarch>
# instead of .make/cgo/-. The fallback is all-or-nothing: a half-set tuple keys
# the prefix verbatim, so the misconfiguration stays visible instead of
# silently mixing a declared os with a host arch.
GO_MK_CGO_PREFIX ?= $(CURDIR)/.make/cgo/$(if $(strip $(GO_MK_TARGET_GOOS)$(GO_MK_TARGET_GOARCH)),$(GO_MK_TARGET_GOOS)-$(GO_MK_TARGET_GOARCH),$(__GO_MK_HOST_GOOS)-$(__GO_MK_HOST_GOARCH))

export GO_MK_CGO_DEPS
export GO_MK_CGO_CACHE_VERSIONS
export GO_MK_CGO_CACHE_INPUTS
export GO_MK_TARGET_GOOS
export GO_MK_TARGET_GOARCH

.PHONY: go-mk-cgo-deps
ifneq ($(strip $(GO_MK_CGO_DEPS)),)

# The fallback os/arch (go env GOOS/GOARCH) resolve once per parse, and only for
# a cgo consumer, so a consumer without declared cgo deps pays no `go env` shell
# cost at parse time.
__GO_MK_HOST_GOOS   := $(shell go env GOOS)
__GO_MK_HOST_GOARCH := $(shell go env GOARCH)

# go-mk-cgo-deps runs each consumer go-mk-cgo-dep-<dep> target with a per-target
# environment: GO_MK_TARGET_GOOS/GOARCH name the build target, GO_MK_CGO_PREFIX is
# the install prefix, and PKG_CONFIG_PATH is prepended with the prefix's pkgconfig
# directory so the just-built .pc files resolve first. The cross toolchain
# arrives as GO_MK_CC / GO_MK_CXX (the release workflow publishes them job-wide
# for a darwin cross build); this hook resolves them into CC / CXX so a dep
# recipe compiles with the target's compiler no matter which entry point invoked
# it: the release engine, a consumer's order-only prerequisite, or a direct
# `make go-mk-cgo-deps`. When GO_MK_CC / GO_MK_CXX are unset, CC and CXX pass
# through unchanged (a linux job's multi-word `ccache gcc`, a native build's
# host default). The exports are target-specific, so they reach the prerequisite
# go-mk-cgo-dep-<dep> targets without altering any other recipe's environment.
go-mk-cgo-deps: export GO_MK_TARGET_GOOS   := $(GO_MK_TARGET_GOOS)
go-mk-cgo-deps: export GO_MK_TARGET_GOARCH := $(GO_MK_TARGET_GOARCH)
go-mk-cgo-deps: export GO_MK_CGO_PREFIX    := $(GO_MK_CGO_PREFIX)
go-mk-cgo-deps: export PKG_CONFIG_PATH      := $(GO_MK_CGO_PREFIX)/lib/pkgconfig$(if $(strip $(PKG_CONFIG_PATH)),:$(PKG_CONFIG_PATH))
ifneq ($(strip $(GO_MK_CC)),)
go-mk-cgo-deps: export CC := $(GO_MK_CC)
endif
ifneq ($(strip $(GO_MK_CXX)),)
go-mk-cgo-deps: export CXX := $(GO_MK_CXX)
endif
go-mk-cgo-deps: $(foreach d,$(GO_MK_CGO_DEPS),go-mk-cgo-dep-$(d))
	@:

# A cgo consumer's host gates (vet, lint, test) type-check the cgo package, so
# the provisioned .pc files must resolve for every compile-bearing target, not
# only inside the go-mk-cgo-deps recipe environment. This export sits after the
# target-specific PKG_CONFIG_PATH export above, which captured the original
# value, so a dep recipe sees the prefix prepended exactly once.
export PKG_CONFIG_PATH := $(GO_MK_CGO_PREFIX)/lib/pkgconfig$(if $(strip $(PKG_CONFIG_PATH)),:$(PKG_CONFIG_PATH))

else

# Without declared cgo deps the hook is an explicit no-op, so a direct
# `make go-mk-cgo-deps` still succeeds and the build environment is unchanged.
go-mk-cgo-deps:
	@:

endif

# go-mk-workspace runs before every compile-bearing gate. It has two jobs.
#
# 1. Declared routing. When GO_MK_WORKSPACE_USE is set and no local go.work
#    exists, it writes one from those use-paths (the original behavior).
#
# 2. Inherited-go.work self-heal. When the repo declares no use-paths, it checks
#    whether Go has activated a go.work from a parent directory (the nested-
#    worktree case). If that parent workspace does not cover this module, it
#    writes a local `go work init .` that shadows the parent so the module
#    resolves, instead of leaving the gate to fail with a misleading typecheck
#    cascade. The `go list ./...` probe reproduces the exact failing operation, so
#    the shadow is written only when the inherited workspace is genuinely broken
#    for this directory, never when it legitimately covers it (a real monorepo
#    root). GO_MK_WORKSPACE_NO_AUTOSHADOW=1 prints the cause instead of writing.
#
# An existing local go.work keeps every use-path except an undeclared one
# without a go.mod. When no go.work is active anywhere, the recipe exits after
# one `go env GOWORK` call, so a repo without workspaces pays only that.
#
# Both branches force the output path with GOWORK=$(CURDIR)/go.work so `go work
# init` writes a local file. Without it, a nested worktree inherits the parent's
# active GOWORK, and `go work init` targets that parent path and fails with
# "already exists" instead of writing the local file. Forcing the path is a no-op
# for a standalone checkout where GOWORK is empty.
.PHONY: go-mk-workspace
go-mk-workspace:
	@if [ -f go.work ]; then \
		for use_path in $$(GOWORK="$(CURDIR)/go.work" go work edit -json | sed -n 's/^.*"DiskPath": "\(.*\)".*$$/\1/p'); do \
			case " $(strip $(GO_MK_WORKSPACE_USE)) " in \
				*" $${use_path#./} "*) continue ;; \
			esac; \
			if [ ! -f "$$use_path/go.mod" ]; then \
				echo "go-mk-workspace: dropping $$use_path from go.work because it does not have a go.mod"; \
				GOWORK="$(CURDIR)/go.work" go work edit -dropuse="$$use_path"; \
			fi; \
		done; \
	elif [ -n "$(strip $(GO_MK_WORKSPACE_USE))" ]; then \
		echo "go-mk-workspace: creating go.work (use $(GO_MK_WORKSPACE_USE))"; \
		GOWORK="$(CURDIR)/go.work" go work init $(GO_MK_WORKSPACE_USE); \
	else \
		gw=$$(go env GOWORK 2>/dev/null); \
		case "$$gw" in \
			"") : ;; \
			"$(CURDIR)/"*) : ;; \
			*) \
				if go list ./... >/dev/null 2>&1; then \
					: ; \
				elif [ -n "$(strip $(GO_MK_WORKSPACE_NO_AUTOSHADOW))" ]; then \
					echo "go-mk-workspace: inherited go.work at $$gw does not cover this module; run 'go work init .' or set GOWORK=off"; \
				else \
					echo "go-mk-workspace: shadowing inherited go.work ($$gw) with local 'go work init .'"; \
					GOWORK="$(CURDIR)/go.work" go work init .; \
				fi ;; \
		esac; \
	fi

# go-mk-workspace runs after codegen so a use-path provided by a generated
# submodule has its go.mod before `go work init` reads it. go work init silently
# drops a use-path whose directory contains no module, which would otherwise
# leave the build to download that module from the proxy instead of using the
# local tree.
ifneq ($(strip $(GO_MK_GENERATE)),)
go-mk-workspace: | $(GO_MK_GENERATE)
endif

# Combined order-only prerequisites attached to every target that loads or
# compiles packages. go-mk-workspace is always present: it self-heals an
# inherited go.work even for a repo that declares no GO_MK_WORKSPACE_USE, and it
# is a cheap no-op (one `go env GOWORK`) when no workspace is active. This block
# sits before the module include so the recipe-less build rule merges onto
# go-build.mk's build recipe.
#
# The CI legs lint-format and lint-gocyclo compile no package. Neither one
# takes a codegen or cgo prerequisite.
#
# goimports in lint-format resolves imports. In a module that sets
# GO_MK_WORKSPACE_USE, goimports needs go.work. lint-format takes
# go-mk-workspace in that module.
#
# ci-changed takes no prerequisite. Detection runs no codegen and no
# go-mk-workspace.
#
# A declared GO_MK_CGO_DEPS adds
# go-mk-cgo-deps so the C libraries exist before any target compiles the cgo
# package; a dep recipe that needs generated inputs first declares its own
# ordering (go-mk-cgo-dep-x: | $(GO_MK_GENERATE)).
GO_MK_PREREQS := go-mk-workspace $(GO_MK_GENERATE) $(if $(strip $(GO_MK_CGO_DEPS)),go-mk-cgo-deps)
ifneq ($(strip $(GO_MK_PREREQS)),)
build build-check lint-golangci lint-deadcode staticcheck-extra fmt vet test mutation govulncheck: | $(GO_MK_PREREQS)
endif
ifneq ($(strip $(GO_MK_WORKSPACE_USE)),)
lint-format: | go-mk-workspace
endif

# go-mk-generate runs only the consumer codegen prerequisite, so a CI prepare
# job can warm the generated-output cache once without compiling. It deliberately
# omits go.work routing and cgo deps, which belong to the compile stage. An empty
# GO_MK_GENERATE leaves it with no prerequisites and an empty recipe, a no-op for
# a consumer without codegen.
.PHONY: go-mk-generate
go-mk-generate: | $(GO_MK_GENERATE)

# Include opt-in modules at end so they see all go.mk definitions.
$(foreach m,$(GO_MK_MODULES),$(eval -include .make/$(m)))

# Validate a complete parse before Make can run consumer recipes.
_GO_MK_VALIDATE_PARSE ?=
ifneq ($(strip $(_GO_MK_VALIDATE_PARSE)),1)
__GO_MK_VALIDATE_PID := $(shell echo $$PPID)
__GO_MK_VALIDATE_RESULT := $(shell GO_MK_BIN="$(GO_MK_BIN)" GO_MK_BUILD_REPO="$(GO_MK_BUILD_REPO)" GO_MK_BUILD_PKG="$(GO_MK_BUILD_PKG)" GO_MK_INSTALL="$(GO_MK_INSTALL)" bash "$(_GO_MK_HELPER_DIR)/go-mk-bin.sh" validate-make --make-pid "$(__GO_MK_VALIDATE_PID)" --shared-file "$(_GO_MK_SELF)" $(foreach m,$(GO_MK_MODULES),--shared-file ".make/$(m)") 2>&1)
ifneq ($(lastword $(__GO_MK_VALIDATE_RESULT)),__GO_MK_VALIDATE_EXIT_0)
$(error $(or $(strip $(filter-out __GO_MK_VALIDATE_EXIT_%,$(__GO_MK_VALIDATE_RESULT))),go-makefile recipe validation failed; check engine installation))
endif
endif
