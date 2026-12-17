package spotify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPolicyTransportRevocationCancelsInFlightRequest(t *testing.T) {
	session, revoke := context.WithCancel(context.Background())
	defer revoke()
	started := make(chan struct{})
	transport := policyTransport{
		allowed: func() bool { return session.Err() == nil },
		session: func() context.Context { return session },
		next: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			close(started)
			<-r.Context().Done()
			return nil, r.Context().Err()
		}),
	}
	req, err := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := transport.RoundTrip(req); done <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not start")
	}
	revoke()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("request survived revocation")
	}
	if _, err := transport.RoundTrip(req); !errors.Is(err, ErrUseDisabled) {
		t.Fatal(err)
	}
}

func TestPolicyTransportKeepsBodyUsableUntilClose(t *testing.T) {
	session, cancel := context.WithCancel(context.Background())
	defer cancel()
	var requestCtx context.Context
	transport := policyTransport{
		allowed: func() bool { return true },
		session: func() context.Context { return session },
		next: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requestCtx = r.Context()
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		}),
	}
	req, _ := http.NewRequest(http.MethodGet, "https://example.invalid", nil)
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if requestCtx.Err() != nil {
		t.Fatal("request cancelled before body was consumed")
	}
	if b, err := io.ReadAll(resp.Body); err != nil || string(b) != "ok" {
		t.Fatalf("%s: %v", b, err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if requestCtx.Err() == nil {
		t.Fatal("request context leaked")
	}
}
