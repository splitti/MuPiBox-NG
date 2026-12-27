// Package audiobookshelf owns the security boundary for native ABS access.
// No provider-supplied URLs, filesystem paths, shell commands or player sockets.
package audiobookshelf

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"mupibox/internal/artwork"
)

const MaxJSON = 2 << 20

var identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func ValidID(id string) bool { return identifier.MatchString(id) }

type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}
type Library struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
}

func validateOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || !(u.Scheme == "http" || u.Scheme == "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || u.ForceQuery {
		return nil, errors.New("use the Audiobookshelf server origin (http/https, without credentials, path or query)")
	}
	if strings.Contains(u.Hostname(), "%") {
		return nil, errors.New("invalid server address")
	}
	u.Path = ""
	return u, nil
}
func allowedAddress(ip netip.Addr, privateOnly bool) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	// Block shared-address space and reserved infrastructure destinations.
	for _, p := range []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4")} {
		if p.Contains(ip) {
			return false
		}
	}
	if ip.IsPrivate() {
		return true
	}
	return !privateOnly && artwork.DisallowLocalAndPrivate(net.IP(ip.AsSlice())) == nil
}

// AddressAllowed is replaced by tests that run a local fake server.
var AddressAllowed = allowedAddress

func New(ctx context.Context, raw, token string, allowPrivateHTTP bool) (*Client, error) {
	u, err := validateOrigin(raw)
	if err != nil {
		return nil, err
	}
	if len(token) < 1 || len(token) > 4096 || strings.ContainsAny(token, "\r\n\x00") || strings.TrimSpace(token) != token {
		return nil, errors.New("invalid Audiobookshelf token")
	}
	if u.Scheme == "http" && !allowPrivateHTTP {
		return nil, errors.New("HTTPS is required unless explicitly allowing private LAN HTTP")
	}
	resolver := &net.Resolver{PreferGo: true}
	ips, err := resolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(ips) == 0 || len(ips) > 16 {
		return nil, errors.New("Audiobookshelf address cannot be resolved")
	}
	for _, ip := range ips {
		if !AddressAllowed(ip, u.Scheme == "http") {
			return nil, errors.New("Audiobookshelf address is not permitted")
		}
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	expected := net.JoinHostPort(u.Hostname(), port)
	transport := &http.Transport{Proxy: nil, ResponseHeaderTimeout: 10 * time.Second, IdleConnTimeout: 15 * time.Second, MaxIdleConnsPerHost: 2, MaxConnsPerHost: 4, ForceAttemptHTTP2: true}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != expected {
			return nil, errors.New("unexpected Audiobookshelf destination")
		}
		d := net.Dialer{Timeout: 4 * time.Second}
		for _, ip := range ips {
			if c, e := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); e == nil {
				return c, nil
			}
		}
		return nil, errors.New("Audiobookshelf connection failed")
	}
	return &Client{base: u, token: token, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }
func (c *Client) get(ctx context.Context, path string, q url.Values) (*http.Response, error) {
	u := *c.base
	u.Path = path
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid provider request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	r, err := c.http.Do(req)
	if err != nil {
		return nil, ErrUnreachable
	}
	if r.StatusCode != http.StatusOK {
		r.Body.Close()
		return nil, statusError(r.StatusCode)
	}
	return r, nil
}
func (c *Client) json(ctx context.Context, path string, q url.Values, dst any) error {
	return c.jsonUpTo(ctx, MaxJSON, path, q, dst)
}
func (c *Client) jsonUpTo(ctx context.Context, limit int, path string, q url.Values, dst any) error {
	r, err := c.get(ctx, path, q)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil || len(raw) > limit {
		return errors.New("Audiobookshelf response too large or unreadable")
	}
	if err = json.Unmarshal(raw, dst); err != nil {
		return errors.New("invalid Audiobookshelf response")
	}
	return nil
}
func (c *Client) Libraries(ctx context.Context) ([]Library, error) {
	var response struct {
		Libraries []Library `json:"libraries"`
	}
	if err := c.json(ctx, "/api/libraries", nil, &response); err != nil {
		return nil, err
	}
	if len(response.Libraries) > 512 {
		return nil, errors.New("too many Audiobookshelf libraries")
	}
	out := []Library{}
	seen := map[string]bool{}
	for _, l := range response.Libraries {
		if l.MediaType != "book" || !ValidID(l.ID) || seen[l.ID] || len(l.Name) > 512 {
			continue
		}
		seen[l.ID] = true
		out = append(out, l)
	}
	return out, nil
}

type Book struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Author string `json:"author,omitempty"`
}
type Page struct {
	Books []Book `json:"books"`
	Total int    `json:"total"`
}
type item struct {
	ID        string `json:"id"`
	LibraryID string `json:"libraryId"`
	MediaType string `json:"mediaType"`
	Missing   bool   `json:"isMissing"`
	Invalid   bool   `json:"isInvalid"`
	Media     struct {
		Metadata struct {
			Title  string `json:"title"`
			Author string `json:"authorName"`
		} `json:"metadata"`
		NumTracks  *int `json:"numTracks"`
		AudioFiles []struct {
			Ino      string  `json:"ino"`
			Index    int     `json:"index"`
			Exclude  bool    `json:"exclude"`
			Duration float64 `json:"duration"`
			Metadata struct {
				Ext      string `json:"ext"`
				Size     int64  `json:"size"`
				Filename string `json:"filename"`
			} `json:"metadata"`
		} `json:"audioFiles"`
	} `json:"media"`
}

func (c *Client) Books(ctx context.Context, libraryID string, page int) (Page, error) {
	if !ValidID(libraryID) || page < 0 || page > 999 {
		return Page{}, errors.New("invalid library or page")
	}
	var response struct {
		Results []item `json:"results"`
		Total   int    `json:"total"`
	}
	q := url.Values{"limit": {"50"}, "page": {fmt.Sprint(page)}, "minified": {"1"}, "sortBy": {"media.metadata.title"}}
	if err := c.json(ctx, "/api/libraries/"+libraryID+"/items", q, &response); err != nil {
		return Page{}, err
	}
	if len(response.Results) > 50 || response.Total < 0 || response.Total > 50000 {
		return Page{}, errors.New("invalid Audiobookshelf page")
	}
	out := Page{Books: []Book{}, Total: response.Total}
	for _, i := range response.Results {
		if i.LibraryID != libraryID || i.MediaType != "book" || i.Missing || i.Invalid || !ValidID(i.ID) || len(i.Media.Metadata.Title) > 512 {
			continue
		}
		if i.Media.NumTracks != nil && *i.Media.NumTracks == 0 {
			continue // an e-book without audio
		}
		author := i.Media.Metadata.Author
		if len(author) > 512 {
			author = ""
		}
		out.Books = append(out.Books, Book{ID: i.ID, Title: i.Media.Metadata.Title, Author: author})
	}
	return out, nil
}

// Search asks the server's own search for books of one library.
func (c *Client) Search(ctx context.Context, libraryID, query string, limit int) ([]Book, error) {
	if !ValidID(libraryID) || limit < 1 || limit > 25 {
		return nil, errors.New("invalid search")
	}
	var response struct {
		Book []struct {
			LibraryItem item `json:"libraryItem"`
		} `json:"book"`
	}
	q := url.Values{"q": {query}, "limit": {fmt.Sprint(limit)}}
	if err := c.jsonUpTo(ctx, 8<<20, "/api/libraries/"+libraryID+"/search", q, &response); err != nil {
		return nil, err
	}
	out := []Book{}
	for _, hit := range response.Book {
		i := hit.LibraryItem
		if len(out) >= limit || i.LibraryID != libraryID || i.MediaType != "book" || i.Missing || i.Invalid ||
			!ValidID(i.ID) || len(i.Media.Metadata.Title) > 512 {
			continue
		}
		// An e-book without audio. The search may leave the track count out.
		if i.Media.NumTracks != nil && *i.Media.NumTracks == 0 || i.Media.NumTracks == nil && len(i.Media.AudioFiles) == 0 {
			continue
		}
		author := i.Media.Metadata.Author
		if len(author) > 512 {
			author = ""
		}
		out = append(out, Book{ID: i.ID, Title: i.Media.Metadata.Title, Author: author})
	}
	return out, nil
}

const MaxBookBytes int64 = 2 << 30
const MaxTrackBytes int64 = 1 << 30

type Track struct {
	Ino   string
	Index int
	Ext   string
	Size  int64
}
type Plan struct {
	ID, Title string
	LibraryID string
	Tracks    []Track
	Size      int64
}

func allowedExtension(ext string) bool {
	switch ext {
	case ".mp3", ".m4a", ".m4b", ".flac", ".ogg", ".opus", ".wav", ".aac":
		return true
	}
	return false
}
func (c *Client) Plan(ctx context.Context, libraryID, bookID string) (Plan, error) {
	if !ValidID(libraryID) || !ValidID(bookID) {
		return Plan{}, errors.New("invalid library or book identifier")
	}
	var book item
	if err := c.json(ctx, "/api/items/"+bookID, url.Values{"expanded": {"1"}}, &book); err != nil {
		return Plan{}, err
	}
	if book.ID != bookID || book.LibraryID != libraryID || book.MediaType != "book" || book.Missing || book.Invalid || len(book.Media.AudioFiles) > 512 {
		return Plan{}, errors.New("book is not available in the selected library")
	}
	plan := Plan{ID: bookID, LibraryID: libraryID, Title: book.Media.Metadata.Title}
	if len(plan.Title) > 512 {
		return Plan{}, errors.New("book title too long")
	}
	seen := map[string]bool{}
	indexes := map[int]bool{}
	for _, f := range book.Media.AudioFiles {
		if f.Exclude || f.Index < 0 {
			continue
		}
		ext := strings.ToLower(f.Metadata.Ext)
		if !ValidID(f.Ino) || seen[f.Ino] || indexes[f.Index] || f.Index < 0 || f.Index > 10000 || !allowedExtension(ext) || f.Metadata.Size <= 0 || f.Metadata.Size > MaxTrackBytes {
			return Plan{}, errors.New("invalid audiobook track metadata")
		}
		plan.Size += f.Metadata.Size
		if plan.Size > MaxBookBytes {
			return Plan{}, errors.New("book exceeds offline import limit")
		}
		seen[f.Ino] = true
		indexes[f.Index] = true
		plan.Tracks = append(plan.Tracks, Track{Ino: f.Ino, Index: f.Index, Ext: ext, Size: f.Metadata.Size})
	}
	if len(plan.Tracks) == 0 {
		return Plan{}, errors.New("book has no importable audio tracks")
	}
	sort.Slice(plan.Tracks, func(i, j int) bool { return plan.Tracks[i].Index < plan.Tracks[j].Index })
	return plan, nil
}
func audioHeaderMatches(ext string, b []byte) bool {
	if len(b) < 12 {
		return false
	}
	switch ext {
	case ".mp3":
		return bytes.HasPrefix(b, []byte("ID3")) || (b[0] == 0xff && b[1]&0xe0 == 0xe0)
	case ".aac":
		return b[0] == 0xff && b[1]&0xf0 == 0xf0
	case ".m4a", ".m4b":
		return string(b[4:8]) == "ftyp"
	case ".wav":
		return string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
	case ".flac":
		return string(b[:4]) == "fLaC"
	case ".ogg", ".opus":
		return string(b[:4]) == "OggS"
	}
	return false
}
func (c *Client) Download(ctx context.Context, bookID string, t Track, dst io.Writer) error {
	if !ValidID(bookID) || !ValidID(t.Ino) || !allowedExtension(t.Ext) || t.Size < 12 || t.Size > MaxTrackBytes {
		return errors.New("invalid audio download")
	}
	r, err := c.get(ctx, "/api/items/"+bookID+"/file/"+t.Ino+"/download", nil)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.ContentLength >= 0 && r.ContentLength != t.Size {
		return errors.New("download size changed")
	}
	if enc := r.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return errors.New("unexpected download encoding")
	}
	reader := bufio.NewReader(r.Body)
	header, err := reader.Peek(12)
	if err != nil || !audioHeaderMatches(t.Ext, header) {
		return errors.New("response is not the expected audio format")
	}
	n, err := io.Copy(dst, io.LimitReader(reader, t.Size))
	if err != nil || n != t.Size {
		return errors.New("incomplete audiobook download")
	}
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF {
		return errors.New("download exceeds expected length")
	}
	return nil
}

// ImportKey is a stable non-secret identifier for deduplication. No credentials
// or raw provider URLs are written to the media directory.
func (c *Client) ImportKey(p Plan) (string, error) {
	if !ValidID(p.ID) || !ValidID(p.LibraryID) {
		return "", errors.New("invalid audiobook identity")
	}
	port := c.base.Port()
	if port == "" {
		if c.base.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	origin := c.base.Scheme + "://" + net.JoinHostPort(strings.ToLower(c.base.Hostname()), port)
	sum := sha256.Sum256([]byte(origin + "\x00" + p.LibraryID + "\x00" + p.ID))
	return fmt.Sprintf("%x", sum[:16]), nil
}

const MaxCoverBytes int64 = 4 << 20
const maxCoverPixels = 4_000_000

// DownloadCover uses only a fixed authenticated endpoint and re-encodes
// bounded JPEG/PNG input, stripping remote metadata. Never use coverPath.
func (c *Client) DownloadCover(ctx context.Context, bookID string, dst io.Writer) error {
	if !ValidID(bookID) {
		return errors.New("invalid audiobook identifier")
	}
	r, err := c.get(ctx, "/api/items/"+bookID+"/cover", url.Values{"width": {"600"}, "format": {"jpeg"}})
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if enc := r.Header.Get("Content-Encoding"); enc != "" && enc != "identity" {
		return errors.New("unexpected cover encoding")
	}
	if r.ContentLength > MaxCoverBytes {
		return errors.New("cover too large")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxCoverBytes+1))
	if err != nil || int64(len(raw)) > MaxCoverBytes {
		return errors.New("cover too large or unreadable")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 || cfg.Width*cfg.Height > maxCoverPixels {
		return errors.New("invalid cover image")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return errors.New("invalid cover image")
	}
	var output bytes.Buffer
	if err = jpeg.Encode(&output, img, &jpeg.Options{Quality: 85}); err != nil || int64(output.Len()) > MaxCoverBytes {
		return errors.New("cannot encode cover")
	}
	_, err = io.Copy(dst, &output)
	return err
}
