# go-build.mk: universal build/install/uninstall pipeline.
#
# Project Makefile must set:
#   BINARY := <name>            # e.g., lm-review
#   CMD    := ./cmd/$(BINARY)   # main package
#   VPKG   := <import path>     # e.g., goodkind.io/lm-review/internal/version
#                               #   stamped fields: Commit, Version, Dirty, BuildTime
#
# Optional:
#   GKLOG_VPKG  := goodkind.io/gklog/version    # cross-stamp gklog
#   LIBRARY     := 1                            # opt-out: build/install no-op
#   INSTALL_DIR := <dir>                        # default $XDG_BIN_HOME or ~/.local/bin
#   GO_BUILD_TAGS := tag1,tag2                  # comma-separated build tags
#   CGO_ENABLED                                 # exported by project if needed
#
# Targets exposed: build, deploy, install, uninstall, version-info, clean-dist.
# Override go.mk's `build`/`deploy`/`clean` defaults with the standardized flow.
#
# Strict staticcheck-extra is the default for every consumer that opts into
# this module. Projects can soften via STATICCHECK_EXTRA_FLAGS in their own
# Makefile if needed.
STATICCHECK_EXTRA_FLAGS ?= $(STATICCHECK_EXTRA_CORE_FLAGS) $(STATICCHECK_EXTRA_STRICT_FLAGS)

.PHONY: build deploy install uninstall version-info clean-dist

# Build-output reuse. A build, install, or library-mode gate whose inputs are
# byte-for-byte what the last successful run saw returns without doing the work
# again. Set GO_MK_REUSE_OUTPUTS := 0 to turn it off for one repo, or pass
# GO_MK_REUSE_OUTPUTS=0 on the make command line for one run.
#
# The engine decides, from a content fingerprint of every source file the Go
# toolchain reports, the settings this file exports, the engine binary itself,
# and the digest of each output the recorded run produced. Nothing consults a
# modification time, so a deleted source, a replaced binary, or a newer engine
# all force a real run. Anything the engine cannot read forces one too, and a
# run that failed never records a stamp.
GO_MK_REUSE_OUTPUTS ?= 1
export GO_MK_REUSE_OUTPUTS

# Auto-detect mode. LIBRARY mode skips build/install (lint/test/vet still apply
# from go.mk). The default is binary mode, requiring BINARY+CMD+VPKG.
LIBRARY ?=
export LIBRARY

ifeq ($(strip $(LIBRARY)),1)

ifndef __go_mk_bundled
# Library mode: no binary to produce, but the same build gate still runs.
build: | go-mk-bin
	@"$(__GO_MK_ENGINE)" build-gate
	@echo "library mode: no binary to build"

deploy: install

install:
	@echo "library mode: install is a no-op"

uninstall:
	@echo "library mode: uninstall is a no-op"

version-info:
	@echo "library mode: no version stamping"

clean-dist:
	@:

endif
else

# ---------------------------------------------------------------------------
# Binary mode
# ---------------------------------------------------------------------------

ifeq ($(strip $(BINARY)),)
$(error go-build.mk: BINARY is not set)
endif
ifeq ($(strip $(CMD)),)
$(error go-build.mk: CMD is not set)
endif

DIST_DIR ?= dist
DIST_BIN := $(DIST_DIR)/$(BINARY)

INSTALL_DIR ?= $(or $(XDG_BIN_HOME),$(HOME)/.local/bin)
INSTALL_BIN := $(INSTALL_DIR)/$(BINARY)

# Extra binaries beyond the primary BINARY, declared as space-separated
# name:cmd pairs (an optional third field name:cmd:dir overrides INSTALL_DIR for
# that binary). Empty means the single BINARY:CMD, so single-binary repos
# declare nothing. The go-mk install/build/uninstall commands read this.
INSTALL_BINS ?=

# The full set of binaries a release ships, declared as space-separated
# name:cmd pairs. Empty defaults to the single BINARY:CMD. When set it replaces
# that default and MUST include the primary BINARY (the release fails loudly
# otherwise); the primary binary's name titles the GitHub release.
#
# An entry may carry a third field, a comma-separated key=value list, to differ
# from the release-wide build settings. cgo=1 builds that binary alone with
# CGO_ENABLED=1, and platforms=<os>/<arch> restricts it to the listed targets
# and may repeat. That pair is what lets one release ship a pure-Go binary and
# a cgo variant of the same command, for example:
#   RELEASE_BINS := app:./cmd/app app-full:./cmd/app:cgo=1,platforms=linux/amd64
#
# builder=make builds that binary with a Make target in place of a Go package, for
# a program in another language. The release signs, archives, and publishes it like
# the others. The target writes one executable to GO_MK_RELEASE_OUTPUT. It receives
# the platform in GO_MK_TARGET_GOOS and GO_MK_TARGET_GOARCH, the release tag in
# GO_MK_RELEASE_VERSION, and the cross compiler in CC and CXX when there is one:
#   RELEASE_BINS := app:./cmd/app app-helper:build-helper:builder=make
RELEASE_BINS ?=

# Version metadata derived from git. Single canonical scheme across all repos.
GIT_COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
GIT_VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GIT_DIRTY   := $(shell git diff --quiet 2>/dev/null && echo false || echo true)
BUILD_TIME  := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

# Stamped LDFLAGS. VPKG is optional; when set, the project's version package
# must define matching exported string vars (Commit, Version, Dirty, BuildTime).
# When unset, no canonical stamping happens. If GKLOG_VPKG is set, cross-stamp
# gklog as well.
#
# Projects with non-standard version field naming (e.g. unexported, or different
# names) can pre-populate GO_BUILD_LDFLAGS in their Makefile BEFORE -include
# $(GO_MK); the ?= here preserves their value, and the conditional += blocks
# below still extend it for VPKG/GKLOG_VPKG when set.
GO_BUILD_LDFLAGS ?=
GO_BUILD_CUSTOM_LDFLAGS := $(GO_BUILD_LDFLAGS)
ifneq ($(strip $(VPKG)),)
GO_BUILD_LDFLAGS += \
	-X $(VPKG).Commit=$(GIT_COMMIT) \
	-X $(VPKG).Version=$(GIT_VERSION) \
	-X $(VPKG).Dirty=$(GIT_DIRTY) \
	-X $(VPKG).BuildTime=$(BUILD_TIME)
endif

ifneq ($(strip $(GKLOG_VPKG)),)
GO_BUILD_LDFLAGS += \
	-X $(GKLOG_VPKG).Version=$(GIT_VERSION) \
	-X $(GKLOG_VPKG).Commit=$(GIT_COMMIT) \
	-X $(GKLOG_VPKG).Dirty=$(GIT_DIRTY) \
	-X $(GKLOG_VPKG).BuildTime=$(BUILD_TIME) \
	-X $(GKLOG_VPKG).BinHash=
endif

GO_BUILD_TAGS          ?=
GO_BUILD_TAGS_FLAG     := $(if $(strip $(GO_BUILD_TAGS)),-tags '$(GO_BUILD_TAGS)',)
GO_BUILD_LDFLAGS_FLAG  := $(if $(strip $(GO_BUILD_LDFLAGS)),-ldflags '$(GO_BUILD_LDFLAGS)',)
GO_BUILD_EXTRA_FLAGS   ?=

# Override go.mk's GO_BUILD_FLAGS so its `build` target picks up our ldflags
# even when called via the legacy path. The standardized `build` below uses
# the same vars.
GO_BUILD_FLAGS := $(GO_BUILD_TAGS_FLAG) $(GO_BUILD_LDFLAGS_FLAG) $(GO_BUILD_EXTRA_FLAGS)

# Codesign: macOS-only, opt-in. Project sets BUNDLE_ID; identity is
# auto-detected from the keychain or pinned via CERT_ID in config.mk.
# CODESIGN_TIMESTAMP defaults to `none` for local dev (no Apple timestamp
# server round-trip); release flow overrides to `timestamp` for notarize.
# Linux/Windows skip the macro entirely via the uname guard.
BUNDLE_ID          ?= io.goodkind.$(BINARY)
ifdef __go_mk_bundled
CODESIGN_IDENTITY  ?= $(or $(CERT_ID),$(shell "$(__GO_MK_ENGINE)" make identity))
else
CODESIGN_IDENTITY  ?= $(or $(CERT_ID),$(shell if [ "$$(uname)" = "Darwin" ]; then security find-identity -v -p codesigning 2>/dev/null | awk '/Developer ID Application/ { print $$2; exit }'; fi))
endif
CODESIGN_TIMESTAMP ?= none
CODESIGN_ENTITLEMENTS ?=
GO_MK_INSTALL_PRE_CMD ?=
GO_MK_INSTALL_POST_CMD ?=
# Inputs the go-mk install/build/uninstall commands read from the environment.
# go-mk assembles the build argv from the GO_BUILD_* values, stamps nothing
# itself (the ldflags are computed above), signs on macOS from the CODESIGN_*
# values, and installs each declared binary.
export BINARY
export CMD
export VPKG
export GKLOG_VPKG
export DIST_DIR
export INSTALL_DIR
export INSTALL_BINS
export RELEASE_BINS
export GO_BUILD_TAGS
export GO_BUILD_CUSTOM_LDFLAGS
export GO_BUILD_LDFLAGS
export GO_BUILD_EXTRA_FLAGS
export BUNDLE_ID
export CODESIGN_IDENTITY
export CODESIGN_TIMESTAMP
export CODESIGN_ENTITLEMENTS
export GO_MK_INSTALL_PRE_CMD
export GO_MK_INSTALL_POST_CMD

ifndef __go_mk_bundled
# build and install run the go-mk build gate before compiling. Local builds run
# vet, lint, and govulncheck inline; GitHub Actions skips that inline gate only
# after OIDC proof because the reusable CI workflow has a separate gate job.
# install builds every declared binary before placing it. Signing runs inside
# the engine on macOS only.
build: | go-mk-bin
	@"$(__GO_MK_ENGINE)" build

deploy: install

install: | go-mk-bin
	@"$(__GO_MK_ENGINE)" install

uninstall: | go-mk-bin
	@"$(__GO_MK_ENGINE)" uninstall

version-info:
	@echo "binary:      $(BINARY)"
	@echo "cmd:         $(CMD)"
	@echo "vpkg:        $(VPKG)"
	@echo "gklog_vpkg:  $(GKLOG_VPKG)"
	@echo "commit:      $(GIT_COMMIT)"
	@echo "version:     $(GIT_VERSION)"
	@echo "dirty:       $(GIT_DIRTY)"
	@echo "build_time:  $(BUILD_TIME)"
	@echo "tags:        $(GO_BUILD_TAGS)"
	@echo "cgo_enabled: $(CGO_ENABLED)"
	@echo "codesign_entitlements: $(CODESIGN_ENTITLEMENTS)"
	@echo "install_dir: $(INSTALL_DIR)"

clean-dist:
	@rm -rf -- "$(DIST_DIR)"
	@echo "cleaned: $(DIST_DIR)"

endif
endif

# GO_MK_PREREQS (see go.mk): codegen and go.work routing. Attach to this
# module's compile targets so a consumer that opts into go-build.mk also
# generates its parsers/proto and materializes go.work before build and install.
# Empty default is a no-op.
ifneq ($(strip $(GO_MK_PREREQS)),)
build install: | $(GO_MK_PREREQS)
endif
