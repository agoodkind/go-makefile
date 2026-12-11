package docstructure

import (
	"go/ast"
	"go/doc/comment"
	"regexp"
	"strings"
)

var (
	proseQuotedPattern   = regexp.MustCompile(`"([^"\n]*)"`)
	proseBacktickPattern = regexp.MustCompile("`([^`\n]+)`")
	proseNumericPattern  = regexp.MustCompile(
		`(?:\b|[:/=-])(?:0[xXoObB][0-9a-fA-F_]+|` +
			`v?\d+(?:\.\d+)*(?i:ns|us|µs|ms|s|m|h|b|kb|mb|gb|tb|kib|mib|gib|tib|%|-second|-minute|-hour)?)\b`,
	)
	proseEnvAssignPattern = regexp.MustCompile(`\b[A-Z][A-Z0-9_]+=\S+`)
	proseURLPattern       = regexp.MustCompile(`\bhttps?://\S+`)
	proseFlagPattern      = regexp.MustCompile(`(?:^|[\s(])--[a-z][a-z0-9-]+`)
	prosePathPattern      = regexp.MustCompile(
		`(?:^|[\s(])(?:\./[A-Za-z0-9_./-]+|/[A-Za-z0-9_./-]+|` +
			`[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+\.[A-Za-z0-9]+|\.[a-z0-9_-]+\.[a-z0-9]+)\b`,
	)
	proseLiteralPattern = regexp.MustCompile(
		`\b(?:true|false|nil|Err[A-Z][A-Za-z0-9]*|Status[A-Z][A-Za-z0-9]*)\b`,
	)
)

func validateProseBlock(
	paragraph *comment.Paragraph,
	info functionInfo,
	previous comment.Block,
	inExampleSection bool,
) (bool, bool) {
	text := normalizeProseText(docBlockText(paragraph))
	if !inExampleSection && !hasExampleCue(text, previous) {
		return false, false
	}

	remainder := stripExampleCue(text)
	if isPlaceholder(remainder) {
		return false, true
	}

	return hasConcreteExampleValue(remainder, info), true
}

func normalizeProseText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func validateEmbeddedBacktickCalls(text string, info functionInfo) string {
	text = normalizeProseText(text)
	for _, match := range proseBacktickPattern.FindAllStringSubmatch(text, -1) {
		inner := strings.TrimSpace(match[1])
		if inner == "" {
			continue
		}

		if declaresFunction(inner, info.name) {
			return showOutcome
		}

		if !hasIdentifierCall(inner, info.name) {
			continue
		}

		root := parseDocExample(inner)
		if root == nil {
			return showOutcome
		}

		if !callsHaveConcreteInputs(root, info) {
			return concreteArgs
		}

		if hasMultiStatementOrControlFlow(root) {
			return multiStatementCode
		}
	}

	return ""
}

func hasExampleCue(text string, previous comment.Block) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	prefixes := []string{
		"example:",
		"examples:",
		"for example",
		"e.g.",
		"scenario:",
		"suppose ",
	}

	for _, prefix := range prefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}

	if strings.Contains(lower, ". for example") || strings.Contains(lower, "\nfor example") {
		return true
	}

	return previousBlockIsExampleCue(previous)
}

func previousBlockIsExampleCue(previous comment.Block) bool {
	switch typed := previous.(type) {
	case *comment.Heading:
		return headingIsExampleCue(typed)
	case *comment.Paragraph:
		paragraph := strings.ToLower(strings.TrimSpace(docBlockText(typed)))

		return strings.HasSuffix(paragraph, ":") &&
			(strings.Contains(paragraph, "example") || strings.Contains(paragraph, "scenario"))
	default:
		return false
	}
}

func headingIsExampleCue(heading *comment.Heading) bool {
	text := strings.ToLower(strings.TrimSpace(docBlockText(heading)))
	text = strings.TrimSpace(strings.TrimPrefix(text, "#"))

	return text == "example" || text == "examples" ||
		strings.HasPrefix(text, "example ") || strings.HasPrefix(text, "examples ") ||
		strings.HasPrefix(text, "example:") || strings.HasPrefix(text, "examples:")
}

func stripExampleCue(text string) string {
	trimmed := strings.TrimSpace(text)
	lower := strings.ToLower(trimmed)
	prefixes := []string{
		"for example:",
		"for example,",
		"for example",
		"examples:",
		"example:",
		"scenario:",
		"e.g.",
		"suppose ",
	}

	for _, prefix := range prefixes {
		if strings.HasPrefix(lower, prefix) {
			return strings.TrimSpace(trimmed[len(prefix):])
		}
	}

	return trimmed
}

func hasConcreteExampleValue(text string, info functionInfo) bool {
	if hasConcreteQuotedValue(text, info.excludedProse) {
		return true
	}

	if hasConcreteBacktickValue(text, info) {
		return true
	}

	if proseNumericPattern.MatchString(text) ||
		proseEnvAssignPattern.MatchString(text) ||
		proseURLPattern.MatchString(text) ||
		proseFlagPattern.MatchString(text) ||
		prosePathPattern.MatchString(text) {
		return true
	}

	for _, match := range proseLiteralPattern.FindAllString(text, -1) {
		if !info.excludedProse[strings.ToLower(match)] {
			return true
		}
	}

	return false
}

func hasConcreteQuotedValue(text string, excluded map[string]bool) bool {
	for _, match := range proseQuotedPattern.FindAllStringSubmatch(text, -1) {
		inner := strings.TrimSpace(match[1])
		if inner == "" {
			return true
		}

		if !isPlaceholder(inner) && !excluded[strings.ToLower(inner)] {
			return true
		}
	}

	return false
}

func hasConcreteBacktickValue(text string, info functionInfo) bool {
	for _, match := range proseBacktickPattern.FindAllStringSubmatch(text, -1) {
		inner := strings.TrimSpace(match[1])
		if inner == "" || isPlaceholder(inner) {
			continue
		}

		if info.excludedProse[strings.ToLower(inner)] {
			continue
		}

		if hasIdentifierCall(inner, info.name) {
			root := parseDocExample(inner)
			if root != nil && callsHaveConcreteInputs(root, info) &&
				!hasMultiStatementOrControlFlow(root) {
				return true
			}

			continue
		}

		return true
	}

	return false
}

func validateStrictListBlocks(list *comment.List, info functionInfo) string {
	for _, item := range list.Items {
		for _, block := range item.Content {
			if codeBlock, ok := block.(*comment.Code); ok {
				if diagnostic := validateCodeBlock(codeBlock.Text, info, ""); diagnostic != "" {
					return diagnostic
				}

				continue
			}

			text := strings.TrimSpace(docBlockText(block))
			if diagnostic := validateEmbeddedBacktickCalls(text, info); diagnostic != "" {
				return diagnostic
			}

			trimmed := strings.Trim(text, "`")
			if declaresFunction(trimmed, info.name) {
				return showOutcome
			}

			if hasIdentifierCall(trimmed, info.name) && parseDocExample(trimmed) != nil {
				if diagnostic := validateCodeBlock(trimmed, info, ""); diagnostic != "" {
					return diagnostic
				}
			}
		}
	}

	return ""
}

func validateListBlock(list *comment.List, function *ast.FuncDecl, info functionInfo) string {
	if listListsParameters(list, function.Type.Params) {
		return showOutcome
	}

	hasValidItem := false
	firstFailure := ""

	for _, item := range list.Items {
		for _, block := range item.Content {
			diagnostic, valid := validateListItem(block, info)
			if diagnostic != "" {
				if firstFailure == "" {
					firstFailure = diagnostic
				}

				continue
			}

			if valid {
				hasValidItem = true
			}
		}
	}

	if firstFailure != "" {
		return firstFailure
	}

	if hasValidItem {
		return ""
	}

	return proseValues
}

func validateListItem(block comment.Block, info functionInfo) (string, bool) {
	if codeBlock, ok := block.(*comment.Code); ok {
		diagnostic := validateCodeBlock(codeBlock.Text, info, "")

		return diagnostic, diagnostic == ""
	}

	text := strings.TrimSpace(docBlockText(block))
	if isPlaceholder(text) {
		return showOutcome, false
	}

	if diagnostic := validateEmbeddedBacktickCalls(text, info); diagnostic != "" {
		return diagnostic, false
	}

	trimmed := strings.Trim(text, "`")
	if declaresFunction(trimmed, info.name) {
		return showOutcome, false
	}

	if parseDocExample(trimmed) != nil && hasIdentifierCall(trimmed, info.name) {
		diagnostic := validateCodeBlock(trimmed, info, "")

		return diagnostic, diagnostic == ""
	}

	if statesOutcome(text) || hasConcreteExampleValue(normalizeProseText(text), info) {
		return "", true
	}

	return "", false
}

func listListsParameters(list *comment.List, parameters *ast.FieldList) bool {
	if parameters == nil {
		return false
	}

	names := make(map[string]bool)

	for _, field := range parameters.List {
		for _, name := range field.Names {
			names[name.Name] = true
		}
	}

	for _, item := range list.Items {
		if len(item.Content) == 0 {
			return false
		}

		label, _, ok := strings.Cut(strings.TrimSpace(docBlockText(item.Content[0])), ":")
		if !ok || !names[strings.Trim(label, "`")] {
			return false
		}
	}

	return len(list.Items) > 0
}

func isPlaceholder(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if strings.Contains(text, "\n") {
		return false
	}

	switch strings.TrimRight(text, ". ") {
	case "", "…", "todo", "tbd", "fixme", "<output>", "<result>":
		return true
	default:
		label, _, ok := strings.Cut(text, ":")
		switch label {
		case "todo", "tbd", "fixme":
			return ok
		default:
			return false
		}
	}
}
