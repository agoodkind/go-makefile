package selfupdate_test

import (
	"errors"
	"strings"
	"testing"

	in_toto "github.com/in-toto/attestation/go/v1"
	fulciocert "github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	sigverify "github.com/sigstore/sigstore-go/pkg/verify"

	"goodkind.io/go-makefile/selfupdate"
)

const (
	testActionsOIDCIssuer            = "https://token.actions.githubusercontent.com"
	testBuildProvenancePredicateType = "https://slsa.dev/provenance/v1"
	testHostedRunnerEnvironment      = "github-hosted"
	testPackageWorkflowURI           = "https://github.com/agoodkind/go-makefile/.github/workflows/_package.yml@refs/heads/main"
	testReleaseBuildWorkflowURI      = "https://github.com/agoodkind/go-makefile/.github/workflows/_release_build.yml@refs/heads/main"
)

func buildProvenanceSummary(signerWorkflowURI string, repo string) *fulciocert.Summary {
	return &fulciocert.Summary{
		SubjectAlternativeName: signerWorkflowURI,
		Extensions: fulciocert.Extensions{
			Issuer:              testActionsOIDCIssuer,
			BuildSignerURI:      signerWorkflowURI,
			RunnerEnvironment:   testHostedRunnerEnvironment,
			SourceRepositoryURI: selfupdate.RepositoryURIForTest(repo),
		},
	}
}

// The default pattern accepts both the old and the renamed packaging
// workflow. A binary built before a workflow rename must accept releases
// signed by the renamed workflow.
func TestValidateBuildProvenanceCertificateAcceptsAnyGoMakefileWorkflowOnMain(t *testing.T) {
	pattern := selfupdate.SignerWorkflowPatternForTest(selfupdate.Config{})

	for _, signerWorkflowURI := range []string{testPackageWorkflowURI, testReleaseBuildWorkflowURI} {
		summary := buildProvenanceSummary(signerWorkflowURI, "agoodkind/agent-gate")
		if err := selfupdate.ValidateBuildProvenanceCertificateForTest(
			summary,
			"agoodkind/agent-gate",
			pattern,
		); err != nil {
			t.Fatalf("validateBuildProvenanceCertificate(%s) error: %v", signerWorkflowURI, err)
		}
	}
}

func TestValidateBuildProvenanceCertificateExactOverride(t *testing.T) {
	pattern := selfupdate.SignerWorkflowPatternForTest(selfupdate.Config{
		SignerWorkflowURI: testPackageWorkflowURI,
	})
	if err := selfupdate.ValidateBuildProvenanceCertificateForTest(
		buildProvenanceSummary(testPackageWorkflowURI, "agoodkind/agent-gate"),
		"agoodkind/agent-gate",
		pattern,
	); err != nil {
		t.Fatalf("validateBuildProvenanceCertificate() error: %v", err)
	}

	err := selfupdate.ValidateBuildProvenanceCertificateForTest(
		buildProvenanceSummary(testReleaseBuildWorkflowURI, "agoodkind/agent-gate"),
		"agoodkind/agent-gate",
		pattern,
	)
	if err == nil || !strings.Contains(err.Error(), "SAN") {
		t.Fatalf(
			"validateBuildProvenanceCertificate() error = %v, want SAN mismatch for another workflow",
			err,
		)
	}
}

func TestValidateBuildProvenanceCertificateRejectsMismatches(t *testing.T) {
	testCases := []struct {
		name    string
		summary *fulciocert.Summary
		repo    string
		want    string
	}{
		{
			name: "workflow outside go-makefile",
			summary: buildProvenanceSummary(
				"https://github.com/agoodkind/agent-gate/.github/workflows/_package.yml@refs/heads/main",
				"agoodkind/agent-gate",
			),
			repo: "agoodkind/agent-gate",
			want: "SAN",
		},
		{
			name: "go-makefile workflow on another ref",
			summary: buildProvenanceSummary(
				"https://github.com/agoodkind/go-makefile/.github/workflows/_package.yml@refs/heads/feature",
				"agoodkind/agent-gate",
			),
			repo: "agoodkind/agent-gate",
			want: "SAN",
		},
		{
			name: "build signer differs from SAN",
			summary: &fulciocert.Summary{
				SubjectAlternativeName: testPackageWorkflowURI,
				Extensions: fulciocert.Extensions{
					Issuer:              testActionsOIDCIssuer,
					BuildSignerURI:      testReleaseBuildWorkflowURI,
					RunnerEnvironment:   testHostedRunnerEnvironment,
					SourceRepositoryURI: selfupdate.RepositoryURIForTest("agoodkind/agent-gate"),
				},
			},
			repo: "agoodkind/agent-gate",
			want: "build signer URI",
		},
		{
			name:    "wrong repo",
			summary: buildProvenanceSummary(testPackageWorkflowURI, "agoodkind/go-makefile"),
			repo:    "agoodkind/agent-gate",
			want:    "source repository URI",
		},
		{
			name: "wrong issuer",
			summary: &fulciocert.Summary{
				SubjectAlternativeName: testPackageWorkflowURI,
				Extensions: fulciocert.Extensions{
					Issuer:              "https://issuer.example.invalid",
					BuildSignerURI:      testPackageWorkflowURI,
					RunnerEnvironment:   testHostedRunnerEnvironment,
					SourceRepositoryURI: selfupdate.RepositoryURIForTest("agoodkind/agent-gate"),
				},
			},
			repo: "agoodkind/agent-gate",
			want: "issuer",
		},
	}
	for _, testCase := range testCases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				err := selfupdate.ValidateBuildProvenanceCertificateForTest(
					testCase.summary,
					testCase.repo,
					selfupdate.SignerWorkflowPatternForTest(selfupdate.Config{}),
				)
				if err == nil {
					t.Fatal("validateBuildProvenanceCertificate() error = nil, want mismatch")
				}

				if !strings.Contains(err.Error(), testCase.want) {
					t.Fatalf(
						"validateBuildProvenanceCertificate() error = %v, want substring %q",
						err,
						testCase.want,
					)
				}
			},
		)
	}
}

func TestValidateBuildProvenanceRejectsMissingCertificateSummary(t *testing.T) {
	result := &sigverify.VerificationResult{
		Statement: &in_toto.Statement{
			PredicateType: testBuildProvenancePredicateType,
			Subject: []*in_toto.ResourceDescriptor{
				{
					Name:   "agent-gate_darwin_arm64.tar.gz",
					Digest: map[string]string{"sha256": "deadbeef"},
				},
			},
		},
	}
	err := selfupdate.ValidateBuildProvenanceForTest(
		result,
		"agoodkind/agent-gate",
		"agent-gate_darwin_arm64.tar.gz",
		"deadbeef",
		selfupdate.SignerWorkflowPatternForTest(selfupdate.Config{}),
	)
	if err == nil {
		t.Fatal("validateBuildProvenance() error = nil, want missing certificate summary")
	}

	if !strings.Contains(err.Error(), "certificate summary missing") {
		t.Fatalf("validateBuildProvenance() error = %v", err)
	}
}

func TestValidateReleaseTagBindingWithExpectedCommit(t *testing.T) {
	const (
		tag            = "v0.1.12"
		expectedCommit = "9ebbe32fc58a4596288ab1ffb9ce351271a4fbdb"
		otherCommit    = "0000000000000000000000000000000000000000"
	)
	summary := buildProvenanceSummary(testPackageWorkflowURI, "acme/widget")
	summary.SourceRepositoryRef = "refs/heads/main"
	summary.SourceRepositoryDigest = expectedCommit
	if err := selfupdate.ValidateReleaseTagBindingForTest(
		summary,
		tag,
		expectedCommit,
	); err != nil {
		t.Fatalf("tag binding rejected the expected commit: %v", err)
	}

	err := selfupdate.ValidateReleaseTagBindingForTest(summary, tag, otherCommit)
	if !errors.Is(err, selfupdate.ErrSourceCommitMismatchForTest) {
		t.Fatalf("tag binding returned %v, want source commit mismatch", err)
	}
}
