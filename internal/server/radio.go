package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

// validateRadioStreamURL is the radio equivalent of validateArtworkCoverURL
// in spotify_content.go, but deliberately a different, looser policy: a
// stream URL is not the same threat model as an admin-supplied artwork
// URL. Artwork is fetched by the server itself and the downloaded bytes
// are stored to disk and served back to any browser that loads them
// (direct read-back of whatever the URL returned), so it must never be
// allowed to reach an internal/private address at all. A radio stream is
// handed to mpv, which just plays audio -- there is no read-back channel
// that exfiltrates a private service's response to the admin, and a real,
// common use case (a household's own Icecast/Shoutcast server on the LAN)
// legitimately needs a private address. So this only enforces an explicit
// scheme allowlist (http/https -- the two schemes mpv and virtually every
// real internet-radio/Icecast/Shoutcast stream and .m3u/.pls playlist
// actually use) and a non-empty host, and never blocks private/loopback
// addresses the way validateArtworkCoverURL does.
func validateRadioStreamURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid stream url: %w", err)
	}
	switch parsed.Scheme {
	case "http", "https":
	default:
		return fmt.Errorf("stream url must use http or https, not %q", parsed.Scheme)
	}
	if strings.TrimSpace(parsed.Hostname()) == "" {
		return errors.New("stream url must have a host")
	}
	return nil
}

var radioBrowserAPIBase string

type radioBrowserStation struct {
	StationUUID string `json:"stationuuid"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	URLResolved string `json:"url_resolved"`
	Favicon     string `json:"favicon"`
	Homepage    string `json:"homepage"`
	Tags        string `json:"tags"`
	Country     string `json:"country"`
	CountryCode string `json:"countrycode"`
	State       string `json:"state"`
	Language    string `json:"language"`
	Codec       string `json:"codec"`
	Bitrate     int    `json:"bitrate"`
	Votes       int    `json:"votes"`
	ClickCount  int    `json:"clickcount"`
	LastCheckOK int    `json:"lastcheckok"`
}

type radioSearchItem struct {
	StationUUID  string `json:"station_uuid"`
	Name         string `json:"name"`
	StreamURL    string `json:"stream_url"`
	Cover        string `json:"cover,omitempty"`
	CoverPreview string `json:"cover_preview,omitempty"`
	Homepage     string `json:"-"`
	Country      string `json:"country,omitempty"`
	CountryCode  string `json:"country_code,omitempty"`
	State        string `json:"state,omitempty"`
	Language     string `json:"language,omitempty"`
	Codec        string `json:"codec,omitempty"`
	Bitrate      int    `json:"bitrate,omitempty"`
	Tags         string `json:"tags,omitempty"`
	Votes        int    `json:"votes,omitempty"`
	ClickCount   int    `json:"click_count,omitempty"`
}

func radioBrowserBases(ctx context.Context) []string {
	if base := strings.TrimRight(strings.TrimSpace(radioBrowserAPIBase), "/"); base != "" {
		return []string{base}
	}
	// Radio Browser asks clients to resolve all.api.radio-browser.info and
	// reverse-resolve the returned IPs to the active mirror hostnames. Keep
	// a pair of public mirrors as a fallback so DNS/PTR trouble does not
	// disable search entirely.
	seen := map[string]bool{}
	out := []string{}
	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if ips, err := net.DefaultResolver.LookupHost(lookupCtx, "all.api.radio-browser.info"); err == nil {
		for _, ip := range ips {
			names, err := net.DefaultResolver.LookupAddr(lookupCtx, ip)
			if err != nil {
				continue
			}
			for _, name := range names {
				name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
				if !strings.HasSuffix(name, ".api.radio-browser.info") {
					continue
				}
				base := "https://" + name
				if !seen[base] {
					seen[base] = true
					out = append(out, base)
				}
			}
		}
	}
	for _, base := range []string{"https://de1.api.radio-browser.info", "https://nl1.api.radio-browser.info"} {
		if !seen[base] {
			seen[base] = true
			out = append(out, base)
		}
	}
	return out
}

func normalizeRadioBrowserFavicon(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || strings.TrimSpace(parsed.Hostname()) == "" {
		return ""
	}
	// Browser search results are rendered from the HTTPS admin page. Upgrade
	// Radio Browser's legacy HTTP favicon URLs so they do not become mixed
	// content. If that host has no HTTPS endpoint the lazy preview proxy below
	// simply falls back to the generated station placeholder.
	if parsed.Scheme == "http" {
		parsed.Scheme = "https"
	}
	if parsed.Scheme != "https" {
		return ""
	}
	result := parsed.String()
	if err := validateArtworkCoverURL(result); err != nil {
		return ""
	}
	return result
}

func normalizeRadioHomepage(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || strings.TrimSpace(parsed.Hostname()) == "" {
		return ""
	}
	if parsed.Scheme == "http" {
		parsed.Scheme = "https"
	}
	if parsed.Scheme != "https" {
		return ""
	}
	parsed.Fragment = ""
	return parsed.String()
}

func radioHomepageDefaultFavicon(homepage string) string {
	parsed, err := url.Parse(normalizeRadioHomepage(homepage))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	parsed.Path = "/favicon.ico"
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	candidate := parsed.String()
	if err := validateArtworkCoverURL(candidate); err != nil {
		return ""
	}
	return candidate
}

var (
	radioLinkTagRE  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	radioRelAttrRE  = regexp.MustCompile(`(?is)\brel\s*=\s*["']([^"']+)["']`)
	radioHrefAttrRE = regexp.MustCompile(`(?is)\bhref\s*=\s*["']([^"']+)["']`)
)

func radioHomepageIconCandidates(baseRaw string, body []byte) []string {
	base, err := url.Parse(normalizeRadioHomepage(baseRaw))
	if err != nil || base.Hostname() == "" {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	for _, tag := range radioLinkTagRE.FindAll(body, -1) {
		relMatch := radioRelAttrRE.FindSubmatch(tag)
		hrefMatch := radioHrefAttrRE.FindSubmatch(tag)
		if len(relMatch) < 2 || len(hrefMatch) < 2 {
			continue
		}
		rel := strings.ToLower(string(relMatch[1]))
		if !strings.Contains(rel, "icon") {
			continue
		}
		href := strings.TrimSpace(string(hrefMatch[1]))
		ref, err := url.Parse(href)
		if err != nil {
			continue
		}
		resolved := base.ResolveReference(ref)
		if resolved.Scheme == "http" {
			resolved.Scheme = "https"
		}
		candidate := resolved.String()
		if validateArtworkCoverURL(candidate) != nil || seen[candidate] {
			continue
		}
		seen[candidate] = true
		out = append(out, candidate)
	}
	return out
}

func searchRadioBrowser(ctx context.Context, query string) ([]radioSearchItem, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 2 {
		return nil, errors.New("radio search requires at least 2 characters")
	}
	params := url.Values{}
	params.Set("name", query)
	params.Set("hidebroken", "true")
	params.Set("order", "clickcount")
	params.Set("reverse", "true")
	params.Set("limit", "24")
	path := "/json/stations/search?" + params.Encode()

	var lastErr error
	for _, base := range radioBrowserBases(ctx) {
		attemptCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, base+path, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "MuPiBox-NG/0.1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			continue
		}
		var rows []radioBrowserStation
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&rows)
		_ = resp.Body.Close()
		cancel()
		if resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("radio browser returned %s", resp.Status)
			continue
		}
		if decodeErr != nil {
			lastErr = decodeErr
			continue
		}
		out := make([]radioSearchItem, 0, len(rows))
		seen := map[string]bool{}
		for _, row := range rows {
			streamURL := strings.TrimSpace(row.URLResolved)
			if streamURL == "" {
				streamURL = strings.TrimSpace(row.URL)
			}
			if strings.TrimSpace(row.Name) == "" || validateRadioStreamURL(streamURL) != nil {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(row.StationUUID))
			if key == "" {
				key = strings.ToLower(streamURL)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			stationUUID := strings.TrimSpace(row.StationUUID)
			cover := normalizeRadioBrowserFavicon(row.Favicon)
			out = append(out, radioSearchItem{
				StationUUID: stationUUID,
				Name:        strings.TrimSpace(row.Name),
				StreamURL:   streamURL,
				Cover:       cover,
				Homepage:    normalizeRadioHomepage(row.Homepage),
				Country:     strings.TrimSpace(row.Country),
				CountryCode: strings.TrimSpace(row.CountryCode),
				State:       strings.TrimSpace(row.State),
				Language:    strings.TrimSpace(row.Language),
				Codec:       strings.TrimSpace(row.Codec),
				Bitrate:     row.Bitrate,
				Tags:        strings.TrimSpace(row.Tags),
				Votes:       row.Votes,
				ClickCount:  row.ClickCount,
			})
		}
		return out, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no radio browser mirror available")
	}
	return nil, lastErr
}

func (a *API) fetchRadioSearchArtwork(ctx context.Context, stationUUID, coverURL string) string {
	if a.ArtworkCache == nil || strings.TrimSpace(coverURL) == "" {
		return ""
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(coverURL); err != nil {
			return ""
		}
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	key := "radio-search:" + strings.TrimSpace(stationUUID) + ":" + strings.TrimSpace(coverURL)
	diskPath, err := a.ArtworkCache.Fetch(fetchCtx, key, coverURL)
	if err != nil {
		return ""
	}
	return "/api/artwork/" + filepath.Base(diskPath)
}

func (a *API) discoverRadioHomepageIcons(ctx context.Context, homepage string) []string {
	homepage = normalizeRadioHomepage(homepage)
	if homepage == "" || a.ArtworkCache == nil || a.ArtworkCache.Client == nil {
		return nil
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(homepage); err != nil {
			return nil
		}
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, homepage, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("User-Agent", "MuPiBox-NG/0.1")
	resp, err := a.ArtworkCache.Client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil || len(body) == 0 {
		return nil
	}
	return radioHomepageIconCandidates(homepage, body)
}

func (a *API) prepareRadioSearchArtwork(ctx context.Context, items []radioSearchItem) {
	if a.ArtworkCache == nil || len(items) == 0 {
		return
	}
	// Search results are capped at 24. Six workers keep initial search latency
	// bounded while still allowing several provider/CDN logos to resolve in
	// parallel. Each individual network operation has its own 2.5 s cap.
	const workers = 6
	jobs := make(chan int)
	var wg sync.WaitGroup
	for n := 0; n < workers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				item := &items[idx]
				candidates := []string{}
				if item.Cover != "" {
					candidates = append(candidates, item.Cover)
				}
				if fallback := radioHomepageDefaultFavicon(item.Homepage); fallback != "" && fallback != item.Cover {
					candidates = append(candidates, fallback)
				}
				for _, candidate := range candidates {
					if served := a.fetchRadioSearchArtwork(ctx, item.StationUUID, candidate); served != "" {
						item.Cover = candidate
						item.CoverPreview = served
						goto nextItem
					}
				}
				for _, candidate := range a.discoverRadioHomepageIcons(ctx, item.Homepage) {
					if served := a.fetchRadioSearchArtwork(ctx, item.StationUUID, candidate); served != "" {
						item.Cover = candidate
						item.CoverPreview = served
						break
					}
				}
			nextItem:
			}
		}()
	}
	for idx := range items {
		select {
		case jobs <- idx:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		}
	}
	close(jobs)
	wg.Wait()
}

func radioStationView(s store.RadioStation) map[string]any {
	return map[string]any{
		"id": s.ID, "row_id": s.RowID, "name": s.Name, "display_name": s.DisplayName,
		"stream_url": s.StreamURL, "sort_order": s.SortOrder, "created_at": s.CreatedAt,
		"artwork_url": s.ArtworkURL, "artwork_cache_path": s.ArtworkCachePath,
	}
}

// radioItemsForRow renders a "radio" navigation row's bound stations as
// HomeItems that play directly (a station is never a browse container,
// unlike a Spotify artist/album/playlist) -- mirrors
// spotifyContentItemsForRow's shape in spotify_content.go, but sets
// Command directly the way localLibraryItems does for the same reason:
// tapping the card must start playback immediately, not open a browse
// view first.
func (a *API) radioItemsForRow(row HomeRowConfig) []HomeItem {
	if a.Store == nil {
		return []HomeItem{}
	}
	stations, err := a.Store.ListRadioStations(row.ID)
	if err != nil {
		log.Printf("radio: list stations for row %s: %v", row.ID, err)
		return []HomeItem{}
	}
	items := make([]HomeItem, 0, len(stations))
	for _, st := range stations {
		items = append(items, HomeItem{
			ID: st.ID, Kind: "radio-station", Title: st.DisplayName,
			Subtitle: "Radio", Cover: a.radioStationCover(st), Provider: "radio",
			OfflineAvailable: false, CreatedAt: st.CreatedAt,
			Command:          core.Command{Action: "radio", StreamURL: st.StreamURL, Title: st.DisplayName, TrackID: st.ID, Cover: a.radioStationCover(st)},
			Capabilities:     CapabilitiesForKind("radio-station"),
			SpeechSourceType: "radio-station", SpeechSourceRef: st.ID,
		})
	}
	return items
}

// radioStationCover mirrors spotifyItemCover's cached-first-then-remote
// fallback exactly. ArtworkCachePath already holds the full servable path
// ("/api/artwork/<hash>.<ext>", see cacheRadioStationArtwork), never a raw
// disk path.
func (a *API) radioStationCover(st store.RadioStation) string {
	if st.ArtworkCachePath != "" {
		return st.ArtworkCachePath
	}
	return st.ArtworkURL
}

// cacheRadioStationArtwork mirrors cacheSpotifyArtwork exactly, aside from
// the looser artwork-fetch guard already documented on
// validateArtworkCoverURL -- a station's optional logo is still
// server-fetched and served back to the browser, so it stays on the
// strict SSRF-guarded path artwork always uses, never the permissive
// stream-URL one above.
func (a *API) cacheRadioStationArtwork(ctx context.Context, st store.RadioStation, coverURL string) string {
	if a.ArtworkCache == nil || strings.TrimSpace(coverURL) == "" {
		return ""
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(coverURL); err != nil {
			log.Printf("artwork: refusing to fetch cover url for radio station %s: %v", st.ID, err)
			return ""
		}
	}
	key := "radio:" + st.ID
	diskPath, err := a.ArtworkCache.Fetch(ctx, key, coverURL)
	if err != nil {
		log.Printf("artwork: caching %s failed, falling back to remote url: %v", key, err)
		return ""
	}
	served := "/api/artwork/" + filepath.Base(diskPath)
	if err := a.Store.UpdateRadioStationArtwork(st.ID, coverURL, served); err != nil {
		log.Printf("radio: persist artwork cache path for %s: %v", st.ID, err)
	}
	return served
}

// registerRadioSpeech registers every currently-bound radio station's
// display name (LOW priority) -- called from RegisterAllSpeakableContent
// alongside the local library and Spotify walks. Mirrors
// registerSpotifySpeech in spotify_content.go exactly: a bulk re-walk of
// ListAllRadioStations (not just of the currently displayed Home rows) so
// a TTS generation switch (voice/language) re-renders every station's
// name, not only ones an admin happens to touch afterwards. A single
// station's EnsureText failure is swallowed and the walk continues with
// the next station, the same "never block the bulk run on one bad entry"
// behaviour registerSpotifySpeech already has.
func (a *API) registerRadioSpeech(ctx context.Context) {
	stations, err := a.Store.ListAllRadioStations()
	if err != nil {
		return
	}
	for _, station := range stations {
		if ctx.Err() != nil {
			return
		}
		_ = a.CurrentTTSManager().EnsureText(ctx, "radio-station", station.ID, station.DisplayName, tts.PriorityLow)
	}
}

func (a *API) removeCachedRadioArtwork(servedPath string) {
	if a.ArtworkCache == nil || strings.TrimSpace(servedPath) == "" {
		return
	}
	diskPath := filepath.Join(a.ArtworkCache.Dir, filepath.Base(servedPath))
	if err := os.Remove(diskPath); err != nil && !os.IsNotExist(err) {
		log.Printf("artwork: removing cached file %s failed: %v", diskPath, err)
	}
}

type radioStationCreateRequest struct {
	RowID       string `json:"row_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	StreamURL   string `json:"stream_url"`
	Cover       string `json:"cover"`
}

type radioStationUpdateRequest struct {
	DisplayName string `json:"display_name"`
	StreamURL   string `json:"stream_url"`
}

const maxRadioCoverUploadSize = 5 << 20

// registerRadioRoutes wires the admin CRUD surface for internet-radio
// stations. Mirrors registerSpotifyContentRoutes' shape and error handling
// (see spotify_content.go) so the two admin surfaces behave identically.
func (a *API) registerRadioRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/radio/search", func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		if len([]rune(query)) < 2 {
			problem(w, http.StatusBadRequest, errors.New("radio search requires at least 2 characters"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		items, err := searchRadioBrowser(ctx, query)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		a.prepareRadioSearchArtwork(ctx, items)
		jsonResponse(w, http.StatusOK, map[string]any{
			"provider": "radio-browser",
			"items":    items,
		})
	})

	mux.HandleFunc("GET /api/admin/radio/stations", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		rowID := r.URL.Query().Get("row_id")
		if strings.TrimSpace(rowID) == "" {
			problem(w, http.StatusBadRequest, errors.New("row_id is required"))
			return
		}
		stations, err := a.Store.ListRadioStations(rowID)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		sort.Slice(stations, func(i, j int) bool { return stations[i].SortOrder < stations[j].SortOrder })
		views := make([]map[string]any, 0, len(stations))
		for _, st := range stations {
			views = append(views, radioStationView(st))
		}
		jsonResponse(w, 200, map[string]any{"items": views})
	})

	mux.HandleFunc("POST /api/admin/radio/stations", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var req radioStationCreateRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxJSONRequestBody)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := validateRadioStreamURL(req.StreamURL); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		station, err := a.Store.InsertRadioStation(req.RowID, store.RadioStation{
			Name: req.Name, DisplayName: req.DisplayName, StreamURL: req.StreamURL,
			ArtworkURL: strings.TrimSpace(req.Cover),
		})
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if served := a.cacheRadioStationArtwork(r.Context(), station, req.Cover); served != "" {
			station.ArtworkCachePath = served
			station.ArtworkURL = req.Cover
		}
		// Low-priority TTS, exactly like a newly added Spotify content item
		// (see TestSpotifyContentItemRegistersLowPriorityTTSJob): never
		// blocks station creation on a TTS failure.
		a.autoEnsureTTS(r.Context(), "radio-station", station.ID, station.DisplayName, tts.PriorityLow)
		jsonResponse(w, 200, radioStationView(station))
	})

	mux.HandleFunc("PUT /api/admin/radio/stations/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		id := r.PathValue("id")
		var req radioStationUpdateRequest
		r.Body = http.MaxBytesReader(w, r.Body, maxJSONRequestBody)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := validateRadioStreamURL(req.StreamURL); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.Store.UpdateRadioStation(id, req.DisplayName, req.StreamURL); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		station, ok, err := a.Store.GetRadioStationByID(id)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !ok {
			problem(w, http.StatusNotFound, fmt.Errorf("radio station %q not found", id))
			return
		}
		// Same non-blocking, low-priority TTS pre-render as create: an edited
		// display_name needs a new spoken rendering too (see
		// TestSpotifyContentItemRegistersLowPriorityTTSJob for the pattern
		// this mirrors).
		a.autoEnsureTTS(r.Context(), "radio-station", station.ID, station.DisplayName, tts.PriorityLow)
		jsonResponse(w, 200, radioStationView(station))
	})

	mux.HandleFunc("POST /api/admin/radio/stations/{id}/cover", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		if a.ArtworkCache == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("artwork cache unavailable"))
			return
		}
		id := r.PathValue("id")
		station, ok, err := a.Store.GetRadioStationByID(id)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !ok {
			problem(w, http.StatusNotFound, fmt.Errorf("radio station %q not found", id))
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxRadioCoverUploadSize+1024*1024)
		if err := r.ParseMultipartForm(maxRadioCoverUploadSize); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid radio cover upload"))
			return
		}
		file, _, err := r.FormFile("cover")
		if err != nil {
			problem(w, http.StatusBadRequest, errors.New("radio cover is missing"))
			return
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, maxRadioCoverUploadSize+1))
		if err != nil || len(raw) > maxRadioCoverUploadSize {
			problem(w, http.StatusBadRequest, errors.New("radio cover is too large"))
			return
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || (format != "png" && format != "jpeg" && format != "gif") {
			problem(w, http.StatusBadRequest, errors.New("radio cover must be PNG, JPEG or GIF"))
			return
		}
		if cfg.Width < 32 || cfg.Height < 32 || cfg.Width > 4096 || cfg.Height > 4096 {
			problem(w, http.StatusBadRequest, errors.New("radio cover dimensions are unsupported"))
			return
		}
		contentType := "image/" + format
		if format == "jpeg" {
			contentType = "image/jpeg"
		}
		diskPath, err := a.ArtworkCache.Put("radio:"+station.ID, raw, contentType)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		served := "/api/artwork/" + filepath.Base(diskPath)
		if err := a.Store.UpdateRadioStationArtwork(station.ID, "", served); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		station.ArtworkURL = ""
		station.ArtworkCachePath = served
		jsonResponse(w, http.StatusOK, radioStationView(station))
	})

	mux.HandleFunc("DELETE /api/admin/radio/stations/{id}/cover", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		id := r.PathValue("id")
		station, ok, err := a.Store.GetRadioStationByID(id)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !ok {
			problem(w, http.StatusNotFound, fmt.Errorf("radio station %q not found", id))
			return
		}
		a.removeCachedRadioArtwork(station.ArtworkCachePath)
		if err := a.Store.UpdateRadioStationArtwork(station.ID, "", ""); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		station.ArtworkURL = ""
		station.ArtworkCachePath = ""
		jsonResponse(w, http.StatusOK, radioStationView(station))
	})

	mux.HandleFunc("DELETE /api/admin/radio/stations/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		id := r.PathValue("id")
		if station, ok, err := a.Store.GetRadioStationByID(id); err == nil && ok {
			a.removeCachedRadioArtwork(station.ArtworkCachePath)
		}
		if err := a.Store.DeleteRadioStation(id); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"deleted": id})
	})
}
