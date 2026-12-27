package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
	"mupibox/internal/store"
)

func linksTestAPI(t *testing.T) (*API, *pluginapps.Manager, *http.ServeMux) {
	t.Helper()
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{})}
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	manifest := integrationManifest(linksAppID, "links")
	manifest.Integrations = []pluginapps.Integration{{Point: "links", Use: "links"}}
	if _, err := manager.Install(manifestPackage(t, manifest), []string{"links"}); err != nil {
		t.Fatal(err)
	}
	setCommunityApps(t, a, true)
	mux := http.NewServeMux()
	a.registerLinksGuestRoutes(mux, manager)
	return a, manager, mux
}

func saveTestLinks(t *testing.T, links ...communityLink) {
	t.Helper()
	cfg := communityLinksConfig{Favorites: links}
	for _, link := range links {
		cfg.AllowedURLs = append(cfg.AllowedURLs, link.URL)
	}
	if err := saveCommunityLinks(cfg); err != nil {
		t.Fatal(err)
	}
}

func linksRequest(mux http.Handler, method, path, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr, r.Host = "127.0.0.1:4000", "127.0.0.1:8090"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestLinksListForTheTouchscreen(t *testing.T) {
	a, manager, mux := linksTestAPI(t)
	saveTestLinks(t, communityLink{Title: "KiKA", URL: "https://www.kika.de/", Symbol: "star", Hosts: []string{"images.kika.de"}},
		communityLink{Title: "Nur Mia", URL: "https://klexikon.zum.de/", Profiles: []string{"mia"}},
		communityLink{Title: "Alt", URL: "http://192.168.178.10:8123/"})
	list := func() string { return linksRequest(mux, "GET", "/api/plugin-apps/touch/links", "", nil).Body.String() }
	got := list()
	if !strings.Contains(got, "KiKA") || !strings.Contains(got, `"star"`) || strings.Contains(got, "Mia") || strings.Contains(got, "Alt") || strings.Contains(got, "kika.de") {
		t.Fatal(got)
	}
	a.mutateParentalRuntime(true, func(state *store.ParentalRuntimeState) {
		state.Profiles = map[string]store.ParentalProfile{"mia": {Name: "Mia"}}
		state.ActiveProfile = "mia"
	})
	if got = list(); !strings.Contains(got, "Nur Mia") || !strings.Contains(got, "KiKA") {
		t.Fatal(got)
	}
	for name, change := range map[string]func(*http.Request){
		"other device": func(r *http.Request) { r.RemoteAddr = "192.0.2.4:4000" },
		"web page":     func(r *http.Request) { r.Header.Set("Origin", "null") },
	} {
		if w := linksRequest(mux, "GET", "/api/plugin-apps/touch/links", "", change); w.Code != 403 {
			t.Error(name, w.Code)
		}
	}
	if _, err := manager.AppPermissionGrantsSet(linksAppID, "links", false); err != nil {
		t.Fatal(err)
	}
	if got = list(); !strings.Contains(got, "permission_required") {
		t.Fatal(got)
	}
	if err := manager.SetEnabled(linksAppID, false); err != nil {
		t.Fatal(err)
	}
	if got = list(); !strings.Contains(got, "app_unavailable") {
		t.Fatal(got)
	}
	setCommunityApps(t, a, false)
	if got = list(); !strings.Contains(got, "blocked") {
		t.Fatal(got)
	}
}

func TestLinksOpenRefusals(t *testing.T) {
	_, _, mux := linksTestAPI(t)
	saveTestLinks(t, communityLink{Title: "Alt", URL: "http://192.168.178.10:8123/"}, communityLink{Title: "Mia", URL: "https://klexikon.zum.de/", Profiles: []string{"mia"}})
	socket := strings.Repeat("a", 32)
	body := func(address string) string { return `{"socket":"` + socket + `","link":"` + linkID(address) + `"}` }
	for _, c := range []struct {
		name, body, code string
		status           int
		change           func(*http.Request)
	}{
		{"home network", body("http://192.168.178.10:8123/"), "not_approved", 403, nil},
		{"other child", body("https://klexikon.zum.de/"), "not_approved", 403, nil},
		{"unknown", body("https://evil.org/"), "not_approved", 403, nil},
		{"address instead of link", `{"socket":"` + socket + `","link":"https://evil.org/"}`, "not_approved", 403, nil},
		{"foreign socket", `{"socket":"../../run/x","link":"x"}`, "invalid_request", 400, nil},
		{"extra field", `{"socket":"` + socket + `","link":"x","url":"https://evil.org"}`, "invalid_request", 400, nil},
		{"other device", body("https://klexikon.zum.de/"), "local_host_required", 403, func(r *http.Request) { r.RemoteAddr = "192.0.2.4:1" }},
		{"web page", body("https://klexikon.zum.de/"), "local_host_required", 403, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") }},
		{"form", body("https://klexikon.zum.de/"), "invalid_request", 415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }},
	} {
		w := linksRequest(mux, "POST", "/api/plugin-apps/touch/links/open", c.body, c.change)
		if w.Code != c.status || !strings.Contains(w.Body.String(), `"`+c.code+`"`) {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
}

// fakeLinksAgent answers like the agent; script gets the connection after the
// request was read.
func fakeLinksAgent(t *testing.T, script func(net.Conn, map[string]any)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		line, _ := bufio.NewReader(c).ReadBytes('\n')
		var in map[string]any
		_ = json.Unmarshal(line, &in)
		script(c, in)
	}()
	return path
}

func TestLinksSession(t *testing.T) {
	page := qtguest.LinkPage{URL: "https://kika.de/", PageHosts: []string{"kika.de", "www.kika.de"}, Language: "de"}
	yes := func() bool { return true }
	for reason, want := range map[string]string{"ended": "", "memory": "page_memory", "failed": "failed"} {
		agent := fakeLinksAgent(t, func(c net.Conn, in map[string]any) {
			if in["action"] != "links-guest" || in["target"] != "s" || in["link_page"].(map[string]any)["url"] != page.URL {
				t.Errorf("request %v", in)
			}
			io.WriteString(c, "{\"ok\":true}\n{\"ok\":false,\"error\":\""+reason+"\"}\n")
		})
		if got := runLinksSession(context.Background(), agent, "s", page, yes, time.Hour); got != want {
			t.Errorf("%s: %q", reason, got)
		}
	}
	agent := fakeLinksAgent(t, func(c net.Conn, _ map[string]any) { io.WriteString(c, "{\"ok\":false,\"error\":\"no\"}\n") })
	if got := runLinksSession(context.Background(), agent, "s", page, yes, time.Hour); got != "launcher_rejected" {
		t.Error(got)
	}
	if got := runLinksSession(context.Background(), agent+"x", "s", page, yes, time.Hour); got != "launcher_unavailable" {
		t.Error(got)
	}
}

// The agent ends the browser when the connection closes: both a limit and the
// Back button have to get there.
func TestLinksSessionEndsWithPermissionAndCaller(t *testing.T) {
	page := qtguest.LinkPage{URL: "https://kika.de/", PageHosts: []string{"kika.de", "www.kika.de"}, Language: "de"}
	for _, byLimit := range []bool{true, false} {
		closed := make(chan struct{})
		agent := fakeLinksAgent(t, func(c net.Conn, _ map[string]any) {
			io.WriteString(c, "{\"ok\":true}\n")
			_, _ = io.Copy(io.Discard, c)
			close(closed)
		})
		ctx, cancel := context.WithCancel(context.Background())
		var checks atomic.Int32
		allowed := func() bool {
			if checks.Add(1) < 3 {
				return true
			}
			if !byLimit {
				cancel()
			}
			return !byLimit
		}
		got := runLinksSession(ctx, agent, "s", page, allowed, time.Millisecond)
		cancel()
		if want := map[bool]string{true: "blocked", false: ""}[byLimit]; got != want {
			t.Errorf("limit %v: %q", byLimit, got)
		}
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("the browser would go on")
		}
	}
}

func TestBlockedHostsAreOfferedToParents(t *testing.T) {
	a := &API{}
	cfg := communityLinksConfig{Favorites: []communityLink{{URL: "https://kika.de/", Hosts: []string{"images.kika.de"}}}}
	a.rememberBlockedHosts("https://kika.de/", map[string]int{"images.kika.de": 9, "a.org": 1, "b.org": 5})
	a.rememberBlockedHosts("https://gone.org/", map[string]int{"x.org": 1})
	if got := a.blockedHosts(cfg); len(got) != 1 || !slices.Equal(got["https://kika.de/"], []string{"b.org", "a.org"}) {
		t.Fatal(got)
	}
	if len(a.linksBlocked) != 1 {
		t.Fatal("a removed favorite is still remembered")
	}
	a.rememberBlockedHosts("https://kika.de/", nil)
	if got := a.blockedHosts(cfg); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestCommunityLinkAdditions(t *testing.T) {
	link, err := validateCommunityLink(communityLink{Title: "K", URL: "https://kika.de/", Symbol: "book", Hosts: []string{" Images.KiKA.de. ", "images.kika.de"}, Profiles: []string{"mia"}})
	if err != nil || !slices.Equal(link.Hosts, []string{"images.kika.de"}) {
		t.Fatal(link, err)
	}
	for name, bad := range map[string]communityLink{
		"symbol":   {Symbol: "../x"},
		"address":  {Hosts: []string{"192.168.178.1"}},
		"wildcard": {Hosts: []string{"*.de"}},
		"home":     {Hosts: []string{"nas.local"}},
		"many":     {Hosts: make([]string, qtguest.MaxLinkHosts+1)},
		"profile":  {Profiles: []string{"../x"}},
	} {
		bad.Title, bad.URL = "K", "https://kika.de/"
		if _, err := validateCommunityLink(bad); err == nil {
			t.Error(name, "accepted")
		}
	}
	// Settings of earlier versions stay as they are.
	raw, err := json.Marshal(communityLink{Title: "K", URL: "https://kika.de/"})
	if err != nil || string(raw) != `{"title":"K","url":"https://kika.de/"}` {
		t.Fatal(string(raw), err)
	}
}

func TestOnlyTheLinksAppGetsTheNativeList(t *testing.T) {
	uses := []pluginapps.Integration{{Point: "links", Use: "links"}}
	app := func(id string, i []pluginapps.Integration) pluginapps.App {
		var a pluginapps.App
		a.ID, a.Runtime, a.Integrations = id, "web", i
		return a
	}
	if touchRuntime(app(linksAppID, uses)) != linksRuntime || touchRuntime(app(linksAppID, nil)) != "web" || touchRuntime(app("community.other", uses)) != "web" {
		t.Fatal("wrong renderer")
	}
}

func TestLinksProxyDirectoryIsPrivate(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "links")
	if err := os.Mkdir(directory, 0o777); err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(directory, "linksnet-old")
	if err := os.WriteFile(left, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	socket := filepath.Join(directory, "linksnet-new")
	l, err := listenLinksProxy(socket)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(directory)
	if err != nil || info.Mode().Perm() != 0o750 {
		t.Fatalf("directory: %v %v", info.Mode(), err)
	}
	if info, err := os.Stat(socket); err != nil || info.Mode().Perm() != 0o666 {
		t.Fatalf("socket: %v", err)
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatal("old socket kept")
	}
	l.Close()
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Fatal("socket kept after closing")
	}
}
