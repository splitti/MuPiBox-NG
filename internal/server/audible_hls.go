package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Audible serves books as an HLS playlist of byte ranges into one raw ADTS
// AAC file. ADTS frames carry no timestamps, so after every seek FFmpeg
// starts the clock at 0 again: an exact resume seek then reads hours of audio
// ahead (filling RAM, and landing at twice the position), a plain seek plays
// the right audio at a wrong reported position. The bridge serves the
// playlist on the loopback interface and prefixes every segment with the ID3
// PRIV timestamp HLS defines for packed audio (RFC 8216, section 3.4), so
// FFmpeg knows where each segment starts.
//
// The timestamp is a 33-bit 90 kHz value; FFmpeg cannot seek past its wrap
// after ~26.5 h. Longer books are therefore served as consecutive parts of
// at most audibleHLSPartSeconds, each with timestamps relative to its own
// start; the player queues the parts and keeps positions absolute (audit
// FINDING-002: the old direct-stream fallback made such books unresumable).

const (
	audibleHLSBase        = "http://127.0.0.1:8090/api/audible/hls/"
	audibleHLSMaxPlaylist = 4 << 20
	audibleHLSMaxSegments = 20000
	audibleHLSKeep        = 4
	audibleHLSMaxSeconds  = float64(1<<33) / 90000
	audibleHLSPartSeconds = 24 * 3600
)

// errAudibleHLSFormat marks a stream the bridge cannot serve (unknown or
// already timestamped format). Only then is the direct stream a sensible
// fallback; a network error is retried and otherwise reported.
var errAudibleHLSFormat = errors.New("unsupported Audible stream format")

// audibleHLSPart is one playable part of a book: its loopback URL, where it
// starts in the book and how long it is (seconds).
type audibleHLSPart struct {
	URL      string
	Offset   float64
	Duration float64
}

type audibleHLSSegment struct {
	URI      string
	Offset   int64
	Length   int64
	Start    float64
	Duration float64
}

type audibleHLSStream struct {
	segments []audibleHLSSegment
	target   int
	// origin is where this part starts in the book; timestamps are relative
	// to it so none of them wraps.
	origin float64
}

type audibleHLSBridge struct {
	mu      sync.Mutex
	base    string
	client  *http.Client
	streams map[string]*audibleHLSStream
	order   []string
	// splitAbove/partSeconds are audibleHLSMaxSeconds/audibleHLSPartSeconds;
	// tests shrink them to exercise long books with short fixtures.
	splitAbove  float64
	partSeconds float64
}

func newAudibleHLSBridge(base string, client *http.Client) *audibleHLSBridge {
	return &audibleHLSBridge{base: base, client: client, streams: map[string]*audibleHLSStream{},
		splitAbove: audibleHLSMaxSeconds, partSeconds: audibleHLSPartSeconds}
}

func (a *API) audibleHLS() *audibleHLSBridge {
	a.audibleHLSOnce.Do(func() {
		if a.audibleHLSBridge == nil {
			// No overall timeout: on a slow Wi-Fi a 20 s segment may take
			// longer than 12 s to arrive; each request ends with mpv's.
			client := providerHTTPClient()
			client.Timeout = 0
			client.Transport = &http.Transport{
				Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: externalProviderTimeout,
				TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second, MaxIdleConnsPerHost: 2,
			}
			a.audibleHLSBridge = newAudibleHLSBridge(audibleHLSBase, client)
		}
	})
	return a.audibleHLSBridge
}

// parseAudibleHLS accepts only what the bridge can serve faithfully: a
// complete, unencrypted media playlist whose segments are all byte ranges.
func parseAudibleHLS(playlistURL string, body []byte) (*audibleHLSStream, error) {
	base, err := url.Parse(playlistURL)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	if strings.TrimSpace(lines[0]) != "#EXTM3U" {
		return nil, fmt.Errorf("%w: not an HLS playlist", errAudibleHLSFormat)
	}
	stream := &audibleHLSStream{}
	next := map[string]int64{}
	duration, length, offset := -1.0, int64(-1), int64(-1)
	total, ended := 0.0, false
	for _, raw := range lines[1:] {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF"), strings.HasPrefix(line, "#EXT-X-MAP"):
			return nil, fmt.Errorf("%w: not a plain media playlist", errAudibleHLSFormat)
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			if !strings.Contains(line, "METHOD=NONE") {
				return nil, fmt.Errorf("%w: encrypted playlist", errAudibleHLSFormat)
			}
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			stream.target, _ = strconv.Atoi(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:"))
		case line == "#EXT-X-ENDLIST":
			ended = true
		case strings.HasPrefix(line, "#EXTINF:"):
			value, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			if duration, err = strconv.ParseFloat(strings.TrimSpace(value), 64); err != nil || duration <= 0 {
				return nil, fmt.Errorf("%w: invalid segment duration %q", errAudibleHLSFormat, value)
			}
		case strings.HasPrefix(line, "#EXT-X-BYTERANGE:"):
			n, o, hasOffset := strings.Cut(strings.TrimPrefix(line, "#EXT-X-BYTERANGE:"), "@")
			if length, err = strconv.ParseInt(n, 10, 64); err != nil || length <= 0 {
				return nil, fmt.Errorf("%w: invalid byte range %q", errAudibleHLSFormat, line)
			}
			offset = -1
			if hasOffset {
				if offset, err = strconv.ParseInt(o, 10, 64); err != nil || offset < 0 {
					return nil, fmt.Errorf("%w: invalid byte range %q", errAudibleHLSFormat, line)
				}
			}
		case strings.HasPrefix(line, "#"):
		default:
			if duration < 0 || length < 0 {
				return nil, fmt.Errorf("%w: segment without duration or byte range", errAudibleHLSFormat)
			}
			// Segments come from the playlist's own host only: the bridge
			// must not fetch whatever a playlist names.
			ref, err := base.Parse(line)
			if err != nil || ref.Scheme != base.Scheme || !strings.EqualFold(ref.Host, base.Host) {
				return nil, fmt.Errorf("%w: segment outside the playlist host", errAudibleHLSFormat)
			}
			uri := ref.String()
			if offset < 0 {
				offset = next[uri]
			}
			stream.segments = append(stream.segments, audibleHLSSegment{URI: uri, Offset: offset, Length: length, Start: total, Duration: duration})
			next[uri] = offset + length
			total += duration
			duration, length, offset = -1, -1, -1
			if len(stream.segments) > audibleHLSMaxSegments {
				return nil, fmt.Errorf("%w: playlist has too many segments", errAudibleHLSFormat)
			}
		}
	}
	switch {
	case !ended:
		return nil, fmt.Errorf("%w: playlist is not complete (no EXT-X-ENDLIST)", errAudibleHLSFormat)
	case len(stream.segments) == 0:
		return nil, fmt.Errorf("%w: playlist has no segments", errAudibleHLSFormat)
	}
	if stream.target <= 0 {
		stream.target = 20
	}
	return stream, nil
}

// register fetches and checks the playlist and returns the loopback parts
// mpv plays instead: one part for every book below ~26.5 h, consecutive
// parts for longer ones. An error wrapping errAudibleHLSFormat means the
// original URL is the only option; any other error is a network failure.
func (b *audibleHLSBridge) register(ctx context.Context, playlistURL string) ([]audibleHLSPart, error) {
	body, err := b.fetch(ctx, playlistURL, -1, 0, audibleHLSMaxPlaylist)
	if err != nil {
		return nil, err
	}
	stream, err := parseAudibleHLS(playlistURL, body)
	if err != nil {
		return nil, err
	}
	first := stream.segments[0]
	head, err := b.fetch(ctx, first.URI, first.Offset, min(first.Length, 10), 10)
	if err != nil {
		return nil, err
	}
	switch {
	case bytes.HasPrefix(head, []byte("ID3")):
		return nil, fmt.Errorf("%w: segments already carry timestamps", errAudibleHLSFormat)
	case len(head) < 2 || head[0] != 0xFF || head[1]&0xF6 != 0xF0:
		return nil, fmt.Errorf("%w: segments are not raw ADTS audio", errAudibleHLSFormat)
	}
	pieces := b.split(stream)
	parts := make([]audibleHLSPart, 0, len(pieces))
	tokens := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		token := hex.EncodeToString(raw)
		tokens = append(tokens, token)
		last := piece.segments[len(piece.segments)-1]
		parts = append(parts, audibleHLSPart{URL: b.base + token + "/index.m3u8", Offset: piece.origin, Duration: last.Start + last.Duration - piece.origin})
	}
	b.mu.Lock()
	for i, token := range tokens {
		b.streams[token] = pieces[i]
		b.order = append(b.order, token)
	}
	// Every part of the book just registered stays playable.
	for len(b.order) > max(audibleHLSKeep, len(tokens)) {
		delete(b.streams, b.order[0])
		b.order = b.order[1:]
	}
	b.mu.Unlock()
	return parts, nil
}

// split cuts a book longer than the timestamp range at segment boundaries
// into parts of at most partSeconds. The parts share the segment slice.
func (b *audibleHLSBridge) split(stream *audibleHLSStream) []*audibleHLSStream {
	last := stream.segments[len(stream.segments)-1]
	if last.Start+last.Duration < b.splitAbove {
		return []*audibleHLSStream{stream}
	}
	var parts []*audibleHLSStream
	from := 0
	for i, segment := range stream.segments {
		if i > from && segment.Start+segment.Duration-stream.segments[from].Start > b.partSeconds {
			parts = append(parts, &audibleHLSStream{segments: stream.segments[from:i], target: stream.target, origin: stream.segments[from].Start})
			from = i
		}
	}
	return append(parts, &audibleHLSStream{segments: stream.segments[from:], target: stream.target, origin: stream.segments[from].Start})
}

// fetch reads a resource, or length bytes at offset when offset >= 0.
func (b *audibleHLSBridge) fetch(ctx context.Context, address string, offset, length, limit int64) ([]byte, error) {
	resp, err := b.get(ctx, address, offset, length)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("Audible response is too large")
	}
	return data, nil
}

func (b *audibleHLSBridge) get(ctx context.Context, address string, offset, length int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	want := http.StatusOK
	if offset >= 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
		want = http.StatusPartialContent
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != want {
		resp.Body.Close()
		return nil, fmt.Errorf("Audible stream answered HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func (b *audibleHLSBridge) stream(token string) *audibleHLSStream {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.streams[token]
}

func (b *audibleHLSBridge) servePlaylist(w http.ResponseWriter, token string) {
	stream := b.stream(token)
	if stream == nil {
		problem(w, http.StatusNotFound, errors.New("unknown Audible stream"))
		return
	}
	var out strings.Builder
	fmt.Fprintf(&out, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-MEDIA-SEQUENCE:0\n", stream.target)
	for i, segment := range stream.segments {
		fmt.Fprintf(&out, "#EXTINF:%.5f,\nseg/%d.aac\n", segment.Duration, i)
	}
	out.WriteString("#EXT-X-ENDLIST\n")
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, out.String())
}

func (b *audibleHLSBridge) serveSegment(w http.ResponseWriter, r *http.Request, token, name string) {
	stream := b.stream(token)
	index, err := strconv.Atoi(strings.TrimSuffix(name, ".aac"))
	if stream == nil || err != nil || index < 0 || index >= len(stream.segments) {
		problem(w, http.StatusNotFound, errors.New("unknown Audible segment"))
		return
	}
	segment := stream.segments[index]
	resp, err := b.get(r.Context(), segment.URI, segment.Offset, segment.Length)
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	if resp.ContentLength >= 0 && resp.ContentLength != segment.Length {
		problem(w, http.StatusBadGateway, fmt.Errorf("Audible sent %d bytes for a %d-byte segment", resp.ContentLength, segment.Length))
		return
	}
	tag := audibleHLSID3(segment.Start - stream.origin)
	w.Header().Set("Content-Type", "audio/aac")
	w.Header().Set("Content-Length", strconv.FormatInt(int64(len(tag))+segment.Length, 10))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(tag)
	_, _ = io.CopyN(w, resp.Body, segment.Length)
}

// audibleHLSID3 is an ID3v2.4 tag with the PRIV frame
// com.apple.streaming.transportStreamTimestamp (33-bit, 90 kHz).
func audibleHLSID3(start float64) []byte {
	syncsafe := func(n int) []byte {
		return []byte{byte(n>>21) & 0x7F, byte(n>>14) & 0x7F, byte(n>>7) & 0x7F, byte(n) & 0x7F}
	}
	data := []byte("com.apple.streaming.transportStreamTimestamp\x00")
	data = binary.BigEndian.AppendUint64(data, uint64(math.Round(start*90000))&(1<<33-1))
	frame := append(append(append([]byte("PRIV"), syncsafe(len(data))...), 0, 0), data...)
	return append(append([]byte("ID3\x04\x00\x00"), syncsafe(len(frame))...), frame...)
}
