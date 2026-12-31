package gomakecmd

import (
	"os"

	"goodkind.io/go-makefile/internal/cioutput"
	"goodkind.io/go-makefile/internal/lint"
	"goodkind.io/go-makefile/internal/release"
)

const (
	releaseWorkingDirectoryEnv = "RELEASE_WORKING_DIRECTORY"
	darwinRunnerEnv            = "DARWIN_RUNNER"
)

func runReleaseMatrix() int {
	matrix, err := release.Matrix(
		os.Getenv(releasePlatformsEnv),
		os.Getenv(releaseWorkingDirectoryEnv),
		os.Getenv(darwinRunnerEnv),
	)
	if err != nil {
		return statusFromError(err)
	}

	return statusFromError(cioutput.Write(os.Getenv(lint.GitHubOutputEnv), "matrix="+matrix+"\n"))
}
