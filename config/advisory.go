// Package config reads the policy that go-mk embeds at build time.
package config

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

const (
	// InvalidAdvisoryMessage labels an advisory configuration error at startup.
	InvalidAdvisoryMessage = "Invalid advisory policy"

	analyzerPrefix       = " ("
	analyzerSuffix       = ")"
	policyObjectRequired = "advisory policy requires a JSON object"
	checkNameRequired    = "advisory check requires a name"
)

//go:embed advisory.json
var advisoryJSON string

var (
	errAnalyzerArray = errors.New("advisory check requires an analyzer array")
	errAnalyzerName  = errors.New("advisory analyzer requires a name")
	errPolicyObject  = errors.New(policyObjectRequired)
	errCheckName     = errors.New(checkNameRequired)

	advisory, advisoryError = decodeAdvisory(advisoryJSON)
)

// ValidateAdvisory reports errors in the embedded policy.
//
// Check the policy before executing a command.
//
//	ValidateAdvisory() == nil // Result: nil for the bundled policy.
func ValidateAdvisory() error {
	return advisoryError
}

// AdvisoryCheck reports whether every finding from a check is advisory.
//
// Query this policy for tools that report findings without analyzer labels.
//
//	AdvisoryCheck("go-version") // Result: true with the bundled policy.
func AdvisoryCheck(check string) bool {
	analyzers, ok := advisory[check]

	return ok && len(analyzers) == 0
}

// AdvisoryFinding reports whether a check allows a finding without failing.
//
// Golangci-lint adds the analyzer name in parentheses after its message.
//
//	AdvisoryFinding("golangci-lint", "func run is unused (unused)")
//	// Result: true with the bundled policy.
func AdvisoryFinding(check, finding string) bool {
	if AdvisoryCheck(check) {
		return true
	}

	for _, analyzer := range advisory[check] {
		if strings.HasSuffix(finding, analyzerPrefix+analyzer+analyzerSuffix) {
			return true
		}
	}

	return false
}

func decodeAdvisory(data string) (map[string][]string, error) {
	var policy map[string][]string
	if err := json.Unmarshal([]byte(data), &policy); err != nil {
		slog.Error("decode advisory policy", slog.Any("err", err))

		return nil, fmt.Errorf("decode advisory policy: %w", err)
	}

	if policy == nil {
		return nil, errPolicyObject
	}

	for check, analyzers := range policy {
		if strings.TrimSpace(check) == "" {
			return nil, errCheckName
		}

		if analyzers == nil {
			slog.Error(
				"invalid advisory check",
				slog.String("check", check),
				slog.Any("err", errAnalyzerArray),
			)

			return nil, fmt.Errorf("%w for %q", errAnalyzerArray, check)
		}

		for _, analyzer := range analyzers {
			if strings.TrimSpace(analyzer) == "" {
				slog.Error(
					"invalid advisory analyzer",
					slog.String("check", check),
					slog.Any("err", errAnalyzerName),
				)

				return nil, fmt.Errorf("%w for %q", errAnalyzerName, check)
			}
		}
	}

	return policy, nil
}
