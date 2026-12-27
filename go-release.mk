# go-release.mk: opt-in release target. The whole pipeline (cross-compile with
# CGO disabled, anchore/quill sign + notarize for darwin, tar.gz with sha256
# checksums, GitHub release and its tag) lives in the go-mk binary `release`
# command, so there is no shell script. This module wires the target and exports
# the inputs the command reads.
#
# Inputs (from go-build.mk and the project Makefile):
#   BINARY, CMD, VPKG, GKLOG_VPKG   build identity and version stamping
#   BUNDLE_ID                       macOS signing identifier (default io.goodkind.$(BINARY))
#   GO_BUILD_CUSTOM_LDFLAGS         project linker flags captured before go-build.mk stamps
#   RELEASE_LDFLAGS                 additional linker flags appended for release builds
#   LIBRARY                         set to 1 for a tag-only library release (no binaries or archives)
#   RELEASE_BINS                    full name:cmd[:opts] set to release (default BINARY:CMD; must
#                                   include BINARY). opts is a comma-separated key=value list:
#                                   cgo=1, builder=make, and platforms=<os>/<arch>, the latter
#                                   repeatable.
#   RELEASE_PLATFORMS               os/arch list for this run. Each release job sets
#                                   it to one platform. Empty builds every
#                                   GO_MK_PLATFORMS target.
#   RELEASE_PRERELEASE             set to true to publish a GitHub prerelease
#   RELEASE_ENTITLEMENTS            optional entitlements XML for darwin signing
#   REQUIRE_DARWIN_CODESIGN         fail darwin release builds when signing
#                                   material is absent
#   RELEASE_TAG_FORMAT              tag format: timestamp (default) or semver
#   RELEASE_SEMVER_INITIAL          first semver tag when no v* tags exist (default v0.1.0)
#   RELEASE_ARCHIVE_FORMAT          archive container: tar.gz (default) or zip
#   RELEASE_ARCHIVE_INCLUDE_VERSION include stripped version in archive filenames
#   RELEASE_BINARY_INCLUDE_VERSION  append _v<version> to archived binary names
#   RELEASE_CHECKSUMS_FILE          checksums filename (default checksums.txt; supports {binary} and {version})
#   RELEASE_REQUIRE_GPG_SIGN        fail publish when GPG_PRIVATE_KEY is unset
#   RELEASE_REGISTRY_URL            optional JSON:API v1 artifact registry base URL
#   RELEASE_REGISTRY_ORG_ID         organization ID for registry publication
#   RELEASE_REGISTRY_PACKAGE_NAME   package name registered in the organization
#   RELEASE_REGISTRY_PACKAGE_DESCRIPTION optional description for newly created package entries
#   RELEASE_REGISTRY_PROTOCOLS      protocol versions registered with each version
#   RELEASE_REGISTRY_SOURCE         publisher name recorded on each implementation (default GITHUB_REPOSITORY)
#   RELEASE_REGISTRY_SOURCE_URL     publisher URL recorded on each implementation (default repository URL)
#   RELEASE_REGISTRY_TRUST_SIGNATURE optional trust signature string on each implementation
#   RELEASE_DOWNLOAD_BASE_URL       override base URL for published download assets
#   DIST_DIR                        output directory (default dist)
#   GO_MK_CGO_OPTIONAL              import paths the cgo-stub check allows to
#                                   build with cgo disabled
#
# Credentials are read by quill from QUILL_SIGN_P12, QUILL_SIGN_PASSWORD,
# QUILL_NOTARY_KEY, QUILL_NOTARY_KEY_ID, QUILL_NOTARY_ISSUER. Signing is skipped
# when QUILL_SIGN_P12 is empty, so snapshot builds need no credentials.
# Detached GPG signing reads GPG_PRIVATE_KEY (and optional GPG_PASSPHRASE), and
# registry publication reads RELEASE_REGISTRY_TOKEN.

.PHONY: release release-tag release-compile release-package release-publish

BUNDLE_ID                           ?= $(if $(strip $(BINARY)),io.goodkind.$(BINARY),)
GO_BUILD_CUSTOM_LDFLAGS             ?=
RELEASE_LDFLAGS                     ?=
LIBRARY                             ?=
RELEASE_PLATFORMS                   ?=
RELEASE_BINS                        ?=
RELEASE_ENTITLEMENTS                ?=
REQUIRE_DARWIN_CODESIGN             ?=
RELEASE_TAG_FORMAT                  ?=
RELEASE_SEMVER_INITIAL              ?=
RELEASE_ARCHIVE_FORMAT              ?=
RELEASE_ARCHIVE_INCLUDE_VERSION     ?=
RELEASE_BINARY_INCLUDE_VERSION      ?=
RELEASE_CHECKSUMS_FILE              ?=
RELEASE_REQUIRE_GPG_SIGN            ?=
RELEASE_REGISTRY_URL                ?=
RELEASE_REGISTRY_ORG_ID             ?=
RELEASE_REGISTRY_PACKAGE_NAME       ?=
RELEASE_REGISTRY_PACKAGE_DESCRIPTION ?=
RELEASE_REGISTRY_PROTOCOLS          ?=
RELEASE_REGISTRY_SOURCE             ?=
RELEASE_REGISTRY_SOURCE_URL         ?=
RELEASE_REGISTRY_TRUST_SIGNATURE    ?=
RELEASE_DOWNLOAD_BASE_URL           ?=

# Make 3.81 can define an unset variable on export and block later project defaults.
__release_inputs := BINARY CMD VPKG GKLOG_VPKG DIST_DIR RELEASE_PRERELEASE GO_MK_CGO_OPTIONAL
ifeq ($(MAKE_VERSION),3.81)
__release_inputs := $(filter $(__release_inputs),$(.VARIABLES))
endif
export LIBRARY $(__release_inputs)
export BUNDLE_ID
export GO_BUILD_CUSTOM_LDFLAGS
export RELEASE_LDFLAGS
export RELEASE_BINS
export RELEASE_PLATFORMS
export RELEASE_ENTITLEMENTS
export REQUIRE_DARWIN_CODESIGN
export RELEASE_TAG_FORMAT
export RELEASE_SEMVER_INITIAL
export RELEASE_ARCHIVE_FORMAT
export RELEASE_ARCHIVE_INCLUDE_VERSION
export RELEASE_BINARY_INCLUDE_VERSION
export RELEASE_CHECKSUMS_FILE
export RELEASE_REQUIRE_GPG_SIGN
export RELEASE_REGISTRY_URL
export RELEASE_REGISTRY_ORG_ID
export RELEASE_REGISTRY_PACKAGE_NAME
export RELEASE_REGISTRY_PACKAGE_DESCRIPTION
export RELEASE_REGISTRY_PROTOCOLS
export RELEASE_REGISTRY_SOURCE
export RELEASE_REGISTRY_SOURCE_URL
export RELEASE_REGISTRY_TRUST_SIGNATURE
export RELEASE_DOWNLOAD_BASE_URL

ifndef __go_mk_bundled
release: | go-mk-bin
	@"$(__GO_MK_ENGINE)" release

release-tag release-compile release-package release-publish: | go-mk-bin
	@"$(__GO_MK_ENGINE)" $@

.PHONY: go-mk-release-assets
go-mk-release-assets: | go-mk-bin
	@"$(__GO_MK_ENGINE)" release-assets

endif

# GO_MK_PREREQS (see go.mk): codegen and go.work routing. Only the stages that
# compile the module (compile, the transitional fused build stage, or the
# single-runner all-in-one pipeline with no stage) need generated parsers/proto
# and go.work. The tag, publish, and package stages never compile, and a consumer
# whose generate hook needs platform-specific tools (macOS xcrun/lipo/swiftc)
# must be able to tag, package, and publish from the Ubuntu runners. Empty
# default is a no-op.
ifneq ($(strip $(GO_MK_PREREQS)),)
ifneq ($(strip $(LIBRARY)),1)
release-compile: | $(GO_MK_PREREQS)
ifeq ($(filter tag publish package,$(RELEASE_STAGE)),)
release: | $(GO_MK_PREREQS)
endif
endif
endif
