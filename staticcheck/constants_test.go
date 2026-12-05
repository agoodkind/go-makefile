package staticcheck_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"goodkind.io/go-makefile/staticcheck"
)

func TestStringConstants(t *testing.T) {
	t.Parallel()

	dir, cleanup, err := analysistest.WriteFiles(map[string]string{
		"consumer/config.go": `package consumer
import env "os"
const key = "SERVICE_MODE"
var initial = env.Getenv(key)
const late = "late" // want "declare string constant late after imports"

func read(dynamic string) {
	const local = "MODE" // want "declare string constant local after imports"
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

	analysistest.Run(t, dir, staticcheck.StringConstantsAnalyzer, "consumer")
}
