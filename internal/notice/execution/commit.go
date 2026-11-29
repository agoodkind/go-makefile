package execution

import (
	"log/slog"
	"slices"
	"strings"
)

type appliedChanges struct {
	noticeIDs []string
	paths     []string
}

func (changes *appliedChanges) add(noticeID string, paths ...string) {
	changes.noticeIDs = append(changes.noticeIDs, noticeID)

	for _, path := range paths {
		if !slices.Contains(changes.paths, path) {
			changes.paths = append(changes.paths, path)
		}
	}
}

func (runner *Runner) commitApplied(changes appliedChanges) {
	if len(changes.noticeIDs) == 0 {
		return
	}

	noun := "notice"
	if len(changes.noticeIDs) > 1 {
		noun = "notices"
	}

	message := "Apply go-makefile " + noun + " " + strings.Join(changes.noticeIDs, ", ")
	stage := append([]string{"add", "--"}, changes.paths...)
	if _, err := runner.git("notice stage applied files", stage...); err != nil {
		reportCommitFailure(changes, message, err)

		return
	}

	commit := append([]string{"commit", "--only", "--quiet", "-m", message, "--"}, changes.paths...)
	if _, err := runner.git("notice commit applied files", commit...); err != nil {
		reportCommitFailure(changes, message, err)

		return
	}

	stderr("go-makefile committed " + strings.Join(changes.paths, " and ") + ": " + message + "\n")
}

func reportCommitFailure(changes appliedChanges, message string, err error) {
	slog.Error(
		"notice commit applied files failed",
		slog.Any("paths", changes.paths),
		slog.Any("err", err),
	)
	paths := strings.Join(changes.paths, " ")
	stderr(
		"go-makefile could not commit " + paths + ": " + err.Error() + "\n" +
			"Please commit them: git add -- " + paths + " && git commit --only -m '" + message +
			"' -- " + paths + "\n",
	)
}
