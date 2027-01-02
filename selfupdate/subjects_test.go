package selfupdate_test

import (
	"strings"
	"testing"

	in_toto "github.com/in-toto/attestation/go/v1"
	sigverify "github.com/sigstore/sigstore-go/pkg/verify"

	"goodkind.io/go-makefile/selfupdate"
)

func TestModuleAttestationMatchesEachArchiveByNameAndDigest(t *testing.T) {
	t.Parallel()

	const (
		workflow = "https://github.com/agoodkind/go-makefile/.github/workflows/_package_module_quill.yml@refs/heads/main"
		repo     = "agoodkind/tack"
		linux    = "terraform-provider-tack_linux_amd64.tar.gz"
		darwin   = "terraform-provider-tack_darwin_arm64.tar.gz"
	)
	linuxDigest := strings.Repeat("ab", 32)
	darwinDigest := strings.Repeat("cd", 32)
	result := &sigverify.VerificationResult{
		Statement: &in_toto.Statement{
			PredicateType: testBuildProvenancePredicateType,
			Subject: []*in_toto.ResourceDescriptor{
				{Name: linux, Digest: map[string]string{"sha256": linuxDigest}},
				{Name: darwin, Digest: map[string]string{"sha256": darwinDigest}},
			},
		},
		Signature: &sigverify.SignatureVerificationResult{
			Certificate: buildProvenanceSummary(workflow, repo),
		},
	}
	pattern := selfupdate.SignerWorkflowPatternForTest(selfupdate.Config{})
	verify := func(name, digest string) error {
		return selfupdate.ValidateBuildProvenanceForTest(result, repo, name, digest, pattern)
	}

	if err := verify(linux, linuxDigest); err != nil {
		t.Fatalf("verify Linux archive: %v", err)
	}
	if err := verify(darwin, darwinDigest); err != nil {
		t.Fatalf("verify macOS archive: %v", err)
	}
	if err := verify(linux, darwinDigest); err == nil {
		t.Fatal("verification accepted the macOS digest for the Linux archive")
	}
}
