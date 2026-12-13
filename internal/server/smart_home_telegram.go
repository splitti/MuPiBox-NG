package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type telegramSettings struct {
	Account        bool     `json:"account"`
	DetailedReport bool     `json:"detailed_report"`
	AutoScreenshot bool     `json:"auto_screenshot"`
	Screenshot     bool     `json:"screenshot"`
	Enabled        bool     `json:"enabled"`
	Token          *string  `json:"token,omitempty"`
	Chats          []string `json:"chats"`
	Control        bool     `json:"control"`
	Power          bool     `json:"power"`
	Notify         bool     `json:"notify"`
	Parental       bool     `json:"parental"`
	Maintenance    bool     `json:"maintenance"`
	PlaybackAlerts bool     `json:"playback_alerts"`
	SystemAlerts   bool     `json:"system_alerts"`
	WeeklyReport   bool     `json:"weekly_report"`
}
type telegramRuntime struct {
	mu    sync.Mutex
	once  sync.Once
	phase string
}

var telegramTokenPattern = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,100}$`)

func (c telegramSettings) validate() error {
	if c.Token != nil && *c.Token != "" && !telegramTokenPattern.MatchString(*c.Token) {
		return errors.New("invalid bot token")
	}
	if c.AutoScreenshot && (!c.Screenshot || !c.PlaybackAlerts) {
		return errors.New("automatic screenshots require screenshot permission and playback notifications")
	}
	if len(c.Chats) > 20 {
		return errors.New("maximum 20 private chat IDs")
	}
	seen := map[string]bool{}
	for _, id := range c.Chats {
		n, e := strconv.ParseInt(id, 10, 64)
		if e != nil || n <= 0 || strconv.FormatInt(n, 10) != id || seen[id] {
			return errors.New("invalid or duplicate private chat ID")
		}
		seen[id] = true
	}
	if c.Enabled && (c.Token == nil || *c.Token == "" || len(c.Chats) == 0) {
		return errors.New("bot token and private chat allowlist required")
	}
	return nil
}
func (c telegramSettings) allows(scope string) bool {
	switch scope {
	case "read":
		return true
	case "screenshot":
		return c.Screenshot
	case "account":
		return c.Account
	case "maintenance":
		return c.Maintenance
	case "control":
		return c.Control
	case "notify":
		return c.Notify
	case "power":
		return c.Power
	case "parental_control", "parental_settings":
		return c.Parental
	}
	return false
}
func (c telegramSettings) chatAllowed(id int64, kind string, from int64) bool {
	if kind != "private" || id <= 0 || from != id {
		return false
	}
	for _, s := range c.Chats {
		if s == strconv.FormatInt(id, 10) {
			return true
		}
	}
	return false
}
func (a *API) telegramConfig() (telegramSettings, error) {
	c := telegramSettings{Chats: []string{}}
	if a.Store == nil {
		return c, errors.New("store unavailable")
	}
	raw, ok, err := a.Store.LoadSmartHomeTelegram()
	if err != nil {
		return c, err
	}
	if ok {
		err = json.Unmarshal([]byte(raw), &c)
	}
	return c, err
}
func telegramSame(a, b telegramSettings) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
func (a *API) telegramPhase(s string) {
	a.smartTelegram.mu.Lock()
	a.smartTelegram.phase = s
	a.smartTelegram.mu.Unlock()
}
func (a *API) registerSmartHomeTelegram(mux *http.ServeMux) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		c, err := a.telegramConfig()
		if err != nil {
			haV1Error(w, 503, "unavailable", "Telegram configuration unavailable")
			return
		}
		if r.Method == "PUT" {
			var next telegramSettings
			if !haV1Parse(w, r, &next) {
				return
			}
			if next.Token == nil {
				next.Token = c.Token
			}
			if err = next.validate(); err != nil {
				haV1Error(w, 400, "invalid_config", err.Error())
				return
			}
			data, _ := json.Marshal(next)
			if a.Store.SaveSmartHomeTelegram(string(data)) != nil {
				haV1Error(w, 500, "save_failed", "Telegram settings could not be saved")
				return
			}
			if !next.Enabled || !next.SystemAlerts || telegramPowerConfigKey(c) != telegramPowerConfigKey(next) {
				a.telegramPowerMu.Lock()
				_ = a.Store.SaveTelegramPowerEvent("{}")
				a.telegramPowerMu.Unlock()
			}

			if !next.DetailedReport {
				if err := a.clearSmartListening(); err != nil {
					haV1Error(w, 500, "save_failed", "Could not clear listening report")
					return
				}
			}
			if !telegramSame(c, next) {
				a.telegramPhase("connecting")
			}
			c = next
		}
		set := c.Token != nil && *c.Token != ""
		c.Token = nil
		a.smartTelegram.mu.Lock()
		phase := a.smartTelegram.phase
		a.smartTelegram.mu.Unlock()
		if !c.Enabled {
			phase = "disabled"
		} else if phase == "" {
			phase = "connecting"
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"settings": c, "token_set": set, "status": phase})
	}
	mux.HandleFunc("GET /api/admin/smart-home/telegram", handler)
	mux.HandleFunc("PUT /api/admin/smart-home/telegram", handler)
	mux.HandleFunc("POST /api/admin/smart-home/telegram/test", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		c, e := a.telegramConfig()
		if e != nil || c.Token == nil || *c.Token == "" || len(c.Chats) == 0 {
			haV1Error(w, 409, "configuration", "Save bot token and chat IDs first")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		sent := 0
		for _, id := range c.Chats {
			if ctx.Err() != nil {
				break
			}
			chat, _ := strconv.ParseInt(id, 10, 64)
			call, stop := context.WithTimeout(ctx, 3*time.Second)
			e := telegramCall(call, *c.Token, "sendMessage", map[string]any{"chat_id": chat, "text": "MuPiBox NG – test"}, nil)
			stop()
			if e == nil {
				sent++
			}
		}
		if sent == 0 {
			haV1Error(w, 503, "unavailable", "No test message delivered")
			return
		}
		jsonResponse(w, 200, map[string]int{"sent": sent, "total": len(c.Chats)})
	})
	mux.HandleFunc("POST /api/admin/smart-home/telegram/discover", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		c, e := a.telegramConfig()
		if e != nil || c.Enabled || c.Token == nil || *c.Token == "" {
			haV1Error(w, 409, "configuration", "Save the token and disable Telegram before discovering chats")
			return
		}
		var updates []telegramUpdate
		if telegramCall(r.Context(), *c.Token, "getUpdates", map[string]any{"limit": 50, "timeout": 0, "allowed_updates": []string{"message"}}, &updates) != nil {
			haV1Error(w, 503, "unavailable", "Telegram discovery failed")
			return
		}
		ids := []string{}
		seen := map[string]bool{}
		for _, u := range updates {
			m := u.Message
			if m == nil || m.From.Bot || m.Chat.Type != "private" || m.From.ID != m.Chat.ID || m.Chat.ID <= 0 {
				continue
			}
			id := strconv.FormatInt(m.Chat.ID, 10)
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"chat_ids": ids})
	})
}

type telegramUpdate struct {
	ID      int64 `json:"update_id"`
	Message *struct {
		Date int64  `json:"date"`
		Text string `json:"text"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		From struct {
			ID  int64 `json:"id"`
			Bot bool  `json:"is_bot"`
		} `json:"from"`
	} `json:"message"`
}

var telegramClient = &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func telegramCall(ctx context.Context, token, method string, body any, result any) error {
	if !telegramTokenPattern.MatchString(token) {
		return errors.New("invalid token")
	}
	switch method {
	case "getUpdates", "sendMessage", "setMyCommands":
	default:
		return errors.New("invalid method")
	}
	data, e := json.Marshal(body)
	if e != nil {
		return errors.New("encode failed")
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+token+"/"+method, bytes.NewReader(data))
	if e != nil {
		return errors.New("request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := telegramClient.Do(req)
	if e != nil {
		return errors.New("telegram unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("telegram request rejected")
	}
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1024*1024)).Decode(&envelope) != nil || !envelope.OK {
		return errors.New("invalid telegram response")
	}
	if result != nil && json.Unmarshal(envelope.Result, result) != nil {
		return errors.New("invalid telegram result")
	}
	return nil
}
func (a *API) StartSmartHomeTelegram() {
	a.smartTelegram.once.Do(func() {
		a.runBackground(func(ctx context.Context) {
			for ctx.Err() == nil {
				c, e := a.telegramConfig()
				if e != nil || c.validate() != nil {
					a.telegramPhase("configuration_error")
				} else if !c.Enabled {
					a.telegramPhase("disabled")
				} else {
					a.telegramSession(ctx, c)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		})
	})
}
func (a *API) telegramSession(ctx context.Context, c telegramSettings) {
	a.telegramPhase("connecting")
	valid := func() bool { now, e := a.telegramConfig(); return ctx.Err() == nil && e == nil && telegramSame(c, now) }
	token := *c.Token
	// Discard any queued messages on startup, preventing replay after outages.
	// A short poll and date check additionally reject stale commands.
	var updates []telegramUpdate
	if telegramCall(ctx, token, "getUpdates", map[string]any{"offset": -1, "limit": 1, "timeout": 0, "allowed_updates": []string{"message"}}, &updates) != nil {
		a.telegramPhase("connection_error")
		return
	}
	var offset int64
	for _, u := range updates {
		if u.ID >= offset {
			offset = u.ID + 1
		}
	}
	started := time.Now().Unix()
	for _, id := range c.Chats {
		if !valid() {
			return
		}
		chatID, _ := strconv.ParseInt(id, 10, 64)
		commands := []map[string]string{{"command": "confirm", "description": "Confirm pending action"}, {"command": "cancel", "description": "Cancel pending action"}}
		for _, cmd := range smartCommandCatalog(c.allows) {
			commands = append(commands, map[string]string{"command": strings.TrimPrefix(cmd.Command, "/"), "description": cmd.EN})
		}
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = telegramCall(call, token, "setMyCommands", map[string]any{"scope": map[string]any{"type": "chat", "chat_id": chatID}, "commands": commands}, nil)
		cancel()
	}
	var alerts telegramAlertState
	pending := map[int64]telegramPendingCommand{}
	if c.SystemAlerts {
		call, cancel := context.WithTimeout(ctx, 4*time.Second)
		a.deliverTelegramPowerEvent(call, c)
		cancel()
		alerts.lastPowerRetry = time.Now()
		a.telegramBroadcast(ctx, c, "MuPiBox NG connected.")
	}

	a.telegramPhase("connected")
	defer func() {
		a.smartTelegram.mu.Lock()
		if a.smartTelegram.phase == "connected" {
			a.smartTelegram.phase = "disconnected"
		}
		a.smartTelegram.mu.Unlock()
	}()
	for valid() {
		updates = nil
		if telegramCall(ctx, token, "getUpdates", map[string]any{"offset": offset, "limit": 20, "timeout": 10, "allowed_updates": []string{"message"}}, &updates) != nil {
			a.telegramPhase("connection_error")
			return
		}
		for _, u := range updates {
			if u.ID < offset {
				continue
			}
			offset = u.ID + 1
			m := u.Message
			if m == nil || m.From.Bot || !valid() || !c.chatAllowed(m.Chat.ID, m.Chat.Type, m.From.ID) || m.Date < started || time.Now().Unix()-m.Date > 30 || m.Date > time.Now().Unix()+5 {
				continue
			}
			de := a.telegramGerman()
			if cmd, arg := smartCommandParts(m.Text); cmd == "/screen" && arg == "" && c.Screenshot {
				_, raw := a.executeSmartHomeAction(ctx, "screenshot", nil, c.allows)
				if len(raw) > 0 && valid() && telegramSendScreenshot(ctx, token, m.Chat.ID, raw) == nil {
					continue
				}
				if valid() {
					_ = telegramCall(ctx, token, "sendMessage", map[string]any{"chat_id": m.Chat.ID, "text": smartLocalized(de, "Screenshot unavailable.", "Bildschirmfoto nicht verfügbar.")}, nil)
				}
				continue
			}
			reply := ""
			if isSmartHelp(m.Text) {
				reply = smartHelpText(c.allows, de, m.Text)
			} else {
				reply = a.telegramConfirmedCommand(ctx, c, m.Chat.ID, m.Text, de, pending, time.Now())
			}
			if reply != "" && valid() {
				body := map[string]any{"chat_id": m.Chat.ID, "text": reply}
				if isSmartHelp(m.Text) {
					body["reply_markup"] = smartCommandKeyboard(c.allows, de)
				}
				_ = telegramCall(ctx, token, "sendMessage", body, nil)
			}
		}
		if valid() {
			a.telegramCheckAlerts(ctx, c, &alerts)
		}
		// An empty response should normally be a long poll; protect against a tight loop.
		if len(updates) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}
func telegramAction(text string) (string, map[string]any) { return smartCommandAction(text) }
func (a *API) telegramCommand(ctx context.Context, c telegramSettings, text string) string {
	if isSmartHelp(text) {
		return smartHelpText(c.allows, false, text)
	}
	_, reply := a.runSmartCommand(ctx, text, c.allows, false)
	return reply
}
