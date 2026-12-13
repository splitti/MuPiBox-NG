package lyrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLineSyncedLRC(t *testing.T) {
	lines, kind := ParseLRC("[00:01.00]Hello world\n[00:03.50]Next line", 8)
	if kind != SyncLine || len(lines) != 2 {
		t.Fatalf("kind=%q lines=%d", kind, len(lines))
	}
	if lines[0].StartMS != 1000 || lines[0].EndMS != 3500 || lines[0].Text != "Hello world" {
		t.Fatalf("unexpected first line: %#v", lines[0])
	}
}

func TestParseEnhancedLRC(t *testing.T) {
	raw := "[00:10.00]<00:10.00>Hello <00:10.80>beautiful <00:12.00>world\n[00:13.00]Again"
	lines, kind := ParseLRC(raw, 20)
	if kind != SyncWord || len(lines) != 2 || len(lines[0].Words) != 3 {
		t.Fatalf("kind=%q lines=%#v", kind, lines)
	}
	if lines[0].Words[0].StartMS != 10000 || lines[0].Words[0].EndMS != 10800 {
		t.Fatalf("unexpected first word: %#v", lines[0].Words[0])
	}
	if lines[0].Words[2].EndMS != 13000 {
		t.Fatalf("last word must end at next line: %#v", lines[0].Words[2])
	}
}

func TestLocalSidecarWins(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(audio, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "song.lrc"), []byte("[00:01.00]Local lyric"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewResolver("")
	out, err := r.Resolve(context.Background(), Query{Title: "Song", LocalPath: audio, Source: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Available || out.Provider != "local" || out.Lines[0].Text != "Local lyric" {
		t.Fatalf("unexpected result: %#v", out)
	}
}

func TestLRCLIBMatchAndParse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !strings.Contains(req.URL.RawQuery, "track_name=Song") {
			t.Fatalf("unexpected query: %s", req.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`[{"id":1,"trackName":"Song","artistName":"Artist","albumName":"Album","duration":120,"instrumental":false,"plainLyrics":"Hello","syncedLyrics":"[00:01.00]Hello"}]`))
	}))
	defer srv.Close()

	transport := roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		clone := req.Clone(req.Context())
		clone.URL.Scheme = "http"
		clone.URL.Host = strings.TrimPrefix(srv.URL, "http://")
		return http.DefaultTransport.RoundTrip(clone)
	})
	r := NewResolver("")
	r.HTTP = &http.Client{Transport: transport}
	out, err := r.Resolve(context.Background(), Query{Title: "Song", Artist: "Artist", Album: "Album", DurationSeconds: 120, Source: "lrclib"})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Available || out.Provider != "lrclib" || out.SyncType != SyncLine {
		t.Fatalf("unexpected result: %#v", out)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
