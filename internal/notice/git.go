package notice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
)

var errMissingGitOperation = errors.New("notice history requires a Git operation")

// HistoryGit runs a Git operation in an isolated historical checkout.
//
// A successful checkout initializes the exact submodule revisions
// recorded in that commit.
//
// Stop historical source preparation if checkout or submodule setup fails.
//
//	args := []string{"checkout", "--detach", revision}
//	if err := HistoryGit(ctx, directory, args); err != nil {
//	    return err
//	}
func HistoryGit(ctx context.Context, directory string, args []string) error {
	if len(args) == 0 {
		return errMissingGitOperation
	}

	slog.InfoContext(ctx, "notice history git", slog.String("operation", args[0]))
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = directory
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		wrapped := fmt.Errorf("notice history git %s: %w", args[0], err)
		slog.ErrorContext(ctx, "notice history git failed", slog.Any("err", wrapped))

		return wrapped
	}

	if args[0] == "checkout" {
		return HistoryGit(
			ctx,
			directory,
			[]string{"submodule", "update", "--init", "--recursive", "--checkout"},
		)
	}

	return nil
}
