package staticcheck

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

const timePackagePath = "time"

func numericKind(kind constant.Kind) bool {
	return kind == constant.Int || kind == constant.Float || kind == constant.Complex
}

func checkFixedSettings(pass *analysis.Pass, file *ast.File, node ast.Node) {
	switch node := node.(type) {
	case *ast.CallExpr:
		if pass.TypesInfo.Types[node.Fun].IsType() {
			return
		}

		for _, argument := range node.Args {
			checkFixedValue(pass, file, argument)
		}
	case *ast.CompositeLit:
		literalType := pass.TypesInfo.TypeOf(node)
		if literalType == nil {
			return
		}

		if _, ok := literalType.Underlying().(*types.Struct); !ok {
			return
		}

		for _, element := range node.Elts {
			if field, ok := element.(*ast.KeyValueExpr); ok {
				element = field.Value
			}

			checkFixedValue(pass, file, element)
		}
	case *ast.AssignStmt:
		for index, target := range node.Lhs {
			field, ok := ast.Unparen(target).(*ast.SelectorExpr)
			if !ok || index >= len(node.Rhs) {
				continue
			}

			if selection := pass.TypesInfo.Selections[field]; selection != nil &&
				selection.Kind() == types.FieldVal {
				checkFixedValue(pass, file, node.Rhs[index])
			}
		}
	case *ast.ForStmt:
		if node.Cond != nil {
			checkLoopBounds(pass, file, node.Cond)
		}
	case *ast.RangeStmt:
		checkFixedValue(pass, file, node.X)
	}
}

func checkLoopBounds(pass *analysis.Pass, file *ast.File, condition ast.Expr) {
	switch condition := ast.Unparen(condition).(type) {
	case *ast.UnaryExpr:
		if condition.Op == token.NOT {
			checkLoopBounds(pass, file, condition.X)
		}
	case *ast.BinaryExpr:
		if condition.Op == token.LAND || condition.Op == token.LOR {
			checkLoopBounds(pass, file, condition.X)
			checkLoopBounds(pass, file, condition.Y)
		} else if condition.Op.Precedence() == token.EQL.Precedence() {
			checkFixedValue(pass, file, condition.X)
			checkFixedValue(pass, file, condition.Y)
		}
	}
}

func checkFixedValue(pass *analysis.Pass, file *ast.File, expr ast.Expr) {
	value := pass.TypesInfo.Types[expr].Value
	if value == nil || !numericKind(value.Kind()) {
		return
	}

	switch ast.Unparen(expr).(type) {
	case *ast.Ident, *ast.SelectorExpr:
		return
	}

	reportAtf(
		pass,
		file,
		expr.Pos(),
		"declare a named constant after imports for this fixed numeric value",
	)
}
