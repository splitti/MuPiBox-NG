package spotify

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Requests that provably never left the box hand their budget slot back
// (audit FINDING-008); everything that may have reached Spotify keeps it.
func TestUnsentRequestsDoNotSpendBudget(t *testing.T) {
	c := NewWebAPIClientWithBaseURL(staticToken, "http://127.0.0.1:1/v1") // connection refused
	c.SetSpacing(0, 0)
	if _, err := c.GetArtist(context.Background(), "a1"); err == nil {
		t.Fatal("refused connection succeeded")
	}
	if u := c.Usage(); u.Window != 0 || u.Hour != 0 || u.Day != 0 {
		t.Fatalf("dial failure spent budget: %+v", u)
	}
	noToken := NewWebAPIClientWithBaseURL(func(context.Context) (string, error) { return "", errors.New("not connected") }, "http://127.0.0.1:1/v1")
	noToken.SetSpacing(0, 0)
	if _, err := noToken.GetArtist(context.Background(), "a1"); err == nil {
		t.Fatal("request without token succeeded")
	}
	if u := noToken.Usage(); u.Window != 0 || u.Day != 0 {
		t.Fatalf("missing token spent budget: %+v", u)
	}
}

func TestRequestThatMayHaveReachedSpotifyKeepsBudget(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)
	c := NewWebAPIClientWithBaseURL(staticToken, srv.URL+"/v1")
	c.SetSpacing(0, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := c.GetArtist(ctx, "a1"); err == nil {
		t.Fatal("timed out request succeeded")
	}
	if u := c.Usage(); u.Window != 1 || u.Day != 1 {
		t.Fatalf("a sent request must stay counted (conservative): %+v", u)
	}
}

// A token revoked before its expiry gets one refresh and one retry, never a
// loop (audit FINDING-009).
func TestUnauthorizedRefreshesTokenOnce(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"status":401,"message":"The access token expired"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"a1","name":"Artist"}`))
	}))
	defer srv.Close()
	var mu sync.Mutex
	token := "revoked"
	var invalidated []string
	c := NewWebAPIClientWithBaseURL(func(context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		return token, nil
	}, srv.URL+"/v1")
	c.SetSpacing(0, 0)
	c.SetTokenInvalidator(func(rejected string) {
		mu.Lock()
		defer mu.Unlock()
		invalidated = append(invalidated, rejected)
		token = "fresh"
	})
	artist, err := c.GetArtist(context.Background(), "a1")
	if err != nil || artist.Name != "Artist" {
		t.Fatalf("retry with fresh token failed: %+v %v", artist, err)
	}
	if calls.Load() != 2 || len(invalidated) != 1 || invalidated[0] != "revoked" {
		t.Fatalf("calls=%d invalidated=%v", calls.Load(), invalidated)
	}
	if u := c.Usage(); u.Window != 2 {
		t.Fatalf("both requests reached Spotify and must count: %+v", u)
	}

	// Still 401 with the fresh token: the error is returned, no loop.
	mu.Lock()
	token = "also-bad"
	mu.Unlock()
	c.SetTokenInvalidator(func(string) {})
	calls.Store(0)
	_, err = c.GetArtist(context.Background(), "a2")
	var status *WebAPIStatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusUnauthorized || calls.Load() != 2 {
		t.Fatalf("persistent 401: err=%v calls=%d", err, calls.Load())
	}
}

// The usage hook writes to the database and must run outside the client
// lock (audit FINDING-018): a hook that reads the client would deadlock
// otherwise.
func TestUsageHookRunsOutsideClientLock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"a1","name":"Artist"}`))
	}))
	defer srv.Close()
	c := NewWebAPIClientWithBaseURL(staticToken, srv.URL+"/v1")
	c.SetSpacing(0, 0)
	var persisted atomic.Int32
	c.SetUsageHook(func(UsageState) {
		_ = c.Usage() // takes the client lock
		persisted.Add(1)
	})
	done := make(chan error, 1)
	go func() {
		_, err := c.GetArtist(context.Background(), "a1")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("usage hook deadlocked under the client lock")
	}
	if persisted.Load() != 1 {
		t.Fatalf("usage persisted %d times, want 1", persisted.Load())
	}
}
