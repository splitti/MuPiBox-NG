package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/audio"
)

func TestParseAudibleHLS(t *testing.T) {
	playlist := "#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:20\n#EXT-X-PLAYLIST-TYPE:VOD\n" +
		"#EXTINF:19.96916,\n#EXT-X-BYTERANGE:100@0\nbook.aac?sig=1\n" +
		"#EXTINF:19.96916,\n#EXT-X-BYTERANGE:120\nbook.aac?sig=1\n" +
		"#EXTINF:12.32980,\n#EXT-X-BYTERANGE:80@220\nhttps://cdn.example/book.aac?sig=1\n#EXT-X-ENDLIST\n"
	stream, err := parseAudibleHLS("https://cdn.example/path/index.m3u8?sig=2", []byte(playlist))
	if err != nil {
		t.Fatal(err)
	}
	want := []audibleHLSSegment{
		{URI: "https://cdn.example/path/book.aac?sig=1", Offset: 0, Length: 100, Start: 0, Duration: 19.96916},
		{URI: "https://cdn.example/path/book.aac?sig=1", Offset: 100, Length: 120, Start: 19.96916, Duration: 19.96916},
		{URI: "https://cdn.example/book.aac?sig=1", Offset: 220, Length: 80, Start: 39.93832, Duration: 12.32980},
	}
	if len(stream.segments) != len(want) || stream.target != 20 {
		t.Fatalf("segments/target = %d/%d", len(stream.segments), stream.target)
	}
	for i := range want {
		got := stream.segments[i]
		if got.URI != want[i].URI || got.Offset != want[i].Offset || got.Length != want[i].Length || abs(got.Start-want[i].Start) > 1e-9 || got.Duration != want[i].Duration {
			t.Fatalf("segment %d = %+v, want %+v", i, got, want[i])
		}
	}

	segment := "#EXTINF:20,\n#EXT-X-BYTERANGE:10@0\nbook.aac\n"
	for name, body := range map[string]string{
		"master":    "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nmedia.m3u8\n",
		"live":      "#EXTM3U\n" + segment,
		"encrypted": "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n" + segment + "#EXT-X-ENDLIST\n",
		"init":      "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n" + segment + "#EXT-X-ENDLIST\n",
		"no range":  "#EXTM3U\n#EXTINF:20,\nbook.aac\n#EXT-X-ENDLIST\n",
		"no hls":    "<html>",
		"foreign":   "#EXTM3U\n#EXTINF:20,\n#EXT-X-BYTERANGE:10@0\nhttps://intranet.local/x.aac\n#EXT-X-ENDLIST\n",
		"scheme":    "#EXTM3U\n#EXTINF:20,\n#EXT-X-BYTERANGE:10@0\nfile:///etc/passwd\n#EXT-X-ENDLIST\n",
	} {
		if _, err := parseAudibleHLS("https://cdn.example/index.m3u8", []byte(body)); err == nil {
			t.Errorf("%s playlist accepted", name)
		}
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestAudibleHLSID3(t *testing.T) {
	tag := audibleHLSID3(18633.5)
	if len(tag) != 73 || !bytes.HasPrefix(tag, []byte("ID3\x04\x00\x00\x00\x00\x00\x3f")) || string(tag[10:14]) != "PRIV" {
		t.Fatalf("unexpected tag % x", tag)
	}
	owner := "com.apple.streaming.transportStreamTimestamp\x00"
	if string(tag[20:20+len(owner)]) != owner {
		t.Fatalf("owner = %q", tag[20:20+len(owner)])
	}
	if got := binary.BigEndian.Uint64(tag[65:]); got != 18633*90000+45000 {
		t.Fatalf("timestamp = %d", got)
	}
}

// adtsBook writes one 2 s ADTS segment count times into one file and returns
// its HLS playlist (byte ranges, partly without offsets) and the segment.
func adtsBook(t *testing.T, dir string, count int) (string, []byte) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(dir, "segment.aac")
	if out, err := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i",
		"sine=frequency=440:duration=2", "-c:a", "aac", "-b:a", "64k", "-f", "adts", path).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	segment, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var playlist strings.Builder
	playlist.WriteString("#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:2\n#EXT-X-PLAYLIST-TYPE:VOD\n")
	for i := 0; i < count; i++ {
		if i%2 == 0 {
			fmt.Fprintf(&playlist, "#EXTINF:2.000,\n#EXT-X-BYTERANGE:%d@%d\nbook.aac?sig=x\n", len(segment), i*len(segment))
		} else {
			fmt.Fprintf(&playlist, "#EXTINF:2.000,\n#EXT-X-BYTERANGE:%d\nbook.aac?sig=x\n", len(segment))
		}
	}
	playlist.WriteString("#EXT-X-ENDLIST\n")
	if err := os.WriteFile(filepath.Join(dir, "book.aac"), bytes.Repeat(segment, count), 0o600); err != nil {
		t.Fatal(err)
	}
	return playlist.String(), segment
}

// audibleHLSFixture serves the book like Audible's CDN and the bridge like the
// backend; both listen on 127.0.0.1.
func audibleHLSFixture(t *testing.T, count int) (bridge *audibleHLSBridge, playlistURL string, segment []byte, cdnRequests *[]string) {
	t.Helper()
	dir := t.TempDir()
	playlist, segment := adtsBook(t, dir, count)
	requests := []string{}
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path+" "+r.Header.Get("Range"))
		switch r.URL.Path {
		case "/book/index.m3u8":
			_, _ = io.WriteString(w, playlist)
		case "/book/book.aac":
			http.ServeFile(w, r, filepath.Join(dir, "book.aac"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(cdn.Close)
	a := &API{}
	mux := http.NewServeMux()
	a.registerAudibleRoutes(mux)
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	a.audibleHLSBridge = newAudibleHLSBridge(backend.URL+"/api/audible/hls/", http.DefaultClient)
	return a.audibleHLS(), cdn.URL + "/book/index.m3u8", segment, &requests
}

func TestAudibleHLSBridgeServesTimestampedSegments(t *testing.T) {
	bridge, playlistURL, segment, _ := audibleHLSFixture(t, 3)
	parts, err := bridge.register(context.Background(), playlistURL)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || parts[0].Offset != 0 || parts[0].Duration != 6 {
		t.Fatalf("short book parts = %+v", parts)
	}
	local := parts[0].URL
	resp, err := http.Get(local)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "#EXTINF:2.00000,\nseg/2.aac\n#EXT-X-ENDLIST") {
		t.Fatalf("playlist %d:\n%s", resp.StatusCode, body)
	}
	resp, err = http.Get(strings.TrimSuffix(local, "index.m3u8") + "seg/1.aac")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	want := append(audibleHLSID3(2), segment...)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, want) {
		t.Fatalf("segment 1: HTTP %d, %d bytes, want %d", resp.StatusCode, len(body), len(want))
	}

	// Only mpv on the box may fetch the licensed stream.
	req := httptest.NewRequest(http.MethodGet, "/api/audible/hls/x/index.m3u8", nil)
	req.RemoteAddr = "192.0.2.10:4000"
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	(&API{}).registerAudibleRoutes(mux)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("LAN request: HTTP %d", rec.Code)
	}
}

// TestAudibleHLSBridgeResumesWithRealMPV plays through the bridge the way the
// controller resumes a book: load, then an exact seek far into the stream.
func TestAudibleHLSBridgeResumesWithRealMPV(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed")
	}
	// 400 s, longer than mpv's 300 s readahead at load.
	bridge, playlistURL, segment, requests := audibleHLSFixture(t, 200)
	parts, err := bridge.register(context.Background(), playlistURL)
	if err != nil {
		t.Fatal(err)
	}
	local := parts[0].URL
	m := &audio.MPV{NullOutput: true}
	defer m.Close()
	if err := m.Load(context.Background(), local, 0); err != nil {
		t.Fatal(err)
	}
	if err := m.Seek(350); err != nil {
		t.Fatal(err)
	}
	if err := m.Pause(false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var s audio.Snapshot
	for time.Now().Before(deadline) {
		if s, err = m.Snapshot(); err == nil && s.Position > 350.2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if s.Position < 350 || s.Position > 353 || s.Duration < 399 || s.Duration > 401 {
		t.Fatalf("after resume at 350 s: %+v", s)
	}
	// The seek jumped: at most 150 segments (300 s readahead) were read
	// before it, then from segment 175 on -- nothing in between.
	for _, line := range *requests {
		var from, to int
		if _, err := fmt.Sscanf(line, "/book/book.aac bytes=%d-%d", &from, &to); err == nil {
			if index := from / len(segment); index >= 155 && index < 170 {
				t.Fatalf("mpv read segment %d on the way to 175: %v", index, *requests)
			}
		}
	}
}

// syntheticAudibleCDN serves a playlist of count byte-range segments of the
// given declared duration over a file of ADTS-looking bytes. Enough for the
// bridge's checks and for tests whose player never decodes audio; no ffmpeg.
func syntheticAudibleCDN(t *testing.T, count int, seconds float64) (playlistURL string, failures *int) {
	t.Helper()
	segment := append([]byte{0xFF, 0xF1, 0x50, 0x80, 0x02, 0x1F, 0xFC}, bytes.Repeat([]byte{0}, 57)...)
	var playlist strings.Builder
	playlist.WriteString("#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:20\n#EXT-X-PLAYLIST-TYPE:VOD\n")
	for i := 0; i < count; i++ {
		fmt.Fprintf(&playlist, "#EXTINF:%.3f,\n#EXT-X-BYTERANGE:%d@%d\nbook.aac?sig=secret\n", seconds, len(segment), i*len(segment))
	}
	playlist.WriteString("#EXT-X-ENDLIST\n")
	book := bytes.Repeat(segment, count)
	fail := 0
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail > 0 {
			fail--
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/book/index.m3u8":
			_, _ = io.WriteString(w, playlist.String())
		case "/book/book.aac":
			http.ServeContent(w, r, "book.aac", time.Time{}, bytes.NewReader(book))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(cdn.Close)
	return cdn.URL + "/book/index.m3u8", &fail
}

// Books longer than the 33-bit timestamp range are split into parts whose
// timestamps start at 0 again (audit FINDING-002).
func TestAudibleHLSBridgeSplitsLongBooks(t *testing.T) {
	// 40 segments × 1 h = 40 h.
	playlistURL, _ := syntheticAudibleCDN(t, 40, 3600)
	a := &API{}
	mux := http.NewServeMux()
	a.registerAudibleRoutes(mux)
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	a.audibleHLSBridge = newAudibleHLSBridge(backend.URL+"/api/audible/hls/", http.DefaultClient)
	parts, err := a.audibleHLS().register(context.Background(), playlistURL)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0].Offset != 0 || parts[0].Duration != 24*3600 || parts[1].Offset != 24*3600 || parts[1].Duration != 16*3600 {
		t.Fatalf("parts = %+v", parts)
	}
	for _, part := range parts {
		if part.Duration >= audibleHLSMaxSeconds {
			t.Fatalf("part longer than the timestamp range: %+v", part)
		}
	}
	// The first segment of part 2 carries timestamp 0, not 24 h.
	resp, err := http.Get(strings.TrimSuffix(parts[1].URL, "index.m3u8") + "seg/0.aac")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(body, audibleHLSID3(0)) {
		t.Fatalf("part 2 segment 0: HTTP %d, prefix % x", resp.StatusCode, body[:min(len(body), 16)])
	}
	resp, err = http.Get(parts[1].URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if n := strings.Count(string(body), "#EXTINF:"); n != 16 {
		t.Fatalf("part 2 playlist has %d segments, want 16", n)
	}
	// Both parts stay registered although they exceed nothing else.
	if a.audibleHLS().stream(strings.Split(strings.TrimPrefix(parts[0].URL, backend.URL+"/api/audible/hls/"), "/")[0]) == nil {
		t.Fatal("part 1 was evicted")
	}
}

func TestAudibleHLSRegisterClassifiesErrors(t *testing.T) {
	bridge := newAudibleHLSBridge("http://127.0.0.1:1/api/audible/hls/", http.DefaultClient)
	playlistURL, failures := syntheticAudibleCDN(t, 3, 20)
	*failures = 1
	if _, err := bridge.register(context.Background(), playlistURL); err == nil || errors.Is(err, errAudibleHLSFormat) {
		t.Fatalf("HTTP 503 must be a network error, got %v", err)
	}
	if _, err := bridge.register(context.Background(), strings.Replace(playlistURL, "index.m3u8", "missing.m3u8", 1)); err == nil || errors.Is(err, errAudibleHLSFormat) {
		t.Fatalf("HTTP 404 must not be a format error, got %v", err)
	}
	if _, err := parseAudibleHLS("https://cdn.example/index.m3u8", []byte("<html>")); !errors.Is(err, errAudibleHLSFormat) {
		t.Fatalf("garbage must be a format error, got %v", err)
	}
}

// TestAudibleHLSBridgePartResumesWithRealMPV checks the part mechanism with
// real mpv: the 400 s fixture is split like a > 26.5 h book (two parts of
// 200 s), and a resume seek inside the second part lands where it should.
func TestAudibleHLSBridgePartResumesWithRealMPV(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed")
	}
	bridge, playlistURL, _, _ := audibleHLSFixture(t, 200)
	bridge.splitAbove, bridge.partSeconds = 300, 200
	parts, err := bridge.register(context.Background(), playlistURL)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[1].Offset != 200 || parts[1].Duration != 200 {
		t.Fatalf("parts = %+v", parts)
	}
	m := &audio.MPV{NullOutput: true}
	defer m.Close()
	if err := m.Load(context.Background(), parts[1].URL, 0); err != nil {
		t.Fatal(err)
	}
	if err := m.Seek(150); err != nil { // absolute 350 s
		t.Fatal(err)
	}
	if err := m.Pause(false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	var s audio.Snapshot
	for time.Now().Before(deadline) {
		if s, err = m.Snapshot(); err == nil && s.Position > 150.2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if s.Ended || s.Position < 150 || s.Position > 153 || s.Duration < 199 || s.Duration > 201 {
		t.Fatalf("after resume at 150 s of part 2: %+v", s)
	}
}
