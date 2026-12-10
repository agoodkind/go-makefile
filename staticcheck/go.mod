module goodkind.io/go-makefile/staticcheck

go 1.27.3

toolchain go1.27.5

require golang.org/x/tools v0.53.0

require (
	github.com/fzipp/gocyclo v0.6.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
)

tool github.com/fzipp/gocyclo/cmd/gocyclo
