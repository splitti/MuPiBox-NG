package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
	"mupibox/internal/pluginapps"
)

const (
	pluginShareInviteTTL  = 2 * time.Minute
	pluginShareSessionTTL = 2 * time.Hour
	// Two names for the reason given at adminSessionCookie. Browsers that
	// registered over HTTP before still hold the second one.
	pluginShareCookie    = "mupibox_community_app_http"
	pluginShareCookieTLS = "mupibox_community_app"
	pluginShareLimit     = 128
)

type pluginShareGrant struct {
	appID       string
	expires     time.Time
	invite      bool
	assetsScope string
	device      bool   // the invitation registers a browser
	label       string // its name in Admin
}

type pluginWebShares struct {
	mu      sync.Mutex
	grants  map[[sha256.Size]byte]pluginShareGrant
	devices *pluginWebDevices
}

var errInvalidShareCode = errors.New("invalid or expired app access code")

func newPluginShareToken() (string, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(token[:]), nil
}

func shareTokenKey(token string) [sha256.Size]byte {
	return sha256.Sum256([]byte(token))
}

func (s *pluginWebShares) addInvite(id, token string, now time.Time, scope string) bool {
	return s.addGrant(token, now, pluginShareGrant{appID: id, assetsScope: scope})
}

func (s *pluginWebShares) addGrant(token string, now time.Time, invitation pluginShareGrant) bool {
	id := invitation.appID
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, grant := range s.grants {
		if !now.Before(grant.expires) || (grant.appID == id && grant.invite) {
			delete(s.grants, key)
		}
	}
	if len(s.grants) >= pluginShareLimit {
		return false
	}
	invitation.invite, invitation.expires = true, now.Add(pluginShareInviteTTL)
	s.grants[shareTokenKey(token)] = invitation
	return true
}

// redeem turns an invitation into a session, or into a registered browser if
// the admin asked for one. Each invitation works once. The lock covers the
// registration too, so revokeAll sees the result or prevents it.
func (s *pluginWebShares) redeem(id, invite, session string, https bool, now time.Time) (pluginShareGrant, error) {
	if len(invite) != 64 {
		return pluginShareGrant{}, errInvalidShareCode
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := shareTokenKey(invite)
	grant := s.grants[key]
	if !grant.invite || grant.appID != id || !now.Before(grant.expires) {
		return pluginShareGrant{}, errInvalidShareCode
	}
	delete(s.grants, key)
	if grant.device {
		return grant, s.devices.register(id, grant.label, grant.assetsScope, session, https, now)
	}
	s.grants[shareTokenKey(session)] = pluginShareGrant{appID: id, expires: now.Add(pluginShareSessionTTL), assetsScope: grant.assetsScope}
	return grant, nil
}

func (s *pluginWebShares) sessionValid(id, token string, now time.Time) bool {
	_, ok := s.sessionScope(id, token, now)
	return ok
}

// sessionScope returns the folders approved for a paired or registered
// browser, and whether it may open the app at all.
func (s *pluginWebShares) sessionScope(id, token string, now time.Time) (string, bool) {
	if len(token) != 64 {
		return "", false
	}
	s.mu.Lock()
	grant := s.grants[shareTokenKey(token)]
	s.mu.Unlock()
	if grant.appID == id && !grant.invite && now.Before(grant.expires) {
		return grant.assetsScope, true
	}
	device, ok := s.devices.find(id, token, now)
	return device.Scope, ok
}

// Bind web access to the exact currently approved directory set. A changed
// manifest or revoked permission requires a fresh, explicit pairing.
func pluginShareAssetsScope(manager *pluginapps.Manager, id string) string {
	directories, ok := pluginSharedPolicy(manager, id)
	if !ok || len(directories) == 0 {
		return ""
	}
	dirs := append([]string(nil), directories...)
	sort.Strings(dirs)
	encoded, err := json.Marshal(dirs)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func (s *pluginWebShares) assetsAllowed(id, token, scope string, now time.Time) []string {
	approved, ok := s.sessionScope(id, token, now)
	if !ok || scope == "" || approved != scope {
		return nil
	}
	var directories []string
	if json.Unmarshal([]byte(approved), &directories) != nil {
		return nil
	}
	return directories
}

func (s *pluginWebShares) revokeApp(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeAppLocked(id)
}

func (s *pluginWebShares) revokeAppLocked(id string) {
	for key, grant := range s.grants {
		if grant.appID == id {
			delete(s.grants, key)
		}
	}
}

// revokeAll also ends the registrations of browsers for this app.
func (s *pluginWebShares) revokeAll(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeAppLocked(id)
	_, err := s.devices.remove(id, "")
	return err
}

func (s *pluginWebShares) closeSession(id, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := shareTokenKey(token)
	if grant := s.grants[key]; grant.appID == id && !grant.invite {
		delete(s.grants, key)
	}
}

// Use the browser's own origin with a validated, matching authority. Never
// accept an arbitrary destination or use a forwarded host to encode a code.
func pluginShareOrigin(r *http.Request) (string, bool) {
	raw := r.Header.Get("Origin")
	origin, err := url.Parse(raw)
	if err != nil || !validPluginAssetHost(r.Host) || origin.Host != r.Host || origin.User != nil ||
		origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" || raw != origin.Scheme+"://"+r.Host {
		return "", false
	}
	if origin.Scheme != "https" && (origin.Scheme != "http" || r.TLS != nil) {
		return "", false
	}
	return raw, true
}

func pluginSharePath(id string) string {
	return "/plugin-apps/share/" + url.PathEscape(id)
}

func pluginShareHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; frame-src 'self'; connect-src 'self'; media-src blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
}

var pluginShareMessages = map[string]string{
	"de": "Diese Freigabe ist ungültig oder abgelaufen. Scanne einen neuen QR-Code aus dem Admin-Katalog.",
	"en": "This access code is invalid or expired. Scan a new QR code from the Admin catalog.",
	"es": "Este código de acceso no es válido o ha caducado. Escanea un nuevo código QR del catálogo de administración.",
	"fr": "Ce code d’accès est invalide ou expiré. Scannez un nouveau code QR depuis le catalogue d’administration.",
	"it": "Il codice di accesso non è valido o è scaduto. Scansiona un nuovo codice QR dal catalogo di amministrazione.",
	"nl": "Deze toegangscode is ongeldig of verlopen. Scan een nieuwe QR-code uit de beheercatalogus.",
	"sv": "Åtkomstkoden är ogiltig eller har gått ut. Skanna en ny QR-kod från administratörskatalogen.",
}

var pluginShareSoundLabels = map[string]string{
	"de": "Ton einschalten", "en": "Turn on sound", "es": "Activar sonido", "fr": "Activer le son",
	"it": "Attiva audio", "nl": "Geluid inschakelen", "sv": "Slå på ljudet",
}

var pluginShareJoinPage = template.Must(template.New("share-join").Parse(
	"<!doctype html><html lang=\"{{.Language}}\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>MuPiBox Community App</title></head><body><p id=\"status\" role=\"status\" hidden>{{.Message}}</p><script src=\"/plugin-apps/share-assets/join.js\"></script></body></html>"))

const pluginShareJoinScript = `(async function(){
"use strict";
const code=location.hash.slice(1);
history.replaceState(null,"",location.pathname);
try{
 if(!/^[a-f0-9]{64}$/.test(code))throw Error();
 const response=await fetch(location.pathname,{
  method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({code})
 });
 if(!response.ok)throw Error();
 location.replace(location.pathname.slice(0,-"/join".length));
}catch(_error){document.querySelector("#status").hidden=false}
})();`

func pluginShareCookieName(https bool) string {
	if https {
		return pluginShareCookieTLS
	}
	return pluginShareCookie
}

// sessionCookie returns the cookie of a valid session, whichever name it has.
func (s *pluginWebShares) sessionCookie(r *http.Request, id string) *http.Cookie {
	for _, name := range []string{pluginShareCookie, pluginShareCookieTLS} {
		if cookie, err := r.Cookie(name); err == nil && s.sessionValid(id, cookie.Value, time.Now()) {
			return cookie
		}
	}
	return nil
}

func (a *API) registerPluginAppsShareRoutes(mux *http.ServeMux, manager *pluginapps.Manager) *pluginWebShares {
	shares := &pluginWebShares{grants: make(map[[sha256.Size]byte]pluginShareGrant),
		devices: &pluginWebDevices{path: filepath.Join(manager.Root, pluginWebDevicesFile)}}
	setCookie := func(w http.ResponseWriter, id, session string, https bool, lifetime time.Duration) {
		http.SetCookie(w, &http.Cookie{Name: pluginShareCookieName(https), Value: session, Path: pluginSharePath(id),
			MaxAge: int(lifetime.Seconds()), HttpOnly: true, Secure: https, SameSite: http.SameSiteStrictMode})
	}
	errUnavailable := errors.New("shareable community app unavailable")
	lookupApp := func(id string) (pluginapps.App, error) {
		app, err := manager.Lookup(id)
		if err != nil || !app.Enabled || app.Runtime != "web" || !a.communityAppsEnabled() {
			return app, errUnavailable
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			return app, err
		}
		return app, a.parentalGameAllowed(id)
	}
	allowedApp := func(w http.ResponseWriter, id string) (pluginapps.App, bool) {
		app, err := lookupApp(id)
		if errors.Is(err, errUnavailable) {
			problem(w, 404, err)
		} else if err != nil {
			problem(w, 403, err)
		}
		return app, err == nil
	}
	validSession := func(w http.ResponseWriter, r *http.Request) bool {
		id := r.PathValue("id")
		cookie := shares.sessionCookie(r, id)
		if cookie == nil {
			problem(w, 403, errors.New("community app session expired or revoked"))
			return false
		}
		// The browser's cookie must not end before the registration does.
		if device, ok := shares.devices.find(id, cookie.Value, time.Now()); ok && shares.devices.used(device.ID, time.Now()) {
			setCookie(w, id, cookie.Value, device.HTTPS, pluginWebDeviceIdle)
		}
		return true
	}
	requireOrigin := func(w http.ResponseWriter, r *http.Request) bool {
		if _, ok := pluginShareOrigin(r); !ok {
			problem(w, 403, errors.New("same-origin community app request required"))
			return false
		}
		return true
	}
	mux.HandleFunc("POST /api/admin/plugin-apps/{id}/web-share", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !a.requireAdminProtected(w, r) || !requireOrigin(w, r) {
			return
		}
		id := r.PathValue("id")
		if _, ok := allowedApp(w, id); !ok {
			return
		}
		origin, _ := pluginShareOrigin(r)
		var input struct {
			IncludeSharedAssets bool   `json:"includeSharedAssets"`
			Permanent           bool   `json:"permanent"` // register the browser
			Label               string `json:"label"`
		}
		if r.ContentLength != 0 {
			r.Body = http.MaxBytesReader(w, r.Body, 512)
			if err := decode(w, r, &input); err != nil {
				problem(w, 400, errors.New("invalid web share options"))
				return
			}
		}
		scope := ""
		if input.IncludeSharedAssets {
			scope = pluginShareAssetsScope(manager, id)
			if scope == "" {
				problem(w, 403, errors.New("no approved shared directories"))
				return
			}
		}
		label, err := cleanWebDeviceLabel(input.Label)
		if err != nil {
			problem(w, 400, err)
			return
		}
		if input.Permanent {
			if err := shares.devices.room(time.Now()); errors.Is(err, errTooManyWebDevices) {
				problem(w, 409, err)
				return
			} else if err != nil {
				problem(w, 500, errors.New("registered browsers unavailable"))
				return
			}
		}
		token, err := newPluginShareToken()
		if err != nil {
			problem(w, 500, errors.New("could not create access code"))
			return
		}
		joinURL := origin + pluginSharePath(id) + "/join#" + token
		png, err := qrcode.Encode(joinURL, qrcode.Medium, adminQRSize)
		if err != nil {
			problem(w, 400, errors.New("could not encode app URL"))
			return
		}
		if !shares.addGrant(token, time.Now(), pluginShareGrant{appID: id, assetsScope: scope, device: input.Permanent, label: label}) {
			problem(w, 429, errors.New("too many active community app shares"))
			return
		}
		jsonResponse(w, 200, map[string]any{"url": joinURL, "png": png})
	})
	mux.HandleFunc("DELETE /api/admin/plugin-apps/{id}/web-share", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !a.requireAdminProtected(w, r) || !requireOrigin(w, r) {
			return
		}
		if err := shares.revokeAll(r.PathValue("id")); err != nil {
			problem(w, 500, errors.New("could not revoke the registered browsers"))
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/admin/plugin-apps/{id}/web-devices", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !a.requireAdminProtected(w, r) {
			return
		}
		devices, total, err := shares.devices.view(r.PathValue("id"), time.Now())
		if err != nil {
			problem(w, 500, errors.New("registered browsers unavailable"))
			return
		}
		jsonResponse(w, 200, map[string]any{"devices": devices, "registered": total, "limit": pluginWebDeviceLimit})
	})
	mux.HandleFunc("DELETE /api/admin/plugin-apps/{id}/web-devices/{device}", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !a.requireAdminProtected(w, r) || !requireOrigin(w, r) {
			return
		}
		found, err := shares.devices.remove(r.PathValue("id"), r.PathValue("device"))
		if err != nil {
			problem(w, 500, errors.New("could not revoke the registered browser"))
			return
		}
		if !found {
			problem(w, 404, errors.New("registered browser not found"))
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /plugin-apps/share/{id}/join", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		language := a.boxLanguage()
		_ = pluginShareJoinPage.Execute(w, struct{ Language, Message string }{language, resolveLabel(pluginShareMessages, language)})
	})
	mux.HandleFunc("POST /plugin-apps/share/{id}/join", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		origin, ok := pluginShareOrigin(r)
		if !ok {
			problem(w, 403, errors.New("same-origin community app request required"))
			return
		}
		id := r.PathValue("id")
		if _, ok := allowedApp(w, id); !ok {
			return
		}
		var input struct{ Code string }
		r.Body = http.MaxBytesReader(w, r.Body, 256)
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, errors.New("invalid app access code"))
			return
		}
		session, err := newPluginShareToken()
		if err != nil {
			problem(w, 500, errors.New("could not create app session"))
			return
		}
		https := strings.HasPrefix(origin, "https://")
		grant, err := shares.redeem(id, input.Code, session, https, time.Now())
		switch {
		case errors.Is(err, errInvalidShareCode):
			problem(w, 403, err)
			return
		case errors.Is(err, errTooManyWebDevices):
			problem(w, 409, err)
			return
		case err != nil:
			log.Printf("CommunityApps: cannot register a browser: %v", err)
			problem(w, 500, errors.New("could not register the browser"))
			return
		}
		lifetime := pluginShareSessionTTL
		if grant.device {
			lifetime = pluginWebDeviceIdle
		}
		setCookie(w, id, session, https, lifetime)
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /plugin-apps/share/{id}", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !validSession(w, r) {
			return
		}
		app, ok := allowedApp(w, r.PathValue("id"))
		if !ok {
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		renderPluginHostPage(w, pluginAppHostTemplate, pluginHostPageData{AppID: app.ID, Entry: app.Entry, Controller: "false", Shared: true, SessionRestart: resolveLabel(pluginShareMessages, a.boxLanguage()),
			SoundLabel: resolveLabel(pluginShareSoundLabels, a.boxLanguage())})
	})
	mux.HandleFunc("POST /plugin-apps/share/{id}/bridge", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !requireOrigin(w, r) || !validSession(w, r) {
			return
		}
		id := r.PathValue("id")
		if _, ok := allowedApp(w, id); ok {
			cookie := shares.sessionCookie(r, id)
			var assets []string
			if cookie != nil {
				assets = shares.assetsAllowed(id, cookie.Value, pluginShareAssetsScope(manager, id), time.Now())
			}
			a.handlePluginAppBridgeForView(w, r, manager, id, true, assets)
		}
	})
	mux.HandleFunc("POST /plugin-apps/share/{id}/speech", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !requireOrigin(w, r) || !validSession(w, r) {
			return
		}
		id := r.PathValue("id")
		if _, ok := allowedApp(w, id); !ok {
			return
		}
		cookie := shares.sessionCookie(r, id)
		if cookie == nil {
			problem(w, 403, errors.New("community app session expired or revoked"))
			return
		}
		a.serveSharedSpeech(w, r, manager, id, cookie.Value, func() bool {
			_, err := lookupApp(id)
			return err == nil && shares.sessionCookie(r, id) != nil
		})
	})
	mux.HandleFunc("GET /plugin-apps/share/{id}/shared/{asset...}", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		if !validSession(w, r) {
			return
		}
		id := r.PathValue("id")
		if _, ok := allowedApp(w, id); !ok {
			return
		}
		cookie := shares.sessionCookie(r, id)
		var assets []string
		if cookie != nil {
			assets = shares.assetsAllowed(id, cookie.Value, pluginShareAssetsScope(manager, id), time.Now())
		}
		if r.Header.Get("X-MuPiBox-Shared-Read") != "1" || len(assets) == 0 {
			problem(w, 403, errors.New("shared files not authorized for this session"))
			return
		}
		a.servePluginSharedRead(w, id, r.PathValue("asset"), assets)
	})
	mux.HandleFunc("POST /plugin-apps/share/{id}/close", func(w http.ResponseWriter, r *http.Request) {
		pluginShareHeaders(w)
		origin, ok := pluginShareOrigin(r)
		if !ok {
			problem(w, 403, errors.New("same-origin community app request required"))
			return
		}
		id := r.PathValue("id")
		if cookie := shares.sessionCookie(r, id); cookie != nil {
			if _, registered := shares.devices.find(id, cookie.Value, time.Now()); registered {
				w.WriteHeader(204) // leaving the app does not end a registration
				return
			}
			shares.closeSession(id, cookie.Value)
		}
		https := strings.HasPrefix(origin, "https://")
		http.SetCookie(w, &http.Cookie{Name: pluginShareCookieName(https), Path: pluginSharePath(id), MaxAge: -1,
			HttpOnly: true, Secure: https, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(204)
	})
	for path, script := range map[string]string{"join.js": pluginShareJoinScript, "runner.js": pluginAppRunnerScript} {
		mux.HandleFunc("GET /plugin-apps/share-assets/"+path, func(w http.ResponseWriter, r *http.Request) {
			pluginShareHeaders(w)
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			_, _ = io.WriteString(w, script)
		})
	}
	return shares
}
