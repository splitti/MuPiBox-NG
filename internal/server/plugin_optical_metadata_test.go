package server

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type opticalTransportFunc func(*http.Request) (*http.Response, error)

func (f opticalTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestOpticalMetadataOptInLookupCoverAndCacheNoNetworkDevice(t *testing.T) {
	d, err := opticalDiscFromFrames("sr0", 1, 2, []int{150, 16000}, 32000)
	if err != nil {
		t.Fatal(err)
	}
	originalClient := opticalHTTPClient
	opticalMetadataState.Lock()
	oldEntries := opticalMetadataState.entries
	oldLast := opticalMetadataState.lastRequest
	opticalMetadataState.entries = map[string]opticalMetadataCacheEntry{}
	opticalMetadataState.lastRequest = time.Time{}
	opticalMetadataState.Unlock()
	t.Cleanup(func() {
		opticalHTTPClient = originalClient
		opticalMetadataState.Lock()
		opticalMetadataState.entries = oldEntries
		opticalMetadataState.lastRequest = oldLast
		opticalMetadataState.Unlock()
	})
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	calls := 0
	opticalHTTPClient = &http.Client{Timeout: time.Second, Transport: opticalTransportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Scheme != "https" || req.Header.Get("User-Agent") == "" {
			t.Fatalf("insecure request %s", req.URL)
		}
		var body []byte
		ctype := "application/json"
		switch req.URL.Hostname() {
		case "musicbrainz.org":
			if !strings.Contains(req.URL.Path, d.DiscID) {
				t.Fatalf("unexpected disc ID in URL: %s", req.URL)
			}
			body = []byte(`{"releases":[{"id":"11111111-1111-1111-1111-111111111111","title":"Test CD","date":"1997-08-03","artist-credit":[{"name":"Artist"}],"media":[{"position":2,"discs":[{"id":"` + d.DiscID + `"}],"tracks":[{"title":"Hello","artist-credit":[{"name":"Guest"}]},{"title":"World"}]}]}]}`)
		case "coverartarchive.org":
			ctype = "image/png"
			body = pngBytes.Bytes()
		default:
			t.Fatalf("unexpected outbound host %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{"Content-Type": []string{ctype}}, Request: req}, nil
	})}
	album, err := opticalLookupMetadata(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if album.Title != "Test CD" || album.Artist != "Artist" || album.Year != "1997" || album.DiscNumber != 2 || len(album.TrackArtists) != 2 || album.TrackArtists[0] != "Guest" || album.TrackArtists[1] != "Artist" || len(album.TrackTitles) != 2 || !strings.HasPrefix(album.CoverData, "data:image/png;base64,") {
		t.Fatalf("invalid album metadata: %#v", album)
	}
	if calls != 2 {
		t.Fatalf("unexpected request count %d", calls)
	}
	fromCache, err := opticalLookupMetadata(context.Background(), d)
	if err != nil || fromCache.Title != "Test CD" || calls != 2 {
		t.Fatalf("cache failure: %#v %v %d", fromCache, err, calls)
	}
}
