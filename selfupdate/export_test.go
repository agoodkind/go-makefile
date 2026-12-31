package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

var RunUpdateCommandWithApply = runUpdateCommand

const (
	ChecksumsAssetNameForTest      = checksumsAssetName
	DefaultMaxDownloadBytesForTest = defaultMaxDownloadBytes
	DownloadAttemptsForTest        = downloadAttempts
)

var (
	AssertFileBytesForTest = assertFileBytes

	DownloadFileForTest       = downloadFile
	DownloadRetryDelayForTest = &downloadRetryDelay
)

var (
	RepositoryURIForTest                      = githubRepositoryURI
	SignerWorkflowPatternForTest              = Config.signerWorkflowPattern
	ValidateBuildProvenanceCertificateForTest = validateBuildProvenanceCertificate
	ValidateBuildProvenanceForTest            = validateBuildProvenance
	ValidateCandidateForTest                  = validateCandidate
)

const DefaultHTTPTimeoutForTest = defaultHTTPTimeout

type (
	ReleaseForTest      = release
	ReleaseAssetForTest = releaseAsset
)

var (
	AllowPrereleaseForTest                    = Config.allowPrerelease
	SelectUpdateAssetForTest                  = platformAsset
	ResolveOptionsForTest                     = resolveOptions
	ReleaseIsNewerForTest                     = releaseIsNewer
	VerifyReleaseAssetsWithAttestationForTest = verifyReleaseAssets
)

func testSHA256Hex(content []byte) string {
	sum := sha256.Sum256(content)

	return hex.EncodeToString(sum[:])
}

func assertFileBytes(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", path, err)
	}

	if string(actual) != string(expected) {
		t.Fatalf("ReadFile(%q) = %q, want %q", path, actual, expected)
	}
}

type StagedCandidateForTest = stagedCandidate

var (
	ApplyAllWithOperationsForTest                = applyAll
	InstallReleaseBinariesWithAttestationForTest = installReleaseBinaries
	InstallCandidateForTest                      = installCandidate
	CommitCandidatesForTest                      = installCandidates
	CommitCandidatesWithForTest                  = installCandidatesWith
	SHA256HexForTest                             = testSHA256Hex
)

func ApplyWithAttestationForTest(
	ctx context.Context,
	options Options,
	verifyAttestation releaseAttestationVerifier,
) (ApplyResult, error) {
	results, err := applyAll(ctx, []Options{options}, verifyAttestation, installCandidates)

	return firstApplyResult(results, err)
}

// ValidateReleaseTagBindingForTest checks the production commit and tag binding.
var ValidateReleaseTagBindingForTest = validateReleaseTagBinding

// ErrSourceCommitMismatchForTest identifies a digest that disagrees with the pin.
var ErrSourceCommitMismatchForTest = errSourceCommitMismatch

func ImageOperationsForTest(
	t *testing.T,
	options Options,
	verify releaseAttestationVerifier,
	run func(context.Context, string, ...string) error,
) (func(Config, string) (string, func(), error), func() error) {
	t.Helper()
	options = resolveOptions(options)
	latest, err := fetchLatestRelease(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}

	files := newReleaseFiles(latest, verify)
	files.run = run
	t.Cleanup(files.cleanup)

	return func(cfg Config, target string) (string, func(), error) {
		asset, err := platformAsset(latest.Assets, cfg, "darwin", "arm64")
		if err != nil {
			return "", nil, err
		}

		source, err := files.prepare(t.Context(), options, asset)
		if err != nil {
			return "", nil, err
		}

		return source.extract(cfg, target)
	}, files.close
}
