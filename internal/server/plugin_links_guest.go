package server

// The links app: the touch interface draws the list itself, and a tap opens the
// page in an isolated browser. The backend decides what is opened, holds the
// only way to the network and ends the page when parents or limits say so.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"maps"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"mupibox/internal/linkfilter"
	"mupibox/internal/memguard"
	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
)

const (
	linksAppID = "community.mupi-links"
	// linksRuntime is only spoken between backend and touch interface. The
	// package itself is an ordinary app without any code that would run here.
	linksRuntime = "links"
	// linksStartMemory is what an ordinary page needs besides the reserve.
	linksStartMemory = 330 << 20
	linksCheckEvery  = 2 * time.Second
)

// touchRuntime names the renderer the touch interface has to use.
func touchRuntime(app pluginapps.App) string {
	if app.ID == linksAppID && slices.ContainsFunc(app.Integrations, func(i pluginapps.Integration) bool { return i.Use == "links" }) {
		return linksRuntime
	}
	return app.Runtime
}

// linkID names a favorite without repeating its address.
func linkID(address string) string {
	sum := sha256.Sum256([]byte(address))
	return hex.EncodeToString(sum[:8])
}

// linkVisible reports whether the profile in use may see a favorite.
func linkVisible(link communityLink, profile string) bool {
	return len(link.Profiles) == 0 || slices.Contains(link.Profiles, profile)
}

// linksAppReady reports why the app may not be used now, as a fixed code.
func (a *API) linksAppReady(manager *pluginapps.Manager) string {
	if a.StandbyActive() || !a.communityAppsEnabled() {
		return "blocked"
	}
	if err := a.parentalPlaybackAllowed("games"); err != nil {
		return "blocked"
	}
	if err := a.parentalGameAllowed(linksAppID); err != nil {
		return "blocked"
	}
	app, err := manager.Lookup(linksAppID)
	if err != nil || !app.Enabled || touchRuntime(app) != linksRuntime {
		return "app_unavailable"
	}
	if granted, err := manager.EffectivePermissions(linksAppID); err != nil || !slices.Contains(granted, "links") {
		return "permission_required"
	}
	return ""
}

// linkFor returns a favorite of the profile in use.
func (a *API) linkFor(id string) (communityLink, bool) {
	cfg, err := loadCommunityLinks()
	if err != nil {
		return communityLink{}, false
	}
	profile := a.parentalRuntimeSnapshot().ActiveProfile
	for _, link := range cfg.Favorites {
		if linkID(link.URL) == id && linkVisible(link, profile) {
			return link, true
		}
	}
	return communityLink{}, false
}

func linksProblem(w http.ResponseWriter, status int, code string) {
	jsonResponse(w, status, map[string]string{"code": code})
}

// linksNativeRequest keeps pages and other devices away: only the touch
// interface on the box itself sends JSON without a browser origin.
func linksNativeRequest(r *http.Request) bool {
	return touchRequestIsLocal(r) && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == ""
}

func (a *API) registerLinksGuestRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	mux.HandleFunc("GET /api/plugin-apps/touch/links", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !linksNativeRequest(r) {
			linksProblem(w, http.StatusForbidden, "local_host_required")
			return
		}
		if code := a.linksAppReady(manager); code != "" {
			linksProblem(w, http.StatusForbidden, code)
			return
		}
		cfg, err := loadCommunityLinks()
		if err != nil {
			linksProblem(w, http.StatusInternalServerError, "settings")
			return
		}
		type entry struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			Symbol string `json:"symbol"`
		}
		list := []entry{}
		profile := a.parentalRuntimeSnapshot().ActiveProfile
		for _, link := range cfg.Favorites {
			if _, err := qtguest.PageHosts(link.URL); err == nil && linkVisible(link, profile) {
				list = append(list, entry{linkID(link.URL), link.Title, link.Symbol})
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"links": list})
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/links/open", func(w http.ResponseWriter, r *http.Request) {
		a.serveLinksGuest(w, r, manager)
	})
}

func (a *API) serveLinksGuest(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager) {
	w.Header().Set("Cache-Control", "no-store")
	if !linksNativeRequest(r) {
		linksProblem(w, http.StatusForbidden, "local_host_required")
		return
	}
	if contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || contentType != "application/json" {
		linksProblem(w, http.StatusUnsupportedMediaType, "invalid_request")
		return
	}
	var in struct {
		Socket string `json:"socket"`
		Link   string `json:"link"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF || qtguest.LinksDisplay(in.Socket) == "" {
		linksProblem(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if code := a.linksAppReady(manager); code != "" {
		linksProblem(w, http.StatusForbidden, code)
		return
	}
	link, found := a.linkFor(in.Link)
	if !found {
		linksProblem(w, http.StatusForbidden, "not_approved")
		return
	}
	pageHosts, err := qtguest.PageHosts(link.URL)
	if err != nil {
		linksProblem(w, http.StatusForbidden, "not_approved")
		return
	}
	if missing := qtguest.MissingLinksComponents(); len(missing) != 0 {
		log.Printf("links browser: missing components: %v", missing)
		linksProblem(w, http.StatusServiceUnavailable, "runtime_unavailable")
		return
	}
	ctx, end, ok := a.guests.begin(r.Context(), in.Socket)
	if !ok {
		linksProblem(w, http.StatusConflict, "busy")
		return
	}
	defer end()
	// The page before may still be closing after Back, and its memory only
	// returns once the agent has ended it.
	until := time.Now().Add(6 * time.Second)
	for ; !a.links.TryLock(); time.Sleep(50 * time.Millisecond) {
		if ctx.Err() != nil || time.Now().After(until) {
			linksProblem(w, http.StatusConflict, "busy")
			return
		}
	}
	defer a.links.Unlock()
	for {
		total, available, err := memguard.Free()
		if err != nil || available >= memguard.Reserve(total)+linksStartMemory {
			break
		}
		if ctx.Err() != nil || time.Now().After(until) {
			log.Printf("links browser: not started, %d MB free", available>>20)
			linksProblem(w, http.StatusServiceUnavailable, "memory")
			return
		}
		time.Sleep(200 * time.Millisecond)
	}

	filter := linkfilter.New(append(slices.Clone(pageHosts), link.Hosts...))
	defer filter.Close()
	l, err := listenLinksProxy(qtguest.LinksProxy(in.Socket))
	if err != nil {
		log.Printf("links browser: filter: %v", err)
		linksProblem(w, http.StatusServiceUnavailable, "launcher_unavailable")
		return
	}
	defer l.Close()
	go func() { _ = filter.Serve(l) }()

	page := qtguest.LinkPage{URL: link.URL, PageHosts: pageHosts, Language: a.boxLanguage()}
	allowed := func() bool {
		now, ok := a.linkFor(in.Link)
		return ok && slices.Equal(now.Hosts, link.Hosts) && a.linksAppReady(manager) == ""
	}
	a.linksOpen.Store(true)
	defer a.linksOpen.Store(false)
	code := runLinksSession(ctx, qtguest.AgentSocket, in.Socket, page, allowed, linksCheckEvery)
	a.rememberBlockedHosts(link.URL, filter.Blocked())
	if code != "" {
		linksProblem(w, http.StatusServiceUnavailable, code)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listenLinksProxy opens the socket of the filter in a directory of its own
// that no other user may enter. Leftovers of a killed backend go first; the
// caller holds the lock, so nothing in there is in use.
func listenLinksProxy(socket string) (net.Listener, error) {
	directory := filepath.Dir(socket)
	if err := os.RemoveAll(directory); err != nil {
		return nil, err
	}
	if err := os.Mkdir(directory, 0o750); err != nil {
		return nil, err
	}
	// The umask of the service would lock out the group and with it the agent.
	if err := os.Chmod(directory, 0o750); err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	// The browser runs as a user of its own and sees nothing but this socket.
	if err := os.Chmod(socket, 0o666); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// runLinksSession has the agent start the browser and waits for its end. The
// open connection is the session: closing it ends the browser. The returned
// code is empty when the page was closed as wanted.
func runLinksSession(ctx context.Context, agent, socket string, page qtguest.LinkPage, allowed func() bool, every time.Duration) string {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", agent)
	if err != nil {
		return "launcher_unavailable"
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
	if err := json.NewEncoder(conn).Encode(map[string]any{"action": "links-guest", "target": socket, "link_page": page}); err != nil {
		return "launcher_unavailable"
	}
	answers := json.NewDecoder(bufio.NewReader(io.LimitReader(conn, 8<<10)))
	var answer struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := answers.Decode(&answer); err != nil || !answer.OK {
		return "launcher_rejected"
	}
	_ = conn.SetDeadline(time.Time{})

	ended := make(chan string, 1)
	go func() {
		answer.Error = ""
		if err := answers.Decode(&answer); err != nil {
			ended <- "failed"
			return
		}
		ended <- answer.Error
	}()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ""
		case reason := <-ended:
			if ctx.Err() != nil || reason == "ended" {
				return ""
			}
			if reason == "memory" {
				return "page_memory"
			}
			return "failed"
		case <-tick.C:
			if !allowed() {
				return "blocked"
			}
		}
	}
}

// rememberBlockedHosts keeps what a page asked for in vain, so that parents
// can approve it. It stays in memory and is only shown to them.
func (a *API) rememberBlockedHosts(address string, hosts map[string]int) {
	a.linksBlockedMu.Lock()
	defer a.linksBlockedMu.Unlock()
	if len(hosts) == 0 {
		delete(a.linksBlocked, address)
		return
	}
	if a.linksBlocked == nil {
		a.linksBlocked = map[string]map[string]int{}
	}
	a.linksBlocked[address] = hosts
}

// blockedHosts lists them for the favorites that still exist, most wanted
// first, without those that have been approved since.
func (a *API) blockedHosts(cfg communityLinksConfig) map[string][]string {
	a.linksBlockedMu.Lock()
	defer a.linksBlockedMu.Unlock()
	kept := map[string]map[string]int{}
	out := map[string][]string{}
	for _, link := range cfg.Favorites {
		hosts := a.linksBlocked[link.URL]
		if hosts == nil {
			continue
		}
		kept[link.URL] = hosts
		names := slices.DeleteFunc(slices.Collect(maps.Keys(hosts)), func(h string) bool { return slices.Contains(link.Hosts, h) })
		slices.SortFunc(names, func(x, y string) int {
			if hosts[x] != hosts[y] {
				return hosts[y] - hosts[x]
			}
			return strings.Compare(x, y)
		})
		if len(names) > 0 {
			out[link.URL] = names
		}
	}
	a.linksBlocked = kept
	return out
}
