package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"time"
)

// Persist an accepted power request before the process disappears. Network
// delivery is deliberately not on the critical power path.
type telegramPowerEvent struct {
	At      time.Time `json:"at"`
	Action  string    `json:"action"`
	Reason  string    `json:"reason"`
	Config  string    `json:"config"`
	Pending []string  `json:"pending"`
}

func telegramPowerConfigKey(c telegramSettings) string {
	// Do not persist the token a second time. Bind pending notifications to
	// precisely the configured bot and recipient list.
	raw, _ := json.Marshal(struct {
		Token *string
		Chats []string
	}{c.Token, c.Chats})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (a *API) schedulePowerWithReason(ctx context.Context, action, reason string) error {
	if action == "poweroff" || action == "reboot" {
		a.wledPoweroff()
	}
	// The display shows its goodbye picture while the box goes down.
	a.poweringOff.Store(action == "poweroff")
	err := a.Connectivity.SchedulePower(ctx, action)
	if err == nil {
		a.recordTelegramPowerEvent(action, reason)
	} else {
		a.poweringOff.Store(false)
		a.wledPowerFailed()
	}
	return err
}
func (a *API) recordTelegramPowerEvent(action, reason string) {
	if a.Store == nil {
		return
	}
	c, e := a.telegramConfig()
	if e != nil || !c.Enabled || !c.SystemAlerts || c.validate() != nil {
		return
	}
	a.telegramPowerMu.Lock()
	current, err := a.telegramConfig()
	if err != nil || !telegramSame(c, current) {
		a.telegramPowerMu.Unlock()
		return
	}
	event := telegramPowerEvent{At: time.Now(), Action: action, Reason: reason, Config: telegramPowerConfigKey(c), Pending: append([]string(nil), c.Chats...)}
	raw, _ := json.Marshal(event)
	e = a.Store.SaveTelegramPowerEvent(string(raw))
	a.telegramPowerMu.Unlock()
	if e != nil {
		return
	}
	a.runBackground(func(ctx context.Context) {
		call, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		a.deliverTelegramPowerEvent(call, c)
	})
}
func powerEventMessage(e telegramPowerEvent, de bool) string {
	reasons := map[string][2]string{
		"remote":          {"remote control", "Fernsteuerung"},
		"admin":           {"Admin", "Admin"},
		"button":          {"hardware button", "Hardwaretaste"},
		"idle":            {"inactivity", "Inaktivität"},
		"timer":           {"power-off timer", "Ausschalt-Timer"},
		"battery":         {"critical battery", "kritischer Akkustand"},
		"standby_battery": {"critical battery in standby", "kritischer Akkustand im Standby"},
		"album":           {"end of playback queue", "Ende der Wiedergabeliste"},
	}
	r := reasons[e.Reason]
	reason := r[0]
	if de {
		reason = r[1]
	}
	if reason == "" {
		reason = smartLocalized(de, "unknown", "unbekannt")
	}
	action := smartLocalized(de, "Power-off scheduled", "Ausschalten angefordert")
	if e.Action == "reboot" {
		action = smartLocalized(de, "Restart scheduled", "Neustart angefordert")
	}
	return action + ": " + reason + " (" + e.At.Local().Format("2006-01-02 15:04:05") + ")"
}
func (a *API) deliverTelegramPowerEvent(ctx context.Context, c telegramSettings) {
	if a.Store == nil || !c.Enabled || !c.SystemAlerts || c.validate() != nil {
		return
	}
	// Never hold the mutex during network I/O; the shutdown path must not
	// block behind a slow Telegram connection.
	a.telegramPowerMu.Lock()
	raw, ok, err := a.Store.LoadTelegramPowerEvent()
	var ev telegramPowerEvent
	if err != nil || !ok || json.Unmarshal([]byte(raw), &ev) != nil || len(ev.Pending) == 0 || a.telegramPowerSending {
		a.telegramPowerMu.Unlock()
		return
	}
	if ev.Config != telegramPowerConfigKey(c) || time.Since(ev.At) > 48*time.Hour || ev.At.After(time.Now().Add(time.Minute)) {
		_ = a.Store.SaveTelegramPowerEvent("{}")
		a.telegramPowerMu.Unlock()
		return
	}
	a.telegramPowerSending = true
	a.telegramPowerMu.Unlock()
	defer func() { a.telegramPowerMu.Lock(); a.telegramPowerSending = false; a.telegramPowerMu.Unlock() }()
	for _, id := range ev.Pending {
		current, e := a.telegramConfig()
		if e != nil || !telegramSame(c, current) || ctx.Err() != nil {
			return
		}
		chat, e := strconv.ParseInt(id, 10, 64)
		if e != nil || !c.chatAllowed(chat, "private", chat) {
			continue
		}
		call, cancel := context.WithTimeout(ctx, 2*time.Second)
		e = telegramCall(call, *c.Token, "sendMessage", map[string]any{"chat_id": chat, "text": powerEventMessage(ev, a.telegramGerman())}, nil)
		cancel()
		if e != nil {
			continue
		}
		a.telegramPowerMu.Lock()
		latest, _, e := a.Store.LoadTelegramPowerEvent()
		var stored telegramPowerEvent
		if e == nil && json.Unmarshal([]byte(latest), &stored) == nil && stored.At.Equal(ev.At) && stored.Config == ev.Config {
			pending := []string{}
			for _, p := range stored.Pending {
				if p != id {
					pending = append(pending, p)
				}
			}
			stored.Pending = pending
			if len(pending) == 0 {
				_ = a.Store.SaveTelegramPowerEvent("{}")
			} else {
				data, _ := json.Marshal(stored)
				_ = a.Store.SaveTelegramPowerEvent(string(data))
			}
		}
		a.telegramPowerMu.Unlock()
	}
}
