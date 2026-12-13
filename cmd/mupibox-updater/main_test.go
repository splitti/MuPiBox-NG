package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSplitCommaList(t *testing.T) {
	got := splitCommaList("mupibox-ui.service,mupibox-ng.service")
	want := []string{"mupibox-ui.service", "mupibox-ng.service"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestSplitCommaListEmpty(t *testing.T) {
	if got := splitCommaList(""); len(got) != 0 {
		t.Fatalf("expected an empty list, got %v", got)
	}
}

type flakyHealth struct{ failures int }

func (f *flakyHealth) Healthy(ctx context.Context) error {
	if f.failures > 0 {
		f.failures--
		return errors.New("not ready yet")
	}
	return nil
}

func TestRetryingHealthCheckerSucceedsAfterTransientFailures(t *testing.T) {
	inner := &flakyHealth{failures: 2}
	checker := retryingHealthChecker{inner: inner, timeout: time.Second, delay: 5 * time.Millisecond}
	if err := checker.Healthy(context.Background()); err != nil {
		t.Fatalf("expected eventual success, got: %v", err)
	}
}

func TestRetryingHealthCheckerGivesUpAfterTimeout(t *testing.T) {
	inner := &flakyHealth{failures: 1000}
	checker := retryingHealthChecker{inner: inner, timeout: 30 * time.Millisecond, delay: 5 * time.Millisecond}
	if err := checker.Healthy(context.Background()); err == nil {
		t.Fatal("expected an error once the timeout is exceeded")
	}
}
