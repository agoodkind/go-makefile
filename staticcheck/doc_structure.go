package staticcheck

import (
	"go/ast"
	"go/doc/comment"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const docStructureParagraphCount = 2

// DocStructureAnalyzer checks the layout of exported function and
// method comments.
//
// The analyzer requires a summary paragraph, a separate explanation, and
// an example that shows a result, error, effect, or use of the result.
// A concrete layout can serve as the illustration.
//
// Run this check by itself with:
//
//	staticcheck-extra -doc_structure ./...
var DocStructureAnalyzer = &analysis.Analyzer{
	Name: "doc_structure",
	Doc:  "require an introduction, explanation, and an example that shows an outcome or a concrete layout",
	Run:  runDocStructure,
}

func runDocStructure(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		path := fileName(pass, file.Pos())
		if isTestFile(path) || isGeneratedFile(file, path) {
			continue
		}

		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || !function.Name.IsExported() || function.Doc == nil {
				continue
			}

			if diagnostic := docStructureDiagnostic(function); diagnostic != "" {
				pass.Reportf(function.Doc.Pos(), "doc_structure: %s", diagnostic)
			}
		}
	}

	return nil, nil
}

func docStructureDiagnostic(function *ast.FuncDecl) string {
	const missing = "add an introduction, explanation, and example or layout"
	var docParser comment.Parser
	blocks := docParser.Parse(function.Doc.Text()).Content
	if len(blocks) <= docStructureParagraphCount {
		return missing
	}

	for _, block := range blocks[:docStructureParagraphCount] {
		if _, ok := block.(*comment.Paragraph); !ok {
			return missing
		}
	}

	blocks = blocks[docStructureParagraphCount:]
	hasIllustration := false

	for index, block := range blocks {
		switch typed := block.(type) {
		case *comment.Code:
			hasIllustration = true
			if docExampleShowsBehavior(
				typed.Text,
				function.Name.Name,
				nextDocBlock(blocks, index),
			) {
				return ""
			}
		case *comment.List:
			hasIllustration = true
			if docListShowsBehavior(typed, function.Name.Name) {
				return ""
			}
		}
	}

	if hasIllustration {
		return "show an example result, error, effect, or use of the result"
	}

	return missing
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

func docListShowsBehavior(list *comment.List, name string) bool {
	for _, item := range list.Items {
		for _, block := range item.Content {
			if docExampleShowsBehavior(docBlockText(block), name, "") {
				return true
			}
		}
	}

	return false
}

func docExampleShowsBehavior(source, name, following string) bool {
	source = strings.Trim(strings.TrimSpace(source), "`")
	if strings.HasPrefix(source, "func ") && docExampleDeclaresFunction(source, name) {
		return false
	}

	root := parseDocExample(source)
	if root == nil {
		// Go comments can also show a shell command, layout, or usage steps.
		return !docExampleDeclaresFunction("func "+source, name) &&
			!strings.Contains(source, name+"(") && !strings.Contains(source, name+"[")
	}

	called, used := docExampleUsesResults(root, name)
	if !called {
		return docExampleIsLayout(root) || docExampleStatesOutcome(source)
	}

	return used || docExampleCommentOutcome(source) || docExampleStatesOutcome(following)
}

func docExampleIsLayout(root ast.Node) bool {
	for node := range ast.Preorder(root) {
		switch node.(type) {
		case *ast.StructType, *ast.CompositeLit:
			return true
		}
	}

	return false
}

func docExampleDeclaresFunction(source, name string) bool {
	file, err := parser.ParseFile(
		token.NewFileSet(),
		"",
		"package example\n"+source,
		parser.SkipObjectResolution,
	)
	if err != nil {
		return false
	}

	for _, declaration := range file.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok && function.Name.Name == name {
			return true
		}
	}

	return false
}

func parseDocExample(source string) ast.Node {
	if expression, err := parser.ParseExpr(source); err == nil {
		return expression
	}

	file, err := parser.ParseFile(
		token.NewFileSet(),
		"",
		"package example\nfunc example() {\n"+source+"\n}",
		parser.SkipObjectResolution,
	)
	if err != nil {
		if !strings.HasPrefix(source, "package ") {
			source = "package example\n" + source
		}

		file, err = parser.ParseFile(token.NewFileSet(), "", source, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}

		return file
	}

	return file.Decls[0]
}

func docExampleCommentOutcome(source string) bool {
	file := token.NewFileSet().AddFile("", -1, len(source))
	var lexer scanner.Scanner
	lexer.Init(file, []byte(source), nil, scanner.ScanComments)
	var comments strings.Builder

	for _, kind, literal := lexer.Scan(); kind != token.EOF; _, kind, literal = lexer.Scan() {
		if kind == token.COMMENT {
			commentText := strings.TrimPrefix(literal, "//")
			commentText = strings.TrimSuffix(strings.TrimPrefix(commentText, "/*"), "*/")
			comments.WriteString(commentText)
			comments.WriteByte('\n')
		}
	}

	return docExampleStatesOutcome(comments.String())
}

func docExampleStatesOutcome(text string) bool {
	marker := false

	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if marker && line != "" {
			return true
		}

		label, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}

		switch strings.ToLower(label) {
		case "output", "result", "expected error", "effect":
			if strings.TrimSpace(value) != "" {
				return true
			}

			marker = true
		}
	}

	return false
}

func docExampleCallName(expression ast.Expr) string {
	switch typed := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.SelectorExpr:
		return typed.Sel.Name
	case *ast.IndexExpr:
		return docExampleCallName(typed.X)
	case *ast.IndexListExpr:
		return docExampleCallName(typed.X)
	default:
		return ""
	}
}

func docExampleUsesResults(root ast.Node, name string) (bool, bool) {
	results := make(map[string]token.Pos)
	called, used := false, false
	ast.PreorderStack(
		root,
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			if used {
				return false
			}

			switch typed := node.(type) {
			case *ast.CallExpr:
				if docExampleCallName(typed.Fun) == name {
					called = true
					used = docExampleUsesCall(typed, stack, results)
				}
			case *ast.Ident:
				if after, ok := results[typed.Name]; ok && typed.Pos() >= after {
					used = docExampleReadsResult(typed, stack)
				}
			}

			return !used
		},
	)

	return called, used
}

func docExampleUsesCall(call *ast.CallExpr, stack []ast.Node, results map[string]token.Pos) bool {
	parent := docExampleParent(stack)
	switch typed := parent.(type) {
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt, nil:
		return false
	case *ast.AssignStmt:
		for _, left := range typed.Lhs {
			if identifier, ok := left.(*ast.Ident); ok {
				if identifier.Name != "_" {
					results[identifier.Name] = typed.End()
				}
			} else if call.Pos() > typed.TokPos {
				return true
			}
		}

		return false
	case *ast.ValueSpec:
		for _, identifier := range typed.Names {
			if identifier.Name != "_" {
				results[identifier.Name] = typed.End()
			}
		}

		return false
	default:
		return true
	}
}

func docExampleReadsResult(identifier *ast.Ident, stack []ast.Node) bool {
	switch parent := docExampleParent(stack).(type) {
	case *ast.AssignStmt:
		return identifier.Pos() > parent.TokPos && parent.Tok != token.DEFINE &&
			len(parent.Lhs) == 1 && docExampleCallName(parent.Lhs[0]) != "_"
	case *ast.ValueSpec, *ast.ExprStmt, nil:
		return false
	case *ast.SelectorExpr:
		return parent.X == identifier
	default:
		return true
	}
}

func docExampleParent(stack []ast.Node) ast.Node {
	for _, parent := range slices.Backward(stack) {
		if _, ok := parent.(*ast.ParenExpr); !ok {
			return parent
		}
	}

	return nil
}
