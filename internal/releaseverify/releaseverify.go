// Package releaseverify checks the assets in a published release.
package releaseverify

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"goodkind.io/go-makefile/selfupdate"
)

const (
	// DefaultAttempts is the number of verification tries per binary before failing.
	DefaultAttempts = 5
	// DefaultRetryDelay is the wait duration between failed verification tries.
	DefaultRetryDelay = 30 * time.Second

	githubTokenEnv      = "GITHUB_TOKEN"
	ghTokenEnv          = "GH_TOKEN"
	githubRepositoryEnv = "GITHUB_REPOSITORY"
	githubSHAEnv        = "GITHUB_SHA"
	releaseTagEnv       = "RELEASE_TAG"
	releaseBinariesEnv  = "RELEASE_BINARIES"
	checksumsFileEnv    = "CHECKSUMS_FILE"
)

var (
	errMissingRepo     = errors.New("GITHUB_REPOSITORY is required for release verification")
	errMissingTag      = errors.New("RELEASE_TAG is required for release verification")
	errMissingBinaries = errors.New("RELEASE_BINARIES is required for release verification")
)

type releaseVerifier func(context.Context, selfupdate.Options, string) error
type sleepFunc func(context.Context, time.Duration) error

// VerifyConfig configures multi-binary release verification with retries.
type VerifyConfig struct {
	Repo           string
	Tag            string
	Binaries       []string
	RequiredAssets []string
	ChecksumsAsset string
	ExpectedCommit string
	AuthToken      string
	Attempts       int
	RetryDelay     time.Duration
}

// VerifyConfigFromEnv builds a VerifyConfig from GitHub Actions environment
// variables and required asset names.
//
// It reads repository, tag, binaries, commit SHA, checksums filename, and auth
// token from process environment variables, falling back to defaultChecksums
// when CHECKSUMS_FILE is empty.
//
// Example:
//
//	Input:  requiredAssets=["send-email_linux_amd64.tar.gz"], defaultChecksums="checksums.txt"
//	Output: VerifyConfig{Repo: "agoodkind/send-email", ChecksumsAsset: "checksums.txt", Attempts: 5}
func VerifyConfigFromEnv(requiredAssets []string, defaultChecksums string) VerifyConfig {
	token := strings.TrimSpace(os.Getenv(githubTokenEnv))
	if token == "" {
		token = strings.TrimSpace(os.Getenv(ghTokenEnv))
	}

	checksumsFile := strings.TrimSpace(os.Getenv(checksumsFileEnv))
	if checksumsFile == "" {
		checksumsFile = defaultChecksums
	}

	return VerifyConfig{
		Repo:           strings.TrimSpace(os.Getenv(githubRepositoryEnv)),
		Tag:            strings.TrimSpace(os.Getenv(releaseTagEnv)),
		Binaries:       strings.Fields(os.Getenv(releaseBinariesEnv)),
		RequiredAssets: requiredAssets,
		ChecksumsAsset: checksumsFile,
		ExpectedCommit: strings.TrimSpace(os.Getenv(githubSHAEnv)),
		AuthToken:      token,
		Attempts:       DefaultAttempts,
		RetryDelay:     DefaultRetryDelay,
	}
}

// VerifyBinaries verifies published release assets for every binary in cfg.
//
// It retries each binary up to cfg.Attempts times (defaulting to
// DefaultAttempts) with cfg.RetryDelay between attempts so recently published
// GitHub Release assets propagate before failing.
//
// Example:
//
//	Input:  VerifyConfig{Repo: "agoodkind/send-email", Tag: "20261228-1-abc"}
//	Output: nil error when every archive and attestation passes verification.
func VerifyBinaries(
	ctx context.Context,
	cfg VerifyConfig,
	stdout io.Writer,
	stderr io.Writer,
) error {
	return verifyBinariesWith(
		ctx,
		cfg,
		stdout,
		stderr,
		selfupdate.VerifyReleaseAssets,
		sleepWithContext,
	)
}

type retryRunner struct {
	cfg    VerifyConfig
	stdout io.Writer
	stderr io.Writer
	verify releaseVerifier
	sleep  sleepFunc
}

func sleepWithContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		slog.ErrorContext(ctx, "release verify wait failed", slog.Any("err", ctx.Err()))

		return fmt.Errorf("release verify wait: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

func verifyBinariesWith(
	ctx context.Context,
	cfg VerifyConfig,
	stdout io.Writer,
	stderr io.Writer,
	verify releaseVerifier,
	sleep sleepFunc,
) error {
	runner := retryRunner{
		cfg:    cfg,
		stdout: stdout,
		stderr: stderr,
		verify: verify,
		sleep:  sleep,
	}

	return runner.runAll(ctx)
}

func (r retryRunner) runAll(ctx context.Context) error {
	cfg := r.cfg
	if cfg.Repo == "" {
		slog.ErrorContext(ctx, "release verify missing repository", slog.Any("err", errMissingRepo))

		return errMissingRepo
	}

	if cfg.Tag == "" {
		slog.ErrorContext(ctx, "release verify missing tag", slog.Any("err", errMissingTag))

		return errMissingTag
	}

	if len(cfg.Binaries) == 0 {
		slog.ErrorContext(
			ctx,
			"release verify missing binaries",
			slog.Any("err", errMissingBinaries),
		)

		return errMissingBinaries
	}

	attempts := cfg.Attempts
	if attempts <= 0 {
		attempts = DefaultAttempts
	}

	retryDelay := cfg.RetryDelay
	if retryDelay <= 0 {
		retryDelay = DefaultRetryDelay
	}

	for _, binary := range cfg.Binaries {
		if err := r.runOne(ctx, binary, attempts, retryDelay); err != nil {
			return err
		}
	}

	return nil
}

func (r retryRunner) runOne(
	ctx context.Context,
	binary string,
	attempts int,
	retryDelay time.Duration,
) error {
	cfg := r.cfg

	var lastErr error

	for attempt := 1; attempt <= attempts; attempt++ {
		counter := atomic.Int64{}
		handler := &verifiedAssetCounterHandler{
			delegate: slog.NewTextHandler(r.stderr, nil),
			count:    &counter,
		}

		var options selfupdate.Options

		options.Config.Repo = cfg.Repo
		options.Config.Binary = binary
		options.Config.AuthToken = cfg.AuthToken
		options.Log = slog.New(handler)
		options.RequiredAssets = cfg.RequiredAssets
		options.ChecksumsAsset = cfg.ChecksumsAsset
		options.ExpectedCommit = cfg.ExpectedCommit

		err := r.verify(ctx, options, cfg.Tag)
		if err == nil {
			fmt.Fprintf(
				r.stdout,
				"verified %d assets for %s (%s)\n",
				counter.Load(),
				cfg.Tag,
				binary,
			)

			return nil
		}

		lastErr = err
		slog.WarnContext(
			ctx,
			"release verify attempt failed",
			slog.String("binary", binary),
			slog.Int("attempt", attempt),
			slog.Int("max_attempts", attempts),
			slog.Any("err", err),
		)

		if attempt < attempts {
			if sleepErr := r.sleep(ctx, retryDelay); sleepErr != nil {
				return sleepErr
			}
		}
	}

	slog.ErrorContext(ctx, "release verify failed", "binary", binary, "err", lastErr)

	return fmt.Errorf("verify release %s for %s: %w", cfg.Tag, binary, lastErr)
}

// Main verifies a release specified on the command line.
//
// The command exits with the returned status.
//
//	os.Exit(releaseverify.Main())
func Main() int {
	return Run(
		context.Background(),
		os.Args[1:],
		os.Stdout,
		os.Stderr,
		selfupdate.VerifyReleaseAssets,
	)
}

// Run parses the requested release and reports how many assets it verifies.
//
// It supplies the release inputs to the verification operation.
// A caller can invoke:
//
//	status := Run(ctx, nil, stdout, stderr, selfupdate.VerifyReleaseAssets)
//	fmt.Println(status) // 1. Stderr reports "--repo is required".
func Run(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	verify releaseVerifier,
) int {
	flagSet := flag.NewFlagSet("verify-release", flag.ContinueOnError)
	flagSet.SetOutput(stderr)
	repo := flagSet.String("repo", "", "GitHub repository as OWNER/NAME")
	tag := flagSet.String("tag", "", "release tag to verify")
	binary := flagSet.String("binary", "", "release binary name")
	apiBaseURL := flagSet.String("api-base", "", "GitHub API base URL")
	requiredAssets := flagSet.String(
		"required-assets",
		"",
		"space-separated asset file names required in the release",
	)
	checksumsAsset := flagSet.String(
		"checksums-asset",
		"",
		"release checksums asset filename (defaults to checksums.txt)",
	)

	expectedCommit := flagSet.String(
		"commit",
		"",
		"expected 40-character source commit SHA for build provenance verification",
	)
	if err := flagSet.Parse(args); err != nil {
		return 1
	}

	if *repo == "" {
		fmt.Fprintln(stderr, "--repo is required")

		return 1
	}

	if *tag == "" {
		fmt.Fprintln(stderr, "--tag is required")

		return 1
	}

	if *binary == "" {
		fmt.Fprintln(stderr, "--binary is required")

		return 1
	}

	counter := atomic.Int64{}
	handler := &verifiedAssetCounterHandler{
		delegate: slog.NewTextHandler(stderr, nil),
		count:    &counter,
	}

	var options selfupdate.Options

	options.Config.Repo = *repo
	options.Config.Binary = *binary
	options.Config.APIBaseURL = *apiBaseURL
	options.Config.AuthToken = os.Getenv(githubTokenEnv)
	options.Log = slog.New(handler)
	options.RequiredAssets = strings.Fields(*requiredAssets)
	options.ChecksumsAsset = *checksumsAsset

	options.ExpectedCommit = *expectedCommit
	if err := verify(ctx, options, *tag); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)

		return 1
	}

	fmt.Fprintf(stdout, "verified %d assets for %s\n", counter.Load(), *tag)

	return 0
}

type verifiedAssetCounterHandler struct {
	delegate slog.Handler
	count    *atomic.Int64
}

func (handler *verifiedAssetCounterHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return handler.delegate.Enabled(ctx, level)
}

func (handler *verifiedAssetCounterHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == "release asset verified" {
		handler.count.Add(1)
	}

	if err := handler.delegate.Handle(ctx, record); err != nil {
		slog.WarnContext(ctx, "write release verification log", slog.Any("err", err))

		return fmt.Errorf("log verification event: %w", err)
	}

	return nil
}

func (handler *verifiedAssetCounterHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &verifiedAssetCounterHandler{
		delegate: handler.delegate.WithAttrs(attrs),
		count:    handler.count,
	}
}

func (handler *verifiedAssetCounterHandler) WithGroup(name string) slog.Handler {
	return &verifiedAssetCounterHandler{
		delegate: handler.delegate.WithGroup(name),
		count:    handler.count,
	}
}
