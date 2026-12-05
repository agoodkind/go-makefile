package staticcheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"

	"goodkind.io/go-makefile/staticcheck"
)

func TestFixedConstants(t *testing.T) {
	t.Parallel()

	dir, cleanup, err := analysistest.WriteFiles(map[string]string{
		"consumer/config.go": `package consumer
import env "os"
import "time"
import "context"
const retryLimit = 3
const requestTimeout = 5 * time.Second
const key = "SERVICE_MODE"
var initial = env.Getenv(key)
const late = "late" // want "declare constant late after imports"

func exercise(ctx context.Context, dynamic time.Duration) {
    for attempt := range retryLimit { _ = attempt }
    for range 3 {} // want "named constant after imports"
    for i := 0; i < 4; i++ {} // want "named constant after imports"
    ctx, cancel := context.WithTimeout(ctx, 5*time.Second) // want "named constant after imports"
    defer cancel()
    _, cancel = context.WithTimeout(ctx, dynamic)
    defer cancel()
    _, cancel = context.WithTimeout(ctx, requestTimeout)
    defer cancel()
    settings := struct{ MaxRetries int }{MaxRetries: 1} // want "named constant after imports"
    settings.MaxRetries = 2 // want "named constant after imports"
    const later = 3 // want "declare constant later after imports"
    settings.MaxRetries = later
}

type options struct{ Workers int }
type otherOptions struct{ Anything int }
func send(anything ...int) {}
func renamed(value int) {}
func arbitrary(n int, jobs []int) {
    send(n, 3) // want "named constant after imports"
    renamed(3) // want "named constant after imports"
    _ = options{Workers: 8} // want "named constant after imports"
    _ = otherOptions{Anything: 8} // want "named constant after imports"
    _ = options{16} // want "named constant after imports"
    _ = make(chan int, 256) // want "named constant after imports"
    for n > 0 && (12 != n) { break } // want "named constant after imports" "named constant after imports"
    _ = jobs[0]
    _ = map[int]int{0: 1}
    send(n)
    renamed(retryLimit)
    _ = options{n}
    _ = int64(2)
}

func read(dynamic string) {
	const local = "MODE" // want "declare constant local after imports"
	env.LookupEnv(local)
	env.Getenv("DIRECT") // want "use a named string constant"
	env.Setenv("PREFIX_" + "MODE", dynamic) // want "use a named string constant"
	env.Unsetenv(dynamic)
	env.Setenv(key, "value")
}
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	analysistest.Run(t, dir, staticcheck.FixedConstantsAnalyzer, "consumer")
}

func TestFixedConstantsWithIncompleteTypeInfo(t *testing.T) {
	t.Parallel()

	files := token.NewFileSet()
	file, err := parser.ParseFile(
		files,
		"env.go",
		`package os
func Getenv() {}
func check() {
	Getenv()
	_ = struct{}{}
}
`,
		parser.SkipObjectResolution,
	)
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{Uses: make(map[*ast.Ident]types.Object)}
	var config types.Config
	pkg, err := config.Check("os", files, []*ast.File{file}, info)
	if err != nil {
		t.Fatal(err)
	}

	analyzer := staticcheck.FixedConstantsAnalyzer
	_, err = analyzer.Run(&analysis.Pass{
		Analyzer:  analyzer,
		Fset:      files,
		Files:     []*ast.File{file},
		Pkg:       pkg,
		TypesInfo: info,
		Report: func(diagnostic analysis.Diagnostic) {
			t.Errorf("unexpected diagnostic: %s", diagnostic.Message)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}
