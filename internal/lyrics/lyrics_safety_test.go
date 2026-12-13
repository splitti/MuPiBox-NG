package lyrics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestStrictLRCLIBMatchRejectsWrongSongText(t *testing.T) {
	cases := []struct {
		name string
		q    Query
		item lrclibItem
		want bool
	}{
		{"missing artist", Query{Title: "Kapitel 1", DurationSeconds: 120}, lrclibItem{TrackName: "Kapitel 1", ArtistName: "SpongeBOZZ", Duration: 120}, false},
		{"different artist", Query{Title: "Kapitel 1", Artist: "Rupert Rau", DurationSeconds: 120}, lrclibItem{TrackName: "Kapitel 1", ArtistName: "SpongeBOZZ", Duration: 120}, false},
		{"substring artist", Query{Title: "Song", Artist: "A", DurationSeconds: 120}, lrclibItem{TrackName: "Song", ArtistName: "Adele", Duration: 120}, false},
		{"substring title", Query{Title: "Song", Artist: "Singer", DurationSeconds: 120}, lrclibItem{TrackName: "Song (Live)", ArtistName: "Singer", Duration: 120}, false},
		{"audiobook duration", Query{Title: "Kapitel 1", Artist: "Singer", DurationSeconds: 2700}, lrclibItem{TrackName: "Kapitel 1", ArtistName: "Singer", Duration: 210}, false},
		{"valid match", Query{Title: "Song", Artist: "Singer", DurationSeconds: 120}, lrclibItem{TrackName: "Song", ArtistName: "Singer", Duration: 121}, true},
		{"spotify artists", Query{Title: "Song", Artist: "Singer, Guest", DurationSeconds: 120}, lrclibItem{TrackName: "Song", ArtistName: "Singer", Duration: 121}, true},
		{"duration tolerance exceeded", Query{Title: "Song", Artist: "Singer", DurationSeconds: 120}, lrclibItem{TrackName: "Song", ArtistName: "Singer", Duration: 140}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := bestLRCLIBMatch([]lrclibItem{tc.item}, tc.q)
			if ok != tc.want {
				t.Fatalf("match=%t, want %t", ok, tc.want)
			}
		})
	}
}

func TestLRCLIBNoArtistDoesNotCallExternalService(t *testing.T) {
	calls := 0
	r := NewResolver(t.TempDir())
	r.HTTP = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected lookup")
	})}
	result, err := r.Resolve(context.Background(), Query{
		Title: "Kapitel 1", Source: "lrclib", Cache: true,
	})
	if err != nil || result.Available || calls != 0 {
		t.Fatalf("lookup with no artist: result=%+v err=%v calls=%d", result, err, calls)
	}
}

func TestLRCLIBRejectsWrongArtistEvenWithExactTitle(t *testing.T) {
	r := NewResolver(t.TempDir())
	calls := 0
	r.HTTP = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(`[{"id":1,"trackName":"Kapitel 1","artistName":"SpongeBOZZ","duration":200,"syncedLyrics":"[00:01.00]Explicit words"}]`)),
			Header:     make(http.Header),
		}, nil
	})}
	q := Query{Title: "Kapitel 1", Artist: "Audiobook Author", DurationSeconds: 200, Source: "lrclib", Cache: true}
	first, err := r.Resolve(context.Background(), q)
	if err != nil || first.Available {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	second, err := r.Resolve(context.Background(), q)
	if err != nil || second.Available || second.Cached || calls != 2 {
		t.Fatalf("second=%+v err=%v calls=%d", second, err, calls)
	}
}
