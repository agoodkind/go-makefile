package gomakecmd

// runBuildGate is the single build chokepoint used by make fallback builds and
// the go-mk build/install engine paths.
func runBuildGate() int {
	return runBuildGateWith(validCIBuildProof(), writeStdout)
}

// runBuildGateWith runs build-check unless a signed GitHub Actions OIDC token
// proves the separate reusable-workflow gate job is responsible for it.
func runBuildGateWith(
	proofValid bool,
	stdout func(string),
) int {
	if proofValid {
		stdout(
			"build-gate: GitHub Actions OIDC proof verified; inline gates are covered by the CI gate job\n",
		)

		return 0
	}

	return runBuildCheck()
}
