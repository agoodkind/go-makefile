// Package docstructure validates exported Go function doc comments.
package docstructure

import (
	"go/ast"
	"go/doc/comment"
	"strings"
)

const (
	paragraphCount = 2
	missingMessage = "add an introduction, explanation, and example or layout"
	concreteArgs   = "use concrete values instead of undefined or parameter-named arguments, " +
		"or replace the code block with a concrete prose example"
	multiStatementCode = "replace multi-statement Go code with an illustrative prose example, " +
		"scenario list, data layout, or a single compact expression"
	showOutcome = "show an example result, error, effect, or non-trivial use of the result"
	proseValues = "include concrete values in the example"
)

type functionInfo struct {
	name          string
	isMethod      bool
	paramNames    map[string]bool
	excludedProse map[string]bool
}

// Diagnostic validates the comment structure of an exported function or method.
//
// It requires an introduction paragraph, an explanation paragraph, and an
// illustrative example such as concrete prose, a scenario list, a data layout,
// or a compact single-statement Go expression. Multi-statement Go call blocks,
// control flow, and parameter-named arguments fail.
//
// For example, passing a FuncDecl with a one-paragraph doc comment returns
// "add an introduction, explanation, and example or layout".
func Diagnostic(function *ast.FuncDecl) string {
	var docParser comment.Parser
	blocks := docParser.Parse(function.Doc.Text()).Content
	if len(blocks) <= paragraphCount {
		return missingMessage
	}

	for _, block := range blocks[:paragraphCount] {
		if _, ok := block.(*comment.Paragraph); !ok {
			return missingMessage
		}
	}

	info := newFunctionInfo(function)
	tail := blocks[paragraphCount:]
	if diagnostic := validateStrictBlocks(tail, info); diagnostic != "" {
		return diagnostic
	}

	return findIllustrationDiagnostic(tail, blocks[paragraphCount-1], function, info)
}

func newFunctionInfo(function *ast.FuncDecl) functionInfo {
	paramNames := make(map[string]bool)
	excludedProse := map[string]bool{
		strings.ToLower(function.Name.Name): true,
	}

	collectFieldNames(function.Recv, paramNames, excludedProse)
	if function.Type != nil {
		collectFieldNames(function.Type.Params, paramNames, excludedProse)
	}

	return functionInfo{
		name:          function.Name.Name,
		isMethod:      function.Recv != nil && len(function.Recv.List) > 0,
		paramNames:    paramNames,
		excludedProse: excludedProse,
	}
}

func collectFieldNames(fields *ast.FieldList, paramNames, excludedProse map[string]bool) {
	if fields == nil {
		return
	}

	for _, field := range fields.List {
		for _, identifier := range field.Names {
			if identifier.Name == "_" {
				continue
			}

			paramNames[identifier.Name] = true
			excludedProse[strings.ToLower(identifier.Name)] = true
		}
	}
}

func validateStrictBlocks(tail []comment.Block, info functionInfo) string {
	for index, block := range tail {
		switch typed := block.(type) {
		case *comment.Code:
			if diagnostic := validateCodeBlock(
				typed.Text,
				info,
				nextDocBlock(tail, index),
			); diagnostic != "" {
				return diagnostic
			}
		case *comment.List:
			if diagnostic := validateStrictListBlocks(typed, info); diagnostic != "" {
				return diagnostic
			}
		case *comment.Paragraph:
			if diagnostic := validateEmbeddedBacktickCalls(
				docBlockText(typed),
				info,
			); diagnostic != "" {
				return diagnostic
			}
		}
	}

	return ""
}

func findIllustrationDiagnostic(
	tail []comment.Block,
	initialPrevious comment.Block,
	function *ast.FuncDecl,
	info functionInfo,
) string {
	listFailure := ""
	proseNeedsValues := false
	inExampleSection := false
	previous := initialPrevious

	for _, block := range tail {
		switch typed := block.(type) {
		case *comment.Heading:
			inExampleSection = headingIsExampleCue(typed)
		case *comment.Code:
			return ""
		case *comment.List:
			diagnostic := validateListBlock(typed, function, info)
			if diagnostic == "" {
				return ""
			}

			if listFailure == "" {
				listFailure = diagnostic
			}
		case *comment.Paragraph:
			valid, hasCue := validateProseBlock(typed, info, previous, inExampleSection)
			if valid {
				return ""
			}

			if hasCue {
				proseNeedsValues = true
			}
		}

		previous = block
	}

	if listFailure != "" {
		return listFailure
	}

	if proseNeedsValues {
		return proseValues
	}

	return missingMessage
}

func nextDocBlock(blocks []comment.Block, index int) string {
	if index+1 == len(blocks) {
		return ""
	}

	paragraph, ok := blocks[index+1].(*comment.Paragraph)
	if !ok {
		return ""
	}

	return docBlockText(paragraph)
}

func docBlockText(block comment.Block) string {
	var printer comment.Printer

	return string(printer.Text(&comment.Doc{Content: []comment.Block{block}}))
}

func hasIdentifierCall(text, name string) bool {
	if name == "" {
		return false
	}

	offset := 0

	for {
		index := strings.Index(text[offset:], name)
		if index < 0 {
			return false
		}

		start := offset + index
		end := start + len(name)
		precededByIdent := start > 0 && isIdentByte(text[start-1])
		followedByCall := end < len(text) && (text[end] == '(' || text[end] == '[')
		if !precededByIdent && followedByCall {
			return true
		}

		offset = start + 1
	}
}

func isIdentByte(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
		(ch >= '0' && ch <= '9') || ch == '_'
}
