package staticcheck_test

import (
	"testing"

	"goodkind.io/go-makefile/staticcheck"
)

func TestTimeNowOutsideClockAllowsInternalClockPackage(t *testing.T) {
	t.Parallel()

	source := `package clock

import "time"

func Now() time.Time {
	return time.Now()
}

func Since(t time.Time) time.Duration {
	return time.Since(t)
}

func Until(t time.Time) time.Duration {
	return time.Until(t)
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.TimeNowOutsideClockAnalyzer,
		"example.com/app/internal/clock",
		"clock.go",
		source,
	)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics in internal/clock, got %d: %v", len(diags), diags)
	}
}

func TestTimeNowOutsideClockFlagsLibraryPackage(t *testing.T) {
	t.Parallel()

	source := `package service

import "time"

func Now() time.Time {
	return time.Now()
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.TimeNowOutsideClockAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantOnce(t, diags, "time.Now() outside internal/clock")
}

func TestTimeNowOutsideClockFlagsSinceInLibraryPackage(t *testing.T) {
	t.Parallel()

	source := `package service

import "time"

func Elapsed(t time.Time) time.Duration {
	return time.Since(t)
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.TimeNowOutsideClockAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantOnce(t, diags, "time.Since() outside internal/clock")
}

func TestTimeNowOutsideClockFlagsUntilInLibraryPackage(t *testing.T) {
	t.Parallel()

	source := `package service

import "time"

func Remaining(t time.Time) time.Duration {
	return time.Until(t)
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.TimeNowOutsideClockAnalyzer,
		"example.com/app/internal/service",
		"service.go",
		source,
	)
	wantOnce(t, diags, "time.Until() outside internal/clock")
}

func TestTimeNowOutsideClockAllowsMainPackage(t *testing.T) {
	t.Parallel()

	source := `package main

import "time"

func main() {
	_ = time.Now()
	_ = time.Since(time.Time{})
	_ = time.Until(time.Time{})
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.TimeNowOutsideClockAnalyzer,
		"example.com/app/cmd/app",
		"main.go",
		source,
	)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics in main package, got %d: %v", len(diags), diags)
	}
}

func TestTimeNowOutsideClockSkipsTestFiles(t *testing.T) {
	t.Parallel()

	source := `package service

import "time"
import "testing"

func TestNow(t *testing.T) {
	_ = time.Now()
	_ = time.Since(time.Time{})
	_ = time.Until(time.Time{})
}
`
	diags := runAnalyzerOnFixture(
		t,
		staticcheck.TimeNowOutsideClockAnalyzer,
		"example.com/app/internal/service",
		"service_test.go",
		source,
	)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics in test file, got %d: %v", len(diags), diags)
	}
}
