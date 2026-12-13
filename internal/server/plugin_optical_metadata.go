package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Optional, explicit click-to-lookup from MusicBrainz. No community app can
// request arbitrary hosts/URLs, receive provider tokens or upload audio.
type opticalAlbumInfo struct {
	Title        string   `json:"title"`
	Artist       string   `json:"artist"`
	Year         string   `json:"year,omitempty"`
	DiscNumber   int      `json:"discNumber,omitempty"`
	TrackArtists []string `json:"trackArtists,omitempty"`
	TrackTitles  []string `json:"trackTitles"`
	CoverData    string   `json:"coverData,omitempty"`
	Source       string   `json:"source"`
}

var opticalMBID = regexp.MustCompile(`^[A-Za-z0-9._-]{28}$`)
var opticalReleaseID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var opticalMetadataState = struct {
	sync.Mutex
	entries     map[string]opticalMetadataCacheEntry
	lastRequest time.Time
	busy        bool
}{entries: map[string]opticalMetadataCacheEntry{}}

type opticalMetadataCacheEntry struct {
	album   opticalAlbumInfo
	expires time.Time
}

func opticalCachedAlbum(id string) (opticalAlbumInfo, bool) {
	opticalMetadataState.Lock()
	defer opticalMetadataState.Unlock()
	e, ok := opticalMetadataState.entries[id]
	return e.album, ok && time.Now().Before(e.expires)
}

var opticalHTTPClient = newOpticalHTTPClient()

func newOpticalHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 7 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || !opticalRemoteAllowed(req.URL) {
				return http.ErrUseLastResponse
			}
			return nil
		},
		Transport: &http.Transport{
			Proxy:                 nil,
			DisableKeepAlives:     true,
			MaxIdleConnsPerHost:   0,
			TLSHandshakeTimeout:   3 * time.Second,
			ResponseHeaderTimeout: 4 * time.Second,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				// A DNS override must not direct even allowlisted domains into
				// private/local targets. The request's TLS name is still checked.
				addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil {
					return nil, err
				}
				dialer := net.Dialer{Timeout: 3 * time.Second}
				for _, ip := range addresses {
					if !ip.IP.IsGlobalUnicast() || ip.IP.IsPrivate() || ip.IP.IsLoopback() ||
						ip.IP.IsLinkLocalUnicast() || ip.IP.IsUnspecified() {
						continue
					}
					return dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				}
				return nil, errors.New("remote host has no public address")
			},
		},
	}
}
func opticalRemoteAllowed(u *url.URL) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "musicbrainz.org" || host == "coverartarchive.org" || host == "archive.org" || strings.HasSuffix(host, ".archive.org")
}
func opticalFetchBounded(ctx context.Context, urlString string, max int64) ([]byte, string, error) {
	u, err := url.Parse(urlString)
	if err != nil || !opticalRemoteAllowed(u) {
		return nil, "", errors.New("metadata URL rejected")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlString, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "MuPiBox-NG-CD/0.2 (https://github.com/splitti/MuPiBox-NG)")
	req.Header.Set("Accept", "application/json,image/jpeg,image/png")
	resp, err := opticalHTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("metadata HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > max {
		return nil, "", errors.New("metadata response too large")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > max {
		return nil, "", errors.New("metadata response too large")
	}
	return data, resp.Header.Get("Content-Type"), nil
}
func opticalText(s string) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if len(s) > 140 {
		s = string([]rune(s)[:min(len([]rune(s)), 110)])
	}
	return s
}

type opticalArtistCredit struct {
	Name       string `json:"name"`
	JoinPhrase string `json:"joinphrase"`
}

func opticalCredit(parts []opticalArtistCredit) string {
	var out strings.Builder
	for _, p := range parts {
		out.WriteString(opticalText(p.Name) + p.JoinPhrase)
	}
	return opticalText(out.String())
}

type opticalMusicBrainzResponse struct {
	Releases []struct {
		ID           string                `json:"id"`
		Title        string                `json:"title"`
		ArtistCredit []opticalArtistCredit `json:"artist-credit"`
		Date         string                `json:"date"`
		Media        []struct {
			Position int `json:"position"`
			Discs    []struct {
				ID string `json:"id"`
			} `json:"discs"`
			Tracks []struct {
				Title        string                `json:"title"`
				ArtistCredit []opticalArtistCredit `json:"artist-credit"`
				Recording    struct {
					ArtistCredit []opticalArtistCredit `json:"artist-credit"`
					Title        string                `json:"title"`
				} `json:"recording"`
			} `json:"tracks"`
		} `json:"media"`
	} `json:"releases"`
}

func opticalParseMusicBrainz(data []byte, discID string, trackCount int) (opticalAlbumInfo, string, error) {
	var doc opticalMusicBrainzResponse
	if err := json.Unmarshal(data, &doc); err != nil {
		return opticalAlbumInfo{}, "", err
	}
	for _, release := range doc.Releases {
		if !opticalReleaseID.MatchString(release.ID) {
			continue
		}
		for _, medium := range release.Media {
			if len(medium.Tracks) != trackCount {
				continue
			}
			match := false
			for _, d := range medium.Discs {
				if d.ID == discID {
					match = true
					break
				}
			}
			if !match {
				continue
			}
			album := opticalAlbumInfo{Title: opticalText(release.Title), Source: "MusicBrainz"}
			album.Artist = opticalCredit(release.ArtistCredit)
			if len(release.Date) >= 4 && regexp.MustCompile(`^[0-9]{4}$`).MatchString(release.Date[:4]) {
				album.Year = release.Date[:4]
			}
			if medium.Position >= 1 && medium.Position <= 99 {
				album.DiscNumber = medium.Position
			}

			for _, track := range medium.Tracks {
				title := track.Title
				if title == "" {
					title = track.Recording.Title
				}
				album.TrackTitles = append(album.TrackTitles, opticalText(title))
				album.TrackArtists = append(album.TrackArtists, firstText(opticalCredit(track.ArtistCredit), opticalCredit(track.Recording.ArtistCredit), album.Artist))
			}
			return album, release.ID, nil
		}
	}
	return opticalAlbumInfo{}, "", errors.New("no exact MusicBrainz disc match")
}
func opticalGetCover(ctx context.Context, releaseID string) string {
	if !opticalReleaseID.MatchString(releaseID) {
		return ""
	}
	data, _, err := opticalFetchBounded(ctx, "https://coverartarchive.org/release/"+releaseID+"/front-250", 320*1024)
	if err != nil {
		return ""
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 {
		return ""
	}
	if format == "jpeg" {
		return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}

// Only one remote MusicBrainz lookup may be in flight. Do not hold the
// cache lock during network I/O: local CD playback must never block on it.
func opticalLookupMetadata(ctx context.Context, disc opticalDiscInfo) (opticalAlbumInfo, error) {
	if !opticalMBID.MatchString(disc.DiscID) {
		return opticalAlbumInfo{}, errors.New("invalid disc ID")
	}
	opticalMetadataState.Lock()
	if e, ok := opticalMetadataState.entries[disc.DiscID]; ok && time.Now().Before(e.expires) {
		opticalMetadataState.Unlock()
		if e.album.Source == "" {
			return opticalAlbumInfo{}, errors.New("disc metadata unavailable")
		}
		return e.album, nil
	}
	if opticalMetadataState.busy {
		opticalMetadataState.Unlock()
		return opticalAlbumInfo{}, errors.New("metadata lookup already running")
	}
	opticalMetadataState.busy = true
	delay := time.Until(opticalMetadataState.lastRequest.Add(1200 * time.Millisecond))
	opticalMetadataState.Unlock()
	defer func() {
		opticalMetadataState.Lock()
		opticalMetadataState.busy = false
		opticalMetadataState.Unlock()
	}()
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return opticalAlbumInfo{}, ctx.Err()
		case <-timer.C:
		}
	}
	opticalMetadataState.Lock()
	opticalMetadataState.lastRequest = time.Now()
	opticalMetadataState.Unlock()
	// Fixed endpoint; the remote server never receives user-controlled paths.
	data, _, err := opticalFetchBounded(ctx, "https://musicbrainz.org/ws/2/discid/"+disc.DiscID+
		"?inc=artists%2Bartist-credits%2Brecordings%2Bdiscids&fmt=json", 512*1024)
	album, releaseID := opticalAlbumInfo{}, ""
	if err == nil {
		album, releaseID, err = opticalParseMusicBrainz(data, disc.DiscID, disc.Tracks)
	}
	if err == nil {
		album.CoverData = opticalGetCover(ctx, releaseID)
	}
	opticalMetadataState.Lock()
	if len(opticalMetadataState.entries) >= 32 {
		for k := range opticalMetadataState.entries {
			delete(opticalMetadataState.entries, k)
			break
		}
	}
	ttl := 12 * time.Hour
	if err != nil {
		ttl = 10 * time.Minute
	}
	opticalMetadataState.entries[disc.DiscID] = opticalMetadataCacheEntry{album: album, expires: time.Now().Add(ttl)}
	opticalMetadataState.Unlock()
	return album, err
}
