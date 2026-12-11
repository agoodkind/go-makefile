package gomakecmd

import (
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"

	"goodkind.io/go-makefile/internal/lint"
)

//go:embed help_examples/*.json
var helpExampleFiles embed.FS

const helpExamplesDirectory = "help_examples"

const (
	errEmptyRuleCatalog sentinelError = "the built-in rule catalog is empty"
	errIncompleteRule   sentinelError = "requires a tool, identifier, explanation, " +
		"bad example, and good example"
	errDuplicateRule       sentinelError = "appears more than once"
	errRuleExampleNotFound sentinelError = "no examples match"
)

type ruleExample struct {
	Tool    string `json:"tool"`
	ID      string `json:"id"`
	Summary string `json:"summary"`
	Bad     string `json:"bad"`
	Good    string `json:"good"`
}

func runHelpExamples() int {
	linter := strings.TrimSpace(os.Getenv(lint.ScopeLinterEnv))
	rule := strings.TrimSpace(os.Getenv(lint.ScopeRuleEnv))
	examples, err := loadRuleExamples()
	if err == nil {
		examples, err = selectRuleExamples(examples, linter, rule)
	}

	if err != nil {
		writeStderr("help-examples: " + err.Error() + "\n")

		return 1
	}

	if len(examples) == 1 && (linter != "" || rule != "") {
		writeStdout(renderRuleExamples(examples))
	} else {
		writeStdout(renderRuleExampleChoices(examples))
	}

	return 0
}

func loadRuleExamples() ([]ruleExample, error) {
	var examples []ruleExample

	files, err := helpExampleFiles.ReadDir(helpExamplesDirectory)
	if err != nil {
		slog.Error("cannot read the built-in rule catalog", slog.Any("err", err))

		return nil, fmt.Errorf("cannot read the built-in rule catalog: %w", err)
	}

	identifiers := make(map[string]bool)

	for _, file := range files {
		data, readErr := helpExampleFiles.ReadFile(helpExamplesDirectory + "/" + file.Name())
		if readErr != nil {
			slog.Error("cannot read rule examples", slog.Any("err", readErr))

			return nil, fmt.Errorf("cannot read rule examples %q: %w", file.Name(), readErr)
		}

		var entries []ruleExample
		if decodeErr := json.Unmarshal(data, &entries); decodeErr != nil {
			slog.Error("cannot decode rule examples", slog.Any("err", decodeErr))

			return nil, fmt.Errorf(
				"cannot decode rule examples from %s: %w",
				file.Name(),
				decodeErr,
			)
		}

		for _, entry := range entries {
			if validateErr := validateRuleExample(entry, identifiers); validateErr != nil {
				slog.Error("invalid rule catalog", slog.Any("err", validateErr))

				return nil, fmt.Errorf("invalid rule catalog %q: %w", file.Name(), validateErr)
			}

			examples = append(examples, entry)
		}
	}

	if len(examples) == 0 {
		return nil, errEmptyRuleCatalog
	}

	slices.SortFunc(
		examples,
		func(left, right ruleExample) int {
			if left.Tool != right.Tool {
				return cmp.Compare(left.Tool, right.Tool)
			}

			return cmp.Compare(left.ID, right.ID)
		},
	)

	return examples, nil
}

func validateRuleExample(entry ruleExample, identifiers map[string]bool) error {
	identifier := entry.Tool + "/" + entry.ID
	if strings.TrimSpace(entry.Tool) == "" || strings.TrimSpace(entry.ID) == "" ||
		strings.TrimSpace(
			entry.Summary,
		) == "" || strings.TrimSpace(entry.Bad) == "" || strings.TrimSpace(entry.Good) == "" {
		slog.Error(
			"incomplete rule example",
			slog.String("rule", identifier),
			slog.Any("err", errIncompleteRule),
		)

		return fmt.Errorf("rule %q %w", identifier, errIncompleteRule)
	}

	if identifiers[identifier] {
		slog.Error(
			"duplicate rule example",
			slog.String("rule", identifier),
			slog.Any("err", errDuplicateRule),
		)

		return fmt.Errorf("rule %q %w", identifier, errDuplicateRule)
	}

	identifiers[identifier] = true

	return nil
}

func selectRuleExamples(examples []ruleExample, linter, rule string) ([]ruleExample, error) {
	var exact, partial []ruleExample

	for _, entry := range examples {
		if linter != "" && entry.Tool != linter &&
			strings.TrimPrefix(entry.Tool, "golangci-lint/") != linter {
			continue
		}

		if rule == entry.Tool+"/"+entry.ID || rule == entry.ID {
			exact = append(exact, entry)
		} else if strings.Contains(strings.ToLower(entry.ID), strings.ToLower(rule)) {
			partial = append(partial, entry)
		}
	}

	if len(exact) > 0 {
		return exact, nil
	}

	if len(partial) > 0 {
		return partial, nil
	}

	slog.Warn("rule example not found", slog.Any("err", errRuleExampleNotFound))

	return nil, fmt.Errorf(
		"%w LINTER=%q RULE=%q; run make help-examples without filters to list available rules",
		errRuleExampleNotFound,
		linter,
		rule,
	)
}

func renderRuleExampleChoices(examples []ruleExample) string {
	var output strings.Builder
	output.WriteString("Available rule examples:\n\n")

	for _, entry := range examples {
		output.WriteString("  " + entry.Tool + "/" + entry.ID + "  " + entry.Summary + "\n")
	}

	output.WriteString("\nSet LINTER or RULE to narrow the list.\n")
	output.WriteString(
		"Print one example with make help-examples RULE=" + examples[0].Tool + "/" + examples[0].ID + "\n",
	)

	return output.String()
}

func renderRuleExamples(examples []ruleExample) string {
	var output strings.Builder

	for index, entry := range examples {
		if index > 0 {
			output.WriteByte('\n')
		}

		output.WriteString(entry.Tool + "/" + entry.ID + "\n")
		output.WriteString(entry.Summary + "\n\n")
		output.WriteString("Bad:\n" + indentRuleExample(entry.Bad))
		output.WriteString("\nGood:\n" + indentRuleExample(entry.Good))
	}

	return output.String()
}

func indentRuleExample(code string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(code, "\n"), "\n", "\n    ") + "\n"
}
