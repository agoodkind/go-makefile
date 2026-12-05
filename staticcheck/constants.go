package staticcheck

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

// StringConstantsAnalyzer checks string constants and fixed environment keys.
var StringConstantsAnalyzer = &analysis.Analyzer{
	Name: "stringconstants",
	Doc:  "declare string constants after imports and use them for fixed environment variable names",
	Run:  runStringConstants,
}

func runStringConstants(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		// Skip the leading import and constant declarations. Inspect every later
		// declaration, including constant declarations inside function bodies.
		leading := true

		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if leading && ok && (gen.Tok == token.IMPORT || gen.Tok == token.CONST) {
				continue
			}

			leading = false
			ast.Inspect(
				decl,
				func(node ast.Node) bool {
					switch node := node.(type) {
					case *ast.GenDecl:
						checkStringDeclaration(pass, file, node)
					case *ast.CallExpr:
						checkEnvironmentKey(pass, file, node)
					}

					return true
				},
			)
		}
	}

	return nil, nil
}

func checkStringDeclaration(pass *analysis.Pass, file *ast.File, decl *ast.GenDecl) {
	if decl.Tok != token.CONST {
		return
	}

	for _, spec := range decl.Specs {
		values, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}

		for _, name := range values.Names {
			obj, ok := pass.TypesInfo.Defs[name].(*types.Const)
			if ok && obj.Val().Kind() == constant.String {
				reportAtf(
					pass,
					file,
					name.Pos(),
					"declare string constant %s after imports, before other declarations",
					name.Name,
				)
			}
		}
	}
}

func checkEnvironmentKey(pass *analysis.Pass, file *ast.File, call *ast.CallExpr) {
	function, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
	if !ok || function.Pkg() == nil ||
		(function.Pkg().Path() != osPackagePath && function.Pkg().Path() != "syscall") {
		return
	}

	switch function.Name() {
	case "Getenv", "LookupEnv", "Setenv", "Unsetenv":
	default:
		return
	}

	key := ast.Unparen(call.Args[0])
	if pass.TypesInfo.Types[key].Value == nil {
		return
	}

	switch key.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		// The declaration check covers the position of local and package constants.
		return
	}

	reportAtf(
		pass,
		file,
		key.Pos(),
		"use a named string constant for the environment variable name",
	)
}
