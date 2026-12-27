package server

// TIDAL, the way MuPiBox Classic has it: a small service
// signs in with the family's own account and names the address of a title, mpv
// plays it. The service is unofficial, so it runs only while an app asks for
// it and parents have agreed. It is reachable through a Unix socket: web apps
// on the box could call a port, and with it end the sign-in.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/tidalapp"
)

const (
	tidalProvider   = "tidal"
	tidalConsent    = "tidal-unofficial-v2" // v2 names the own risk
	tidalStreamBase = "http://127.0.0.1:8090/api/tidal/stream/"
	tidalReadyFor   = 20 * time.Second
)

var (
	tidalRetry = 10 * time.Second // replaced by tests

	errTIDALSignIn = errors.New("TIDAL sign-in needed")
)

type tidalAppState struct {
	mu        sync.Mutex
	wanted    bool
	ready     bool
	checked   time.Time
	checking  bool
	streamKey string
	http      *http.Client

	// work lets only one start, stop or installation run at a time.
	work sync.Mutex

	appMu    sync.Mutex
	shown    map[string]bool // what the app was shown, and may therefore open
	shownFor string          // the profile and the tiles this holds for

	// Replaced by tests.
	agent  func(ctx context.Context, order string) (tidalapp.Status, error)
	socket string
}

func tidalExperimentalBuildAllowed() bool                      { return false }
func (a *API) revokePrivateTIDALRuntime(context.Context) error { return nil }

func (a *API) tidalAgreed() bool {
	if a.Store == nil {
		return false
	}
	agreed, err := a.Store.TIDALAppConsent()
	return err == nil && agreed == tidalConsent
}

func (a *API) tidalAppStored() bool {
	if a.Store == nil {
		return false
	}
	agreed, err := a.Store.TIDALAppConsent()
	return err != nil || agreed != ""
}

func (a *API) tidalAgent(ctx context.Context, order string) (tidalapp.Status, error) {
	if a.tidalApp.agent != nil {
		return a.tidalApp.agent(ctx, order)
	}
	if a.Connectivity == nil {
		return tidalapp.Status{}, errors.New("system agent unavailable")
	}
	return a.Connectivity.TIDALApp(ctx, order)
}

// syncTIDALApp starts or stops the service when an app, a permission or the
// agreement changed. A title that is playing ends with it.
func (a *API) syncTIDALApp() {
	wanted := a.tidalAgreed() && a.integrationActive(tidalProvider)
	s := &a.tidalApp
	s.mu.Lock()
	changed := wanted != s.wanted
	s.wanted = wanted
	if changed {
		s.ready, s.checked = false, time.Time{}
	}
	s.mu.Unlock()
	if !changed {
		return
	}
	if !wanted {
		a.tidalStopPlaying()
	}
	a.runBackground(a.followTIDALApp)
}

func (a *API) tidalWanted() bool {
	a.tidalApp.mu.Lock()
	defer a.tidalApp.mu.Unlock()
	return a.tidalApp.wanted
}

// followTIDALApp brings the service in line with what is wanted by the time it
// is its turn. It waits for a running installation, and after a start of the
// box for the system agent.
func (a *API) followTIDALApp(ctx context.Context) {
	a.tidalApp.work.Lock()
	defer a.tidalApp.work.Unlock()
	failures := 0
	for deadline := time.Now().Add(25 * time.Minute); time.Now().Before(deadline); {
		wanted := a.tidalWanted()
		status, err := a.tidalAgent(ctx, "status")
		switch {
		case err != nil:
		case !wanted:
			_, err = a.tidalAgent(ctx, "stop")
			if err == nil {
				return
			}
		case status.Installed:
			_, err = a.tidalAgent(ctx, "start")
			if err == nil {
				return
			}
		case !status.Busy:
			return // parents install it on the TIDAL page
		}
		if err != nil {
			if failures++; failures > 5 {
				log.Printf("TIDAL: the service does not follow: %v", err)
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(tidalRetry):
		}
	}
}

func (a *API) tidalStopPlaying() {
	if a.Player == nil {
		return
	}
	status := a.Player.Status()
	if status.State != "stopped" && status.Index >= 0 && status.Index < len(status.Queue) && status.Queue[status.Index].Provider == tidalProvider {
		_ = a.Player.Execute(core.Command{Action: "stop"})
	}
}

// forgetTIDALApp removes the agreement, the sign-in and the packages.
func (a *API) forgetTIDALApp() error {
	if a.Store == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if !a.tidalApp.work.TryLock() {
		return errors.New("the TIDAL installation is still running")
	}
	defer a.tidalApp.work.Unlock()
	if _, err := a.tidalAgent(ctx, "purge"); err != nil {
		return err
	}
	return a.Store.SaveTIDALAppConsent("")
}

func (a *API) tidalHTTP() *http.Client {
	s := &a.tidalApp
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.http == nil {
		socket := s.socket
		if socket == "" {
			socket = tidalapp.Socket
		}
		s.http = &http.Client{
			Timeout: 38 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
				MaxConnsPerHost:   4,
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
				},
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	return s.http
}

// tidalCall asks the service. Its answers are bounded and its errors carry no
// addresses, so both may be shown to parents.
func (a *API) tidalCall(ctx context.Context, method, path string, out any) error {
	if !a.tidalWanted() {
		return errIntegrationInactive
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://tidal"+path, nil)
	if err != nil {
		return errors.New("invalid TIDAL request")
	}
	resp, err := a.tidalHTTP().Do(req)
	if err != nil {
		return errors.New("the TIDAL service is not running")
	}
	defer resp.Body.Close()
	const most = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil || len(raw) > most {
		return errors.New("invalid answer of the TIDAL service")
	}
	if resp.StatusCode != http.StatusOK {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &failure)
		if resp.StatusCode == http.StatusUnauthorized {
			a.noteTIDALReady(false)
			return errTIDALSignIn
		}
		if failure.Error == "" || len(failure.Error) > 200 {
			failure.Error = "TIDAL is unavailable"
		}
		return errors.New(failure.Error)
	}
	if json.Unmarshal(raw, out) != nil {
		return errors.New("invalid answer of the TIDAL service")
	}
	return nil
}

type tidalLogin struct {
	Code      string `json:"code"`
	URL       string `json:"url"`
	Remaining int    `json:"remaining_seconds"`
}

type tidalServiceStatus struct {
	Authenticated bool        `json:"authenticated"`
	Login         *tidalLogin `json:"login"`
	LastError     string      `json:"last_error"`
}

func (a *API) noteTIDALReady(ready bool) {
	a.tidalApp.mu.Lock()
	a.tidalApp.ready, a.tidalApp.checked, a.tidalApp.checking = ready, time.Now(), false
	a.tidalApp.mu.Unlock()
}

func (a *API) checkTIDALReady(ctx context.Context) bool {
	var status tidalServiceStatus
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ready := a.tidalCall(ctx, http.MethodGet, "/status", &status) == nil && status.Authenticated
	a.noteTIDALReady(ready)
	return ready
}

// tidalPlayerReady is asked with every status poll, so it never waits: an old
// answer stands until a fresh one arrives.
func (a *API) tidalPlayerReady() bool {
	s := &a.tidalApp
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.wanted {
		return false
	}
	if !s.checking && time.Since(s.checked) > tidalReadyFor {
		s.checking = true
		a.runBackground(func(ctx context.Context) { a.checkTIDALReady(ctx) })
	}
	return s.ready
}

func (a *API) haTidalStatus(context.Context) (providerStatus, bool) {
	if !a.tidalAgreed() {
		return providerStatus{}, false
	}
	ready := a.tidalPlayerReady()
	status := providerStatus{Enabled: a.tidalWanted(), Configured: ready, Connected: ready}
	status.State = providerState(status.Enabled, status.Configured, status.Connected)
	return status, true
}

func (a *API) tidalStreamKey() string {
	s := &a.tidalApp
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streamKey == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return ""
		}
		s.streamKey = hex.EncodeToString(raw)
	}
	return s.streamKey
}

// tidalStreamAddress asks for the address of a title. Only TIDAL's own hosts
// are passed on to the player.
func (a *API) tidalStreamAddress(ctx context.Context, id string) (string, error) {
	var answer struct {
		URL string `json:"url"`
	}
	if err := a.tidalCall(ctx, http.MethodGet, "/stream/"+id, &answer); err != nil {
		return "", err
	}
	u, err := url.Parse(answer.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".tidal.com") {
		return "", errors.New("TIDAL named an unexpected address")
	}
	return answer.URL, nil
}

// serveTIDALStream sends the box's own player on to TIDAL. The address runs
// out after a while, so the queue holds this one instead.
func (a *API) serveTIDALStream(w http.ResponseWriter, r *http.Request) {
	key, id := a.tidalStreamKey(), r.PathValue("id")
	if key == "" || subtle.ConstantTimeCompare([]byte(r.PathValue("key")), []byte(key)) != 1 || !requestIsLoopback(r) || !tidalNumericID.MatchString(id) {
		problem(w, http.StatusForbidden, errors.New("local player only"))
		return
	}
	address, err := a.tidalStreamAddress(r.Context(), id)
	if err != nil {
		problem(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Location", address)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusTemporaryRedirect)
}

type tidalAdminStatus struct {
	Active    bool            `json:"active"` // an enabled app uses TIDAL
	Agreed    bool            `json:"agreed"`
	Service   tidalapp.Status `json:"service"`
	SignedIn  bool            `json:"signed_in"`
	Login     *tidalLogin     `json:"login,omitempty"`
	LastError string          `json:"last_error,omitempty"`
}

func (a *API) registerTIDALRoutes(mux *http.ServeMux) {
	a.syncTIDALApp()
	mux.HandleFunc("GET /api/tidal/stream/{key}/{id}", a.serveTIDALStream)

	admin := func(pattern string, handle func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !a.requireAdminProtected(w, r) {
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			handle(w, r)
		})
	}
	fail := func(w http.ResponseWriter, err error) {
		code := http.StatusBadGateway
		if errors.Is(err, errIntegrationInactive) || errors.Is(err, errTIDALSignIn) {
			code = http.StatusConflict
		}
		problem(w, code, err)
	}
	status := func(w http.ResponseWriter, r *http.Request) {
		out := tidalAdminStatus{Active: a.integrationActive(tidalProvider), Agreed: a.tidalAgreed()}
		var err error
		if out.Service, err = a.tidalAgent(r.Context(), "status"); err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		if out.Service.Running {
			var service tidalServiceStatus
			if a.tidalCall(r.Context(), http.MethodGet, "/status", &service) == nil {
				out.SignedIn, out.Login, out.LastError = service.Authenticated, service.Login, service.LastError
				a.noteTIDALReady(service.Authenticated)
			}
		}
		jsonResponse(w, http.StatusOK, out)
	}
	admin("GET /api/admin/tidal/app", status)
	// Installs after the parents agreed, and again after a failure.
	admin("POST /api/admin/tidal/app/install", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Consent string `json:"consent"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if in.Consent != tidalConsent {
			problem(w, http.StatusBadRequest, errors.New("explicit agreement required"))
			return
		}
		if !a.integrationActive(tidalProvider) {
			problem(w, http.StatusConflict, errIntegrationInactive)
			return
		}
		if err := a.Store.SaveTIDALAppConsent(tidalConsent); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.syncTIDALApp()
		if _, err := a.tidalAgent(r.Context(), "install"); err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		a.runBackground(a.followTIDALApp)
		status(w, r)
	})
	admin("POST /api/admin/tidal/app/login", func(w http.ResponseWriter, r *http.Request) {
		var login tidalLogin
		if err := a.tidalCall(r.Context(), http.MethodPost, "/login/start", &login); err != nil {
			fail(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, login)
	})
	for path, order := range map[string]string{"cancel": "/login/cancel", "logout": "/logout"} {
		admin("POST /api/admin/tidal/app/"+path, func(w http.ResponseWriter, r *http.Request) {
			if path == "logout" {
				a.tidalStopPlaying()
			}
			var service tidalServiceStatus
			if err := a.tidalCall(r.Context(), http.MethodPost, order, &service); err != nil {
				fail(w, err)
				return
			}
			a.noteTIDALReady(service.Authenticated)
			status(w, r)
		})
	}
	admin("GET /api/admin/tidal/app/search", func(w http.ResponseWriter, r *http.Request) {
		items, err := a.tidalFind(r.Context(), r.URL.Query().Get("q"))
		if err != nil {
			fail(w, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})
}
