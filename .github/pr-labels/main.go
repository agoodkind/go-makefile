// Command pr-labels checks whether a GitHub pull request has the labels its file changes require.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	baselineLabel = "allow-baseline-changes"
	makefileLabel = "allow-makefile-changes"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("pass the path to the pull request merge checkout")
	}

	for _, key := range []string{"GITHUB_REF", "GITHUB_API_URL", "GITHUB_REPOSITORY", "GH_TOKEN"} {
		if os.Getenv(key) == "" {
			return fmt.Errorf("set %s to run the PR label check", key)
		}
	}

	const prefix = "refs/pull/"
	const suffix = "/merge"
	ref, hasPrefix := strings.CutPrefix(os.Getenv("GITHUB_REF"), prefix)
	ref, hasSuffix := strings.CutSuffix(ref, suffix)
	number, err := strconv.ParseUint(ref, 10, 64)
	if !hasPrefix || !hasSuffix || err != nil || number == 0 {
		return errors.New("run the PR label check on a pull_request merge ref")
	}

	endpoint := fmt.Sprintf("%s/repos/%s/pulls/%d", os.Getenv("GITHUB_API_URL"), os.Getenv("GITHUB_REPOSITORY"), number)
	labels, err := readLabels(ctx, endpoint, os.Getenv("GH_TOKEN"))
	if err != nil {
		return fmt.Errorf("read labels for PR #%d: %w", number, err)
	}

	return checkLabels(ctx, args[0], labels)
}

func readLabels(ctx context.Context, endpoint, token string) (map[string]bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Authorization", "Bearer "+token)
	client := http.Client{Timeout: 20 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}

	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub returned %s", response.Status)
	}

	var pull struct {
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.NewDecoder(response.Body).Decode(&pull); err != nil {
		return nil, fmt.Errorf("decode GitHub response: %w", err)
	}

	if pull.Labels == nil {
		return nil, errors.New("GitHub did not return the PR labels")
	}

	labels := make(map[string]bool, len(pull.Labels))
	for _, label := range pull.Labels {
		labels[label.Name] = true
	}

	return labels, nil
}

func checkLabels(ctx context.Context, directory string, labels map[string]bool) error {
	// GitHub puts the base and PR head in the first and second parents of the merge commit.
	// Disable rename detection so Git lists both the old and new paths.
	command := exec.CommandContext(ctx, "git", "diff", "--name-only", "--no-renames", "-z", "HEAD^1...HEAD^2", "--")
	command.Dir = directory
	diff, err := command.Output()
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) {
			return fmt.Errorf("compare the PR head with its merge base: %w: %s", err, strings.TrimSpace(string(failure.Stderr)))
		}

		return fmt.Errorf("compare the PR head with its merge base: %w", err)
	}

	return missingLabels(strings.Split(string(diff), "\x00"), labels)
}

func missingLabels(paths []string, labels map[string]bool) error {
	var baselines, makefiles []string
	for _, file := range paths {
		name := path.Base(file)
		switch {
		case strings.HasSuffix(name, "-baseline.txt"):
			baselines = append(baselines, strconv.Quote(file))
		case isMakefile(name):
			makefiles = append(makefiles, strconv.Quote(file))
		}
	}

	return errors.Join(missingLabel(baselineLabel, labels, baselines), missingLabel(makefileLabel, labels, makefiles))
}

func isMakefile(name string) bool {
	switch name {
	case "Makefile", "makefile", "GNUmakefile", "Makefile.tmpl":
		return true
	default:
		return strings.HasSuffix(name, ".mk")
	}
}

func missingLabel(label string, labels map[string]bool, paths []string) error {
	if len(paths) == 0 || labels[label] {
		return nil
	}

	return fmt.Errorf("Add the %s label to this PR. Files: %s", label, strings.Join(paths, ", "))
}
