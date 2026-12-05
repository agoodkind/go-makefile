package staticcheck

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const timePackagePath = "time"

func numericKind(kind constant.Kind) bool {
	return kind == constant.Int || kind == constant.Float || kind == constant.Complex
}

func settingName(name string) bool {
	name = strings.ToLower(name)

	return strings.Contains(name, "retry") || strings.Contains(name, "retries") ||
		strings.Contains(name, "attempt") || strings.Contains(name, "timeout")
}

func settingIdentifier(expr ast.Expr) string {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return expr.Name
	case *ast.SelectorExpr:
		return expr.Sel.Name
	}

	return ""
}

func durationType(typ types.Type) bool {
	if typ == nil {
		return false
	}

	named, ok := types.Unalias(typ).(*types.Named)

	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == timePackagePath &&
		named.Obj().Name() == "Duration"
}

func orderedComparison(op token.Token) bool {
	return op == token.LSS || op == token.LEQ || op == token.GTR || op == token.GEQ
}

func checkFixedSettings(pass *analysis.Pass, file *ast.File, node ast.Node) {
	switch node := node.(type) {
	case *ast.AssignStmt:
		for index, value := range node.Rhs {
			if index < len(node.Lhs) {
				checkFixedValue(pass, file, value, settingName(settingIdentifier(node.Lhs[index])))
			}
		}
	case *ast.ValueSpec:
		for index, value := range node.Values {
			if index < len(node.Names) {
				checkFixedValue(pass, file, value, settingName(node.Names[index].Name))
			}
		}
	case *ast.KeyValueExpr:
		checkFixedValue(pass, file, node.Value, settingName(settingIdentifier(node.Key)))
	case *ast.CallExpr:
		checkSettingArguments(pass, file, node)
	case *ast.BinaryExpr:
		if orderedComparison(node.Op) || node.Op == token.EQL || node.Op == token.NEQ {
			checkFixedValue(pass, file, node.Y, settingName(settingIdentifier(node.X)))
			checkFixedValue(pass, file, node.X, settingName(settingIdentifier(node.Y)))
		}
	case *ast.ForStmt:
		if condition, ok := node.Cond.(*ast.BinaryExpr); ok && orderedComparison(condition.Op) &&
			!settingName(settingIdentifier(condition.X)) {
			checkFixedValue(pass, file, condition.Y, true)
		}
	case *ast.RangeStmt:
		checkFixedValue(pass, file, node.X, true)
	case *ast.ReturnStmt:
		for _, result := range node.Results {
			checkFixedValue(pass, file, result, false)
		}
	}
}

func checkSettingArguments(pass *analysis.Pass, file *ast.File, call *ast.CallExpr) {
	typ := pass.TypesInfo.TypeOf(call.Fun)
	if typ == nil {
		return
	}

	signature, ok := typ.Underlying().(*types.Signature)
	if !ok {
		return
	}

	for index, argument := range call.Args {
		if index >= signature.Params().Len() {
			break
		}

		param := signature.Params().At(index)
		checkFixedValue(
			pass,
			file,
			argument,
			settingName(param.Name()) || durationType(param.Type()) ||
				(index == 0 && settingName(settingIdentifier(call.Fun))),
		)
	}
}

func checkFixedValue(pass *analysis.Pass, file *ast.File, expr ast.Expr, isSetting bool) {
	value := pass.TypesInfo.Types[expr]
	if value.Value == nil || !numericKind(value.Value.Kind()) ||
		(!isSetting && !durationType(value.Type)) {
		return
	}

	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return
	case *ast.SelectorExpr:
		obj := pass.TypesInfo.ObjectOf(expr.Sel)
		if obj == nil || obj.Pkg() == nil || obj.Pkg().Path() != timePackagePath {
			return
		}
	}

	reportAtf(
		pass,
		file,
		expr.Pos(),
		"declare a named constant after imports for this fixed limit or duration",
	)
}
