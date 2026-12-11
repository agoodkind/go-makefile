package staticcheck_test

import (
	"testing"

	"goodkind.io/go-makefile/staticcheck"
)

func TestLifecycleNoopCloserFlagsEmptyBody(t *testing.T) {
	t.Parallel()

	source := `package ui

type noopCloser struct{}

func (noopCloser) Close(reason string) error { return nil }
`
	diags := runAnalyzerOnSource(t, staticcheck.LifecycleNoopCloserAnalyzer, "app.go", source)
	wantOnce(t, diags, "[LIFECYCLE001]", "noopCloser")
}

func TestLifecycleNoopCloserAcceptsNamedCancel(t *testing.T) {
	t.Parallel()

	source := `package ui

type ctxCloser struct {
	cancel func()
}

func (c *ctxCloser) Close(reason string) error {
	c.cancel()
	return nil
}
`
	diags := runAnalyzerOnSource(t, staticcheck.LifecycleNoopCloserAnalyzer, "app.go", source)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics when cancel is called, got %d: %v", len(diags), diags)
	}
}

func TestLifecycleNoopCloserSkipsAllowlist(t *testing.T) {
	t.Parallel()

	source := `package mitm

type mitmHTTPCloser struct{}

func (mitmHTTPCloser) Close(reason string) error { return nil }
`
	diags := runAnalyzerOnSource(
		t,
		staticcheck.LifecycleNoopCloserAnalyzer,
		"mitm.go",
		source,
		analyzerFlag{"allowlist", "example.com/sample.mitmHTTPCloser"},
	)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics for allowlisted type, got %d: %v", len(diags), diags)
	}
}
