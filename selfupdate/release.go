package selfupdate

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	checksumsAssetName     = "checksums.txt"
	maxReleaseMetadataSize = 16 << 20
	releaseFeedIDMarker    = ":Repository/"
	releaseTagPathMarker   = "/releases/tag/"
	releaseTimestampLength = len("200601021504")
)

var (
	errEmptyReleaseFeed             = errors.New("no non-draft releases found")
	errMalformedReleaseFeedEntry    = errors.New("release feed entry")
	errNoStableRelease              = errors.New("no stable release found")
	errRequiredReleaseAssetsMissing = errors.New("lacks required assets")
	errNoMatchingReleaseAssets      = errors.New("no release assets matched")
	errReleaseAssetNotFound         = errors.New("not found")
	errReleaseTagRequired           = errors.New("release tag is required")
)

type release struct {
	HTMLURL string
	TagName string
	Assets  []releaseAsset
}

type releaseAsset struct {
	Name               string
	BrowserDownloadURL string
}

type releaseFeed struct {
	Entries []releaseFeedEntry `xml:"entry"`
}

type releaseFeedEntry struct {
	ID      string    `xml:"id"`
	Updated time.Time `xml:"updated"`
}

func fetchLatestRelease(ctx context.Context, options Options) (release, error) {
	resolveTag := fetchLatestStableTag
	if options.Config.allowPrerelease() {
		resolveTag = fetchNewestFeedTag
	}

	tag, err := resolveTag(ctx, options)
	if err != nil {
		return release{}, err
	}

	return fetchReleaseByTag(ctx, options, tag)
}

func fetchNewestFeedTag(ctx context.Context, options Options) (string, error) {
	log := options.Log
	repo := options.Config.Repo
	feedURL := releaseWebBaseURL(options.Config) + "/" + repo + "/releases.atom"
	body, err := fetchReleaseMetadata(ctx, options, feedURL)
	if err != nil {
		log.WarnContext(ctx, "update release feed query failed", "repo", repo, "err", err)

		return "", fmt.Errorf("query release feed: %w", err)
	}

	var feed releaseFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		log.WarnContext(ctx, "update release feed decode failed", "repo", repo, "err", err)

		return "", fmt.Errorf("decode release feed: %w", err)
	}

	if len(feed.Entries) == 0 {
		noReleaseErr := fmt.Errorf("%w for %s", errEmptyReleaseFeed, repo)
		log.WarnContext(ctx, "update release feed had no entry", "repo", repo, "err", noReleaseErr)

		return "", noReleaseErr
	}

	newest := feed.Entries[0]
	for _, entry := range feed.Entries {
		if entry.Updated.IsZero() {
			return "", fmt.Errorf(
				"%w %q is missing its update time",
				errMalformedReleaseFeedEntry,
				entry.ID,
			)
		}

		if entry.Updated.After(newest.Updated) {
			newest = entry
		}
	}

	_, entryPath, found := strings.Cut(newest.ID, releaseFeedIDMarker)
	if !found {
		return "", fmt.Errorf(
			"%w id %q has no repository path",
			errMalformedReleaseFeedEntry,
			newest.ID,
		)
	}

	_, tag, found := strings.Cut(entryPath, "/")
	if !found || tag == "" {
		return "", fmt.Errorf("%w id %q has no tag", errMalformedReleaseFeedEntry, newest.ID)
	}

	return tag, nil
}

// GitHub redirects releases/latest to the release list when the repository
// does not have a stable release.
func fetchLatestStableTag(ctx context.Context, options Options) (string, error) {
	log := options.Log
	repo := options.Config.Repo
	latestURL := releaseWebBaseURL(options.Config) + "/" + repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		log.WarnContext(ctx, "update latest release request build failed", "repo", repo, "err", err)

		return "", fmt.Errorf("build latest release request: %w", err)
	}

	client := *options.Client
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := client.Do(req)
	if err != nil {
		log.WarnContext(ctx, "update latest release request failed", "repo", repo, "err", err)

		return "", fmt.Errorf("query latest release: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()
	location, err := resp.Location()
	if err != nil {
		statusErr := fmt.Errorf(
			"query latest release: %w %d without a redirect",
			errUnexpectedHTTPStatus,
			resp.StatusCode,
		)
		log.WarnContext(
			ctx,
			"update latest release status failed",
			"repo",
			repo,
			"status_code",
			resp.StatusCode,
			"err",
			errors.Join(statusErr, err),
		)

		return "", statusErr
	}

	_, tag, found := strings.Cut(location.Path, releaseTagPathMarker)
	if !found || tag == "" {
		noReleaseErr := fmt.Errorf("%w for %s", errNoStableRelease, repo)
		log.WarnContext(
			ctx,
			"update latest release redirect had no tag",
			"repo",
			repo,
			"location",
			location.String(),
			"err",
			noReleaseErr,
		)

		return "", noReleaseErr
	}

	return tag, nil
}

func fetchReleaseMetadata(ctx context.Context, options Options, requestURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		options.Log.WarnContext(
			ctx,
			"update release metadata request build failed",
			"url",
			requestURL,
			"err",
			err,
		)

		return nil, fmt.Errorf("build request for %s: %w", requestURL, err)
	}

	resp, err := options.Client.Do(req)
	if err != nil {
		options.Log.WarnContext(
			ctx,
			"update release metadata request failed",
			"url",
			requestURL,
			"err",
			err,
		)

		return nil, fmt.Errorf("request %s: %w", requestURL, err)
	}

	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("request %s: %w %d", requestURL, errUnexpectedHTTPStatus, resp.StatusCode)
		options.Log.WarnContext(
			ctx,
			"update release metadata status failed",
			"url",
			requestURL,
			"status_code",
			resp.StatusCode,
			"err",
			err,
		)

		return nil, err
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReleaseMetadataSize))
	if err != nil {
		options.Log.WarnContext(
			ctx,
			"update release metadata read failed",
			"url",
			requestURL,
			"err",
			err,
		)

		return nil, fmt.Errorf("read %s: %w", requestURL, err)
	}

	return body, nil
}

// VerifyReleaseAssets verifies archive assets for a release tag.
//
// It verifies the archive checksums and GitHub attestations, and requires an
// archive for the configured binary.
//
//	options.ExpectedCommit = buildCommit
//	if err := VerifyReleaseAssets(ctx, options, tag); err != nil {
//	    return fmt.Errorf("verify release %s: %w", tag, err)
//	}
//	// Effect: every verified archive matches provenance for buildCommit.
func VerifyReleaseAssets(ctx context.Context, options Options, tag string) error {
	return verifyReleaseAssets(ctx, options, tag, verifyGitHubAttestations)
}

func verifyReleaseAssets(
	ctx context.Context,
	options Options,
	tag string,
	verifyAttestation releaseAttestationVerifier,
) error {
	resolvedOptions := resolveOptions(options)
	if err := validateReleaseVerificationInput(resolvedOptions.Config, tag); err != nil {
		return err
	}

	latest, err := fetchReleaseByTag(ctx, resolvedOptions, tag)
	if err != nil {
		return err
	}

	if missing := missingRequiredAssets(latest.Assets, resolvedOptions.RequiredAssets); len(
		missing,
	) > 0 {
		return fmt.Errorf(
			"release %s %w: %s",
			tag,
			errRequiredReleaseAssetsMissing,
			strings.Join(missing, ", "),
		)
	}

	if !releaseHasNamedBinaryAssets(latest.Assets, resolvedOptions.Config.Binary) {
		return fmt.Errorf(
			"%w %s_*.tar.gz or %s_*.zip in %s",
			errNoMatchingReleaseAssets,
			resolvedOptions.Config.Binary,
			resolvedOptions.Config.Binary,
			tag,
		)
	}

	assets := releaseVerificationAssets(latest.Assets)
	if err := os.MkdirAll(resolvedOptions.CacheDir, 0o700); err != nil {
		resolvedOptions.Log.WarnContext(
			ctx,
			"release verification cache dir create failed",
			"path",
			resolvedOptions.CacheDir,
			"err",
			err,
		)

		return fmt.Errorf("create release verification cache dir: %w", err)
	}

	for _, asset := range assets {
		archivePath := filepath.Join(resolvedOptions.CacheDir, filepath.Base(asset.Name))
		if err := downloadReleaseAsset(ctx, resolvedOptions, asset, archivePath); err != nil {
			return err
		}

		if err := updateVerifyChecksum(
			ctx,
			resolvedOptions,
			latest,
			asset,
			archivePath,
		); err != nil {
			return err
		}

		if err := verifyAttestation(ctx, resolvedOptions, latest, asset, archivePath); err != nil {
			return err
		}

		logVerifiedReleaseAsset(ctx, resolvedOptions, latest, asset)
	}

	return nil
}

func logVerifiedReleaseAsset(
	ctx context.Context,
	options Options,
	latest release,
	asset releaseAsset,
) {
	options.Log.InfoContext(
		ctx,
		"release asset verified",
		"asset",
		asset.Name,
		"tag",
		latest.TagName,
	)
}

func validateReleaseVerificationInput(cfg Config, tag string) error {
	if strings.TrimSpace(cfg.Repo) == "" {
		return errUpdateRepoRequired
	}

	if strings.TrimSpace(cfg.Binary) == "" {
		return errUpdateBinaryRequired
	}

	if strings.TrimSpace(tag) == "" {
		return errReleaseTagRequired
	}

	return nil
}

func checksumsAssetNameFor(options Options) string {
	if trimmed := strings.TrimSpace(options.ChecksumsAsset); trimmed != "" {
		return trimmed
	}

	return checksumsAssetName
}

func isReleaseArchiveAsset(name string) bool {
	return strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".zip")
}

func fetchReleaseByTag(ctx context.Context, options Options, tag string) (release, error) {
	cfg := options.Config
	checksumsName := checksumsAssetNameFor(options)
	checksumsURL := releaseAssetURL(cfg, tag, checksumsName)
	body, err := fetchReleaseMetadata(ctx, options, checksumsURL)
	if err != nil {
		options.Log.WarnContext(
			ctx,
			"update tagged release query failed",
			"repo",
			cfg.Repo,
			"tag",
			tag,
			"err",
			err,
		)

		return release{}, fmt.Errorf("query tagged release: %w", err)
	}

	assets := []releaseAsset{{Name: checksumsName, BrowserDownloadURL: checksumsURL}}

	for line := range strings.SplitSeq(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) != checksumFieldCount {
			continue
		}

		name := checksumEntryName(fields[1])
		assets = append(
			assets,
			releaseAsset{
				Name:               name,
				BrowserDownloadURL: releaseAssetURL(cfg, tag, name),
			},
		)
	}

	return release{
		HTMLURL: releaseWebBaseURL(cfg) + "/" + cfg.Repo + releaseTagPathMarker + url.PathEscape(
			tag,
		),
		TagName: tag,
		Assets:  assets,
	}, nil
}

func releaseVerificationAssets(assets []releaseAsset) []releaseAsset {
	matches := []releaseAsset{}

	for _, asset := range assets {
		if !isReleaseArchiveAsset(asset.Name) && filepath.Ext(asset.Name) != ".dmg" {
			continue
		}

		matches = append(matches, asset)
	}

	return matches
}

func missingRequiredAssets(assets []releaseAsset, required []string) []string {
	missing := []string{}

	present := make(map[string]bool, len(assets))
	for _, asset := range assets {
		present[asset.Name] = true
	}

	for _, name := range required {
		if !present[name] {
			missing = append(missing, name)
		}
	}

	return missing
}

func releaseHasNamedBinaryAssets(assets []releaseAsset, binary string) bool {
	prefix := binary + "_"

	for _, asset := range assets {
		if !strings.HasPrefix(asset.Name, prefix) {
			continue
		}

		if isReleaseArchiveAsset(asset.Name) {
			return true
		}
	}

	return false
}

func selectUpdateAsset(assets []releaseAsset, cfg Config) (releaseAsset, error) {
	return platformAsset(assets, cfg, runtime.GOOS, runtime.GOARCH)
}

func platformAsset(assets []releaseAsset, cfg Config, platform, arch string) (releaseAsset, error) {
	if platform == darwinOS && cfg.DarwinImage != "" {
		image := cfg.DarwinImage + "_darwin_" + arch + ".dmg"
		for _, asset := range assets {
			if asset.Name == image {
				if asset.BrowserDownloadURL == "" {
					return releaseAsset{}, fmt.Errorf(
						"download URL for %s %w",
						image,
						errReleaseAssetNotFound,
					)
				}

				return asset, nil
			}
		}
	}

	name := fmt.Sprintf("%s_%s_%s.tar.gz", cfg.Binary, platform, arch)

	for _, asset := range assets {
		if asset.Name == name && asset.BrowserDownloadURL != "" {
			return asset, nil
		}
	}

	err := fmt.Errorf("release asset %q %w", name, errReleaseAssetNotFound)
	slog.Warn("update release archive unavailable", "asset", name, "err", err)

	return releaseAsset{}, err
}

func findAsset(assets []releaseAsset, name string) (releaseAsset, bool) {
	for _, asset := range assets {
		if asset.Name == name && asset.BrowserDownloadURL != "" {
			return asset, true
		}
	}

	return releaseAsset{Name: "", BrowserDownloadURL: ""}, false
}

func releaseWebBaseURL(cfg Config) string {
	override := ""
	if cfg.WebBaseURLEnv != "" {
		override = strings.TrimSpace(os.Getenv(cfg.WebBaseURLEnv))
	}

	if override != "" {
		return strings.TrimRight(override, "/")
	}

	if cfg.WebBaseURL != "" {
		return strings.TrimRight(cfg.WebBaseURL, "/")
	}

	return defaultGitHubWebBaseURL
}

func releaseIsNewer(currentVersion string, latestTag string) bool {
	if latestTag == "" || latestTag == currentVersion {
		return false
	}

	if semver.IsValid(currentVersion) && semver.IsValid(latestTag) {
		return semver.Compare(latestTag, currentVersion) > 0
	}

	currentTimestamp := versionTimestampPrefix(currentVersion)
	latestTimestamp := versionTimestampPrefix(latestTag)
	if currentTimestamp != "" && latestTimestamp != "" {
		return latestTimestamp > currentTimestamp
	}

	if latestTimestamp != "" && (currentVersion == "dev" || currentVersion == "unknown") {
		return true
	}

	return true
}

func versionTimestampPrefix(value string) string {
	if len(value) < releaseTimestampLength {
		return ""
	}

	prefix := value[:releaseTimestampLength]
	for _, char := range prefix {
		if char < '0' || char > '9' {
			return ""
		}
	}

	return prefix
}
