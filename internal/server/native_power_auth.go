package server

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strings"
)

// Only the native display gets this per-service-start capability; the
// existing power handler validates the action and schedules the transition.
func displayPowerAuthorized(r *http.Request, tokenPath string) bool {
	if r.Method != http.MethodPost || r.URL.Path != "/api/admin/system/power" || !touchRequestIsLocal(r) {
		return false
	}
	token := r.Header.Get("X-MuPiBox-Display-Power")
	if len(token) != 36 || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		return false
	}
	if _, remote := remoteAppScope(r.Context()); remote || bearerToken(r) != "" {
		return false
	}
	data, err := os.ReadFile(tokenPath)
	return err == nil && subtle.ConstantTimeCompare([]byte(token), []byte(strings.TrimSpace(string(data)))) == 1
}
