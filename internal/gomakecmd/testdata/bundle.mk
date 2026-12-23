BINARY := probe
CMD := .
GO_MK_MODULES := go-build.mk go-release.mk

# The test package needs generated code and a compiler hook.
GO_MK_GENERATE := generate
GO_MK_CGO_DEPS := probe
GO_MK_CC := ccache demo-cc

GO_TEST_TARGETS := -v ./...

include bootstrap.mk

generate:
	@cp input.txt generated.go

go-mk-cgo-dep-probe:
	@printf '%s\n' "$$CC" > compiler.txt

# A project target can request the same prerequisites as make test.
local: | $(GO_MK_PREREQS)
	@test -f generated.go
	@test -f compiler.txt
