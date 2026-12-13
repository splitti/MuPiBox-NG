package ardsounds

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchShowArtworkOnlyLoadsMetadata(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if !strings.Contains(body, "show(id:") || strings.Contains(body, "items(") || strings.Contains(body, "offset") {
			t.Errorf("cover lookup must not fetch episodes: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"show":{"title":"Big Bäääm","image":{"url1X1":"https://img.example/cover?w={width}"}}}}`))
	}))
	defer upstream.Close()

	client := NewClientWithHTTP(upstream.Client())
	client.Endpoint = upstream.URL
	title, cover, err := client.FetchShowArtwork(context.Background(), "urn:ard:show:f9729e4506b88ae3")
	if err != nil {
		t.Fatal(err)
	}
	if title != "Big Bäääm" || cover != "https://img.example/cover?w=640" {
		t.Fatalf("unexpected metadata: %q %q", title, cover)
	}
	if _, ok := client.PeekShow("urn:ard:show:f9729e4506b88ae3"); ok {
		t.Fatal("artwork metadata must not replace complete show cache")
	}
}
