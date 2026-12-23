BINARY := widget
CMD := ./cmd/widget
VPKG := example.com/widget/version
GKLOG_VPKG := example.com/logger
GO_BUILD_LDFLAGS := -X main.Flavor=consumer
GO_BUILD_TAGS := local

# Project hooks
GO_MK_GENERATE := generate
GO_MK_CGO_DEPS := example
GO_MK_CC := ccache cc

# Installation and release settings
XDG_BIN_HOME := $(CURDIR)/install directory
RELEASE_PLATFORMS := linux/arm64
LAUNCHD_LABEL := io.example.widget
SYSTEMD_UNIT := widget.service
CERT_ID := local-identity

# Load all three modules from the test checkout.
GO_MK_MODULES := go-build.mk go-service.mk go-release.mk
GO_MK_PROVISION := ok
GO_MK_BOOTSTRAP_FETCHED := 1

include .make/go.mk

# Consumers expand these variables when Make reads the project rules.
inspect := GO_MK_PREREQS GO_MK_CGO_PREFIX GO_MK_RESOLVED_PLATFORMS GO_MK_REUSE_OUTPUTS
inspect += GIT_VERSION GO_BUILD_LDFLAGS GO_BUILD_FLAGS GO_BUILD_OUTPUT_FLAGS
inspect += INSTALL_BIN DIST_BIN CODESIGN_TIMESTAMP LINT_CONCURRENCY GOLANGCI_LINT_RUN_FLAGS
inspect += LAUNCHD_PLIST LAUNCHD_TEMPLATE SYSTEMD_USER_UNIT SYSTEMD_TEMPLATE LOG_PATH
$(foreach name,$(inspect),$(info $(name)=$($(name))))

# A project can set defaults after the include only for undefined variables.
$(info RELEASE_PRERELEASE origin=$(origin RELEASE_PRERELEASE))
$(info GO_MK_CGO_OPTIONAL origin=$(origin GO_MK_CGO_OPTIONAL))

# An unset variable differs from an empty variable in the recipe environment.
inspect: | $(GO_MK_PREREQS)
	@printf 'export LINT_CONCURRENCY=%s\n' "$${LINT_CONCURRENCY-unset}"
	@printf 'export INSTALL_DIR=%s\n' "$${INSTALL_DIR-unset}"
	@printf 'export GO_BUILD_LDFLAGS=%s\n' "$${GO_BUILD_LDFLAGS-unset}"
	@printf 'export RELEASE_PLATFORMS=%s\n' "$${RELEASE_PLATFORMS-unset}"
	@printf 'export INSTALL_BIN=%s\n' "$${INSTALL_BIN-unset}"
	@printf 'export LOG_PATH=%s\n' "$${LOG_PATH-unset}"
	@printf 'export GO_MK_MODULES=%s\n' "$${GO_MK_MODULES-unset}"

generate:
	@echo generated

go-mk-cgo-dep-example:
	@printf 'compiler=%s prefix=%s\n' "$$CC" "$$GO_MK_CGO_PREFIX"
