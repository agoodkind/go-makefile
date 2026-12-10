package staticcheck

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

const repeatedEnvKeyCount = 2

// EnvKeyConstantsAnalyzer checks repeated environment keys in a Go package.
//
// Each repeated key uses one named constant before the first function in its
// declaring file. A package can also reuse a constant from a dependency.
//
// For example, a mode check can use the same key for reads and writes.
//
//	const modeEnv = "APP_MODE"
//	// Effect: os.Getenv(modeEnv) and os.Setenv(modeEnv, "debug") use APP_MODE.
var EnvKeyConstantsAnalyzer = &analysis.Analyzer{
	Name: "env_key_constants",
	Doc:  "require one package constant above functions for each repeated environment key",
	Run:  runEnvKeyConstants,
}

type envKeyUse struct {
	key      string
	position token.Pos
	name     *types.Const
}

func runEnvKeyConstants(pass *analysis.Pass) (any, error) {
	var uses []envKeyUse
	firstFunctions := make(map[*token.File]token.Pos)

	for _, file := range pass.Files {
		path := fileName(pass, file.Pos())
		if isTestFile(path) || isGeneratedFile(file, path) || isGeneratedTestMainFile(file, path) {
			continue
		}

		firstFunctions[pass.Fset.File(file.Pos())] = firstEnvKeyFunction(file)
		uses = append(uses, collectEnvKeyUses(pass.TypesInfo, file)...)
	}

	reportEnvKeyConstants(pass, uses, firstFunctions)

	return nil, nil
}

func firstEnvKeyFunction(file *ast.File) token.Pos {
	for _, declaration := range file.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok {
			return function.Pos()
		}
	}

	return token.NoPos
}

func collectEnvKeyUses(info *types.Info, file *ast.File) []envKeyUse {
	var uses []envKeyUse

	for node := range ast.Preorder(file) {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 || !isEnvKeyCall(info, call) {
			continue
		}

		argument := ast.Unparen(call.Args[0])
		value := info.Types[argument].Value
		if value == nil || value.Kind() != constant.String {
			continue
		}

		uses = append(
			uses,
			envKeyUse{
				key:      constant.StringVal(value),
				position: argument.Pos(),
				name:     namedEnvKey(info, argument),
			},
		)
	}

	return uses
}

func isEnvKeyCall(info *types.Info, call *ast.CallExpr) bool {
	function := typeutil.StaticCallee(info, call)
	if function == nil || function.Pkg() == nil {
		return false
	}

	switch function.Pkg().Path() {
	case "os", "syscall":
		switch function.Name() {
		case "Getenv", "LookupEnv", "Setenv", "Unsetenv":
			return true
		}
	}

	return false
}

func namedEnvKey(info *types.Info, argument ast.Expr) *types.Const {
	var identifier *ast.Ident

	switch expression := argument.(type) {
	case *ast.Ident:
		identifier = expression
	case *ast.SelectorExpr:
		identifier = expression.Sel
	}

	name, _ := info.Uses[identifier].(*types.Const)

	return name
}

func reportEnvKeyConstants(
	pass *analysis.Pass,
	uses []envKeyUse,
	firstFunctions map[*token.File]token.Pos,
) {
	counts := make(map[string]int)
	preferred := make(map[string]*types.Const)

	for _, use := range uses {
		counts[use.key]++
		if preferred[use.key] == nil && envKeyAtTop(pass, use.name, firstFunctions) {
			preferred[use.key] = use.name
		}
	}

	reported := make(map[*types.Const]bool)

	for _, use := range uses {
		if counts[use.key] < repeatedEnvKeyCount {
			continue
		}

		target := preferred[use.key]
		if target != nil {
			if use.name != target {
				pass.Reportf(
					use.position,
					"env_key_constants: reuse %s for environment key %q",
					target.Name(),
					use.key,
				)
			}

			continue
		}

		if use.name == nil {
			pass.Reportf(
				use.position,
				"env_key_constants: declare one package constant above functions for environment key %q",
				use.key,
			)

			continue
		}

		if !reported[use.name] {
			pass.Reportf(
				use.name.Pos(),
				"env_key_constants: move %s above functions as a package constant for environment key %q",
				use.name.Name(),
				use.key,
			)
			reported[use.name] = true
		}
	}
}

func envKeyAtTop(
	pass *analysis.Pass,
	name *types.Const,
	firstFunctions map[*token.File]token.Pos,
) bool {
	if name == nil || name.Pkg() == nil || name.Parent() != name.Pkg().Scope() {
		return false
	}

	if name.Pkg() != pass.Pkg {
		return true
	}

	first := firstFunctions[pass.Fset.File(name.Pos())]

	return first == token.NoPos || name.Pos() < first
}
