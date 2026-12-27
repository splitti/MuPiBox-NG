package server

// Settings of the links app. They belong to the box, not to the app: an app
// can neither add an address nor open one. See plugin_links_guest.go.
import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"mupibox/internal/linkfilter"
	"mupibox/internal/qtguest"
	"mupibox/internal/store"
)

type communityLink struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	// Symbol is one of communityLinkSymbols, empty for the globe.
	Symbol string `json:"symbol,omitempty"`
	// Hosts deliver parts of the page, like pictures. They cannot be visited.
	Hosts []string `json:"hosts,omitempty"`
	// Profiles limits a favorite to these children, empty for everybody.
	Profiles []string `json:"profiles,omitempty"`
}

// communityLinkSymbols are drawn by CategorySymbol.qml.
var communityLinkSymbols = []string{"animal", "bell", "book", "game", "heart", "info", "light", "moon", "music", "radio", "star"}

type communityLinksConfig struct {
	AllowedURLs []string        `json:"allowedUrls"`
	Favorites   []communityLink `json:"favorites"`
}

var communityLinkConfigMu sync.Mutex

func validateCommunityLink(raw communityLink) (communityLink, error) {
	raw.Title = strings.TrimSpace(raw.Title)
	raw.URL = strings.TrimSpace(raw.URL)
	if len(raw.Title) < 1 || len(raw.Title) > 70 || len(raw.URL) > 1024 {
		return raw, errors.New("invalid link title or URL length")
	}
	for _, r := range raw.Title {
		if r < 32 || r == 127 {
			return raw, errors.New("invalid link title")
		}
	}
	u, err := url.Parse(raw.URL)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(raw.URL, "\\\r\n\t") {
		return raw, errors.New("only explicit http(s) URLs without credentials/fragments are permitted")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.ContainsAny(host, " %/\\") || len(host) > 253 {
		return raw, errors.New("invalid hostname")
	}
	if u.Port() != "" {
		if _, err := net.LookupPort("tcp", u.Port()); err != nil {
			return raw, errors.New("invalid port")
		}
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(host)
		if ip == nil && !strings.HasSuffix(host, ".local") {
			return raw, errors.New("unencrypted HTTP is limited to explicit LAN IP/.local hosts")
		}
		if ip != nil && !ip.IsPrivate() && !ip.IsLoopback() {
			return raw, errors.New("unencrypted HTTP requires private/loopback host")
		}
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return raw, errors.New("invalid host")
	}
	u.Host = strings.ToLower(u.Host)
	raw.URL = u.String()
	if raw.Symbol != "" && !slices.Contains(communityLinkSymbols, raw.Symbol) {
		return raw, errors.New("unknown symbol")
	}
	if len(raw.Hosts) > qtguest.MaxLinkHosts {
		return raw, fmt.Errorf("at most %d additional hosts", qtguest.MaxLinkHosts)
	}
	var hosts []string
	for _, h := range raw.Hosts {
		h = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".")
		if !linkfilter.ValidHost(h) {
			return raw, fmt.Errorf("invalid additional host %q", h)
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	raw.Hosts = hosts
	if len(raw.Profiles) > store.MaxParentalProfiles {
		return raw, errors.New("too many profiles")
	}
	for _, id := range raw.Profiles {
		if !store.ValidParentalProfileID(id) {
			return raw, errors.New("invalid profile")
		}
	}
	return raw, nil
}
func validateCommunityLinks(cfg communityLinksConfig) (communityLinksConfig, error) {
	if len(cfg.AllowedURLs) > 100 {
		return cfg, errors.New("at most 100 allowed URLs")
	}
	if len(cfg.Favorites) > 60 {
		return cfg, errors.New("at most 60 favorites")
	}
	seen := make(map[string]bool)
	out := communityLinksConfig{AllowedURLs: make([]string, 0, len(cfg.AllowedURLs)), Favorites: make([]communityLink, 0, len(cfg.Favorites))}
	for _, raw := range cfg.AllowedURLs {
		normalized, err := validateCommunityLink(communityLink{Title: "Allowed", URL: raw})
		if err != nil {
			return cfg, fmt.Errorf("allowed URL: %w", err)
		}
		if seen[normalized.URL] {
			return cfg, errors.New("duplicate allowed URL")
		}
		seen[normalized.URL] = true
		out.AllowedURLs = append(out.AllowedURLs, normalized.URL)
	}
	favoritesSeen := map[string]bool{}
	for _, fav := range cfg.Favorites {
		good, err := validateCommunityLink(fav)
		if err != nil {
			return cfg, fmt.Errorf("favorite: %w", err)
		}
		if !seen[good.URL] {
			return cfg, errors.New("favorite URL is not on whitelist")
		}
		if favoritesSeen[good.URL] {
			return cfg, errors.New("duplicate favorite URL")
		}
		favoritesSeen[good.URL] = true
		out.Favorites = append(out.Favorites, good)
	}
	return out, nil
}
func communityLinksPath() string {
	return filepath.Join(pluginAppManager().Root, "integrations", "links.json")
}
func loadCommunityLinks() (communityLinksConfig, error) {
	communityLinkConfigMu.Lock()
	defer communityLinkConfigMu.Unlock()
	var cfg communityLinksConfig
	data, err := os.ReadFile(communityLinksPath())
	if os.IsNotExist(err) {
		return communityLinksConfig{AllowedURLs: []string{}, Favorites: []communityLink{}}, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return validateCommunityLinks(cfg)
}
func saveCommunityLinks(cfg communityLinksConfig) error {
	communityLinkConfigMu.Lock()
	defer communityLinkConfigMu.Unlock()
	good, err := validateCommunityLinks(cfg)
	if err != nil {
		return err
	}
	path := communityLinksPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(good, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".links-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err = tmp.Write(payload); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
func (a *API) registerCommunityLinksRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/plugin-apps/links", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		cfg, err := loadCommunityLinks()
		if err != nil {
			problem(w, 500, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		unsupported := []string{}
		for _, link := range cfg.Favorites {
			if _, err := qtguest.PageHosts(link.URL); err != nil {
				unsupported = append(unsupported, link.URL)
			}
		}
		jsonResponse(w, 200, struct {
			communityLinksConfig
			Blocked     map[string][]string `json:"blocked"`
			Unsupported []string            `json:"unsupported"`
			Symbols     []string            `json:"symbols"`
			Missing     []string            `json:"missing"`
		}{cfg, a.blockedHosts(cfg), unsupported, communityLinkSymbols, qtguest.MissingLinksComponents()})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/links", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var cfg communityLinksConfig
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		d.DisallowUnknownFields()
		if err := d.Decode(&cfg); err != nil {
			problem(w, 400, err)
			return
		}
		var extra any
		if err := d.Decode(&extra); err != io.EOF {
			problem(w, 400, errors.New("invalid trailing payload"))
			return
		}
		if err := saveCommunityLinks(cfg); err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
}
func (a *API) pluginCommunityLinks(w http.ResponseWriter, method string, payload json.RawMessage) {
	if method == "links.open" {
		var arg struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(payload, &arg); err != nil {
			problem(w, 400, errors.New("invalid link request"))
			return
		}
		cfg, err := loadCommunityLinks()
		if err != nil {
			problem(w, 500, err)
			return
		}
		allowed := false
		for _, v := range cfg.AllowedURLs {
			if v == arg.URL {
				allowed = true
			}
		}
		if !allowed {
			problem(w, 403, errors.New("URL not on parent whitelist"))
			return
		}
		// An app never opens a page itself. The child taps in the list that
		// the touch interface draws for the links app.
		problem(w, http.StatusNotImplemented, errors.New("pages open from the links app on the touchscreen only"))
		return
	}
	cfg, err := loadCommunityLinks()
	if err != nil {
		problem(w, 500, err)
		return
	}
	profile := a.parentalRuntimeSnapshot().ActiveProfile
	seen := communityLinksConfig{AllowedURLs: []string{}, Favorites: []communityLink{}}
	for _, link := range cfg.Favorites {
		if linkVisible(link, profile) {
			seen.AllowedURLs = append(seen.AllowedURLs, link.URL)
			seen.Favorites = append(seen.Favorites, communityLink{Title: link.Title, URL: link.URL})
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, 200, seen)
}
