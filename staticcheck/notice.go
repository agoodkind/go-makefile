package staticcheck

import (
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"strings"
)

const docCodeScope = "doc_structure:[[:space:]]replace[[:space:]]the[[:space:]]Go[[:space:]]code"

// NoticeCandidate reports whether a platform file needs package analysis.
//
// Only skip a file when its syntax rules out a finding in this scope.
// Unknown scopes and unreadable files require full analysis.
//
// Example results:
//
//   - A Linux file that reads an environment variable returns true for
//     env_key_constants.
//   - A file with only a package declaration returns false for that scope.
func NoticeCandidate(scope, path string) bool {
	var candidate func(*ast.File) bool

	switch scope {
	case "env_key_constants:":
		candidate = envKeyCandidate
	case docCodeScope:
		candidate = docCodeCandidate
	default:
		return true
	}

	if isTestFile(path) {
		return false
	}

	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
	if err != nil {
		slog.Warn("use full notice analysis after parse failure", "path", path, "err", err)

		return true
	}

	return candidate(file)
}

// A finding can point to a call or to a constant below a function.
func envKeyCandidate(file *ast.File) bool {
	first := firstEnvKeyFunction(file)

	for node := range ast.Preorder(file) {
		switch item := node.(type) {
		case *ast.Ident:
			if envKeyFunction(item.Name) {
				return true
			}
		case *ast.GenDecl:
			if item.Tok == token.CONST && first.IsValid() && item.Pos() > first {
				return true
			}
		}
	}

	return false
}

func docCodeCandidate(file *ast.File) bool {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || !function.Name.IsExported() || function.Doc == nil {
			continue
		}

		if strings.HasPrefix(docStructureDiagnostic(function), "replace the Go code") {
			return true
		}
	}

	return false
}
