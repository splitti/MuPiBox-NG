package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestNASValidationTimeoutDiscardsLateResult(t *testing.T) {
	result := make(chan error, 1)
	if err := awaitNASValidation(context.Background(), result, 10*time.Millisecond); !errors.Is(err, ErrNASUnavailable) {
		t.Fatalf("expected NAS availability error, got %v", err)
	}
	result <- nil // a late filesystem success cannot restart the command
}

func TestNASValidationCancellationAndSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := make(chan error, 1)
	result <- nil
	if err := awaitNASValidation(ctx, result, time.Second); !errors.Is(err, ErrNASUnavailable) {
		t.Fatalf("cancelled validation: %v", err)
	}
	result = make(chan error, 1)
	result <- nil
	if err := awaitNASValidation(context.Background(), result, time.Second); err != nil {
		t.Fatal(err)
	}
}
