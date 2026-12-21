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
// The example must show data, such as a struct literal, a JSON document,
// or output text. A call, statement, or declaration in the example fails
// the check.
//
// Run this check by itself with:
//
//	staticcheck-extra -doc_structure ./...
var DocStructureAnalyzer = &analysis.Analyzer{
	Name: "doc_structure",
	Doc: "require an introduction, explanation, and an example that shows " +
		"data or an outcome without Go code",
	Run: runDocStructure,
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

	const goCode = "replace the Go code with a real example of the data the function " +
		"accepts or returns, such as a struct literal, a map or slice literal, a JSON " +
		"or YAML document, a string or number, or the exact output text"

	blocks = blocks[docStructureParagraphCount:]
	hasIllustration, showsBehavior, hasGoCode := false, false, false

	for index, block := range blocks {
		switch typed := block.(type) {
		case *comment.Code:
			hasIllustration = true
			hasGoCode = hasGoCode || docExampleIsGoCode(typed.Text)
			showsBehavior = showsBehavior || docExampleShowsBehavior(
				typed.Text,
				function.Name.Name,
				nextDocBlock(blocks, index),
			)
		case *comment.List:
			hasIllustration = true
			hasGoCode = hasGoCode || docListContainsGoCode(typed)
			showsBehavior = showsBehavior || docListShowsBehavior(typed, function)
		}
	}

	// The two earlier messages keep their conditions because committed
	// baselines match findings by message text.
	switch {
	case showsBehavior && hasGoCode:
		return goCode
	case showsBehavior:
		return ""
	case hasIllustration:
		return "show an example result, error, effect, or use of the result"
	default:
		return missing
	}
}

func docListContainsGoCode(list *comment.List) bool {
	for _, item := range list.Items {
		for _, block := range item.Content {
			if docExampleIsGoCode(docBlockText(block)) {
				return true
			}
		}
	}

	return false
}

// docExampleSource removes the spaces and backticks around example text.
//
// The analyzer compares and parses example text only after this cleanup.
//
// Result for the text " `Cache{}` ":
//
//	"Cache{}"
func docExampleSource(text string) string {
	return strings.Trim(strings.TrimSpace(text), "`")
}

// docExampleIsGoCode reports whether example text contains Go code other
// than a value snippet.
//
// The check reads the text up to the first line that starts with an outcome
// label, such as Output:, and treats the rest as output. A Go expression
// made only of literals, composite literals, keys, names, and signs is a
// value snippet. Lines in the form key: value, such as YAML, are also value
// snippets. A call, binary operator, assignment, or declaration is Go code.
// Text that does not parse as Go, such as JSON, is not Go code.
//
// Results for four example texts:
//
//	`Record{Name: "web"}`     false
//	`{"name": "web"}`         false
//	`port: 80`                false
//	`Lookup("color") == "x"`  true
func docExampleIsGoCode(text string) bool {
	var example strings.Builder

	for line := range strings.SplitSeq(docExampleSource(text), "\n") {
		label, _, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && docExampleOutcomeLabel(label) {
			break
		}

		example.WriteString(line)
		example.WriteByte('\n')
	}

	source := strings.TrimSpace(example.String())
	if source == "" {
		return false
	}

	root := parseDocExample(source)

	return root != nil && !docExampleRootIsValue(root, "")
}

// docExampleRootIsValue reports whether a parsed example contains only
// value snippets.
//
// A bare name that matches the documented function does not count as a
// value. The parser wraps example lines in a function body, and a function
// declaration root stands for those lines.
//
// Results for the documented function Lookup:
//
//	`Lookup`            false
//	`name: web`         true
//	`Lookup("color")`   false
func docExampleRootIsValue(root ast.Node, name string) bool {
	switch typed := root.(type) {
	case *ast.Ident:
		return typed.Name != name
	case ast.Expr:
		return docExampleIsValue(typed)
	case *ast.FuncDecl:
		for _, statement := range typed.Body.List {
			if !docExampleStatementIsValue(statement) {
				return false
			}
		}

		return len(typed.Body.List) > 0
	default:
		return false
	}
}

// docExampleStatementIsValue reports whether a parsed example line is a
// value, a key: value pair, or an empty line.
//
// Results for three parsed lines:
//
//	`"blue"`             true
//	`server: port: 80`   true
//	`total := 1`         false
func docExampleStatementIsValue(statement ast.Stmt) bool {
	switch typed := statement.(type) {
	case *ast.ExprStmt:
		return docExampleIsValue(typed.X)
	case *ast.LabeledStmt:
		return docExampleStatementIsValue(typed.Stmt)
	case *ast.EmptyStmt:
		return true
	default:
		return false
	}
}

// docExampleIsValue reports whether an expression is a value snippet.
//
// A value snippet is a literal, a name, a signed or addressed value, or a
// composite literal of any type with value elements.
//
// Results for four expressions:
//
//	`[]*Record{{Name: "a"}}`  true
//	`-1`                      true
//	`time.Second`             true
//	`Lookup("color")`         false
func docExampleIsValue(expression ast.Expr) bool {
	switch typed := expression.(type) {
	case *ast.BasicLit, *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return docExampleIsValue(typed.X)
	case *ast.ParenExpr:
		return docExampleIsValue(typed.X)
	case *ast.UnaryExpr:
		signs := []token.Token{token.SUB, token.ADD, token.AND}

		return slices.Contains(signs, typed.Op) && docExampleIsValue(typed.X)
	case *ast.KeyValueExpr:
		return docExampleIsValue(typed.Key) && docExampleIsValue(typed.Value)
	case *ast.CompositeLit:
		for _, element := range typed.Elts {
			if !docExampleIsValue(element) {
				return false
			}
		}

		return true
	default:
		return false
	}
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

func docListShowsBehavior(list *comment.List, function *ast.FuncDecl) bool {
	if docListListsParameters(list, function.Type.Params) {
		return false
	}

	for _, item := range list.Items {
		for _, block := range item.Content {
			if docExampleShowsBehavior(docBlockText(block), function.Name.Name, "") {
				return true
			}
		}
	}

	return false
}

func docListListsParameters(list *comment.List, parameters *ast.FieldList) bool {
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

func docExampleShowsBehavior(source, name, following string) bool {
	source = docExampleSource(source)
	if docExamplePlaceholder(source) {
		return false
	}

	if strings.HasPrefix(source, "func ") && docExampleDeclaresFunction(source, name) {
		return false
	}

	root := parseDocExample(source)
	if root == nil {
		firstLine, _, _ := strings.Cut(source, "\n")
		if label, _, ok := strings.Cut(firstLine, ":"); ok && docExampleOutcomeLabel(label) {
			return docExampleStatesOutcome(source)
		}

		// Go comments can also show a shell command, layout, or usage steps.
		return !docExampleDeclaresFunction("func "+source, name) &&
			!strings.Contains(source, name+"(") && !strings.Contains(source, name+"[")
	}

	called, used := docExampleUsesResults(root, name)
	if !called {
		return docExampleRootIsValue(root, name) || docExampleIsLayout(root) ||
			docExampleStatesOutcome(source)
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
		label, value, ok := strings.Cut(line, ":")
		if ok && docExampleOutcomeLabel(label) {
			if !docExamplePlaceholder(value) {
				return true
			}

			marker = true

			continue
		}

		if marker && !docExamplePlaceholder(line) {
			return true
		}
	}

	return false
}

func docExampleOutcomeLabel(label string) bool {
	switch strings.ToLower(label) {
	case "output", "result", "expected error", "effect":
		return true
	default:
		return false
	}
}

func docExamplePlaceholder(text string) bool {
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
					used = docExampleUsesValue(typed, stack, results)
				}
			case *ast.Ident:
				if after, ok := results[typed.Name]; ok && typed.Pos() >= after {
					used = docExampleUsesValue(typed, stack, results)
				}
			}

			return !used
		},
	)

	return called, used
}

func docExampleUsesValue(
	value ast.Expr,
	stack []ast.Node,
	results map[string]token.Pos,
) bool {
	expression, consumer := docExampleConsumer(value, stack)
	switch typed := consumer.(type) {
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt, nil:
		return false
	case *ast.AssignStmt:
		if expression.Pos() < typed.TokPos {
			return expression != value
		}

		if len(typed.Rhs) == len(typed.Lhs) {
			index := slices.Index(typed.Rhs, expression)

			return index >= 0 && recordDocExampleResult(typed.Lhs[index], typed.End(), results)
		}

		for _, left := range typed.Lhs {
			if recordDocExampleResult(left, typed.End(), results) {
				return true
			}
		}

		return false
	case *ast.ValueSpec:
		if len(typed.Values) == len(typed.Names) {
			index := slices.Index(typed.Values, expression)
			if index >= 0 {
				recordDocExampleResult(typed.Names[index], typed.End(), results)
			}

			return false
		}

		for _, identifier := range typed.Names {
			recordDocExampleResult(identifier, typed.End(), results)
		}

		return false
	default:
		return true
	}
}

func recordDocExampleResult(target ast.Expr, end token.Pos, results map[string]token.Pos) bool {
	identifier, ok := target.(*ast.Ident)
	if !ok {
		return true
	}

	if identifier.Name != "_" {
		results[identifier.Name] = end
	}

	return false
}

func docExampleConsumer(expression ast.Expr, stack []ast.Node) (ast.Expr, ast.Node) {
	for _, parent := range slices.Backward(stack) {
		if selector, ok := parent.(*ast.SelectorExpr); ok && selector.Sel == expression {
			return expression, nil
		}

		wrapper, ok := parent.(ast.Expr)
		if !ok || !docExampleTransformsValue(wrapper) {
			return expression, parent
		}

		expression = wrapper
	}

	return expression, nil
}

func docExampleTransformsValue(node ast.Expr) bool {
	switch typed := node.(type) {
	case *ast.ParenExpr, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.SliceExpr,
		*ast.TypeAssertExpr, *ast.CompositeLit, *ast.KeyValueExpr, *ast.StarExpr:
		return true
	case *ast.BinaryExpr:
		comparisons := []token.Token{
			token.EQL,
			token.NEQ,
			token.LSS,
			token.LEQ,
			token.GTR,
			token.GEQ,
		}

		return !slices.Contains(comparisons, typed.Op)
	case *ast.CallExpr:
		builtin, ok := ast.Unparen(typed.Fun).(*ast.Ident)

		return ok && (builtin.Name == "len" || builtin.Name == "cap")
	default:
		return false
	}
}
