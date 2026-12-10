package main

import (
	"os"

	"goodkind.io/go-makefile/internal/lint"
)

func captureNoticeStaticcheckFindings(rawPath, findingsPath string) error {
	if err := captureStaticcheckFindings(rawPath, findingsPath, captureNotice); err != nil {
		return err
	}

	if err := addOtherPlatformFindings(findingsPath); err != nil {
		return err
	}

	scoped, err := readBaselineFindings(
		findingsPath,
		"staticcheck-extra",
		"",
		os.Getenv(lint.StaticcheckScopePatternEnv),
	)
	if err != nil {
		return err
	}

	return writeFindingsFile(findingsPath, scoped)
}
