package releaseverify

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"goodkind.io/go-makefile/selfupdate"
)

func TestVerifyBinariesRetriesUntilSuccess(t *testing.T) {
	t.Parallel()

	calls := 0
	sleeps := 0

	var (
		stdout bytes.Buffer
		stderr bytes.Buffer
	)

	err := verifyBinariesWith(
		context.Background(),
		VerifyConfig{
			Repo:       "agoodkind/send-email",
			Tag:        "20261228-1-abc",
			Binaries:   []string{"send-email"},
			Attempts:   3,
			RetryDelay: time.Millisecond,
		},
		&stdout,
		&stderr,
		func(_ context.Context, _ selfupdate.Options, _ string) error {
			calls++
			if calls < 2 {
				return errors.New("asset propagating")
			}

			return nil
		},
		func(_ context.Context, _ time.Duration) error {
			sleeps++

			return nil
		},
	)
	if err != nil {
		t.Fatalf("verifyBinariesWith() error = %v", err)
	}

	if calls != 2 || sleeps != 1 {
		t.Fatalf("calls = %d, sleeps = %d, want 2 and 1", calls, sleeps)
	}
}

func TestVerifyBinariesFailsAfterMaxAttempts(t *testing.T) {
	t.Parallel()

	calls := 0

	var (
		stdout bytes.Buffer
		stderr bytes.Buffer
	)

	err := verifyBinariesWith(
		context.Background(),
		VerifyConfig{
			Repo:       "agoodkind/send-email",
			Tag:        "20261228-1-abc",
			Binaries:   []string{"send-email"},
			Attempts:   2,
			RetryDelay: time.Millisecond,
		},
		&stdout,
		&stderr,
		func(_ context.Context, _ selfupdate.Options, _ string) error {
			calls++

			return errors.New("missing asset")
		},
		func(_ context.Context, _ time.Duration) error {
			return nil
		},
	)
	if err == nil {
		t.Fatal("verifyBinariesWith() succeeded despite persistent failure")
	}

	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}
