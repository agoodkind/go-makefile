package lint

const (
	// CommandEnv identifies the Go package to build.
	CommandEnv = "CMD"

	// GitHubOutputEnv gives the path for GitHub Actions step outputs.
	GitHubOutputEnv = "GITHUB_OUTPUT"

	// GitHubActionsEnv indicates a run in GitHub Actions.
	GitHubActionsEnv = "GITHUB_ACTIONS"

	// GitHubRunIDEnv identifies the GitHub Actions workflow run.
	GitHubRunIDEnv = "GITHUB_RUN_ID"

	// EngineBinaryEnv selects the go-mk executable.
	EngineBinaryEnv = "GO_MK_BIN"

	// LogModeEnv selects the go-mk log mode.
	LogModeEnv = "GO_MK_LOG"

	// GoMaxProcsEnv sets Go's concurrency limit.
	GoMaxProcsEnv = "GOMAXPROCS"

	// GoFlagsEnv configures flags inherited by Go commands.
	GoFlagsEnv = "GOFLAGS"

	// GoOSEnv selects the Go target operating system.
	GoOSEnv = "GOOS"

	// GoArchEnv selects the Go target architecture.
	GoArchEnv = "GOARCH"

	// GoBinEnv selects the directory for Go-installed tools.
	GoBinEnv = "GOBIN"

	// CGOEnabledEnv controls whether a Go command enables cgo.
	CGOEnabledEnv = "CGO_ENABLED"

	// CompilerOverrideEnv selects a consumer's C compiler.
	CompilerOverrideEnv = "GO_MK_CC"

	// GolangciCacheEnv selects the golangci-lint cache.
	GolangciCacheEnv = "GOLANGCI_LINT_CACHE"

	// ConsumerRootEnv selects the consumer source root.
	ConsumerRootEnv = "_GO_MK_ROOT"

	// GolangciBaselineRunsEnv sets the baseline capture count.
	GolangciBaselineRunsEnv = "GOLANGCI_LINT_BASELINE_RUNS"

	// LintFilesEnv selects the files for scoped lint.
	LintFilesEnv = "LINT_FILES"

	// LintLineRangesEnv selects the lint line-range file.
	LintLineRangesEnv = "LINT_LINE_RANGES"

	// GolangciRunFlagsEnv configures flags for golangci-lint run.
	GolangciRunFlagsEnv = "GOLANGCI_LINT_RUN_FLAGS"

	// GolangciFlagsEnv configures flags shared by golangci-lint commands.
	GolangciFlagsEnv = "GOLANGCI_LINT_FLAGS"

	// GolangciTargetsEnv selects packages for golangci-lint.
	GolangciTargetsEnv = "GOLANGCI_LINT_TARGETS"

	// FixBaseEnv selects the Git revision that make fix compares with.
	FixBaseEnv = "FIX_BASE"

	// DefaultBranchEnv selects the default branch of the consumer repository.
	DefaultBranchEnv = "GO_MK_DEFAULT_BRANCH"

	// GolangciFmtFilesEnv selects explicit files for formatting.
	GolangciFmtFilesEnv = "GOLANGCI_FMT_FILES"

	// GolangciBaselineEnv selects the golangci-lint baseline file.
	GolangciBaselineEnv = "GOLANGCI_LINT_BASELINE"

	// DefaultGolangciBaseline selects the default golangci-lint baseline.
	DefaultGolangciBaseline = ".golangci-lint-baseline.txt"

	// StaticcheckBaselineEnv selects the staticcheck-extra baseline file.
	StaticcheckBaselineEnv = "STATICCHECK_EXTRA_BASELINE"

	// DefaultStaticcheckBaseline selects the default analyzer baseline.
	DefaultStaticcheckBaseline = ".staticcheck-extra-baseline.txt"

	// BaselineEnv selects baseline filtering for a scoped lint run.
	BaselineEnv = "BASELINE"

	// BaselineUpdateModeEnv selects the kind of baseline update.
	BaselineUpdateModeEnv = "BASELINE_UPDATE_MODE"

	// GolangciDefaultExcludeEnv configures default golangci-lint exclusions.
	GolangciDefaultExcludeEnv = "GOLANGCI_LINT_DEFAULT_EXCLUDE_PATHS"

	// GolangciExcludeEnv configures consumer golangci-lint exclusions.
	GolangciExcludeEnv = "GOLANGCI_LINT_EXCLUDE_PATHS"

	// GolangciScopePatternEnv selects findings for a scoped update.
	GolangciScopePatternEnv = "GOLANGCI_LINT_BASELINE_SCOPE_PATTERN"

	// StaticcheckScopePatternEnv selects analyzer findings for a scoped update.
	StaticcheckScopePatternEnv = "STATICCHECK_EXTRA_BASELINE_SCOPE_PATTERN"

	// ScopeRuleEnv selects the rule for a scoped lint run.
	ScopeRuleEnv = "RULE"

	// ScopeLinterEnv selects the linter for a scoped lint run.
	ScopeLinterEnv = "LINTER"

	// GocycloTargetsEnv selects files for gocyclo.
	GocycloTargetsEnv = "GOCYCLO_TARGETS"

	// GocycloBaselineEnv selects the gocyclo baseline file.
	GocycloBaselineEnv = "GOCYCLO_BASELINE"

	// DefaultGocycloBaseline selects the default gocyclo baseline.
	DefaultGocycloBaseline = ".gocyclo-baseline.txt"

	// StaticcheckDefaultExcludeEnv configures the analyzer's default exclusions.
	StaticcheckDefaultExcludeEnv = "STATICCHECK_EXTRA_DEFAULT_EXCLUDE_PATHS"

	// StaticcheckExcludeEnv configures the consumer's analyzer exclusions.
	StaticcheckExcludeEnv = "STATICCHECK_EXTRA_EXCLUDE_PATHS"

	// StaticcheckReleaseBaseURLEnv selects the analyzer release source.
	StaticcheckReleaseBaseURLEnv = "STATICCHECK_EXTRA_RELEASE_BASE_URL"

	// EngineAPIRepoEnv selects the GitHub repository for go-mk assets and releases.
	EngineAPIRepoEnv = "GO_MK_API_REPO"

	// EngineReleaseBaseURLEnv selects the go-mk release source.
	EngineReleaseBaseURLEnv = "GO_MK_RELEASE_BASE_URL"
)
