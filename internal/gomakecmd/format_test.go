package gomakecmd_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMakeFmtAppliesSourceRules formats a real consumer and preserves short calls.
func TestMakeFmtAppliesSourceRules(t *testing.T) {
	t.Parallel()

	consumer := newConsumerRepository(t, beforeNoticeDate)
	settings, err := os.ReadFile(filepath.Join("testdata", "format.yml"))
	if err != nil {
		t.Fatal(err)
	}

	writeConsumerFile(t, consumer, ".make/format.yml", string(settings))
	writeConsumerFile(
		t,
		consumer,
		"widget/widget.go",
		`package widget

func sum(first, second int) int { return first + second }
func message(first, second, third string) {}
func Double(value int) int { return sum(
value, value,
) }
func Long() { message("the first argument contains enough text to make this call exceed the configured width", "second argument", "third argument") }
func Apply(value int, callback func(int) int) int {
if value < 0 { return 0 }
return callback(value)
}
`,
	)
	arguments := []string{
		"fmt",
		"GOLANGCI_LINT_FLAGS=-c .make/format.yml",
		"GOLANGCI_FMT_FILES=widget/widget.go",
	}
	output, err := runConsumerMake(consumer, arguments...)
	if err != nil {
		t.Fatalf("format consumer: %v\n%s", err, output)
	}

	formatted := readConsumerFile(t, consumer, "widget/widget.go")
	if !strings.Contains(formatted, "return sum(value, value)") ||
		!strings.Contains(formatted, "\n\t\t\"second argument\",\n\t\t\"third argument\",\n") {
		t.Fatalf("argument layout was not applied:\n%s", formatted)
	}

	if !strings.Contains(formatted, "\n\t}\n\n\treturn callback(value)") {
		t.Fatalf("whitespace fixes were not applied:\n%s", formatted)
	}

	output, err = runConsumerMake(consumer, arguments...)
	if err != nil || readConsumerFile(t, consumer, "widget/widget.go") != formatted {
		t.Fatalf("second formatting run was not stable: %v\n%s", err, output)
	}
}

// TestMakeFixChangesOnlyNewCode keeps findings that the base branch contains.
func TestMakeFixChangesOnlyNewCode(t *testing.T) {
	t.Parallel()

	const (
		existing = "package widget\n\nfunc Old(value int) int {\n\tvalue++\n\tvalue++\n\treturn value\n}\n"
		added    = "\nfunc New(value int) int {\n\tvalue--\n\tvalue--\n\treturn value\n}\n"
	)

	consumer := newConsumerRepository(t, beforeNoticeDate)
	writeConsumerFile(
		t,
		consumer,
		".make/fix.yml",
		"version: \"2\"\nlinters:\n  default: none\n  enable:\n    - nlreturn\n    - mnd\n",
	)
	writeConsumerFile(t, consumer, "widget/counter.go", existing)
	runConsumerGit(t, consumer, beforeNoticeDate, "add", ".")
	runConsumerGit(t, consumer, beforeNoticeDate, "commit", "--quiet", "--message", "add counter")
	runConsumerGit(t, consumer, beforeNoticeDate, "switch", "--quiet", "--create", "feature")
	writeConsumerFile(t, consumer, "widget/counter.go", existing+added)
	// A new file has a finding that golangci-lint cannot fix.
	writeConsumerFile(
		t,
		consumer,
		"widget/limit.go",
		"package widget\n\nfunc Over(value int) bool {\n\treturn value > 37\n}\n",
	)

	output, err := runConsumerMake(
		consumer,
		"fix",
		"FIX_BASE=main",
		"GOLANGCI_LINT_FLAGS=-c .make/fix.yml",
	)
	if err != nil {
		t.Fatalf("fix consumer: %v\n%s", err, output)
	}

	fixed := readConsumerFile(t, consumer, "widget/counter.go")
	if !strings.Contains(fixed, "value--\n\n\treturn value") {
		t.Fatalf("new code was not fixed:\n%s\n%s", fixed, output)
	}

	if !strings.HasPrefix(fixed, existing) {
		t.Fatalf("existing code changed:\n%s", fixed)
	}

	if !strings.Contains(output, "limit.go") {
		t.Fatalf("output does not list the remaining finding:\n%s", output)
	}
}
