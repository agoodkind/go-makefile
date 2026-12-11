package gomakecmd_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const qualityHelpLine = "Run make help-examples to list rules, or make help-examples RULE=<rule> to see good and bad examples."

const qualityExampleSource = `package widget

import "os"

func remove() {
	os.Remove("missing")
}

// Lookup checks whether the key exists.
//
// An empty key does not exist.
//
// Example:
//
//     Lookup("")
func Lookup(key string) bool { return key != "" }
`

func TestMakeQualityHelpAfterAllFindings(t *testing.T) {
	t.Parallel()

	consumer := newConsumerRepository(t, afterNoticeDate)
	writeConsumerFile(t, consumer, "widget/quality.go", qualityExampleSource)
	const analyzer = "STATICCHECK_EXTRA_FLAGS=-doc_structure"
	const docFinding = "doc_structure: show an example result"
	const oldStructureFinding = "doc_structure: add an introduction"
	const lintFlags = "GOLANGCI_LINT_RUN_FLAGS=-c .make/golangci.yml --enable-only=errcheck"

	output, err := runConsumerMake(
		consumer,
		"staticcheck-extra",
		analyzer,
		"GO_MK_PLATFORMS=linux/amd64 freebsd/amd64",
	)
	if err == nil || strings.Count(output, docFinding) != 2 {
		t.Fatalf(
			"staticcheck-extra did not reject the example on both platforms: %v\n%s",
			err,
			output,
		)
	}

	assertQualityHelpAfter(t, output, docFinding)

	output, err = runConsumerMake(
		consumer,
		"lint-files",
		analyzer,
		lintFlags,
		"LINT_FILES=widget/quality.go",
	)
	if err == nil {
		t.Fatalf("lint-files accepted the violations:\n%s", output)
	}

	assertQualityHelpAfter(t, output, "(errcheck)", docFinding)
	if strings.Contains(output, oldStructureFinding) {
		t.Fatalf("the example has the required comment sections:\n%s", output)
	}

	runConsumerGit(t, consumer, afterNoticeDate, "add", "widget/quality.go")
	output, err = runConsumerMake(consumer, "lint-diff", analyzer, lintFlags)
	if err == nil {
		t.Fatalf("lint-diff accepted the staged violations:\n%s", output)
	}

	assertQualityHelpAfter(t, output, "(errcheck)", docFinding)

	accepted := strings.Replace(qualityExampleSource, `Lookup("")`, `Lookup("") == false`, 1)
	writeConsumerFile(t, consumer, "widget/quality.go", accepted)
	output, err = runConsumerMake(consumer, "staticcheck-extra", analyzer)
	if err != nil || strings.Contains(output, qualityHelpLine) {
		t.Fatalf(
			"staticcheck-extra rejected the example that shows the result: %v\n%s",
			err,
			output,
		)
	}

	output, err = runConsumerMake(
		consumer,
		"staticcheck-extra",
		"STATICCHECK_EXTRA_FLAGS=-missing_quality_analyzer",
	)
	if err == nil || !strings.Contains(output, "does not support requested flags") ||
		strings.Contains(output, qualityHelpLine) {
		t.Fatalf("staticcheck-extra did not report a tool failure on its own: %v\n%s", err, output)
	}

	output, err = runConsumerMake(
		consumer,
		"lint-golangci",
		"GOLANGCI_LINT_TARGETS=./widget",
		"GOLANGCI_LINT_RUN_FLAGS=-c .make/golangci.yml --enable-only=unused",
	)
	if err != nil || !strings.Contains(output, "(unused)") ||
		strings.Contains(output, qualityHelpLine) {
		t.Fatalf("lint-golangci did not report its finding as advisory: %v\n%s", err, output)
	}
}

func assertQualityHelpAfter(t *testing.T, output string, findings ...string) {
	t.Helper()

	if strings.Count(output, qualityHelpLine) != 1 {
		t.Fatalf("want one rule help line:\n%s", output)
	}

	for _, finding := range findings {
		location := strings.LastIndex(output, finding)
		if location < 0 || location >= strings.Index(output, qualityHelpLine) {
			t.Fatalf("want %q before the rule help line:\n%s", finding, output)
		}
	}
}

func TestDocStructureHelpExamplesMatchAnalyzer(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile(filepath.Join("help_examples", "custom.json"))
	if err != nil {
		t.Fatalf("read custom rule catalog: %v", err)
	}

	var entries []struct {
		Tool    string `json:"tool"`
		ID      string `json:"id"`
		Summary string `json:"summary"`
		Bad     string `json:"bad"`
		Good    string `json:"good"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("decode custom rule catalog: %v", err)
	}

	var badSource, goodSource string
	for _, entry := range entries {
		if entry.Tool == "staticcheck-extra" && entry.ID == "doc_structure" {
			badSource = entry.Bad
			goodSource = entry.Good

			break
		}
	}

	if badSource == "" || goodSource == "" {
		t.Fatal("staticcheck-extra/doc_structure is missing from custom.json")
	}

	consumer := newConsumerRepository(t, afterNoticeDate)
	helpOutput, err := runConsumerMake(
		consumer,
		"help-examples",
		"RULE=staticcheck-extra/doc_structure",
	)
	if err != nil || !strings.Contains(helpOutput, "[::1]:8080") ||
		!strings.Contains(helpOutput, `Cache {"color": "blue"}`) ||
		!strings.Contains(helpOutput, "Serve(ctx, listener, handler") {
		t.Fatalf(
			"help-examples did not print the updated doc_structure catalog: %v\n%s",
			err,
			helpOutput,
		)
	}

	writeConsumerFile(t, consumer, "example/example.go", badSource+"\n")
	badOutput, err := runConsumerMake(
		consumer,
		"staticcheck-extra",
		"STATICCHECK_EXTRA_FLAGS=-doc_structure",
		"STATICCHECK_EXTRA_TEST_FLAGS=",
	)
	if err == nil || !strings.Contains(badOutput, "doc_structure: use concrete values") {
		t.Fatalf("doc_structure did not reject the catalog bad example: %v\n%s", err, badOutput)
	}

	writeConsumerFile(t, consumer, "example/example.go", goodSource+"\n")
	goodOutput, err := runConsumerMake(
		consumer,
		"staticcheck-extra",
		"STATICCHECK_EXTRA_FLAGS=-doc_structure",
		"STATICCHECK_EXTRA_TEST_FLAGS=",
	)
	if err != nil {
		t.Fatalf("doc_structure rejected the catalog good example: %v\n%s", err, goodOutput)
	}
}
