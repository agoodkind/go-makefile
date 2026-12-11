package staticcheck

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"

	"goodkind.io/go-makefile/staticcheck/internal/docstructure"
)

// DocStructureAnalyzer checks the layout of exported function and
// method comments.
//
// The analyzer requires a summary paragraph, a separate explanation, and a
// concrete example or layout. A concrete prose scenario, a bulleted scenario
// list, a data layout, or a Go code snippet with concrete values and an
// observable outcome satisfies the example requirement.
//
// Run this check by itself with:
//
//	staticcheck-extra -doc_structure ./...
var DocStructureAnalyzer = &analysis.Analyzer{
	Name: "doc_structure",
	Doc:  "require an introduction, explanation, and a concrete prose, list, layout, or code example",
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

			if diagnostic := docstructure.Diagnostic(function); diagnostic != "" {
				pass.Reportf(function.Doc.Pos(), "doc_structure: %s", diagnostic)
			}
		}
	}

	return nil, nil
}
