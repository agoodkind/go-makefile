package docstructure

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"maps"
	"slices"
	"strings"
)

func validateCodeBlock(source string, info functionInfo, following string) string {
	source = strings.Trim(strings.TrimSpace(source), "`")
	if isPlaceholder(source) {
		return showOutcome
	}

	if declaresFunction(source, info.name) {
		return showOutcome
	}

	root := parseDocExample(source)
	if root == nil {
		return validateUnparsedCode(source, info.name)
	}

	called, used := usesResults(root, info.name)
	if !called {
		if isLayout(root) || statesOutcome(source) {
			return ""
		}

		return showOutcome
	}

	if !callsHaveConcreteInputs(root, info) {
		return concreteArgs
	}

	if hasMultiStatementOrControlFlow(root) {
		return multiStatementCode
	}

	if used || commentOutcome(source) || statesOutcome(following) {
		return ""
	}

	return showOutcome
}

func hasMultiStatementOrControlFlow(root ast.Node) bool {
	switch typed := root.(type) {
	case ast.Expr:
		return false
	case *ast.FuncDecl:
		if typed.Body == nil || len(typed.Body.List) == 0 {
			return false
		}

		if len(typed.Body.List) > 1 {
			return true
		}

		return isTopLevelControlFlow(typed.Body.List[0])
	case *ast.File:
		return true
	default:
		return false
	}
}

func isTopLevelControlFlow(stmt ast.Stmt) bool {
	switch typed := stmt.(type) {
	case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt,
		*ast.SelectStmt, *ast.ReturnStmt, *ast.DeferStmt, *ast.GoStmt, *ast.BlockStmt,
		*ast.LabeledStmt:
		return true
	case *ast.DeclStmt:
		genDecl, ok := typed.Decl.(*ast.GenDecl)

		return ok && len(genDecl.Specs) > 1
	default:
		return false
	}
}

func validateUnparsedCode(source, name string) string {
	firstLine, _, _ := strings.Cut(source, "\n")
	if label, _, ok := strings.Cut(firstLine, ":"); ok && isOutcomeLabel(label) {
		if statesOutcome(source) {
			return ""
		}

		return showOutcome
	}

	// Go comments can also show a shell command, layout, or usage steps.
	if declaresFunction("func "+source, name) || hasIdentifierCall(source, name) {
		return showOutcome
	}

	return ""
}

func isLayout(root ast.Node) bool {
	for node := range ast.Preorder(root) {
		switch node.(type) {
		case *ast.StructType, *ast.CompositeLit:
			return true
		}
	}

	return false
}

func declaresFunction(source, name string) bool {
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

func commentOutcome(source string) bool {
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

	return statesOutcome(comments.String())
}

func statesOutcome(text string) bool {
	marker := false

	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		label, value, ok := strings.Cut(line, ":")
		if ok && isOutcomeLabel(label) {
			if !isPlaceholder(value) {
				return true
			}

			marker = true

			continue
		}

		if marker && !isPlaceholder(line) {
			return true
		}
	}

	return false
}

func isOutcomeLabel(label string) bool {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "output", "result", "expected error", "effect":
		return true
	default:
		return false
	}
}

func callName(expression ast.Expr) string {
	switch typed := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.SelectorExpr:
		return typed.Sel.Name
	case *ast.IndexExpr:
		return callName(typed.X)
	case *ast.IndexListExpr:
		return callName(typed.X)
	default:
		return ""
	}
}

func callsHaveConcreteInputs(root ast.Node, info functionInfo) bool {
	bound := make(map[string]bool)

	switch typed := root.(type) {
	case ast.Expr:
		return checkNodeConcreteCalls(typed, bound, info)
	case *ast.FuncDecl:
		if typed.Body == nil {
			return true
		}

		return checkStmtListConcrete(typed.Body.List, bound, info)
	case *ast.File:
		return checkFileConcrete(typed, bound, info)
	default:
		return checkNodeConcreteCalls(root, bound, info)
	}
}

func checkFileConcrete(file *ast.File, bound map[string]bool, info functionInfo) bool {
	for _, declaration := range file.Decls {
		genDecl, ok := declaration.(*ast.GenDecl)
		if !ok {
			continue
		}

		if !checkGenDeclConcrete(genDecl, bound, info) {
			return false
		}
	}

	for _, declaration := range file.Decls {
		fnDecl, ok := declaration.(*ast.FuncDecl)
		if !ok || fnDecl.Body == nil {
			continue
		}

		if !checkStmtListConcrete(fnDecl.Body.List, maps.Clone(bound), info) {
			return false
		}
	}

	return true
}

func checkStmtListConcrete(stmts []ast.Stmt, bound map[string]bool, info functionInfo) bool {
	for _, stmt := range stmts {
		if !checkStmtConcrete(stmt, bound, info) {
			return false
		}
	}

	return true
}

func checkStmtConcrete(stmt ast.Stmt, bound map[string]bool, info functionInfo) bool {
	if stmt == nil {
		return true
	}

	switch typed := stmt.(type) {
	case *ast.DeclStmt:
		genDecl, ok := typed.Decl.(*ast.GenDecl)
		if !ok {
			return true
		}

		return checkGenDeclConcrete(genDecl, bound, info)
	case *ast.AssignStmt:
		return checkAssignConcrete(typed, bound, info)
	case *ast.BlockStmt:
		return checkStmtListConcrete(typed.List, maps.Clone(bound), info)
	case *ast.IfStmt:
		return checkIfConcrete(typed, bound, info)
	case *ast.ForStmt:
		return checkForConcrete(typed, bound, info)
	case *ast.RangeStmt:
		return checkRangeConcrete(typed, bound, info)
	case *ast.SwitchStmt:
		return checkSwitchConcrete(typed, bound, info)
	case *ast.TypeSwitchStmt:
		return checkTypeSwitchConcrete(typed, bound, info)
	case *ast.SelectStmt:
		return checkSelectConcrete(typed, bound, info)
	case *ast.LabeledStmt:
		return checkStmtConcrete(typed.Stmt, bound, info)
	default:
		return checkNodeConcreteCalls(stmt, bound, info)
	}
}

func checkGenDeclConcrete(genDecl *ast.GenDecl, bound map[string]bool, info functionInfo) bool {
	for _, spec := range genDecl.Specs {
		valueSpec, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}

		for _, value := range valueSpec.Values {
			if !checkNodeConcreteCalls(value, bound, info) {
				return false
			}
		}

		if len(valueSpec.Values) == 0 {
			for _, name := range valueSpec.Names {
				setConcreteBinding(bound, name, false)
			}

			continue
		}

		previousBound := maps.Clone(bound)
		if len(valueSpec.Values) == len(valueSpec.Names) {
			for index, name := range valueSpec.Names {
				setConcreteBinding(
					bound,
					name,
					isConcreteExpr(valueSpec.Values[index], previousBound, info.paramNames),
				)
			}

			continue
		}

		concrete := isConcreteExpr(valueSpec.Values[0], previousBound, info.paramNames)
		for _, name := range valueSpec.Names {
			setConcreteBinding(bound, name, concrete)
		}
	}

	return true
}

func checkAssignConcrete(stmt *ast.AssignStmt, bound map[string]bool, info functionInfo) bool {
	for _, expr := range stmt.Lhs {
		if !checkNodeConcreteCalls(expr, bound, info) {
			return false
		}
	}

	for _, expr := range stmt.Rhs {
		if !checkNodeConcreteCalls(expr, bound, info) {
			return false
		}
	}

	previousBound := maps.Clone(bound)
	isCompound := stmt.Tok != token.ASSIGN && stmt.Tok != token.DEFINE
	if len(stmt.Rhs) == len(stmt.Lhs) {
		for index, target := range stmt.Lhs {
			identifier, ok := target.(*ast.Ident)
			if !ok {
				continue
			}

			concrete := isConcreteExpr(stmt.Rhs[index], previousBound, info.paramNames)
			if isCompound {
				concrete = concrete && previousBound[identifier.Name]
			}

			setConcreteBinding(bound, identifier, concrete)
		}

		return true
	}

	concrete := len(stmt.Rhs) > 0 && isConcreteExpr(stmt.Rhs[0], previousBound, info.paramNames)
	for _, target := range stmt.Lhs {
		if identifier, ok := target.(*ast.Ident); ok {
			setConcreteBinding(bound, identifier, concrete)
		}
	}

	return true
}

func setConcreteBinding(bound map[string]bool, identifier *ast.Ident, concrete bool) {
	if identifier == nil || identifier.Name == "_" {
		return
	}

	if concrete {
		bound[identifier.Name] = true
	} else {
		delete(bound, identifier.Name)
	}
}

func checkIfConcrete(stmt *ast.IfStmt, bound map[string]bool, info functionInfo) bool {
	ifBound := maps.Clone(bound)
	if !checkStmtConcrete(stmt.Init, ifBound, info) {
		return false
	}

	if !checkNodeConcreteCalls(stmt.Cond, ifBound, info) {
		return false
	}

	if !checkStmtListConcrete(stmt.Body.List, maps.Clone(ifBound), info) {
		return false
	}

	return checkStmtConcrete(stmt.Else, maps.Clone(ifBound), info)
}

func checkForConcrete(stmt *ast.ForStmt, bound map[string]bool, info functionInfo) bool {
	forBound := maps.Clone(bound)
	if !checkStmtConcrete(stmt.Init, forBound, info) {
		return false
	}

	if !checkNodeConcreteCalls(stmt.Cond, forBound, info) {
		return false
	}

	if !checkStmtConcrete(stmt.Post, forBound, info) {
		return false
	}

	return checkStmtListConcrete(stmt.Body.List, maps.Clone(forBound), info)
}

func checkRangeConcrete(stmt *ast.RangeStmt, bound map[string]bool, info functionInfo) bool {
	rangeBound := maps.Clone(bound)
	if !checkNodeConcreteCalls(stmt.X, rangeBound, info) {
		return false
	}

	concrete := isConcreteExpr(stmt.X, rangeBound, info.paramNames)
	if key, ok := stmt.Key.(*ast.Ident); ok {
		setConcreteBinding(rangeBound, key, concrete)
	}

	if value, ok := stmt.Value.(*ast.Ident); ok {
		setConcreteBinding(rangeBound, value, concrete)
	}

	return checkStmtListConcrete(stmt.Body.List, rangeBound, info)
}

func checkSwitchConcrete(stmt *ast.SwitchStmt, bound map[string]bool, info functionInfo) bool {
	switchBound := maps.Clone(bound)
	if !checkStmtConcrete(stmt.Init, switchBound, info) {
		return false
	}

	if !checkNodeConcreteCalls(stmt.Tag, switchBound, info) {
		return false
	}

	for _, clauseStmt := range stmt.Body.List {
		clause, ok := clauseStmt.(*ast.CaseClause)
		if !ok {
			continue
		}

		for _, expr := range clause.List {
			if !checkNodeConcreteCalls(expr, switchBound, info) {
				return false
			}
		}

		if !checkStmtListConcrete(clause.Body, maps.Clone(switchBound), info) {
			return false
		}
	}

	return true
}

func checkTypeSwitchConcrete(
	stmt *ast.TypeSwitchStmt,
	bound map[string]bool,
	info functionInfo,
) bool {
	switchBound := maps.Clone(bound)
	if !checkStmtConcrete(stmt.Init, switchBound, info) {
		return false
	}

	if !checkStmtConcrete(stmt.Assign, switchBound, info) {
		return false
	}

	for _, clauseStmt := range stmt.Body.List {
		clause, ok := clauseStmt.(*ast.CaseClause)
		if !ok {
			continue
		}

		if !checkStmtListConcrete(clause.Body, maps.Clone(switchBound), info) {
			return false
		}
	}

	return true
}

func checkSelectConcrete(stmt *ast.SelectStmt, bound map[string]bool, info functionInfo) bool {
	for _, clauseStmt := range stmt.Body.List {
		clause, ok := clauseStmt.(*ast.CommClause)
		if !ok {
			continue
		}

		clauseBound := maps.Clone(bound)
		if !checkStmtConcrete(clause.Comm, clauseBound, info) {
			return false
		}

		if !checkStmtListConcrete(clause.Body, clauseBound, info) {
			return false
		}
	}

	return true
}

func checkNodeConcreteCalls(node ast.Node, bound map[string]bool, info functionInfo) bool {
	if node == nil {
		return true
	}

	valid := true
	ast.Inspect(
		node,
		func(current ast.Node) bool {
			if !valid || current == nil {
				return false
			}

			switch typed := current.(type) {
			case *ast.FuncLit:
				litBound := maps.Clone(bound)
				addFieldListBindings(typed.Type.Params, litBound)
				if !checkStmtListConcrete(typed.Body.List, litBound, info) {
					valid = false
				}

				return false
			case *ast.CallExpr:
				if callName(typed.Fun) == info.name &&
					!callHasConcreteInputs(typed, bound, info) {
					valid = false

					return false
				}
			}

			return true
		},
	)

	return valid
}

func addFieldListBindings(fields *ast.FieldList, bound map[string]bool) {
	if fields == nil {
		return
	}

	for _, field := range fields.List {
		for _, identifier := range field.Names {
			setConcreteBinding(bound, identifier, true)
		}
	}
}

func callHasConcreteInputs(call *ast.CallExpr, bound map[string]bool, info functionInfo) bool {
	if info.isMethod {
		if receiver := callReceiverExpr(call.Fun); receiver != nil &&
			!isConcreteExpr(receiver, bound, info.paramNames) {
			return false
		}
	}

	for _, arg := range call.Args {
		if !isConcreteExpr(arg, bound, info.paramNames) {
			return false
		}
	}

	return true
}

func callReceiverExpr(fun ast.Expr) ast.Expr {
	switch typed := ast.Unparen(fun).(type) {
	case *ast.SelectorExpr:
		return typed.X
	case *ast.IndexExpr:
		return callReceiverExpr(typed.X)
	case *ast.IndexListExpr:
		return callReceiverExpr(typed.X)
	default:
		return nil
	}
}

func isConcreteExpr(expr ast.Expr, bound, paramNames map[string]bool) bool {
	if expr == nil {
		return true
	}

	switch typed := expr.(type) {
	case *ast.BasicLit, *ast.FuncLit:
		return true
	case *ast.ParenExpr:
		return isConcreteExpr(typed.X, bound, paramNames)
	case *ast.UnaryExpr:
		return isConcreteExpr(typed.X, bound, paramNames)
	case *ast.TypeAssertExpr:
		return isConcreteExpr(typed.X, bound, paramNames)
	case *ast.StarExpr:
		return isConcreteExpr(typed.X, bound, paramNames)
	case *ast.BinaryExpr:
		return isConcreteExpr(typed.X, bound, paramNames) &&
			isConcreteExpr(typed.Y, bound, paramNames)
	case *ast.CompositeLit:
		return isConcreteCompositeLit(typed, bound, paramNames)
	case *ast.IndexExpr:
		return isConcreteExpr(typed.X, bound, paramNames) &&
			isConcreteExpr(typed.Index, bound, paramNames)
	case *ast.IndexListExpr:
		return isConcreteIndexList(typed, bound, paramNames)
	case *ast.SliceExpr:
		return isConcreteExpr(typed.X, bound, paramNames) &&
			isConcreteExpr(typed.Low, bound, paramNames) &&
			isConcreteExpr(typed.High, bound, paramNames) &&
			isConcreteExpr(typed.Max, bound, paramNames)
	case *ast.SelectorExpr:
		return isConcreteSelector(typed, bound, paramNames)
	case *ast.CallExpr:
		return isConcreteCallExpr(typed, bound, paramNames)
	case *ast.Ident:
		return isConcreteIdent(typed.Name, bound, paramNames)
	default:
		return false
	}
}

func isConcreteCompositeLit(literal *ast.CompositeLit, bound, paramNames map[string]bool) bool {
	_, isMapType := literal.Type.(*ast.MapType)
	_, isArrayType := literal.Type.(*ast.ArrayType)
	checkIdentKey := isMapType || isArrayType

	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			_, keyIsIdent := pair.Key.(*ast.Ident)
			if (checkIdentKey || !keyIsIdent) && !isConcreteExpr(pair.Key, bound, paramNames) {
				return false
			}

			if !isConcreteExpr(pair.Value, bound, paramNames) {
				return false
			}

			continue
		}

		if !isConcreteExpr(element, bound, paramNames) {
			return false
		}
	}

	return true
}

func isConcreteIndexList(indexList *ast.IndexListExpr, bound, paramNames map[string]bool) bool {
	if !isConcreteExpr(indexList.X, bound, paramNames) {
		return false
	}

	for _, indexExpr := range indexList.Indices {
		if !isConcreteExpr(indexExpr, bound, paramNames) {
			return false
		}
	}

	return true
}

func isConcreteSelector(selector *ast.SelectorExpr, bound, paramNames map[string]bool) bool {
	if identifier, ok := selector.X.(*ast.Ident); ok {
		if bound[identifier.Name] {
			return true
		}

		return ast.IsExported(selector.Sel.Name) && !paramNames[identifier.Name]
	}

	return isConcreteExpr(selector.X, bound, paramNames)
}

func isConcreteCallExpr(call *ast.CallExpr, bound, paramNames map[string]bool) bool {
	startArg := 0
	if !isConcreteCallTarget(call.Fun, len(call.Args), bound, paramNames, &startArg) {
		return false
	}

	for _, arg := range call.Args[startArg:] {
		if !isConcreteExpr(arg, bound, paramNames) {
			return false
		}
	}

	return true
}

func isConcreteCallTarget(
	fun ast.Expr,
	argCount int,
	bound map[string]bool,
	paramNames map[string]bool,
	startArg *int,
) bool {
	switch typed := ast.Unparen(fun).(type) {
	case *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.StructType, *ast.InterfaceType:
		return true
	case *ast.Ident:
		if typed.Name == "make" || typed.Name == "new" {
			*startArg = 1

			return argCount >= 1
		}

		if isGoBuiltin(typed.Name) || bound[typed.Name] {
			return true
		}

		return !paramNames[typed.Name]
	case *ast.SelectorExpr:
		return isConcreteSelector(typed, bound, paramNames)
	case *ast.IndexExpr:
		return isConcreteCallTarget(typed.X, argCount, bound, paramNames, startArg)
	case *ast.IndexListExpr:
		return isConcreteCallTarget(typed.X, argCount, bound, paramNames, startArg)
	default:
		return isConcreteExpr(typed, bound, paramNames)
	}
}

func isConcreteIdent(name string, bound, paramNames map[string]bool) bool {
	switch name {
	case "true", "false", "nil", "iota":
		return true
	}

	if bound[name] {
		return true
	}

	return ast.IsExported(name) && !paramNames[name]
}

func isGoBuiltin(name string) bool {
	switch name {
	case "any", "append", "bool", "byte", "cap", "clear", "close", "complex", "complex64",
		"complex128", "copy", "delete", "error", "float32", "float64", "imag", "int", "int8",
		"int16", "int32", "int64", "len", "make", "max", "min", "new", "panic", "print",
		"println", "real", "recover", "rune", "string", "uint", "uint8", "uint16", "uint32",
		"uint64", "uintptr":
		return true
	default:
		return false
	}
}

func usesResults(root ast.Node, name string) (bool, bool) {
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
				if callName(typed.Fun) == name {
					called = true
					used = usesValue(typed, stack, results)
				}
			case *ast.Ident:
				if after, ok := results[typed.Name]; ok && typed.Pos() >= after {
					used = usesValue(typed, stack, results)
				}
			}

			return !used
		},
	)

	return called, used
}

func usesValue(value ast.Expr, stack []ast.Node, results map[string]token.Pos) bool {
	expression, consumer := valueConsumer(value, stack)
	switch typed := consumer.(type) {
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt, *ast.ReturnStmt, nil:
		return false
	case *ast.AssignStmt:
		if expression.Pos() < typed.TokPos {
			return expression != value
		}

		if len(typed.Rhs) == len(typed.Lhs) {
			index := slices.Index(typed.Rhs, expression)

			return index >= 0 && recordResult(typed.Lhs[index], typed.End(), results)
		}

		for _, left := range typed.Lhs {
			if recordResult(left, typed.End(), results) {
				return true
			}
		}

		return false
	case *ast.ValueSpec:
		if len(typed.Values) == len(typed.Names) {
			index := slices.Index(typed.Values, expression)
			if index >= 0 {
				recordResult(typed.Names[index], typed.End(), results)
			}

			return false
		}

		for _, identifier := range typed.Names {
			recordResult(identifier, typed.End(), results)
		}

		return false
	case *ast.CallExpr:
		return !isReturnedErrorWrapper(typed, stack)
	case *ast.BinaryExpr:
		return !isTrivialIfCondition(typed, stack)
	case *ast.IfStmt:
		return !isTrivialIfStmt(typed)
	default:
		return true
	}
}

func isReturnedErrorWrapper(call *ast.CallExpr, stack []ast.Node) bool {
	selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !isSelector {
		return false
	}

	pkg, isIdent := selector.X.(*ast.Ident)
	if !isIdent {
		return false
	}

	isWrapper := (pkg.Name == "fmt" && selector.Sel.Name == "Errorf") ||
		(pkg.Name == "errors" && selector.Sel.Name == "Join")
	if !isWrapper {
		return false
	}

	callIndex := slices.Index(stack, ast.Node(call))
	if callIndex <= 0 {
		return false
	}

	_, returned := stack[callIndex-1].(*ast.ReturnStmt)

	return returned
}

func isTrivialIfCondition(expr ast.Expr, stack []ast.Node) bool {
	exprIndex := slices.Index(stack, ast.Node(expr))
	if exprIndex <= 0 {
		return false
	}

	for index := exprIndex - 1; index >= 0; index-- {
		switch parent := stack[index].(type) {
		case *ast.ParenExpr, *ast.UnaryExpr:
			continue
		case *ast.BinaryExpr:
			if parent.Op == token.LAND || parent.Op == token.LOR {
				continue
			}

			return false
		case *ast.IfStmt:
			return isTrivialIfStmt(parent)
		default:
			return false
		}
	}

	return false
}

func isTrivialIfStmt(stmt *ast.IfStmt) bool {
	if stmt.Else != nil {
		return false
	}

	if len(stmt.Body.List) == 0 {
		return true
	}

	if len(stmt.Body.List) == 1 {
		_, isReturn := stmt.Body.List[0].(*ast.ReturnStmt)

		return isReturn
	}

	return false
}

func recordResult(target ast.Expr, end token.Pos, results map[string]token.Pos) bool {
	identifier, ok := target.(*ast.Ident)
	if !ok {
		return true
	}

	if identifier.Name != "_" {
		results[identifier.Name] = end
	}

	return false
}

func valueConsumer(expression ast.Expr, stack []ast.Node) (ast.Expr, ast.Node) {
	for _, parent := range slices.Backward(stack) {
		if selector, ok := parent.(*ast.SelectorExpr); ok && selector.Sel == expression {
			return expression, nil
		}

		wrapper, ok := parent.(ast.Expr)
		if !ok || !transformsValue(wrapper) {
			return expression, parent
		}

		expression = wrapper
	}

	return expression, nil
}

func transformsValue(node ast.Expr) bool {
	switch typed := node.(type) {
	case *ast.ParenExpr, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.SliceExpr,
		*ast.TypeAssertExpr, *ast.CompositeLit, *ast.KeyValueExpr, *ast.StarExpr:
		return true
	case *ast.UnaryExpr:
		return typed.Op != token.ARROW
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
