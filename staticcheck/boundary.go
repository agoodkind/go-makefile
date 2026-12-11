package staticcheck

import (
	"go/ast"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// MissingBoundaryLogAnalyzer requires structured logging at process,
// request, external-call, and state-mutation boundaries.
var MissingBoundaryLogAnalyzer = &analysis.Analyzer{
	Name: "missing_boundary_log",
	Doc:  "requires structured logging at process, request, external-call, and state-mutation boundaries",
	Run:  runMissingBoundaryLog,
}

func runMissingBoundaryLog(pass *analysis.Pass) (any, error) {
	if isStaticcheckPackage(pass) {
		return nil, nil
	}

	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		for _, decl := range file.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Body == nil || !isBoundaryFunction(function) {
				continue
			}

			if !functionHasBoundaryLog(function) {
				reportAtf(
					pass,
					file,
					function.Pos(),
					"boundary function must emit at least one structured slog event",
				)
			}
		}
	}

	return nil, nil
}

// isBoundaryFunction reports true for functions that sit on a documented
// boundary: process entrypoints (main), inbound HTTP handlers identified by
// the canonical (ResponseWriter, *Request) signature, and any function whose
// body crosses an external-call boundary (exec, http.Serve, os file
// mutation). Each kind requires a structured log line per the
// missing_boundary_log analyzer doc; without one we fail the gate.
func isBoundaryFunction(function *ast.FuncDecl) bool {
	if function.Name.Name == mainPackageName {
		return true
	}

	if hasHTTPHandlerSignature(function) {
		return true
	}

	if functionHasExternalBoundary(function) {
		return true
	}

	return false
}

func hasHTTPHandlerSignature(function *ast.FuncDecl) bool {
	if function.Type == nil || function.Type.Params == nil || len(function.Type.Params.List) != 2 {
		return false
	}

	first := exprContainsText(function.Type.Params.List[0].Type, "ResponseWriter")
	second := exprContainsText(function.Type.Params.List[1].Type, "Request")

	return first && second
}

func functionHasExternalBoundary(fn *ast.FuncDecl) bool {
	found := false
	inspectFunc(
		fn,
		func(node ast.Node) bool {
			call, valid := node.(*ast.CallExpr)
			if !valid {
				return true
			}

			receiver, name, valid := selectorName(call.Fun)
			if !valid {
				return true
			}

			if receiver == "exec" && strings.HasPrefix(name, "Command") {
				found = true

				return false
			}

			if receiver == "http" && (name == listenAndServeMethodName || name == serveMethodName) {
				found = true

				return false
			}

			if receiver == "os" &&
				(strings.HasPrefix(name, "Write") || strings.HasPrefix(
					name,
					"Create",
				) || strings.HasPrefix(name, "Remove") || strings.HasPrefix(name, "Rename")) {
				found = true

				return false
			}

			return true
		},
	)

	return found
}

func functionHasBoundaryLog(fn *ast.FuncDecl) bool {
	found := false
	inspectFunc(
		fn,
		func(node ast.Node) bool {
			call, valid := node.(*ast.CallExpr)
			if !valid {
				return true
			}

			_, name, valid := selectorName(call.Fun)
			if !valid {
				return true
			}

			switch name {
			case debugMethodName,
				debugContextMethodName,
				infoMethodName,
				infoContextMethodName,
				warnMethodName,
				warnContextMethodName,
				errorMethodName,
				errorContextMethodName,
				logMethodName,
				logAttrsMethodName:
				found = true

				return false
			default:
				return true
			}
		},
	)

	return found
}

func exprContainsText(expr ast.Expr, text string) bool {
	found := false
	ast.Inspect(
		expr,
		func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok && strings.Contains(ident.Name, text) {
				found = true

				return false
			}

			if selector, ok := node.(*ast.SelectorExpr); ok &&
				strings.Contains(selector.Sel.Name, text) {
				found = true

				return false
			}

			return true
		},
	)

	return found
}
