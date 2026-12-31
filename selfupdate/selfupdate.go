// Package selfupdate discovers, verifies, and installs releases.
package selfupdate

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	darwinOS                = "darwin"
	defaultHTTPTimeout      = 2 * time.Minute
	defaultUpdateInterval   = 24 * time.Hour
	defaultGitHubWebBaseURL = "https://github.com"
	// These two caps bound how much an update may download and unpack, so a
	// hostile or corrupt archive cannot exhaust the disk. Config.MaxBinaryBytes
	// and Config.MaxDownloadBytes override them, because how large a plausible
	// binary is depends on the consumer: a small CLI and a daemon that links an
	// inference runtime differ by an order of magnitude, and a shared number
	// either rejects the large one or stops bounding the small one.
	defaultMaxBinaryBytes   int64 = 512 * 1024 * 1024
	defaultMaxDownloadBytes int64 = 512 * 1024 * 1024
)

var (
	errUpdateRepoRequired       = errors.New("update repo is required")
	errUpdateBinaryRequired     = errors.New("update binary is required")
	errCurrentVersionRequired   = errors.New("current version is required")
	errCurrentCommitRequired    = errors.New("current commit is required")
	errCurrentBuildHashRequired = errors.New("current build hash is required")
)

var (
	timeNow                        = time.Now
	updateWithLock                 = WithLock
	updateFetchLatestRelease       = fetchLatestRelease
	updateDownloadFile             = downloadFile
	updateVerifyChecksum           = verifyChecksum
	updateExtractCandidate         = extractCandidate
	updateValidateCandidate        = validateCandidate
	updateVerifyCandidateSignature = verifyCandidateSignature
)

// Config describes the target repository and current binary identity.
type Config struct {
	Repo              string
	Binary            string
	CurrentVersion    string
	CurrentCommit     string
	CurrentBuildHash  string
	AllowPrerelease   *bool
	Interval          time.Duration
	SignerWorkflowURI string
	// APIBaseURL, APIBaseURLEnv, and AuthToken remain for existing callers.
	// Release discovery and downloads do not read them.
	APIBaseURL    string
	APIBaseURLEnv string
	AuthToken     string
	// WebBaseURL replaces https://github.com for release discovery and asset
	// downloads. The environment variable named by WebBaseURLEnv takes
	// precedence when it is set.
	WebBaseURL    string
	WebBaseURLEnv string
	ValidateArgs  []string
	ValidateMatch string
	// ValidateEnv lists KEY=VALUE entries added to the environment of the
	// candidate validation command.
	ValidateEnv []string
	// MaxDownloadBytes bounds one downloaded release asset and MaxBinaryBytes
	// bounds the binary unpacked from it. Zero or negative means unset and
	// takes the package default. A consumer whose binary is larger than the
	// default must raise MaxBinaryBytes, and usually MaxDownloadBytes with it,
	// or the install fails with a candidate size outside the allowed range.
	MaxDownloadBytes int64
	MaxBinaryBytes   int64
	// CurrentDirty marks a dev or locally-built binary (uncommitted changes at
	// build time). When true, Check reports no update and Apply installs
	// nothing, so a dev build is never auto-replaced by a release.
	CurrentDirty bool
	// DarwinImage selects a disk image by its release name on macOS.
	// Earlier releases list only archives in their checksum file.
	DarwinImage string
	// DarwinMember overrides Binary when the disk image uses a different filename.
	DarwinMember string
}

// Options configures one update check or apply operation.
type Options struct {
	Config      Config
	Client      *http.Client
	InstallPath string
	CacheDir    string
	StatePath   string
	DryRun      bool
	Log         *slog.Logger
	// VerifyReleaseAssets rejects releases missing these assets before any download.
	RequiredAssets []string
	// ChecksumsAsset overrides the default checksums.txt release asset name.
	ChecksumsAsset string
	// ExpectedCommit binds build provenance verification to one commit digest.
	ExpectedCommit string
}

// CheckResult describes the current and latest release view.
type CheckResult struct {
	CurrentVersion   string
	CurrentCommit    string
	CurrentBuildHash string
	LatestTag        string
	LatestURL        string
	AssetName        string
	UpdateAvailable  bool
	// DevBuild is true when the running binary is a dev or locally-built
	// build (see Config.CurrentDirty). UpdateAvailable is forced false so the
	// build is never auto-updated, even when a newer release exists.
	DevBuild bool
}

// ApplyResult describes one attempted apply operation.
type ApplyResult struct {
	CheckResult

	Applied bool
	DryRun  bool
	// LaunchCheckSkipped is true when a dry run staged a candidate without
	// running it. A dry run leaves the install directory untouched, and a
	// candidate that loads libraries from its own directory cannot start
	// outside that directory.
	LaunchCheckSkipped bool
}

// Check reports whether an update is available.
//
// It records the latest allowed release in the updater state.
//
//	result, err := Check(ctx, options)
//	if err != nil {
//	    return err
//	}
//	if result.UpdateAvailable {
//	    fmt.Println(result.LatestTag)
//	}
func Check(ctx context.Context, options Options) (CheckResult, error) {
	resolvedOptions := resolveOptions(options)
	cfg := resolvedOptions.Config
	if err := cfg.validate(); err != nil {
		return CheckResult{}, err
	}

	latest, err := updateFetchLatestRelease(ctx, resolvedOptions)
	if err != nil {
		recordCheckError(resolvedOptions, err)

		return CheckResult{}, err
	}

	asset, err := selectUpdateAsset(latest.Assets, cfg)
	if err != nil {
		recordCheckError(resolvedOptions, err)

		return CheckResult{}, err
	}

	result := CheckResult{
		CurrentVersion:   cfg.CurrentVersion,
		CurrentCommit:    cfg.CurrentCommit,
		CurrentBuildHash: cfg.CurrentBuildHash,
		LatestTag:        latest.TagName,
		LatestURL:        latest.HTMLURL,
		AssetName:        asset.Name,
		UpdateAvailable:  !cfg.CurrentDirty && releaseIsNewer(cfg.CurrentVersion, latest.TagName),
		DevBuild:         cfg.CurrentDirty,
	}
	var state State
	state.LastCheckAt = timeNow()
	state.LatestTag = result.LatestTag
	state.InstalledVersion = result.CurrentVersion
	state.InstalledCommit = result.CurrentCommit
	state.InstalledBuildHash = result.CurrentBuildHash
	state.LastResult = "check"
	state.NextCheckAt = state.LastCheckAt.Add(cfg.interval())
	if previousState, loadErr := LoadState(resolvedOptions.StatePath); loadErr == nil {
		state.AppliedTag = previousState.AppliedTag
	}

	if err := SaveState(resolvedOptions.StatePath, state); err != nil {
		return result, err
	}

	return result, nil
}

// Apply installs the latest allowed release.
//
// It stages and verifies a candidate before replacing the installed binary.
//
//	options.DryRun = true
//	result, err := Apply(ctx, options)
//	if err != nil {
//	    return err
//	}
//	if result.LaunchCheckSkipped {
//	    fmt.Println("candidate verified without launching it")
//	}
func Apply(ctx context.Context, options Options) (ApplyResult, error) {
	results, err := ApplyAll(ctx, []Options{options})

	return firstApplyResult(results, err)
}

func firstApplyResult(results []ApplyResult, err error) (ApplyResult, error) {
	if len(results) == 0 {
		return ApplyResult{}, err
	}

	return results[0], err
}

func resolveOptions(options Options) Options {
	options.Config = options.Config.withDefaults()
	if options.Client == nil {
		options.Client = &http.Client{Timeout: defaultHTTPTimeout}
	}

	if options.CacheDir == "" {
		options.CacheDir = DefaultCacheDir(options.Config.Binary)
	}

	if options.StatePath == "" {
		options.StatePath = DefaultStatePath(options.Config.Binary)
	}

	if options.InstallPath == "" {
		if exe, err := os.Executable(); err == nil {
			options.InstallPath = exe
		}
	}

	if options.Log == nil {
		options.Log = slog.Default()
	}

	return options
}

func saveApplyState(options Options, result ApplyResult, status string, errorMessage string) error {
	var state State
	if previousState, loadErr := LoadState(options.StatePath); loadErr == nil {
		state.AppliedTag = previousState.AppliedTag
	}

	state.LastCheckAt = timeNow()
	state.LatestTag = result.LatestTag
	state.InstalledVersion = result.CurrentVersion
	state.InstalledCommit = result.CurrentCommit
	state.InstalledBuildHash = result.CurrentBuildHash
	state.LastResult = status
	state.LastError = errorMessage
	state.NextCheckAt = state.LastCheckAt.Add(options.Config.interval())
	if result.Applied {
		state.AppliedTag = result.LatestTag
	}

	return SaveState(options.StatePath, state)
}

func recordCheckError(options Options, err error) {
	if err == nil {
		return
	}

	state, loadErr := LoadState(options.StatePath)
	if loadErr != nil {
		var emptyState State
		state = emptyState
	}

	state.LastCheckAt = timeNow()
	state.LastResult = "error"
	state.LastError = err.Error()
	state.NextCheckAt = state.LastCheckAt.Add(options.Config.interval())
	if saveErr := SaveState(options.StatePath, state); saveErr != nil && options.Log != nil {
		options.Log.Warn("save update error state failed", "err", saveErr)
	}
}

func (cfg Config) withDefaults() Config {
	if len(cfg.ValidateArgs) == 0 {
		cfg.ValidateArgs = []string{"version"}
	}

	if cfg.ValidateMatch == "" {
		cfg.ValidateMatch = "version:"
	}

	if cfg.MaxDownloadBytes <= 0 {
		cfg.MaxDownloadBytes = defaultMaxDownloadBytes
	}

	if cfg.MaxBinaryBytes <= 0 {
		cfg.MaxBinaryBytes = defaultMaxBinaryBytes
	}

	return cfg
}

func (cfg Config) validate() error {
	if strings.TrimSpace(cfg.Repo) == "" {
		return errUpdateRepoRequired
	}

	if strings.TrimSpace(cfg.Binary) == "" {
		return errUpdateBinaryRequired
	}

	if strings.TrimSpace(cfg.CurrentVersion) == "" {
		return errCurrentVersionRequired
	}

	if strings.TrimSpace(cfg.CurrentCommit) == "" {
		return errCurrentCommitRequired
	}

	if strings.TrimSpace(cfg.CurrentBuildHash) == "" {
		return errCurrentBuildHashRequired
	}

	return nil
}

func (cfg Config) allowPrerelease() bool {
	if cfg.AllowPrerelease == nil {
		return true
	}

	return *cfg.AllowPrerelease
}

func (cfg Config) interval() time.Duration {
	if cfg.Interval <= 0 {
		return defaultUpdateInterval
	}

	return cfg.Interval
}

// signerWorkflowPattern returns an anchored pattern for the build provenance
// signer. An explicit SignerWorkflowURI matches only that exact URI.
func (cfg Config) signerWorkflowPattern() *regexp.Regexp {
	if cfg.SignerWorkflowURI == "" {
		return goMakefileWorkflow
	}

	return regexp.MustCompile("^" + regexp.QuoteMeta(cfg.SignerWorkflowURI) + "$")
}

func (cfg Config) validateArgs() []string {
	if len(cfg.ValidateArgs) == 0 {
		return []string{"version"}
	}

	return cfg.ValidateArgs
}

func (cfg Config) validateMatch() string {
	if cfg.ValidateMatch == "" {
		return "version:"
	}

	return cfg.ValidateMatch
}

func until(target time.Time) time.Duration {
	return target.Sub(timeNow())
}
