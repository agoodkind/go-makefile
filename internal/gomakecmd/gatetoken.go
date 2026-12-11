// Native gate-token resolver for go-mk. The baseline gates compare a
// caller-supplied token against a rotating daily token. This file fetches that
// daily token in process over HTTP and parses the JSON, so no curl or jq is
// needed. The `gate-token` subcommand prints the slugified token for baseline
// maintenance. The same resolver feeds the gate checks, so the printed token
// and the checked token are slugified by one function and always agree.

package gomakecmd

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"goodkind.io/go-makefile/internal/clock"
	"goodkind.io/go-makefile/internal/lint"
)

// featuredFeedURL is the Wikipedia feed endpoint before the UTC date.
const featuredFeedURL = "https://en.wikipedia.org/api/rest_v1/feed/featured/"

// featuredFeedUserAgent identifies this client. Wikimedia rejects the default
// Go user agent with HTTP 403.
const featuredFeedUserAgent = "go-mk/1.0 (https://goodkind.io/go-makefile)"

const featuredFeedTimeout = 10 * time.Second

// gateTokenFeed is the slice of the featured-feed JSON the token reads: the
// canonical title of the day's featured article.
type gateTokenFeed struct {
	TFA struct {
		Titles struct {
			Canonical string `json:"canonical"`
		} `json:"titles"`
	} `json:"tfa"`
}

// gateTokenRaw fetches the day's canonical article title. It returns false
// on request or parse failure.
func gateTokenRaw() (string, bool) {
	day := clock.Now().UTC().Format("2006/01/02")
	slog.Info("gate fetch token", slog.String("day", day))
	ctx := context.Background()
	feedURL := featuredFeedURL + day
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return "", false
	}

	// Wikimedia rejects the default Go user agent with HTTP 403, so identify the
	// client with a contact URL per their API etiquette.
	request.Header.Set("User-Agent", featuredFeedUserAgent)
	client := &http.Client{Timeout: featuredFeedTimeout}
	response, err := client.Do(request)
	if err != nil {
		return "", false
	}

	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", false
	}

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", false
	}

	var feed gateTokenFeed
	if err := json.Unmarshal(body, &feed); err != nil {
		return "", false
	}

	if feed.TFA.Titles.Canonical == "" {
		return "", false
	}

	return feed.TFA.Titles.Canonical, true
}

// dailyTokenSlug returns the cached slug for the current UTC day. On a
// cache miss it fetches the featured title and caches its slug. It returns
// false when it cannot obtain a token.
func dailyTokenSlug() (string, bool) {
	day := clock.Now().UTC().Format("2006-01-02")
	cachePath := filepath.Join(makeDir, "gate-token-"+day)
	if cached, err := os.ReadFile(cachePath); err == nil {
		if slug := strings.TrimSpace(string(cached)); slug != "" {
			return slug, true
		}
	}

	raw, ok := gateTokenRaw()
	if !ok {
		return "", false
	}

	slug := lint.Slugify(raw)
	if slug == "" {
		return "", false
	}

	if err := os.MkdirAll(makeDir, 0o755); err == nil {
		slog.Info("gate write token cache", slog.String("day", day))
		_ = os.WriteFile(cachePath, []byte(slug+"\n"), 0o600)
	}

	return slug, true
}

// gateTokenSlug returns the slugified daily token for baseline maintenance. It
// returns the empty string and false when the token cannot be resolved.
func gateTokenSlug() (string, bool) {
	return dailyTokenSlug()
}

// runGateToken prints the slugified daily token for baseline maintenance. It
// returns 0 on success and 1 when the token cannot be resolved.
func runGateToken() int {
	slug, ok := gateTokenSlug()
	if !ok {
		writeStderr("go-mk gate-token: could not resolve the daily token\n")

		return 1
	}

	writeStdout(slug + "\n")

	return 0
}

// gateTokenExpected resolves the expected token for a baseline gate check. An
// explicit token command overrides the native resolver. The default resolver
// gives gate.TokensMatch the cached daily slug.
func gateTokenExpected(commandOverride string) (string, bool) {
	if commandOverride != "" {
		return runTokenCommand(commandOverride)
	}

	return dailyTokenSlug()
}
