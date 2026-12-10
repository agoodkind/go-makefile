package gomakecmd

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
		string(componentStaticcheck),
		"",
		os.Getenv(lint.StaticcheckScopePatternEnv),
	)
	if err != nil {
		return err
	}

	return writeFindingsFile(findingsPath, scoped)
}
