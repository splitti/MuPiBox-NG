package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"mupibox/internal/store"
)

// Browsers keep cookies per host, not per port, and never let a plain HTTP page
// replace a Secure cookie. With one name for both, a login at :8444 would
// silently block every later login at :8090.
const (
	adminSessionCookie    = "mupibox_admin_session_http"
	adminSessionCookieTLS = "mupibox_admin_session"
)

func adminSessionCookieName(r *http.Request) string {
	if r.TLS != nil {
		return adminSessionCookieTLS
	}
	return adminSessionCookie
}

const passwordIterations = 210000

type adminSessionStore struct {
	mu       sync.Mutex
	attempts map[string]adminLoginAttempt
}
type adminLoginAttempt struct {
	Failures     int
	BlockedUntil time.Time
	LastFailure  time.Time
}

// adminLoginAttemptTTL: failed attempts older than this are forgotten, so
// the map cannot grow without bound (audit FINDING-014).
const adminLoginAttemptTTL = 15 * time.Minute

func derivePasswordKey(password, salt []byte, iterations, length int) []byte {
	result := make([]byte, 0, length)
	for block := 1; len(result) < length; block++ {
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		mac.Write([]byte{byte(block >> 24), byte(block >> 16), byte(block >> 8), byte(block)})
		sum := mac.Sum(nil)
		value := append([]byte(nil), sum...)
		for round := 1; round < iterations; round++ {
			mac = hmac.New(sha256.New, password)
			mac.Write(sum)
			sum = mac.Sum(nil)
			for i := range value {
				value[i] ^= sum[i]
			}
		}
		result = append(result, value...)
	}
	return result[:length]
}

const minAdminPasswordLength = 6

// validateAdminPassword enforces the admin password policy: at least
// minAdminPasswordLength characters, containing both letters and digits.
func validateAdminPassword(password string) error {
	if utf8.RuneCountInString(password) < minAdminPasswordLength {
		return errors.New("password must contain at least 6 characters")
	}
	if len([]byte(password)) > 128 {
		return errors.New("password must not exceed 128 bytes")
	}
	var hasLetter, hasDigit bool
	for _, r := range password {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return errors.New("password must contain letters and digits")
	}
	return nil
}

// HashMigrationAdminPassword uses the same policy and verifier as normal setup.
func HashMigrationAdminPassword(password string) (string, error) { return hashAdminPassword(password) }

func hashAdminPassword(password string) (string, error) {
	if err := validateAdminPassword(password); err != nil {
		return "", err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := derivePasswordKey([]byte(password), salt, passwordIterations, 32)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", passwordIterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyAdminPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 100000 || iterations > 1000000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 16 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) != 32 {
		return false
	}
	actual := derivePasswordKey([]byte(password), salt, iterations, len(expected))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func (a *API) sessionStore() *adminSessionStore {
	a.adminSessionInit.Do(func() {
		a.adminSessions = &adminSessionStore{attempts: map[string]adminLoginAttempt{}}
	})
	return a.adminSessions
}

// A session's database key is HMAC(password verifier, random cookie). A
// password change automatically invalidates every older session even if a
// later explicit logout/cleanup fails. A stolen DB cannot supply a cookie.
func adminCookieDigest(passwordHash, token string) string {
	mac := hmac.New(sha256.New, []byte(passwordHash))
	mac.Write([]byte(token))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *API) newAdminSession(w http.ResponseWriter, r *http.Request) error {
	if a.Store == nil {
		return errors.New("persistent store required for admin sessions")
	}
	hash, protected, err := a.adminPasswordHash()
	if err != nil {
		return err
	}
	if !protected {
		return errors.New("admin password must be set before login")
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().Add(12 * time.Hour)
	if err = a.Store.SaveAdminSession(adminCookieDigest(hash, token), expires); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: adminSessionCookieName(r), Value: token, Path: "/", Expires: expires, MaxAge: 12 * 60 * 60, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	return nil
}

// Clear sessions in durable storage BEFORE expiring the client cookie.
// Security-sensitive callers must handle failure instead of returning success.
func (a *API) clearAdminSessions(w http.ResponseWriter, r *http.Request) error {
	if a.Store == nil {
		return errors.New("persistent store required for admin session revocation")
	}
	if err := a.Store.ClearAdminSessions(); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: adminSessionCookieName(r), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	return nil
}

// The password verifier is the HMAC key. A changed password immediately
// invalidates every older cookie, including after a database restore.
func (a *API) adminAuthenticatedWithHash(r *http.Request, hash string) bool {
	return a.activeAdminCookie(r, hash) != nil
}

// activeAdminCookie returns the cookie of a valid session. Either name counts:
// a login over HTTP also holds at :8444, and an outdated cookie of one name
// must not hide a valid one of the other.
func (a *API) activeAdminCookie(r *http.Request, hash string) *http.Cookie {
	if a.Store == nil || hash == "" {
		return nil
	}
	for _, name := range []string{adminSessionCookie, adminSessionCookieTLS} {
		cookie, err := r.Cookie(name)
		if err != nil || len(cookie.Value) != 43 {
			continue
		}
		if active, err := a.Store.HasAdminSession(adminCookieDigest(hash, cookie.Value), time.Now()); err == nil && active {
			return cookie
		}
	}
	return nil
}

func (a *API) adminCookie(r *http.Request) (*http.Cookie, error) {
	hash, _, err := a.adminPasswordHash()
	if err != nil {
		return nil, err
	}
	if cookie := a.activeAdminCookie(r, hash); cookie != nil {
		return cookie, nil
	}
	return nil, http.ErrNoCookie
}
func (a *API) adminAuthenticated(r *http.Request) bool {
	hash, protected, err := a.adminPasswordHash()
	return err == nil && protected && a.adminAuthenticatedWithHash(r, hash)
}

func (a *API) adminPasswordHash() (string, bool, error) {
	if a.Store == nil {
		return "", false, nil
	}
	return a.Store.LoadAdminPasswordHash()
}

func requestIsLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func requestHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (a *API) loginAllowed(r *http.Request) bool {
	sessions := a.sessionStore()
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	attempt := sessions.attempts[requestHost(r)]
	return attempt.BlockedUntil.IsZero() || time.Now().After(attempt.BlockedUntil)
}
func (a *API) recordLogin(r *http.Request, success bool) {
	sessions := a.sessionStore()
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	host := requestHost(r)
	if success {
		delete(sessions.attempts, host)
		return
	}
	now := time.Now()
	for key, old := range sessions.attempts {
		if now.Sub(old.LastFailure) > adminLoginAttemptTTL && now.After(old.BlockedUntil) {
			delete(sessions.attempts, key)
		}
	}
	attempt := sessions.attempts[host]
	attempt.LastFailure = now
	attempt.Failures++
	if attempt.Failures >= 5 {
		attempt.Failures = 0
		attempt.BlockedUntil = time.Now().Add(5 * time.Minute)
	}
	sessions.attempts[host] = attempt
}

func (a *API) requiresAdminAuthentication(r *http.Request) bool {
	if r.URL.Path == "/api/admin/auth" || r.URL.Path == "/api/admin/login" {
		return false
	}
	if strings.HasPrefix(r.URL.Path, "/api/admin/") {
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/connectivity/") && !requestIsLoopback(r) {
		return true
	}
	// Family photos (box, NAS, Immich) are shown on the touch display via
	// loopback and configured in the Admin; other LAN devices need the
	// Admin login once a password is set. The family's own screen pictures
	// are often such photos.
	if (strings.HasPrefix(r.URL.Path, "/api/gallery/") || strings.HasPrefix(r.URL.Path, "/api/own-screens/")) && !requestIsLoopback(r) {
		return true
	}
	return false
}

// requireAdminProtected refuses a request that would write or change a
// system credential -- a Linux account password, NAS/Samba credentials, or
// a provider secret/client id -- while no Admin password is configured yet.
// authorizeRequest's general /api/admin/* gate lets everything through in
// that state (there is no session to check against before a password
// exists), which is fine for ordinary settings needed during first-run
// setup, but must not extend to actions that hand out or change real
// credentials: with no password configured, no session could ever prove
// the caller is the family setting the box up rather than anyone else on
// the LAN, so the action is refused outright instead of silently allowed.
// Mirrors the check PUT /api/admin/system/password already had on its own.
func (a *API) requireAdminProtected(w http.ResponseWriter, r *http.Request) bool {
	_, protected, err := a.adminPasswordHash()
	if err != nil {
		problem(w, http.StatusInternalServerError, err)
		return false
	}
	if !protected {
		problem(w, http.StatusConflict, errors.New("set an Admin password before changing credentials or system secrets"))
		return false
	}
	return true
}

func pairedAppAdminRouteAllowed(r *http.Request) bool {
	if r == nil {
		return false
	}
	// The companion app gets only the narrowly scoped Admin action it
	// actually needs. Parental actions use dedicated /api/parental-control/*
	// endpoints and are additionally protected by the explicit parent scope.
	return r.Method == http.MethodPost && r.URL.Path == "/api/admin/system/power"
}

func (a *API) authorizeRequest(w http.ResponseWriter, r *http.Request) bool {
	if !a.requiresAdminAuthentication(r) {
		return true
	}
	if displayPowerAuthorized(r, "/run/mupibox-ui/display-power.txt") {
		return true
	}
	if _, ok := remoteAppScope(r.Context()); ok {
		if pairedAppAdminRouteAllowed(r) {
			return true
		}
		problem(w, http.StatusForbidden, errors.New("remote app is not allowed to access this Admin route"))
		return false
	}
	// Never turn an app bearer token into a general Admin credential. This
	// check intentionally runs before the "no Admin password configured"
	// first-run fallback below, so a paired player app cannot use its token to
	// PUT /api/admin/settings or reach provider/system administration.
	if bearerToken(r) != "" && a.appBearerAuthenticated(r) {
		if pairedAppAdminRouteAllowed(r) {
			return true
		}
		problem(w, http.StatusForbidden, errors.New("paired app is not allowed to access this Admin route"))
		return false
	}
	hash, protected, err := a.adminPasswordHash()
	if err != nil {
		problem(w, 500, err)
		return false
	}
	if !protected {
		if a.RequireAdminPassword && !adminSetupRoute(r) {
			problem(w, http.StatusPreconditionRequired, errAdminSetupRequired)
			return false
		}
		return true
	}
	if a.adminAuthenticatedWithHash(r, hash) {
		return true
	}
	problem(w, http.StatusUnauthorized, errors.New("admin authentication required"))
	return false
}

var errAdminSetupRequired = errors.New("set an Admin password first")

// adminSetupRoute lists what a box without Admin password answers when
// RequireAdminPassword is set: setting the first password (GET
// /api/admin/auth and POST /api/admin/login need no authorization at all).
// Whoever sets it first owns the Admin; a local administrator can start
// over with the reset file (see ApplyAdminPasswordReset).
func adminSetupRoute(r *http.Request) bool {
	return r.Method == http.MethodPut && r.URL.Path == "/api/admin/password"
}

// AdminPasswordResetFile is created by a local administrator (root or the
// mupibox user, e.g. over SSH) in the state directory to recover a box
// whose Admin password is lost: the next backend start removes the
// password and every Admin session, and the Admin UI asks for a new one.
const AdminPasswordResetFile = "reset-admin-password"

// ApplyAdminPasswordReset performs a requested reset (see
// AdminPasswordResetFile) and reports whether it did.
func ApplyAdminPasswordReset(st *store.Store, stateDir string) (bool, error) {
	path := filepath.Join(stateDir, AdminPasswordResetFile)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	// Recovery of an existing box must not start a new onboarding wizard.
	if _, protected, err := st.LoadAdminPasswordHash(); err != nil {
		return false, err
	} else if protected {
		if state, err := st.FirstRunState(); err != nil {
			return false, err
		} else if state == "" {
			if err := st.FinishFirstRun("dismissed"); err != nil {
				return false, err
			}
		}
	}
	if err := st.SaveAdminPasswordHash(""); err != nil {
		return false, err
	}
	if err := st.ClearAdminSessions(); err != nil {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		return true, err
	}
	return true, nil
}
