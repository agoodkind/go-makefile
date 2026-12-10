package selfupdate

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"

	in_toto "github.com/in-toto/attestation/go/v1"
	sigbundle "github.com/sigstore/sigstore-go/pkg/bundle"
	fulciocert "github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	sigroot "github.com/sigstore/sigstore-go/pkg/root"
	sigverify "github.com/sigstore/sigstore-go/pkg/verify"
)

const (
	githubActionsOIDCIssuer            = "https://token.actions.githubusercontent.com"
	githubBuildProvenancePredicateType = "https://slsa.dev/provenance/v1"
	githubHostedRunnerEnvironment      = "github-hosted"
	// goMakefileWorkflowPattern accepts any go-makefile workflow file on
	// main. A deployed binary keeps verifying releases after go-makefile
	// renames its packaging workflow.
	goMakefileWorkflowPattern = `^https://github\.com/agoodkind/go-makefile/\.github/workflows/` +
		`[A-Za-z0-9_.-]+\.ya?ml@refs/heads/main$`
	provenanceBundleSuffix = ".sigstore.json"
	maxProvenanceBundle    = 16 << 20
	minShortCommitLength   = 7
	tagRefPrefix           = "refs/tags/"
)

var (
	errProvenancePredicate          = errors.New("build provenance predicate type")
	errProvenanceSubject            = errors.New("build provenance did not include")
	errProvenanceSAN                = errors.New("build provenance SAN")
	errProvenanceIssuer             = errors.New("build provenance issuer")
	errProvenanceBuildSigner        = errors.New("build signer URI")
	errProvenanceRunner             = errors.New("runner environment")
	errProvenanceRepository         = errors.New("source repository URI")
	errProvenanceCommit             = errors.New("source commit")
	errSourceCommitMismatch         = errors.New("source commit mismatch")
	errProvenanceRef                = errors.New("source ref")
	errMissingProvenanceStatement   = errors.New("build provenance statement missing")
	errMissingProvenanceCertificate = errors.New("build provenance certificate summary missing")
)

var goMakefileWorkflow = regexp.MustCompile(goMakefileWorkflowPattern)

func verifyGitHubAttestations(
	ctx context.Context,
	options Options,
	latest release,
	asset releaseAsset,
	archivePath string,
) error {
	digestHex, err := sha256File(archivePath)
	if err != nil {
		return err
	}

	digestBytes, err := hex.DecodeString(digestHex)
	if err != nil {
		return fmt.Errorf("decode artifact digest: %w", err)
	}

	bundleJSON, err := downloadProvenanceBundle(ctx, options, latest, asset, archivePath)
	if err != nil {
		options.Log.WarnContext(
			ctx,
			"update build provenance bundle download failed",
			"asset",
			asset.Name,
			"tag",
			latest.TagName,
			"err",
			err,
		)

		return err
	}

	if err := verifyBuildProvenanceBundle(
		bundleJSON,
		options,
		latest.TagName,
		asset.Name,
		digestHex,
		digestBytes,
	); err != nil {
		options.Log.WarnContext(
			ctx,
			"update build provenance verification failed",
			"asset",
			asset.Name,
			"repo",
			options.Config.Repo,
			"err",
			err,
		)

		return err
	}

	return nil
}

func downloadProvenanceBundle(
	ctx context.Context,
	options Options,
	latest release,
	asset releaseAsset,
	archivePath string,
) (json.RawMessage, error) {
	bundleName := asset.Name + provenanceBundleSuffix
	bundlePath := archivePath + provenanceBundleSuffix
	bundleURL := releaseAssetURL(options.Config, latest.TagName, bundleName)
	if err := updateDownloadFile(
		ctx,
		options.Client,
		bundleURL,
		bundlePath,
		maxProvenanceBundle,
	); err != nil {
		options.Log.WarnContext(
			ctx,
			"update build provenance bundle request failed",
			"asset",
			bundleName,
			"err",
			err,
		)

		return nil, fmt.Errorf("download build provenance bundle %s: %w", bundleName, err)
	}

	bundleJSON, err := os.ReadFile(bundlePath)
	if err != nil {
		options.Log.WarnContext(
			ctx,
			"update build provenance bundle read failed",
			"asset",
			bundleName,
			"err",
			err,
		)

		return nil, fmt.Errorf("read build provenance bundle %s: %w", bundleName, err)
	}

	return bundleJSON, nil
}

func verifyBuildProvenanceBundle(
	bundleJSON json.RawMessage,
	options Options,
	tag string,
	assetName string,
	digestHex string,
	digestBytes []byte,
) error {
	repo := options.Config.Repo
	sourceRepositoryURI := githubRepositoryURI(repo)
	signerWorkflowPattern := options.Config.signerWorkflowPattern()
	sanMatcher, err := sigverify.NewSANMatcher("", signerWorkflowPattern.String())
	if err != nil {
		return fmt.Errorf("build provenance SAN matcher: %w", err)
	}

	issuerMatcher, err := sigverify.NewIssuerMatcher(githubActionsOIDCIssuer, "")
	if err != nil {
		return fmt.Errorf("build provenance issuer matcher: %w", err)
	}

	// Fulcio extensions support only exact values, so
	// validateBuildProvenanceCertificate checks BuildSignerURI against the
	// verified SAN after verification.
	identity, err := sigverify.NewCertificateIdentity(
		sanMatcher,
		issuerMatcher,
		fulciocert.Extensions{
			RunnerEnvironment:   githubHostedRunnerEnvironment,
			SourceRepositoryURI: sourceRepositoryURI,
		},
	)
	if err != nil {
		return fmt.Errorf("build provenance certificate identity: %w", err)
	}

	verifier, err := newBuildProvenanceVerifier()
	if err != nil {
		return err
	}

	policy := sigverify.NewPolicy(
		sigverify.WithArtifactDigest("sha256", digestBytes),
		sigverify.WithCertificateIdentity(identity),
	)
	result, err := verifyBundle(bundleJSON, verifier, policy)
	if err == nil {
		err = validateBuildProvenance(result, repo, assetName, digestHex, signerWorkflowPattern)
	}

	if err == nil {
		err = validateReleaseTagBinding(result.Signature.Certificate, tag, options.ExpectedCommit)
	}

	if err != nil {
		options.Log.Warn(
			"update build provenance bundle rejected",
			"asset",
			assetName,
			"tag",
			tag,
			"err",
			err,
		)

		return fmt.Errorf("build provenance verification failed: %w", err)
	}

	return nil
}

func newBuildProvenanceVerifier() (*sigverify.Verifier, error) {
	trustedRoot, err := sigroot.FetchTrustedRoot()
	if err != nil {
		slog.Warn("update sigstore trusted root fetch failed", "err", err)

		return nil, fmt.Errorf("fetch sigstore trusted root: %w", err)
	}

	verifier, err := sigverify.NewVerifier(
		trustedRoot,
		sigverify.WithIntegratedTimestamps(1),
		sigverify.WithTransparencyLog(1),
	)
	if err != nil {
		slog.Warn("update sigstore verifier create failed", "err", err)

		return nil, fmt.Errorf("create sigstore verifier: %w", err)
	}

	return verifier, nil
}

func verifyBundle(
	bundleJSON json.RawMessage,
	verifier *sigverify.Verifier,
	policy sigverify.PolicyBuilder,
) (*sigverify.VerificationResult, error) {
	var attestationBundle sigbundle.Bundle
	if err := json.Unmarshal(bundleJSON, &attestationBundle); err != nil {
		slog.Warn("update attestation bundle decode failed", "err", err)

		return nil, fmt.Errorf("decode attestation bundle: %w", err)
	}

	result, err := verifier.Verify(&attestationBundle, policy)
	if err != nil {
		slog.Warn("update attestation bundle verify failed", "err", err)

		return nil, fmt.Errorf("verify attestation bundle: %w", err)
	}

	return result, nil
}

func validateBuildProvenance(
	result *sigverify.VerificationResult,
	repo string,
	assetName string,
	digestHex string,
	signerWorkflowPattern *regexp.Regexp,
) error {
	if result.Statement == nil {
		return errMissingProvenanceStatement
	}

	if result.Statement.GetPredicateType() != githubBuildProvenancePredicateType {
		err := fmt.Errorf(
			"%w %q did not match %q",
			errProvenancePredicate,
			result.Statement.GetPredicateType(),
			githubBuildProvenancePredicateType,
		)
		slog.Warn("update provenance predicate rejected", "err", err)

		return err
	}

	if !statementHasSHA256SubjectDigest(result.Statement.GetSubject(), assetName, digestHex) {
		err := fmt.Errorf("%w %s with digest %s", errProvenanceSubject, assetName, digestHex)
		slog.Warn("update provenance subject rejected", "err", err)

		return err
	}

	if result.Signature == nil || result.Signature.Certificate == nil {
		return errMissingProvenanceCertificate
	}

	return validateBuildProvenanceCertificate(
		result.Signature.Certificate,
		repo,
		signerWorkflowPattern,
	)
}

func validateBuildProvenanceCertificate(
	summary *fulciocert.Summary,
	repo string,
	signerWorkflowPattern *regexp.Regexp,
) error {
	if !signerWorkflowPattern.MatchString(summary.SubjectAlternativeName) {
		err := fmt.Errorf(
			"%w %q did not match %q",
			errProvenanceSAN,
			summary.SubjectAlternativeName,
			signerWorkflowPattern.String(),
		)
		slog.Warn("update provenance certificate SAN rejected", "err", err)

		return err
	}

	if summary.Issuer != githubActionsOIDCIssuer {
		err := fmt.Errorf(
			"%w %q did not match %q",
			errProvenanceIssuer,
			summary.Issuer,
			githubActionsOIDCIssuer,
		)
		slog.Warn("update provenance certificate issuer rejected", "err", err)

		return err
	}

	if summary.BuildSignerURI != summary.SubjectAlternativeName {
		err := fmt.Errorf(
			"%w %q did not match SAN %q",
			errProvenanceBuildSigner,
			summary.BuildSignerURI,
			summary.SubjectAlternativeName,
		)
		slog.Warn("update provenance build signer rejected", "err", err)

		return err
	}

	if summary.RunnerEnvironment != githubHostedRunnerEnvironment {
		err := fmt.Errorf(
			"%w %q did not match %q",
			errProvenanceRunner,
			summary.RunnerEnvironment,
			githubHostedRunnerEnvironment,
		)
		slog.Warn("update provenance runner environment rejected", "err", err)

		return err
	}

	sourceRepositoryURI := githubRepositoryURI(repo)
	if summary.SourceRepositoryURI != sourceRepositoryURI {
		err := fmt.Errorf(
			"%w %q did not match %q",
			errProvenanceRepository,
			summary.SourceRepositoryURI,
			sourceRepositoryURI,
		)
		slog.Warn("update provenance source repository rejected", "err", err)

		return err
	}

	return nil
}

// A pinned commit must match the certificate's full source digest.
// Without a pin, rolling tags use their short commit and other tags use their
// source reference.
func validateReleaseTagBinding(
	summary *fulciocert.Summary,
	tag string,
	expectedCommit string,
) error {
	if pinnedCommit := strings.TrimSpace(expectedCommit); pinnedCommit != "" {
		if summary.SourceRepositoryDigest != pinnedCommit {
			err := fmt.Errorf(
				"%w: %s did not match expected %s",
				errSourceCommitMismatch,
				summary.SourceRepositoryDigest,
				pinnedCommit,
			)
			slog.Error(
				"update build provenance commit mismatch",
				slog.String("got", summary.SourceRepositoryDigest),
				slog.String("want", pinnedCommit),
				slog.Any("err", err),
			)

			return err
		}

		return nil
	}

	if shortCommit, found := tagShortCommit(tag); found {
		if !strings.HasPrefix(summary.SourceRepositoryDigest, shortCommit) {
			return fmt.Errorf(
				"%w %s does not start with tag short commit %s",
				errProvenanceCommit,
				summary.SourceRepositoryDigest,
				shortCommit,
			)
		}

		return nil
	}

	wantRef := tagRefPrefix + tag
	if summary.SourceRepositoryRef != wantRef {
		return fmt.Errorf(
			"%w %q did not match %q",
			errProvenanceRef,
			summary.SourceRepositoryRef,
			wantRef,
		)
	}

	return nil
}

func tagShortCommit(tag string) (string, bool) {
	_, after, ok := strings.CutLast(tag, "-")
	if !ok {
		return "", false
	}

	suffix := after
	if len(suffix) < minShortCommitLength {
		return "", false
	}

	for _, character := range suffix {
		isDigit := character >= '0' && character <= '9'
		isLowerHexLetter := character >= 'a' && character <= 'f'
		if !isDigit && !isLowerHexLetter {
			return "", false
		}
	}

	return suffix, true
}

func githubRepositoryURI(repo string) string {
	return "https://github.com/" + repo
}

func statementHasSHA256SubjectDigest(
	subjects []*in_toto.ResourceDescriptor,
	name string,
	digestHex string,
) bool {
	for _, subject := range subjects {
		if subject.GetName() != name {
			continue
		}

		if subject.GetDigest()["sha256"] == digestHex {
			return true
		}
	}

	return false
}
