package releaseconfig

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

const semverPartCount = 3

var (
	errInvalidSemverInitial = errors.New("release: invalid RELEASE_SEMVER_INITIAL")
	errSemverNotValid       = errors.New("not valid semver")
	errSemverNotStable      = errors.New("prerelease or build metadata")
	errSemverParts          = errors.New("expected major.minor.patch")
	errSemverComponent      = errors.New("invalid numeric component")
)

func nextSemverTag(
	gitOutput func(...string) (string, error),
	initialRaw string,
) (string, error) {
	initial := strings.TrimSpace(initialRaw)
	if initial == "" {
		initial = defaultSemverInitial
	}

	if _, err := parseStableSemver(initial); err != nil {
		slog.Error(
			"release invalid initial semver",
			slog.String("initial", initial),
			slog.Any("error", err),
		)

		return "", fmt.Errorf("%w %q: %w", errInvalidSemverInitial, initial, err)
	}

	rawTags, err := gitOutput("tag", "--list", "v*")
	if err != nil {
		slog.Error("release list semver tags failed", slog.Any("error", err))

		return "", fmt.Errorf("release: list semver tags: %w", err)
	}

	latest := ""

	for line := range strings.SplitSeq(rawTags, "\n") {
		candidate := strings.TrimSpace(line)
		if _, parseErr := parseStableSemver(candidate); parseErr != nil {
			continue
		}

		if latest == "" || semver.Compare(candidate, latest) > 0 {
			latest = candidate
		}
	}

	if latest == "" {
		return initial, nil
	}

	parts, err := parseStableSemver(latest)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("v%d.%d.%d", parts[0], parts[1], parts[2]+1), nil
}

func parseStableSemver(tag string) ([semverPartCount]int, error) {
	var zero [semverPartCount]int
	if !semver.IsValid(tag) {
		return zero, errSemverNotValid
	}

	if semver.Prerelease(tag) != "" || semver.Build(tag) != "" {
		return zero, errSemverNotStable
	}

	trimmed := strings.TrimPrefix(tag, "v")
	fields := strings.Split(trimmed, ".")
	if len(fields) != semverPartCount {
		return zero, errSemverParts
	}

	var parsed [semverPartCount]int

	for index, field := range fields {
		number, err := strconv.Atoi(field)
		if err != nil || number < 0 {
			return zero, errSemverComponent
		}

		parsed[index] = number
	}

	return parsed, nil
}
