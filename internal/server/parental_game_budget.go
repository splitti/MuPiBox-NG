package server

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

var errParentalGameTimeUsed = errors.New("parental control: game daily limit reached")

// Independent daily game budget. The existing listening-limit behavior stays
// unchanged until a parent explicitly enables game_limits_enabled.
func parentalGameExempt(settings store.ParentalControlSettings, id string) bool {
	if id == "" {
		return false
	}
	for _, allowedID := range settings.GameUnrestrictedApps {
		if id == allowedID {
			return true
		}
	}
	return false
}

// Keep old parent-selected provider locks effective for migrated app IDs.
func parentalLegacyAppProviderBlocked(settings store.ParentalControlSettings, id string) bool {
	if !settings.Enabled {
		return false
	}
	switch id {
	case "community.mupi-klavier":
		return parentalProviderBlocked(settings, "piano")
	case "official.mupi-malbuch":
		return parentalProviderBlocked(settings, "coloring-book")
	}
	return false
}

func parentalGameReason(settings store.ParentalControlSettings, runtime store.ParentalRuntimeState, id string, now time.Time) string {
	if !settings.Enabled {
		return ""
	}
	// All global parental restrictions still apply to exempt learning games.
	// Only the listening quota is decoupled when the game budget is enabled.
	globalSettings := settings
	if settings.GameLimitsEnabled {
		globalSettings.DailyLimitsEnabled = false
	}
	if reason, _ := parentalGlobalLockReason(globalSettings, runtime, now); reason != "" {
		return reason
	}
	if !profileGameConfigured(runtime) {
		if _, override := parentalTimeAfter(runtime.AllowUntil, now); !override {
			limit, used, ext := profileListeningLimit(runtime, now)
			if limit > 0 && used >= int64(limit+ext)*60 {
				return "daily_limit"
			}
		}
	}

	if runtime.ActiveProfile != "" {
		if _, ok := runtime.CurrentProfile(); !ok {
			return "game_daily_limit"
		}
	}
	if parentalProviderBlocked(settings, "games") || parentalLegacyAppProviderBlocked(settings, id) {
		return "games_blocked"
	}
	if parentalGameExempt(settings, id) || id == "" {
		return ""
	}
	limitMinutes := settings.GameLimitsMinutes[parentalWeekdayKey(now)]
	if settings.GameLimitsEnabled && limitMinutes > 0 && runtime.GameSeconds[parentalDayKey(now)] >= int64(limitMinutes+runtime.GameExtensionMinutes[parentalDayKey(now)])*60 {
		return "game_daily_limit"
	}
	limit, used, ext := profileGameLimit(runtime, now)
	if limit > 0 && used >= int64(limit+ext)*60 {
		return "game_daily_limit"
	}
	return ""
}

func (a *API) parentalGameAllowed(id string) error {
	reason := parentalGameReason(a.parentalSettings(), a.parentalRuntimeSnapshot(), id, time.Now())
	switch reason {
	case "":
		return nil
	case "game_daily_limit":
		return errParentalGameTimeUsed
	case "games_blocked":
		return errors.New("parental control: games are blocked")
	default:
		return fmt.Errorf("%w: %s", errParentalPlaybackLocked, reason)
	}
}

// Game activity is reported only by the trusted native Qt host (never the
// sandboxed app). The server measures elapsed time from its OWN clock.
// The single box-wide active ID prevents double-charging concurrent scenes.
func (a *API) recordGameActivity(id string, now time.Time) {
	a.gameActivityMu.Lock()
	defer a.gameActivityMu.Unlock()
	previousID, last := a.gameActivityID, a.gameActivityAt
	settings := a.parentalSettings()
	changed := false
	if previousID != "" && !last.IsZero() {
		elapsed := now.Sub(last)
		// The host reports every 2 seconds. Lost/paused clients are not charged
		// during an arbitrary downtime, even if their old session survived.
		if elapsed > 0 && elapsed <= 5*time.Second &&
			settings.Enabled && (settings.GameLimitsEnabled || a.parentalHasActiveProfile()) && !parentalGameExempt(settings, previousID) {
			total := elapsed + a.gameActivityFraction
			seconds := int64(total / time.Second)
			if seconds > 0 {
				// Count whole server-measured seconds, split at local midnight.
				from := now.Add(-time.Duration(seconds) * time.Second)
				a.mutateParentalRuntime(false, func(runtime *store.ParentalRuntimeState) {
					for from.Before(now) {
						midnight := time.Date(from.Year(), from.Month(), from.Day()+1, 0, 0, 0, 0, from.Location())
						until := now
						if midnight.Before(until) {
							until = midnight
						}
						period := int64(until.Sub(from) / time.Second)
						if period > 0 {
							runtime.GameSeconds[parentalDayKey(from)] += period
							profileAddSeconds(runtime, parentalDayKey(from), period, true)
							changed = true
							from = from.Add(time.Duration(period) * time.Second)
						} else {
							// Sub-second portion at local midnight: do not loop forever.
							from = until
						}
					}
				})
			}
			a.gameActivityFraction = total % time.Second
		} else {
			a.gameActivityFraction = 0
		}
	}
	if id != previousID {
		a.gameActivityFraction = 0
	}
	a.gameActivityID, a.gameActivityAt = id, now
	if changed {
		a.gameActivityDirty = true
	}
	// The last poll may have accrued <1 second; remember earlier unflushed
	// ticks so closing the app still persists its complete session.
	if previousID != "" && id != previousID && a.gameActivityDirty {
		a.flushParentalRuntime()
		a.gameActivityDirty = false
	}
}

// communityAppRunning says whether the app is on the box's screen now. The
// local UI reports the shown app every two seconds.
func (a *API) communityAppRunning(id string, now time.Time) bool {
	a.gameActivityMu.Lock()
	defer a.gameActivityMu.Unlock()
	return id != "" && a.gameActivityID == id && now.Sub(a.gameActivityAt) <= 6*time.Second
}

func (a *API) gameActivityStatus(id string, now time.Time) map[string]any {
	settings := a.parentalSettings()
	runtime := a.parentalRuntimeSnapshot()
	reason := parentalGameReason(settings, runtime, id, now)
	limit := settings.GameLimitsMinutes[parentalWeekdayKey(now)]
	extension := runtime.GameExtensionMinutes[parentalDayKey(now)]
	used := runtime.GameSeconds[parentalDayKey(now)]
	remaining := int64(0)
	if limit > 0 {
		remaining = max(0, int64(limit+extension)*60-used)
	}
	effective := ParentalControlStatus{GameLimitsEnabled: settings.GameLimitsEnabled, GameLimitMinutes: limit, GameExtensionMinutes: extension, GameSecondsToday: used, GameRemainingSeconds: remaining}
	applyProfileStatus(&effective, settings, runtime, now)
	limit, extension, used, remaining = effective.GameLimitMinutes, effective.GameExtensionMinutes, effective.GameSecondsToday, effective.GameRemainingSeconds
	return map[string]any{
		"allowed": reason == "", "reason": reason,
		"enabled":            settings.Enabled && effective.GameLimitsEnabled,
		"exempt":             parentalGameExempt(settings, id),
		"limited":            settings.Enabled && effective.GameLimitsEnabled && limit > 0 && !parentalGameExempt(settings, id),
		"remaining_seconds":  remaining,
		"used_seconds_today": used,
		"limit_minutes":      limit, "extension_minutes": extension,
	}
}

func (a *API) registerParentalGameActivityRoutes(mux *http.ServeMux) {
	// Origin is empty for trusted QML XMLHttpRequest; opaque-origin plugin
	// iframes have Origin:null and cannot send this application/json request.
	mux.HandleFunc("POST /api/parental-control/game-activity", func(w http.ResponseWriter, r *http.Request) {
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !touchRequestIsLocal(r) || r.Header.Get("Origin") != "" ||
			r.Header.Get("Sec-Fetch-Site") != "" || err != nil || mediaType != "application/json" {
			problem(w, 403, errors.New("trusted local Qt UI required"))
			return
		}
		var input struct {
			AppID string `json:"app_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, 400, err)
			return
		}
		id := strings.TrimSpace(input.AppID)
		if id != "" {
			switch id {
			case "builtin.memory", "builtin.cover-memory":
			default:
				// Installed Community-Apps have a stable, validated ID and
				// must be enabled. Do not trust an arbitrary user-supplied ID.
				if !pluginapps.CheckID(id) {
					problem(w, 400, errors.New("unknown game identifier"))
					return
				}
				app, err := pluginAppManager().Lookup(id)
				if err != nil || !app.Enabled {
					problem(w, 404, errors.New("community app unavailable"))
					return
				}
			}
		}
		now := time.Now()
		a.recordGameActivity(id, now)
		status := a.gameActivityStatus(id, now)
		w.Header().Set("Cache-Control", "no-store")
		if status["allowed"] == false {
			// Disallow further SDK calls even if an already-open WebEngine
			// iframe or native guest ignores its trusted host's exit signal.
			if pluginapps.CheckID(id) && !strings.HasPrefix(id, "builtin.") {
				pluginTouchTokens.revokeApp(id)
			}
			jsonResponse(w, 403, status)
			return
		}
		jsonResponse(w, 200, status)
	})
}
