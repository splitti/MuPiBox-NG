package server

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"
)

type telegramAlertState struct {
	initialized           bool
	playback, state       string
	locked, low, charging bool
	chargingKnown         bool
	lastPowerRetry        time.Time
	lastPlayback          time.Time
	lastScreenshot        time.Time
	screenshotTitle       string
}

func (a *API) telegramGerman() bool {
	if a.Store == nil {
		return false
	}
	s, ok, e := a.Store.LoadBoxSettings()
	return e == nil && ok && s.Language == "de"
}
func (a *API) telegramBroadcast(ctx context.Context, c telegramSettings, text string) {
	for _, id := range c.Chats {
		current, e := a.telegramConfig()
		if e != nil || !telegramSame(c, current) || ctx.Err() != nil {
			return
		}
		chat, _ := strconv.ParseInt(id, 10, 64)
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		_ = telegramCall(call, *c.Token, "sendMessage", map[string]any{"chat_id": chat, "text": text}, nil)
		cancel()
	}
}
func telegramAutomaticScreenshotDue(c telegramSettings, last *telegramAlertState, np nowPlayingResponse, now time.Time) bool {
	if !c.Enabled || !c.AutoScreenshot || !c.Screenshot || !c.PlaybackAlerts || np.State != "playing" || np.Title == "" || np.Live {
		return false
	}
	key := np.Source + "\x00" + np.Title + "\x00" + np.Artist + "\x00" + np.Album
	if key == last.screenshotTitle {
		return false
	}
	last.screenshotTitle = key
	if !last.initialized || now.Sub(last.lastScreenshot) < time.Minute {
		return false
	}
	last.lastScreenshot = now
	return true
}
func (a *API) telegramAutoScreenshot(ctx context.Context, c telegramSettings) {
	if c.Token == nil {
		return
	}
	call, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	epoch := a.smartCaptureEpoch.Load()
	valid := func() bool {
		current, e := a.telegramConfig()
		return e == nil && telegramSame(c, current) && call.Err() == nil && !a.smartScreenshotBlocked() && epoch == a.smartCaptureEpoch.Load()
	}
	if !valid() {
		return
	}
	raw, e := a.smartCaptureScreenshotMode(call, true)
	if e != nil {
		return
	}
	for _, id := range c.Chats {
		if !valid() {
			return
		}
		chat, _ := strconv.ParseInt(id, 10, 64)
		send, done := context.WithTimeout(call, 3*time.Second)
		_ = telegramSendScreenshot(send, *c.Token, chat, raw)
		done()
	}
}
func (a *API) telegramWeeklyReports(now time.Time, de bool) []string {
	r := a.parentalRuntimeSnapshot()
	if len(r.Profiles) == 0 {
		return []string{a.smartWeeklyReport(now, de)}
	}
	ids := make([]string, 0, len(r.Profiles))
	for id := range r.Profiles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	settings := a.parentalSettings()
	out := make([]string, 0, len(ids)+1)
	for _, id := range ids {
		out = append(out, formatProfileBudget(profileBudgetStatus(settings, r, id, now), de, true))
	}
	if detail := a.smartListeningSummary(now, de); detail != "" {
		out = append(out, smartLocalized(de, "Detailed content (whole box):", "Detaillierte Hörinhalte (gesamte Box):")+"\n"+detail)
	}
	return out
}
func (a *API) telegramCheckAlerts(ctx context.Context, c telegramSettings, last *telegramAlertState) {
	if !c.PlaybackAlerts && !c.SystemAlerts && !c.WeeklyReport {
		return
	}
	now := time.Now()
	de := a.telegramGerman()
	np := a.nowPlaying()
	p := a.parentalStatusAt(now)
	system := a.currentSystemStatus()
	chargingKnown := system.Battery.Available
	charging := system.Battery.Available && system.Battery.Charging
	low := system.Battery.Available && system.Battery.Percent <= 10 && !system.Battery.Charging
	if c.SystemAlerts && a.Store != nil {
		hat := a.MuPiHATStatus(ctx)
		if hat.HardwareAvailable && hat.BatteryPresent && hat.BatteryPercent != nil {
			chargingKnown = true
			charging = hat.Charging
			low = *hat.BatteryPercent <= 10 && !hat.ExternalPower && !hat.Charging
		}
	}
	playback := np.Title + " / " + np.Artist
	if last.initialized {
		if c.SystemAlerts && c.Parental && p.Locked && !last.locked {
			a.telegramBroadcast(ctx, c, smartLocalized(de, "Playback locked: ", "Wiedergabe gesperrt: ")+p.Reason)
		}
		if c.SystemAlerts && low && !last.low {
			a.telegramBroadcast(ctx, c, smartLocalized(de, "Battery low.", "Akku fast leer."))
		}
		if c.SystemAlerts && chargingKnown && last.chargingKnown && charging != last.charging {
			if charging {
				a.telegramBroadcast(ctx, c, smartLocalized(de, "Battery charging.", "Akku wird geladen."))
			} else {
				a.telegramBroadcast(ctx, c, smartLocalized(de, "Charging ended.", "Ladevorgang beendet."))
			}
		}
		if c.PlaybackAlerts && (playback != last.playback || np.State != last.state) && now.Sub(last.lastPlayback) >= 15*time.Second {
			a.telegramBroadcast(ctx, c, fmt.Sprintf("%s: %s", np.State, playback))
			last.lastPlayback = now
		}
	}
	if telegramAutomaticScreenshotDue(c, last, np, now) {
		a.telegramAutoScreenshot(ctx, c)
	}
	last.initialized = true
	last.playback = playback
	last.state = np.State
	last.locked = p.Locked
	last.low = low
	last.charging = charging
	last.chargingKnown = chargingKnown
	if c.SystemAlerts && now.Sub(last.lastPowerRetry) >= time.Minute {
		last.lastPowerRetry = now
		call, cancel := context.WithTimeout(ctx, 4*time.Second)
		a.deliverTelegramPowerEvent(call, c)
		cancel()
	}
	if c.WeeklyReport && c.Parental && now.Weekday() == time.Sunday && now.Hour() == 19 && a.Store != nil {
		key := now.Format("2006-01-02")
		old, _, e := a.Store.LoadTelegramWeeklyReport()
		if e == nil && old != key && a.Store.SaveTelegramWeeklyReport(key) == nil {
			for _, report := range a.telegramWeeklyReports(now, de) {
				a.telegramBroadcast(ctx, c, report)
			}
		}
	}
}
