package server

import (
	"context"
	"strings"
	"time"
)

type telegramPendingCommand struct {
	command string
	until   time.Time
}

func (a *API) telegramConfirmedCommand(ctx context.Context, c telegramSettings, chat int64, text string, de bool, pending map[int64]telegramPendingCommand, now time.Time) string {
	cmd, arg := smartCommandParts(text)
	if cmd == "/cancel" && arg == "" {
		delete(pending, chat)
		return smartLocalized(de, "Canceled.", "Abgebrochen.")
	}
	if cmd == "/confirm" && arg == "" {
		p, ok := pending[chat]
		delete(pending, chat)
		if !ok || !now.Before(p.until) {
			return smartLocalized(de, "No pending command.", "Keine ausstehende Bestätigung.")
		}
		_, reply := a.runSmartCommand(ctx, p.command, c.allows, de)
		return reply
	}
	name, _ := smartCommandAction(text)
	if name != "" {
		action, ok := a.smartHomeActionFor(name)
		if !ok || !c.allows(action.scope) {
			return smartLocalized(de, "Permission denied.", "Keine Berechtigung.")
		}
		if smartCommandRequiresConfirm(text) {
			// Resolve relative profile references before presenting the confirmation.
			// A profile switch during the next 30 seconds must not change its target.
			pinned, err := a.pinProfileCommand(text)
			if err != nil {
				return smartLocalized(de, "Unknown profile. /users", "Unbekanntes Profil. /users")
			}
			text = pinned
			pending[chat] = telegramPendingCommand{strings.TrimSpace(text), now.Add(30 * time.Second)}
			return smartLocalized(de, "Confirm within 30 seconds with /confirm, or /cancel.", "Innerhalb von 30 Sekunden mit /confirm bestätigen oder /cancel abbrechen.") + "\n" + strings.TrimSpace(text)
		}
	}

	_, reply := a.runSmartCommand(ctx, text, c.allows, de)
	return reply
}

func smartCommandRequiresConfirm(text string) bool {
	cmd, _ := smartCommandParts(text)
	if cmd == "/spotify-disconnect" {
		cmd = "/spotify_disconnect"
	}
	for _, spec := range smartCommands {
		if cmd == spec.Command {
			return spec.Confirm
		}
	}
	return false
}

func (a *API) pinProfileCommand(text string) (string, error) {
	cmd, arg := smartCommandParts(text)
	name, payload := smartCommandAction(text)
	if name == "tile_settings" || name == "tile_change" {
		r := a.parentalRuntimeSnapshot()
		ref, _ := payload["profile"].(string)
		id, e := resolveProfileID(r, ref, true)
		if e != nil {
			return "", e
		}
		if id == "" {
			id = "box"
		}
		parts := strings.Fields(arg)
		n := 2
		if cmd == "/tilefree" {
			n = 1
		}
		return cmd + " " + strings.Join(parts[:n], " ") + " " + id, nil
	}
	if name == "profile_change" && payload["action"] != "limit" && payload["action"] != "quiet_day" {
		return text, nil
	}
	if name != "profile_change" && name != "photo_change" && name != "photo_settings" && name != "profile_budget" && cmd != "/resetgames" {
		return text, nil
	}
	r := a.parentalRuntimeSnapshot()
	ref, _ := payload["id"].(string)
	id, err := resolveProfileID(r, ref, name != "profile_change")
	if err != nil {
		return "", err
	}
	if id == "" {
		id = "box"
	}
	switch cmd {
	case "/userquiet":
		parts := strings.Fields(arg)
		n := 2
		if parts[0] == "set" {
			n = 4
		}
		return cmd + " " + strings.Join(parts[:n], " ") + " " + id, nil
	case "/resetgames", "/resetlisten", "/photofree", "/photoreset":
		return cmd + " " + id, nil
	case "/photolimit", "/userlimit", "/usergamelimit", "/limit", "/gamelimit":
		parts := strings.Fields(arg)
		if len(parts) >= 3 {
			return cmd + " " + strings.Join(parts[:3], " ") + " " + id, nil
		}
	case "/photomode":
		parts := strings.Fields(arg)
		if len(parts) > 0 {
			return cmd + " " + parts[0] + " " + id, nil
		}
	}
	return text, nil
}
