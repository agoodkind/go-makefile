package staticcheck

import (
	"go/ast"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// SlogErrorWithoutErrAnalyzer requires structured slog error events to
// carry an `err` field.
var SlogErrorWithoutErrAnalyzer = &analysis.Analyzer{
	Name: "slog_error_without_err",
	Doc:  "requires structured slog error events to carry an err field",
	Run:  runSlogErrorWithoutErr,
}

// BannedDirectOutputAnalyzer rejects direct diagnostic writes from
// `fmt.Print*` and standard library `log` calls in production code.
var BannedDirectOutputAnalyzer = &analysis.Analyzer{
	Name: "banned_direct_output",
	Doc:  "rejects fmt.Print* and stdlib log diagnostics in production code",
	Run:  runBannedDirectOutput,
}

// HotLoopInfoLogAnalyzer rejects info-level structured logs directly
// inside loops.
var HotLoopInfoLogAnalyzer = &analysis.Analyzer{
	Name: "hot_loop_info_log",
	Doc:  "rejects info-level structured logs directly inside loops",
	Run:  runHotLoopInfoLog,
}

func runSlogErrorWithoutErr(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		ast.Inspect(
			file,
			func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || !isErrorSlogCall(call) || hasErrAttr(pass, call) {
					return true
				}

				reportAtf(
					pass,
					file,
					call.Pos(),
					"error-level slog event must include an err field",
				)

				return true
			},
		)
	}

	return nil, nil
}

func runBannedDirectOutput(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		// Files in `package main` may emit user-facing CLI output via fmt.
		// Library/internal code is still routed through slog.
		if file.Name != nil && file.Name.Name == mainPackageName {
			continue
		}

		ast.Inspect(
			file,
			func(node ast.Node) bool {
				call, valid := node.(*ast.CallExpr)
				if !valid {
					return true
				}

				receiver, name, valid := selectorName(call.Fun)
				if !valid {
					return true
				}

				if receiver == fmtPackagePath &&
					(name == "Print" || name == "Printf" || name == "Println") {
					reportAtf(
						pass,
						file,
						call.Pos(),
						"do not use fmt.%s for production diagnostics; use slog or write to an explicit user-facing writer",
						name,
					)
				}

				if receiver == "log" &&
					(strings.HasPrefix(
						name,
						"Print",
					) || strings.HasPrefix(name, "Fatal") || strings.HasPrefix(name, "Panic")) {
					reportAtf(
						pass,
						file,
						call.Pos(),
						"do not use log.%s for production diagnostics; use structured slog",
						name,
					)
				}

				return true
			},
		)
	}

	return nil, nil
}

func runHotLoopInfoLog(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		ast.Inspect(
			file,
			func(node ast.Node) bool {
				switch loop := node.(type) {
				case *ast.ForStmt:
					reportInfoLogsInLoop(pass, file, loop.Body)
				case *ast.RangeStmt:
					reportInfoLogsInLoop(pass, file, loop.Body)
				}

				return true
			},
		)
	}

	return nil, nil
}

func isErrorSlogCall(call *ast.CallExpr) bool {
	receiver, name, ok := selectorName(call.Fun)
	if !ok {
		return false
	}

	if (name == errorMethodName || name == errorContextMethodName) &&
		isLikelyLoggerReceiver(receiver) {
		return true
	}

	if name == logAttrsMethodName && isLikelyLoggerReceiver(receiver) && len(call.Args) >= 2 {
		return exprContains(call.Args[1], "LevelError")
	}

	return receiver == slogPackageName && name == logMethodName && len(call.Args) >= 2 &&
		exprContains(call.Args[1], "LevelError")
}

func hasErrAttr(pass *analysis.Pass, call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		found := false
		ast.Inspect(
			arg,
			func(node ast.Node) bool {
				if found {
					return false
				}

				if expr, ok := node.(ast.Expr); ok {
					if value, ok := stringLiteral(expr); ok && isErrKey(value) {
						found = true

						return false
					}
				}

				nested, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}

				_, name, selectorOK := selectorName(nested.Fun)
				if !selectorOK || len(nested.Args) == 0 {
					return true
				}

				if name == "Any" || name == "String" || name == "Attr" {
					if value, ok := constantString(pass, nested.Args[0]); ok && isErrKey(value) {
						found = true

						return false
					}
				}

				return true
			},
		)
		if found {
			return true
		}
	}

	return false
}

func reportInfoLogsInLoop(pass *analysis.Pass, file *ast.File, body *ast.BlockStmt) {
	if body == nil {
		return
	}

	ast.Inspect(
		body,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || !isInfoSlogCall(call) {
				return true
			}

			reportAtf(
				pass,
				file,
				call.Pos(),
				"do not emit info-level slog events directly inside loops; log state transitions or summaries",
			)

			return true
		},
	)
}

func isInfoSlogCall(call *ast.CallExpr) bool {
	receiver, name, ok := selectorName(call.Fun)
	if !ok {
		return false
	}

	if (name == infoMethodName || name == infoContextMethodName) &&
		isLikelyLoggerReceiver(receiver) {
		return true
	}

	if name == "LogAttrs" && isLikelyLoggerReceiver(receiver) && len(call.Args) >= 2 {
		return exprContains(call.Args[1], "LevelInfo")
	}

	return receiver == "slog" && name == "Log" && len(call.Args) >= 2 &&
		exprContains(call.Args[1], "LevelInfo")
}

func isLikelyLoggerReceiver(receiver string) bool {
	if receiver == "" {
		return false
	}

	lower := strings.ToLower(receiver)
	if lower == "slog" {
		return true
	}

	return strings.Contains(lower, "log")
}

func isErrKey(k string) bool {
	return k == "err" || k == "error"
}

func exprContains(expr ast.Expr, needle string) bool {
	found := false
	ast.Inspect(
		expr,
		func(node ast.Node) bool {
			if ident, ok := node.(*ast.Ident); ok && ident.Name == needle {
				found = true

				return false
			}

			if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == needle {
				found = true

				return false
			}

			return true
		},
	)

	return found
}
