package server

import (
	"context"
	"fmt"

	"mupibox/internal/tts"
)

// RegisterAllSpeakableContent registers every currently known, actually
// displayed touch-UI text for TTS: navigation categories/media (NORMAL --
// there are only ever a handful), local media library folders (LOW --
// there can be thousands), bound Spotify artists/albums/playlists (LOW,
// see registerSpotifySpeech -- Phase 3B), and bound radio stations (LOW,
// see registerRadioSpeech -- Webradio Phase 1). It is the single place
// that walks persistent/local provider content. Podcast episode titles are
// intentionally registered only when a feed is actually opened (see
// podcast.go), so this global pass never crawls remote feeds in the
// background merely to pre-render speech.
//
// Safe to call at any time and any number of times: EnsureText is
// idempotent (a cache hit or an already-queued job is a fast no-op), so
// this both seeds a fresh generation's background content and serves as
// the "fill missing" admin action against the current one. If TTS is
// unavailable or not configured yet, it is a silent no-op -- registering
// content must never depend on or block on TTS (see docs/tts.md).
func (a *API) RegisterAllSpeakableContent(ctx context.Context) error {
	if a.CurrentTTSManager() == nil || a.Store == nil {
		return nil
	}
	if _, ok, err := a.Store.CurrentTTSGeneration(); err != nil || !ok {
		return nil
	}
	a.registerNavigationSpeech(ctx)
	a.registerLibrarySpeech(ctx)
	a.registerSpotifySpeech(ctx)
	a.registerRadioSpeech(ctx)
	a.registerExternalSpeech(ctx)
	return nil
}

// RegisterDynamicSpeechPhrases proactively pre-generates every possible
// battery/clock interactive tap-to-speak sentence (LOW priority) so a real
// tap is likely to hit an already-rendered cache file instead of paying a
// full Piper cold-synthesis (NAV10 acceptance §5: "dynamic TTS latency ...
// too long"). Caching a complete dynamic sentence still has value here
// specifically because the underlying value spaces are small and finite --
// unlike a sentence built around arbitrary text.
//
// The phrase text built here must stay byte-for-byte identical to what
// ui/qtquick/Main.qml's batteryLevelSpeechText()/timeSpeechText() send to
// POST /api/speak -- EnsureText's cache key is a hash of the normalized
// text (see TextHash), not of sourceType/sourceRef, so any wording
// mismatch here silently defeats the whole point and the tap falls back
// to a cold render anyway.
//
// Scope, deliberately bounded (NAV10 §5's own evaluation ask): battery
// percentages (0..100) times the three existing phrasings (plain/
// charging/external-power) are only 303 short sentences, cheap to keep
// pre-rendered. Clock is only pre-generated on-the-hour ("Es ist 8 Uhr.",
// minute==0), 24 sentences -- the full hour+minute cross product is
// 24*59=1416 distinct sentences, judged not worth the cache footprint/
// synthesis time for this round. A tap that lands on a non-pre-generated
// minute value still renders on demand like any other cache miss, but a
// HIGH-priority tap is never stuck behind this LOW-priority background
// work for more than whichever single job is already in flight (see
// DequeueNextTTSJob's priority ordering).
//
// Deliberately NOT folded into RegisterAllSpeakableContent: that function
// is also called from library rescans and Spotify/navigation/radio content
// changes, none of which have anything to do with battery/clock phrases,
// and several existing tests assert its exact job-count contract for those
// content types. Called instead from the same three admin actions that
// already call RegisterAllSpeakableContent for a TTS generation
// (config-enable, rebuild, fill-missing) -- see tts_admin.go.
func (a *API) RegisterDynamicSpeechPhrases(ctx context.Context) {
	if a.CurrentTTSManager() == nil || a.Store == nil {
		return
	}
	if _, ok, err := a.Store.CurrentTTSGeneration(); err != nil || !ok {
		return
	}
	for percent := 0; percent <= 100; percent++ {
		if ctx.Err() != nil {
			return
		}
		base := fmt.Sprintf("Der Akku ist zu %d Prozent geladen.", percent)
		_ = a.CurrentTTSManager().EnsureText(ctx, "system", fmt.Sprintf("battery-level-%d", percent), base, tts.PriorityLow)
		_ = a.CurrentTTSManager().EnsureText(ctx, "system", fmt.Sprintf("battery-level-%d-charging", percent), base+" Er wird gerade aufgeladen.", tts.PriorityLow)
		_ = a.CurrentTTSManager().EnsureText(ctx, "system", fmt.Sprintf("battery-level-%d-external", percent), base+" Das Netzteil ist angeschlossen.", tts.PriorityLow)
	}
	for hour := 0; hour <= 23; hour++ {
		if ctx.Err() != nil {
			return
		}
		_ = a.CurrentTTSManager().EnsureText(ctx, "system", fmt.Sprintf("clock-hour-%d", hour), fmt.Sprintf("Es ist %d Uhr.", hour), tts.PriorityLow)
	}
	// Wi-Fi (Phase 11 hardware-acceptance round 2, §2B): same rationale as
	// battery above -- the value space (0..100 signal quality, plus the
	// one "not connected" phrase) is small and finite, and the wording
	// must stay byte-for-byte identical to root.wifiStatusSpeechText() in
	// ui/qtquick/Main.qml for the same cache-key reason.
	_ = a.CurrentTTSManager().EnsureText(ctx, "system", "wifi-status-disconnected", "Kein WLAN verbunden.", tts.PriorityLow)
	_ = a.CurrentTTSManager().EnsureText(ctx, "system", "wifi-status-ethernet", "LAN verbunden.", tts.PriorityLow)
	for percent := 0; percent <= 100; percent++ {
		if ctx.Err() != nil {
			return
		}
		_ = a.CurrentTTSManager().EnsureText(ctx, "system", fmt.Sprintf("wifi-status-%d", percent),
			fmt.Sprintf("WLAN verbunden, Signalstärke etwa %d Prozent.", percent), tts.PriorityLow)
	}
}

func (a *API) registerNavigationSpeech(ctx context.Context) {
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return
	}
	boxLanguage := a.boxLanguage()
	for _, category := range nav.Categories {
		if ctx.Err() != nil {
			return
		}
		// One label per category/row, not one job per stored language: a
		// category/row's labels map can carry more than one language (kept
		// for possible future UI translation use, see the admin-name-field
		// cleanup this covers), but MuPiBox speaks in exactly one global
		// box/TTS language -- registering every stored variant used to
		// synthesize speech for names that are never actually spoken on
		// the device. resolveLabel (labels.go) is the one authoritative
		// resolution shared with QML/webui display and admin RFID-binding
		// display, so this always speaks exactly the label the box also
		// shows -- unlike the old firstLabel helper it replaced, which
		// preferred "de" unconditionally and ignored the configured box
		// language entirely.
		if label := resolveLabel(category.Labels, boxLanguage); label != "" {
			_ = a.CurrentTTSManager().EnsureText(ctx, "category", category.ID, label, tts.PriorityNormal)
		}
		for _, row := range category.Rows {
			// Row labels are child-facing text when the row is explicitly shown
			// as a collection. Phase 28 also renders an entire local-library row
			// as one visible root browse card, so that row label needs the same
			// pre-rendered speech key even without collection mode.
			visibleLocalRoot := row.Provider == "local-library" && row.SourceType != "path"
			if !row.Collection && !visibleLocalRoot {
				continue
			}
			if label := resolveLabel(row.Labels, boxLanguage); label != "" {
				_ = a.CurrentTTSManager().EnsureText(ctx, "media", row.ID, label, tts.PriorityNormal)
			}
		}
	}
}

func (a *API) registerLibrarySpeech(ctx context.Context) {
	lib := a.librarySnapshot()
	if lib == nil {
		return
	}
	for _, folder := range lib.Folders {
		// A server shutdown (see API.Shutdown) cancels this so a rescan of
		// a very large library never keeps a goroutine running after the
		// store it writes to has closed.
		if ctx.Err() != nil {
			return
		}
		if isUSBSource(folder.Source) {
			continue // guests: spoken on demand only
		}
		_ = a.CurrentTTSManager().EnsureText(ctx, "library-folder", folder.ID, folder.Name, tts.PriorityLow)
	}
	// Metadata-derived albums/episodes are real local playback contexts too.
	// Their IDs are stable hashes of the embedded tags, so the same shared TTS
	// source type can be cached without inventing another provider contract.
	for _, folder := range lib.Metadata.Playable {
		if ctx.Err() != nil {
			return
		}
		_ = a.CurrentTTSManager().EnsureText(ctx, "library-folder", folder.ID, folder.Name, tts.PriorityLow)
	}
}
