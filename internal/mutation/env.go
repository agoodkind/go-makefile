package mutation

const (
	// InstallEnv selects the mutation runner install specification.
	InstallEnv = "MUTATION_INSTALL"

	// PackagesEnv selects packages for mutation testing.
	PackagesEnv = "MUTATION_PACKAGES"

	// MinimumScoreEnv sets the required mutation score.
	MinimumScoreEnv = "MUTATION_MIN_SCORE"

	// TimeoutCoefficientEnv scales the timeout for each mutation.
	TimeoutCoefficientEnv = "MUTATION_TIMEOUT_COEFFICIENT"

	// FlagsEnv configures additional mutation runner flags.
	FlagsEnv = "MUTATION_FLAGS"

	// ReportEnv selects the mutation report path.
	ReportEnv = "MUTATION_REPORT"

	// SummaryEnv selects the mutation summary path.
	SummaryEnv = "MUTATION_SUMMARY"

	// MinimumScoreDiagnostic reports an invalid required score.
	MinimumScoreDiagnostic = "mutation: MUTATION_MIN_SCORE must be a number from 0 to 100\n"
)
