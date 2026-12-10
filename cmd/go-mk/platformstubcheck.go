package main

import (
	"goodkind.io/go-makefile/internal/checkrun"
	"goodkind.io/go-makefile/internal/report"
)

// platformStubPlatforms returns the module's declared release platforms.
func platformStubPlatforms() []string {
	return declaredPlatforms()
}

// platformListEnv sets CGO_ENABLED, GOOS, and GOARCH for a package listing.
func platformListEnv(base []string, goos, goarch string) []string {
	env := setEnvVar(base, "CGO_ENABLED", "1")
	env = setEnvVar(env, "GOOS", goos)
	env = setEnvVar(env, "GOARCH", goarch)

	return env
}

// runPlatformStubCheckStep checks the configured release platforms.
func runPlatformStubCheckStep() (report.StepResult, int) {
	return checkrun.PlatformStub(platformStubPlatforms(), platformListEnv)
}
