package audiobookshelf

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// The address rules refuse loopback, so the tests build the client directly.
func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &Client{base: u, token: "tok", http: srv.Client()}
}

const twoFiles = `{"id":"b1","libraryId":"lib","mediaType":"book","media":{"metadata":{"title":"Book","authorName":"A"},"audioFiles":[
{"ino":"2","index":2,"duration":50,"metadata":{"ext":".mp3","size":9}},
{"ino":"9","index":3,"exclude":true,"duration":5,"metadata":{"ext":".mp3"}},
{"ino":"1","index":1,"duration":100,"metadata":{"ext":".m4b","size":3000000000}}]}}`

func TestDetailAndPositions(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, twoFiles) })
	b, err := c.Detail(context.Background(), "b1")
	if err != nil || len(b.Parts) != 2 || b.Parts[0].Ino != "1" || b.Duration() != 150 || b.Author != "A" {
		t.Fatal(b, err)
	}
	for _, tc := range []struct {
		book, in float64
		part     int
	}{{0, 0, 0}, {99, 99, 0}, {100, 0, 1}, {120, 20, 1}, {150, 0, 0}, {-3, 0, 0}} {
		part, in := b.Locate(tc.book)
		if part != tc.part || in != tc.in {
			t.Fatal(tc, part, in)
		}
	}
	if b.Offset(1, 20) != 120 {
		t.Fatal(b.Offset(1, 20))
	}
}

func TestStreamRangeAndProgress(t *testing.T) {
	var sent string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/api/items/b1/file/2":
			sent = r.Header.Get("Range")
			w.WriteHeader(206)
			_, _ = io.WriteString(w, "data")
		case r.Method == http.MethodPatch:
			raw, _ := io.ReadAll(r.Body)
			sent = string(raw)
		default:
			w.WriteHeader(404)
		}
	})
	ctx := context.Background()
	r, err := c.Stream(ctx, "b1", "2", "bytes=10-")
	if err != nil || r.StatusCode != 206 || sent != "bytes=10-" {
		t.Fatal(err, sent)
	}
	r.Body.Close()
	if _, found, err := c.Progress(ctx, "b1"); found || err != nil {
		t.Fatal("no progress is not an error", err)
	}
	if err := c.SaveProgress(ctx, "b1", Progress{CurrentTime: 75, Duration: 150, LastUpdate: 7}); err != nil || sent != `{"currentTime":75,"duration":150,"isFinished":false,"lastUpdate":7,"progress":0.5}` {
		t.Fatal(err, sent)
	}
	c.token = "old"
	if _, _, err := c.Progress(ctx, "b1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatal(err)
	}
}
