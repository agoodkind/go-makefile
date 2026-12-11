// Package releaseverify checks the assets in a published release.
package releaseverify

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"

	"goodkind.io/go-makefile/selfupdate"
)

type releaseVerifier func(context.Context, selfupdate.Options, string) error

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
//
//	status := Run(
//		context.Background(),
//		nil,
//		io.Discard,
//		io.Discard,
//		selfupdate.VerifyReleaseAssets,
//	)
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
	options.Config.AuthToken = os.Getenv("GITHUB_TOKEN")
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
