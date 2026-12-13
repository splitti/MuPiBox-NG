package server

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/store"
)

type smartCommandSpec struct {
	Command string `json:"command"`
	Scope   string `json:"scope"`
	DE      string `json:"de"`
	EN      string `json:"en"`
	Args    string `json:"args,omitempty"`
	Example string `json:"example,omitempty"`
	Confirm bool   `json:"confirm,omitempty"`
}

var smartCommands = []smartCommandSpec{
	{"/userquiet", "parental_settings", "Ruhezeit eines Profils setzen oder löschen", "Set or clear a profile quiet window", "set mon 20:00 07:00 [profile] | off mon [profile]", "set mon 20:00 07:00", true},

	{"/tiles", "parental_control", "Kachellimits anzeigen", "List media tile limits", "[profile]", "", false},
	{"/tilelimit", "parental_settings", "Kachel-Tageslimit setzen", "Set media tile daily limit", "ID minutes [profile]", "0123456789abcdef01234567 30", true},
	{"/tileextend", "parental_control", "Kachelzeit heute verlängern", "Extend tile time today", "ID minutes [profile]", "0123456789abcdef01234567 10", false},
	{"/tilefree", "parental_control", "Kachel heute freigeben", "Free tile time today", "ID [profile]", "0123456789abcdef01234567", true},

	{"/userstatus", "parental_control", "Zeitkonten eines Profils anzeigen", "Show profile time budgets", "[profile ID or name]", "", false},
	{"/resetlisten", "parental_control", "Hörzeit heute zurücksetzen", "Reset today's listening time", "[profile ID or name]", "", true},

	{"/photostatus", "parental_control", "Bildzeit anzeigen", "Photo time status", "", "", false},
	{"/photoextend", "parental_control", "Bildzeit heute verlängern", "Extend photo time today", "1–240 [profile ID]", "10", false},
	{"/photofree", "parental_control", "Bildzeit heute freigeben", "Free photo time today", "[profile ID]", "", true},
	{"/photoreset", "parental_control", "Bildzeit heute zurücksetzen", "Reset photo time today", "[profile ID]", "", true},
	{"/photolimit", "parental_settings", "Bildzeitlimit je Wochentag", "Photo limit by weekday", "set mon 20 [profile ID]", "set mon 20", true},
	{"/photomode", "parental_settings", "Eigenes Bildzeitlimit aktivieren/deaktivieren", "Enable or disable independent photo time", "on/off/shared [profile ID]", "on", true},

	{"/users", "parental_control", "Benutzerprofile anzeigen", "List parent-managed profiles", "", "", false},
	{"/user", "parental_settings", "Aktives Profil auswählen", "Select active profile", "profile ID or name", "kind1", true},
	{"/useradd", "parental_settings", "Profil erstellen/umbenennen", "Create or rename profile", "id name", "kind1 Kind 1", true},
	{"/userdelete", "parental_settings", "Inaktives Profil löschen", "Delete inactive profile", "profile ID", "kind1", true},
	{"/userlimit", "parental_settings", "Hörzeitlimit eines Profils", "Profile listening limit", "set mon 60 [profile]", "set mon 60", true},
	{"/usergamelimit", "parental_settings", "Spiellimit eines Profils", "Profile game limit", "set mon 30 [profile]", "set mon 30", true},

	{"/login", "parental_control", "Eltern-App öffnen", "Open paired parent app", "", "", false},
	{"/spotify_status", "account", "Spotify-Kontostatus", "Spotify account status", "", "", false},
	{"/spotify_connect", "account", "Spotify-Anmeldung im Admin öffnen", "Open Spotify sign-in in Admin", "", "", false},
	{"/spotify_disconnect", "account", "Spotify-Web-API trennen", "Disconnect Spotify Web API", "", "", true},

	{"/finishalbum", "power", "Nach Wiedergabeliste ausschalten", "Power off after finite queue", "", "", true},
	{"/finishcancel", "power", "Album-Abschaltung abbrechen", "Cancel end-of-queue poweroff", "", "", false},
	{"/help", "read", "Befehle anzeigen", "Show commands", "", "", false},
	{"/screen", "screenshot", "Bildschirmfoto", "Screen capture", "", "", false},
	{"/status", "read", "Box- und Wiedergabestatus", "Box and playback status", "", "", false},
	{"/play", "control", "Wiedergabe starten", "Resume playback", "", "", false},
	{"/pause", "control", "Pause", "Pause", "", "", false},
	{"/stop", "control", "Stoppen", "Stop playback", "", "", false},
	{"/next", "control", "Nächster Titel", "Next track", "", "", false},
	{"/previous", "control", "Vorheriger Titel", "Previous track", "", "", false},
	{"/vol", "control", "Lautstärke (0–100 %)", "Volume (0–100%)", "0–100", "30", false},
	{"/seek", "control", "Position in Sekunden", "Position in seconds", "seconds", "60", false},
	{"/sleep", "power", "Ausschalt-Timer (0 = aus)", "Power-off timer (0 = cancel)", "0–720", "60", false},
	{"/say", "notify", "Text vorlesen", "Speak text", "text", "Essen ist fertig", false},
	{"/message", "notify", "Displaynachricht", "Display message", "text", "Gute Nacht", false},
	{"/parentstatus", "parental_control", "Hörzeit, Spielzeit, Ruhezeit", "Listening, game and quiet time", "", "", false},
	{"/extend", "parental_control", "Hörzeit heute verlängern", "Extend listening time today", "1–240 [profile]", "30", false},
	{"/gameextend", "parental_control", "App-Spielzeit verlängern", "Extend app game time", "1–240 [profile]", "15", false},
	{"/release", "parental_control", "Zeitlich freigeben", "Temporarily allow playback", "1–1440", "60", false},
	{"/quietnow", "parental_control", "Ruhezeit starten", "Start quiet time", "0–1440", "60", false},
	{"/resume", "parental_control", "Manuelle Ruhezeit beenden", "End manual quiet time", "", "", false},
	{"/canceloverride", "parental_control", "Freigabe aufheben", "Cancel override", "", "", false},
	{"/resetgames", "parental_control", "Spielzeit heute zurücksetzen", "Reset today's game time", "[profile]", "", true},
	{"/limit", "parental_settings", "Hörzeitlimit pro Wochentag", "Listening limit by weekday", "set mon 60", "set mon 60", true},
	{"/gamelimit", "parental_settings", "Spiellimit pro Wochentag", "Game limit by weekday", "set mon 30", "set mon 30", true},
	{"/week", "parental_control", "Hör- und Spielzeit der letzten 7 Tage", "Listening and game time in the last 7 days", "[profile]", "", false},
	{"/resync", "maintenance", "Spotify-Metadaten vorladen", "Preload Spotify metadata", "", "", true},
	{"/syncstatus", "maintenance", "Spotify-Vorlade-Status", "Spotify preload status", "", "", false},
	{"/playlists", "maintenance", "Eingerichtete Spotify-Playlists", "Configured Spotify playlists", "", "", false},
	{"/media", "maintenance", "Medienbibliothek neu einlesen", "Refresh media library", "", "", true},
	{"/reboot", "power", "Neustart", "Restart", "", "", true},
	{"/shutdown", "power", "Ausschalten", "Power off", "", "", true},
}

func smartCommandCatalog(allowed func(string) bool) []smartCommandSpec {
	out := []smartCommandSpec{}
	for _, c := range smartCommands {
		if allowed(c.Scope) {
			out = append(out, c)
		}
	}
	return out
}
func smartCommandParts(text string) (string, string) {
	text = strings.TrimSpace(text)
	cmd, arg, _ := strings.Cut(text, " ")
	return strings.ToLower(cmd), strings.TrimSpace(arg)
}
func isSmartHelp(text string) bool {
	cmd, arg := smartCommandParts(text)
	return len(arg) <= 80 && (cmd == "/help" || (arg == "" && (cmd == "/start" || cmd == "/command")))
}
func smartHelpGroup(c smartCommandSpec) string {
	switch {
	case strings.HasPrefix(c.Command, "/photo"):
		return "fotos"
	case strings.HasPrefix(c.Command, "/user") || c.Command == "/login":
		return "users"
	case strings.HasPrefix(c.Command, "/spotify") || c.Command == "/resync" || c.Command == "/syncstatus" || c.Command == "/playlists":
		return "spotify"
	case c.Scope == "parental_control" || c.Scope == "parental_settings":
		return "eltern"
	case c.Scope == "control":
		return "player"
	default:
		return "system"
	}
}
func smartHelpText(allowed func(string) bool, de bool, query string) string {
	_, arg := smartCommandParts(query)
	arg = strings.TrimPrefix(strings.ToLower(arg), "/")
	switch arg {
	case "parents", "parental":
		arg = "eltern"
	case "photos", "photo":
		arg = "fotos"
	case "profiles":
		arg = "users"
	}
	groups := []struct{ key, de, en string }{{"player", "Wiedergabe", "Playback"}, {"eltern", "Elternkontrolle", "Parental control"}, {"users", "Benutzerprofile", "User profiles"}, {"fotos", "Bildzeit", "Photo time"}, {"spotify", "Spotify", "Spotify"}, {"system", "System und Nachrichten", "System and messages"}}
	catalog := smartCommandCatalog(allowed)
	var b strings.Builder
	b.WriteString(smartLocalized(de, "MuPiBox NG – available commands", "MuPiBox NG – verfügbare Befehle"))
	if arg == "" {
		b.WriteString("\n" + smartLocalized(de, "Use /help CATEGORY or /help COMMAND for details.", "Mit /help BEREICH oder /help BEFEHL erhältst du Details."))
	}
	count := 0
	for _, g := range groups {
		rows := []smartCommandSpec{}
		for _, c := range catalog {
			if smartHelpGroup(c) == g.key && (arg == "" || arg == g.key || arg == strings.TrimPrefix(c.Command, "/")) {
				rows = append(rows, c)
			}
		}
		if len(rows) == 0 {
			continue
		}
		b.WriteString("\n\n" + smartLocalized(de, g.en, g.de) + " (/help " + g.key + ")")
		for _, c := range rows {
			count++
			b.WriteString("\n" + c.Command)
			if c.Example != "" {
				b.WriteString(" " + c.Example)
			}
			b.WriteString(" – " + smartLocalized(de, c.EN, c.DE))
			if arg == strings.TrimPrefix(c.Command, "/") && c.Args != "" {
				b.WriteString("\n" + smartLocalized(de, "Arguments: ", "Parameter: ") + c.Args)
			}
			if c.Confirm {
				b.WriteString(" *")
			}
		}
	}
	if count == 0 {
		return smartLocalized(de, "No available command or category. Use /help.", "Kein verfügbarer Befehl oder Bereich. Nutze /help.")
	}
	b.WriteString("\n\n" + smartLocalized(de, "* Confirmation required. Telegram: /confirm within 30 seconds; /cancel aborts. App: confirmation dialog.", "* Bestätigung erforderlich. Telegram: /confirm innerhalb von 30 Sekunden; /cancel bricht ab. App: Bestätigungsdialog."))
	return b.String()
}
func smartCommandHelp(allowed func(string) bool, de bool) string {
	return smartHelpText(allowed, de, "/help")
}
func smartCommandKeyboard(allowed func(string) bool, de bool) map[string]any {
	// Telegram reply keyboard sends a new message. No stale callback can authorize an action.
	rows := [][]map[string]string{}
	row := []map[string]string{}
	for _, cmd := range smartCommandCatalog(allowed) {
		if cmd.Confirm || cmd.Command == "/help" || cmd.Args == "text" || cmd.Command == "/seek" || cmd.Command == "/vol" {
			continue
		}
		text := cmd.Command
		if cmd.Example != "" {
			text += " " + cmd.Example
		}
		row = append(row, map[string]string{"text": text})
		if len(row) == 2 {
			rows = append(rows, row)
			row = []map[string]string{}
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return map[string]any{"keyboard": rows, "resize_keyboard": true, "one_time_keyboard": false}
}
func smartCommandAction(text string) (string, map[string]any) {
	if len(text) > 1200 {
		return "", nil
	}
	cmd, arg := smartCommandParts(text)
	number := func(lo, hi, def int) (int, bool) {
		if arg == "" && def >= lo {
			return def, true
		}
		n, e := strconv.Atoi(arg)
		return n, e == nil && n >= lo && n <= hi
	}
	parent := func(action string, minutes int) (string, map[string]any) {
		return "parent_action", map[string]any{"action": action, "minutes": minutes}
	}
	switch cmd {
	case "/userquiet":
		parts := strings.Fields(arg)
		if len(parts) >= 2 && store.ValidParentalWeekdays[parts[1]] {
			if parts[0] == "off" {
				return "profile_change", map[string]any{"action": "quiet_day", "weekday": parts[1], "id": strings.Join(parts[2:], " ")}
			}
			if parts[0] == "set" && len(parts) >= 4 {
				_, ok1 := parentalClockMinutes(parts[2])
				_, ok2 := parentalClockMinutes(parts[3])
				if ok1 && ok2 && parts[2] != parts[3] {
					return "profile_change", map[string]any{"action": "quiet_day", "weekday": parts[1], "start": parts[2], "end": parts[3], "id": strings.Join(parts[4:], " ")}
				}
			}
		}
	case "/tiles":
		if len(arg) <= 160 {
			return "tiles", map[string]any{"profile": arg}
		}
	case "/tilelimit", "/tileextend", "/tilefree":
		parts := strings.Fields(arg)
		if len(parts) < 1 {
			break
		}
		id := parts[0]
		if raw, e := hex.DecodeString(id); e != nil || len(raw) != 12 {
			break
		}
		if cmd == "/tilefree" {
			return "tile_change", map[string]any{"action": "free", "id": id, "profile": strings.Join(parts[1:], " ")}
		}
		if len(parts) < 2 {
			break
		}
		n, e := strconv.Atoi(parts[1])
		if e != nil {
			break
		}
		profile := strings.Join(parts[2:], " ")
		if cmd == "/tilelimit" && n >= 0 && n <= 1440 {
			return "tile_settings", map[string]any{"action": "limit", "id": id, "minutes": n, "profile": profile}
		}
		if cmd == "/tileextend" && n >= 1 && n <= 240 {
			return "tile_change", map[string]any{"action": "extend", "id": id, "minutes": n, "profile": profile}
		}
	case "/userstatus":
		if len(arg) <= 160 {
			return "profile_status", map[string]any{"id": arg}
		}
	case "/resetlisten":
		if len(arg) <= 160 {
			return "profile_budget", map[string]any{"id": arg, "action": "reset"}
		}
	case "/photostatus":
		if arg == "" {
			return "photo_status", nil
		}
	case "/photoextend":
		fields := strings.SplitN(arg, " ", 2)
		if arg == "" {
			fields = nil
		}
		if len(fields) > 2 {
			break
		}
		n := 10
		id := ""
		if len(fields) > 0 {
			v, e := strconv.Atoi(fields[0])
			if e != nil || v < 1 || v > 240 {
				break
			}
			n = v
		}
		if len(fields) == 2 {
			id = fields[1]
		}
		return "photo_change", map[string]any{"action": "extend", "minutes": n, "id": id}
	case "/photofree", "/photoreset":
		if len(arg) <= 160 {
			action := "free"
			if cmd == "/photoreset" {
				action = "reset"
			}
			return "photo_change", map[string]any{"action": action, "id": arg}
		}
	case "/photolimit":
		fields := strings.Fields(arg)
		if len(fields) >= 3 && fields[0] == "set" && store.ValidParentalWeekdays[fields[1]] {
			n, e := strconv.Atoi(fields[2])
			if e == nil && n >= 0 && n <= 1440 {
				id := ""
				if len(fields) >= 4 {
					id = strings.Join(fields[3:], " ")
				}
				return "photo_settings", map[string]any{"action": "limit", "weekday": fields[1], "minutes": n, "id": id}
			}
		}
	case "/photomode":
		fields := strings.Fields(arg)
		if len(fields) >= 1 && (fields[0] == "on" || fields[0] == "off" || fields[0] == "shared") {
			id := ""
			if len(fields) >= 2 {
				id = strings.Join(fields[1:], " ")
			}
			return "photo_settings", map[string]any{"action": "mode", "independent": fields[0] == "on", "shared": fields[0] == "shared", "id": id}
		}
	case "/users":
		if arg == "" {
			return "profiles", nil
		}
	case "/user":
		if arg == "" {
			return "", nil
		}
		if arg == "box" {
			arg = ""
		}
		if len(arg) <= 160 {
			return "profile_change", map[string]any{"action": "select", "id": arg}
		}
	case "/useradd":
		id, name, _ := strings.Cut(arg, " ")
		name = strings.TrimSpace(name)
		if store.ValidParentalProfileID(id) && store.ValidParentalProfileName(name) {
			return "profile_change", map[string]any{"action": "upsert", "id": id, "name": name}
		}
	case "/userdelete":
		if store.ValidParentalProfileID(arg) {
			return "profile_change", map[string]any{"action": "delete", "id": arg}
		}
	case "/userlimit", "/usergamelimit":
		parts := strings.Fields(arg)
		if len(parts) >= 3 && parts[0] == "set" && store.ValidParentalWeekdays[parts[1]] {
			n, e := strconv.Atoi(parts[2])
			if e == nil && n >= 0 && n <= 1440 {
				return "profile_change", map[string]any{"action": "limit", "weekday": parts[1], "minutes": n, "game": cmd == "/usergamelimit", "id": strings.Join(parts[3:], " ")}
			}
		}
	case "/login", "/eltern-login", "/eltern_login":
		if arg == "" {
			return "parent_login", nil
		}
	case "/spotify_status":
		if arg == "" {
			return "spotify_account_status", nil
		}
	case "/spotify_connect", "/spotify-connect":
		if arg == "" {
			return "spotify_connect", nil
		}
	case "/spotify_disconnect", "/spotify-disconnect":
		if arg == "" {
			return "spotify_disconnect", map[string]any{"confirm": true}
		}
	case "/finishalbum", "/finishcancel":
		if arg == "" {
			return "finish_album", map[string]any{"enabled": cmd == "/finishalbum"}
		}
	case "/screen":
		if arg == "" {
			return "screenshot", nil
		}
	case "/status":
		if arg == "" {
			return "state", nil
		}
		if len(arg) <= 160 {
			return "profile_status", map[string]any{"id": arg}
		}
	case "/parentstatus", "/week":
		if arg == "" {
			return "parent_status", nil
		}
		if len(arg) <= 160 {
			return "profile_status", map[string]any{"id": arg}
		}
	case "/play", "/pause", "/stop", "/next", "/previous":
		if arg == "" {
			return "control", map[string]any{"command": cmd[1:]}
		}
	case "/vol":
		if n, ok := number(0, 100, -1); ok {
			return "control", map[string]any{"command": "set_volume", "value": n}
		}
	case "/seek":
		if n, ok := number(0, 86400, -1); ok {
			return "control", map[string]any{"command": "seek", "position": n}
		}
	case "/sleep":
		if n, ok := number(0, 720, -1); ok {
			return "sleep_timer", map[string]any{"minutes": n}
		}
	case "/reboot", "/shutdown":
		if arg == "" {
			action := "reboot"
			if cmd == "/shutdown" {
				action = "poweroff"
			}
			return "power", map[string]any{"action": action}
		}
	case "/say", "/sag":
		if len(arg) > 0 && len(arg) <= 1000 {
			return "speak", map[string]any{"text": arg}
		}
	case "/message":
		if len(arg) > 0 && len(arg) <= 1000 {
			return "message", map[string]any{"title": "MuPiBox Control", "message": arg, "duration_ms": 10000}
		}
	case "/extend", "/gameextend":
		parts := strings.Fields(arg)
		n := 30
		if len(parts) > 0 {
			v, e := strconv.Atoi(parts[0])
			if e != nil || v < 1 || v > 240 {
				break
			}
			n = v
		}
		if len(parts) > 1 {
			return "profile_budget", map[string]any{"action": "extend", "id": strings.Join(parts[1:], " "), "game": cmd == "/gameextend", "minutes": n}
		}
		action := "extend_today"
		if cmd == "/gameextend" {
			action = "extend_games_today"
		}
		return parent(action, n)

	case "/release":
		if n, ok := number(1, 1440, 60); ok {
			return parent("allow_override", n)
		}
	case "/quietnow":
		if n, ok := number(0, 1440, 60); ok {
			return parent("quiet_now", n)
		}
	case "/resume":
		if arg == "" {
			return parent("resume_now", 0)
		}
	case "/canceloverride":
		if arg == "" {
			return parent("cancel_override", 0)
		}
	case "/resetgames":
		if arg == "" {
			return parent("reset_games_today", 0)
		}
		if len(arg) <= 160 {
			return "profile_budget", map[string]any{"action": "reset", "id": arg, "game": true}
		}

	case "/limit", "/gamelimit":
		parts := strings.Fields(arg)
		if len(parts) >= 3 && parts[0] == "set" && store.ValidParentalWeekdays[parts[1]] {
			n, e := strconv.Atoi(parts[2])
			if e == nil && n >= 0 && n <= 1440 {
				if len(parts) > 3 {
					return "profile_change", map[string]any{"action": "limit", "weekday": parts[1], "minutes": n, "game": cmd == "/gamelimit", "id": strings.Join(parts[3:], " ")}
				}
				return "parent_limit", map[string]any{"weekday": parts[1], "minutes": n, "game": cmd == "/gamelimit"}
			}
		}
	case "/resync":
		if arg == "" {
			return "spotify_preload", map[string]any{}
		}
	case "/syncstatus":
		if arg == "" {
			return "spotify_preload_status", nil
		}
	case "/playlists":
		if arg == "" {
			return "spotify_playlists", nil
		}
	case "/media":
		if arg == "" {
			return "refresh_library", map[string]any{}
		}
	}
	return "", nil
}
func (a *API) smartHomeParentStatus(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Parent state unavailable")
		return
	}
	jsonResponse(w, 200, a.parentalParentStatusAt(time.Now()))
}
func (a *API) smartHomeParentLimit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Weekday string `json:"weekday"`
		Minutes *int   `json:"minutes"`
		Game    bool   `json:"game"`
	}
	if !haV1Parse(w, r, &in) {
		return
	}
	if !store.ValidParentalWeekdays[in.Weekday] || in.Minutes == nil || *in.Minutes < 0 || *in.Minutes > 1440 {
		haV1Error(w, 400, "invalid_value", "Invalid weekday or minutes")
		return
	}
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Settings unavailable")
		return
	}
	var err error
	if in.Game {
		err = a.Store.SetGameLimitWeekday(in.Weekday, *in.Minutes)
	} else {
		err = a.Store.SetListeningLimitWeekday(in.Weekday, *in.Minutes)
	}
	if err != nil {
		haV1Error(w, 503, "unavailable", "Could not save limit")
		return
	}
	jsonResponse(w, 200, map[string]bool{"success": true})
}
func (a *API) smartHomeRefreshLibrary(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if !haV1Parse(w, r, &in) {
		return
	}
	if a.librarySnapshot() == nil {
		haV1Error(w, 503, "unavailable", "Library unavailable")
		return
	}
	if !a.haMaintenance.start("refresh_library", a.rescanLibrary) {
		haV1Error(w, 409, "busy", "Maintenance busy")
		return
	}
	jsonResponse(w, 202, map[string]bool{"accepted": true})
}
func smartLocalized(de bool, en, ger string) string {
	if de {
		return ger
	}
	return en
}
func (a *API) runSmartCommand(ctx context.Context, text string, allowed func(string) bool, de bool) (int, string) {
	if isSmartHelp(text) {
		return 200, smartHelpText(allowed, de, text)
	}
	name, payload := smartCommandAction(text)
	if name == "screenshot" {
		if !allowed("screenshot") {
			return 403, smartLocalized(de, "Permission denied.", "Keine Berechtigung.")
		}
		return 409, smartLocalized(de, "Use the screen capture action.", "Bitte die Bildschirmfoto-Funktion verwenden.")
	}
	if name == "" {
		return 400, smartLocalized(de, "Unknown or invalid command. /help", "Unbekannter oder ungültiger Befehl. /help")
	}
	var data []byte
	if payload != nil {
		data, _ = json.Marshal(payload)
	}
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	status, result := a.executeSmartHomeAction(ctx, name, data, allowed)
	if status == 403 {
		return status, smartLocalized(de, "Permission denied.", "Keine Berechtigung.")
	}
	if status < 200 || status >= 300 {
		return status, fmt.Sprintf(smartLocalized(de, "Command failed (%d).", "Befehl fehlgeschlagen (%d)."), status)
	}
	if name == "tiles" || name == "tile_change" || name == "tile_settings" {
		var v []tileView
		if json.Unmarshal(result, &v) == nil {
			return status, formatTileViews(v, de)
		}
	}
	if name == "profile_status" || name == "profile_budget" {
		var v profileBudgetView
		if json.Unmarshal(result, &v) == nil {
			cmd, _ := smartCommandParts(text)
			return status, formatProfileBudget(v, de, cmd == "/week")
		}
	}
	if name == "photo_status" || name == "photo_change" || name == "photo_settings" {
		var v photoStatus
		if json.Unmarshal(result, &v) == nil {
			return status, formatPhotoStatus(v, de)
		}
	}
	if name == "profiles" || name == "profile_change" {
		var v parentProfileList
		if json.Unmarshal(result, &v) == nil {
			lines := []string{smartLocalized(de, "Profiles (parent-managed):", "Profile (von Eltern verwaltet):")}
			for _, p := range v.Profiles {
				marker := ""
				if p.ID == v.Active {
					marker = " *"
				}
				lines = append(lines, p.ID+" – "+p.Name+marker)
			}
			if v.Active == "" {
				lines = append(lines, smartLocalized(de, "Box-wide mode active.", "Boxweiter Modus aktiv."))
			}
			return status, strings.Join(lines, "\n")
		}
	}
	if reply := smartAccountResult(name, result, de); reply != "" {
		return status, reply
	}
	if name == "state" {
		var v struct {
			Playback struct {
				State, Title, Artist string
				Volume               *int
			}
			Device struct {
				Battery  *float64 `json:"battery_percent"`
				Charging *bool    `json:"charging"`
				WiFi     *float64 `json:"wifi_signal_dbm"`
			}
			Metrics struct {
				CPU         float64 `json:"cpu_percent"`
				Temperature float64 `json:"temperature_c"`
			}
			SleepTimer  haPoweroffTimerStatus `json:"sleep_timer"`
			FinishAlbum bool                  `json:"finish_album_active"`
		}
		if json.Unmarshal(result, &v) != nil {
			return 502, smartLocalized(de, "Status unavailable.", "Status nicht verfügbar.")
		}
		lines := []string{fmt.Sprintf("%s: %s %s", v.Playback.State, v.Playback.Title, v.Playback.Artist)}
		if v.Playback.Volume != nil {
			lines = append(lines, fmt.Sprintf("%s: %d%%", smartLocalized(de, "Volume", "Lautstärke"), *v.Playback.Volume))
		}
		if v.Device.Battery != nil {
			lines = append(lines, fmt.Sprintf("%s: %.0f%%", smartLocalized(de, "Battery", "Akku"), *v.Device.Battery))
		}
		if v.Device.Charging != nil && *v.Device.Charging {
			lines = append(lines, smartLocalized(de, "Charging", "Akku lädt"))
		}
		if v.Device.WiFi != nil {
			lines = append(lines, fmt.Sprintf("WLAN: %.0f dBm", *v.Device.WiFi))
		}
		lines = append(lines, fmt.Sprintf("CPU: %.1f%% / %.1f °C", v.Metrics.CPU, v.Metrics.Temperature))
		if v.FinishAlbum {
			lines = append(lines, smartLocalized(de, "Power off after queue enabled", "Ausschalten nach Wiedergabeliste aktiv"))
		}
		if v.SleepTimer.Active {
			lines = append(lines, fmt.Sprintf("Timer: %d min", (v.SleepTimer.RemainingS+59)/60))
		}
		if allowed("parental_control") && a.Store != nil {
			lines = append(lines, formatSmartParent(a.parentalParentStatusAt(time.Now()), de, false))
		}
		return status, strings.Join(lines, "\n")
	}
	if name == "spotify_preload_status" {
		var syncStatus struct {
			Config  store.SpotifySmartSyncConfig `json:"config"`
			State   store.SpotifySmartSyncState  `json:"state"`
			Running bool                         `json:"running"`
		}
		if json.Unmarshal(result, &syncStatus) == nil && syncStatus.Config.Enabled {
			statusText := firstText(syncStatus.State.Status, "idle")
			if syncStatus.Running {
				statusText = "running"
			}
			return status, fmt.Sprintf("Smart Sync: %s\n%s: %s\n%s: %d / %d\n%s: %d / %d / %d\n%s: %d", statusText, smartLocalized(de, "Last run", "Letzter Lauf"), syncStatus.State.LastRun, smartLocalized(de, "Added / existing", "Neu / vorhanden"), syncStatus.State.Added, syncStatus.State.Existing, smartLocalized(de, "Updated / removed / conflicts", "Aktualisiert / entfernt / Konflikte"), syncStatus.State.Updated, syncStatus.State.Removed, syncStatus.State.Conflicts, smartLocalized(de, "Playlists", "Playlists"), len(syncStatus.State.Playlists))
		}
		var st preloadState
		if json.Unmarshal(result, &st) == nil {
			return status, fmt.Sprintf("%s: %s (%d/%d)\n%s: %d", smartLocalized(de, "Preload", "Vorladen"), firstText(st.Phase, "idle"), st.TracksDone, st.TracksTotal, smartLocalized(de, "Errors", "Fehler"), st.Errors)
		}
	}
	if name == "spotify_playlists" {
		var names []string
		if json.Unmarshal(result, &names) == nil {
			if len(names) == 0 {
				return status, smartLocalized(de, "No configured playlists.", "Keine eingerichteten Playlists.")
			}
			return status, strings.Join(names, "\n")
		}
	}
	if name == "parent_status" {
		var v ParentalParentStatus
		if json.Unmarshal(result, &v) == nil {
			if cmd, _ := smartCommandParts(text); cmd == "/week" {
				return status, a.smartWeeklyReport(time.Now(), de)
			}
			return status, formatSmartParent(v, de, false)
		}
	}
	if status == 202 {
		return status, smartLocalized(de, "Accepted.", "Auftrag angenommen.")
	}
	return status, "OK"
}
func formatSmartParent(v ParentalParentStatus, de, week bool) string {
	if week {
		lines := []string{smartLocalized(de, "Last seven days: listening / games", "Letzte sieben Tage: Hörzeit / Spielzeit")}
		if v.ProfileName != "" {
			lines = append(lines, v.ProfileName)
		}
		for _, d := range v.History {
			lines = append(lines, fmt.Sprintf("%s: %d / %d min", d.Date, d.ListeningSeconds/60, d.GameSeconds/60))
		}
		return strings.Join(lines, "\n")
	}
	lines := []string{fmt.Sprintf("%s: %d min", smartLocalized(de, "Listening today", "Hörzeit heute"), v.ListeningSecondsToday/60), fmt.Sprintf("%s: %d min", smartLocalized(de, "Games today", "Spielzeit heute"), v.GameSecondsToday/60)}
	if v.DailyLimitsEnabled && v.DailyLimitMinutes > 0 {
		lines = append(lines, fmt.Sprintf("%s: %d min", smartLocalized(de, "Listening remaining", "Hörzeit übrig"), v.RemainingSecondsToday/60))
	}
	if v.GameLimitsEnabled && v.GameLimitMinutes > 0 {
		lines = append(lines, fmt.Sprintf("%s: %d min", smartLocalized(de, "Game time remaining", "Spielzeit übrig"), v.GameRemainingSeconds/60))
	}
	lines = append(lines, formatPhotoStatus(v.Photos, de))
	if v.ProfileName != "" {
		lines = append([]string{smartLocalized(de, "Profile: ", "Profil: ") + v.ProfileName}, lines...)
	}
	if v.Locked {
		lines = append(lines, smartLocalized(de, "Playback locked", "Wiedergabe gesperrt")+": "+v.Reason)
	}
	return strings.Join(lines, "\n")
}
func (a *API) registerAppSmartHomeRoutes(mux *http.ServeMux) {
	a.registerAppParentProfileRoutes(mux)
	allowed := func(r *http.Request) (func(string) bool, bool) {
		scope, ok := a.appBearerScope(r)
		return func(s string) bool {
			switch s {
			case "read", "control", "power", "notify":
				return true
			case "parental_control", "parental_settings", "maintenance", "screenshot", "account":
				return scope == "parent"
			}
			return false
		}, ok
	}
	mux.HandleFunc("GET /api/app/actions", func(w http.ResponseWriter, r *http.Request) {
		allow, ok := allowed(r)
		if !ok {
			haV1Error(w, 401, "unauthorized", "App pairing required")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"commands": smartCommandCatalog(allow)})
	})
	mux.HandleFunc("POST /api/app/actions/run", func(w http.ResponseWriter, r *http.Request) {
		allow, ok := allowed(r)
		if !ok {
			haV1Error(w, 401, "unauthorized", "App pairing required")
			return
		}
		var in struct {
			Command   string `json:"command"`
			Language  string `json:"language"`
			Confirmed bool   `json:"confirmed"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		if smartCommandRequiresConfirm(in.Command) && !in.Confirmed {
			haV1Error(w, 409, "confirmation_required", "Confirm action")
			return
		}
		status, reply := a.runSmartCommand(r.Context(), in.Command, allow, in.Language == "de")
		w.Header().Set("Cache-Control", "no-store")
		if status >= 400 {
			jsonResponse(w, status, map[string]any{"error": reply})
			return
		}
		jsonResponse(w, status, map[string]any{"message": reply})
	})
}
