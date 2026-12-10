package staticcheck_test

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"goodkind.io/go-makefile/staticcheck"
)

func TestRTAThrowawayRegistrationFlagsBypass(t *testing.T) {
	t.Parallel()

	source := `package supervisor

type fakeServer struct{}

func NewServer() *fakeServer { return &fakeServer{} }

func RegisterClydeServiceServer(s *fakeServer, impl interface{}) {}

type relay struct{}

func newSupervisorRelayComponents() *relay {
	r := &relay{}
	grpcServer := NewServer()
	RegisterClydeServiceServer(grpcServer, r)
	return r
}
`
	diags := runAnalyzerOnSource(
		t,
		staticcheck.RTAThrowawayRegistrationAnalyzer,
		"supervisor.go",
		source,
	)
	wantOnce(t, diags, "[RTA003]", "grpcServer")
}

func TestRTAThrowawayRegistrationAcceptsServedServer(t *testing.T) {
	t.Parallel()

	source := `package supervisor

type fakeServer struct{}

func NewServer() *fakeServer { return &fakeServer{} }

func (s *fakeServer) Serve() error { return nil }

func RegisterClydeServiceServer(s *fakeServer, impl interface{}) {}

type relay struct{}

func runRealServer() error {
	r := &relay{}
	grpcServer := NewServer()
	RegisterClydeServiceServer(grpcServer, r)
	return grpcServer.Serve()
}
`
	diags := runAnalyzerOnSource(
		t,
		staticcheck.RTAThrowawayRegistrationAnalyzer,
		"supervisor.go",
		source,
	)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics for served server, got %d: %v", len(diags), diags)
	}
}

func TestRTAThrowawayRegistrationAcceptsReturnedServer(t *testing.T) {
	t.Parallel()

	source := `package supervisor

type fakeServer struct{}

func NewServer() *fakeServer { return &fakeServer{} }

func RegisterClydeServiceServer(s *fakeServer, impl interface{}) {}

type relay struct{}

func buildServer(r *relay) *fakeServer {
	grpcServer := NewServer()
	RegisterClydeServiceServer(grpcServer, r)
	return grpcServer
}
`
	diags := runAnalyzerOnSource(
		t,
		staticcheck.RTAThrowawayRegistrationAnalyzer,
		"supervisor.go",
		source,
	)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics when server is returned, got %d: %v", len(diags), diags)
	}
}

func wantOnce(t *testing.T, diags []analysis.Diagnostic, mustContain ...string) {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("expected exactly 1 diagnostic, got %d: %v", len(diags), diags)
	}

	for _, needle := range mustContain {
		if !strings.Contains(diags[0].Message, needle) {
			t.Fatalf("diagnostic %q missing substring %q", diags[0].Message, needle)
		}
	}
}
