package release

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"

	"goodkind.io/go-makefile/internal/releaseconfig"
)

const (
	ghTokenEnv          = "GH_TOKEN"
	githubTokenEnv      = "GITHUB_TOKEN"
	githubRepositoryEnv = "GITHUB_REPOSITORY"
	githubAPIURLEnv     = "GITHUB_API_URL"
	githubUploadURLEnv  = "GITHUB_UPLOAD_URL"
	githubHTTPTimeout   = 2 * time.Minute
)

var (
	errMissingGitHubToken      = errors.New("release: GH_TOKEN or GITHUB_TOKEN is not set")
	errInvalidGitHubRepository = errors.New("release: GITHUB_REPOSITORY must be set to owner/repo")
)

type githubReleaseAPI interface {
	CreateRelease(
		ctx context.Context,
		owner string,
		repo string,
		body github.CreateReleaseRequest,
	) (*github.RepositoryRelease, *github.Response, error)
	UploadReleaseAsset(
		ctx context.Context,
		owner string,
		repo string,
		id int64,
		opts *github.UploadOptions,
		file *os.File,
	) (*github.ReleaseAsset, *github.Response, error)
	UpdateRelease(
		ctx context.Context,
		owner string,
		repo string,
		id int64,
		body github.UpdateReleaseRequest,
	) (*github.RepositoryRelease, *github.Response, error)
	DeleteRelease(
		ctx context.Context,
		owner string,
		repo string,
		id int64,
	) (*github.Response, error)
}

func publishGitHubRelease(
	ctx context.Context,
	cfg releaseconfig.Config,
	assets []string,
) error {
	owner, repo, err := parseGitHubRepository(os.Getenv(githubRepositoryEnv))
	if err != nil {
		return err
	}

	token, err := resolveGitHubToken()
	if err != nil {
		return err
	}

	client, err := newGitHubReleaseClient(token)
	if err != nil {
		return err
	}

	return publishGitHubReleaseWithAPI(ctx, client.Repositories, owner, repo, cfg, assets)
}

func publishGitHubReleaseWithAPI(
	ctx context.Context,
	api githubReleaseAPI,
	owner string,
	repo string,
	cfg releaseconfig.Config,
	assets []string,
) error {

	title := releaseTitle(cfg)
	targetCommitish := cfg.TargetSHA
	generateNotes := true
	prerelease := cfg.Prerelease
	draft := len(assets) > 0
	request := github.CreateReleaseRequest{
		TagName:                cfg.Tag,
		TargetCommitish:        &targetCommitish,
		Name:                   &title,
		Body:                   nil,
		Draft:                  &draft,
		Prerelease:             &prerelease,
		MakeLatest:             nil,
		DiscussionCategoryName: nil,
		GenerateReleaseNotes:   &generateNotes,
	}

	slog.Info(
		"release create github release",
		slog.String("owner", owner),
		slog.String("repo", repo),
		slog.String("tag", cfg.Tag),
		slog.Bool("draft", draft),
		slog.Bool("prerelease", prerelease),
		slog.Int("assets", len(assets)),
	)
	created, _, err := api.CreateRelease(ctx, owner, repo, request)
	if err != nil {
		slog.Error(
			"release create github release failed",
			slog.String("owner", owner),
			slog.String("repo", repo),
			slog.String("tag", cfg.Tag),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: create GitHub release %s: %w", cfg.Tag, err)
	}

	releaseID := created.GetID()
	for _, assetPath := range assets {
		if err := uploadGitHubReleaseAsset(
			ctx,
			api,
			owner,
			repo,
			releaseID,
			assetPath,
		); err != nil {
			cleanupDraftRelease(ctx, api, owner, repo, releaseID)

			return err
		}
	}

	if draft {
		return finalizeDraftRelease(ctx, api, owner, repo, releaseID, cfg.Tag)
	}

	return nil
}

func finalizeDraftRelease(
	ctx context.Context,
	api githubReleaseAPI,
	owner string,
	repo string,
	releaseID int64,
	tag string,
) error {
	publishDraft := false
	updateRequest := github.UpdateReleaseRequest{
		TagName:                nil,
		TargetCommitish:        nil,
		Name:                   nil,
		Body:                   nil,
		Draft:                  &publishDraft,
		Prerelease:             nil,
		MakeLatest:             nil,
		DiscussionCategoryName: nil,
	}

	slog.Info(
		"release publish draft github release",
		slog.String("owner", owner),
		slog.String("repo", repo),
		slog.String("tag", tag),
		slog.Int64("release_id", releaseID),
	)
	if _, _, err := api.UpdateRelease(ctx, owner, repo, releaseID, updateRequest); err != nil {
		slog.Error(
			"release publish draft github release failed",
			slog.String("owner", owner),
			slog.String("repo", repo),
			slog.String("tag", tag),
			slog.Int64("release_id", releaseID),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: publish draft GitHub release %s: %w", tag, err)
	}

	return nil
}

func cleanupDraftRelease(
	ctx context.Context,
	api githubReleaseAPI,
	owner string,
	repo string,
	releaseID int64,
) {
	if _, err := api.DeleteRelease(ctx, owner, repo, releaseID); err != nil {
		slog.Warn(
			"release delete orphaned draft failed",
			slog.String("owner", owner),
			slog.String("repo", repo),
			slog.Int64("release_id", releaseID),
			slog.Any("error", err),
		)
	}
}

func uploadGitHubReleaseAsset(
	ctx context.Context,
	api githubReleaseAPI,
	owner string,
	repo string,
	releaseID int64,
	assetPath string,
) error {
	file, err := os.Open(assetPath)
	if err != nil {
		slog.Error(
			"release open asset for upload failed",
			slog.String("path", assetPath),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: open asset %s: %w", assetPath, err)
	}

	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			slog.Warn(
				"release close uploaded asset failed",
				slog.String("path", assetPath),
				slog.Any("error", closeErr),
			)
		}
	}()

	assetName := filepath.Base(assetPath)
	slog.Info(
		"release upload github asset",
		slog.String("asset", assetName),
		slog.Int64("release_id", releaseID),
	)
	options := &github.UploadOptions{
		Name:      assetName,
		Label:     "",
		MediaType: "",
	}
	if _, _, err := api.UploadReleaseAsset(ctx, owner, repo, releaseID, options, file); err != nil {
		slog.Error(
			"release upload github asset failed",
			slog.String("asset", assetName),
			slog.Int64("release_id", releaseID),
			slog.Any("error", err),
		)

		return fmt.Errorf("release: upload GitHub release asset %s: %w", assetName, err)
	}

	return nil
}

func newGitHubReleaseClient(token string) (*github.Client, error) {
	options := []github.ClientOptionsFunc{
		github.WithAuthToken(token),
		github.WithTimeout(githubHTTPTimeout),
	}

	var baseURLPtr *string
	if rawBase := strings.TrimSpace(os.Getenv(githubAPIURLEnv)); rawBase != "" {
		normalized := ensureTrailingSlash(rawBase)
		baseURLPtr = &normalized
	}

	var uploadURLPtr *string
	if rawUpload := strings.TrimSpace(os.Getenv(githubUploadURLEnv)); rawUpload != "" {
		normalized := ensureTrailingSlash(rawUpload)
		uploadURLPtr = &normalized
	}

	if baseURLPtr != nil || uploadURLPtr != nil {
		options = append(options, github.WithURLs(baseURLPtr, uploadURLPtr))
	}

	client, err := github.NewClient(options...)
	if err != nil {
		slog.Error("release create github client failed", slog.Any("error", err))

		return nil, fmt.Errorf("release: create GitHub client: %w", err)
	}

	return client, nil
}

func parseGitHubRepository(raw string) (string, string, error) {
	owner, repo, ok := strings.Cut(strings.TrimSpace(raw), "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		slog.Error(
			"parse github repository",
			slog.String("repository", raw),
			slog.Any("err", errInvalidGitHubRepository),
		)

		return "", "", fmt.Errorf("%w (got %q)", errInvalidGitHubRepository, raw)
	}

	return owner, repo, nil
}

func resolveGitHubToken() (string, error) {
	if token := strings.TrimSpace(os.Getenv(ghTokenEnv)); token != "" {
		return token, nil
	}

	if token := strings.TrimSpace(os.Getenv(githubTokenEnv)); token != "" {
		return token, nil
	}

	return "", errMissingGitHubToken
}

func ensureTrailingSlash(raw string) string {
	if strings.HasSuffix(raw, "/") {
		return raw
	}

	return raw + "/"
}
