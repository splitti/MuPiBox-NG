package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
)

var smartLocalHostPattern = regexp.MustCompile("^[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")

// These links never contain a pairing code, OAuth state or admin session.
// They only open existing authenticated local admin or paired app flows.
func smartHomeLocalAdminURL(page string) string {
	name, e := os.Hostname()
	if e != nil || !smartLocalHostPattern.MatchString(name) {
		return ""
	}
	return "http://" + strings.ToLower(name) + ".local:8090/admin/#" + page
}
func (a *API) smartHomeParentLogin(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, 200, map[string]string{"app": "https://app.mupibox.de/", "admin": smartHomeLocalAdminURL("parental")})
}
func (a *API) smartHomeSpotifyAccountStatus(w http.ResponseWriter, r *http.Request) {
	connected, configured, reauth := false, false, false
	if a.SpotifyAuth != nil {
		connected = a.SpotifyAuth.Connected()
		configured = a.SpotifyAuth.ClientID() != ""
		reauth = a.SpotifyAuth.NeedsPlaybackReauthorization()
	}
	jsonResponse(w, 200, map[string]bool{"connected": connected, "configured": configured, "reauthorization_required": reauth, "player_ready": a.spotifyPlayerReady()})
}
func (a *API) smartHomeSpotifyConnect(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, 200, map[string]string{"admin": smartHomeLocalAdminURL("providers/spotify")})
}
func (a *API) smartHomeSpotifyDisconnect(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if !haV1Parse(w, r, &in) {
		return
	}
	if !in.Confirm {
		haV1Error(w, 409, "confirmation_required", "Confirm disconnect")
		return
	}
	if a.SpotifyAuth == nil {
		haV1Error(w, 503, "unavailable", "Spotify OAuth unavailable")
		return
	}
	a.CancelSpotifyPreload()
	if err := a.SpotifyAuth.Disconnect(); err != nil {
		haV1Error(w, 503, "unavailable", "Disconnect failed")
		return
	}
	jsonResponse(w, 200, map[string]bool{"connected": false})
}
func smartAccountResult(name string, result []byte, de bool) string {
	switch name {
	case "parent_login", "spotify_connect":
		var v map[string]string
		if json.Unmarshal(result, &v) != nil {
			return ""
		}
		if name == "parent_login" {
			return smartLocalized(de, "Open the already paired parent app (or log into local Admin):", "Bereits gekoppelte Eltern-App öffnen (oder im lokalen Admin anmelden):") + "\n" + v["app"] + "\n" + v["admin"]
		}
		return smartLocalized(de, "Open local Admin on your home network and complete Spotify sign-in there. Do not send OAuth codes in chat.", "Öffne im Heimnetz das lokale Admin und schließe dort die Spotify-Anmeldung ab. Keine OAuth-Codes im Chat senden.") + "\n" + v["admin"]
	case "spotify_account_status":
		var v map[string]bool
		if json.Unmarshal(result, &v) != nil {
			return ""
		}
		yn := func(ok bool) string {
			if ok {
				return smartLocalized(de, "yes", "ja")
			}
			return smartLocalized(de, "no", "nein")
		}
		return fmt.Sprintf("%s: %s\n%s: %s\n%s: %s\n%s: %s", smartLocalized(de, "Web API configured", "Web-API eingerichtet"), yn(v["configured"]), smartLocalized(de, "Account authorized", "Konto autorisiert"), yn(v["connected"]), smartLocalized(de, "Player ready", "Player bereit"), yn(v["player_ready"]), smartLocalized(de, "Reauthorization required", "Erneute Anmeldung nötig"), yn(v["reauthorization_required"]))
	case "spotify_disconnect":
		return smartLocalized(de, "Spotify Web API authorization removed. The separate player session is unchanged.", "Spotify-Web-API-Autorisierung entfernt. Die separate Player-Sitzung bleibt unverändert.")
	}
	return ""
}
