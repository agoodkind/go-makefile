package staticcheck

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// OsExitOutsideMainAnalyzer flags [os.Exit] calls outside main() and
// init(). Production code should return an error up to a single
// process-level boundary that decides whether to exit.
//
// Allowed escapes:
//   - inside func main()
//   - inside func init()
//   - inside _test.go files (TestMain, etc.)
var OsExitOutsideMainAnalyzer = &analysis.Analyzer{
	Name: "os_exit_outside_main",
	Doc:  "rejects os.Exit calls outside main()/init() so failure modes return up the stack",
	Run:  runOsExitOutsideMain,
}

func runOsExitOutsideMain(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		for _, decl := range file.Decls {
			function, matched := decl.(*ast.FuncDecl)
			if !matched || function.Body == nil {
				continue
			}

			// init() is the package-init function in any package.
			// main() is only special in package main; a function named
			// main in any other package is just a regular function and
			// should not get the os.Exit exemption (laundering vector).
			if function.Name.Name == "init" {
				continue
			}

			if function.Name.Name == mainPackageName && pass.Pkg != nil &&
				pass.Pkg.Name() == mainPackageName {
				continue
			}

			ast.Inspect(
				function.Body,
				func(node ast.Node) bool {
					call, matched := node.(*ast.CallExpr)
					if !matched {
						return true
					}

					recv, name, matched := selectorName(call.Fun)
					if !matched {
						return true
					}

					if recv == "os" && name == "Exit" {
						reportAtf(
							pass,
							file,
							call.Pos(),
							"os.Exit called outside main()/init(); return error to caller instead",
						)
					}

					return true
				},
			)
		}
	}

	return nil, nil
}

// ContextTODOAnalyzer flags [context.TODO] in production code.
// Use [context.Background] at top-level entry points, otherwise thread
// [context.Context] through function signatures.
var ContextTODOAnalyzer = &analysis.Analyzer{
	Name: "context_todo_in_production",
	Doc:  "rejects context.TODO() in production code; use context.Background() or thread context",
	Run:  runContextTODO,
}

func runContextTODO(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		ast.Inspect(
			file,
			func(node ast.Node) bool {
				call, matched := node.(*ast.CallExpr)
				if !matched {
					return true
				}

				recv, name, matched := selectorName(call.Fun)
				if !matched {
					return true
				}

				if recv == contextPackagePath && name == "TODO" {
					reportAtf(
						pass,
						file,
						call.Pos(),
						"context.TODO() in production code; use context.Background() or thread context from caller",
					)
				}

				return true
			},
		)
	}

	return nil, nil
}

// TimeSleepInProductionAnalyzer flags [time.Sleep] in production code.
// Use [time.NewTimer] with select{} for cancellation, or
// [time.AfterFunc].
//
// Allowed in main packages (CLI ergonomics) and in _test.go files.
var TimeSleepInProductionAnalyzer = &analysis.Analyzer{
	Name: "time_sleep_in_production",
	Doc:  "rejects time.Sleep in production library code; use time.NewTimer + select for cancellation",
	Run:  runTimeSleepInProduction,
}

func runTimeSleepInProduction(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		if pass.Pkg != nil && pass.Pkg.Name() == mainPackageName {
			continue
		}

		ast.Inspect(
			file,
			func(node ast.Node) bool {
				call, valid := node.(*ast.CallExpr)
				if !valid {
					return true
				}

				recv, name, valid := selectorName(call.Fun)
				if !valid {
					return true
				}

				if recv == "time" && name == "Sleep" {
					reportAtf(
						pass,
						file,
						call.Pos(),
						"time.Sleep in production library code; use time.NewTimer + select for cancellation",
					)
				}

				return true
			},
		)
	}

	return nil, nil
}

// PanicInProductionAnalyzer flags panic() outside init(), test files,
// and recovery handlers.
//
// Allowed escapes:
//   - inside func init()
//   - inside _test.go files
//   - inside functions whose name starts with `Must`. This mirrors the
//     stdlib convention (regexp.MustCompile, template.Must). Such
//     functions document via their name that they panic on error.
//     They are typically called from startup contexts where panic is
//     the right behaviour because there is no recovery path.
var PanicInProductionAnalyzer = &analysis.Analyzer{
	Name: "panic_in_production",
	Doc:  "rejects panic() in production code outside init(); return error up the stack",
	Run:  runPanicInProduction,
}

func runPanicInProduction(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		for _, decl := range file.Decls {
			function, matched := decl.(*ast.FuncDecl)
			if !matched || function.Body == nil {
				continue
			}

			if function.Name.Name == "init" {
				continue
			}

			if isStdlibMustShape(pass, function) {
				continue
			}

			ast.Inspect(
				function.Body,
				func(node ast.Node) bool {
					call, valid := node.(*ast.CallExpr)
					if !valid {
						return true
					}

					ident, valid := call.Fun.(*ast.Ident)
					if !valid {
						return true
					}

					if ident.Name == panicBuiltinName {
						reportAtf(
							pass,
							file,
							call.Pos(),
							"panic() called in production code; return error up the stack",
						)
					}

					return true
				},
			)
		}
	}

	return nil, nil
}

// TimeNowOutsideClockAnalyzer flags wall-clock reads in production code.
// Real-time wall clock makes code untestable for time-sensitive logic,
// including helpers like [time.Since] and [time.Until] that call
// [time.Now] internally.
// Projects should keep their real wall-clock source in one canonical
// internal/clock package and inject that clock into time-sensitive code.
// Acceptable escapes:
//
//   - inside _test.go
//   - inside main packages (CLI startup logging)
//   - inside internal/clock packages (canonical clock source)
var TimeNowOutsideClockAnalyzer = &analysis.Analyzer{
	Name: "time_now_outside_clock",
	Doc:  "rejects wall-clock reads outside internal/clock, main packages, and tests",
	Run:  runTimeNowOutsideClock,
}

func runTimeNowOutsideClock(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if !shouldAnalyzeFile(pass, file) {
			continue
		}

		if pass.Pkg != nil && pass.Pkg.Name() == mainPackageName {
			continue
		}

		if isCanonicalClockPackage(pass) {
			continue
		}

		ast.Inspect(
			file,
			func(node ast.Node) bool {
				call, valid := node.(*ast.CallExpr)
				if !valid {
					return true
				}

				recv, name, valid := selectorName(call.Fun)
				if !valid {
					return true
				}

				if recv == "time" && isWallClockRead(name) {
					reportAtf(
						pass,
						file,
						call.Pos(),
						"time.%s() outside internal/clock; inject a clock.Clock for testability",
						name,
					)
				}

				return true
			},
		)
	}

	return nil, nil
}

func isWallClockRead(name string) bool {
	return name == "Now" || name == "Since" || name == "Until"
}

func isCanonicalClockPackage(pass *analysis.Pass) bool {
	path := packagePath(pass)

	return path == "internal/clock" || strings.HasSuffix(path, "/internal/clock")
}

// isStdlibMustShape reports whether fn matches the stdlib Must*
// convention: name starts with "Must" AND the signature does not
// return an error. Stdlib examples: [regexp.MustCompile] returns
// *Regexp; template.Must takes (T, error) and returns T. Both
// document via name and shape that on failure they panic, which is
// the pattern this carve-out is intended to permit.
//
// A function named MustOrchestrate that returns an error is not
// the stdlib pattern. It is using Must* as a label while still
// carrying error returns, which suggests the panic is being used
// as a control-flow shortcut and should be replaced with proper
// error handling.
func isStdlibMustShape(pass *analysis.Pass, function *ast.FuncDecl) bool {
	if function == nil || function.Name == nil {
		return false
	}

	if !strings.HasPrefix(function.Name.Name, "Must") {
		return false
	}

	if pass.TypesInfo == nil {
		return false
	}

	obj := pass.TypesInfo.Defs[function.Name]
	if obj == nil {
		return false
	}

	sig, matched := obj.Type().(*types.Signature)
	if !matched {
		return false
	}

	for result := range sig.Results().Variables() {
		if isErrorType(result.Type()) {
			return false
		}
	}

	return true
}
