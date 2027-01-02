// Package store owns MuPiBox's SQLite persistence and schema migrations.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"mupibox/internal/mupihat"
)

type Store struct {
	phoneMu sync.Mutex // changes of the phone stream
	db               *sql.DB
	path             string
	ttsGenerationMu  sync.Mutex
	batteryPruneMu   sync.Mutex
	lastBatteryPrune time.Time
	progressSaveMu   sync.Mutex // serialize save + configured Resume history cap
	// quietChanges counts rows written by frequent bookkeeping (playback
	// checkpoints, battery samples, request counters, Audible sync state)
	// that ChangeCount leaves out; see execQuiet.
	quietChanges atomic.Int64
	// nasCopyWarned logs ignored NAS copies once per share, not on every
	// status poll.
	nasCopyWarned sync.Map

	// boxSettings caches the decoded, normalized box.settings row.
	// LoadBoxSettings runs on nearly every request (the parental-control
	// gate alone on every one, /api/home a dozen times), and decoding the
	// ~6 KB JSON was about half of the server's request CPU on a Pi 4. The
	// row is only ever written by this process (SaveBoxSettings /
	// RestoreSnapshot, which both invalidate it). The cached value is never
	// handed out or mutated: each caller gets its own deep copy
	// (cloneBoxSettings), so callers may freely mutate what they receive.
	boxSettingsWriteMu sync.Mutex
	boxSettingsMu      sync.RWMutex
	boxSettings        BoxSettings
	boxSettingsOK      bool
	boxSettingsGen     uint64 // bumped on invalidation so a racing load cannot re-cache a stale row
}

type TTSSettings struct {
	Enabled        bool   `json:"enabled"`
	Language       string `json:"language"`
	Provider       string `json:"provider"` // piper (local), azure/google-* (online); legacy browser-dev remains readable
	ProviderRegion string `json:"provider_region,omitempty"`
	// VoiceID selects either a local Piper model or a provider voice synced
	// into tts_voices. Provider credentials are deliberately stored outside
	// BoxSettings (see tts_provider.go) and are never returned by settings APIs.
	VoiceID              string `json:"voice_id,omitempty"`
	Quality              string `json:"quality,omitempty"`
	BackgroundCPUPercent int    `json:"background_cpu_percent,omitempty"`
	PreRenderingEnabled  bool   `json:"pre_rendering_enabled"`
}

type PowerSettings struct {
	IdleShutdownMinutes int `json:"idle_shutdown_minutes"`
	// StandbyEnabled makes the power button put the box into standby (display,
	// touch and UI off, minimum power) instead of shutting it down; the next
	// press wakes it within a second.
	StandbyEnabled bool `json:"standby_enabled"`
	// StandbyLEDPercent is the button LED brightness while in standby.
	StandbyLEDPercent int `json:"standby_led_percent"`
	// StandbyBatteryShutdownPercent: with a MuPiHAT on battery, a box in
	// standby still shuts down cleanly at or below this charge.
	StandbyBatteryShutdownPercent int `json:"standby_battery_shutdown_percent"`
	// StandbyShutdownMinutes shuts a box down that has been in standby this
	// long after its button was pressed. 0 (default) keeps it in standby. The
	// idle sequence has its own shutdown stage.
	StandbyShutdownMinutes int `json:"standby_shutdown_minutes"`
	// StandbyLongPressDisabled turns off "hold the power button 3 s to shut
	// down" while standby owns the button. Only used without a MuPiHAT, whose
	// own long press already cuts the power. Inverted so that existing
	// settings get the safe default (long press on).
	StandbyLongPressDisabled bool `json:"standby_long_press_disabled"`
	// StandbyUSBWiFiOff detaches USB Wi-Fi sticks while in standby (saves
	// about 0.5 W); the box is offline in standby and needs 10-20 s after
	// waking to reconnect.
	StandbyUSBWiFiOff bool `json:"standby_usb_wifi_off"`
	// StandbyBluetoothOff temporarily blocks Bluetooth radio only during standby.
	// The previous radio state is restored on wake.
	StandbyBluetoothOff bool `json:"standby_bluetooth_off"`
	// StandbyTouchWake lets a tap on the touchscreen wake the box from
	// standby in addition to the power button. Off by default: standby keeps
	// touch grabbed and only the button wakes it. Standby still requires a
	// physical power button either way.
	StandbyTouchWake bool `json:"standby_touch_wake"`
}

// DefaultStandbyBatteryShutdownPercent applies when no threshold was stored.
const DefaultStandbyBatteryShutdownPercent = 20

// MaxStandbyShutdownMinutes is one day.
const MaxStandbyShutdownMinutes = 24 * 60

// EqualizerProfile is attached to a stable output target ID, not a transient PipeWire sink.
type EqualizerProfile struct {
	Enabled bool       `json:"enabled"`
	Preamp  float64    `json:"preamp"`
	Bands   [8]float64 `json:"bands"`
}

type AudioSettings struct {
	// KnisterschutzMode is off (default), auto (recognized I2S) or always
	// (explicitly selected local ALSA speaker).
	KnisterschutzMode string `json:"knisterschutz_mode,omitempty"`
	// Legacy settings safely default to not keeping audio awake on battery.
	KnisterschutzAllowBattery bool                        `json:"knisterschutz_allow_battery,omitempty"`
	EqualizerProfiles         map[string]EqualizerProfile `json:"equalizer_profiles,omitempty"`
	// Effective absolute backend value (0..MaxVolume), retained for
	// legacy settings clients, existing backups and all audio providers.
	StartupVolume int `json:"startup_volume"`
	// New clients set this flag and save the 0..100 relative startup value.
	// With no flag, old saved absolute settings retain their old sound level.
	StartupVolumeRelative bool `json:"startup_volume_relative,omitempty"`
	StartupVolumePercent  int  `json:"startup_volume_percent,omitempty"`
	MaxVolume             int  `json:"max_volume"`
	// Percentage of the permitted volume changed by one +/- press.
	// Zero in older backups is normalized to 5%.
	VolumeStepPercent int `json:"volume_step_percent,omitempty"`
	// Loudness levels recordings of the box's own player: "", soft or strong.
	Loudness             string `json:"loudness,omitempty"`
	StartSoundEnabled    bool   `json:"start_sound_enabled"`
	StartSoundID         string `json:"start_sound_id,omitempty"`
	ShutdownSoundEnabled bool   `json:"shutdown_sound_enabled"`
	ShutdownSoundID      string `json:"shutdown_sound_id,omitempty"`
	ButtonSoundEnabled   bool   `json:"button_sound_enabled"`
	ButtonSoundID        string `json:"button_sound_id,omitempty"`
	NotificationSoundID  string `json:"notification_sound_id,omitempty"`
	// SystemSoundVolume is retained only for decoding older settings. Since
	// Phase 48 system sounds use the live box volume and this value is ignored.
	SystemSoundVolume      int    `json:"system_sound_volume,omitempty"`
	SystemSoundsConfigured bool   `json:"system_sounds_configured,omitempty"`
	Device                 string `json:"device,omitempty"` // legacy hardware choice; runtime playback enters the central PipeWire bus
}

type OutputSettings struct {
	TargetID string `json:"target_id"`
	// A second physical ALSA sink is optional. The ordinary audio.device stays
	// the primary output; existing boxes need no new configuration.
	HeadphonesEnabled bool   `json:"headphones_enabled,omitempty"`
	HeadphonesSink    string `json:"headphones_sink,omitempty"`
	// Absolute box-volume ceiling for headphone playback (1..100).
	HeadphonesMaxVolume int `json:"headphones_max_volume,omitempty"`
	// Remembered playback levels by output target, never PipeWire hardware
	// sink gain. This ensures a child headset does not drive speaker loudness.
	VolumeByTarget map[string]int `json:"volume_by_target,omitempty"`
	// Two headphones that can play at the same time (#197). Empty or exactly
	// two addresses. The pair is no target_id of its own: an older version
	// would refuse the settings after a return. The first address is the
	// target_id, an older version then simply plays on that one.
	BluetoothPair       []string `json:"bluetooth_pair,omitempty"`
	BluetoothPairActive bool     `json:"bluetooth_pair_active,omitempty"`
}

// BluetoothPartner returns the address of the headphone that plays along with
// target_id, or "" unless a pair is the selected output.
func (o OutputSettings) BluetoothPartner() string {
	if !o.BluetoothPairActive || len(o.BluetoothPair) != 2 || !strings.EqualFold(o.TargetID, "bluetooth:"+o.BluetoothPair[0]) {
		return ""
	}
	return o.BluetoothPair[1]
}

// EffectiveOutputMaxVolume applies the separate local-headphone ceiling to
// every playback entry point, including startup and Spotify volume changes.
func EffectiveOutputMaxVolume(v BoxSettings) int {
	maximum := v.Audio.MaxVolume
	if maximum < 1 || maximum > 100 {
		maximum = 60
	}
	if v.Output.TargetID == "local-headphones" && v.Output.HeadphonesEnabled {
		headphone := v.Output.HeadphonesMaxVolume
		if headphone < 1 || headphone > 100 {
			headphone = 30
		}
		if headphone < maximum {
			maximum = headphone
		}
	}
	return maximum
}

// CppSendspinLocalOutput restricts the first optional C++ release to the
// tested primary local output, with an explicit hardware identity. Go
// remains available for output switching and discovery-based setups.
var cppExplicitCard = regexp.MustCompile(`(?i)(?:^|/)\w*:CARD=[^,/:]+`)

func CppSendspinLocalOutput(v BoxSettings) bool {
	device := strings.TrimSpace(v.Audio.Device)
	explicit := strings.HasPrefix(device, "pipewire/") && len(device) > len("pipewire/") && device != "pipewire/mupibox_audio_bus"
	explicit = explicit || cppExplicitCard.MatchString(device)
	return v.Output.TargetID == "local" && (v.MuPiHAT.AudioEnabled || explicit)
}

type DisplayNightWindow struct {
	Enabled  bool     `json:"enabled"`
	Weekdays []string `json:"weekdays,omitempty"`
	Start    string   `json:"start"`
	End      string   `json:"end"`
	// Sun lets the window run from sunset to sunrise at NightPlace; Start
	// and End apply when there is no place or the sun does not set.
	Sun bool `json:"sun,omitempty"`
}

// NightPlace is where the box stands, rounded to a tenth of a degree (about
// 10 km): enough for the sunset, too coarse for an address. It must not be
// part of an answer that needs no sign-in.
type NightPlace struct {
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// IdleStep is one stage of an idle sequence. AfterSeconds counts from the
// previous stage (the first stage from the last activity). Display stages
// (dim, screensaver, off) run in the touch UI; standby and shutdown are
// carried out by the backend, which checks again that nothing plays.
type IdleStep struct {
	AfterSeconds int    `json:"after_seconds"`
	Action       string `json:"action"`
}

// idleActionDepth orders the idle actions; a sequence only goes deeper.
var idleActionDepth = map[string]int{"dim": 1, "screensaver": 2, "off": 3, "standby": 4, "shutdown": 5}

const maxIdleSteps = 5

// statusBarIcons are the touch display's status bar icons that can be hidden.
var statusBarIcons = map[string]bool{"volume": true, "wifi": true, "bluetooth": true, "battery": true, "clock": true}

// validateIdleSteps checks one sequence; withPower allows standby and
// shutdown (only while nothing plays).
func validateIdleSteps(name string, steps []IdleStep, withPower bool) error {
	if len(steps) > maxIdleSteps {
		return fmt.Errorf("%s: at most %d stages", name, maxIdleSteps)
	}
	depth := 0
	previous := ""
	seen := make(map[string]bool, len(steps))
	for i, step := range steps {
		next, ok := idleActionDepth[step.Action]
		if !ok || (!withPower && next > 3) {
			if withPower {
				return fmt.Errorf("%s[%d].action must be dim, screensaver, off, standby or shutdown", name, i)
			}
			return fmt.Errorf("%s[%d].action must be dim, screensaver or off", name, i)
		}
		// The screensaver is an overlay, not a backlight power level:
		// it may be followed by a dim stage without hiding the screensaver.
		// All other transitions must still progress toward a deeper state.
		if seen[step.Action] || (next <= depth && !(step.Action == "dim" && previous == "screensaver")) {
			return fmt.Errorf("%s[%d]: %s cannot follow a deeper stage", name, i, step.Action)
		}
		if step.AfterSeconds < 10 || step.AfterSeconds > 24*60*60 {
			return fmt.Errorf("%s[%d].after_seconds must be 10..86400", name, i)
		}
		if next > depth {
			depth = next
		}
		seen[step.Action] = true
		previous = step.Action
	}
	return nil
}

// migrateIdleSteps builds both sequences from the single idle setting and the
// idle shutdown of earlier versions.
func migrateIdleSteps(v *BoxSettings) {
	var display []IdleStep
	timeout := v.Display.IdleTimeoutSeconds
	if timeout > 0 && v.Display.IdleAction != "none" && idleActionDepth[v.Display.IdleAction] > 0 {
		display = []IdleStep{{AfterSeconds: max(10, timeout), Action: v.Display.IdleAction}}
	}
	v.Display.IdlePlaying = append([]IdleStep(nil), display...)
	v.Display.IdleStopped = append([]IdleStep(nil), display...)
	if minutes := v.Power.IdleShutdownMinutes; minutes > 0 {
		after := minutes * 60
		if len(display) > 0 {
			after = max(60, after-display[0].AfterSeconds)
		}
		v.Display.IdleStopped = append(v.Display.IdleStopped, IdleStep{AfterSeconds: min(after, 24*60*60), Action: "shutdown"})
	}
	v.Power.IdleShutdownMinutes = 0
	v.Display.IdleStepsConfigured = true
}

type DisplaySettings struct {
	SnowEffect       string   `json:"snow_effect"` // legacy seasonal settings
	EffectsMode      string   `json:"effects_mode"`
	EffectsIntensity string   `json:"effects_intensity"`
	EffectsSeasons   []string `json:"effects_seasons"`
	EffectsBirthdays []string `json:"effects_birthdays"`
	// LayoutMode is independent of hardware rotation. Landscape is the default;
	// portrait explicitly selects the tall layout. Old auto values normalize to landscape.
	LayoutMode string `json:"layout_mode,omitempty"`
	// NativeUIRotation is the Qt Quick scene rotation (not the boot console).
	// NativeUIRotationConfigured distinguishes an explicit 0° from the
	// factory-default automatic orientation on a portrait-native DSI panel.
	NativeUIRotation           int  `json:"native_ui_rotation,omitempty"`
	NativeUIRotationConfigured bool `json:"native_ui_rotation_configured,omitempty"`
	// Waveshare43TouchDriver runs the opt-in userspace touch driver for the
	// Waveshare 4.3" DSI panel in the system agent. Only PUT
	// /api/admin/display/touch-driver changes it.
	Waveshare43TouchDriver bool `json:"waveshare43_touch_driver,omitempty"`
	// PolicyVersion=0 preserves the legacy Waveshare 5-inch 180° bypass on
	// existing installations. Since v2, a newly confirmed display rotation
	// explicitly applies to the Qt scene, including 180° on Waveshare 5-inch.
	// Since v3 the Qt angle was explicitly set with the separate Qt control.
	// This prevents a firmware update from unexpectedly flipping a box whose
	// older configuration intentionally relied on the bypass.
	NativeUIRotationPolicyVersion int `json:"native_ui_rotation_policy_version,omitempty"`
	// KeepSignalWhenOff keeps the display signal running while the display
	// is off (standby, idle "display off"); by default the UI is stopped and
	// the output powered down, because some panels (Waveshare DSI) stay lit
	// at backlight 0. Inverted so that existing settings get the default.
	KeepSignalWhenOff bool `json:"keep_signal_when_off,omitempty"`
	// IdlePlaying applies while something plays, IdleStopped otherwise.
	// IdleTimeoutSeconds/IdleAction mirror IdleStopped's first stage for
	// older readers.
	IdlePlaying         []IdleStep `json:"idle_playing"`
	IdleStopped         []IdleStep `json:"idle_stopped"`
	IdleStepsConfigured bool       `json:"idle_steps_configured,omitempty"`
	// StatusHidden lists the status bar icons hidden on the touch display
	// (volume, wifi, bluetooth, battery, clock); empty shows all.
	StatusHidden []string `json:"status_hidden,omitempty"`
	// StatusPower adds a switch-off symbol to the status bar; off by default.
	// It is not part of StatusHidden, which older versions validate.
	StatusPower bool `json:"status_power,omitempty"`
	// ClockFormat controls only the status-bar clock (24h or 12h with AM/PM).
	ClockFormat string `json:"clock_format,omitempty"`
	// IdleOffMinutes is the legacy pre-Phase-48 field. Normalization migrates
	// it once into IdleTimeoutSeconds and then clears it.
	IdleOffMinutes          int                  `json:"idle_off_minutes,omitempty"`
	IdleTimeoutSeconds      int                  `json:"idle_timeout_seconds"`
	IdleAction              string               `json:"idle_action"` // none|dim|off
	IdleBrightness          int                  `json:"idle_brightness"`
	ScreensaverStyle        string               `json:"screensaver_style,omitempty"` // pixel-worm|photo-gallery
	ScreensaverGalleryAlbum string               `json:"screensaver_gallery_album,omitempty"`
	ScreensaverBackground   string               `json:"screensaver_background,omitempty"`
	ScreensaverColorMode    string               `json:"screensaver_color_mode,omitempty"` // rainbow|neon|theme|mono
	ScreensaverColor        string               `json:"screensaver_color,omitempty"`
	ScreensaverPixelSize    int                  `json:"screensaver_pixel_size,omitempty"`
	ScreensaverLength       int                  `json:"screensaver_length,omitempty"`
	ScreensaverSpeedMS      int                  `json:"screensaver_speed_ms,omitempty"`
	ScreensaverTurboEnabled bool                 `json:"screensaver_turbo_enabled"`
	ScreensaverTurboChance  int                  `json:"screensaver_turbo_chance,omitempty"`
	ScreensaverConfigured   bool                 `json:"screensaver_configured,omitempty"`
	Brightness              int                  `json:"brightness"`
	NightEnabled            bool                 `json:"night_enabled"`
	NightBrightness         int                  `json:"night_brightness"`
	NightWindows            []DisplayNightWindow `json:"night_windows,omitempty"`
	// NightFadeMinutes dims gradually over the first minutes of a window;
	// 0 at once.
	NightFadeMinutes int         `json:"night_fade_minutes,omitempty"`
	NightPlace       *NightPlace `json:"night_place,omitempty"`
	UISize                  string               `json:"ui_size"`
	// AppBackgroundSource selects the persistent background behind the whole
	// native UI: theme uses ThemeBackdrop, library uses one of the bundled
	// child-friendly backgrounds, custom uses the admin-uploaded image.
	AppBackgroundSource     string `json:"app_background_source,omitempty"`     // theme|library|custom
	AppBackgroundID         string `json:"app_background_id,omitempty"`         // gallery-* when source=library
	AppBackgroundAdjustment int    `json:"app_background_adjustment,omitempty"` // -80..80; negative=darker, positive=lighter
	AppBackgroundDim        int    `json:"app_background_dim,omitempty"`        // legacy: 0..80 darkening, migrated on normalize
	// PlayerArtworkBackground is retained for backwards compatibility with
	// alpha settings/clients. PlayerArtworkBackgroundStyle is the canonical
	// setting: off|auto|dark|light. Normalization keeps the legacy bool in
	// sync so older clients still see a useful on/off value.
	PlayerArtworkBackground      bool   `json:"player_artwork_background"`
	PlayerArtworkBackgroundStyle string `json:"player_artwork_background_style,omitempty"`
	SplashMode                   string `json:"splash_mode,omitempty"` // theme|custom|designer
	// SplashRandom shows another bundled start picture at every start while
	// SplashMode is "theme". It is a flag of its own because older versions
	// refuse to save an unknown SplashMode after a rollback.
	SplashRandom bool `json:"splash_random,omitempty"`
}

// ContentDisplaySettings is the Phase 11 (ROADMAP.md §15.1/§15.2) box-level
// intermediate-view display-mode configuration: a global default plus
// optional per-media-type overrides. This is a box content setting, not a
// theme -- it applies identically across every theme (see §15.1).
type CustomThemeSettings struct {
	Version           int    `json:"version,omitempty"`
	Background        string `json:"background"`
	Status            string `json:"status"`
	StatusAccent      string `json:"status_accent"`
	StatusShape       string `json:"status_shape"`  // edge|floating|icons
	StatusShadow      string `json:"status_shadow"` // none|soft|deep|glow
	Panel             string `json:"panel"`
	Card              string `json:"card"`
	Text              string `json:"text"`
	Muted             string `json:"muted"`
	Heading           string `json:"heading"`
	Accent            string `json:"accent"`
	Accent2           string `json:"accent2"`
	Line              string `json:"line"`
	Font              string `json:"font"`
	RadiusPercent     int    `json:"radius_percent"`      // 0..200; 100 = regular MuPiBox rounding
	StatusOpacityPct  int    `json:"status_opacity_pct"`  // 0..100; 0 = fully transparent
	StatusBorderWidth int    `json:"status_border_width"` // 0..4 px around the top status bar
	BorderWidth       int    `json:"border_width"`        // 0..3 px on content cards
}

type IlluminationSettings struct {
	Configured        bool `json:"configured,omitempty"`
	FollowDisplayIdle bool `json:"follow_display_idle"`
	FollowNight       bool `json:"follow_night"`
	ActiveBrightness  int  `json:"active_brightness"`
	IdleBrightness    int  `json:"idle_brightness"`
}

type ContentDisplaySettings struct {
	ClassicSymbolRail     string            `json:"classic_symbol_rail,omitempty"`
	ClassicSymbolRailOnly bool              `json:"classic_symbol_rail_only,omitempty"`
	ClassicLayout         string            `json:"classic_layout,omitempty"`
	ParentHoldSeconds     int               `json:"parent_hold_seconds,omitempty"`
	ClassicHome           bool              `json:"classic_home"`
	// CategoryCards starts the box with one large picture per category, in
	// the modern and in the Classic interface. Off keeps the known home view.
	CategoryCards         bool              `json:"category_cards,omitempty"`
	CategoryCardsLayout   string            `json:"category_cards_layout,omitempty"`
	ClassicCategories     map[string]string `json:"classic_categories,omitempty"`
	// nil retains the old symbol whitelist; an empty map explicitly shows all.
	ClassicHiddenCategories  map[string]bool   `json:"classic_hidden_categories"`
	CommunityCategoryTargets map[string]string `json:"community_category_targets,omitempty"`
	CommunityAppTargets      map[string]string `json:"community_app_targets,omitempty"`
	HomeCategoryOrder        []string          `json:"home_category_order,omitempty"`
	Mode                     string            `json:"mode"`
	// SearchEnabled makes the entire child-facing library search opt-in.
	SearchEnabled bool `json:"search_enabled"`
	// Overrides maps a media-type key (see ValidContentDisplayMediaTypes)
	// to a mode ("inherit"|one of ValidContentDisplayModes). A missing key
	// behaves exactly like "inherit". Unknown keys are rejected by
	// ValidateBoxSettings rather than silently ignored, so a typo in the
	// Admin UI's request body surfaces immediately instead of appearing to
	// take effect.
	Overrides map[string]string `json:"overrides,omitempty"`
}

// ValidContentDisplayModes are the intermediate-view layout modes ROADMAP.md
// §15.1/§15.3/§15.4/§15.5 defines: vertical, horizontal, coverflow.
var ValidContentDisplayModes = map[string]bool{
	"vertical": true, "horizontal": true, "coverflow": true,
}

// ValidContentDisplayMediaTypes are the media types §15.2 allows a
// per-type override for. Podcast collections/episodes use the same setting
// now that Phase 16 has a native RSS/Atom provider.
var ValidContentDisplayMediaTypes = map[string]bool{
	"artist_albums": true, "albums": true, "playlists": true,
	"local_folders": true, "radio": true, "podcasts": true,
}

// ResolveMode returns the effective display mode for a given media type:
// its override if one is set and is not "inherit", otherwise the global
// default. mediaType does not need to be a known ValidContentDisplayMediaTypes
// key -- an override for an unrecognized type simply cannot exist, so this
// always falls back to the global mode for it, matching §15.2's "fall back
// to the global/suitable mode" rule for unsupported combinations.
func (v ContentDisplaySettings) ResolveMode(mediaType string) string {
	if mode, ok := v.Overrides[mediaType]; ok && mode != "" && mode != "inherit" {
		return mode
	}
	return v.Mode
}

type BluetoothSettings struct {
	Enabled     bool              `json:"enabled"`
	DeviceNames map[string]string `json:"device_names,omitempty"`
}

var bluetoothDeviceAddressRE = regexp.MustCompile(`(?i)^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

type WiFiSettings struct {
	PrimaryInterface    string                         `json:"primary_interface,omitempty"`
	PrimaryMAC          string                         `json:"primary_mac,omitempty"`
	DisableOnboard      bool                           `json:"disable_onboard"`
	DisabledInterfaces  []string                       `json:"disabled_interfaces,omitempty"`
	PowerSave           bool                           `json:"power_save"`
	DisableRTW88DeepLPS bool                           `json:"disable_rtw88_deep_lps"`
	Profiles            map[string]WiFiNetworkSettings `json:"profiles,omitempty"`
	// IPv4 is the legacy adapter-bound setting kept only for backup/API
	// compatibility. New configuration is stored in Profiles by SSID.
	IPv4 IPv4Settings `json:"ipv4,omitempty"`
}

type WiFiNetworkSettings struct {
	Mode    string   `json:"mode"`
	Address string   `json:"address,omitempty"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns,omitempty"`
}

type IPv4Settings struct {
	Mode      string   `json:"mode"`
	Interface string   `json:"interface,omitempty"`
	Address   string   `json:"address,omitempty"`
	Gateway   string   `json:"gateway,omitempty"`
	DNS       []string `json:"dns,omitempty"`
}

type ProviderAccountSettings struct {
	Enabled           bool   `json:"enabled"`
	TermsAccepted     bool   `json:"terms_accepted,omitempty"`
	ClientID          string `json:"client_id,omitempty"`
	ClientSecret      string `json:"client_secret,omitempty"`
	SecurityProfileID string `json:"security_profile_id,omitempty"`
	Country           string `json:"country,omitempty"`
	PlaybackBackend   string `json:"playback_backend,omitempty"`
}

type RemoteMediaProviderSettings struct {
	Enabled             bool              `json:"enabled"`
	ServerURL           string            `json:"server_url,omitempty"`
	PlayerID            string            `json:"player_id,omitempty"`
	UserID              string            `json:"user_id,omitempty"`
	LibraryID           string            `json:"library_id,omitempty"`
	AlbumTapMode        string            `json:"album_tap_mode,omitempty"`
	AlbumTapOverrides   map[string]string `json:"album_tap_overrides,omitempty"`
	KeepBrowseAfterPlay bool              `json:"keep_browse_after_play,omitempty"`
	// Jellyfin only: tell the account how far a title was heard, and let
	// the server make a small MP3 for a weak Wi-Fi.
	ShareProgress bool `json:"share_progress,omitempty"`
	SmallStream   bool `json:"small_stream,omitempty"`
}

// TIDAL is deliberately limited to local development builds until the player
// technology and public distribution are approved by TIDAL.
type TIDALExperimentalSettings struct {
	Enabled      bool `json:"enabled"`
	Acknowledged bool `json:"acknowledged"`
}

type ProviderSettings struct {
	TIDAL          TIDALExperimentalSettings   `json:"tidal"`
	Spotify        ProviderAccountSettings     `json:"spotify"`
	Audible        ProviderAccountSettings     `json:"audible"`
	MusicAssistant RemoteMediaProviderSettings `json:"music_assistant"`
	Jellyfin       RemoteMediaProviderSettings `json:"jellyfin"`
}

// ParentalControlSettings are box-wide child restrictions. MuPiBox is usually
// dedicated to one child, so the first functional parental-control layer is
// deliberately box-scoped rather than introducing account/profile switching.
// Restrictions are enforced by the backend as well as hidden in the UI so
// RFID, GPIO and direct API calls cannot bypass them.
type ParentalQuietWindow struct {
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Weekdays []string `json:"weekdays,omitempty"`
	Start    string   `json:"start"`
	End      string   `json:"end"`
}

type SleepReleaseSettings struct {
	Mode     string            `json:"mode,omitempty"`
	Hours    int               `json:"hours,omitempty"`
	Clock    string            `json:"clock,omitempty"`
	Weekdays map[string]string `json:"weekdays,omitempty"`
}

func (s SleepReleaseSettings) Validate() error {
	switch s.Mode {
	case "", "manual":
		return nil
	case "duration":
		if s.Hours >= 1 && s.Hours <= 24 {
			return nil
		}
	case "clock":
		if parentalTimeRE.MatchString(s.Clock) {
			return nil
		}
	case "weekday":
		if len(s.Weekdays) == 7 {
			for day, clock := range s.Weekdays {
				if !ValidParentalWeekdays[day] || !parentalTimeRE.MatchString(clock) {
					return errors.New("invalid sleep release weekday or clock")
				}
			}
			return nil
		}
	}
	return errors.New("invalid sleep release mode or time")
}

type ParentalControlSettings struct {
	SleepRelease             SleepReleaseSettings  `json:"sleep_release"`
	Enabled                  bool                  `json:"enabled"`
	ScheduleEnabled          bool                  `json:"schedule_enabled"`
	AllowedStart             string                `json:"allowed_start"` // local HH:MM, inclusive
	AllowedEnd               string                `json:"allowed_end"`   // local HH:MM, exclusive; may cross midnight
	DailyLimitsEnabled       bool                  `json:"daily_limits_enabled"`
	DailyLimitsMinutes       map[string]int        `json:"daily_limits_minutes,omitempty"`
	GameLimitsEnabled        bool                  `json:"game_limits_enabled"`
	GameLimitsMinutes        map[string]int        `json:"game_limits_minutes,omitempty"`
	GameUnrestrictedApps     []string              `json:"game_unrestricted_apps,omitempty"`
	QuietWindows             []ParentalQuietWindow `json:"quiet_windows,omitempty"`
	FadeOutSeconds           int                   `json:"fade_out_seconds"`
	BlockedProviders         []string              `json:"blocked_providers,omitempty"`
	CameraApprovedApps       []string              `json:"camera_approved_apps,omitempty"`
	BlockOutputSelection     bool                  `json:"block_output_selection"`
	BlockChildOfflineChanges bool                  `json:"block_child_offline_changes"`

	// DayStartHour: a new day of all time budgets begins at this hour (0..23).
	DayStartHour int `json:"day_start_hour,omitempty"`
	// What may finish when the time is up: "" (stop at once), "track" or
	// "queue", for at most the given minutes (1..180, 0 means 30). QuietEnd is
	// the same for quiet times and allowed hours.
	LimitEnd           string `json:"limit_end,omitempty"`
	LimitEndMaxMinutes int    `json:"limit_end_max_minutes,omitempty"`
	QuietEnd           string `json:"quiet_end,omitempty"`
	QuietEndMaxMinutes int    `json:"quiet_end_max_minutes,omitempty"`

	// BlockedProvidersExtra exists only in the database: see
	// splitBlockedProviders. In memory every known provider is in
	// BlockedProviders.
	BlockedProvidersExtra []string `json:"blocked_providers_extra,omitempty"`
}

var ValidParentalWeekdays = map[string]bool{
	"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true,
}

var ValidParentalProviders = map[string]bool{
	"ard-sounds": true, "audible": true, "coloring-book": true, "games": true, "gallery": true, "jellyfin": true, "local-library": true,
	"music-assistant": true, "nas-library": true, "piano": true, "podcast": true, "radio": true, "tonstudio": true,
	"resume-list": true, "spotify": true, "tidal": true, "audiobookshelf": true, "phone": true,
}

var parentalTimeRE = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)
var parentalCameraAppIDRE = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+$`)

type SendspinServiceSettings struct {
	Enabled        bool   `json:"enabled"`
	Engine         string `json:"engine,omitempty"`
	PlayerName     string `json:"player_name,omitempty"`
	PreferredCodec string `json:"preferred_codec,omitempty"`
	BufferMS       int    `json:"buffer_ms,omitempty"`
	StaticDelayMS  int    `json:"static_delay_ms,omitempty"`
}

type PianoServiceSettings struct {
	Enabled bool `json:"enabled"`
}

type TonstudioServiceSettings struct {
	Enabled     bool `json:"enabled"`
	LiveEnabled bool `json:"live_enabled"`
}

// AllowedGames is a stable game-ID allowlist; nil indicates legacy settings
// (the legacy Memory default), while an explicit empty list means no games are allowed.
type GamesServiceSettings struct {
	Enabled      bool     `json:"enabled"`
	AllowedGames []string `json:"allowed_games"`
}

var ValidGames = map[string]bool{"memory": true, "cover-memory": true}

func (g GamesServiceSettings) Allows(id string) bool {
	if !g.Enabled {
		return false
	}
	for _, allowed := range g.AllowedGames {
		if allowed == id {
			return true
		}
	}
	return false
}

type ColoringBookServiceSettings struct {
	Enabled bool `json:"enabled"`
}

// Gallery exposes picture albums only from the local Fotos directory or
// the configured Fotos subdirectory of already-mounted NAS shares.
type GalleryServiceSettings struct {
	Enabled                  bool     `json:"enabled"`
	NASFolder                string   `json:"nas_folder"`
	ImmichEnabled            bool     `json:"immich_enabled"`
	ImmichURL                string   `json:"immich_url"`
	ImmichAlbums             []string `json:"immich_albums"`
	SlideshowIntervalSeconds int      `json:"slideshow_interval_seconds"`
	SlideshowFadeTenths      int      `json:"slideshow_fade_tenths"`               // 0–50 (0.1s units)
	SlideshowFadeConfigured  bool     `json:"slideshow_fade_configured,omitempty"` // distinguishes absent legacy value from explicit 0
	SlideshowIncludeSubdirs  bool     `json:"slideshow_include_subdirs"`
	SlideshowShuffle         string   `json:"slideshow_shuffle"` // off, album, all
	SlideshowMotion          string   `json:"slideshow_motion"`
	PortraitZoom             string   `json:"portrait_zoom"`
}

// RandomPlaybackSettings is strictly an audio-source allowlist. It never
// exposes galleries, games or other executable applications as candidates.
type RandomPlaybackSettings struct {
	Enabled   bool     `json:"enabled"`
	Providers []string `json:"providers"`
	// Category IDs are the user's configured navigation categories, not
	// fixed genre names. Empty preserves the pre-existing "all" behavior.
	Categories []string `json:"categories,omitempty"`
	// all (default) keeps the complete album queue; one plays a single track.
	TracksPerAlbum string `json:"tracks_per_album,omitempty"`
}

var RandomPlaybackProviders = map[string]bool{
	"local-library": true, "nas-library": true, "spotify": true,
	"radio": true, "podcast": true, "ard-sounds": true,
	"audible": true, "jellyfin": true, "music-assistant": true,
}

type CommunityAppsServiceSettings struct {
	Enabled bool `json:"enabled"`
}

type ServiceSettings struct {
	CommunityApps  *CommunityAppsServiceSettings `json:"community_apps,omitempty"`
	Sendspin       SendspinServiceSettings       `json:"sendspin"`
	Piano          PianoServiceSettings          `json:"piano"`
	Tonstudio      TonstudioServiceSettings      `json:"tonstudio"`
	Games          GamesServiceSettings          `json:"games"`
	ColoringBook   ColoringBookServiceSettings   `json:"coloring_book"`
	Gallery        GalleryServiceSettings        `json:"gallery"`
	RandomPlayback RandomPlaybackSettings        `json:"random_playback"`
}

type SambaSettings struct {
	Enabled   bool   `json:"enabled"`
	Mode      string `json:"mode"`
	ShareName string `json:"share_name"`
	Workgroup string `json:"workgroup"`
}

type BatteryProfile struct {
	Name     string `json:"name"`
	V100     int    `json:"v_100"`
	V75      int    `json:"v_75"`
	V50      int    `json:"v_50"`
	V25      int    `json:"v_25"`
	V0       int    `json:"v_0"`
	Warning  int    `json:"warning"`
	Shutdown int    `json:"shutdown"`
}

// OnOffShimSettings: a Pimoroni OnOff SHIM, the power board for boxes
// without a MuPiHAT. Enabled sets up its button (GPIO17) and power cut
// (GPIO4) through the system agent. Button sound, standby and long press
// are the box's general power button settings and apply to it as to a
// MuPiHAT.
type OnOffShimSettings struct {
	Enabled bool `json:"enabled"`
}

// PowerButtonSettings configures a standalone gpio-shutdown button. It never
// installs gpio-poweroff: mains-only installations have no power-cut board.
type PowerButtonSettings struct {
	Enabled bool `json:"enabled"`
	Pin     int  `json:"pin"`
}

type MuPiHATSettings struct {
	Enabled bool `json:"enabled"`
	// Revision records the MuPiHAT PCB revision for display/diagnostics.
	// "auto" means unknown/not manually confirmed -- the family (V3.x) is
	// assumed but no revision-specific behaviour depends on this today.
	// One of: auto, 3.0, 3.1, 3.2.
	Revision string `json:"revision,omitempty"`
	// AudioEnabled tracks whether the MuPiHAT/MAX98357A device-tree overlay
	// is configured (see internal/connectivity's SetMuPiHATAudio). Separate
	// from Enabled, which is about the battery/power subsystem: a box can
	// use MuPiHAT for audio only, before power management is set up.
	AudioEnabled                  bool             `json:"audio_enabled"`
	SelectedBattery               string           `json:"selected_battery"`
	BatteryIconStyle              string           `json:"battery_icon_style,omitempty"`
	CurrentLimitMA                int              `json:"current_limit_ma"`
	Profiles                      []BatteryProfile `json:"battery_profiles"`
	BatteryAlertsConfigured       bool             `json:"battery_alerts_configured,omitempty"`
	BatteryWarningEnabled         bool             `json:"battery_warning_enabled"`
	BatteryWarningPercent         int              `json:"battery_warning_percent,omitempty"`
	BatteryWarningIntervalMinutes int              `json:"battery_warning_interval_minutes,omitempty"`
	BatteryWarningSoundID         string           `json:"battery_warning_sound_id,omitempty"`
	BatteryImagePercent           int              `json:"battery_image_percent,omitempty"`
	BatteryAutoShutdownEnabled    bool             `json:"battery_auto_shutdown_enabled"`
	BatteryShutdownPercent        int              `json:"battery_shutdown_percent,omitempty"`
}

type SystemSettings struct {
	SwapPolicy          string `json:"swap_policy"`
	WaitOnlinePolicy    string `json:"wait_online_policy"`
	PerformanceMode     string `json:"performance_mode"`
	InitialTurboSeconds int    `json:"initial_turbo_seconds"`
	// SDOverclockMHz raises the microSD host clock (dtparam=sd_overclock);
	// 0 keeps the kernel default. Outside the SD card specification.
	SDOverclockMHz int `json:"sd_overclock_mhz"`
}

// RFIDSettings is the admin-configured RFID subsystem state (Phase 6).
// SelectedReaderID/SelectedReaderDevicePath/SelectedReaderName are captured
// at selection time so the admin portal can show "which reader" even if it
// is briefly unplugged (see docs "Reader Status verbunden/getrennt");
// re-detection always re-resolves the live device path by reader identity,
// this is display/reconnect metadata, never the source of truth for what
// is currently open.
type RFIDSettings struct {
	Enabled                  bool   `json:"enabled"`
	SelectedReaderID         string `json:"selected_reader_id,omitempty"`
	SelectedReaderType       string `json:"selected_reader_type,omitempty"`
	SelectedReaderDevicePath string `json:"selected_reader_device_path,omitempty"`
	SelectedReaderName       string `json:"selected_reader_name,omitempty"`
	// SelectedReaderIdentity is the stable, reboot-/renumbering-proof
	// fingerprint of the selected reader (see internal/rfid.DeviceIdentity)
	// -- SelectedReaderDevicePath alone is NOT trustworthy across reboots,
	// since the kernel is free to hand /dev/input/eventN to a different
	// device next time (see docs "RFID-Geräteidentität stabilisieren").
	// Empty on a configuration saved before this field existed; the
	// startup path falls back to SelectedReaderDevicePath exactly once in
	// that case and then persists a proper identity, see
	// internal/server's StartRFIDReaderFromSettings.
	SelectedReaderIdentity RFIDReaderIdentity `json:"selected_reader_identity,omitempty"`
	DebounceMS             int                `json:"debounce_ms"`
	// DoubleScanRestart: a second scan of the same tag within the replay
	// window starts its medium at the beginning instead of resuming it.
	DoubleScanRestart bool `json:"double_scan_restart"`
	// OpenNowPlaying requests the full touchscreen player after a successful media scan.
	OpenNowPlaying bool `json:"open_now_playing,omitempty"`
	// RemoveAction: what lifting a media card does with the playback it
	// started: "" (nothing), "pause" or "stop". Only chip readers can tell.
	RemoveAction string `json:"remove_action,omitempty"`
	// BusyPin and ResetPin: the PN5180's two GPIO lines (BCM numbers);
	// 0 means the default wiring, GPIO 25 and 23.
	BusyPin  int `json:"busy_pin,omitempty"`
	ResetPin int `json:"reset_pin,omitempty"`
}

// RFIDReaderIdentity mirrors internal/rfid.DeviceIdentity field-for-field.
// Duplicated here (rather than importing internal/rfid) so internal/store
// never depends on internal/rfid -- store stays the lowest-level package,
// matching its existing dependency direction (internal/server depends on
// both, never the reverse).
type RFIDReaderIdentity struct {
	ByID    string `json:"by_id,omitempty"`
	Name    string `json:"name,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Product string `json:"product,omitempty"`
	Phys    string `json:"phys,omitempty"`
	Uniq    string `json:"uniq,omitempty"`
}

func (i RFIDReaderIdentity) Empty() bool {
	return i == RFIDReaderIdentity{}
}

// GPIOButtonPin configures one logical hardware-button action. PullMode is
// one of "up", "down", "none"; ActiveLow inverts the pressed level (many
// buttons wired to GND read LOW when pressed with an internal pull-up).
// Pin is a BCM GPIO line number -- never hardcoded, see docs "Pins NICHT
// fest verdrahten".
type GPIOLEDSettings struct {
	Enabled   bool `json:"enabled"`
	Pin       int  `json:"pin"`
	ActiveLow bool `json:"active_low"`
}

type GPIOButtonPin struct {
	Disabled   bool            `json:"disabled,omitempty"`
	Pin        int             `json:"pin"`
	PullMode   string          `json:"pull_mode"`
	ActiveLow  bool            `json:"active_low"`
	DebounceMS int             `json:"debounce_ms"`
	LED        GPIOLEDSettings `json:"led"`
}

// ButtonSettings is the admin-configured hardware-button subsystem state
// (Phase 6). Sensible MuPiHAT-shaped defaults may be offered by the admin
// UI, but nothing here assumes MuPiHAT is present -- every pin is
// independently configurable or left unset (Pin==0 means "not configured").
type ButtonSettings struct {
	Enabled         bool            `json:"enabled"`
	PowerLED        GPIOLEDSettings `json:"power_led"`
	PlayPause       GPIOButtonPin   `json:"play_pause"`
	Previous        GPIOButtonPin   `json:"previous"`
	Next            GPIOButtonPin   `json:"next"`
	VolumeUp        GPIOButtonPin   `json:"volume_up"`
	VolumeDown      GPIOButtonPin   `json:"volume_down"`
	OutputSwitch    GPIOButtonPin   `json:"output_switch,omitempty"`
	HeadphoneDetect GPIOButtonPin   `json:"headphone_detect,omitempty"`
}

// RotarySettings configures a two-channel quadrature encoder used for
// volume. ClockPin/DataPin are BCM GPIO numbers; direction can be flipped
// without rewiring the encoder.
type RotarySettings struct {
	Enabled         bool   `json:"enabled"`
	ClockPin        int    `json:"clock_pin"`
	DataPin         int    `json:"data_pin"`
	PullMode        string `json:"pull_mode"`
	InvertDirection bool   `json:"invert_direction"`
	DebounceMS      int    `json:"debounce_ms"`
	PressPin        int    `json:"press_pin"`    // optional SW GPIO; 0 disables click
	PressAction     string `json:"press_action"` // none, standby, poweroff, play_pause, next, forward
	PressPullMode   string `json:"press_pull_mode"`
	PressDebounceMS int    `json:"press_debounce_ms"`
}

// FanSettings mirrors the proven four-step fan curve from the classic
// MuPiBox: below Temp25 the fan is off, then 25/50/75/100 percent.
type FanSettings struct {
	Enabled bool `json:"enabled"`
	Pin     int  `json:"pin"`
	Temp25  int  `json:"temp_25"`
	Temp50  int  `json:"temp_50"`
	Temp75  int  `json:"temp_75"`
	Temp100 int  `json:"temp_100"`
}

// SmartHomeSettings contains local smart-home exposure choices. The string
// mode deliberately distinguishes an existing installation that predates this
// field (empty -> enabled by normalization) from an explicit user opt-out.
type SmartHomeSettings struct {
	HomeAssistantDiscovery string `json:"home_assistant_discovery"`
}

// RemoteAccessSettings deliberately contains only an explicit opt-in.
// The official relay URL is part of the application runtime and can be
// overridden for development through MUPIBOX_REMOTE_RELAY_URL; it is not a
// user-entered URL and therefore cannot be turned into an arbitrary tunnel.
type RemoteAccessSettings struct {
	Enabled bool `json:"enabled"`
}

type BoxSettings struct {
	Language                string                        `json:"language"`
	AdminLanguage           string                        `json:"admin_language"`
	AdminLanguageAutoDetect bool                          `json:"admin_language_auto_detect,omitempty"`
	TTS                     TTSSettings                   `json:"tts"`
	Power                   PowerSettings                 `json:"power"`
	Audio                   AudioSettings                 `json:"audio"`
	Output                  OutputSettings                `json:"output"`
	Display                 DisplaySettings               `json:"display"`
	Illumination            IlluminationSettings          `json:"illumination"`
	ContentDisplay          ContentDisplaySettings        `json:"content_display"`
	WiFi                    WiFiSettings                  `json:"wifi"`
	Bluetooth               BluetoothSettings             `json:"bluetooth"`
	Providers               ProviderSettings              `json:"providers"`
	ParentalControl         ParentalControlSettings       `json:"parental_control"`
	Services                ServiceSettings               `json:"services"`
	Samba                   SambaSettings                 `json:"samba"`
	MuPiHAT                 MuPiHATSettings               `json:"mupihat"`
	OnOffShim               OnOffShimSettings             `json:"onoff_shim"`
	PowerButton             PowerButtonSettings           `json:"power_button"`
	System                  SystemSettings                `json:"system"`
	RFID                    RFIDSettings                  `json:"rfid"`
	Buttons                 ButtonSettings                `json:"buttons"`
	Rotary                  RotarySettings                `json:"rotary"`
	Fan                     FanSettings                   `json:"fan"`
	SmartHome               SmartHomeSettings             `json:"smart_home"`
	RemoteAccess            RemoteAccessSettings          `json:"remote_access"`
	Theme                   string                        `json:"theme"`
	CustomTheme             CustomThemeSettings           `json:"custom_theme"`
	ThemeNightOverrides     map[string]ThemeNightSettings `json:"theme_night_overrides,omitempty"`
	Player                  PlayerSettings                `json:"player"`
	Update                  UpdateSettings                `json:"update"`
}

// UpdateSettings configures the manifest/artifact-based install/update
// engine (internal/updater, Phase 11 Alpha-distribution round). Channel
// defaults to Auto, which always prefers Stable > Alpha > Test > Development.
// Empty/legacy ManifestSource values are normalized to the signed official
// MuPiBox release manifest. A file:// path remains supported for explicit
// local development/testing.
type UpdateSettings struct {
	Channel               string `json:"channel"`
	ManifestSource        string `json:"manifest_source"`
	AutoPromotionMigrated bool   `json:"auto_promotion_migrated,omitempty"`
}

// PlayerSettings holds the box-level, provider-neutral Player UI settings.
// Phase 11 introduced the shared seek step; Phase 14 adds the navigation mode:
// Dedicated (default, leaving the full Player stops playback) or Persistent
// (playback continues while browsing and a mini player remains available).
type PlayerSettings struct {
	SeekStepSeconds int    `json:"seek_step_seconds"`
	SeekButtons     string `json:"seek_buttons"`
	Mode            string `json:"mode"`
	MiniPlayerSize  string `json:"mini_player_size"`
	// CoverLaunchAnimation enables the optional cover-to-Player cinematic zoom.
	// Explicit "off" is preserved; legacy settings normalize to "on".
	CoverLaunchAnimation string `json:"cover_launch_animation"`
	// LocalAlbumTapMode controls the primary action on indexed local and NAS folders.
	LocalAlbumTapMode      string            `json:"local_album_tap_mode,omitempty"`
	LocalAlbumTapOverrides map[string]string `json:"local_album_tap_overrides,omitempty"`
	// TrackOrder decides the playing order inside a folder: tags (default) or
	// filename, the order MuPiBox Classic uses. Empty means tags.
	TrackOrder string `json:"track_order,omitempty"`
	// ResumePositions controls persistent checkpoints for all providers.
	// Off does not delete existing checkpoints; it hides and ignores them.
	ResumePositions string `json:"resume_positions"` // on|off, default on
	StartupResume   string `json:"startup_resume"`   // on|off, default off
	// SourceBadges optionally shows a small provider icon on media covers.
	SourceBadges string `json:"source_badges"`
	// ListeningBadges shows optional persistent finished/in-progress indicators.
	// Hiding badges never clears the independently stored listening history.
	ListeningBadges     string `json:"listening_badges"` // on|off; default off
	VisualizerStyle     string `json:"visualizer_style"`
	VisualizerIntensity string `json:"visualizer_intensity"`
	VisualizerPlacement string `json:"visualizer_placement"`
	KaraokeEnabled      bool   `json:"karaoke_enabled"`
	KaraokeSource       string `json:"karaoke_source"`
	KaraokeDisplay      string `json:"karaoke_display"`
	KaraokeShowPrevious bool   `json:"karaoke_show_previous"`
	KaraokeShowNext     bool   `json:"karaoke_show_next"`
	KaraokeCache        bool   `json:"karaoke_cache"`
}

// ValidSeekStepSeconds are the only selectable seek-step values (Phase 11
// round 3, §3: "future-selectable 5/10/15/30s").
var ValidSeekStepSeconds = map[int]bool{5: true, 10: true, 15: true, 30: true}

// ValidSeekButtonModes controls whether the optional relative ±N-second
// controls are rendered. The seek bar and underlying seek capability remain
// available when these buttons are hidden.
var ValidSeekButtonModes = map[string]bool{"on": true, "off": true}

// ValidPlayerModes implements ROADMAP.md §23/§24. Dedicated is intentionally
// the default: leaving the full Player stops audible playback and no mini
// player is shown. Persistent keeps playback alive while browsing and exposes
// the compact mini player outside the full Player.
var ValidPlayerModes = map[string]bool{"dedicated": true, "persistent": true}

// ValidMiniPlayerSizes: slim is full-width and thin; standard preserves the original bar;
// compact is a short floating control in the lower-right corner.
var ValidMiniPlayerSizes = map[string]bool{"slim": true, "standard": true, "compact": true}
var ValidCoverLaunchAnimations = map[string]bool{"on": true, "off": true}
var ValidSourceBadges = map[string]bool{"on": true, "off": true}

// Phase 14 §23.0a: optional Player visualization. "auto" lets the active
// theme choose its preferred visual language while every concrete style can
// still be selected explicitly. Off remains the backwards-compatible default.
var ValidPlayerVisualizerStyles = map[string]bool{
	"off": true, "auto": true, "bars": true, "wave": true, "dots": true, "pulse": true,
	"retro-peak": true, "mirror-spectrum": true, "fog": true, "fireflies": true, "aurora": true, "particle-orb": true,
}

var ValidPlayerVisualizerIntensities = map[string]bool{
	"calm": true, "normal": true, "lively": true,
}

var ValidPlayerVisualizerPlacements = map[string]bool{
	"full": true, "cover": true, "controls": true,
}

var ValidKaraokeSources = map[string]bool{
	"auto": true, "local": true, "lrclib": true,
}

var ValidKaraokeDisplays = map[string]bool{
	"ball": true, "word": true, "line": true,
}

type Navigation struct {
	Categories []Category `json:"categories"`
}
type Category struct {
	ID       string            `json:"id"`
	Labels   map[string]string `json:"labels"`
	Rows     []Row             `json:"rows,omitempty"`
	SortMode string            `json:"sort_mode,omitempty"`
	// FlattenChildren is Phase 44's opt-in presentation flag. It is only
	// acted on by the Home API when this category resolves to exactly one
	// browsable parent medium; every other shape falls back to the normal
	// parent card/row without changing stored content.
	FlattenChildren bool `json:"flatten_children,omitempty"`
}
type Row struct {
	ID                    string            `json:"id"`
	Labels                map[string]string `json:"labels"`
	Provider              string            `json:"provider"`
	SourceType            string            `json:"source_type,omitempty"`
	SourceRef             string            `json:"source_ref,omitempty"`
	OfflineCacheMode      string            `json:"offline_cache_mode,omitempty"`
	ChildOfflineDownloads bool              `json:"child_offline_downloads,omitempty"`
	// SortMode orders this row's resolved items for display -- see
	// ValidSortModes. Empty is treated as "manual" throughout (LoadNavigation
	// never returns an empty string; SaveNavigation accepts it as shorthand
	// for "manual" so existing callers that never set the field keep working
	// unchanged).
	SortMode string `json:"sort_mode,omitempty"`
	// DisplayMode optionally overrides the box-wide intermediate-view layout
	// for this configured medium only. Empty/"inherit" keeps the global
	// content_display.mode; an explicit mode uses the same three layouts.
	DisplayMode string `json:"display_mode,omitempty"`
	// Collection groups this row's resolved provider items behind one named
	// card. When false, Labels are metadata only and must not affect the
	// child-facing presentation, sorting or speech of the resolved items.
	Collection bool `json:"collection,omitempty"`
}

type Progress struct {
	Provider     string    `json:"provider"`
	AccountID    string    `json:"account_id,omitempty"`
	MediaID      string    `json:"media_id"`
	PositionMS   int64     `json:"position_ms"`
	DurationMS   int64     `json:"duration_ms"`
	ContextID    string    `json:"context_id,omitempty"`
	ItemIndex    int       `json:"item_index,omitempty"`
	Completed    bool      `json:"completed"`
	Title        string    `json:"title,omitempty"`
	Subtitle     string    `json:"subtitle,omitempty"`
	Cover        string    `json:"cover,omitempty"`
	ContextTitle string    `json:"context_title,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is required")
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: path}
	if err = s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }

// ChangeCount returns SQLite's total_changes() for the store's single
// connection minus the quiet bookkeeping writes (execQuiet): it grows with
// every other row this process inserts, updates or deletes, so a caller can
// cheaply tell whether anything was written since it last looked (the Home
// cache). It restarts after a reconnect, so callers treat any difference,
// not only an increase, as a change.
func (s *Store) ChangeCount() (int64, error) {
	var n int64
	err := s.db.QueryRow(`SELECT total_changes()`).Scan(&n)
	return n - s.quietChanges.Load(), err
}

// execQuiet runs a write that must not count as a content change. Playback
// checkpoints are written every 10 s during playback; counting them rebuilt
// the whole Home payload that often (audit FINDING-016). The Resume row they
// feed follows within the Home cache's maximum age instead.
func (s *Store) execQuiet(query string, args ...any) (sql.Result, error) {
	res, err := s.db.Exec(query, args...)
	s.countQuiet(res)
	return res, err
}

func (s *Store) countQuiet(res sql.Result) {
	if res == nil {
		return
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		s.quietChanges.Add(n)
	}
}

func (s *Store) Snapshot(target string) error {
	if strings.TrimSpace(target) == "" {
		return errors.New("snapshot target is required")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		return errors.New("snapshot target already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(FULL)`); err != nil {
		return fmt.Errorf("checkpoint database: %w", err)
	}
	if _, err := s.db.Exec(`VACUUM INTO ?`, target); err != nil {
		return fmt.Errorf("create database snapshot: %w", err)
	}
	return nil
}

// restoreTable is one user-data table a backup restore replaces.
type restoreTable struct {
	name string
	// required tables exist since migration 1; a backup without them is
	// not a MuPiBox database. Optional tables came with later migrations:
	// an older backup that lacks one leaves today's rows alone.
	required bool
	// passes splits the copy of self-referencing tables so parent rows are
	// inserted before their children.
	passes []string
}

// restoreTables lists, in insert order, every table whose rows are user
// data or configuration. Rows are copied with all columns the backup and
// the current schema share, so columns added by later migrations survive a
// restore and older backups fall back to the column defaults.
var restoreTables = []restoreTable{
	{name: "settings", required: true},
	{name: "navigation_nodes", required: true, passes: []string{"parent_id IS NULL", "parent_id IS NOT NULL"}},
	{name: "navigation_labels", required: true},
	{name: "playback_progress", required: true},
	{name: "listening_history"},
	{name: "listening_overrides"},
	{name: "listening_album_completions"},
	{name: "media_favorites"},
	{name: "spotify_content_items"},
	{name: "spotify_artist_album_exclusions"},
	{name: "radio_stations"},
	{name: "external_content_items"},
	{name: "audiobookshelf_content_items"},
	{name: "rfid_bindings"},
	{name: "rfid_bindings_extra"},
	{name: "rfid_images"},
	{name: "rfid_oled_images"},
	{name: "rfid_reward_cards"},
	{name: "battery_samples"}, // local battery history travels with database backup
}

// restoreSkippedTables are regenerable caches or bookkeeping that a restore
// deliberately keeps from the running box. TestRestoreClassifiesEveryTable
// fails when a migration adds a table that appears in neither list.
var restoreSkippedTables = map[string]string{
	"schema_migrations":       "migration bookkeeping of the running schema",
	"rfid_reward_redemptions": "immutable consumed-reward ledger; never reset by restoring an older snapshot",
	"admin_sessions":          "temporary authenticated sessions; never restore from backups",
	"audible_cloud_positions": "Audible sync bookkeeping; cleared when progress is restored so restored checkpoints are never pushed as new",
	"sqlite_sequence":         "SQLite internal",
	"spotify_metadata_cache":  "catalog entries restored/merged from Spotify backups; rate limits and private keys retained locally",
	"tts_cache":               "re-rendered speech",
	"tts_generations":         "re-rendered speech",
	"tts_jobs":                "re-rendered speech",
	"tts_state":               "re-rendered speech",
	"tts_voices":              "synced from the installed voice files",
}

func quoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func (s *Store) tableColumns(schema, table string) ([]string, error) {
	rows, err := s.db.Query(fmt.Sprintf(`PRAGMA %s.table_info(%s)`, schema, quoteIdentifier(table)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var columns []string
	for rows.Next() {
		var cid, notNull, pk int
		var name, columnType string
		var defaultValue any
		if err = rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	return columns, rows.Err()
}

// portableContentTables are the only database tables that travel with a
// contents-only backup. Never include account tokens, device configuration,
// listening history, RFID mappings or administrative sessions here.
var portableContentTables = map[string]bool{
	"navigation_nodes": true, "navigation_labels": true,
	"spotify_content_items": true, "spotify_artist_album_exclusions": true,
	"radio_stations": true, "external_content_items": true,
	"audiobookshelf_content_items": true,
	"media_favorites":              true,
	// Keep fetched Spotify album/artist listings so another box can render
	// selected releases without immediately crawling the Spotify Web API.
	"spotify_metadata_cache": true,
}

// Only catalog metadata crosses devices. The same SQLite table also holds
// local Spotify rate-limit windows, request quotas and metadata-source
// preferences, none of which may be imported from a different box.
var portableSpotifyCacheTypes = map[string]bool{
	"artist-crawl": true, "artist-ctx-albums": true, "artist-albums": true,
	"album-tracks": true, "playlist-tracks": true, "show-episodes": true,
	"show-episodes-progress": true, "meta:artist": true,
	"meta:album": true, "meta:playlist": true, "meta:show": true,
	"meta:track": true, "search": true,
}

func portableSpotifyCacheFilter() string {
	keys := make([]string, 0, len(portableSpotifyCacheTypes))
	for k := range portableSpotifyCacheTypes {
		keys = append(keys, "'"+k+"'")
	}
	sort.Strings(keys)
	return "provider_type IN (" + strings.Join(keys, ",") + ")"
}

// SnapshotContentOnly strips every non-allowlisted table from a snapshot,
// then VACUUMs it to erase freed pages (including former credentials).
func (s *Store) SnapshotContentOnly(target string) error {
	if err := s.Snapshot(target); err != nil {
		return err
	}
	db, err := sql.Open("sqlite3", target)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA foreign_keys=OFF"); err != nil {
		return err
	}
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return err
	}
	var erase []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			break
		}
		if !portableContentTables[name] && name != "schema_migrations" {
			erase = append(erase, name)
		}
	}
	if nextErr := rows.Err(); err == nil {
		err = nextErr
	}
	rows.Close()
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, name := range erase {
		if _, err = tx.Exec("DELETE FROM " + quoteIdentifier(name)); err != nil {
			tx.Rollback()
			return fmt.Errorf("sanitize contents backup %s: %w", name, err)
		}
	}
	if _, err = tx.Exec("DELETE FROM spotify_metadata_cache WHERE NOT (" + portableSpotifyCacheFilter() + ")"); err != nil {
		tx.Rollback()
		return fmt.Errorf("sanitize portable Spotify metadata: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// VACUUM wipes deleted record bytes; merely deleting settings leaves
	// access tokens recoverable from unused SQLite pages.
	_, err = db.Exec("VACUUM")
	return err
}

func (s *Store) RestoreContentSnapshot(source string) error {
	return s.restoreSnapshotTables(source, true)
}

func (s *Store) RestoreSnapshot(source string) error {
	return s.restoreSnapshotTables(source, false)
}

func (s *Store) restoreSnapshotTables(source string, contentsOnly bool) error {
	if !contentsOnly {
		s.boxSettingsWriteMu.Lock()
		defer s.boxSettingsWriteMu.Unlock()
	}
	if strings.TrimSpace(source) == "" {
		return errors.New("snapshot source is required")
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("snapshot source is not a regular file")
	}
	if _, err = s.db.Exec(`ATTACH DATABASE ? AS backup`, source); err != nil {
		return fmt.Errorf("open backup database: %w", err)
	}
	defer s.db.Exec(`DETACH DATABASE backup`)
	var integrity string
	if err = s.db.QueryRow(`PRAGMA backup.integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		if err == nil {
			err = fmt.Errorf("integrity result: %s", integrity)
		}
		return fmt.Errorf("invalid backup database: %w", err)
	}

	// All schema inspection happens BEFORE tx.Begin(): the store's *sql.DB
	// has SetMaxOpenConns(1), so a query outside the transaction while it
	// holds the only connection would block forever.
	type tableCopy struct {
		restoreTable
		columns string
	}
	var copies []tableCopy
	// Spotify catalog entries are needed by both portable AND full imports:
	// Soloist album Resume needs album-tracks; the artist's Load More state
	// needs artist-crawl. The cache's rate-limit/auth keys are never copied.
	tables := append(append([]restoreTable(nil), restoreTables...), restoreTable{name: "spotify_metadata_cache"})
	for _, table := range tables {
		if contentsOnly && !portableContentTables[table.name] {
			continue
		}
		backupColumns, err := s.tableColumns("backup", table.name)
		if err != nil {
			return fmt.Errorf("inspect backup table %s: %w", table.name, err)
		}
		if len(backupColumns) == 0 {
			if table.required {
				return fmt.Errorf("invalid backup database: missing table %s", table.name)
			}
			continue
		}
		currentColumns, err := s.tableColumns("main", table.name)
		if err != nil {
			return fmt.Errorf("inspect table %s: %w", table.name, err)
		}
		inBackup := make(map[string]bool, len(backupColumns))
		for _, column := range backupColumns {
			inBackup[column] = true
		}
		var shared []string
		for _, column := range currentColumns {
			if inBackup[column] {
				shared = append(shared, quoteIdentifier(column))
			}
		}
		copies = append(copies, tableCopy{restoreTable: table, columns: strings.Join(shared, ",")})
	}

	if !contentsOnly {
		defer s.invalidateBoxSettingsCache()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var spotifyPolicy ProviderSettings
	if !contentsOnly {
		spotifyPolicy, err = readSpotifySettings(context.Background(), tx)
		if err != nil {
			return fmt.Errorf("read local Spotify settings: %w", err)
		}
	}
	for _, table := range copies {
		if table.name != "playback_progress" {
			continue
		}
		// Restored checkpoints are older than what Audible holds. Without
		// this, every restored position would differ from the last known
		// cloud position and be pushed to the account as new progress.
		if _, err = tx.Exec(`DELETE FROM audible_cloud_positions`); err != nil {
			return fmt.Errorf("restore database: %w", err)
		}
	}
	// Delete children before parents, then insert parents before children.
	for i := len(copies) - 1; i >= 0; i-- {
		// Catalog metadata is merged: importing should not erase this box's
		// device-specific rate-limit/usage cache or its own unused catalog.
		if copies[i].name == "spotify_metadata_cache" {
			continue
		}
		statement := `DELETE FROM ` + quoteIdentifier(copies[i].name)
		if copies[i].name == "settings" && !contentsOnly {
			// The box ID belongs to the target installation, not the backup.
			statement += ` WHERE key != 'box.id'`
		}
		if _, err = tx.Exec(statement); err != nil {
			return fmt.Errorf("restore database: %w", err)
		}
	}
	for _, table := range copies {
		if table.name == "spotify_metadata_cache" {
			statement := fmt.Sprintf("INSERT OR REPLACE INTO %s(%s) SELECT %s FROM backup.%s WHERE %s",
				quoteIdentifier(table.name), table.columns, table.columns, quoteIdentifier(table.name), portableSpotifyCacheFilter())
			if _, err = tx.Exec(statement); err != nil {
				return fmt.Errorf("restore portable Spotify metadata: %w", err)
			}
			continue
		}
		passes := table.passes
		if len(passes) == 0 {
			passes = []string{"1"}
		}
		for _, where := range passes {
			if table.name == "settings" && !contentsOnly {
				// Never import the source box's Home Assistant identity.
				where = "(" + where + ") AND key != 'box.id'"
			}
			statement := fmt.Sprintf(`INSERT INTO %s(%s) SELECT %s FROM backup.%s WHERE %s`,
				quoteIdentifier(table.name), table.columns, table.columns, quoteIdentifier(table.name), where)
			if _, err = tx.Exec(statement); err != nil {
				return fmt.Errorf("restore database: %w", err)
			}
		}
	}
	if !contentsOnly {
		// Consent is specific to the target installation. Import the source
		// settings while retaining the target's Spotify consent and enablement.
		_, err = tx.Exec(`UPDATE settings SET value=json_set(value, '$.providers.spotify.enabled', json(?),
			'$.providers.spotify.terms_accepted', json(?)) WHERE key='box.settings'`,
			strconv.FormatBool(spotifyPolicy.Spotify.Enabled), strconv.FormatBool(spotifyPolicy.Spotify.TermsAccepted))
		if err != nil {
			return fmt.Errorf("restore local Spotify settings: %w", err)
		}
	}
	return tx.Commit()
}

// SchemaVersion is the newest schema_migrations version this build creates.
// Bump it together with every new migration (TestSchemaVersionMatchesMigrations).
const SchemaVersion = 29

// ErrSchemaTooNew reports a database created by a newer MuPiBox version.
var ErrSchemaTooNew = errors.New("database was created by a newer MuPiBox version")

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var version int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`).Scan(&version); err != nil {
		return err
	}
	// Audit E4: a database written by a newer MuPiBox (higher schema
	// version) is refused before anything is changed. An older release --
	// reached by an explicit downgrade or a version-history install -- must
	// never run its migrations, normalizations or writes against a schema it
	// does not know; the updater's health check then rolls back instead.
	if version > SchemaVersion {
		return fmt.Errorf("%w: database schema %d, this version supports up to %d; install the newer MuPiBox version again or restore a backup made with this version", ErrSchemaTooNew, version, SchemaVersion)
	}
	if version < 1 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			`CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at TEXT NOT NULL)`,
			`CREATE TABLE navigation_nodes(
     id TEXT PRIMARY KEY,
     parent_id TEXT REFERENCES navigation_nodes(id) ON DELETE CASCADE,
     node_type TEXT NOT NULL CHECK(node_type IN ('category','row')),
     sort_order INTEGER NOT NULL,
     enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
     provider TEXT NOT NULL DEFAULT ''
   )`,
			`CREATE INDEX navigation_parent_sort ON navigation_nodes(parent_id,sort_order)`,
			`CREATE TABLE navigation_labels(
     node_id TEXT NOT NULL REFERENCES navigation_nodes(id) ON DELETE CASCADE,
     language TEXT NOT NULL,
     label TEXT NOT NULL,
     PRIMARY KEY(node_id,language)
   )`,
			`CREATE TABLE playback_progress(
     provider TEXT NOT NULL,
     account_id TEXT NOT NULL DEFAULT '',
     media_id TEXT NOT NULL,
     position_ms INTEGER NOT NULL CHECK(position_ms>=0),
     duration_ms INTEGER NOT NULL CHECK(duration_ms>=0),
     context_id TEXT NOT NULL DEFAULT '',
     item_index INTEGER NOT NULL DEFAULT 0,
     completed INTEGER NOT NULL DEFAULT 0 CHECK(completed IN (0,1)),
     updated_at TEXT NOT NULL,
     PRIMARY KEY(provider,account_id,media_id)
   )`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 1: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(1,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 1
	}
	if version < 2 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`ALTER TABLE navigation_nodes ADD COLUMN source_type TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("migration 2 source_type: %w", err)
		}
		if _, err = tx.Exec(`ALTER TABLE navigation_nodes ADD COLUMN source_ref TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("migration 2 source_ref: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(2,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 2
	}
	if version < 3 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			`CREATE TABLE tts_voices(
     id TEXT PRIMARY KEY,
     engine TEXT NOT NULL,
     language TEXT NOT NULL,
     voice_family TEXT NOT NULL,
     quality TEXT NOT NULL,
     display_name TEXT NOT NULL,
     model_path TEXT NOT NULL,
     config_path TEXT NOT NULL,
     license TEXT NOT NULL,
     source_url TEXT NOT NULL,
     speaker_id INTEGER,
     available INTEGER NOT NULL DEFAULT 1 CHECK(available IN (0,1)),
     installed_at TEXT NOT NULL
   )`,
			`CREATE INDEX tts_voices_language ON tts_voices(language)`,
			`CREATE TABLE tts_generations(
     id INTEGER PRIMARY KEY AUTOINCREMENT,
     language TEXT NOT NULL,
     voice_id TEXT NOT NULL,
     engine TEXT NOT NULL,
     engine_version TEXT NOT NULL,
     voice_settings TEXT NOT NULL,
     background_cpu_percent INTEGER NOT NULL,
     status TEXT NOT NULL CHECK(status IN ('building','active','stale','purging')),
     created_at TEXT NOT NULL,
     activated_at TEXT NOT NULL DEFAULT ''
   )`,
			`CREATE INDEX tts_generations_status ON tts_generations(status)`,
			`CREATE TABLE tts_state(
     id INTEGER PRIMARY KEY CHECK(id=1),
     current_generation_id INTEGER REFERENCES tts_generations(id)
   )`,
			`CREATE TABLE tts_cache(
     generation_id INTEGER NOT NULL REFERENCES tts_generations(id) ON DELETE CASCADE,
     text_hash TEXT NOT NULL,
     file_path TEXT NOT NULL,
     duration_ms INTEGER NOT NULL DEFAULT 0,
     created_at TEXT NOT NULL,
     PRIMARY KEY(generation_id,text_hash)
   )`,
			`CREATE TABLE tts_jobs(
     id INTEGER PRIMARY KEY AUTOINCREMENT,
     generation_id INTEGER NOT NULL REFERENCES tts_generations(id) ON DELETE CASCADE,
     priority TEXT NOT NULL CHECK(priority IN ('high','normal','low')),
     source_type TEXT NOT NULL,
     source_ref TEXT NOT NULL DEFAULT '',
     normalized_text TEXT NOT NULL,
     text_hash TEXT NOT NULL,
     status TEXT NOT NULL CHECK(status IN ('pending','running','done','error')) DEFAULT 'pending',
     attempts INTEGER NOT NULL DEFAULT 0,
     last_error TEXT NOT NULL DEFAULT '',
     created_at TEXT NOT NULL,
     updated_at TEXT NOT NULL,
     UNIQUE(generation_id,text_hash)
   )`,
			`CREATE INDEX tts_jobs_dequeue ON tts_jobs(generation_id,status,priority)`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 3: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(3,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 3
	}
	if version < 4 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			// row_id intentionally has no FOREIGN KEY/CASCADE to
			// navigation_nodes: SaveNavigation unconditionally deletes and
			// reinserts the whole navigation_nodes table on every save (see
			// SaveNavigation below), and PRAGMA foreign_keys=ON is active --
			// a cascade here would silently wipe every Spotify content
			// binding on any unrelated navigation edit. A row_id that no
			// longer exists in navigation_nodes simply never surfaces in
			// Home() again, which is the correct, safe failure mode.
			`CREATE TABLE spotify_content_items(
     id TEXT PRIMARY KEY,
     row_id TEXT NOT NULL,
     provider_type TEXT NOT NULL CHECK(provider_type IN ('artist','album','playlist','track')),
     provider_id TEXT NOT NULL,
     provider_uri TEXT NOT NULL,
     provider_name TEXT NOT NULL,
     display_name TEXT NOT NULL,
     sort_order INTEGER NOT NULL DEFAULT 0,
     created_at TEXT NOT NULL
   )`,
			`CREATE INDEX spotify_content_items_row ON spotify_content_items(row_id,sort_order)`,
			`CREATE TABLE spotify_metadata_cache(
     provider_type TEXT NOT NULL,
     provider_id TEXT NOT NULL,
     json_data TEXT NOT NULL,
     fetched_at TEXT NOT NULL,
     expires_at TEXT NOT NULL,
     PRIMARY KEY(provider_type,provider_id)
   )`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 4: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(4,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 5 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			// tag_uid is UNIQUE, not (reader_id,tag_uid): the same physical
			// card must resolve to exactly one target regardless of which
			// reader read it (see docs "Dieselbe Karte darf nicht
			// versehentlich mehrere widersprüchliche Ziele auslösen").
			// reader_id is metadata about which reader taught the binding,
			// not part of its identity, so it has no FK/CASCADE -- a reader
			// being removed/reconfigured must never silently delete
			// bindings a family has already set up.
			`CREATE TABLE rfid_bindings(
     id TEXT PRIMARY KEY,
     reader_id TEXT,
     tag_uid TEXT NOT NULL UNIQUE,
     target_type TEXT NOT NULL CHECK(target_type IN ('local-folder','navigation-row','spotify-artist','spotify-album','spotify-playlist')),
     target_id TEXT NOT NULL,
     created_at TEXT NOT NULL,
     updated_at TEXT NOT NULL
   )`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 5: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(5,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 6 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			// artwork_url is the remote cover Spotify reported at add/resolve
			// time (kept even if the local cache is later cleared/fails, so a
			// re-download always has a source); artwork_cache_path is the
			// locally-servable path (see internal/artwork and GET
			// /api/artwork/{file}) once cached, empty until then -- a client
			// falls back to artwork_url or a placeholder, never to nothing.
			`ALTER TABLE spotify_content_items ADD COLUMN artwork_url TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE spotify_content_items ADD COLUMN artwork_cache_path TEXT NOT NULL DEFAULT ''`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 6: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(6,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 7 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			// Deliberately its own table rather than folded into
			// spotify_content_items: with exactly two providers so far, a
			// shared "provider content item" table/type is not yet worth the
			// migration risk (see docs/architecture.md's provider model
			// note) -- this mirrors spotify_content_items' shape and its
			// "row_id has no FK/CASCADE to navigation_nodes" reasoning
			// above (SaveNavigation always deletes+reinserts
			// navigation_nodes; a cascade here would wipe every station on
			// any unrelated navigation edit).
			`CREATE TABLE radio_stations(
     id TEXT PRIMARY KEY,
     row_id TEXT NOT NULL,
     name TEXT NOT NULL,
     display_name TEXT NOT NULL,
     stream_url TEXT NOT NULL,
     sort_order INTEGER NOT NULL DEFAULT 0,
     created_at TEXT NOT NULL,
     artwork_url TEXT NOT NULL DEFAULT '',
     artwork_cache_path TEXT NOT NULL DEFAULT ''
   )`,
			`CREATE INDEX radio_stations_row ON radio_stations(row_id,sort_order)`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 7: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(7,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 8 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// SQLite cannot ALTER a CHECK constraint in place, so widening
		// rfid_bindings.target_type to also allow 'radio-station' (added by
		// migration 7's radio_stations table, but the CHECK from migration 5
		// predates it and was never updated) requires the standard
		// recreate-copy-rename dance. BindableRFIDTargetType/store/rfid.go's
		// Go-level validation already allowed "radio-station" -- without
		// this migration, CreateRFIDBinding for a radio station would still
		// fail with a CHECK constraint error at the SQLite layer.
		statements := []string{
			`CREATE TABLE rfid_bindings_new(
     id TEXT PRIMARY KEY,
     reader_id TEXT,
     tag_uid TEXT NOT NULL UNIQUE,
     target_type TEXT NOT NULL CHECK(target_type IN ('local-folder','navigation-row','spotify-artist','spotify-album','spotify-playlist','radio-station')),
     target_id TEXT NOT NULL,
     created_at TEXT NOT NULL,
     updated_at TEXT NOT NULL
   )`,
			`INSERT INTO rfid_bindings_new SELECT id,reader_id,tag_uid,target_type,target_id,created_at,updated_at FROM rfid_bindings`,
			`DROP TABLE rfid_bindings`,
			`ALTER TABLE rfid_bindings_new RENAME TO rfid_bindings`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 8: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(8,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 9 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Phase 10 (Navigation/Category/Media Flow, see ROADMAP.md): a row's
		// display order used to be exclusively the admin-defined manual
		// sort_order. sort_mode lets a row instead be rendered
		// alphabetically or by add-date, computed at read time in
		// internal/server (see Home()'s sortHomeItems) -- sort_order itself
		// is untouched and remains the "manual" ordering. Defaulting every
		// existing row to 'manual' is deliberate: it is the only value that
		// reproduces today's exact, already-accepted display order for
		// every box upgrading through this migration, never silently
		// reordering a running installation's home screen.
		if _, err = tx.Exec(`ALTER TABLE navigation_nodes ADD COLUMN sort_mode TEXT NOT NULL DEFAULT 'manual'`); err != nil {
			return fmt.Errorf("migration 9: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(9,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 9
	}
	if version < 10 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Provider-neutral resume metadata. Local playback can leave these
		// fields empty because its library remains the source of truth;
		// remote providers such as Spotify need enough persisted display
		// metadata to render a useful resume tile after a restart without
		// making a synchronous network request from Home().
		statements := []string{
			`ALTER TABLE playback_progress ADD COLUMN title TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE playback_progress ADD COLUMN subtitle TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE playback_progress ADD COLUMN cover TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE playback_progress ADD COLUMN context_title TEXT NOT NULL DEFAULT ''`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 10: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(10,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 10
	}
	if version < 11 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Phase 44 is explicitly opt-in. Existing installations must keep
		// rendering the same parent cards after upgrade, so every existing
		// category defaults to false.
		if _, err = tx.Exec(`ALTER TABLE navigation_nodes ADD COLUMN flatten_children INTEGER NOT NULL DEFAULT 0 CHECK(flatten_children IN (0,1))`); err != nil {
			return fmt.Errorf("migration 11 flatten_children: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(11,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 11
	}
	if version < 12 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// ARD Sounds episodes are stable, directly playable URNs and may be
		// assigned to RFID cards. Widen SQLite's target_type CHECK in lockstep
		// with store.BindableRFIDTargetType instead of relying on Go validation
		// alone.
		statements := []string{
			`CREATE TABLE rfid_bindings_new(
     id TEXT PRIMARY KEY,
     reader_id TEXT,
     tag_uid TEXT NOT NULL UNIQUE,
     target_type TEXT NOT NULL CHECK(target_type IN ('local-folder','navigation-row','spotify-artist','spotify-album','spotify-playlist','radio-station','ard-sounds-episode')),
     target_id TEXT NOT NULL,
     created_at TEXT NOT NULL,
     updated_at TEXT NOT NULL
   )`,
			`INSERT INTO rfid_bindings_new SELECT id,reader_id,tag_uid,target_type,target_id,created_at,updated_at FROM rfid_bindings`,
			`DROP TABLE rfid_bindings`,
			`ALTER TABLE rfid_bindings_new RENAME TO rfid_bindings`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 12: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(12,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 12
	}
	if version < 13 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			`ALTER TABLE navigation_nodes ADD COLUMN offline_cache_mode TEXT NOT NULL DEFAULT 'off'`,
			`ALTER TABLE navigation_nodes ADD COLUMN child_offline_downloads INTEGER NOT NULL DEFAULT 0 CHECK(child_offline_downloads IN (0,1))`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 13 podcast offline settings: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(13,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 13
	}
	if version < 14 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`ALTER TABLE navigation_nodes ADD COLUMN display_mode TEXT NOT NULL DEFAULT 'inherit' CHECK(display_mode IN ('inherit','vertical','horizontal','coverflow'))`); err != nil {
			return fmt.Errorf("migration 14 media display mode: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(14,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 14
	}
	if version < 15 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			`CREATE TABLE external_content_items(
     id TEXT PRIMARY KEY,
     row_id TEXT NOT NULL,
     provider TEXT NOT NULL CHECK(provider IN ('music-assistant','jellyfin')),
     media_type TEXT NOT NULL,
     provider_id TEXT NOT NULL,
     provider_uri TEXT NOT NULL,
     source TEXT NOT NULL DEFAULT '',
     name TEXT NOT NULL,
     subtitle TEXT NOT NULL DEFAULT '',
     sort_order INTEGER NOT NULL DEFAULT 0,
     created_at TEXT NOT NULL,
     artwork_url TEXT NOT NULL DEFAULT '',
     artwork_cache_path TEXT NOT NULL DEFAULT '',
     UNIQUE(row_id,provider,provider_uri)
   )`,
			`CREATE INDEX external_content_items_row ON external_content_items(row_id,sort_order)`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 15 external media content: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(15,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 15
	}
	if version < 16 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Category-level sorting did not exist before migration 16. Every
		// category therefore carried the implementation's hard-coded
		// "manual" value rather than an explicit user choice. The new default
		// is alphabetical A -> Z, so migrate those legacy placeholders once.
		if _, err = tx.Exec(`UPDATE navigation_nodes SET sort_mode='alpha_asc' WHERE node_type='category' AND (sort_mode='' OR sort_mode='manual')`); err != nil {
			return fmt.Errorf("migration 16 category sort default: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(16,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		version = 16
	}
	if version < 17 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`ALTER TABLE navigation_nodes ADD COLUMN collection INTEGER NOT NULL DEFAULT 0 CHECK(collection IN (0,1))`); err != nil {
			return fmt.Errorf("migration 17 media collection flag: %w", err)
		}
		// Audible already had a provider-specific multi-book "collection"
		// mode before the generic row collection existed. Preserve that
		// existing user intent across the migration; newly created rows still
		// default to collection=0 and opt in through the generic checkbox.
		if _, err = tx.Exec(`UPDATE navigation_nodes SET collection=1 WHERE node_type='row' AND provider='audible' AND source_type='collection'`); err != nil {
			return fmt.Errorf("migration 17 preserve audible collections: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(17,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 18 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Spotify Shows are first-class browsable content. SQLite's original
		// provider_type CHECK predates them, so widen it without changing any
		// existing row IDs, sort order, artwork or user-visible names.
		statements := []string{
			`CREATE TABLE spotify_content_items_new(
     id TEXT PRIMARY KEY,
     row_id TEXT NOT NULL,
     provider_type TEXT NOT NULL CHECK(provider_type IN ('artist','album','playlist','show','track')),
     provider_id TEXT NOT NULL,
     provider_uri TEXT NOT NULL,
     provider_name TEXT NOT NULL,
     display_name TEXT NOT NULL,
     sort_order INTEGER NOT NULL DEFAULT 0,
     created_at TEXT NOT NULL,
     artwork_url TEXT NOT NULL DEFAULT '',
     artwork_cache_path TEXT NOT NULL DEFAULT ''
   )`,
			`INSERT INTO spotify_content_items_new(id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path)
SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path FROM spotify_content_items`,
			`DROP TABLE spotify_content_items`,
			`ALTER TABLE spotify_content_items_new RENAME TO spotify_content_items`,
			`CREATE INDEX spotify_content_items_row ON spotify_content_items(row_id,sort_order)`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 18 spotify shows: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(18,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 19 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS battery_samples (
            timestamp INTEGER PRIMARY KEY,
            percent INTEGER,
            voltage_mv INTEGER,
            current_ma INTEGER,
            temperature_c REAL,
            charging INTEGER NOT NULL,
            external_power INTEGER NOT NULL,
            battery_present INTEGER NOT NULL,
            charger_state TEXT NOT NULL DEFAULT ''
        )`); err != nil {
			return fmt.Errorf("migration 19 battery history: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(19,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 20 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Operating state and CPU load per battery sample (Phase 45b); rows
		// recorded before stay NULL = unknown.
		existing := map[string]bool{}
		rows, err := tx.Query(`PRAGMA table_info(battery_samples)`)
		if err != nil {
			return fmt.Errorf("migration 20 battery power state: %w", err)
		}
		for rows.Next() {
			var cid, notNull, pk int
			var name, colType string
			var dflt sql.NullString
			if err = rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				rows.Close()
				return fmt.Errorf("migration 20 battery power state: %w", err)
			}
			existing[name] = true
		}
		rows.Close()
		for _, column := range []struct{ name, stmt string }{
			{"power_state", `ALTER TABLE battery_samples ADD COLUMN power_state TEXT`},
			{"cpu_percent", `ALTER TABLE battery_samples ADD COLUMN cpu_percent REAL`},
		} {
			if existing[column.name] {
				continue
			}
			if _, err = tx.Exec(column.stmt); err != nil {
				return fmt.Errorf("migration 20 battery power state: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(20,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 21 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// SQLite CHECK cannot be altered in place; preserve existing RFID card rows.
		statements := []string{
			`CREATE TABLE rfid_bindings_new(
     id TEXT PRIMARY KEY,
     reader_id TEXT,
     tag_uid TEXT NOT NULL UNIQUE,
     target_type TEXT NOT NULL CHECK(target_type IN ('local-folder','navigation-row','spotify-artist','spotify-album','spotify-playlist','radio-station','ard-sounds-episode','audible-book')),
     target_id TEXT NOT NULL,
     created_at TEXT NOT NULL,
     updated_at TEXT NOT NULL
   )`,
			`INSERT INTO rfid_bindings_new SELECT id,reader_id,tag_uid,target_type,target_id,created_at,updated_at FROM rfid_bindings`,
			`DROP TABLE rfid_bindings`,
			`ALTER TABLE rfid_bindings_new RENAME TO rfid_bindings`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 21 Audible RFID: %w", err)
			}
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(21,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 22 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Persist only keyed digests of opaque session cookies, never the
		// cookie itself. Sessions expire after 12 hours and survive a normal
		// backend restart without granting access to a copied database.
		if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS admin_sessions (
			token_digest TEXT PRIMARY KEY,
			expires_at INTEGER NOT NULL
		)`); err != nil {
			return fmt.Errorf("migration 22 admin sessions: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(22,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}

	// Reward cards and their immutable redemption ledger. Existing RFID rows
	// retain their UIDs/IDs; CHECK constraints require a table rebuild.
	if version < 23 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			`CREATE TABLE rfid_bindings_reward_new(
			 id TEXT PRIMARY KEY, reader_id TEXT, tag_uid TEXT NOT NULL UNIQUE,
			 target_type TEXT NOT NULL CHECK(target_type IN
			 ('local-folder','navigation-row','spotify-artist','spotify-album',
			  'spotify-playlist','radio-station','ard-sounds-episode','audible-book',
			  'player-action','reward-daily-time')),
			 target_id TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
			`INSERT INTO rfid_bindings_reward_new
			 SELECT id,reader_id,tag_uid,target_type,target_id,created_at,updated_at FROM rfid_bindings`,
			`DROP TABLE rfid_bindings`,
			`ALTER TABLE rfid_bindings_reward_new RENAME TO rfid_bindings`,
			`CREATE TABLE IF NOT EXISTS rfid_reward_cards (
			 binding_id TEXT PRIMARY KEY REFERENCES rfid_bindings(id) ON DELETE CASCADE,
			 name TEXT NOT NULL, minutes INTEGER NOT NULL CHECK(minutes BETWEEN 1 AND 240),
			 issuance INTEGER NOT NULL DEFAULT 1 CHECK(issuance > 0),
			 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
			 created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS rfid_reward_redemptions (
			 id TEXT PRIMARY KEY, reward_id TEXT NOT NULL, tag_uid TEXT NOT NULL,
			 issuance INTEGER NOT NULL, day_key TEXT NOT NULL,
			 minutes INTEGER NOT NULL CHECK(minutes BETWEEN 1 AND 240),
			 redeemed_at_utc TEXT NOT NULL,
			 UNIQUE(reward_id, issuance), UNIQUE(tag_uid, issuance))`,
			`CREATE INDEX IF NOT EXISTS rfid_reward_day ON rfid_reward_redemptions(day_key)`,
		}
		for _, q := range statements {
			if _, err := tx.Exec(q); err != nil {
				return fmt.Errorf("migration 23 RFID rewards: %w", err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(23,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	if version < 24 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS spotify_artist_album_exclusions (
			artist_id TEXT NOT NULL,
			album_key TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY (artist_id,album_key)
		)`); err != nil {
			return fmt.Errorf("migration 24 artist exclusions: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(24,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	if version < 25 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS media_favorites(
            media_key TEXT PRIMARY KEY,
            item_json TEXT NOT NULL,
            added_at TEXT NOT NULL
        )`); err != nil {
			return fmt.Errorf("migration 25 media favorites: %w", err)
		}
		if _, err = tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(25,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	if version < 26 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, stmt := range []string{
			`CREATE TABLE IF NOT EXISTS listening_history(
			 provider TEXT NOT NULL, account_id TEXT NOT NULL DEFAULT '', media_id TEXT NOT NULL,
			 context_id TEXT NOT NULL DEFAULT '', position_ms INTEGER NOT NULL DEFAULT 0,
			 duration_ms INTEGER NOT NULL DEFAULT 0, completed INTEGER NOT NULL DEFAULT 0,
			 play_count INTEGER NOT NULL DEFAULT 0, cycle_completed INTEGER NOT NULL DEFAULT 0,
			 updated_at TEXT NOT NULL, PRIMARY KEY(provider, account_id, media_id))`,
			`CREATE INDEX IF NOT EXISTS listening_history_context ON listening_history(provider,context_id)`,
			`CREATE TABLE IF NOT EXISTS listening_overrides(
			 media_key TEXT PRIMARY KEY, status TEXT NOT NULL CHECK(status IN ('completed','unheard')),
			 updated_at TEXT NOT NULL)`,
			`CREATE TABLE IF NOT EXISTS listening_album_completions(
			 media_key TEXT PRIMARY KEY, completed_at TEXT NOT NULL)`,
			`INSERT OR IGNORE INTO listening_history(provider,account_id,media_id,context_id,position_ms,duration_ms,completed,play_count,cycle_completed,updated_at)
			 SELECT provider,account_id,media_id,context_id,position_ms,duration_ms,completed,
			 CASE WHEN completed=1 THEN 1 ELSE 0 END, completed, updated_at FROM playback_progress`,
		} {
			if _, err := tx.Exec(stmt); err != nil {
				return fmt.Errorf("migration 26 listening history: %w", err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version,applied_at) VALUES(26,?)`, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	// Spotify playlist per-item playback order; migration 22 is already used
	// by the published admin_sessions schema on the alpha release line.
	// Guard the column for installations that adopted it on the other
	// development branch before the migrations were reconciled.
	if version < 27 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		var existing int
		if err = tx.QueryRow("SELECT count(*) FROM pragma_table_info('spotify_content_items') WHERE name='playback_sort'").Scan(&existing); err != nil {
			return fmt.Errorf("migration 27 inspect spotify playlist ordering: %w", err)
		}
		if existing == 0 {
			if _, err = tx.Exec("ALTER TABLE spotify_content_items ADD COLUMN playback_sort TEXT NOT NULL DEFAULT 'spotify' CHECK(playback_sort IN ('spotify','added_desc','added_asc'))"); err != nil {
				return fmt.Errorf("migration 27 spotify playlist ordering: %w", err)
			}
		}
		if _, err = tx.Exec("INSERT INTO schema_migrations(version,applied_at) VALUES(27,?)", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}

	// Preserve reward definitions before rebuilding the referenced parent table.
	if version < 28 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		statements := []string{
			`CREATE TEMP TABLE rfid_rewards_backup AS SELECT * FROM rfid_reward_cards`,
			`DROP TABLE rfid_reward_cards`,
			`CREATE TABLE rfid_bindings_app_new (
			 id TEXT PRIMARY KEY, reader_id TEXT, tag_uid TEXT NOT NULL UNIQUE,
			 target_type TEXT NOT NULL CHECK(target_type IN ('local-folder','navigation-row','spotify-artist','spotify-album','spotify-playlist','radio-station','ard-sounds-episode','audible-book','player-action','reward-daily-time','community-app')),
			 target_id TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
			`INSERT INTO rfid_bindings_app_new SELECT * FROM rfid_bindings`,
			`DROP TABLE rfid_bindings`,
			`ALTER TABLE rfid_bindings_app_new RENAME TO rfid_bindings`,
			`CREATE TABLE rfid_reward_cards (
			 binding_id TEXT PRIMARY KEY REFERENCES rfid_bindings(id) ON DELETE CASCADE,
			 name TEXT NOT NULL, minutes INTEGER NOT NULL CHECK(minutes BETWEEN 1 AND 240),
			 issuance INTEGER NOT NULL DEFAULT 1 CHECK(issuance > 0),
			 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
			 created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
			`INSERT INTO rfid_reward_cards SELECT * FROM rfid_rewards_backup`,
			`DROP TABLE rfid_rewards_backup`,
		}
		for _, q := range statements {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 28 RFID apps: %w", err)
			}
		}
		if _, err = tx.Exec("INSERT INTO schema_migrations(version,applied_at) VALUES(28,?)", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}

	if version < 29 {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, q := range []string{
			`CREATE TABLE spotify_content_items_episode_new(
    id TEXT PRIMARY KEY,row_id TEXT NOT NULL,
    provider_type TEXT NOT NULL CHECK(provider_type IN ('artist','album','playlist','show','track','episode')),
    provider_id TEXT NOT NULL,provider_uri TEXT NOT NULL,provider_name TEXT NOT NULL,
    display_name TEXT NOT NULL,sort_order INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,
    artwork_url TEXT NOT NULL DEFAULT '',artwork_cache_path TEXT NOT NULL DEFAULT '',
    playback_sort TEXT NOT NULL DEFAULT 'spotify' CHECK(playback_sort IN ('spotify','added_desc','added_asc'))
   )`,
			`INSERT INTO spotify_content_items_episode_new(id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort)
   SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort FROM spotify_content_items`,
			`DROP TABLE spotify_content_items`,
			`ALTER TABLE spotify_content_items_episode_new RENAME TO spotify_content_items`,
			`CREATE INDEX spotify_content_items_row ON spotify_content_items(row_id,sort_order)`,
		} {
			if _, err = tx.Exec(q); err != nil {
				return fmt.Errorf("migration 29 Spotify episodes: %w", err)
			}
		}
		if _, err = tx.Exec("INSERT INTO schema_migrations(version,applied_at) VALUES(29,?)", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}

	// Audible sync bookkeeping (audit FINDING-001/-004, audible_cloud.go):
	// last position known to be stored in the Audible account per ASIN; a
	// local checkpoint that differs from it has not reached Audible yet.
	// Created idempotently outside the numbered chain on purpose: migration
	// 26 is the listening history here, while the former development line
	// had no 26; whatever version a box comes from, it gets this table.
	// Purely additive: no existing row changes.
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS audible_cloud_positions(
            asin TEXT PRIMARY KEY,
            position_ms INTEGER NOT NULL,
            updated_at TEXT NOT NULL
        )`); err != nil {
		return fmt.Errorf("audible cloud positions table: %w", err)
	}
	// Audiobookshelf tiles and cards, outside the numbered chain for another
	// reason: a higher schema number would keep every older version from
	// starting, and 1.1.3 must stay a way back. Purely additive as well.
	for _, q := range append(audiobookshelfContentSchema, rfidExtraSchema, rfidImageSchema, rfidOLEDSchema) {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("audiobookshelf tables: %w", err)
		}
	}
	return nil
}

// ValidSortModes are the row-level content ordering modes a media row may use.
// "natural_*" compares numeric runs inside titles as numbers (2 before 10).
// "numeric_*" orders by the first number found in a title; unnumbered
// items follow numbered ones, preserving their original relative order.
// "date_*" orders HomeItem.CreatedAt (date added) on the home view, but
// Spotify artist album browse uses the provider's real release date.
// Missing dates always remain at the end. "manual" preserves source order.
// IMPORTANT -- "date_asc"/"date_desc" are NOT release-date sorting today:
// Online providers use HomeItem.CreatedAt (time added to MuPiBox); local/NAS
// folders use their indexed file modification times. The admin UI labels
// local/NAS sorting "Datei geändert" and other providers "Hinzugefügt" to
// avoid misrepresenting modification time as an album release or added date.
// ROADMAP.md's stated defaults
// ("Album collections: release date oldest -> newest", "Other content:
// alphabetical A -> Z") are therefore intentionally NOT auto-applied as a
// new row's default yet, on top of: there is no reliable way today to tell
// an "album collection" row apart from any other row (a "spotify" row can
// freely mix artists/albums/playlists; a "local-library" row is just a
// folder). Every row -- new or migrated -- defaults to "manual" until
// both conditions are met: real release_date metadata exists (Phase 12)
// and a row/category can be reliably marked as album-oriented.
var ValidSortModes = map[string]bool{
	"manual": true, "alpha_asc": true, "alpha_desc": true,
	"natural_asc": true, "natural_desc": true,
	"date_asc": true, "date_desc": true,
	"numeric_asc": true, "numeric_desc": true,
}

// ValidCategorySortModes intentionally stays small: category sorting orders
// the media rows themselves, so only the explicit admin order or their
// localized names are meaningful.
var ValidCategorySortModes = map[string]bool{
	"manual": true, "alpha_asc": true, "alpha_desc": true,
}

var ValidAdminLanguages = map[string]bool{
	"en": true, "de": true, "fr": true, "es": true, "it": true, "nl": true, "sv": true,
}

func ValidateBoxSettings(v BoxSettings) error {
	switch v.Display.EffectsMode {
	case "", "off", "auto", "snow", "snow-december", "confetti", "bubbles", "leaves", "fireflies", "fireworks", "halloween", "ghosts", "birthday":
	default:
		return errors.New("display.effects_mode is invalid")
	}
	if len(v.Display.EffectsSeasons) > 8 || len(v.Display.EffectsBirthdays) > 64 {
		return errors.New("too many seasonal effect entries")
	}
	seen := map[string]bool{}
	for _, season := range v.Display.EffectsSeasons {
		switch season {
		case "christmas", "newyear", "carnival", "summer", "autumn", "halloween", "ghosts", "birthday":
		default:
			return errors.New("invalid effect season")
		}
		if seen[season] {
			return errors.New("duplicate effect season")
		}
		seen[season] = true
	}
	if seen["halloween"] && seen["ghosts"] {
		return errors.New("select only one Halloween variant")
	}
	dates := map[string]bool{}
	for _, birthday := range v.Display.EffectsBirthdays {
		if _, err := time.Parse("2006-01-02", "2000-"+birthday); err != nil || len(birthday) != 5 || dates[birthday] {
			return errors.New("invalid or duplicate effect birthday (MM-DD)")
		}
		dates[birthday] = true
	}
	switch v.Display.EffectsIntensity {
	case "", "low", "normal", "high":
	default:
		return errors.New("display.effects_intensity is invalid")
	}
	switch v.Display.SnowEffect {
	case "", "off", "december", "always":
	default:
		return errors.New("display.snow_effect must be off, december or always")
	}
	if err := validateThemeNightSettings(v.ThemeNightOverrides); err != nil {
		return err
	}
	switch v.Display.LayoutMode {
	case "", "auto", "landscape", "portrait":
	default:
		return errors.New("display.layout_mode must be landscape or portrait")
	}
	if v.Providers.TIDAL.Enabled && !v.Providers.TIDAL.Acknowledged {
		return errors.New("providers.tidal: experimental use requires an explicit acknowledgement")
	}
	if v.Display.NativeUIRotationConfigured {
		switch v.Display.NativeUIRotation {
		case 0, 90, 180, 270:
		default:
			return errors.New("display.native_ui_rotation must be 0, 90, 180 or 270")
		}
	}
	if v.Services.Games.Enabled && len(v.Services.Games.AllowedGames) == 0 {
		return errors.New("games: select at least one game when the service is enabled")
	}
	seenGames := make(map[string]bool, len(v.Services.Games.AllowedGames))
	for _, id := range v.Services.Games.AllowedGames {
		if !ValidGames[id] || seenGames[id] {
			return fmt.Errorf("games: invalid or duplicate game %q", id)
		}
		seenGames[id] = true
	}
	if v.Services.RandomPlayback.Enabled && len(v.Services.RandomPlayback.Providers) == 0 {
		return errors.New("random playback: at least one audio provider must be selected")
	}
	if len(v.Services.RandomPlayback.Providers) > len(RandomPlaybackProviders) {
		return errors.New("random playback: too many providers")
	}
	seenRandom := map[string]bool{}
	for _, name := range v.Services.RandomPlayback.Providers {
		if !RandomPlaybackProviders[name] || seenRandom[name] {
			return fmt.Errorf("random playback: invalid or duplicate provider %q", name)
		}
		seenRandom[name] = true
	}
	if v.Services.RandomPlayback.TracksPerAlbum != "" && v.Services.RandomPlayback.TracksPerAlbum != "all" && v.Services.RandomPlayback.TracksPerAlbum != "one" {
		return errors.New("random playback: tracks_per_album must be one or all")
	}
	if len(v.Services.RandomPlayback.Categories) > 100 {
		return errors.New("random playback: too many categories")
	}
	seenCats := map[string]bool{}
	for _, id := range v.Services.RandomPlayback.Categories {
		if len(id) > 100 || strings.TrimSpace(id) != id || id == "" || seenCats[id] {
			return fmt.Errorf("random playback: invalid or duplicate category %q", id)
		}
		seenCats[id] = true
	}

	if strings.TrimSpace(v.Language) == "" {
		return errors.New("language is required")
	}
	adminLanguage := strings.ToLower(strings.TrimSpace(v.AdminLanguage))
	if adminLanguage == "" {
		return errors.New("admin_language is required")
	}
	if !ValidAdminLanguages[adminLanguage] {
		return errors.New("admin_language must be one of en, de, fr, es, it, nl or sv")
	}
	if v.Update.Channel != "auto" && v.Update.Channel != "stable" && v.Update.Channel != "alpha" && v.Update.Channel != "test" && v.Update.Channel != "development" {
		return errors.New("update.channel must be one of auto, stable, alpha, test, development")
	}
	if v.Update.ManifestSource != "" && !strings.HasPrefix(v.Update.ManifestSource, "https://") && !strings.HasPrefix(v.Update.ManifestSource, "file://") {
		return errors.New("update.manifest_source must be an https:// URL or a file:// path (or empty)")
	}
	if v.SmartHome.HomeAssistantDiscovery != "enabled" && v.SmartHome.HomeAssistantDiscovery != "disabled" {
		return errors.New("smart_home.home_assistant_discovery must be enabled or disabled")
	}
	if v.Audio.KnisterschutzMode != "off" && v.Audio.KnisterschutzMode != "auto" && v.Audio.KnisterschutzMode != "always" {
		return errors.New("audio.knisterschutz_mode must be off, auto or always")
	}
	if v.Audio.Loudness != "" && v.Audio.Loudness != "soft" && v.Audio.Loudness != "strong" {
		return errors.New("audio.loudness must be empty, soft or strong")
	}
	if v.Audio.VolumeStepPercent != 1 && v.Audio.VolumeStepPercent != 2 && v.Audio.VolumeStepPercent != 5 && v.Audio.VolumeStepPercent != 10 {
		return errors.New("audio.volume_step_percent must be 1, 2, 5 or 10")
	}
	if v.Audio.MaxVolume < 1 || v.Audio.MaxVolume > 100 {
		return errors.New("audio.max_volume must be 1..100")
	}
	if v.Audio.StartupVolumeRelative && (v.Audio.StartupVolumePercent < 0 || v.Audio.StartupVolumePercent > 100) {
		return errors.New("audio.startup_volume_percent must be 0..100")
	}
	if v.Audio.StartupVolume < 0 || v.Audio.StartupVolume > v.Audio.MaxVolume {
		return errors.New("audio.startup_volume must be between 0 and max_volume")
	}
	for target, profile := range v.Audio.EqualizerProfiles {
		if target != "local" && target != "local-headphones" && !strings.HasPrefix(target, "bluetooth:") && !strings.HasPrefix(target, "ma:") {
			return errors.New("audio.equalizer_profiles contains an invalid target")
		}
		if math.IsNaN(profile.Preamp) || math.IsInf(profile.Preamp, 0) || profile.Preamp < -18 || profile.Preamp > 6 {
			return errors.New("audio.equalizer_profiles preamp must be -18..6")
		}
		for _, gain := range profile.Bands {
			if math.IsNaN(gain) || math.IsInf(gain, 0) || gain < -12 || gain > 12 {
				return errors.New("audio.equalizer_profiles bands must be -12..12")
			}
		}
	}
	soundID := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	for name, id := range map[string]string{
		"start_sound_id": v.Audio.StartSoundID, "shutdown_sound_id": v.Audio.ShutdownSoundID,
		"button_sound_id": v.Audio.ButtonSoundID, "notification_sound_id": v.Audio.NotificationSoundID, "battery_warning_sound_id": v.MuPiHAT.BatteryWarningSoundID,
	} {
		if !soundID.MatchString(id) {
			return fmt.Errorf("%s must be a safe system-sound id", name)
		}
	}
	if target := strings.TrimSpace(v.Output.TargetID); target != "local" && target != "local-headphones" && !strings.HasPrefix(target, "bluetooth:") && !strings.HasPrefix(target, "ma:") {
		return errors.New("output.target_id must be local, local-headphones, bluetooth:<address> or ma:<player-id>")
	}
	if v.Output.HeadphonesEnabled {
		if !strings.HasPrefix(v.Output.HeadphonesSink, "alsa_output.") || len(v.Output.HeadphonesSink) > 160 ||
			!regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`).MatchString(v.Output.HeadphonesSink) {
			return errors.New("output.headphones_sink must identify an ALSA PipeWire sink")
		}
	}
	if v.Output.TargetID == "local-headphones" && !v.Output.HeadphonesEnabled {
		return errors.New("local-headphones requires an enabled secondary output")
	}
	if v.Output.HeadphonesMaxVolume < 1 || v.Output.HeadphonesMaxVolume > 100 {
		return errors.New("output.headphones_max_volume must be 1..100")
	}
	if pair := v.Output.BluetoothPair; len(pair) > 0 && (len(pair) != 2 || pair[0] == pair[1] ||
		!bluetoothDeviceAddressRE.MatchString(pair[0]) || !bluetoothDeviceAddressRE.MatchString(pair[1])) {
		return errors.New("output.bluetooth_pair must be empty or name two different Bluetooth addresses")
	}
	if len(v.Output.VolumeByTarget) > 32 {
		return errors.New("output.volume_by_target must contain no more than 32 devices")
	}
	for key, volume := range v.Output.VolumeByTarget {
		if (key != "local" && key != "local-headphones" && !strings.HasPrefix(key, "bluetooth:") && !strings.HasPrefix(key, "ma:")) || len(key) > 100 || volume < 0 || volume > 100 {
			return fmt.Errorf("output.volume_by_target: invalid output or level for %q", key)
		}
	}
	if v.Providers.Spotify.PlaybackBackend != "go-librespot" && v.Providers.Spotify.PlaybackBackend != "soloist" {
		return errors.New("providers.spotify.playback_backend must be go-librespot or soloist")
	}
	if !parentalTimeRE.MatchString(v.ParentalControl.AllowedStart) {
		return errors.New("parental_control.allowed_start must be HH:MM")
	}
	if !parentalTimeRE.MatchString(v.ParentalControl.AllowedEnd) {
		return errors.New("parental_control.allowed_end must be HH:MM")
	}
	if v.ParentalControl.ScheduleEnabled && v.ParentalControl.AllowedStart == v.ParentalControl.AllowedEnd {
		return errors.New("parental_control allowed_start and allowed_end must differ when schedule is enabled")
	}
	if err := v.ParentalControl.SleepRelease.Validate(); err != nil {
		return err
	}
	if hour := v.ParentalControl.DayStartHour; hour < 0 || hour > 23 {
		return errors.New("parental_control.day_start_hour must be 0..23")
	}
	for _, end := range []struct {
		mode    string
		minutes int
	}{{v.ParentalControl.LimitEnd, v.ParentalControl.LimitEndMaxMinutes}, {v.ParentalControl.QuietEnd, v.ParentalControl.QuietEndMaxMinutes}} {
		if end.mode != "" && end.mode != "track" && end.mode != "queue" {
			return errors.New("parental_control: end of a limit must be empty, track or queue")
		}
		if end.minutes < 0 || end.minutes > 180 {
			return errors.New("parental_control: playing on must be 1..180 minutes")
		}
	}
	if v.ParentalControl.FadeOutSeconds < 0 || v.ParentalControl.FadeOutSeconds > 120 {
		return errors.New("parental_control.fade_out_seconds must be 0..120")
	}
	for day, minutes := range v.ParentalControl.DailyLimitsMinutes {
		if !ValidParentalWeekdays[day] {
			return fmt.Errorf("parental_control.daily_limits_minutes contains unsupported weekday %q", day)
		}
		if minutes < 0 || minutes > 24*60 {
			return fmt.Errorf("parental_control.daily_limits_minutes[%s] must be 0..1440", day)
		}
	}
	for day, minutes := range v.ParentalControl.GameLimitsMinutes {
		if !ValidParentalWeekdays[day] || minutes < 0 || minutes > 24*60 {
			return fmt.Errorf("parental_control.game_limits_minutes[%s] must be a valid weekday with 0..1440 minutes", day)
		}
	}
	if len(v.ParentalControl.GameUnrestrictedApps) > 100 {
		return errors.New("parental_control.game_unrestricted_apps exceeds 100 IDs")
	}
	for _, id := range v.ParentalControl.GameUnrestrictedApps {
		if len(id) > 100 || !parentalCameraAppIDRE.MatchString(id) {
			return fmt.Errorf("parental_control.game_unrestricted_apps contains invalid ID %q", id)
		}
	}
	for i, window := range v.ParentalControl.QuietWindows {
		if strings.TrimSpace(window.Name) == "" {
			return fmt.Errorf("parental_control.quiet_windows[%d].name is required", i)
		}
		if !parentalTimeRE.MatchString(window.Start) || !parentalTimeRE.MatchString(window.End) {
			return fmt.Errorf("parental_control.quiet_windows[%d] start/end must be HH:MM", i)
		}
		if window.Start == window.End {
			return fmt.Errorf("parental_control.quiet_windows[%d] start and end must differ", i)
		}
		if len(window.Weekdays) == 0 {
			return fmt.Errorf("parental_control.quiet_windows[%d] requires at least one weekday", i)
		}
		for _, day := range window.Weekdays {
			if !ValidParentalWeekdays[day] {
				return fmt.Errorf("parental_control.quiet_windows[%d] contains unsupported weekday %q", i, day)
			}
		}
	}
	if len(v.ParentalControl.CameraApprovedApps) > 100 {
		return errors.New("parental_control.camera_approved_apps exceeds 100 apps")
	}
	for _, id := range v.ParentalControl.CameraApprovedApps {
		if len(id) > 100 || !parentalCameraAppIDRE.MatchString(id) {
			return fmt.Errorf("parental_control.camera_approved_apps contains invalid app ID %q", id)
		}
	}
	for _, provider := range v.ParentalControl.BlockedProviders {
		if !ValidParentalProviders[provider] {
			return fmt.Errorf("parental_control.blocked_providers contains unsupported provider %q", provider)
		}
	}
	if err := validateMusicAssistantAlbumTap(v.Providers.MusicAssistant); err != nil {
		return err
	}
	for name, provider := range map[string]RemoteMediaProviderSettings{
		"music_assistant": v.Providers.MusicAssistant,
		"jellyfin":        v.Providers.Jellyfin,
	} {
		if strings.TrimSpace(provider.ServerURL) == "" {
			if provider.Enabled {
				return fmt.Errorf("providers.%s.server_url is required when enabled", name)
			}
			continue
		}
		parsed, err := url.Parse(strings.TrimSpace(provider.ServerURL))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Hostname()) == "" {
			return fmt.Errorf("providers.%s.server_url must be an http:// or https:// URL", name)
		}
	}
	if v.Services.Sendspin.Engine != "" && v.Services.Sendspin.Engine != "go" && v.Services.Sendspin.Engine != "cpp" {
		return errors.New("services.sendspin.engine must be go or cpp")
	}
	if v.Services.Sendspin.Enabled && v.Services.Sendspin.Engine == "cpp" {
		if !CppSendspinLocalOutput(v) {
			return errors.New("C++ Sendspin test requires an explicitly configured primary local audio output; use Go for output switching")
		}
		ma := v.Providers.MusicAssistant
		u, err := url.Parse(strings.TrimSpace(ma.ServerURL))
		if !ma.Enabled || err != nil || u == nil || u.Hostname() == "" || u.User != nil ||
			(u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") ||
			u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return errors.New("C++ Sendspin requires enabled Music Assistant with a direct server URL")
		}
	}
	if v.Services.Sendspin.Engine == "cpp" && v.Services.Sendspin.BufferMS > 2000 {
		return errors.New("C++ Sendspin buffer must not exceed 2000 ms")
	}
	if !map[string]bool{"pcm": true, "flac": true, "opus": true}[v.Services.Sendspin.PreferredCodec] {
		return errors.New("services.sendspin.preferred_codec must be pcm, flac or opus")
	}
	if v.Services.Sendspin.BufferMS < 50 || v.Services.Sendspin.BufferMS > 5000 {
		return errors.New("services.sendspin.buffer_ms must be 50..5000")
	}
	if v.Services.Sendspin.StaticDelayMS < 0 || v.Services.Sendspin.StaticDelayMS > 5000 {
		return errors.New("services.sendspin.static_delay_ms must be 0..5000")
	}
	if strings.ContainsAny(v.Services.Sendspin.PlayerName, "\r\n") {
		return errors.New("services.sendspin.player_name must be a single line")
	}
	if v.Power.IdleShutdownMinutes < 0 {
		return errors.New("power.idle_shutdown_minutes must be >= 0")
	}
	if v.Power.StandbyLEDPercent < 0 || v.Power.StandbyLEDPercent > 100 {
		return errors.New("power.standby_led_percent must be 0..100")
	}
	if v.Power.StandbyBatteryShutdownPercent < 5 || v.Power.StandbyBatteryShutdownPercent > 95 {
		return errors.New("power.standby_battery_shutdown_percent must be 5..95")
	}
	if v.Power.StandbyShutdownMinutes < 0 || v.Power.StandbyShutdownMinutes > MaxStandbyShutdownMinutes {
		return errors.New("power.standby_shutdown_minutes must be 0..1440")
	}
	if v.PowerButton.Enabled {
		if v.MuPiHAT.Enabled || v.OnOffShim.Enabled {
			return errors.New("power_button.enabled: standalone GPIO button cannot be combined with MuPiHAT or OnOff SHIM")
		}
		if v.PowerButton.Pin < 2 || v.PowerButton.Pin > 27 {
			return errors.New("power_button.pin must be GPIO 2..27")
		}
	}
	if v.OnOffShim.Enabled && v.MuPiHAT.Enabled {
		return errors.New("onoff_shim.enabled: MuPiHAT already provides the power button, turn the OnOff SHIM off")
	}
	if v.Display.ClockFormat != "24h" && v.Display.ClockFormat != "12h" {
		return errors.New("display.clock_format must be 24h or 12h")
	}
	seenStatusIcons := map[string]bool{}
	for _, icon := range v.Display.StatusHidden {
		if !statusBarIcons[icon] || seenStatusIcons[icon] {
			return fmt.Errorf("display.status_hidden: %q is not one of volume, wifi, bluetooth, battery, clock or repeats", icon)
		}
		seenStatusIcons[icon] = true
	}
	if err := validateIdleSteps("display.idle_playing", v.Display.IdlePlaying, false); err != nil {
		return err
	}
	if err := validateIdleSteps("display.idle_stopped", v.Display.IdleStopped, true); err != nil {
		return err
	}
	if v.Display.IdleTimeoutSeconds < 0 || v.Display.IdleTimeoutSeconds > 24*60*60 {
		return errors.New("display.idle_timeout_seconds must be 0..86400")
	}
	if !map[string]bool{"none": true, "dim": true, "off": true, "screensaver": true}[v.Display.IdleAction] {
		return errors.New("display.idle_action must be none, dim, screensaver or off")
	}
	if v.Display.IdleBrightness < 1 || v.Display.IdleBrightness > 100 {
		return errors.New("display.idle_brightness must be 1..100")
	}
	if v.Display.ScreensaverStyle != "pixel-worm" && v.Display.ScreensaverStyle != "photo-gallery" {
		return errors.New("display.screensaver_style must be pixel-worm or photo-gallery")
	}
	if len(v.Display.ScreensaverGalleryAlbum) > 300 {
		return errors.New("display.screensaver_gallery_album exceeds 300 characters")
	}
	if !map[string]bool{"rainbow": true, "neon": true, "theme": true, "mono": true}[v.Display.ScreensaverColorMode] {
		return errors.New("display.screensaver_color_mode must be rainbow, neon, theme or mono")
	}
	if !customThemeColorPattern.MatchString(v.Display.ScreensaverBackground) {
		return errors.New("display.screensaver_background must be #RRGGBB")
	}
	if !customThemeColorPattern.MatchString(v.Display.ScreensaverColor) {
		return errors.New("display.screensaver_color must be #RRGGBB")
	}
	if v.Display.ScreensaverPixelSize < 6 || v.Display.ScreensaverPixelSize > 32 {
		return errors.New("display.screensaver_pixel_size must be 6..32")
	}
	if v.Display.ScreensaverLength < 6 || v.Display.ScreensaverLength > 80 {
		return errors.New("display.screensaver_length must be 6..80")
	}
	if v.Display.ScreensaverSpeedMS < 40 || v.Display.ScreensaverSpeedMS > 500 {
		return errors.New("display.screensaver_speed_ms must be 40..500")
	}
	if v.Display.ScreensaverTurboChance < 1 || v.Display.ScreensaverTurboChance > 25 {
		return errors.New("display.screensaver_turbo_chance must be 1..25")
	}
	if v.Display.NightBrightness < 1 || v.Display.NightBrightness > 100 {
		return errors.New("display.night_brightness must be 1..100")
	}
	if v.Display.NightFadeMinutes < 0 || v.Display.NightFadeMinutes > 120 {
		return errors.New("display.night_fade_minutes must be 0..120")
	}
	if place := v.Display.NightPlace; place != nil &&
		!(math.Abs(place.Latitude) <= 90 && math.Abs(place.Longitude) <= 180 && len(place.Name) <= 400) {
		return errors.New("display.night_place is not a place")
	}
	for i, window := range v.Display.NightWindows {
		if !parentalTimeRE.MatchString(window.Start) || !parentalTimeRE.MatchString(window.End) {
			return fmt.Errorf("display.night_windows[%d] start/end must be HH:MM", i)
		}
		if window.Start == window.End {
			return fmt.Errorf("display.night_windows[%d] start and end must differ", i)
		}
		if len(window.Weekdays) == 0 {
			return fmt.Errorf("display.night_windows[%d] requires at least one weekday", i)
		}
		for _, day := range window.Weekdays {
			if !ValidParentalWeekdays[day] {
				return fmt.Errorf("display.night_windows[%d] contains unsupported weekday %q", i, day)
			}
		}
	}
	if v.Illumination.ActiveBrightness < 0 || v.Illumination.ActiveBrightness > 100 {
		return errors.New("illumination.active_brightness must be 0..100")
	}
	if v.Illumination.IdleBrightness < 0 || v.Illumination.IdleBrightness > 100 {
		return errors.New("illumination.idle_brightness must be 0..100")
	}
	if v.Display.Brightness < 1 || v.Display.Brightness > 100 {
		return errors.New("display.brightness must be 1..100")
	}
	if v.Display.UISize != "normal" && v.Display.UISize != "large" && v.Display.UISize != "xlarge" {
		return errors.New("display.ui_size must be normal, large or xlarge")
	}
	if v.Display.AppBackgroundSource != "theme" && v.Display.AppBackgroundSource != "library" && v.Display.AppBackgroundSource != "custom" {
		return errors.New("display.app_background_source must be theme, library or custom")
	}
	if v.Display.AppBackgroundAdjustment < -80 || v.Display.AppBackgroundAdjustment > 80 {
		return errors.New("display.app_background_adjustment must be -80..80")
	}
	if v.Display.AppBackgroundDim < 0 || v.Display.AppBackgroundDim > 80 {
		return errors.New("display.app_background_dim must be 0..80 when supplied by a legacy client")
	}
	if v.Display.AppBackgroundSource == "library" {
		id := v.Display.AppBackgroundID
		if !strings.HasPrefix(id, "gallery-") || len(id) != len("gallery-")+16 {
			return errors.New("display.app_background_id must identify a gallery background")
		}
	}
	if v.Display.PlayerArtworkBackgroundStyle != "off" &&
		v.Display.PlayerArtworkBackgroundStyle != "auto" &&
		v.Display.PlayerArtworkBackgroundStyle != "dark" &&
		v.Display.PlayerArtworkBackgroundStyle != "light" {
		return errors.New("display.player_artwork_background_style must be off, auto, dark or light")
	}
	if v.Display.SplashMode != "theme" && v.Display.SplashMode != "custom" && v.Display.SplashMode != "designer" {
		return errors.New("display.splash_mode must be theme, custom or designer")
	}
	for name, color := range map[string]string{
		"background": v.CustomTheme.Background, "status": v.CustomTheme.Status,
		"status_accent": v.CustomTheme.StatusAccent,
		"panel":         v.CustomTheme.Panel, "card": v.CustomTheme.Card,
		"text": v.CustomTheme.Text, "muted": v.CustomTheme.Muted,
		"heading": v.CustomTheme.Heading, "accent": v.CustomTheme.Accent,
		"accent2": v.CustomTheme.Accent2, "line": v.CustomTheme.Line,
	} {
		if !customThemeColorPattern.MatchString(color) {
			return fmt.Errorf("custom_theme.%s must be #RRGGBB", name)
		}
	}
	if !validCustomThemeFonts[v.CustomTheme.Font] {
		return errors.New("custom_theme.font is not supported")
	}
	if v.CustomTheme.RadiusPercent < 0 || v.CustomTheme.RadiusPercent > 200 {
		return errors.New("custom_theme.radius_percent must be 0..200")
	}
	if v.CustomTheme.StatusOpacityPct < 0 || v.CustomTheme.StatusOpacityPct > 100 {
		return errors.New("custom_theme.status_opacity_pct must be 0..100")
	}
	if v.CustomTheme.StatusBorderWidth < 0 || v.CustomTheme.StatusBorderWidth > 4 {
		return errors.New("custom_theme.status_border_width must be 0..4")
	}
	if v.CustomTheme.StatusShape != "edge" && v.CustomTheme.StatusShape != "floating" && v.CustomTheme.StatusShape != "icons" {
		return errors.New("custom_theme.status_shape must be edge, floating or icons")
	}
	if v.CustomTheme.StatusShadow != "none" && v.CustomTheme.StatusShadow != "soft" && v.CustomTheme.StatusShadow != "deep" && v.CustomTheme.StatusShadow != "glow" {
		return errors.New("custom_theme.status_shadow must be none, soft, deep or glow")
	}
	if v.CustomTheme.BorderWidth < 0 || v.CustomTheme.BorderWidth > 3 {
		return errors.New("custom_theme.border_width must be 0..3")
	}
	if !ValidContentDisplayModes[v.ContentDisplay.Mode] {
		return errors.New("content_display.mode must be vertical, horizontal or coverflow")
	}
	switch v.ContentDisplay.ClassicSymbolRail {
	case "", "left", "right", "above", "below":
	default:
		return errors.New("unknown classic symbol rail position")
	}
	switch v.ContentDisplay.ClassicLayout {
	case "", "stage", "three", "grid":
	default:
		return errors.New("unknown classic cover layout")
	}
	switch v.ContentDisplay.CategoryCardsLayout {
	case "", "stage", "three", "grid":
	default:
		return errors.New("unknown category card layout")
	}
	if v.ContentDisplay.ParentHoldSeconds < 0 || v.ContentDisplay.ParentHoldSeconds > 10 {
		return errors.New("parent hold time must be between 1 and 10 seconds")
	}
	if err := validateClassicCategories(v.ContentDisplay.ClassicCategories); err != nil {
		return err
	}
	if err := validateClassicHiddenCategories(v.ContentDisplay.ClassicHiddenCategories); err != nil {
		return err
	}
	if err := validateHomeCategorySettings(v.ContentDisplay); err != nil {
		return err
	}
	for mediaType, mode := range v.ContentDisplay.Overrides {
		if !ValidContentDisplayMediaTypes[mediaType] {
			return fmt.Errorf("content_display.overrides has an unknown media type %q", mediaType)
		}
		if mode != "inherit" && !ValidContentDisplayModes[mode] {
			return fmt.Errorf("content_display.overrides[%q] must be inherit, vertical, horizontal or coverflow", mediaType)
		}
	}
	if v.TTS.Enabled && strings.TrimSpace(v.TTS.Language) == "" {
		return errors.New("enabled TTS requires a language")
	}
	// The native TTS pipeline supports local Piper plus provider-backed
	// online voices. browser-dev is retained only for the legacy browser
	// speechSynthesis fallback used by older clients.
	provider := strings.ToLower(strings.TrimSpace(v.TTS.Provider))
	if v.TTS.Enabled && provider == "" && strings.TrimSpace(v.TTS.VoiceID) == "" {
		return errors.New("enabled TTS requires either a provider or a configured voice_id")
	}
	providerName := regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	if provider != "" && !providerName.MatchString(provider) {
		return errors.New("tts.provider is invalid")
	}
	if v.TTS.Enabled && provider == "azure" && strings.TrimSpace(v.TTS.ProviderRegion) == "" {
		return errors.New("Azure TTS requires provider_region")
	}
	if v.TTS.BackgroundCPUPercent != 0 && (v.TTS.BackgroundCPUPercent < 1 || v.TTS.BackgroundCPUPercent > 100) {
		return errors.New("tts.background_cpu_percent must be 1..100")
	}
	interfaceName := regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	if v.WiFi.PrimaryInterface != "" && !interfaceName.MatchString(v.WiFi.PrimaryInterface) {
		return errors.New("wifi.primary_interface is invalid")
	}
	if v.WiFi.PrimaryMAC != "" {
		if _, err := net.ParseMAC(v.WiFi.PrimaryMAC); err != nil {
			return errors.New("wifi.primary_mac is invalid")
		}
	}
	disabled := map[string]bool{}
	for _, name := range v.WiFi.DisabledInterfaces {
		if !interfaceName.MatchString(name) {
			return errors.New("wifi.disabled_interfaces contains an invalid interface")
		}
		if disabled[name] {
			return errors.New("wifi.disabled_interfaces contains duplicates")
		}
		disabled[name] = true
	}
	if disabled[v.WiFi.PrimaryInterface] && v.WiFi.PrimaryInterface != "" {
		return errors.New("wifi.primary_interface cannot be disabled")
	}
	if v.WiFi.IPv4.Mode != "dhcp" && v.WiFi.IPv4.Mode != "static" {
		return errors.New("wifi.ipv4.mode must be dhcp or static")
	}
	if v.WiFi.IPv4.Interface != "" && !interfaceName.MatchString(v.WiFi.IPv4.Interface) {
		return errors.New("wifi.ipv4.interface is invalid")
	}
	if v.WiFi.IPv4.Mode == "static" {
		if ip, _, err := net.ParseCIDR(v.WiFi.IPv4.Address); err != nil || ip.To4() == nil {
			return errors.New("wifi.ipv4.address must be a valid IPv4 CIDR")
		}
		if ip := net.ParseIP(v.WiFi.IPv4.Gateway); ip == nil || ip.To4() == nil {
			return errors.New("wifi.ipv4.gateway must be a valid IPv4 address")
		}
		for _, value := range v.WiFi.IPv4.DNS {
			if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
				return errors.New("wifi.ipv4.dns contains an invalid IPv4 address")
			}
		}
	}
	for ssid, profile := range v.WiFi.Profiles {
		if ssid == "" || len([]byte(ssid)) > 32 {
			return errors.New("wifi.profiles contains an invalid SSID")
		}
		if profile.Mode != "dhcp" && profile.Mode != "static" {
			return fmt.Errorf("wifi.profiles[%q].mode must be dhcp or static", ssid)
		}
		if profile.Mode != "static" {
			continue
		}
		if ip, _, err := net.ParseCIDR(profile.Address); err != nil || ip.To4() == nil {
			return fmt.Errorf("wifi.profiles[%q].address must be a valid IPv4 CIDR", ssid)
		}
		if ip := net.ParseIP(profile.Gateway); ip == nil || ip.To4() == nil {
			return fmt.Errorf("wifi.profiles[%q].gateway must be a valid IPv4 address", ssid)
		}
		for _, value := range profile.DNS {
			if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
				return fmt.Errorf("wifi.profiles[%q].dns contains an invalid IPv4 address", ssid)
			}
		}
	}
	if v.Samba.Mode != "guest" && v.Samba.Mode != "password" {
		return errors.New("samba.mode must be guest or password")
	}
	if matched, _ := regexp.MatchString(`^[A-Za-z0-9 _-]{1,32}$`, v.Samba.ShareName); !matched {
		return errors.New("samba.share_name contains unsupported characters")
	}
	if matched, _ := regexp.MatchString(`^[A-Za-z0-9_-]{1,15}$`, v.Samba.Workgroup); !matched {
		return errors.New("samba.workgroup contains unsupported characters")
	}
	if !mupihat.ValidInputCurrentProfile(v.MuPiHAT.CurrentLimitMA) {
		return errors.New("mupihat.current_limit_ma must be 1790, 2200 or 2700")
	}
	switch v.MuPiHAT.Revision {
	case "auto", "3.0", "3.1", "3.2":
	default:
		return errors.New("mupihat.revision must be auto, 3.0, 3.1 or 3.2")
	}
	profileNames := map[string]bool{}
	for _, profile := range v.MuPiHAT.Profiles {
		if strings.TrimSpace(profile.Name) == "" || profileNames[profile.Name] {
			return errors.New("mupihat battery profile names must be unique")
		}
		profileNames[profile.Name] = true
		if profile.V100 < profile.V75 || profile.V75 < profile.V50 || profile.V50 < profile.V25 || profile.V25 < profile.V0 {
			return fmt.Errorf("mupihat battery profile %s has invalid voltage order", profile.Name)
		}
	}
	if v.MuPiHAT.Enabled && !profileNames[v.MuPiHAT.SelectedBattery] {
		return errors.New("enabled MuPiHAT requires a selected battery profile")
	}
	switch v.MuPiHAT.BatteryIconStyle {
	case "modern", "round", "retro":
	default:
		return errors.New("mupihat.battery_icon_style must be modern, round or retro")
	}
	if v.MuPiHAT.BatteryWarningPercent < 1 || v.MuPiHAT.BatteryWarningPercent > 100 {
		return errors.New("mupihat.battery_warning_percent must be 1..100")
	}
	if v.MuPiHAT.BatteryWarningIntervalMinutes < 1 || v.MuPiHAT.BatteryWarningIntervalMinutes > 180 {
		return errors.New("mupihat.battery_warning_interval_minutes must be 1..180")
	}
	if v.MuPiHAT.BatteryImagePercent < 1 || v.MuPiHAT.BatteryImagePercent > 100 {
		return errors.New("mupihat.battery_image_percent must be 1..100")
	}
	if v.MuPiHAT.BatteryShutdownPercent < 1 || v.MuPiHAT.BatteryShutdownPercent > 100 {
		return errors.New("mupihat.battery_shutdown_percent must be 1..100")
	}
	if !(v.MuPiHAT.BatteryWarningPercent > v.MuPiHAT.BatteryImagePercent && v.MuPiHAT.BatteryImagePercent > v.MuPiHAT.BatteryShutdownPercent) {
		return errors.New("MuPiHAT battery thresholds must satisfy warning > image > shutdown")
	}
	if v.System.SwapPolicy != "keep" && v.System.SwapPolicy != "enabled" && v.System.SwapPolicy != "disabled" {
		return errors.New("system.swap_policy must be keep, enabled or disabled")
	}
	if v.System.WaitOnlinePolicy != "keep" && v.System.WaitOnlinePolicy != "enabled" && v.System.WaitOnlinePolicy != "disabled" {
		return errors.New("system.wait_online_policy must be keep, enabled or disabled")
	}
	if v.System.PerformanceMode != "balanced" && v.System.PerformanceMode != "performance" && v.System.PerformanceMode != "powersave" {
		return errors.New("system.performance_mode must be balanced, performance or powersave")
	}
	if v.System.InitialTurboSeconds < 0 || v.System.InitialTurboSeconds > 60 {
		return errors.New("system.initial_turbo_seconds must be 0..60")
	}
	if v.System.SDOverclockMHz != 0 && v.System.SDOverclockMHz != 75 && v.System.SDOverclockMHz != 100 {
		return errors.New("system.sd_overclock_mhz must be 0, 75 or 100")
	}
	if strings.TrimSpace(v.Theme) == "" {
		return errors.New("theme is required")
	}
	if v.RFID.DebounceMS < 0 || v.RFID.DebounceMS > 60000 {
		return errors.New("rfid.debounce_ms must be 0..60000")
	}
	if v.RFID.RemoveAction != "" && v.RFID.RemoveAction != "pause" && v.RFID.RemoveAction != "stop" {
		return errors.New("invalid RFID card removal action")
	}
	if v.RFID.SelectedReaderType != "" && v.RFID.SelectedReaderType != "hid-keyboard-wedge" && v.RFID.SelectedReaderType != "pn532-uart" && v.RFID.SelectedReaderType != "rc522-spi" && v.RFID.SelectedReaderType != "pn532-gpio-uart" && v.RFID.SelectedReaderType != "pn532-spi" && v.RFID.SelectedReaderType != "pn532-i2c" && v.RFID.SelectedReaderType != "pn5180-spi" {
		return errors.New("rfid.selected_reader_type must be hid-keyboard-wedge, pn532-uart, pn532-gpio-uart, pn532-spi, pn532-i2c, pn5180-spi or rc522-spi")
	}
	// pins tracks every GPIO line claimed by an enabled subsystem: they
	// all live on the same physical gpiochip0 address space, so a
	// collision between e.g. Buttons.PlayPause and Buttons.Next is just
	// as real as any other.
	pins := map[int]string{}
	claim := func(label string, pin int) error {
		if pin == 0 {
			return nil // 0 means "not configured" -- that action is simply unavailable
		}
		if other, taken := pins[pin]; taken {
			return fmt.Errorf("gpio pin %d is assigned to both %s and %s", pin, other, label)
		}
		pins[pin] = label
		return nil
	}
	if v.PowerButton.Enabled {
		if err := claim("power_button", v.PowerButton.Pin); err != nil {
			return err
		}
	}
	if v.Buttons.PowerLED.Enabled {
		if err := validateGPIOLED("power_led", v.Buttons.PowerLED); err != nil {
			return err
		}
		if err := claim("power_led", v.Buttons.PowerLED.Pin); err != nil {
			return err
		}
	}
	if v.Buttons.Enabled {
		for label, pin := range map[string]GPIOButtonPin{
			"play_pause": v.Buttons.PlayPause, "previous": v.Buttons.Previous, "next": v.Buttons.Next,
			"volume_up": v.Buttons.VolumeUp, "volume_down": v.Buttons.VolumeDown, "output_switch": v.Buttons.OutputSwitch,
		} {
			if pin.Disabled || pin.Pin == 0 {
				continue
			}
			if err := validateGPIOButtonPin(label, pin); err != nil {
				return err
			}
			if err := claim(label, pin.Pin); err != nil {
				return err
			}
			if pin.LED.Enabled {
				if err := validateGPIOLED(label+"_led", pin.LED); err != nil {
					return err
				}
				if err := claim(label+"_led", pin.LED.Pin); err != nil {
					return err
				}
			}
		}
	}
	if pin := v.Buttons.HeadphoneDetect; !pin.Disabled && pin.Pin != 0 {
		if pin.Pin < 2 || pin.Pin > 27 || pin.LED.Enabled {
			return errors.New("headphone detector requires a BCM header GPIO 2..27 and no LED")
		}
		if err := validateGPIOButtonPin("headphone_detect", pin); err != nil {
			return err
		}
		if err := claim("headphone_detect", pin.Pin); err != nil {
			return err
		}
		if (v.MuPiHAT.Enabled || v.OnOffShim.Enabled) && (pin.Pin == 4 || pin.Pin == 17) ||
			v.MuPiHAT.Enabled && (pin.Pin == 2 || pin.Pin == 3) ||
			v.MuPiHAT.AudioEnabled && (pin.Pin == 16 || pin.Pin == 18 || pin.Pin == 19 || pin.Pin == 21) {
			return errors.New("headphone detector GPIO is reserved by power or audio hardware")
		}
		if v.RFID.Enabled && ((v.RFID.SelectedReaderType == "rc522-spi" || v.RFID.SelectedReaderType == "pn532-spi" || v.RFID.SelectedReaderType == "pn5180-spi") && pin.Pin >= 7 && pin.Pin <= 11 ||
			v.RFID.SelectedReaderType == "pn532-gpio-uart" && (pin.Pin == 14 || pin.Pin == 15) ||
			v.RFID.SelectedReaderType == "pn532-i2c" && (pin.Pin == 2 || pin.Pin == 3)) {
			return errors.New("headphone detector GPIO is reserved by RFID")
		}
	}
	for _, pin := range []int{v.RFID.BusyPin, v.RFID.ResetPin} {
		if pin != 0 && (pin < 2 || pin > 27 || pin >= 7 && pin <= 11) {
			return errors.New("rfid.busy_pin and rfid.reset_pin must be free BCM header GPIOs, not the SPI pins 7..11")
		}
	}
	if v.RFID.Enabled && v.RFID.SelectedReaderType == "pn5180-spi" {
		busy, reset := v.RFID.BusyPin, v.RFID.ResetPin
		if busy == 0 {
			busy = 25
		}
		if reset == 0 {
			reset = 23
		}
		for _, pin := range []int{busy, reset} {
			if (v.MuPiHAT.Enabled || v.OnOffShim.Enabled) && (pin == 4 || pin == 17) ||
				v.MuPiHAT.Enabled && (pin == 2 || pin == 3) ||
				v.MuPiHAT.AudioEnabled && (pin == 16 || pin == 18 || pin == 19 || pin == 21) {
				return fmt.Errorf("gpio pin %d is reserved by power or audio hardware", pin)
			}
		}
		if err := claim("rfid_busy", busy); err != nil {
			return err
		}
		if err := claim("rfid_reset", reset); err != nil {
			return err
		}
	}
	if v.Rotary.Enabled {
		if v.Rotary.ClockPin < 1 || v.Rotary.ClockPin > 53 {
			return errors.New("rotary.clock_pin must be 1..53")
		}
		if v.Rotary.DataPin < 1 || v.Rotary.DataPin > 53 {
			return errors.New("rotary.data_pin must be 1..53")
		}
		if !validGPIOPullModes[v.Rotary.PullMode] {
			return errors.New("rotary.pull_mode must be up, down or none")
		}
		if v.Rotary.DebounceMS < 0 || v.Rotary.DebounceMS > 2000 {
			return errors.New("rotary.debounce_ms must be 0..2000")
		}
		if err := claim("rotary_clock", v.Rotary.ClockPin); err != nil {
			return err
		}
		if err := claim("rotary_data", v.Rotary.DataPin); err != nil {
			return err
		}
		if v.Rotary.PressPin != 0 {
			if v.Rotary.PressPin < 1 || v.Rotary.PressPin > 53 {
				return errors.New("rotary.press_pin must be 1..53")
			}
			if v.Rotary.PressAction == "" || v.Rotary.PressAction == "none" {
				return errors.New("rotary.press_action required when press_pin is configured")
			}
			if !validGPIOPullModes[v.Rotary.PressPullMode] {
				return errors.New("rotary.press_pull_mode must be up, down or none")
			}
			if v.Rotary.PressDebounceMS < 0 || v.Rotary.PressDebounceMS > 2000 {
				return errors.New("rotary.press_debounce_ms must be 0..2000")
			}
			if err := claim("rotary_press", v.Rotary.PressPin); err != nil {
				return err
			}
		}
	}
	if v.Rotary.PressAction != "" {
		switch v.Rotary.PressAction {
		case "none", "standby", "poweroff", "play_pause", "next", "forward", "output_switch":
		default:
			return errors.New("rotary.press_action is not supported")
		}
	}
	if v.Fan.Enabled {
		if v.Fan.Pin < 1 || v.Fan.Pin > 53 {
			return errors.New("fan.pin must be 1..53")
		}
		if v.Fan.Temp25 < 20 || v.Fan.Temp100 > 100 ||
			!(v.Fan.Temp25 < v.Fan.Temp50 && v.Fan.Temp50 < v.Fan.Temp75 && v.Fan.Temp75 < v.Fan.Temp100) {
			return errors.New("fan temperature thresholds must increase from 25% to 100% and stay within 20..100 C")
		}
		if err := claim("fan", v.Fan.Pin); err != nil {
			return err
		}
	}
	if v.Services.Gallery.PortraitZoom != "off" && v.Services.Gallery.PortraitZoom != "medium" && v.Services.Gallery.PortraitZoom != "strong" {
		return errors.New("services.gallery.portrait_zoom must be off, medium or strong")
	}
	if v.Services.Gallery.SlideshowFadeTenths < 0 || v.Services.Gallery.SlideshowFadeTenths > 50 {
		return errors.New("gallery fade must be 0..5 seconds in 0.1s steps")
	}
	if v.Services.Gallery.SlideshowShuffle != "off" && v.Services.Gallery.SlideshowShuffle != "album" && v.Services.Gallery.SlideshowShuffle != "all" {
		return errors.New("gallery shuffle must be off, album or all")
	}
	if v.Services.Gallery.SlideshowMotion != "subtle" && v.Services.Gallery.SlideshowMotion != "off" {
		return errors.New("services.gallery.slideshow_motion must be subtle or off")
	}
	if v.Services.Gallery.SlideshowIntervalSeconds < 5 || v.Services.Gallery.SlideshowIntervalSeconds > 60 {
		return errors.New("services.gallery.slideshow_interval_seconds must be between 5 and 60")
	}
	// Never allow the gallery NAS folder setting to escape a configured share.
	galleryPath := strings.ReplaceAll(strings.TrimSpace(v.Services.Gallery.NASFolder), "\\", "/")
	if galleryPath == "" || galleryPath == "." || strings.HasPrefix(galleryPath, "/") || strings.HasPrefix(galleryPath, "../") || galleryPath == ".." || strings.Contains(galleryPath, "/../") || strings.Contains(galleryPath, "//") || strings.Contains(galleryPath, "/./") || strings.HasSuffix(galleryPath, "/.") || strings.HasSuffix(galleryPath, "/..") {
		return errors.New("services.gallery.nas_folder must be a relative subdirectory inside the NAS share")
	}
	// Immich is configured by the administrator, but its URL and album
	// identifiers also pass through the public gallery's image routes.
	if v.Services.Gallery.ImmichEnabled || strings.TrimSpace(v.Services.Gallery.ImmichURL) != "" {
		u, err := url.Parse(v.Services.Gallery.ImmichURL)
		if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") ||
			u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			(u.Path != "" && u.Path != "/") {
			return errors.New("services.gallery.immich_url must be a valid http(s) server address")
		}
	}
	if len(v.Services.Gallery.ImmichAlbums) > 300 {
		return errors.New("services.gallery.immich_albums exceeds 300 selected albums")
	}
	seenImmichAlbums := make(map[string]bool, len(v.Services.Gallery.ImmichAlbums))
	for _, id := range v.Services.Gallery.ImmichAlbums {
		if len(id) > 128 || id == "" || id == "." || id == ".." ||
			strings.ContainsAny(id, "/\\\x00") || seenImmichAlbums[id] {
			return errors.New("services.gallery.immich_albums contains an invalid or duplicate album id")
		}
		seenImmichAlbums[id] = true
	}
	if !ValidSeekStepSeconds[v.Player.SeekStepSeconds] {
		return fmt.Errorf("player.seek_step_seconds must be one of 5, 10, 15, 30, got %d", v.Player.SeekStepSeconds)
	}
	if !ValidSeekButtonModes[v.Player.SeekButtons] {
		return fmt.Errorf("player.seek_buttons must be on or off, got %q", v.Player.SeekButtons)
	}
	if !ValidPlayerModes[v.Player.Mode] {
		return fmt.Errorf("player.mode must be dedicated or persistent, got %q", v.Player.Mode)
	}
	if !ValidMiniPlayerSizes[v.Player.MiniPlayerSize] {
		return fmt.Errorf("player.mini_player_size must be slim, standard or compact, got %q", v.Player.MiniPlayerSize)
	}
	if !ValidCoverLaunchAnimations[v.Player.CoverLaunchAnimation] {
		return fmt.Errorf("player.cover_launch_animation must be on or off, got %q", v.Player.CoverLaunchAnimation)
	}
	if !ValidSourceBadges[v.Player.StartupResume] {
		return fmt.Errorf("player.startup_resume must be on or off")
	}
	if err := validateLocalAlbumTap(v.Player); err != nil {
		return err
	}
	if !ValidTrackOrders[v.Player.TrackOrder] {
		return fmt.Errorf("player.track_order must be tags or filename, got %q", v.Player.TrackOrder)
	}
	if !ValidSourceBadges[v.Player.ResumePositions] {
		return fmt.Errorf("player.resume_positions must be on or off, got %q", v.Player.ResumePositions)
	}
	if !ValidSourceBadges[v.Player.SourceBadges] {
		return fmt.Errorf("player.source_badges must be on or off, got %q", v.Player.SourceBadges)
	}
	if !ValidSourceBadges[v.Player.ListeningBadges] {
		return fmt.Errorf("player.listening_badges must be on or off, got %q", v.Player.ListeningBadges)
	}
	if !ValidPlayerVisualizerStyles[v.Player.VisualizerStyle] {
		return fmt.Errorf("player.visualizer_style must be off, auto, bars, wave, dots, pulse, retro-peak, mirror-spectrum, fog, fireflies, aurora or particle-orb, got %q", v.Player.VisualizerStyle)
	}
	if !ValidPlayerVisualizerIntensities[v.Player.VisualizerIntensity] {
		return fmt.Errorf("player.visualizer_intensity must be calm, normal or lively, got %q", v.Player.VisualizerIntensity)
	}
	if !ValidPlayerVisualizerPlacements[v.Player.VisualizerPlacement] {
		return fmt.Errorf("player.visualizer_placement must be full, cover or controls, got %q", v.Player.VisualizerPlacement)
	}
	if !ValidKaraokeSources[v.Player.KaraokeSource] {
		return fmt.Errorf("player.karaoke_source must be auto, local or lrclib, got %q", v.Player.KaraokeSource)
	}
	if !ValidKaraokeDisplays[v.Player.KaraokeDisplay] {
		return fmt.Errorf("player.karaoke_display must be ball, word or line, got %q", v.Player.KaraokeDisplay)
	}
	return nil
}

// validGPIOPullModes are the only pull-resistor configurations Phase 6
// supports; "none" means the caller must provide external biasing.
var validGPIOPullModes = map[string]bool{"up": true, "down": true, "none": true}

func validateGPIOLED(label string, led GPIOLEDSettings) error {
	if !led.Enabled {
		return nil
	}
	if led.Pin < 1 || led.Pin > 53 {
		return fmt.Errorf("gpio.%s.pin must be 1..53 when enabled", label)
	}
	return nil
}

func validateGPIOButtonPin(label string, pin GPIOButtonPin) error {
	if pin.Pin == 0 {
		return nil
	}
	// BCM GPIO numbering on every currently supported Pi (3/4/5) tops out
	// well below 60; rejecting anything outside a generous 0..53 range
	// catches obvious typos/garbage without hardcoding a narrower,
	// board-specific usable-pin list here.
	if pin.Pin < 0 || pin.Pin > 53 {
		return fmt.Errorf("gpio.%s.pin %d is out of range", label, pin.Pin)
	}
	if !validGPIOPullModes[pin.PullMode] {
		return fmt.Errorf("gpio.%s.pull_mode must be up, down or none", label)
	}
	if pin.DebounceMS < 0 || pin.DebounceMS > 2000 {
		return fmt.Errorf("gpio.%s.debounce_ms must be 0..2000", label)
	}
	return nil
}

func defaultBatteryProfiles() []BatteryProfile {
	return []BatteryProfile{
		{Name: "Ansmann 2S1P", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700, Warning: 7000, Shutdown: 6800},
		{Name: "ENERpower 2S2P 10.000mAh", V100: 8000, V75: 7700, V50: 7300, V25: 6900, V0: 6000, Warning: 6500, Shutdown: 6150},
		{Name: "USB-C mode (no battery)", V100: 1, V75: 1, V50: 1, V25: 1, V0: 1, Warning: 0, Shutdown: 0},
		{Name: "Custom", V100: 8100, V75: 7800, V50: 7400, V25: 7000, V0: 6700, Warning: 7000, Shutdown: 6800},
	}
}

var customThemeColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

var validCustomThemeFonts = map[string]bool{
	"dejavu-sans": true, "sniglet": true, "comic-neue": true, "bubblegum-sans": true,
	"patrick-hand": true, "kalam": true, "caveat": true, "dancing-script": true,
	"pacifico": true, "great-vibes": true, "almendra": true, "marcellus": true,
	"bebas-neue": true, "rajdhani": true, "chakra-petch": true, "audiowide": true,
	"silkscreen": true, "press-start-2p": true,
}

func defaultCustomThemeSettings() CustomThemeSettings {
	return CustomThemeSettings{
		Background: "#0B0D11", Status: "#0A0C10", StatusAccent: "#F59ACA", StatusShape: "edge", StatusShadow: "soft",
		Panel: "#202632", Card: "#141820", Text: "#F7F7FA", Muted: "#9AA3B2", Heading: "#F7F7FA",
		Accent: "#F59ACA", Accent2: "#FFB8D8", Line: "#2A313D",
		Version: 2, Font: "dejavu-sans", RadiusPercent: 100, StatusOpacityPct: 82, StatusBorderWidth: 1, BorderWidth: 1,
	}
}

func normalizeCustomTheme(v *CustomThemeSettings) {
	d := defaultCustomThemeSettings()
	empty := *v == (CustomThemeSettings{})
	legacyStatusBorder := v.Version == 0
	if v.Background == "" {
		v.Background = d.Background
	}
	if v.Status == "" {
		v.Status = d.Status
	}
	if v.StatusAccent == "" {
		// Before schema v2 the status bar had no accent of its own and used the
		// theme accent; keep that look for upgraded custom themes.
		if v.Version < 2 && v.Accent != "" {
			v.StatusAccent = v.Accent
		} else {
			v.StatusAccent = d.StatusAccent
		}
	}
	if v.StatusShape == "" {
		v.StatusShape = d.StatusShape
	}
	if v.StatusShadow == "" {
		v.StatusShadow = d.StatusShadow
	}
	if v.Panel == "" {
		v.Panel = d.Panel
	}
	if v.Card == "" {
		v.Card = d.Card
	}
	if v.Text == "" {
		v.Text = d.Text
	}
	if v.Muted == "" {
		v.Muted = d.Muted
	}
	if v.Heading == "" {
		v.Heading = d.Heading
	}
	if v.Accent == "" {
		v.Accent = d.Accent
	}
	if v.Accent2 == "" {
		v.Accent2 = d.Accent2
	}
	if v.Line == "" {
		v.Line = d.Line
	}
	if v.Font == "" {
		v.Font = d.Font
	}
	// Zero is a valid deliberate value for opacity/radius/borders. Only a
	// completely missing legacy payload gets the editor defaults; once a custom
	// theme has been saved, fully transparent/square/borderless choices survive
	// switching to another theme.
	if empty {
		v.StatusOpacityPct = d.StatusOpacityPct
		v.RadiusPercent = d.RadiusPercent
		v.StatusBorderWidth = d.StatusBorderWidth
		v.BorderWidth = d.BorderWidth
	} else if legacyStatusBorder {
		// status_border_width did not exist before custom-theme schema v1.
		// Preserve the old visual default instead of silently making existing
		// custom themes borderless on upgrade.
		v.StatusBorderWidth = d.StatusBorderWidth
	}
	v.Version = d.Version
}

// RelativeStartupVolume converts a 0..100 UI value to the physical
// 0..MaxVolume scale used by mpv, PipeWire and Spotify Soloist.
func RelativeStartupVolume(percent, max int) int {
	if percent <= 0 || max <= 0 {
		return 0
	}
	if percent >= 100 {
		return max
	}
	return (percent*max + 50) / 100
}

// StartupVolumeDisplayPercent reports the relative equivalent of legacy
// absolute startup_volume without modifying a currently saved setting.
func StartupVolumeDisplayPercent(audio AudioSettings) int {
	if audio.StartupVolumeRelative {
		return audio.StartupVolumePercent
	}
	if audio.MaxVolume <= 0 {
		return 0
	}
	return min(100, max(0, (audio.StartupVolume*100+audio.MaxVolume/2)/audio.MaxVolume))
}

func normalizeBoxSettings(v *BoxSettings) {
	if v.Display.EffectsMode == "" {
		switch v.Display.SnowEffect {
		case "always":
			v.Display.EffectsMode = "snow"
		case "december":
			v.Display.EffectsMode = "snow-december"
		default:
			v.Display.EffectsMode = "off"
		}
	}
	if v.Display.EffectsSeasons == nil && v.Display.EffectsMode == "auto" {
		v.Display.EffectsSeasons = []string{"christmas", "newyear", "carnival", "summer", "autumn"}
	}
	if v.Display.EffectsBirthdays == nil {
		v.Display.EffectsBirthdays = []string{}
	}
	if v.Display.EffectsIntensity == "" {
		v.Display.EffectsIntensity = "low"
	}
	if v.Display.SnowEffect == "" {
		v.Display.SnowEffect = "off"
	}
	if v.Display.LayoutMode == "" || v.Display.LayoutMode == "auto" {
		v.Display.LayoutMode = "landscape"
	}
	if v.Audio.VolumeStepPercent == 0 {
		v.Audio.VolumeStepPercent = 5
	}
	// Opt-in preserves old absolute settings until the user saves the new UI.
	if v.Audio.StartupVolumeRelative && v.Audio.StartupVolumePercent >= 0 && v.Audio.StartupVolumePercent <= 100 {
		v.Audio.StartupVolume = RelativeStartupVolume(v.Audio.StartupVolumePercent, v.Audio.MaxVolume)
	}
	if v.Power.StandbyBatteryShutdownPercent == 0 {
		v.Power.StandbyBatteryShutdownPercent = DefaultStandbyBatteryShutdownPercent
	}
	normalizeCustomTheme(&v.CustomTheme)
	if strings.TrimSpace(v.SmartHome.HomeAssistantDiscovery) == "" {
		v.SmartHome.HomeAssistantDiscovery = "enabled"
	} else {
		v.SmartHome.HomeAssistantDiscovery = strings.ToLower(strings.TrimSpace(v.SmartHome.HomeAssistantDiscovery))
	}
	if v.Output.HeadphonesMaxVolume == 0 {
		v.Output.HeadphonesMaxVolume = 30
	}
	v.Output.HeadphonesSink = strings.TrimSpace(v.Output.HeadphonesSink)
	if strings.TrimSpace(v.Output.TargetID) == "" {
		v.Output.TargetID = "local"
	} else {
		v.Output.TargetID = strings.TrimSpace(v.Output.TargetID)
	}
	var pair []string // a new slice, other copies of the settings share the old one
	for _, address := range v.Output.BluetoothPair {
		pair = append(pair, strings.ToUpper(strings.TrimSpace(address)))
	}
	v.Output.BluetoothPair = pair
	v.Output.BluetoothPairActive = v.Output.BluetoothPartner() != ""
	if len(v.Bluetooth.DeviceNames) > 0 {
		normalized := make(map[string]string, len(v.Bluetooth.DeviceNames))
		for address, name := range v.Bluetooth.DeviceNames {
			address = strings.ToUpper(strings.TrimSpace(address))
			name = strings.TrimSpace(name)
			if !bluetoothDeviceAddressRE.MatchString(address) || name == "" {
				continue
			}
			if len([]rune(name)) > 80 {
				name = string([]rune(name)[:80])
			}
			normalized[address] = name
		}
		v.Bluetooth.DeviceNames = normalized
	}
	// Spotify Soloist is the default playback backend; go-librespot stays selectable for exceptions
	// (it plays through ALSA and does not follow Bluetooth outputs).
	if strings.TrimSpace(v.Providers.Spotify.PlaybackBackend) == "" {
		v.Providers.Spotify.PlaybackBackend = "soloist"
	}
	v.Providers.MusicAssistant.ServerURL = strings.TrimRight(strings.TrimSpace(v.Providers.MusicAssistant.ServerURL), "/")
	v.Providers.MusicAssistant.PlayerID = strings.TrimSpace(v.Providers.MusicAssistant.PlayerID)
	v.Providers.Jellyfin.ServerURL = strings.TrimRight(strings.TrimSpace(v.Providers.Jellyfin.ServerURL), "/")
	v.Providers.Jellyfin.UserID = strings.TrimSpace(v.Providers.Jellyfin.UserID)
	v.Providers.Jellyfin.LibraryID = strings.TrimSpace(v.Providers.Jellyfin.LibraryID)
	if strings.TrimSpace(v.ParentalControl.AllowedStart) == "" {
		v.ParentalControl.AllowedStart = "06:00"
	}
	if strings.TrimSpace(v.ParentalControl.AllowedEnd) == "" {
		v.ParentalControl.AllowedEnd = "21:00"
	}
	if v.ParentalControl.FadeOutSeconds == 0 {
		v.ParentalControl.FadeOutSeconds = 20
	}
	if v.ParentalControl.DailyLimitsMinutes == nil {
		v.ParentalControl.DailyLimitsMinutes = map[string]int{}
	} else {
		normalizedLimits := map[string]int{}
		for day, minutes := range v.ParentalControl.DailyLimitsMinutes {
			day = strings.ToLower(strings.TrimSpace(day))
			if day != "" {
				normalizedLimits[day] = minutes
			}
		}
		v.ParentalControl.DailyLimitsMinutes = normalizedLimits
	}
	if v.ParentalControl.GameLimitsMinutes == nil {
		v.ParentalControl.GameLimitsMinutes = map[string]int{}
	} else {
		normalized := map[string]int{}
		for day, minutes := range v.ParentalControl.GameLimitsMinutes {
			day = strings.ToLower(strings.TrimSpace(day))
			if day != "" {
				normalized[day] = minutes
			}
		}
		v.ParentalControl.GameLimitsMinutes = normalized
	}
	if len(v.ParentalControl.GameUnrestrictedApps) > 0 {
		seen := map[string]bool{}
		allowed := make([]string, 0, len(v.ParentalControl.GameUnrestrictedApps))
		for _, id := range v.ParentalControl.GameUnrestrictedApps {
			id = strings.TrimSpace(id)
			if id == "builtin.mupi" {
				id = "official.mupi-lost-notes"
			}
			if id != "" && !seen[id] {
				seen[id] = true
				allowed = append(allowed, id)
			}
		}
		sort.Strings(allowed)
		v.ParentalControl.GameUnrestrictedApps = allowed
	}
	for i := range v.ParentalControl.QuietWindows {
		window := &v.ParentalControl.QuietWindows[i]
		window.Name = strings.TrimSpace(window.Name)
		window.Start = strings.TrimSpace(window.Start)
		window.End = strings.TrimSpace(window.End)
		seenDays := map[string]bool{}
		days := make([]string, 0, len(window.Weekdays))
		for _, day := range window.Weekdays {
			day = strings.ToLower(strings.TrimSpace(day))
			if day == "" || seenDays[day] {
				continue
			}
			seenDays[day] = true
			days = append(days, day)
		}
		window.Weekdays = days
	}
	mergeBlockedProviders(&v.ParentalControl)
	if len(v.ParentalControl.BlockedProviders) > 0 {
		seen := map[string]bool{}
		normalized := make([]string, 0, len(v.ParentalControl.BlockedProviders))
		for _, provider := range v.ParentalControl.BlockedProviders {
			provider = strings.ToLower(strings.TrimSpace(provider))
			if provider == "" || seen[provider] {
				continue
			}
			seen[provider] = true
			normalized = append(normalized, provider)
		}
		sort.Strings(normalized)
		v.ParentalControl.BlockedProviders = normalized
	}
	if len(v.ParentalControl.CameraApprovedApps) > 0 {
		seen := map[string]bool{}
		approved := make([]string, 0, len(v.ParentalControl.CameraApprovedApps))
		for _, id := range v.ParentalControl.CameraApprovedApps {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			approved = append(approved, id)
		}
		sort.Strings(approved)
		v.ParentalControl.CameraApprovedApps = approved
	}
	if v.Services.CommunityApps == nil {
		// Migrate the former shared switch once; later Games changes are independent.
		v.Services.CommunityApps = &CommunityAppsServiceSettings{Enabled: v.Services.Games.Enabled}
	}
	if v.Services.Games.AllowedGames == nil {
		v.Services.Games.AllowedGames = []string{"memory"}
	} else {
		allowed := make([]string, 0, len(v.Services.Games.AllowedGames))
		retired := false
		for _, id := range v.Services.Games.AllowedGames {
			if id == "mupi" {
				retired = true
				continue
			}
			allowed = append(allowed, id)
		}
		if retired {
			v.Services.Games.AllowedGames = allowed
			if len(allowed) == 0 {
				v.Services.Games.Enabled = false
			}
		}
	}
	v.Services.Sendspin.PlayerName = strings.TrimSpace(v.Services.Sendspin.PlayerName)
	if len([]rune(v.Services.Sendspin.PlayerName)) > 80 {
		v.Services.Sendspin.PlayerName = string([]rune(v.Services.Sendspin.PlayerName)[:80])
	}
	if strings.TrimSpace(v.Services.Sendspin.PreferredCodec) == "" {
		v.Services.Sendspin.PreferredCodec = "pcm"
	}
	if v.Services.Sendspin.BufferMS == 0 {
		v.Services.Sendspin.BufferMS = 150
	}
	v.TTS.Provider = strings.ToLower(strings.TrimSpace(v.TTS.Provider))
	if v.TTS.Provider == "offline" {
		v.TTS.Provider = "piper"
	}
	if v.TTS.Provider == "" && strings.TrimSpace(v.TTS.VoiceID) != "" {
		v.TTS.Provider = "piper"
	}
	v.TTS.ProviderRegion = strings.ToLower(strings.TrimSpace(v.TTS.ProviderRegion))
	if v.TTS.BackgroundCPUPercent == 0 {
		v.TTS.BackgroundCPUPercent = 30
	}
	v.AdminLanguage = strings.ToLower(strings.TrimSpace(v.AdminLanguage))
	if v.AdminLanguage == "" {
		v.AdminLanguage = "en"
	}
	if v.Audio.KnisterschutzMode == "" {
		v.Audio.KnisterschutzMode = "off"
	}
	v.Audio.StartSoundID = strings.TrimSpace(v.Audio.StartSoundID)
	v.Audio.ShutdownSoundID = strings.TrimSpace(v.Audio.ShutdownSoundID)
	v.Audio.ButtonSoundID = strings.TrimSpace(v.Audio.ButtonSoundID)
	v.Audio.NotificationSoundID = strings.TrimSpace(v.Audio.NotificationSoundID)
	if v.Audio.NotificationSoundID == "" {
		v.Audio.NotificationSoundID = "notification_bubble_pop"
	}
	if !v.Audio.SystemSoundsConfigured {
		v.Audio.SystemSoundsConfigured = true
		v.Audio.StartSoundEnabled = true
		v.Audio.ShutdownSoundEnabled = false
		v.Audio.ButtonSoundEnabled = false
	}
	if v.Audio.StartSoundID == "" {
		v.Audio.StartSoundID = "startup_soft_retro"
	}
	if v.Audio.ShutdownSoundID == "" {
		v.Audio.ShutdownSoundID = "shutdown_mupibox_chime"
	}
	if v.Audio.ButtonSoundID == "" {
		v.Audio.ButtonSoundID = "classic_powerbutton"
	}
	if v.Display.IdleTimeoutSeconds == 0 && v.Display.IdleOffMinutes > 0 {
		v.Display.IdleTimeoutSeconds = v.Display.IdleOffMinutes * 60
	}
	v.Display.ClockFormat = strings.ToLower(strings.TrimSpace(v.Display.ClockFormat))
	if v.Display.ClockFormat == "" {
		v.Display.ClockFormat = "24h"
	}
	v.Display.IdleOffMinutes = 0
	v.Display.IdleAction = strings.ToLower(strings.TrimSpace(v.Display.IdleAction))
	if v.Display.IdleAction == "" {
		v.Display.IdleAction = "off"
	}
	if v.Display.IdleBrightness == 0 {
		v.Display.IdleBrightness = 20
	}
	if !v.Display.IdleStepsConfigured {
		migrateIdleSteps(v)
	}
	if v.Display.IdlePlaying == nil {
		v.Display.IdlePlaying = []IdleStep{}
	}
	if v.Display.IdleStopped == nil {
		v.Display.IdleStopped = []IdleStep{}
	}
	for i := range v.Display.IdlePlaying {
		v.Display.IdlePlaying[i].Action = strings.ToLower(strings.TrimSpace(v.Display.IdlePlaying[i].Action))
	}
	for i := range v.Display.IdleStopped {
		v.Display.IdleStopped[i].Action = strings.ToLower(strings.TrimSpace(v.Display.IdleStopped[i].Action))
	}
	if first := v.Display.IdleStopped; len(first) > 0 && idleActionDepth[first[0].Action] <= 3 {
		v.Display.IdleTimeoutSeconds, v.Display.IdleAction = first[0].AfterSeconds, first[0].Action
	} else {
		v.Display.IdleTimeoutSeconds, v.Display.IdleAction = 0, "off"
	}
	if !v.Display.ScreensaverConfigured {
		v.Display.ScreensaverConfigured = true
		v.Display.ScreensaverStyle = "pixel-worm"
		v.Display.ScreensaverBackground = "#020305"
		v.Display.ScreensaverColorMode = "rainbow"
		v.Display.ScreensaverColor = "#55FFAA"
		v.Display.ScreensaverPixelSize = 14
		v.Display.ScreensaverLength = 26
		v.Display.ScreensaverSpeedMS = 125
		v.Display.ScreensaverTurboEnabled = true
		v.Display.ScreensaverTurboChance = 4
	}
	v.Display.ScreensaverStyle = strings.ToLower(strings.TrimSpace(v.Display.ScreensaverStyle))
	if v.Display.ScreensaverStyle == "" {
		v.Display.ScreensaverStyle = "pixel-worm"
	}
	v.Display.ScreensaverColorMode = strings.ToLower(strings.TrimSpace(v.Display.ScreensaverColorMode))
	if v.Display.ScreensaverColorMode == "" {
		v.Display.ScreensaverColorMode = "rainbow"
	}
	v.Display.ScreensaverBackground = strings.ToUpper(strings.TrimSpace(v.Display.ScreensaverBackground))
	if v.Display.ScreensaverBackground == "" {
		v.Display.ScreensaverBackground = "#020305"
	}
	v.Display.ScreensaverColor = strings.ToUpper(strings.TrimSpace(v.Display.ScreensaverColor))
	if v.Display.ScreensaverColor == "" {
		v.Display.ScreensaverColor = "#55FFAA"
	}
	if v.Display.ScreensaverPixelSize == 0 {
		v.Display.ScreensaverPixelSize = 14
	}
	if v.Display.ScreensaverLength == 0 {
		v.Display.ScreensaverLength = 26
	}
	if v.Display.ScreensaverSpeedMS == 0 {
		v.Display.ScreensaverSpeedMS = 125
	}
	if v.Display.ScreensaverTurboChance == 0 {
		v.Display.ScreensaverTurboChance = 4
	}
	if v.Display.NightBrightness == 0 {
		v.Display.NightBrightness = 30
	}
	if v.Display.NightPlace != nil {
		place := *v.Display.NightPlace
		place.Name = strings.TrimSpace(place.Name)
		place.Latitude = math.Round(place.Latitude*10) / 10
		place.Longitude = math.Round(place.Longitude*10) / 10
		v.Display.NightPlace = &place
	}
	for i := range v.Display.NightWindows {
		window := &v.Display.NightWindows[i]
		window.Start = strings.TrimSpace(window.Start)
		window.End = strings.TrimSpace(window.End)
		seenDays := map[string]bool{}
		days := make([]string, 0, len(window.Weekdays))
		for _, day := range window.Weekdays {
			day = strings.ToLower(strings.TrimSpace(day))
			if day == "" || seenDays[day] {
				continue
			}
			seenDays[day] = true
			days = append(days, day)
		}
		window.Weekdays = days
	}
	if !v.Illumination.Configured {
		v.Illumination.Configured = true
		v.Illumination.ActiveBrightness = 100
		v.Illumination.IdleBrightness = 20
		// Existing boxes had permanently-on LEDs. Keep both follow policies
		// opt-in so an upgrade never changes enclosure lighting unexpectedly.
		v.Illumination.FollowDisplayIdle = false
		v.Illumination.FollowNight = false
	}
	if strings.TrimSpace(v.Display.UISize) == "" {
		// Internal values deliberately preserve the legacy visual sizes:
		//   normal = former "Normal" -> user-visible "Klein"
		//   large  = former "Groß"   -> user-visible "Normal" (new default)
		//   xlarge = new             -> user-visible "Groß"
		// This keeps existing boxes visually stable while making the
		// medium size the default for fresh installations.
		v.Display.UISize = "large"
	}
	// Migrate the first image-background implementation, where positive
	// app_background_dim meant a black overlay. The new canonical control is
	// symmetric: negative values darken, positive values brighten, zero is
	// neutral. Clearing the legacy field prevents the migration from being
	// re-applied after a user deliberately chooses neutral.
	if v.Display.AppBackgroundAdjustment == 0 && v.Display.AppBackgroundDim > 0 {
		v.Display.AppBackgroundAdjustment = -v.Display.AppBackgroundDim
	}
	v.Display.AppBackgroundDim = 0
	if strings.TrimSpace(v.Display.AppBackgroundSource) == "" {
		v.Display.AppBackgroundSource = "theme"
	}
	if v.Display.AppBackgroundSource != "library" {
		v.Display.AppBackgroundID = ""
	}
	if strings.TrimSpace(v.Display.PlayerArtworkBackgroundStyle) == "" {
		if v.Display.PlayerArtworkBackground {
			v.Display.PlayerArtworkBackgroundStyle = "dark"
		} else {
			v.Display.PlayerArtworkBackgroundStyle = "off"
		}
	}
	v.Display.PlayerArtworkBackground = v.Display.PlayerArtworkBackgroundStyle != "off"
	if strings.TrimSpace(v.Display.SplashMode) == "" {
		v.Display.SplashMode = "theme"
	}
	if strings.TrimSpace(v.ContentDisplay.Mode) == "" {
		// "vertical" is the safest, most performance-proven default
		// (reuses the already hardware-accepted Phase 10 ListView
		// virtualization approach, see §15.3) -- coverflow is opt-in.
		v.ContentDisplay.Mode = "vertical"
	}
	if v.ContentDisplay.Overrides == nil {
		v.ContentDisplay.Overrides = map[string]string{}
	}
	if v.WiFi.IPv4.Mode == "" {
		v.WiFi.IPv4.Mode = "dhcp"
	}
	if v.WiFi.Profiles == nil {
		v.WiFi.Profiles = map[string]WiFiNetworkSettings{}
	}
	for ssid, profile := range v.WiFi.Profiles {
		if profile.Mode == "" {
			profile.Mode = "dhcp"
			v.WiFi.Profiles[ssid] = profile
		}
	}
	if v.Samba.Mode == "" {
		// Modern Windows clients (especially Windows 11) block insecure SMB
		// guest logons by default. Keep Samba disabled by default, but make
		// authenticated access the safe/client-compatible default once enabled.
		v.Samba.Mode = "password"
	}
	if v.Samba.ShareName == "" {
		v.Samba.ShareName = "MuPiBox"
	}
	if v.Samba.Workgroup == "" {
		v.Samba.Workgroup = "WORKGROUP"
	}
	// Legacy releases had independent "MuPiHAT audio" and "MuPiHAT"
	// switches. AudioEnabled necessarily means the HAT is physically in use,
	// so collapse that old contradictory state into the new single master
	// switch on load/save. New clients clear AudioEnabled when disabling the HAT.
	if v.MuPiHAT.AudioEnabled {
		v.MuPiHAT.Enabled = true
	}
	if len(v.MuPiHAT.Profiles) == 0 {
		v.MuPiHAT.Profiles = defaultBatteryProfiles()
	}
	if v.MuPiHAT.SelectedBattery == "" {
		v.MuPiHAT.SelectedBattery = "USB-C mode (no battery)"
	}
	if v.MuPiHAT.BatteryIconStyle == "" {
		v.MuPiHAT.BatteryIconStyle = "modern"
	}
	if v.MuPiHAT.CurrentLimitMA == 0 {
		v.MuPiHAT.CurrentLimitMA = 1790
	}
	if !v.MuPiHAT.BatteryAlertsConfigured {
		v.MuPiHAT.BatteryAlertsConfigured = true
		v.MuPiHAT.BatteryWarningEnabled = false
		v.MuPiHAT.BatteryWarningPercent = 20
		v.MuPiHAT.BatteryWarningIntervalMinutes = 5
		v.MuPiHAT.BatteryWarningSoundID = "battery_low_oyster"
		v.MuPiHAT.BatteryImagePercent = 10
		v.MuPiHAT.BatteryAutoShutdownEnabled = true
		v.MuPiHAT.BatteryShutdownPercent = 5
	}
	v.MuPiHAT.BatteryWarningSoundID = strings.TrimSpace(v.MuPiHAT.BatteryWarningSoundID)
	if v.MuPiHAT.BatteryWarningPercent == 0 {
		v.MuPiHAT.BatteryWarningPercent = 20
	}
	if v.MuPiHAT.BatteryWarningIntervalMinutes == 0 {
		v.MuPiHAT.BatteryWarningIntervalMinutes = 5
	}
	if v.MuPiHAT.BatteryWarningSoundID == "" {
		v.MuPiHAT.BatteryWarningSoundID = "battery_low_oyster"
	}
	if v.MuPiHAT.BatteryImagePercent == 0 {
		v.MuPiHAT.BatteryImagePercent = 10
	}
	if v.MuPiHAT.BatteryShutdownPercent == 0 {
		v.MuPiHAT.BatteryShutdownPercent = 5
	}
	if v.MuPiHAT.Revision == "" {
		v.MuPiHAT.Revision = "auto"
	}
	if v.System.SwapPolicy == "" {
		v.System.SwapPolicy = "keep"
	}
	if v.System.WaitOnlinePolicy == "" {
		v.System.WaitOnlinePolicy = "keep"
	}
	if v.System.PerformanceMode == "" {
		v.System.PerformanceMode = "balanced"
	}
	if v.RFID.DebounceMS == 0 {
		v.RFID.DebounceMS = 1500 // matches internal/rfid.DefaultDebounceWindow
	}
	if strings.TrimSpace(v.Services.Gallery.NASFolder) == "" {
		v.Services.Gallery.NASFolder = "Fotos"
	}
	if v.Services.Gallery.SlideshowIntervalSeconds == 0 {
		v.Services.Gallery.SlideshowIntervalSeconds = 10
	}
	if !v.Services.Gallery.SlideshowFadeConfigured {
		// A legacy box should keep its existing short image crossfade.
		// After the field has been configured, 0 is a real hard-cut setting.
		v.Services.Gallery.SlideshowFadeTenths = 2
		v.Services.Gallery.SlideshowFadeConfigured = true
	}
	if v.Services.Gallery.SlideshowShuffle == "" {
		v.Services.Gallery.SlideshowShuffle = "off"
	}
	if v.Services.Gallery.SlideshowMotion == "" {
		v.Services.Gallery.SlideshowMotion = "subtle"
	}
	if v.Services.Gallery.PortraitZoom == "" {
		v.Services.Gallery.PortraitZoom = "medium"
	}
	if v.Player.SeekStepSeconds == 0 {
		v.Player.SeekStepSeconds = 10
	}
	if strings.TrimSpace(v.Player.SeekButtons) == "" {
		v.Player.SeekButtons = "on"
	}
	if strings.TrimSpace(v.Player.Mode) == "" {
		v.Player.Mode = "dedicated"
	}
	if strings.TrimSpace(v.Player.MiniPlayerSize) == "" || v.Player.MiniPlayerSize == "large" {
		// Migrate removed Large layout to the backwards-compatible Normal layout.
		v.Player.MiniPlayerSize = "standard"
	}
	if strings.TrimSpace(v.Player.CoverLaunchAnimation) == "" {
		// Keep the current behaviour for pre-setting and backup restores.
		v.Player.CoverLaunchAnimation = "on"
	}
	if strings.TrimSpace(v.Player.StartupResume) == "" {
		v.Player.StartupResume = "off"
	}
	if v.Player.LocalAlbumTapMode == "" {
		v.Player.LocalAlbumTapMode = "direct"
	}
	if v.Player.TrackOrder == "" {
		v.Player.TrackOrder = "tags"
	}
	if strings.TrimSpace(v.Player.ResumePositions) == "" {
		v.Player.ResumePositions = "on"
	}
	if strings.TrimSpace(v.Player.SourceBadges) == "" {
		// Previously unconfigured boxes remain visually unchanged.
		v.Player.SourceBadges = "off"
	}
	if strings.TrimSpace(v.Player.ListeningBadges) == "" {
		// Opt-in to avoid adding badges to existing installations unexpectedly.
		v.Player.ListeningBadges = "off"
	}
	if strings.TrimSpace(v.Player.VisualizerStyle) == "" {
		v.Player.VisualizerStyle = "off"
	}
	if strings.TrimSpace(v.Player.VisualizerIntensity) == "" {
		v.Player.VisualizerIntensity = "normal"
	}
	if strings.TrimSpace(v.Player.VisualizerPlacement) == "" {
		v.Player.VisualizerPlacement = "cover"
	}
	if strings.TrimSpace(v.Player.KaraokeSource) == "" {
		// A missing source marks settings written by a pre-karaoke build.
		// Seed the child-friendly defaults once while keeping karaoke itself opt-in.
		v.Player.KaraokeSource = "auto"
		v.Player.KaraokeDisplay = "ball"
		v.Player.KaraokeShowPrevious = true
		v.Player.KaraokeShowNext = true
		v.Player.KaraokeCache = true
	}
	if strings.TrimSpace(v.Player.KaraokeDisplay) == "" {
		v.Player.KaraokeDisplay = "ball"
	}
	if v.Update.Channel == "" {
		v.Update.Channel = "auto"
	}
	if strings.TrimSpace(v.Update.ManifestSource) == "" {
		v.Update.ManifestSource = "https://releases.mupibox.de/manifest.json"
	}
	if v.Fan.Pin == 0 {
		v.Fan.Pin = 12
	}
	if v.Fan.Temp25 == 0 && v.Fan.Temp50 == 0 && v.Fan.Temp75 == 0 && v.Fan.Temp100 == 0 {
		v.Fan.Temp25, v.Fan.Temp50, v.Fan.Temp75, v.Fan.Temp100 = 45, 55, 65, 75
	}
	if strings.TrimSpace(v.Rotary.PullMode) == "" {
		v.Rotary.PullMode = "up"
	}
	if v.Rotary.PressPullMode == "" {
		v.Rotary.PressPullMode = "up"
	}
	if v.Rotary.PressAction == "" {
		v.Rotary.PressAction = "none"
	}
	if v.Rotary.PressPin != 0 && v.Rotary.PressDebounceMS == 0 {
		v.Rotary.PressDebounceMS = 50
	}
	if (v.Rotary.ClockPin != 0 || v.Rotary.DataPin != 0 || v.Rotary.Enabled) && v.Rotary.DebounceMS == 0 {
		v.Rotary.DebounceMS = 2
	}
	for _, pin := range []*GPIOButtonPin{&v.Buttons.PlayPause, &v.Buttons.Previous, &v.Buttons.Next, &v.Buttons.VolumeUp, &v.Buttons.VolumeDown, &v.Buttons.OutputSwitch, &v.Buttons.HeadphoneDetect} {
		if pin.Pin != 0 && pin.PullMode == "" {
			pin.PullMode = "up" // sensible default; never assumed for an unconfigured (Pin==0) action
		}
		if pin.Pin != 0 && pin.DebounceMS == 0 {
			pin.DebounceMS = 50
		}
	}
	// MuPiHAT+ J15 is the manufacturer-defined illuminated power-button LED.
	// It is wired to BCM GPIO13 (PWM-capable). Existing installations receive
	// the pin preset once; if MuPiHAT is already enabled, the LED also becomes
	// active unless GPIO13 is already used by another configured subsystem.
	if v.Buttons.PowerLED.Pin == 0 {
		v.Buttons.PowerLED.Pin = 13
		pin13Used := !v.Buttons.HeadphoneDetect.Disabled && v.Buttons.HeadphoneDetect.Pin == 13
		if v.Buttons.Enabled {
			for _, pin := range []GPIOButtonPin{v.Buttons.PlayPause, v.Buttons.Previous, v.Buttons.Next, v.Buttons.VolumeUp, v.Buttons.VolumeDown, v.Buttons.OutputSwitch} {
				if pin.Disabled {
					continue
				}
				if pin.Pin == 13 || (pin.LED.Enabled && pin.LED.Pin == 13) {
					pin13Used = true
				}
			}
		}
		if v.Rotary.Enabled && (v.Rotary.ClockPin == 13 || v.Rotary.DataPin == 13) {
			pin13Used = true
		}
		if v.Fan.Enabled && v.Fan.Pin == 13 {
			pin13Used = true
		}
		if v.MuPiHAT.Enabled && !pin13Used {
			v.Buttons.PowerLED.Enabled = true
		}
	}
}

func NormalizeBoxSettings(v BoxSettings) BoxSettings {
	normalizeBoxSettings(&v)
	return v
}
func (s *Store) invalidateBoxSettingsCache() {
	s.boxSettingsMu.Lock()
	s.boxSettings, s.boxSettingsOK = BoxSettings{}, false
	s.boxSettingsGen++
	s.boxSettingsMu.Unlock()
}

func (s *Store) LoadBoxSettings() (BoxSettings, bool, error) {
	s.boxSettingsMu.RLock()
	cached, ok, gen := s.boxSettings, s.boxSettingsOK, s.boxSettingsGen
	s.boxSettingsMu.RUnlock()
	if ok {
		return cloneBoxSettings(cached), true, nil
	}
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='box.settings'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return BoxSettings{}, false, nil
	}
	if err != nil {
		return BoxSettings{}, false, err
	}
	var v BoxSettings
	if err = json.Unmarshal([]byte(raw), &v); err != nil {
		return BoxSettings{}, false, fmt.Errorf("decode box settings: %w", err)
	}
	normalizeBoxSettings(&v)
	s.boxSettingsMu.Lock()
	if s.boxSettingsGen == gen {
		s.boxSettings, s.boxSettingsOK = cloneBoxSettings(v), true
	}
	s.boxSettingsMu.Unlock()
	return v, true, nil
}

// cloneBoxSettings deep-copies v: every map and slice is rebuilt, nil stays
// nil and empty stays empty, exactly as a fresh JSON decode would return
// them. The optional CommunityApps service pointer is rebuilt too. The
// shape guard rejects unsupported reference types and unexported fields.
func cloneBoxSettings(v BoxSettings) BoxSettings {
	var out BoxSettings
	cloneInto(reflect.ValueOf(&out).Elem(), reflect.ValueOf(v))
	return out
}

func cloneInto(dst, src reflect.Value) {
	switch src.Kind() {
	case reflect.Pointer:
		if src.IsNil() {
			return
		}
		dst.Set(reflect.New(src.Type().Elem()))
		cloneInto(dst.Elem(), src.Elem())
	case reflect.Struct:
		for i := 0; i < src.NumField(); i++ {
			cloneInto(dst.Field(i), src.Field(i))
		}
	case reflect.Array:
		for i := 0; i < src.Len(); i++ {
			cloneInto(dst.Index(i), src.Index(i))
		}
	case reflect.Slice:
		if src.IsNil() {
			return
		}
		dst.Set(reflect.MakeSlice(src.Type(), src.Len(), src.Len()))
		for i := 0; i < src.Len(); i++ {
			cloneInto(dst.Index(i), src.Index(i))
		}
	case reflect.Map:
		if src.IsNil() {
			return
		}
		dst.Set(reflect.MakeMapWithSize(src.Type(), src.Len()))
		for it := src.MapRange(); it.Next(); {
			value := reflect.New(src.Type().Elem()).Elem()
			cloneInto(value, it.Value())
			dst.SetMapIndex(it.Key(), value)
		}
	default:
		dst.Set(src)
	}
}
func (s *Store) SaveBoxSettings(v BoxSettings) error {
	return s.saveBoxSettings(v, false)
}

// SaveBoxSettingsWithSpotifyTerms is used for an explicit Spotify consent
// edit. Other settings saves preserve the current confirmation even if the
// caller loaded its settings before the confirmation was changed.
func (s *Store) SaveBoxSettingsWithSpotifyTerms(v BoxSettings) error {
	return s.saveBoxSettings(v, true)
}

func (s *Store) saveBoxSettings(v BoxSettings, updateSpotifyTerms bool) error {
	s.boxSettingsWriteMu.Lock()
	defer s.boxSettingsWriteMu.Unlock()
	if !updateSpotifyTerms {
		current, _, err := s.LoadBoxSettings()
		if err != nil {
			return err
		}
		v.Providers.Spotify.TermsAccepted = current.Providers.Spotify.TermsAccepted
	}
	normalizeBoxSettings(&v)
	if err := ValidateBoxSettings(v); err != nil {
		return err
	}
	splitBlockedProviders(&v.ParentalControl)
	s.invalidateBoxSettingsCache()
	err := s.saveStructSetting("box.settings", v)
	s.invalidateBoxSettingsCache()
	return err
}
func (s *Store) EnsureBoxSettings(defaults BoxSettings) (BoxSettings, error) {
	normalizeBoxSettings(&defaults)
	v, ok, err := s.LoadBoxSettings()
	if err != nil {
		return BoxSettings{}, err
	}
	if ok {
		return v, nil
	}
	if err = s.SaveBoxSettings(defaults); err != nil {
		return BoxSettings{}, err
	}
	return defaults, nil
}

func (s *Store) LoadAdminPasswordHash() (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='admin.password_hash'`).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, value != "", nil
}

func (s *Store) SaveAdminPasswordHash(value string) error {
	if strings.TrimSpace(value) == "" {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key='admin.password_hash'`)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('admin.password_hash',?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, value, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// LoadSpotifyRefreshToken/SaveSpotifyRefreshToken store the OAuth refresh
// token under its own settings key, deliberately separate from BoxSettings
// (same pattern as the admin password hash above): GET/PUT /api/admin/settings
// round-trips the whole BoxSettings object verbatim, so a secret living
// inside it would either leak to the admin UI or get silently wiped by an
// unrelated settings save that echoes back a client copy without it.
func (s *Store) LoadSpotifyRefreshToken() (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='spotify.refresh_token'`).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, value != "", nil
}
func (s *Store) SaveSpotifyRefreshToken(value string) error {
	if strings.TrimSpace(value) == "" {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key='spotify.refresh_token'`)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('spotify.refresh_token',?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, value, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// LoadSpotifyOAuthScopes/SaveSpotifyOAuthScopes persist only the names of
// scopes granted to the current refresh token. This value is not secret, but
// it stays outside BoxSettings so old/new authorization state cannot be
// accidentally overwritten by an unrelated settings save.
func (s *Store) LoadSpotifyOAuthScopes() (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='spotify.oauth_scopes'`).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	value = strings.TrimSpace(value)
	return value, value != "", nil
}

func (s *Store) SaveSpotifyOAuthScopes(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key='spotify.oauth_scopes'`)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('spotify.oauth_scopes',?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, value, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// LoadSpotifySoloistAPIKey/SaveSpotifySoloistAPIKey keep the Soloist API key
// outside BoxSettings for the same reason as the OAuth refresh token: the
// normal settings object is returned to the browser and must never contain
// this secret.
func (s *Store) LoadSpotifySoloistAPIKey() (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='spotify.soloist_api_key'`).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, value != "", nil
}

func (s *Store) SaveSpotifySoloistAPIKey(value string) error {
	if strings.TrimSpace(value) == "" {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key='spotify.soloist_api_key'`)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('spotify.soloist_api_key',?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, strings.TrimSpace(value), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// LoadSpotifyClientSecret/SaveSpotifyClientSecret keep the optional client
// secret of the family's own Spotify app outside BoxSettings, like the
// refresh token and the Soloist key (the settings object reaches the browser).
func (s *Store) LoadSpotifyClientSecret() (string, bool, error) {
	return s.loadSecretSetting("spotify.client_secret")
}

func (s *Store) SaveSpotifyClientSecret(value string) error {
	return s.saveSecretSetting("spotify.client_secret", value)
}

// LoadSpotifyAuthorizedAt/SaveSpotifyAuthorizedAt remember when the account
// was last authorized: Spotify ends that authorization after six months.
func (s *Store) LoadSpotifyAuthorizedAt() (time.Time, bool, error) {
	raw, ok, err := s.loadSecretSetting("spotify.authorized_at")
	if err != nil || !ok {
		return time.Time{}, false, err
	}
	at, err := time.Parse(time.RFC3339, raw)
	return at, err == nil, nil
}

func (s *Store) SaveSpotifyAuthorizedAt(at time.Time) error {
	if at.IsZero() {
		return s.saveSecretSetting("spotify.authorized_at", "")
	}
	return s.saveSecretSetting("spotify.authorized_at", at.UTC().Format(time.RFC3339))
}

// TouchSleepConfig is kept outside public BoxSettings, like admin credentials.
type TouchSleepConfig struct {
	Enabled bool   `json:"enabled"`
	PINHash string `json:"pin_hash,omitempty"`
	// DefaultAction and LastAction are "stop", "standby" or "poweroff";
	// empty means stop. LastAction counts only while RememberAction is on.
	DefaultAction  string `json:"default_action,omitempty"`
	RememberAction bool   `json:"remember_action,omitempty"`
	LastAction     string `json:"last_action,omitempty"`
	NoFade         bool   `json:"no_fade,omitempty"` // stop without the 30 s fade
}

func (s *Store) LoadTouchSleepConfig() (TouchSleepConfig, error) {
	var c TouchSleepConfig
	raw, ok, err := s.loadSecretSetting("parental.touch_sleep")
	if err != nil || !ok {
		return c, err
	}
	err = json.Unmarshal([]byte(raw), &c)
	return c, err
}
func (s *Store) SaveTouchSleepConfig(c TouchSleepConfig) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.saveSecretSetting("parental.touch_sleep", string(raw))
}

func (s *Store) loadSecretSetting(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, value != "", nil
}

func (s *Store) saveSecretSetting(key, value string) error {
	if strings.TrimSpace(value) == "" {
		_, err := s.db.Exec(`DELETE FROM settings WHERE key=?`, key)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, strings.TrimSpace(value), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

// boxIDPattern matches a canonical, lowercase RFC 4122 UUID v4 string --
// exactly the shape newUUIDv4 produces. Used to reject a corrupt/foreign
// stored box.id value instead of handing it out as if it were a real id.
var boxIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// GetOrCreateBoxID returns this box's stable identifier, generating and
// persisting a random UUID v4 on first call if none exists yet. Meant as
// groundwork for future discovery/pairing (mDNS, a companion app, Home
// Assistant) needing to recognize the same physical box across restarts,
// hostname changes and IP changes -- nothing in this codebase consumes it
// yet beyond GET /api/info. Stored under its own settings key (same
// pattern as the admin password hash and the Spotify refresh token
// above), never inside BoxSettings, so it can never be echoed back and
// silently overwritten by an unrelated settings save.
//
// A stored value that does not look like a UUID v4 (hand-edited DB,
// future schema change, disk corruption) is never handed out as if it
// were valid, and is deliberately never silently regenerated either --
// overwriting it would destroy the only evidence of what went wrong and
// would also change a box's identity on every future call until someone
// notices. The caller gets a clear error instead; GET /api/info already
// treats any error from this method as "omit box_id from the response"
// (see its "best-effort" comment), so a corrupt value degrades to an
// absent box_id rather than a crash or a silently wrong one.
func (s *Store) GetOrCreateBoxID() (string, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='box.id'`).Scan(&value)
	if err == nil {
		if !boxIDPattern.MatchString(value) {
			return "", fmt.Errorf("store: stored box id %q is not a valid UUID v4", value)
		}
		return value, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	id, err := newUUIDv4()
	if err != nil {
		return "", fmt.Errorf("generate box id: %w", err)
	}
	if _, err := s.db.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('box.id',?,?)
 ON CONFLICT(key) DO NOTHING`, id, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return "", err
	}
	// Re-read rather than trusting the just-generated id: a concurrent
	// caller could have won the ON CONFLICT DO NOTHING race, and every
	// caller must agree on the exact same box id.
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key='box.id'`).Scan(&value); err != nil {
		return "", err
	}
	return value, nil
}

// RenewBoxID gives this installation a new box ID and drops the pairings of
// the app. A copy of another box would share both with it.
func (s *Store) RenewBoxID() error {
	id, err := newUUIDv4()
	if err != nil {
		return fmt.Errorf("generate box id: %w", err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO settings(key,value,updated_at) VALUES('box.id',?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, id, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM settings WHERE key=?`, appPairingsSettingKey); err != nil {
		return err
	}
	return tx.Commit()
}

// newUUIDv4 generates a random RFC 4122 version-4 UUID using
// crypto/rand -- standard library only, no new dependency for a single
// 16-byte random value.
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// SpotifyContentItem binds an admin-added Spotify artist/album/playlist/show to a
// navigation row (see docs/spotify.md's Phase 3B section). ProviderName is
// the name Spotify reported at add time; DisplayName is the user-editable
// label shown in the UI -- kept separate per the Phase 3B requirement that
// renaming never touches the Spotify link itself.
type SpotifyContentItem struct {
	ID           string `json:"id"`
	RowID        string `json:"row_id"`
	ProviderType string `json:"provider_type"`
	ProviderID   string `json:"provider_id"`
	ProviderURI  string `json:"provider_uri"`
	ProviderName string `json:"provider_name"`
	DisplayName  string `json:"display_name"`
	SortOrder    int    `json:"sort_order"`
	PlaybackSort string `json:"playback_sort"` // spotify, added_desc, added_asc; playlists only
	CreatedAt    string `json:"created_at"`
	// ArtworkURL is the remote cover Spotify reported at add/resolve time
	// (see internal/artwork); ArtworkCachePath is the locally-servable path
	// once cached, empty until a download has succeeded.
	ArtworkURL       string `json:"artwork_url,omitempty"`
	ArtworkCachePath string `json:"artwork_cache_path,omitempty"`
}

func validSpotifyProviderType(t string) bool {
	switch t {
	case "artist", "album", "playlist", "show", "track", "episode":
		return true
	default:
		return false
	}
}

// validSpotifyPlaybackSort disallows applying playlist date modes to albums.
func validSpotifyPlaybackSort(providerType, mode string) bool {
	if mode == "spotify" {
		return true
	}
	return providerType == "playlist" && (mode == "added_desc" || mode == "added_asc")
}

func (s *Store) UpdateSpotifyContentItemPlaybackSort(id, mode string) error {
	item, found, err := s.GetSpotifyContentItemByID(id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("spotify content item %q not found", id)
	}
	if !validSpotifyPlaybackSort(item.ProviderType, mode) {
		return fmt.Errorf("invalid spotify playlist playback sort %q", mode)
	}
	_, err = s.db.Exec("UPDATE spotify_content_items SET playback_sort=? WHERE id=?", mode, id)
	return err
}

// InsertSpotifyContentItem appends a new binding to the end of its row
// (sort_order = current max + 1).
func (s *Store) InsertSpotifyContentItem(item SpotifyContentItem) (SpotifyContentItem, error) {
	if !validID.MatchString(item.RowID) {
		return SpotifyContentItem{}, fmt.Errorf("invalid row_id %q", item.RowID)
	}
	if !validSpotifyProviderType(item.ProviderType) {
		return SpotifyContentItem{}, fmt.Errorf("invalid provider_type %q", item.ProviderType)
	}
	if strings.TrimSpace(item.ProviderID) == "" {
		return SpotifyContentItem{}, errors.New("provider_id is required")
	}
	if strings.TrimSpace(item.DisplayName) == "" {
		item.DisplayName = item.ProviderName
	}
	if strings.TrimSpace(item.DisplayName) == "" {
		return SpotifyContentItem{}, errors.New("display_name is required")
	}
	if item.PlaybackSort == "" {
		item.PlaybackSort = "spotify"
	}
	if !validSpotifyPlaybackSort(item.ProviderType, item.PlaybackSort) {
		return SpotifyContentItem{}, fmt.Errorf("invalid spotify playback sort %q for %s", item.PlaybackSort, item.ProviderType)
	}
	item.ID = "spotify-" + item.ProviderType + "-" + item.ProviderID
	item.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	var maxOrder sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(sort_order) FROM spotify_content_items WHERE row_id=?`, item.RowID).Scan(&maxOrder); err != nil {
		return SpotifyContentItem{}, err
	}
	item.SortOrder = int(maxOrder.Int64) + 1
	_, err := s.db.Exec(`INSERT INTO spotify_content_items(id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET row_id=excluded.row_id,provider_uri=excluded.provider_uri,provider_name=excluded.provider_name`,
		item.ID, item.RowID, item.ProviderType, item.ProviderID, item.ProviderURI, item.ProviderName, item.DisplayName, item.SortOrder, item.CreatedAt, item.ArtworkURL, item.ArtworkCachePath, item.PlaybackSort)
	if err != nil {
		return SpotifyContentItem{}, err
	}
	return item, nil
}

// UpdateSpotifyContentItemArtwork records the outcome of an artwork cache
// attempt (see internal/artwork). cachePath is empty when caching failed or
// is still pending -- callers then keep serving artworkURL/a placeholder,
// never treat this as an error that touches the item itself.
func (s *Store) UpdateSpotifyContentItemArtwork(id, artworkURL, cachePath string) error {
	_, err := s.db.Exec(`UPDATE spotify_content_items SET artwork_url=?, artwork_cache_path=? WHERE id=?`, artworkURL, cachePath, id)
	return err
}

func (s *Store) ListSpotifyContentItems(rowID string) ([]SpotifyContentItem, error) {
	rows, err := s.db.Query(`SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort
 FROM spotify_content_items WHERE row_id=? ORDER BY sort_order`, rowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpotifyContentItem{}
	for rows.Next() {
		var item SpotifyContentItem
		if err := rows.Scan(&item.ID, &item.RowID, &item.ProviderType, &item.ProviderID, &item.ProviderURI, &item.ProviderName, &item.DisplayName, &item.SortOrder, &item.CreatedAt, &item.ArtworkURL, &item.ArtworkCachePath, &item.PlaybackSort); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpdateSpotifyContentItemDisplayName only ever touches display_name -- the
// Spotify link (provider_type/provider_id/provider_uri) is immutable once
// added, matching the Phase 3B requirement that renaming must not affect it.
func (s *Store) UpdateSpotifyContentItemDisplayName(id, displayName string) error {
	if strings.TrimSpace(displayName) == "" {
		return errors.New("display_name is required")
	}
	result, err := s.db.Exec(`UPDATE spotify_content_items SET display_name=? WHERE id=?`, displayName, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return fmt.Errorf("spotify content item %q not found", id)
	}
	return nil
}

func (s *Store) DeleteSpotifyContentItem(id string) error {
	_, err := s.db.Exec(`DELETE FROM spotify_content_items WHERE id=?`, id)
	return err
}

// GetSpotifyContentItemByID looks up one item by its full id (used before
// deletion so the caller can clean up its cached artwork file -- see
// internal/server's DELETE /api/admin/spotify/content/{id}).
func (s *Store) GetSpotifyContentItemByID(id string) (SpotifyContentItem, bool, error) {
	row := s.db.QueryRow(`SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort
 FROM spotify_content_items WHERE id=?`, id)
	var item SpotifyContentItem
	err := row.Scan(&item.ID, &item.RowID, &item.ProviderType, &item.ProviderID, &item.ProviderURI, &item.ProviderName, &item.DisplayName, &item.SortOrder, &item.CreatedAt, &item.ArtworkURL, &item.ArtworkCachePath, &item.PlaybackSort)
	if errors.Is(err, sql.ErrNoRows) {
		return SpotifyContentItem{}, false, nil
	}
	if err != nil {
		return SpotifyContentItem{}, false, err
	}
	return item, true, nil
}

// ListAllSpotifyContentItems returns every bound item across every row, for
// the bulk TTS registration walk (see internal/server/spotify_content.go).
func (s *Store) ListAllSpotifyContentItems() ([]SpotifyContentItem, error) {
	rows, err := s.db.Query(`SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort FROM spotify_content_items ORDER BY row_id,sort_order`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpotifyContentItem{}
	for rows.Next() {
		var item SpotifyContentItem
		if err := rows.Scan(&item.ID, &item.RowID, &item.ProviderType, &item.ProviderID, &item.ProviderURI, &item.ProviderName, &item.DisplayName, &item.SortOrder, &item.CreatedAt, &item.ArtworkURL, &item.ArtworkCachePath, &item.PlaybackSort); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// FindSpotifyContentItemByProvider looks up an already-added item by its
// Spotify identity (provider_type+provider_id), independent of which
// navigation row it is bound to -- used to resolve a human-readable RFID
// binding label without an extra live Spotify API call (see
// internal/server/rfid.go's resolveRFIDBindingLabel).
func (s *Store) FindSpotifyContentItemByProvider(providerType, providerID string) (SpotifyContentItem, bool, error) {
	row := s.db.QueryRow(`SELECT id,row_id,provider_type,provider_id,provider_uri,provider_name,display_name,sort_order,created_at,artwork_url,artwork_cache_path,playback_sort
 FROM spotify_content_items WHERE provider_type=? AND provider_id=? LIMIT 1`, providerType, providerID)
	var item SpotifyContentItem
	err := row.Scan(&item.ID, &item.RowID, &item.ProviderType, &item.ProviderID, &item.ProviderURI, &item.ProviderName, &item.DisplayName, &item.SortOrder, &item.CreatedAt, &item.ArtworkURL, &item.ArtworkCachePath, &item.PlaybackSort)
	if errors.Is(err, sql.ErrNoRows) {
		return SpotifyContentItem{}, false, nil
	}
	if err != nil {
		return SpotifyContentItem{}, false, err
	}
	return item, true, nil
}

// GetSpotifyCache/SetSpotifyCache cache Spotify Web API responses
// (docs/spotify.md's "provider_cache mit Ablaufzeit"): GetSpotifyCache
// returns the cached JSON blob and whether it is still fresh (found=true,
// stale=false) or present but expired (found=true, stale=true) -- callers
// use a stale-but-present entry as a fallback display value on a temporary
// API/network error rather than showing nothing.
func (s *Store) GetSpotifyCache(providerType, providerID string) (jsonData string, found bool, stale bool, err error) {
	var expiresAt string
	err = s.db.QueryRow(`SELECT json_data,expires_at FROM spotify_metadata_cache WHERE provider_type=? AND provider_id=?`, providerType, providerID).Scan(&jsonData, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	expiry, parseErr := time.Parse(time.RFC3339Nano, expiresAt)
	stale = parseErr != nil || time.Now().UTC().After(expiry)
	return jsonData, true, stale, nil
}

type spotifyCachedTrackRef struct {
	ID  string `json:"id"`
	URI string `json:"uri"`
}

func spotifyCachedTrackListContains(raw, trackURI string) bool {
	trackURI = strings.TrimSpace(trackURI)
	if trackURI == "" {
		return false
	}
	trackID := strings.TrimPrefix(trackURI, "spotify:track:")
	var tracks []spotifyCachedTrackRef
	if err := json.Unmarshal([]byte(raw), &tracks); err != nil {
		return false
	}
	for _, track := range tracks {
		if strings.TrimSpace(track.URI) == trackURI || strings.TrimSpace(track.ID) == trackID {
			return true
		}
	}
	return false
}

func (s *Store) SpotifyCachedAlbumContainsTrack(albumID, trackURI string) (contains, known bool, err error) {
	raw, found, _, err := s.GetSpotifyCache("album-tracks", albumID)
	if err != nil || !found {
		return false, found, err
	}
	return spotifyCachedTrackListContains(raw, trackURI), true, nil
}

// FindCachedSpotifyAlbumsForTrack returns all exact catalogue matches in
// one scan. Cache matches alone do not establish selected box content.
func (s *Store) FindCachedSpotifyAlbumsForTrack(trackURI string) ([]string, error) {
	rows, err := s.db.Query(`SELECT provider_id,json_data FROM spotify_metadata_cache WHERE provider_type='album-tracks'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var matches []string
	for rows.Next() {
		var albumID, raw string
		if err = rows.Scan(&albumID, &raw); err != nil {
			return nil, err
		}
		if spotifyCachedTrackListContains(raw, trackURI) {
			matches = append(matches, albumID)
		}
	}
	return matches, rows.Err()
}

func (s *Store) FindCachedSpotifyAlbumForTrack(trackURI string) (string, bool, error) {
	matches, err := s.FindCachedSpotifyAlbumsForTrack(trackURI)
	if err != nil || len(matches) != 1 {
		return "", false, err
	}
	return matches[0], true, nil
}

// SetSpotifyCacheQuiet is SetSpotifyCache for bookkeeping rows that never
// show up on the Home screen (request counters).
func (s *Store) SetSpotifyCacheQuiet(providerType, providerID, jsonData string, ttl time.Duration) error {
	now := time.Now().UTC()
	_, err := s.execQuiet(`INSERT INTO spotify_metadata_cache(provider_type,provider_id,json_data,fetched_at,expires_at) VALUES(?,?,?,?,?)
 ON CONFLICT(provider_type,provider_id) DO UPDATE SET json_data=excluded.json_data,fetched_at=excluded.fetched_at,expires_at=excluded.expires_at`,
		providerType, providerID, jsonData, now.Format(time.RFC3339Nano), now.Add(ttl).Format(time.RFC3339Nano))
	return err
}

func (s *Store) SetSpotifyCache(providerType, providerID, jsonData string, ttl time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.Exec(`INSERT INTO spotify_metadata_cache(provider_type,provider_id,json_data,fetched_at,expires_at) VALUES(?,?,?,?,?)
 ON CONFLICT(provider_type,provider_id) DO UPDATE SET json_data=excluded.json_data,fetched_at=excluded.fetched_at,expires_at=excluded.expires_at`,
		providerType, providerID, jsonData, now.Format(time.RFC3339Nano), now.Add(ttl).Format(time.RFC3339Nano))
	return err
}

// ListSpotifyCacheIDs returns the provider IDs cached under providerType
// (e.g. every artist with a persisted album crawl).
func (s *Store) ListSpotifyCacheIDs(providerType string) ([]string, error) {
	rows, err := s.db.Query(`SELECT provider_id FROM spotify_metadata_cache WHERE provider_type=? ORDER BY provider_id`, providerType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// PurgeSpotifyCache deletes cached Spotify catalog data that was last written
// longer than maxAge ago (Spotify's terms only allow temporary caching of
// metadata). Entries of the given keepTypes (own settings, request counters,
// rate-limit windows) are never touched. It returns the number of rows deleted.
func (s *Store) PurgeSpotifyCache(maxAge time.Duration, keepTypes ...string) (int, error) {
	keep := map[string]bool{}
	for _, t := range keepTypes {
		keep[t] = true
	}
	rows, err := s.db.Query(`SELECT provider_type,provider_id,fetched_at FROM spotify_metadata_cache`)
	if err != nil {
		return 0, err
	}
	type key struct{ t, id string }
	var old []key
	cutoff := time.Now().UTC().Add(-maxAge)
	for rows.Next() {
		var k key
		var fetched string
		if err := rows.Scan(&k.t, &k.id, &fetched); err != nil {
			rows.Close()
			return 0, err
		}
		if at, perr := time.Parse(time.RFC3339Nano, fetched); !keep[k.t] && perr == nil && at.Before(cutoff) {
			old = append(old, k)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, k := range old {
		if _, err := s.db.Exec(`DELETE FROM spotify_metadata_cache WHERE provider_type=? AND provider_id=?`, k.t, k.id); err != nil {
			return 0, err
		}
	}
	return len(old), nil
}

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func validateLabels(labels map[string]string) error {
	if len(labels) == 0 {
		return errors.New("at least one label is required")
	}
	for lang, label := range labels {
		if !validID.MatchString(lang) {
			return fmt.Errorf("invalid language %q", lang)
		}
		if strings.TrimSpace(label) == "" || len(label) > 160 {
			return fmt.Errorf("invalid label for %s", lang)
		}
	}
	return nil
}
func ValidateNavigation(v Navigation) error {
	seen := map[string]bool{}
	for _, c := range v.Categories {
		if !validID.MatchString(c.ID) {
			return fmt.Errorf("invalid category id %q", c.ID)
		}
		if seen[c.ID] {
			return fmt.Errorf("duplicate node id %q", c.ID)
		}
		seen[c.ID] = true
		if err := validateLabels(c.Labels); err != nil {
			return fmt.Errorf("category %s: %w", c.ID, err)
		}
		if c.SortMode != "" && !ValidCategorySortModes[c.SortMode] {
			return fmt.Errorf("category %s: invalid sort_mode %q", c.ID, c.SortMode)
		}
		if err := validateMixedCollectionGraph(c.Rows); err != nil {
			return fmt.Errorf("category %s: %w", c.ID, err)
		}
		for _, r := range c.Rows {
			if !validID.MatchString(r.ID) {
				return fmt.Errorf("invalid media id %q", r.ID)
			}
			if seen[r.ID] {
				return fmt.Errorf("duplicate node id %q", r.ID)
			}
			seen[r.ID] = true
			if r.Collection || len(r.Labels) > 0 {
				if err := validateLabels(r.Labels); err != nil {
					return fmt.Errorf("media %s: %w", r.ID, err)
				}
			}
			if strings.TrimSpace(r.Provider) == "" {
				return fmt.Errorf("media %s: provider is required", r.ID)
			}
			if r.SourceType != "" && !validID.MatchString(r.SourceType) {
				return fmt.Errorf("media %s: invalid source_type", r.ID)
			}
			if len(r.SourceRef) > 2048 {
				return fmt.Errorf("media %s: source_ref is too long", r.ID)
			}
			if r.Provider == "local-library" && r.SourceType == "path" {
				ref := filepath.Clean(filepath.FromSlash(strings.TrimSpace(r.SourceRef)))
				if strings.TrimSpace(r.SourceRef) == "" || filepath.IsAbs(ref) || ref == ".." || strings.HasPrefix(ref, ".."+string(filepath.Separator)) {
					return fmt.Errorf("media %s: local path must be below the media root", r.ID)
				}
			}
			if r.Provider == "tidal" {
				kind, id := r.SourceType, r.SourceRef
				if !map[string]bool{"library": true, "artist": true, "album": true, "playlist": true, "track": true}[kind] {
					return fmt.Errorf("media %s: invalid TIDAL content type", r.ID)
				}
				if kind == "library" && id == "mine" {
					// The signed-in user's own library is a browsable container.
				} else if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,120}$`).MatchString(id) {
					return fmt.Errorf("media %s: invalid TIDAL content id", r.ID)
				}
				if kind == "library" && id != "mine" {
					return fmt.Errorf("media %s: invalid TIDAL library", r.ID)
				}
				if kind != "playlist" && kind != "library" && !regexp.MustCompile(`^[0-9]{1,15}$`).MatchString(id) {
					return fmt.Errorf("media %s: TIDAL artist/album/track ids must be numeric", r.ID)
				}
			}
			if r.Provider == "nas-library" {
				if r.SourceType != "path" {
					return fmt.Errorf("media %s: NAS source_type must be path", r.ID)
				}
				if _, _, err := ParseNASSourceRef(r.SourceRef); err != nil {
					return fmt.Errorf("media %s: %w", r.ID, err)
				}
			}
			if r.Provider == "mixed-collection" {
				if r.SourceType != "rows" || !r.Collection {
					return fmt.Errorf("media %s: mixed collection requires source_type rows and collection=true", r.ID)
				}
				var memberIDs []string
				if err := json.Unmarshal([]byte(r.SourceRef), &memberIDs); err != nil || memberIDs == nil {
					return fmt.Errorf("media %s: mixed collection members must be a JSON array", r.ID)
				}
				lookup := make(map[string]Row, len(c.Rows))
				for _, other := range c.Rows {
					lookup[other.ID] = other
				}
				unique := make(map[string]bool, len(memberIDs))
				for _, id := range memberIDs {
					_, exists := lookup[id]
					if !exists || !validID.MatchString(id) || id == r.ID || unique[id] {
						return fmt.Errorf("media %s: invalid, duplicate or missing mixed collection member %q", r.ID, id)
					}
					unique[id] = true
				}
			}
			if r.Provider == "resume-list" {
				limit, err := strconv.Atoi(strings.TrimSpace(r.SourceRef))
				if r.SourceType != "limit" || err != nil || limit < 1 || limit > 100 {
					return fmt.Errorf("media %s: resume limit must be 1..100", r.ID)
				}
			}
			if r.Provider == "ard-sounds" {
				if r.SourceType != "show" || strings.TrimSpace(r.SourceRef) == "" {
					return fmt.Errorf("media %s: ARD Sounds source must be a show URL or urn:ard:show ID", r.ID)
				}
			}
			if r.Provider == "podcast" {
				mode := strings.TrimSpace(r.OfflineCacheMode)
				if mode == "" {
					mode = "off"
				}
				if !map[string]bool{"off": true, "1": true, "3": true, "5": true, "10": true, "all": true}[mode] {
					return fmt.Errorf("media %s: podcast offline_cache_mode must be off, 1, 3, 5, 10 or all", r.ID)
				}
			}
			if r.Provider == "audible" {
				switch r.SourceType {
				case "book":
					if strings.TrimSpace(r.SourceRef) == "" {
						return fmt.Errorf("media %s: Audible source must select one audiobook", r.ID)
					}
				case "collection":
					var asins []string
					if err := json.Unmarshal([]byte(r.SourceRef), &asins); err != nil || len(asins) == 0 {
						return fmt.Errorf("media %s: Audible collection must contain at least one audiobook", r.ID)
					}
					seen := map[string]bool{}
					for _, asin := range asins {
						asin = strings.TrimSpace(asin)
						if asin == "" || seen[asin] {
							return fmt.Errorf("media %s: Audible collection contains invalid or duplicate audiobook", r.ID)
						}
						seen[asin] = true
					}
				default:
					return fmt.Errorf("media %s: Audible source_type must be book or collection", r.ID)
				}
			}
			if r.SortMode != "" && !ValidSortModes[r.SortMode] {
				return fmt.Errorf("media %s: invalid sort_mode %q", r.ID, r.SortMode)
			}
			displayMode := strings.TrimSpace(r.DisplayMode)
			if displayMode != "" && displayMode != "inherit" && !ValidContentDisplayModes[displayMode] {
				return fmt.Errorf("media %s: display_mode must be inherit, vertical, horizontal or coverflow", r.ID)
			}
		}
	}
	return nil
}
func (s *Store) HasNavigation() (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM navigation_nodes`).Scan(&n)
	return n > 0, err
}
func (s *Store) SaveNavigation(v Navigation) error {
	if err := ValidateNavigation(v); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM navigation_nodes`); err != nil {
		return err
	}
	insertNode := func(id string, parent any, kind string, order int, provider, sourceType, sourceRef, sortMode, displayMode string, flattenChildren, collection bool, offlineCacheMode string, childOfflineDownloads bool) error {
		if sortMode == "" {
			sortMode = "manual"
		}
		if displayMode == "" {
			displayMode = "inherit"
		}
		if offlineCacheMode == "" {
			offlineCacheMode = "off"
		}
		flatten := 0
		if flattenChildren {
			flatten = 1
		}
		collectionValue := 0
		if collection {
			collectionValue = 1
		}
		childOffline := 0
		if childOfflineDownloads {
			childOffline = 1
		}
		_, err := tx.Exec(`INSERT INTO navigation_nodes(id,parent_id,node_type,sort_order,enabled,provider,source_type,source_ref,sort_mode,display_mode,flatten_children,collection,offline_cache_mode,child_offline_downloads) VALUES(?,?,?,?,1,?,?,?,?,?,?,?,?,?)`, id, parent, kind, order, provider, sourceType, sourceRef, sortMode, displayMode, flatten, collectionValue, offlineCacheMode, childOffline)
		return err
	}
	insertLabels := func(id string, labels map[string]string) error {
		for lang, label := range labels {
			if _, err := tx.Exec(`INSERT INTO navigation_labels(node_id,language,label) VALUES(?,?,?)`, id, lang, label); err != nil {
				return err
			}
		}
		return nil
	}
	for ci, c := range v.Categories {
		categorySort := strings.TrimSpace(c.SortMode)
		if categorySort == "" {
			categorySort = "alpha_asc"
		}
		if err = insertNode(c.ID, nil, "category", ci, "", "", "", categorySort, "inherit", c.FlattenChildren, false, "off", false); err != nil {
			return err
		}
		if err = insertLabels(c.ID, c.Labels); err != nil {
			return err
		}
		for ri, r := range c.Rows {
			if err = insertNode(r.ID, c.ID, "row", ri, r.Provider, r.SourceType, r.SourceRef, r.SortMode, r.DisplayMode, false, r.Collection, r.OfflineCacheMode, r.ChildOfflineDownloads); err != nil {
				return err
			}
			if err = insertLabels(r.ID, r.Labels); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
func (s *Store) EnsureNavigation(defaults Navigation) error {
	ok, err := s.HasNavigation()
	if err != nil || ok {
		return err
	}
	return s.SaveNavigation(defaults)
}
func (s *Store) LoadNavigation() (Navigation, error) {
	rows, err := s.db.Query(`SELECT id,parent_id,node_type,provider,source_type,source_ref,sort_mode,display_mode,flatten_children,collection,offline_cache_mode,child_offline_downloads FROM navigation_nodes WHERE enabled=1 ORDER BY CASE WHEN parent_id IS NULL THEN 0 ELSE 1 END,sort_order,id`)
	if err != nil {
		return Navigation{}, err
	}
	defer rows.Close()
	type node struct {
		id                                                 string
		parent                                             sql.NullString
		kind, provider, sourceType, sourceRef, sortMode    string
		displayMode                                        string
		flattenChildren, collection, childOfflineDownloads int
		offlineCacheMode                                   string
	}
	nodes := []node{}
	for rows.Next() {
		var n node
		if err = rows.Scan(&n.id, &n.parent, &n.kind, &n.provider, &n.sourceType, &n.sourceRef, &n.sortMode, &n.displayMode, &n.flattenChildren, &n.collection, &n.offlineCacheMode, &n.childOfflineDownloads); err != nil {
			return Navigation{}, err
		}
		nodes = append(nodes, n)
	}
	if err = rows.Err(); err != nil {
		return Navigation{}, err
	}
	labels := map[string]map[string]string{}
	lr, err := s.db.Query(`SELECT node_id,language,label FROM navigation_labels`)
	if err != nil {
		return Navigation{}, err
	}
	defer lr.Close()
	for lr.Next() {
		var id, lang, label string
		if err = lr.Scan(&id, &lang, &label); err != nil {
			return Navigation{}, err
		}
		if labels[id] == nil {
			labels[id] = map[string]string{}
		}
		labels[id][lang] = label
	}
	out := Navigation{Categories: []Category{}}
	indexes := map[string]int{}
	for _, n := range nodes {
		if n.kind == "category" {
			indexes[n.id] = len(out.Categories)
			categorySort := strings.TrimSpace(n.sortMode)
			if categorySort == "" {
				categorySort = "alpha_asc"
			}
			out.Categories = append(out.Categories, Category{ID: n.id, Labels: labels[n.id], Rows: []Row{}, SortMode: categorySort, FlattenChildren: n.flattenChildren != 0})
		}
	}
	for _, n := range nodes {
		if n.kind != "row" || !n.parent.Valid {
			continue
		}
		i, ok := indexes[n.parent.String]
		if ok {
			out.Categories[i].Rows = append(out.Categories[i].Rows, Row{ID: n.id, Labels: labels[n.id], Provider: n.provider, SourceType: n.sourceType, SourceRef: n.sourceRef, SortMode: n.sortMode, DisplayMode: n.displayMode, Collection: n.collection != 0, OfflineCacheMode: n.offlineCacheMode, ChildOfflineDownloads: n.childOfflineDownloads != 0})
		}
	}
	return out, lr.Err()
}

// resumePositionsEnabled is intentionally checked at persistence time so
// changing Player & Behavior takes effect without restarting the box.
// Existing checkpoints are retained, but neither read nor written while off.
func (s *Store) resumePositionsEnabled() (bool, error) {
	settings, exists, err := s.LoadBoxSettings()
	if err != nil {
		return false, err
	}
	return !exists || settings.Player.ResumePositions != "off", nil
}

// The Resume-row length is a true persistence limit, not merely a UI
// truncation. Keep the maximum if several Resume rows use different limits.
// With no Resume row configured, retain the legacy unlimited behavior.
func (s *Store) resumeHistoryLimit() (int, error) {
	rows, err := s.db.Query(`SELECT source_ref FROM navigation_nodes WHERE enabled=1 AND provider='resume-list'`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	limit := 0
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(strings.TrimSpace(ref))
		if err == nil && n >= 1 && n <= 100 && n > limit {
			limit = n
		}
	}
	return limit, rows.Err()
}
func (s *Store) pruneResumeContexts(limit int) error {
	if limit <= 0 {
		return nil
	}
	rows, err := s.db.Query(`SELECT provider,account_id,COALESCE(NULLIF(context_id,''),media_id) as grp,MAX(updated_at)
 FROM playback_progress WHERE completed=0 AND position_ms>0
 GROUP BY provider,account_id,grp ORDER BY MAX(updated_at) DESC,provider,account_id,grp`)
	if err != nil {
		return err
	}
	type key struct{ provider, account, context string }
	all := []key{}
	for rows.Next() {
		var k key
		var timestamp string
		if err = rows.Scan(&k.provider, &k.account, &k.context, &timestamp); err != nil {
			rows.Close()
			return err
		}
		all = append(all, k)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, k := range all {
		scope := profileAccountScope(k.account)
		counts[scope]++
		if counts[scope] <= limit {
			continue
		}
		if _, err = s.execQuiet(`DELETE FROM playback_progress WHERE provider=? AND account_id=? AND COALESCE(NULLIF(context_id,''),media_id)=? AND completed=0 AND position_ms>0`,
			k.provider, k.account, k.context); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SaveProgress(v Progress) error {
	if strings.TrimSpace(v.Provider) == "" || strings.TrimSpace(v.MediaID) == "" {
		return errors.New("provider and media_id are required")
	}
	if v.Provider == "radio" {
		return nil
	}
	if v.PositionMS < 0 || v.DurationMS < 0 {
		return errors.New("progress values must be >= 0")
	}
	enabled, err := s.resumePositionsEnabled()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if !v.UpdatedAt.IsZero() {
		now = v.UpdatedAt.UTC()
	}
	s.progressSaveMu.Lock()
	defer s.progressSaveMu.Unlock()
	if err = s.recordListening(v, now); err != nil {
		return err
	}
	// Disabling resume checkpoints does not erase the separate ever-heard
	// library history. It only disables resume positions and Recent items.
	if !enabled {
		return nil
	}
	_, err = s.execQuiet(`INSERT INTO playback_progress(provider,account_id,media_id,position_ms,duration_ms,context_id,item_index,completed,title,subtitle,cover,context_title,updated_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(provider,account_id,media_id) DO UPDATE SET position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,
 context_id=excluded.context_id,item_index=excluded.item_index,completed=excluded.completed,title=excluded.title,
 subtitle=excluded.subtitle,cover=excluded.cover,context_title=excluded.context_title,updated_at=excluded.updated_at`,
		v.Provider, v.AccountID, v.MediaID, v.PositionMS, v.DurationMS, v.ContextID, v.ItemIndex, v.Completed,
		v.Title, v.Subtitle, v.Cover, v.ContextTitle, now.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	limit, err := s.resumeHistoryLimit()
	if err != nil {
		return err
	}
	return s.pruneResumeContexts(limit)
}
func (s *Store) DeleteProgressByProvider(provider string) error {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return errors.New("provider is required")
	}
	_, err := s.db.Exec(`DELETE FROM playback_progress WHERE provider=?`, provider)
	return err
}

func (s *Store) LoadProgress(provider, accountID, mediaID string) (Progress, bool, error) {
	enabled, err := s.resumePositionsEnabled()
	if err != nil || !enabled {
		return Progress{}, false, err
	}
	var v Progress
	var completed int
	var updated string
	err = s.db.QueryRow(`SELECT position_ms,duration_ms,context_id,item_index,completed,title,subtitle,cover,context_title,updated_at FROM playback_progress WHERE provider=? AND account_id=? AND media_id=?`, provider, accountID, mediaID).Scan(&v.PositionMS, &v.DurationMS, &v.ContextID, &v.ItemIndex, &completed, &v.Title, &v.Subtitle, &v.Cover, &v.ContextTitle, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Progress{}, false, nil
	}
	if err != nil {
		return Progress{}, false, err
	}
	v.Provider = provider
	v.AccountID = accountID
	v.MediaID = mediaID
	v.Completed = completed == 1
	v.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return v, true, nil
}

// LatestUnfinishedProgressInContext selects the newest usable checkpoint for
// one provider account and one album/series. It does not scan a truncated
// "Recently played" list and never crosses Spotify accounts.
func (s *Store) LatestUnfinishedProgressInContext(provider, accountID, contextID string) (Progress, bool, error) {
	if provider == "" || (accountID == "" && provider != "local") || contextID == "" {
		return Progress{}, false, nil
	}
	enabled, err := s.resumePositionsEnabled()
	if err != nil || !enabled {
		return Progress{}, false, err
	}
	var p Progress
	var updated string
	var completed int
	err = s.db.QueryRow(`SELECT media_id,position_ms,duration_ms,item_index,completed,title,subtitle,cover,context_title,updated_at
 FROM playback_progress WHERE provider=? AND account_id=? AND context_id=?
 AND completed=0 AND position_ms>=5000 AND (duration_ms<=0 OR position_ms<duration_ms-3000)
 ORDER BY updated_at DESC,media_id DESC LIMIT 1`, provider, accountID, contextID).Scan(
		&p.MediaID, &p.PositionMS, &p.DurationMS, &p.ItemIndex, &completed, &p.Title,
		&p.Subtitle, &p.Cover, &p.ContextTitle, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Progress{}, false, nil
	}
	if err != nil {
		return Progress{}, false, err
	}
	p.Provider, p.AccountID, p.ContextID, p.Completed = provider, accountID, contextID, completed == 1
	p.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return p, true, nil
}

// LatestFolderProgressMediaID implements the controller's scoped folder lookup.
func (s *Store) LatestFolderProgressMediaID(provider, accountID, contextID string) (string, bool, error) {
	if provider != "local" && provider != "nas" && provider != "usb" {
		return "", false, nil
	}
	p, found, err := s.LatestUnfinishedProgressInContext(provider, accountID, contextID)
	return p.MediaID, found, err
}

func (s *Store) ListRecentProgress(limit int) ([]Progress, error) {
	return s.ListRecentProgressForProfile("", limit)
}

func (s *Store) ListRecentProgressForProfile(profile string, limit int) ([]Progress, error) {
	return s.ListRecentProgressWithPolicy(profile, false, limit)
}

func (s *Store) ListRecentProgressWithPolicy(profile string, audibleShared bool, limit int) ([]Progress, error) {
	enabled, err := s.resumePositionsEnabled()
	if err != nil || !enabled {
		return nil, err
	}
	if limit < 1 {
		limit = 1
	} else if limit > 1000 {
		limit = 1000
	}
	filter, args := profileAccountFilter("account_id", profile, audibleShared)
	args = append(args, limit)
	rows, err := s.db.Query(`SELECT provider,account_id,media_id,position_ms,duration_ms,context_id,item_index,completed,title,subtitle,cover,context_title,updated_at
  FROM playback_progress WHERE completed=0 AND position_ms>0 AND `+filter+` ORDER BY updated_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Progress{}
	for rows.Next() {
		var v Progress
		var completed int
		var updated string
		if err = rows.Scan(&v.Provider, &v.AccountID, &v.MediaID, &v.PositionMS, &v.DurationMS, &v.ContextID, &v.ItemIndex, &completed, &v.Title, &v.Subtitle, &v.Cover, &v.ContextTitle, &updated); err != nil {
			return nil, err
		}
		v.AccountID = ProfileProgressUnscopeAccount(profile, v.AccountID)
		v.Completed = completed == 1
		v.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) PutProgress(provider, accountID, mediaID string, positionMS, durationMS int64, contextID string, itemIndex int, completed bool) error {
	return s.SaveProgress(Progress{Provider: provider, AccountID: accountID, MediaID: mediaID, PositionMS: positionMS, DurationMS: durationMS, ContextID: contextID, ItemIndex: itemIndex, Completed: completed})
}

// PutProgressWithMetadata implements core.ProgressMetadataRepository without
// introducing a core -> store dependency. It lets streamed providers persist
// the human-readable metadata required by the Resume row together with the
// positional checkpoint.
func (s *Store) PutProgressWithMetadata(provider, accountID, mediaID string, positionMS, durationMS int64, contextID string, itemIndex int, completed bool, title, subtitle, cover, contextTitle string) error {
	return s.SaveProgress(Progress{
		Provider: provider, AccountID: accountID, MediaID: mediaID,
		PositionMS: positionMS, DurationMS: durationMS, ContextID: contextID,
		ItemIndex: itemIndex, Completed: completed, Title: title,
		Subtitle: subtitle, Cover: cover, ContextTitle: contextTitle,
	})
}
func (s *Store) GetProgress(provider, accountID, mediaID string) (positionMS, durationMS int64, completed, found bool, err error) {
	v, found, err := s.LoadProgress(provider, accountID, mediaID)
	if err != nil || !found {
		return 0, 0, false, found, err
	}
	return v.PositionMS, v.DurationMS, v.Completed, true, nil
}

// HasUnfinishedProgressInContext implements core.ContextProgressRepository:
// it reports whether another track of the same album/feed context holds an
// unfinished checkpoint worth resuming (>= 5 s).
func (s *Store) HasUnfinishedProgressInContext(provider, accountID, contextID, exceptMediaID string) (bool, error) {
	enabled, err := s.resumePositionsEnabled()
	if err != nil || !enabled {
		return false, err
	}
	var one int
	err = s.db.QueryRow(`SELECT 1 FROM playback_progress WHERE provider=? AND account_id=? AND context_id=? AND media_id<>?
 AND completed=0 AND position_ms>=5000 AND (duration_ms<=0 OR position_ms<duration_ms-3000) LIMIT 1`,
		provider, accountID, contextID, exceptMediaID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
