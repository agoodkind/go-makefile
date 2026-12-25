BINARY := probe
CMD := .
VPKG := main
GO_MK_MODULES := go-build.mk go-release.mk
GO_BUILD_LDFLAGS += -X main.Fingerprint=project
GO_MK_PROVISION := ok
GO_MK_BOOTSTRAP_FETCHED := 1
include .make/go.mk
RELEASE_LDFLAGS := -X main.Flavor=release -X main.Version=stale
