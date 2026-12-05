# go-release.mk: opt-in release target. The whole pipeline (cross-compile with
# CGO disabled, anchore/quill sign + notarize for darwin, tar.gz with sha256
# checksums, GitHub release and its tag) lives in the go-mk binary `release`
# command, so there is no shell script. This module wires the target and exports
# the inputs the command reads.
#
# Inputs (from go-build.mk and the project Makefile):
#   BINARY, CMD, VPKG, GKLOG_VPKG   build identity and version stamping
#   RELEASE_BINS                    full name:cmd[:opts] set to release (default BINARY:CMD; must
#                                   include BINARY). opts is a comma-separated key=value list:
#                                   cgo=1 and platforms=<os>/<arch>, the latter repeatable.
#   RELEASE_PLATFORMS               os/arch list for this run. Each release job sets
#                                   it to one platform. Empty builds every
#                                   GO_MK_PLATFORMS target.
#   RELEASE_PRERELEASE             set to true to publish a GitHub prerelease
#   RELEASE_ENTITLEMENTS            optional entitlements XML for darwin signing
#   REQUIRE_DARWIN_CODESIGN         fail darwin release builds when signing
#                                   material is absent
#   DIST_DIR                        output directory (default dist)
#   GO_MK_CGO_OPTIONAL              import paths the cgo-stub check allows to
#                                   build with cgo disabled
#
# Credentials are read by quill from QUILL_SIGN_P12, QUILL_SIGN_PASSWORD,
# QUILL_NOTARY_KEY, QUILL_NOTARY_KEY_ID, QUILL_NOTARY_ISSUER. Signing is skipped
# when QUILL_SIGN_P12 is empty, so snapshot builds need no credentials.

.PHONY: release

RELEASE_PLATFORMS    ?=
RELEASE_BINS         ?=
RELEASE_ENTITLEMENTS ?=
REQUIRE_DARWIN_CODESIGN ?=

export BINARY
export CMD
export VPKG
export GKLOG_VPKG
export DIST_DIR
export RELEASE_PRERELEASE
export RELEASE_BINS
export RELEASE_PLATFORMS
export RELEASE_ENTITLEMENTS
export REQUIRE_DARWIN_CODESIGN
export GO_MK_CGO_OPTIONAL

release: | go-mk-bin
	@"$(__GO_MK_ENGINE)" release

.PHONY: go-mk-release-assets
go-mk-release-assets: | go-mk-bin
	@"$(__GO_MK_ENGINE)" release-assets

# GO_MK_PREREQS (see go.mk): codegen and go.work routing. Only the stages that
# compile the module (compile, the transitional fused build stage, or the
# single-runner all-in-one pipeline with no stage) need generated parsers/proto
# and go.work. The tag, publish, and package stages never compile, and a consumer
# whose generate hook needs platform-specific tools (macOS xcrun/lipo/swiftc)
# must be able to tag, package, and publish from the Ubuntu runners. Empty
# default is a no-op.
ifneq ($(strip $(GO_MK_PREREQS)),)
ifeq ($(filter tag publish package,$(RELEASE_STAGE)),)
release: | $(GO_MK_PREREQS)
endif
endif
