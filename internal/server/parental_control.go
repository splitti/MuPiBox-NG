package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

var errParentalPlaybackLocked = errors.New("parental control: playback is currently unavailable")

type ParentalControlStatus struct {
	TileRemainingSeconds             map[string]int64 `json:"tile_remaining_seconds,omitempty"`
	LockedTileIDs                    []string         `json:"locked_tile_ids,omitempty"`
	FavoriteScope                    string           `json:"favorite_scope"`
	Photos                           photoStatus      `json:"photos"`
	ProfileActive                    bool             `json:"profile_active,omitempty"`
	ProfileListeningLimitMinutes     int              `json:"profile_listening_limit_minutes,omitempty"`
	ProfileListeningSecondsToday     int64            `json:"profile_listening_seconds_today,omitempty"`
	ProfileListeningRemainingSeconds int64            `json:"profile_listening_remaining_seconds,omitempty"`
	ProfileGameLimitMinutes          int              `json:"profile_game_limit_minutes,omitempty"`
	ProfileGameSecondsToday          int64            `json:"profile_game_seconds_today,omitempty"`
	ProfileGameRemainingSeconds      int64            `json:"profile_game_remaining_seconds,omitempty"`
	InQuietWindow                    bool             `json:"in_quiet_window,omitempty"`
	Enabled                          bool             `json:"enabled"`
	ScheduleEnabled                  bool             `json:"schedule_enabled"`
	Locked                           bool             `json:"locked"`
	Reason                           string           `json:"reason,omitempty"`
	AllowedStart                     string           `json:"allowed_start"`
	AllowedEnd                       string           `json:"allowed_end"`
	NextChange                       string           `json:"next_change,omitempty"`
	ActiveQuietWindow                string           `json:"active_quiet_window,omitempty"`
	BlockedProviders                 []string         `json:"blocked_providers,omitempty"`
	BlockOutputSelection             bool             `json:"block_output_selection"`
	BlockChildOfflineChanges         bool             `json:"block_child_offline_changes"`
	DailyLimitsEnabled               bool             `json:"daily_limits_enabled"`
	DailyLimitMinutes                int              `json:"daily_limit_minutes"`
	GameLimitsEnabled                bool             `json:"game_limits_enabled"`
	GameLimitMinutes                 int              `json:"game_limit_minutes"`
	GameExtensionMinutes             int              `json:"game_extension_minutes"`
	GameSecondsToday                 int64            `json:"game_seconds_today"`
	GameRemainingSeconds             int64            `json:"game_remaining_seconds_today"`
	DailyExtensionMinutes            int              `json:"daily_extension_minutes"`
	ListeningSecondsToday            int64            `json:"listening_seconds_today"`
	RemainingSecondsToday            int64            `json:"remaining_seconds_today"`
	QuietNow                         bool             `json:"quiet_now"`
	QuietUntil                       string           `json:"quiet_until,omitempty"`
	AllowUntil                       string           `json:"allow_until,omitempty"`
	TouchSleepEnabled                bool             `json:"touch_sleep_enabled"`
	TouchSleepPINRequired            bool             `json:"touch_sleep_pin_required"`
	TouchAlarmSetup                  bool             `json:"touch_alarm_setup,omitempty"`
	// TouchPINSet: the switch-off symbol appears only with a PIN to ask for.
	TouchPINSet                      bool             `json:"touch_pin_set,omitempty"`
	SleepTimerEndsAt                 string           `json:"sleep_timer_ends_at,omitempty"`
	SleepReleaseAt                   string           `json:"sleep_release_at,omitempty"`
	SleepTimerRemaining              int64            `json:"sleep_timer_remaining_seconds"`
	SleepTimerAction                 string           `json:"sleep_timer_action,omitempty"`
	PoweroffTimerRemaining           int64            `json:"poweroff_timer_remaining_seconds,omitempty"`
	FadeOutSeconds                   int              `json:"fade_out_seconds"`
	// Finishing is "track" or "queue" while the running title or album may
	// still end although the box is locked.
	Finishing string `json:"finishing,omitempty"`
}

type ParentalHistoryDay struct {
	Date                 string `json:"date"`
	ListeningSeconds     int64  `json:"listening_seconds"`
	LimitMinutes         int    `json:"limit_minutes"`
	ExtensionMinutes     int    `json:"extension_minutes"`
	GameSeconds          int64  `json:"game_seconds"`
	GameLimitMinutes     int    `json:"game_limit_minutes"`
	GameExtensionMinutes int    `json:"game_extension_minutes"`
}

type ParentalParentStatus struct {
	ProfileName string `json:"profile_name,omitempty"`
	ParentalControlStatus
	SleepRelease store.SleepReleaseSettings  `json:"sleep_release"`
	QuietWindows []store.ParentalQuietWindow `json:"quiet_windows,omitempty"`
	DailyLimits  map[string]int              `json:"daily_limits_minutes,omitempty"`
	History      []ParentalHistoryDay        `json:"history"`
}

var parentalWeekdayKeys = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func calendarWeekdayKey(value time.Time) string {
	return parentalWeekdayKeys[int(value.Weekday())]
}

// The day of all time budgets, which may begin later than midnight.
func parentalWeekdayKey(value time.Time) string {
	return calendarWeekdayKey(budgetDay(value))
}

func parentalDayKey(value time.Time) string {
	return budgetDay(value).Format(time.DateOnly)
}

func parentalClockMinutes(value string) (int, bool) {
	var hour, minute int
	if _, err := fmt.Sscanf(strings.TrimSpace(value), "%d:%d", &hour, &minute); err != nil {
		return 0, false
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, false
	}
	return hour*60 + minute, true
}

func parentalScheduleStatus(settings store.ParentalControlSettings, now time.Time) ParentalControlStatus {
	status := ParentalControlStatus{
		Enabled:                  settings.Enabled,
		ScheduleEnabled:          settings.ScheduleEnabled,
		AllowedStart:             settings.AllowedStart,
		AllowedEnd:               settings.AllowedEnd,
		BlockedProviders:         append([]string(nil), settings.BlockedProviders...),
		BlockOutputSelection:     settings.BlockOutputSelection,
		BlockChildOfflineChanges: settings.BlockChildOfflineChanges,
		DailyLimitsEnabled:       settings.DailyLimitsEnabled,
		FadeOutSeconds:           settings.FadeOutSeconds,
	}
	if !settings.Enabled || !settings.ScheduleEnabled {
		return status
	}

	start, okStart := parentalClockMinutes(settings.AllowedStart)
	end, okEnd := parentalClockMinutes(settings.AllowedEnd)
	if !okStart || !okEnd || start == end {
		return status
	}
	nowMinute := now.Hour()*60 + now.Minute()
	allowed := false
	if start < end {
		allowed = nowMinute >= start && nowMinute < end
	} else {
		allowed = nowMinute >= start || nowMinute < end
	}
	status.Locked = !allowed
	if status.Locked {
		status.Reason = "outside_allowed_hours"
	}

	location := now.Location()
	atMinute := func(day time.Time, minute int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), minute/60, minute%60, 0, 0, location)
	}
	var next time.Time
	if start < end {
		switch {
		case allowed:
			next = atMinute(now, end)
		case nowMinute < start:
			next = atMinute(now, start)
		default:
			next = atMinute(now.AddDate(0, 0, 1), start)
		}
	} else {
		switch {
		case allowed && nowMinute >= start:
			next = atMinute(now.AddDate(0, 0, 1), end)
		case allowed:
			next = atMinute(now, end)
		default:
			next = atMinute(now, start)
		}
	}
	status.NextChange = next.Format(time.RFC3339)
	return status
}

func parentalTimeAfter(raw string, now time.Time) (time.Time, bool) {
	value, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, false
	}
	return value, value.After(now)
}

func parentalDaySelected(days []string, key string) bool {
	for _, day := range days {
		if day == key {
			return true
		}
	}
	return false
}

func parentalQuietWindowAt(settings store.ParentalControlSettings, now time.Time) string {
	minute := now.Hour()*60 + now.Minute()
	today := calendarWeekdayKey(now)
	yesterday := calendarWeekdayKey(now.AddDate(0, 0, -1))
	for _, window := range settings.QuietWindows {
		if !window.Enabled {
			continue
		}
		start, okStart := parentalClockMinutes(window.Start)
		end, okEnd := parentalClockMinutes(window.End)
		if !okStart || !okEnd || start == end {
			continue
		}
		active := false
		if start < end {
			active = parentalDaySelected(window.Weekdays, today) && minute >= start && minute < end
		} else {
			active = (parentalDaySelected(window.Weekdays, today) && minute >= start) ||
				(parentalDaySelected(window.Weekdays, yesterday) && minute < end)
		}
		if active {
			return window.Name
		}
	}
	return ""
}

// Resolve a local clock once per timer start. Prefer the later repeated
// DST minute, and the first valid minute after a skipped clock time.
func parentalSleepReleaseAt(settings store.SleepReleaseSettings, ends time.Time) time.Time {
	if settings.Validate() != nil {
		return time.Time{}
	}
	if settings.Mode == "duration" {
		return ends.Add(time.Duration(settings.Hours) * time.Hour)
	}
	if settings.Mode != "clock" && settings.Mode != "weekday" {
		return time.Time{}
	}
	for offset := 0; offset < 3; offset++ {
		day := ends.AddDate(0, 0, offset)
		clock := settings.Clock
		if settings.Mode == "weekday" {
			clock = settings.Weekdays[calendarWeekdayKey(day)]
		}
		target, ok := parentalClockMinutes(clock)
		if !ok {
			return time.Time{}
		}
		noon := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, day.Location())
		var exact, following time.Time
		for cursor := noon.Add(-16 * time.Hour); !cursor.After(noon.Add(16 * time.Hour)); cursor = cursor.Add(time.Minute) {
			if cursor.Format(time.DateOnly) != day.Format(time.DateOnly) {
				continue
			}
			minute := cursor.Hour()*60 + cursor.Minute()
			if minute == target {
				exact = cursor
			} else if minute > target && following.IsZero() {
				following = cursor
			}
		}
		candidate := exact
		if candidate.IsZero() {
			candidate = following
		}
		if candidate.After(ends) {
			return candidate
		}
	}
	return time.Time{}
}

func parentalSleepLocked(runtime store.ParentalRuntimeState, now time.Time) bool {
	ends, err := time.Parse(time.RFC3339, runtime.SleepTimerEndsAt)
	if err != nil || ends.After(now) {
		return false
	}
	release, err := time.Parse(time.RFC3339, runtime.SleepReleaseAt)
	return err != nil || !release.After(ends) || release.After(now)
}

func parentalBaseLockReason(settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, now time.Time) (string, string) {
	reason, name := parentalGlobalLockReason(settings, runtime, now)
	if reason != "" || !settings.Enabled {
		return reason, name
	}
	if _, ok := parentalTimeAfter(runtime.AllowUntil, now); ok {
		return "", ""
	}
	if runtime.ActiveProfile != "" {
		if _, ok := runtime.CurrentProfile(); !ok {
			return "daily_limit", ""
		}
	}
	if profileDailyLimitReached(runtime, now) {
		return "daily_limit", ""
	}
	return "", ""
}
func parentalGlobalLockReason(settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, now time.Time) (string, string) {
	if !settings.Enabled {
		return "", ""
	}
	if runtime.QuietNow {
		if runtime.QuietUntil == "" {
			return "quiet_now", ""
		}
		if until, ok := parentalTimeAfter(runtime.QuietUntil, now); ok && until.After(now) {
			return "quiet_now", ""
		}
	}
	if parentalSleepLocked(runtime, now) {
		return "sleep_timer", ""
	}

	allowOverride := false
	if _, ok := parentalTimeAfter(runtime.AllowUntil, now); ok {
		allowOverride = true
	}
	if allowOverride {
		return "", ""
	}

	if settings.ScheduleEnabled {
		if scheduled := parentalScheduleStatus(settings, now); scheduled.Locked {
			return "outside_allowed_hours", ""
		}
	}
	if name := effectiveParentalQuietWindow(settings, runtime, now); name != "" {
		return "quiet_window", name
	}
	if boxDailyLimitReached(settings, runtime, now) {
		return "daily_limit", ""
	}
	return "", ""
}

func boxDailyLimitReached(settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, now time.Time) bool {
	day := parentalDayKey(now)
	minutes := settings.DailyLimitsMinutes[parentalWeekdayKey(now)]
	return settings.DailyLimitsEnabled && minutes > 0 &&
		runtime.ListeningSeconds[day] >= int64(minutes+runtime.DailyExtensionMinutes[day])*60
}

func profileDailyLimitReached(runtime store.ParentalRuntimeState, now time.Time) bool {
	limit, used, ext := profileListeningLimit(runtime, now)
	return limit > 0 && used >= int64(limit+ext)*60
}

func parentalRuntimeClone(value store.ParentalRuntimeState) store.ParentalRuntimeState {
	out := value
	out.Tiles = store.CloneTileBudgets(value.Tiles)
	out.Photos = value.Photos.Clone()
	out.Profiles = map[string]store.ParentalProfile{}
	for id, p := range value.Profiles {
		out.Profiles[id] = store.CloneParentalProfile(p)
	}
	out.DailyExtensionMinutes = map[string]int{}
	for key, minutes := range value.DailyExtensionMinutes {
		out.DailyExtensionMinutes[key] = minutes
	}
	out.GameSeconds = map[string]int64{}
	for key, seconds := range value.GameSeconds {
		out.GameSeconds[key] = seconds
	}
	out.GameExtensionMinutes = map[string]int{}
	for key, minutes := range value.GameExtensionMinutes {
		out.GameExtensionMinutes[key] = minutes
	}
	out.ListeningSeconds = map[string]int64{}
	for key, seconds := range value.ListeningSeconds {
		out.ListeningSeconds[key] = seconds
	}
	return out
}

func (a *API) loadParentalRuntimeLocked() store.ParentalRuntimeState {
	if a.parentalRuntimeLoaded {
		return a.parentalRuntime
	}
	value := store.NormalizeParentalRuntime(store.ParentalRuntimeState{})
	a.parentalRuntimeSaved = nil
	if a.Store != nil {
		if loaded, err := a.Store.LoadParentalRuntime(); err == nil {
			value = loaded
			a.parentalRuntimeSaved = parentalRuntimeJSON(value)
		}
	}
	a.parentalRuntime = value
	a.parentalRuntimeLoaded = true
	return value
}

// parentalRuntimeJSON is the comparison key for the flush (encoding/json
// sorts map keys, so equal states give equal bytes). Nil on error.
func parentalRuntimeJSON(value store.ParentalRuntimeState) []byte {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return raw
}

func (a *API) parentalRuntimeSnapshot() store.ParentalRuntimeState {
	if a == nil {
		return store.NormalizeParentalRuntime(store.ParentalRuntimeState{})
	}
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	snapshot := parentalRuntimeClone(a.loadParentalRuntimeLocked())
	a.alignSleepTimer(&snapshot)
	// Card awards are immutable journal entries, not writes into the
	// periodically flushed parental.runtime JSON. Enrich only this clone;
	// mutating the cached runtime would double-credit on subsequent reads.
	if a.Store != nil {
		if daily, err := a.Store.RFIDRewardDailyTotals(); err == nil {
			for day, minutes := range daily {
				snapshot.DailyExtensionMinutes[day] += minutes
			}
		} else {
			// Fail closed: without a readable ledger, reward minutes are
			// unavailable, never fabricated from an in-memory scan.
			log.Printf("parental control: RFID reward ledger unavailable: %v", err)
		}
	}
	return snapshot
}

func (a *API) mutateParentalRuntime(persist bool, fn func(*store.ParentalRuntimeState)) store.ParentalRuntimeState {
	if a == nil {
		return store.NormalizeParentalRuntime(store.ParentalRuntimeState{})
	}
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	value := a.loadParentalRuntimeLocked()
	fn(&value)
	value = store.NormalizeParentalRuntime(value)
	a.parentalRuntime = value
	if persist && a.Store != nil {
		if a.parentalRuntimeWritten(a.Store.SaveParentalRuntime(value)) {
			a.parentalRuntimeSaved = parentalRuntimeJSON(value)
		}
	}
	return parentalRuntimeClone(value)
}

func (a *API) flushParentalRuntime() {
	if a == nil || a.Store == nil {
		return
	}
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	if !a.parentalRuntimeLoaded {
		return
	}
	// Called every 30 s around the clock: write only what changed. A
	// failed write keeps the old comparison key, so the next flush retries.
	current := parentalRuntimeJSON(a.parentalRuntime)
	if current != nil && bytes.Equal(current, a.parentalRuntimeSaved) {
		return
	}
	if a.parentalRuntimeWritten(a.Store.SaveParentalRuntime(a.parentalRuntime)) {
		a.parentalRuntimeSaved = current
	}
}

// parentalRuntimeWritten records the result of a runtime write (caller holds
// parentalRuntimeMu). A failure is logged once until a write succeeds, and
// the recovery once, so a read-only or full card does not log every 30 s.
func (a *API) parentalRuntimeWritten(err error) bool {
	if err != nil {
		if !a.parentalRuntimeFailing {
			log.Printf("parental control: cannot persist runtime state, retrying every flush: %v", err)
		}
		a.parentalRuntimeFailing = true
		return false
	}
	if a.parentalRuntimeFailing {
		log.Printf("parental control: runtime state persisted again")
	}
	a.parentalRuntimeFailing = false
	return true
}

func (a *API) parentalSettings() store.ParentalControlSettings {
	if a == nil || a.Store == nil {
		return store.ParentalControlSettings{}
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return store.ParentalControlSettings{}
	}
	budgetDayStart.Store(int32(settings.ParentalControl.DayStartHour))
	return settings.ParentalControl
}

func parentalNextTransition(settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, now time.Time, currentLocked bool) time.Time {
	var candidates []time.Time
	for _, raw := range []string{runtime.QuietUntil, runtime.AllowUntil, runtime.SleepTimerEndsAt, runtime.SleepReleaseAt} {
		if value, ok := parentalTimeAfter(raw, now); ok {
			candidates = append(candidates, value)
		}
	}
	cursor := now.Truncate(time.Minute).Add(time.Minute)
	end := now.Add(8 * 24 * time.Hour)
	for !cursor.After(end) {
		reason, _ := parentalBaseLockReason(settings, runtime, cursor)
		if (reason != "") != currentLocked {
			candidates = append(candidates, cursor)
			break
		}
		cursor = cursor.Add(time.Minute)
	}
	if len(candidates) == 0 {
		return time.Time{}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Before(candidates[j]) })
	return candidates[0]
}

func parentalPolicyStatus(settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, now time.Time) ParentalControlStatus {
	status := ParentalControlStatus{
		Enabled:                  settings.Enabled,
		ScheduleEnabled:          settings.ScheduleEnabled,
		AllowedStart:             settings.AllowedStart,
		AllowedEnd:               settings.AllowedEnd,
		BlockedProviders:         append([]string(nil), settings.BlockedProviders...),
		BlockOutputSelection:     settings.BlockOutputSelection,
		BlockChildOfflineChanges: settings.BlockChildOfflineChanges,
		DailyLimitsEnabled:       settings.DailyLimitsEnabled,
		FadeOutSeconds:           settings.FadeOutSeconds,
	}
	day := parentalDayKey(now)
	status.GameLimitsEnabled = settings.GameLimitsEnabled
	status.GameLimitMinutes = settings.GameLimitsMinutes[parentalWeekdayKey(now)]
	status.GameExtensionMinutes = runtime.GameExtensionMinutes[day]
	status.GameSecondsToday = runtime.GameSeconds[day]
	if settings.Enabled && status.GameLimitsEnabled && status.GameLimitMinutes > 0 {
		status.GameRemainingSeconds = max(0, int64(status.GameLimitMinutes+status.GameExtensionMinutes)*60-status.GameSecondsToday)
	}
	status.DailyLimitMinutes = settings.DailyLimitsMinutes[parentalWeekdayKey(now)]
	status.DailyExtensionMinutes = runtime.DailyExtensionMinutes[day]
	status.ListeningSecondsToday = runtime.ListeningSeconds[day]
	if status.DailyLimitMinutes > 0 {
		total := int64((status.DailyLimitMinutes + status.DailyExtensionMinutes) * 60)
		status.RemainingSecondsToday = max(0, total-status.ListeningSecondsToday)
	}
	if runtime.QuietNow {
		if runtime.QuietUntil == "" {
			status.QuietNow = true
		} else if _, ok := parentalTimeAfter(runtime.QuietUntil, now); ok {
			status.QuietNow = true
			status.QuietUntil = runtime.QuietUntil
		}
	}
	if _, ok := parentalTimeAfter(runtime.AllowUntil, now); ok {
		status.AllowUntil = runtime.AllowUntil
	}
	if release, ok := parentalTimeAfter(runtime.SleepReleaseAt, now); ok && runtime.SleepTimerEndsAt != "" {
		status.SleepReleaseAt = release.Format(time.RFC3339)
	}
	if sleepAt, err := time.Parse(time.RFC3339, runtime.SleepTimerEndsAt); err == nil {
		if sleepAt.After(now) {
			status.SleepTimerEndsAt = runtime.SleepTimerEndsAt
			status.SleepTimerRemaining = int64(math.Ceil(sleepAt.Sub(now).Seconds()))
			if status.SleepTimerAction = runtime.SleepTimerAction; status.SleepTimerAction == "" {
				status.SleepTimerAction = sleepActionStop
			}
		} else if parentalSleepLocked(runtime, now) {
			status.SleepTimerEndsAt = runtime.SleepTimerEndsAt
		}
	}
	applyProfileStatus(&status, settings, runtime, now)
	status.Photos = photoPolicy(settings, runtime, now)
	status.FavoriteScope = favoriteScope(runtime.ActiveProfile)
	if settings.Enabled {
		status.TileRemainingSeconds = effectiveTileRemaining(runtime, now)
		for id, left := range status.TileRemainingSeconds {
			if left == 0 {
				status.LockedTileIDs = append(status.LockedTileIDs, id)
			}
		}
		sort.Strings(status.LockedTileIDs)
	}

	status.InQuietWindow = settings.Enabled && effectiveParentalQuietWindow(settings, runtime, now) != ""
	status.Reason, status.ActiveQuietWindow = parentalBaseLockReason(settings, runtime, now)
	status.Locked = status.Reason != ""
	if settings.Enabled {
		if next := parentalNextTransition(settings, runtime, now, status.Locked); !next.IsZero() {
			status.NextChange = next.Format(time.RFC3339)
		}
	}
	return status
}

func (a *API) parentalStatusAt(now time.Time) ParentalControlStatus {
	status := a.touchSleepStatus(parentalPolicyStatus(a.parentalSettings(), a.parentalRuntimeSnapshot(), now), now)
	if status.Locked {
		status.Finishing = a.limitEnd.current()
	}
	return status
}

func (a *API) parentalParentStatusAt(now time.Time) ParentalParentStatus {
	settings := a.parentalSettings()
	runtime := a.parentalRuntimeSnapshot()
	status := parentalPolicyStatus(settings, runtime, now)
	profile, profileActive := runtime.CurrentProfile()
	history := make([]ParentalHistoryDay, 0, 7)
	for offset := 6; offset >= 0; offset-- {
		dayTime := now.AddDate(0, 0, -offset)
		day := parentalDayKey(dayTime)
		if profileActive {
			history = append(history, ParentalHistoryDay{Date: day, ListeningSeconds: profile.ListeningSeconds[day], LimitMinutes: profile.ListeningLimits[parentalWeekdayKey(dayTime)], ExtensionMinutes: profile.ListeningExtensions[day], GameSeconds: profile.GameSeconds[day], GameLimitMinutes: profile.GameLimits[parentalWeekdayKey(dayTime)], GameExtensionMinutes: profile.GameExtensions[day]})
			continue
		}
		history = append(history, ParentalHistoryDay{
			Date:                 day,
			ListeningSeconds:     runtime.ListeningSeconds[day],
			LimitMinutes:         settings.DailyLimitsMinutes[parentalWeekdayKey(dayTime)],
			ExtensionMinutes:     runtime.DailyExtensionMinutes[day],
			GameSeconds:          runtime.GameSeconds[day],
			GameLimitMinutes:     settings.GameLimitsMinutes[parentalWeekdayKey(dayTime)],
			GameExtensionMinutes: runtime.GameExtensionMinutes[day],
		})
	}
	return ParentalParentStatus{
		ParentalControlStatus: status,
		ProfileName:           profile.Name,
		SleepRelease:          settings.SleepRelease,
		QuietWindows:          append([]store.ParentalQuietWindow(nil), settings.QuietWindows...),
		DailyLimits:           settings.DailyLimitsMinutes,
		History:               history,
	}
}

func parentalProviderBlocked(settings store.ParentalControlSettings, provider string) bool {
	if !settings.Enabled {
		return false
	}
	provider = strings.TrimSpace(provider)
	for _, blocked := range settings.BlockedProviders {
		// USB media count as local media: whoever blocks those blocks both.
		if blocked == provider || blocked == "local-library" && (provider == usbProvider || provider == "usb") {
			return true
		}
	}
	return false
}

// parentalFilterItems drops items whose own provider is blocked. Rows such as
// Resume can mix several providers, so row-level blocking is not enough. It
// filters in place and is shared by Home() and the collection endpoint.
func parentalFilterItems(settings store.ParentalControlSettings, items []HomeItem) []HomeItem {
	if !settings.Enabled || len(settings.BlockedProviders) == 0 || len(items) == 0 {
		return items
	}
	filtered := items[:0]
	for _, item := range items {
		if !parentalProviderBlocked(settings, item.Provider) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func (a *API) parentalOfflineChangesBlocked() bool {
	settings := a.parentalSettings()
	return settings.Enabled && settings.BlockChildOfflineChanges
}

func (a *API) parentalPlaybackAllowed(provider string) error {
	settings := a.parentalSettings()
	if !settings.Enabled {
		return nil
	}
	if provider == "games" {
		return a.parentalGameAllowed("")
	}
	if a.parentalStatusAt(time.Now()).Locked {
		return errParentalPlaybackLocked
	}
	if provider != "" && parentalProviderBlocked(settings, provider) {
		return fmt.Errorf("parental control: provider %s is blocked", provider)
	}
	return nil
}

func parentalProviderForTarget(target PlaybackTarget) string {
	if target.Resume != nil {
		switch target.Resume.Provider {
		case "local", "nas", "usb":
			return "local-library"
		default:
			return target.Resume.Provider
		}
	}
	if target.Provider != "" {
		switch target.Provider {
		case "local", "nas", "usb", "local-library", "nas-library", usbProvider:
			return "local-library"
		case "collection":
			return ""
		default:
			return target.Provider
		}
	}
	switch {
	case strings.HasPrefix(target.Type, "spotify-"):
		return "spotify"
	case strings.HasPrefix(target.Type, "ard-sounds-"):
		return "ard-sounds"
	case strings.HasPrefix(target.Type, "podcast-"):
		return "podcast"
	case strings.HasPrefix(target.Type, "audible-"):
		return "audible"
	case target.Type == audiobookshelfTargetType:
		return absProvider
	case target.Type == "radio-station" || target.Type == radioCatalogType:
		return "radio"
	case target.Type == "local-folder" || target.Type == "local-track" || target.Type == "local-playlist":
		return "local-library"
	default:
		return ""
	}
}

func parentalProviderForCommand(cmd core.Command) string {
	switch cmd.Action {
	case "folder", "single", "play", "resume", "optical":
		return "local-library"
	case "radio":
		return "radio"
	case "podcast":
		return "podcast"
	case "ard-sounds":
		return "ard-sounds"
	case "audible":
		return "audible"
	case "jellyfin":
		return "jellyfin"
	case absProvider:
		return absProvider
	case "tidal":
		return "tidal"
	default:
		return ""
	}
}

func (a *API) parentalCommandAllowed(cmd core.Command) error {
	settings := a.parentalSettings()
	if !settings.Enabled {
		return nil
	}
	if provider := parentalProviderForCommand(cmd); provider != "" && parentalProviderBlocked(settings, provider) {
		return fmt.Errorf("parental control: provider %s is blocked", provider)
	}
	switch cmd.Action {
	case "folder", "single", "resume":
		if cmd.FolderID != "" {
			if err := a.checkTargetTiles(PlaybackTarget{Type: "local-folder", ID: cmd.FolderID}); err != nil {
				return err
			}
		} else if err := a.checkCurrentTiles(); err != nil {
			return err
		}
	case "radio":
		if err := a.checkTileKeys(a.mediaTileKeys("radio", "", cmd.TrackID), time.Now()); err != nil {
			return err
		}
	case "play", "next", "previous", "select_track", "shuffle", "repeat":
		// A new order would put titles that already played behind the last one.
		if err := a.checkCurrentTiles(); err != nil {
			return err
		}
	case "toggle":
		if !a.parentalPlaybackActive() {
			if err := a.checkCurrentTiles(); err != nil {
				return err
			}
		}
	}

	if !a.parentalStatusAt(time.Now()).Locked {
		return nil
	}
	// Only what cannot start anything stays possible: an action added later is
	// refused until it is listed here.
	switch cmd.Action {
	case "pause", "stop", "volume", "volume_delta", "seek", "fast", "optical_stop", "optical_seek":
		return nil
	case "toggle", "optical_toggle":
		if cmd.Action == "toggle" && a.spotifyActive() {
			if a.Spotify.Status().Playing() {
				return nil
			}
		} else if a.Player != nil && a.Player.Status().State == "playing" {
			return nil
		}
	}
	return errParentalPlaybackLocked
}

func parentalProviderForPath(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/spotify/"):
		return "spotify"
	case strings.HasPrefix(path, "/api/audible/"):
		return "audible"
	case strings.HasPrefix(path, "/api/podcast/"), strings.HasPrefix(path, "/api/apple-podcasts/"):
		return "podcast"
	case strings.HasPrefix(path, "/api/ard-sounds/"):
		return "ard-sounds"
	case strings.HasPrefix(path, "/api/radio/"):
		return "radio"
	case strings.HasPrefix(path, "/api/external/music-assistant/"):
		return "music-assistant"
	case strings.HasPrefix(path, "/api/external/jellyfin/"):
		return "jellyfin"
	case strings.HasPrefix(path, "/api/audiobookshelf/"):
		return absProvider
	case path == "/api/piano/prepare", path == "/api/piano/note":
		return "piano"
	case path == "/api/games/prepare", path == "/api/games/note":
		return "games"
	case strings.HasPrefix(path, "/api/coloring-book/"):
		return "coloring-book"
	case strings.HasPrefix(path, "/api/gallery/"):
		return "gallery"
	default:
		return ""
	}
}

func parentalPathStartsPlayback(path string) bool {
	// /api/spotify/command checks the lock itself: pause stays possible.
	if path == "/api/audible/play" || path == "/api/podcast/play" || path == "/api/ard-sounds/play" || path == "/api/piano/note" || path == "/api/games/note" {
		return true
	}
	return strings.HasPrefix(path, "/api/external/") && strings.HasSuffix(path, "/play")
}

func parentalPathChangesOffline(path string) bool {
	return path == "/api/podcast/offline/download" ||
		path == "/api/podcast/offline/delete" ||
		path == "/api/ard-sounds/offline/download" ||
		path == "/api/ard-sounds/offline/delete"
}

func (a *API) parentalRequestAllowed(w http.ResponseWriter, r *http.Request) bool {
	if a == nil || strings.HasPrefix(r.URL.Path, "/api/admin/") {
		return true
	}
	settings := a.parentalSettings()
	if !settings.Enabled {
		return true
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/gallery/") && !a.adminAuthenticated(r) && !photoPolicy(settings, a.parentalRuntimeSnapshot(), time.Now()).Allowed {
		problem(w, http.StatusForbidden, errors.New("parental control: gallery locked"))
		return false
	}
	if settings.BlockOutputSelection && r.Method == http.MethodPost && r.URL.Path == "/api/output-targets/select" {
		problem(w, http.StatusForbidden, errors.New("parental control: output selection is blocked"))
		return false
	}
	if settings.BlockChildOfflineChanges && r.Method == http.MethodPost && parentalPathChangesOffline(r.URL.Path) {
		problem(w, http.StatusForbidden, errors.New("parental control: offline changes are blocked"))
		return false
	}
	if r.Method == http.MethodPost {
		if provider := parentalProviderForPath(r.URL.Path); provider != "" && parentalProviderBlocked(settings, provider) {
			problem(w, http.StatusForbidden, fmt.Errorf("parental control: provider %s is blocked", provider))
			return false
		}
		if parentalPathStartsPlayback(r.URL.Path) && parentalProviderForPath(r.URL.Path) == "games" && settings.GameLimitsEnabled {
			if err := a.parentalGameAllowed(""); err != nil {
				problem(w, http.StatusForbidden, err)
				return false
			}
		} else if parentalPathStartsPlayback(r.URL.Path) && a.parentalStatusAt(time.Now()).Locked {
			problem(w, http.StatusForbidden, errParentalPlaybackLocked)
			return false
		}
	}
	return true
}

func (a *API) currentLocalProvider() string {
	if a == nil || a.Player == nil {
		return "local-library"
	}
	status := a.Player.Status()
	if status.Index < 0 || status.Index >= len(status.Queue) {
		return "local-library"
	}
	switch provider := strings.TrimSpace(status.Queue[status.Index].Provider); provider {
	case "", "local":
		return "local-library"
	case "radio", "podcast", "audible", "ard-sounds", "jellyfin", absProvider:
		return provider
	default:
		return "local-library"
	}
}

func (a *API) parentalPlaybackActive() bool {
	if a == nil {
		return false
	}
	if a.Spotify != nil && a.Spotify.Status().Playing() {
		return true
	}
	if a.Player != nil && a.Player.Status().State == "playing" {
		return true
	}
	if a.phoneStream().Playing() {
		return true
	}
	state, _, active := a.sendspinPlaybackSnapshot()
	return active && (state == "playing" || state == "buffering")
}

func (a *API) enforceParentalControl(ctx context.Context) {
	settings := a.parentalSettings()
	if !settings.Enabled {
		a.stopFinishing(&a.limitEnd)
		return
	}
	now := time.Now()
	status := a.parentalStatusAt(now)
	locked := status.Locked
	if locked {
		mode, maximum := limitEndNow(settings, a.parentalRuntimeSnapshot(), status.Reason, now)
		locked = !a.mayFinish(ctx, &a.limitEnd, mode, maximum, now)
	} else {
		a.stopFinishing(&a.limitEnd)
	}
	if a.Spotify != nil && a.Spotify.Status().Playing() && (locked || parentalProviderBlocked(settings, "spotify")) {
		pauseCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = a.Spotify.Client().Pause(pauseCtx)
		cancel()
	}
	if a.Player != nil && a.Player.Status().State == "playing" {
		provider := a.currentLocalProvider()
		if locked || parentalProviderBlocked(settings, provider) {
			_ = a.Player.Execute(core.Command{Action: "pause"})
		}
	}
	if a.phoneStream().Playing() && (locked || parentalProviderBlocked(settings, phoneProvider)) {
		a.phoneStream().Yield()
	}
	if state, _, active := a.sendspinPlaybackSnapshot(); active && (state == "playing" || state == "buffering") && (locked || parentalProviderBlocked(settings, "music-assistant")) {
		pauseCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_ = a.controlLocalMusicAssistant(pauseCtx, "pause")
		cancel()
	}
}

func (a *API) parentalSetFadeVolume(ctx context.Context, volume int) {
	volume = a.clampBoxVolume(volume)
	if a.Player != nil {
		_ = a.Player.Execute(core.Command{Action: "volume", Value: float64(volume)})
	}
	if a.Spotify != nil && a.Spotify.Status().Playing() {
		volumeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = a.Spotify.Client().SetVolume(volumeCtx, volume)
		cancel()
	}
}

// nextLockReason names the rule behind parentalSecondsUntilLock.
func (a *API) nextLockReason(status ParentalControlStatus, settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, now time.Time, remaining int64) string {
	if status.DailyLimitsEnabled && status.DailyLimitMinutes > 0 && remaining == status.RemainingSecondsToday {
		return "daily_limit"
	}
	reason, _ := parentalBaseLockReason(settings, runtime, now.Add(time.Duration(remaining+1)*time.Second))
	return reason
}

func parentalSecondsUntilLock(status ParentalControlStatus, settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, now time.Time) int64 {
	if status.Locked {
		return 0
	}
	var candidates []int64
	if status.DailyLimitsEnabled && status.DailyLimitMinutes > 0 {
		candidates = append(candidates, status.RemainingSecondsToday)
	}
	if status.NextChange != "" {
		if next, err := time.Parse(time.RFC3339, status.NextChange); err == nil && next.After(now) {
			if reason, _ := parentalBaseLockReason(settings, runtime, next.Add(time.Second)); reason != "" {
				candidates = append(candidates, int64(math.Ceil(next.Sub(now).Seconds())))
			}
		}
	}
	if len(candidates) == 0 {
		return -1
	}
	result := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate < result {
			result = candidate
		}
	}
	return max(0, result)
}

func (a *API) normalizeParentalRuntimeNow(now time.Time) bool {
	changed := false
	a.mutateParentalRuntime(false, func(runtime *store.ParentalRuntimeState) {
		changed = a.alignSleepTimer(runtime)
		if runtime.QuietNow && runtime.QuietUntil != "" {
			if until, err := time.Parse(time.RFC3339, runtime.QuietUntil); err == nil && !until.After(now) {
				runtime.QuietNow = false
				runtime.QuietUntil = ""
				changed = true
			}
		}
		if runtime.AllowUntil != "" {
			if until, err := time.Parse(time.RFC3339, runtime.AllowUntil); err == nil && !until.After(now) {
				runtime.AllowUntil = ""
				changed = true
			}
		}
		if runtime.SleepTimerEndsAt != "" {
			if ends, err := time.Parse(time.RFC3339, runtime.SleepTimerEndsAt); err == nil && !ends.After(now) {
				release, err := time.Parse(time.RFC3339, runtime.SleepReleaseAt)
				if err != nil || !release.After(ends) {
					runtime.SleepTimerEndsAt = ""
					runtime.SleepReleaseAt = ""
					runtime.QuietNow = true
					runtime.QuietUntil = ""
					changed = true
				} else if !release.After(now) {
					// Never lift an independent quiet lock.
					runtime.SleepTimerEndsAt = ""
					runtime.SleepReleaseAt = ""
					changed = true
				}
			}
		}
		keepFrom := parentalDayKey(now.AddDate(0, 0, -8))
		trimmed := store.TrimParentalRuntime(*runtime, keepFrom)
		if len(trimmed.ListeningSeconds) != len(runtime.ListeningSeconds) || len(trimmed.DailyExtensionMinutes) != len(runtime.DailyExtensionMinutes) || len(trimmed.GameSeconds) != len(runtime.GameSeconds) || len(trimmed.GameExtensionMinutes) != len(runtime.GameExtensionMinutes) {
			*runtime = trimmed
			changed = true
		}
	})
	if changed {
		a.flushParentalRuntime()
	}
	return changed
}

// StartParentalControlMonitor owns the listening counter and makes every
// wall-clock rule authoritative even when no UI is currently polling the box.
func (a *API) StartParentalControlMonitor(ctx context.Context) {
	if a == nil || a.Store == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		lastTick := time.Now()
		lastPersist := lastTick
		var lastBinCheck time.Time
		fadeActive := false
		fadeOriginalVolume := 0

		tick := func(now time.Time) {
			settings := a.parentalSettings()
			if action, gen := a.takeSleepTimerAction(now); action != "" {
				// Runs after this step has paused playback and put the
				// volume back.
				defer func() { go a.runSleepTimerAction(action, gen) }()
			}
			a.normalizeParentalRuntimeNow(now)
			elapsed := now.Sub(lastTick)
			lastTick = now
			if elapsed < 0 || elapsed > 10*time.Second {
				elapsed = 2 * time.Second
			}
			if settings.Enabled {
				audio := a.parentalPlaybackActive()
				seconds := int64(math.Max(1, math.Round(elapsed.Seconds())))
				a.recordCombinedListening(now, seconds, audio)
				if audio {
					a.recordSmartListening(now, seconds)
					a.accountAndEnforceTiles(ctx, now, seconds)
				}
			}
			if now.Sub(lastPersist) >= 30*time.Second {
				a.flushParentalRuntime()
				a.flushSmartListening(now)
				lastPersist = now
			}
			if now.Sub(lastBinCheck).Abs() >= time.Hour {
				a.purgeChildBin(now)
				lastBinCheck = now
			}

			runtime := a.parentalRuntimeSnapshot()
			status := parentalPolicyStatus(settings, runtime, now)
			active := a.parentalPlaybackActive()

			if status.Locked {
				a.enforceParentalControl(ctx)
				if fadeActive {
					a.parentalSetFadeVolume(ctx, fadeOriginalVolume)
					fadeActive = false
				}
				return
			}
			a.stopFinishing(&a.limitEnd)
			if active {
				id, _ := a.playbackIdentity()
				a.limitEnd.sawPlaying(id, now)
			}
			if !active {
				if fadeActive {
					a.parentalSetFadeVolume(ctx, fadeOriginalVolume)
					fadeActive = false
				}
				return
			}
			remaining := parentalSecondsUntilLock(status, settings, runtime, now)
			fadeSeconds := int64(settings.FadeOutSeconds)
			if status.SleepTimerRemaining > 0 && remaining == status.SleepTimerRemaining {
				fadeSeconds = a.sleepTimerFade()
			} else if mode, _ := limitEndRule(settings, a.nextLockReason(status, settings, runtime, now, remaining)); mode != "" && !a.nowPlaying().Live {
				fadeSeconds = 0 // the title goes on at its volume
			}
			if fadeSeconds <= 0 || remaining < 0 || remaining > fadeSeconds {
				if fadeActive {
					a.parentalSetFadeVolume(ctx, fadeOriginalVolume)
					fadeActive = false
				}
				return
			}
			if !fadeActive {
				if a.Player != nil {
					fadeOriginalVolume = a.Player.Status().Volume
				} else if a.Spotify != nil {
					fadeOriginalVolume = a.Spotify.Status().Volume
				}
				fadeActive = true
			}
			target := int(math.Round(float64(fadeOriginalVolume) * float64(remaining) / float64(max(int64(1), fadeSeconds))))
			a.parentalSetFadeVolume(ctx, target)
		}

		a.enforceParentalControl(ctx)
		for {
			select {
			case <-ctx.Done():
				a.flushParentalRuntime()
				a.flushSmartListening(time.Now())
				return
			case now := <-ticker.C:
				tick(now)
			}
		}
	}()
}

func (a *API) parentActionAuthorized(r *http.Request) bool {
	if a == nil || r == nil {
		return false
	}
	return a.appBearerHasScope(r, "parent") || a.adminSession(r)
}

func (a *API) adminSession(r *http.Request) bool {
	_, protected, err := a.adminPasswordHash()
	return err == nil && protected && a.adminAuthenticated(r)
}

func (a *API) registerParentalControlRoutes(mux *http.ServeMux) {
	a.registerTouchSleepRoutes(mux)
	a.registerParentalGameActivityRoutes(mux)
	a.registerParentProfileRoutes(mux)
	a.registerPhotoBudgetRoutes(mux)
	a.registerTileRoutes(mux)
	mux.HandleFunc("GET /api/parental-control", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.parentalStatusAt(time.Now()))
	})
	mux.HandleFunc("GET /api/parental-control/parent", func(w http.ResponseWriter, r *http.Request) {
		if !a.parentActionAuthorized(r) {
			problem(w, http.StatusForbidden, errors.New("parent scope required"))
			return
		}
		jsonResponse(w, http.StatusOK, a.parentalParentStatusAt(time.Now()))
	})
	mux.HandleFunc("POST /api/parental-control/action", func(w http.ResponseWriter, r *http.Request) {
		if !a.parentActionAuthorized(r) {
			problem(w, http.StatusForbidden, errors.New("parent scope required"))
			return
		}
		a.smartHomeParentAction(w, r)
	})
}

func (a *API) smartHomeParentAction(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Parent controls unavailable")
		return
	}
	var request struct {
		Action       string                      `json:"action"`
		Minutes      int                         `json:"minutes,omitempty"`
		SleepRelease *store.SleepReleaseSettings `json:"sleep_release,omitempty"`
		SleepAction  string                      `json:"sleep_action,omitempty"` // empty: stop
	}
	if err := decode(w, r, &request); err != nil {
		problem(w, http.StatusBadRequest, err)
		return
	}
	now := time.Now()
	day := parentalDayKey(now)
	switch request.Action {
	case "quiet_now":
		if request.Minutes < 0 || request.Minutes > 24*60 {
			problem(w, http.StatusBadRequest, errors.New("minutes must be 0..1440"))
			return
		}
		a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
			runtime.QuietNow = true
			runtime.AllowUntil = ""
			runtime.SleepTimerEndsAt = ""
			runtime.SleepReleaseAt = ""
			if request.Minutes > 0 {
				runtime.QuietUntil = now.Add(time.Duration(request.Minutes) * time.Minute).Format(time.RFC3339)
			} else {
				runtime.QuietUntil = ""
			}
		})
		a.enforceParentalControl(r.Context())
	case "resume_now":
		a.timerPowerMu.Lock()
		accepted := a.timerPoweroffAcceptedLocked()
		if !accepted {
			a.withdrawSleepPoweroffLocked()
			a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
				runtime.QuietNow = false
				runtime.QuietUntil = ""
				runtime.SleepTimerEndsAt = ""
				runtime.SleepReleaseAt = ""
			})
		}
		a.timerPowerMu.Unlock()
		if accepted {
			problem(w, http.StatusConflict, errTimerPoweroffTooLate)
			return
		}
	case "extend_today":
		if request.Minutes < 1 || request.Minutes > 240 {
			problem(w, http.StatusBadRequest, errors.New("minutes must be 1..240"))
			return
		}
		a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
			if !profileChangeBudget(runtime, day, request.Minutes, false, false) {
				runtime.DailyExtensionMinutes[day] += request.Minutes
			}
		})
	case "extend_games_today", "reset_games_today":
		if err := a.applyParentalAppTimeAction(request.Action, request.Minutes, now); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
	case "allow_override":
		if request.Minutes < 1 || request.Minutes > 24*60 {
			problem(w, http.StatusBadRequest, errors.New("minutes must be 1..1440"))
			return
		}
		a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
			runtime.AllowUntil = now.Add(time.Duration(request.Minutes) * time.Minute).Format(time.RFC3339)
		})
	case "cancel_override":
		a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
			runtime.AllowUntil = ""
		})
	case "sleep_timer", "cancel_sleep_timer":
		// Apps, MQTT and chat bots may only stop playback with the timer, as
		// before. Standby and power-off need the display or an admin session.
		if request.SleepAction != "" && request.SleepAction != sleepActionStop && !a.adminSession(r) {
			problem(w, http.StatusForbidden, errors.New("this sleep timer action needs an administrator"))
			return
		}
		if err := a.changeParentalSleepTimer(request.Action, request.Minutes, request.SleepRelease, request.SleepAction, now, false); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, errTimerPoweroffTooLate) {
				status = http.StatusConflict
			}
			problem(w, status, err)
			return
		}
	case "reset_today":
		a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
			if !profileChangeBudget(runtime, day, 0, false, true) {
				delete(runtime.ListeningSeconds, day)
				delete(runtime.DailyExtensionMinutes, day)
			}
		})
	default:
		problem(w, http.StatusBadRequest, fmt.Errorf("unsupported parental action %q", request.Action))
		return
	}
	jsonResponse(w, http.StatusOK, a.parentalParentStatusAt(time.Now()))
}

// Account audio and shared photo activity as a union, never double-charge
// simultaneous listening and viewing. A missing viewer heartbeat expires.
func (a *API) recordCombinedListening(now time.Time, seconds int64, audio bool) {
	if seconds <= 0 || seconds > 10 {
		return
	}
	a.photoActivityMu.Lock()
	defer a.photoActivityMu.Unlock()
	photo := a.photoActivityActive && !a.photoActivityAt.IsZero() && !now.Before(a.photoActivityAt) && now.Sub(a.photoActivityAt) <= 5*time.Second
	if !photo && !audio {
		return
	}
	a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) {
		day := parentalDayKey(now)
		if audio || photo && r.Photos.Shared && !r.Photos.Independent {
			r.ListeningSeconds[day] += seconds
		}
		if p, ok := r.CurrentProfile(); ok && (audio || photo && p.Photos.Shared && !p.Photos.Independent) {
			p.ListeningSeconds[day] += seconds
			r.Profiles[r.ActiveProfile] = p
		}
	})
}

func effectiveParentalQuietWindow(settings store.ParentalControlSettings, r store.ParentalRuntimeState, now time.Time) string {
	if name := parentalQuietWindowAt(settings, now); name != "" {
		return name
	}
	if p, ok := r.CurrentProfile(); ok {
		return parentalQuietWindowAt(store.ParentalControlSettings{QuietWindows: p.QuietWindows}, now)
	}
	return ""
}
