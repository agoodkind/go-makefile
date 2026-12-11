package staticcheck

import (
	"go/ast"
	"go/token"

	"golang.org/x/tools/go/analysis"
)

// ThinWrapperAnalyzer flags single-statement wrapper functions whose
// only body is "return TARGET(args...)" where TARGET is a known
// constructor that golangci-lint's wrapcheck has been configured to
// ignore. The pattern hides a launderable call from wrapcheck without
// adding any logic, and was specifically observed when an agent
// invented a grpcError helper to bypass the wrapcheck finding on
// status.Errorf rather than wrap the error at the call site.
//
// Skipped for: _test.go, generated, protobuf, analyzer-self.
//
// To declare a legitimate wrapper that adds real logic, the function
// body must contain at least one statement that is NOT a forwarding
// return to one of the watched targets. A no-op log line, a default,
// a metric, or a precondition check all defeat the rule.
var ThinWrapperAnalyzer = &analysis.Analyzer{
	Name: "thin_wrapper_to_launderable_call",
	Doc: "rejects single-statement wrappers around wrapcheck-ignored constructors " +
		"(e.g. status.Error/Errorf); call the constructor directly so wrapcheck " +
		"sees the real call site",
	Run: runThinWrapper,
}

// thinWrapperWatchedTargets enumerates qualified call targets that
// wrapcheck's ignore-sigs allowlist exempts. A wrapper that only
// forwards to one of these is dead indirection.
var thinWrapperWatchedTargets = map[string]map[string]struct{}{
	"status": {
		errorMethodName:  {},
		errorfMethodName: {},
		"New":            {},
		"Newf":           {},
	},
	"errors": {
		"New":  {},
		"Wrap": {},
	},
	fmtPackagePath: {
		"Errorf": {},
	},
}

func runThinWrapper(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		for _, decl := range file.Decls {
			function, isFunction := decl.(*ast.FuncDecl)
			if !isFunction {
				continue
			}

			if function.Body == nil || len(function.Body.List) != 1 {
				continue
			}

			ret, isReturn := function.Body.List[0].(*ast.ReturnStmt)
			if !isReturn || len(ret.Results) != 1 {
				continue
			}

			call, isCall := ret.Results[0].(*ast.CallExpr)
			if !isCall {
				continue
			}

			if !isWatchedLaunderableCall(call) {
				continue
			}

			if !forwardsAllParams(function, call) {
				continue
			}

			reportAtf(
				pass,
				file,
				function.Pos(),
				"function %q is a thin wrapper around a wrapcheck-ignored constructor; "+
					"call it directly at the use site so wrapcheck sees the real call (or add "+
					"real logic to the wrapper)",
				function.Name.Name,
			)
		}
	}

	return nil, nil
}

func isWatchedLaunderableCall(call *ast.CallExpr) bool {
	sel, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector {
		return false
	}

	pkgIdent, isIdentifier := sel.X.(*ast.Ident)
	if !isIdentifier {
		return false
	}

	names, watchesPackage := thinWrapperWatchedTargets[pkgIdent.Name]
	if !watchesPackage {
		return false
	}

	_, watchesCall := names[sel.Sel.Name]

	return watchesCall
}

// forwardsAllParams returns true when every argument to the wrapped
// call is either a direct parameter ident from the enclosing function
// or a variadic spread of one. This is the signature of a pure
// pass-through wrapper. A wrapper that constructs literals, computes
// a value, or reorders args fails this check and is left alone.
func forwardsAllParams(fn *ast.FuncDecl, call *ast.CallExpr) bool {
	paramNames := collectParamNames(fn.Type.Params)
	if len(paramNames) == 0 {
		return false
	}

	if len(call.Args) != len(paramNames) {
		return false
	}

	for index, arg := range call.Args {
		ident, ok := unwrapVariadic(arg, call.Ellipsis, index == len(call.Args)-1)
		if !ok {
			return false
		}

		if ident.Name != paramNames[index] {
			return false
		}
	}

	return true
}

func collectParamNames(fields *ast.FieldList) []string {
	if fields == nil {
		return nil
	}

	var names []string

	for _, field := range fields.List {
		if len(field.Names) == 0 {
			return nil
		}

		for _, name := range field.Names {
			names = append(names, name.Name)
		}
	}

	return names
}

func unwrapVariadic(arg ast.Expr, ellipsis token.Pos, isLast bool) (*ast.Ident, bool) {
	if isLast && ellipsis.IsValid() {
		ident, ok := arg.(*ast.Ident)

		return ident, ok
	}

	ident, ok := arg.(*ast.Ident)

	return ident, ok
}
