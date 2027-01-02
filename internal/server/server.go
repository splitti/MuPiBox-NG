package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mupibox/internal/telemetry"
	"net"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/audio"
	"mupibox/internal/audioanalysis"
	"mupibox/internal/connectivity"
	"mupibox/internal/core"
	"mupibox/internal/discovery"
	"mupibox/internal/gpio"
	"mupibox/internal/library"
	"mupibox/internal/lyrics"
	applepodcastsprovider "mupibox/internal/providers/applepodcasts"
	ardsoundsprovider "mupibox/internal/providers/ardsounds"
	"mupibox/internal/pluginapps"
	"mupibox/internal/providers/podcast"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/themepacks"
	"mupibox/internal/tts"
	"mupibox/webapp"
	"mupibox/webui"
)

type InputConfig struct {
	Simulate bool                    `json:"simulate"`
	Buttons  map[string]core.Command `json:"buttons"`
	RFID     map[string]string       `json:"rfid"` // UID -> folder ID (M1 only)
}
type Input struct {
	Module string `json:"module"`
	ID     string `json:"id"`
}

type TTSConfig struct {
	Enabled  bool   `json:"enabled"`
	Language string `json:"language"`
	Provider string `json:"provider"`
}

type PowerConfig struct {
	IdleShutdownMinutes int `json:"idle_shutdown_minutes"`
}

type HomeConfig struct {
	Categories []HomeCategoryConfig `json:"categories"`
}
type HomeCategoryConfig struct {
	ID              string            `json:"id"`
	Labels          map[string]string `json:"labels"`
	Rows            []HomeRowConfig   `json:"rows,omitempty"`
	SortMode        string            `json:"sort_mode,omitempty"`
	FlattenChildren bool              `json:"flatten_children,omitempty"`
}
type HomeRowConfig struct {
	view                *childView        // nil shows everything
	ID                  string            `json:"id"`
	Labels              map[string]string `json:"labels"`
	Provider            string            `json:"provider"`
	SourceType          string            `json:"source_type,omitempty"`
	SourceRef           string            `json:"source_ref,omitempty"`
	// SortMode orders this row's resolved items for the home view (see
	// store.ValidSortModes and sortHomeItems). Empty behaves as "manual"
	// (the order the provider-specific *ItemsForRow function already
	// returned them in -- library folders alphabetically, spotify/radio
	// items in admin add-order).
	SortMode    string `json:"sort_mode,omitempty"`
	DisplayMode string `json:"display_mode,omitempty"`
	Collection  bool   `json:"collection,omitempty"`
}

type Home struct {
	Categories []HomeCategory `json:"categories"`
	// GroupCovers are the own pictures of the automatic app groups. The
	// display builds those groups itself, so they are not in Categories.
	GroupCovers map[string]string `json:"group_covers,omitempty"`
}
type HomeCategory struct {
	ID     string            `json:"id"`
	Labels map[string]string `json:"labels"`
	Rows   []HomeRow         `json:"rows"`
	// Cover is the category's own picture, empty without one.
	Cover string `json:"cover,omitempty"`
	// SpeechSourceType/SpeechSourceRef mirror HomeItem's fields, always
	// "category"/<category id> -- the same key registerNavigationSpeech
	// (tts_content.go) already pre-renders every category label under, so
	// the QML category-overview screen's tap-to-speak is a cache hit here
	// too, not a second TTS registration path.
	SpeechSourceType string `json:"speech_source_type,omitempty"`
	SpeechSourceRef  string `json:"speech_source_ref,omitempty"`
}
type HomeRow struct {
	ID          string            `json:"id"`
	Labels      map[string]string `json:"labels"`
	Items       []HomeItem        `json:"items"`
	DisplayMode string            `json:"display_mode,omitempty"`
}
type HomeItem struct {
	TileQuotaID      string       `json:"tile_quota_id,omitempty"`
	Fresh            bool         `json:"fresh,omitempty"`
	ID               string       `json:"id"`
	Kind             string       `json:"kind"`
	Title            string       `json:"title"`
	Subtitle         string       `json:"subtitle,omitempty"`
	Cover            string       `json:"cover,omitempty"`
	ResumePolicy     string       `json:"resume_policy,omitempty"`
	Provider         string       `json:"provider,omitempty"`
	OfflineAvailable bool         `json:"offline_available"`
	New              bool         `json:"new,omitempty"`      // fresh from a subscription
	Requires         string       `json:"requires,omitempty"` // see homeItemRequirement
	Command          core.Command `json:"command"`
	// Capabilities lets the admin portal/QML decide what to offer (RFID
	// assignment, browse-vs-play tap target) from this one provider-neutral
	// field instead of switching on Kind themselves -- see capabilities.go.
	Capabilities MediaCapabilities `json:"capabilities"`
	// BrowseTarget and PlaybackTarget are the provider-neutral Phase-17 action
	// contract consumed by the native UI. Legacy provider-specific fields stay
	// populated during the compatibility window, but new UI code should prefer
	// these two targets and never branch on provider names merely to navigate or
	// start playback.
	BrowseTarget   *ContentBrowseTarget `json:"browse_target,omitempty"`
	PlaybackTarget *PlaybackTarget      `json:"playback_target,omitempty"`
	// SpeechSourceType/SpeechSourceRef identify the exact TTS cache entry
	// this item's Title was pre-rendered under (see
	// registerLibrarySpeech and spotify_content.go's insert-time
	// EnsureText call), so a tap-to-speak POST /api/speak from QML is a
	// cache hit, never a provider-specific client-side decision. Empty
	// when an item has nothing pre-registered (Capabilities.CanTTS is then
	// also false, see CapabilitiesForKind).
	SpeechSourceType string `json:"speech_source_type,omitempty"`
	SpeechSourceRef  string `json:"speech_source_ref,omitempty"`
	// CreatedAt is when this item was added to MuPiBox (RFC3339, empty if
	// unknown/not tracked by its provider, e.g. local library folders).
	// Used by sortHomeItems for "date_asc"/"date_desc" row sort modes; not
	// a release/publication date -- see ROADMAP.md "Category Sorting" and
	// Phase 12 (Spotify Browse Cache), which is where real release-date
	// metadata would eventually come from.
	CreatedAt string `json:"created_at,omitempty"`
	// ModifiedAt is used for file-date sorting of local and NAS content only.
	ModifiedAt string `json:"modified_at,omitempty"`
	// DisplayMode is an optional per-configured-medium override for the
	// intermediate view opened by this item. Empty means use the global
	// content_display.mode.
	DisplayMode string `json:"display_mode,omitempty"`
	// SpotifyBrowse marks an item that navigates into a Spotify listing
	// (an artist's albums) instead of playing directly -- QML checks for
	// this field first, see docs/spotify.md's Phase 3B section. Never set
	// together with Command or SpotifyPlayURI.
	SpotifyBrowse *SpotifyBrowseTarget `json:"spotify_browse,omitempty"`
	// PodcastBrowse marks a configured RSS/Atom feed. Its episodes are
	// fetched only when the user opens the feed, not during Home rendering.
	PodcastBrowse *PodcastBrowseTarget `json:"podcast_browse,omitempty"`
	// ARDSoundsBrowse marks an ARD Sounds (formerly ARD Audiothek) show.
	// Episodes are fetched only when the user opens the show.
	ARDSoundsBrowse *ARDSoundsBrowseTarget `json:"ard_sounds_browse,omitempty"`
	// LocalBrowse marks a selected local-media directory that contains
	// nested playable folders. Tapping it opens the same intermediate browse
	// UI used by other hierarchical providers instead of flattening all
	// descendants onto Home.
	LocalBrowse *LocalBrowseTarget `json:"local_browse,omitempty"`
	// NASBrowse marks a selected NAS media root that contains album
	// subdirectories. Tapping it opens the provider-neutral intermediate
	// album view instead of flattening every descendant onto Home.
	NASBrowse *NASBrowseTarget `json:"nas_browse,omitempty"`
	// AudibleBrowse marks an admin-created Audible collection/saga. The row
	// label becomes the visible pseudo-artist/series card and tapping it opens
	// an intermediate view with only the selected audiobooks.
	AudibleBrowse *AudibleBrowseTarget `json:"audible_browse,omitempty"`
	// AudiblePlayASIN marks an Audible audiobook as a lazy playback target.
	// The actual short-lived authorized stream URL is resolved only on tap,
	// never embedded into Home JSON or persisted in navigation.
	AudiblePlayASIN string `json:"audible_play_asin,omitempty"`
	// ExternalBrowse/ExternalPlay cover provider-neutral Music Assistant and
	// Jellyfin content while reusing the same native browse/player UI.
	ExternalBrowse *ExternalBrowseTarget `json:"external_browse,omitempty"`
	ExternalPlay   *ExternalPlayTarget   `json:"external_play,omitempty"`
	// CollectionBrowse wraps all resolved items of one configured media row
	// behind a single named card. CollectionItem marks children returned by
	// the provider-neutral collection endpoint so QML can reuse the exact
	// same action dispatch as Home cards.
	CollectionBrowse *CollectionBrowseTarget `json:"collection_browse,omitempty"`
	CollectionItem   bool                    `json:"collection_item,omitempty"`
	// SpotifyPlayURI marks an item that starts Spotify playback directly on
	// tap (a bound album or playlist -- see ROADMAP.md "Category
	// Navigation": these are leaf, directly-playable content like a local
	// folder or radio station, not a browse container). QML sends this
	// straight to POST /api/spotify/command {"action":"play","uri":...},
	// which already does its own local/Spotify audio arbitration -- never
	// set together with Command or SpotifyBrowse.
	SpotifyPlayURI string `json:"spotify_play_uri,omitempty"`
	// SpotifyAlbumResolve is only used for Phase 44 flattened artist rows
	// when go-librespot supplied an album without a stable album ID. The
	// existing album-target endpoint resolves/falls back lazily on tap;
	// Home() itself never blocks on that lookup.
	SpotifyAlbumResolve *SpotifyAlbumResolveTarget `json:"spotify_album_resolve,omitempty"`
	// ResumeTarget is provider-neutral resume state. Local items still also
	// carry their existing core.Command for backwards compatibility; remote
	// providers use POST /api/resume so the backend can restore both the
	// provider context and the exact media position.
	ResumeTarget *ResumeTarget `json:"resume_target,omitempty"`
}

type ContentBrowseTarget struct {
	Provider string `json:"provider"`
	Type     string `json:"type"`
	ID       string `json:"id"`
	URI      string `json:"uri,omitempty"`
	Path     string `json:"path,omitempty"`
	Source   string `json:"source,omitempty"`
	SortMode string `json:"sort_mode,omitempty"`
}

type CollectionBrowseTarget struct {
	RowID string `json:"row_id"`
}

type ResumeTarget struct {
	Provider   string `json:"provider"`
	AccountID  string `json:"account_id,omitempty"`
	MediaID    string `json:"media_id"`
	ContextID  string `json:"context_id,omitempty"`
	ItemIndex  int    `json:"item_index,omitempty"`
	PositionMS int64  `json:"position_ms"`
}

// SpotifyBrowseTarget names the Spotify resource GET
// /api/spotify/content/{type}/{id}/children should list.
type SpotifyBrowseTarget struct {
	ProviderType string `json:"provider_type"`
	ProviderID   string `json:"provider_id"`
}

type SpotifyAlbumResolveTarget struct {
	ArtistID string `json:"artist_id"`
	Key      string `json:"key"`
}

type PodcastBrowseTarget struct {
	FeedURL string `json:"feed_url"`
}

type ARDSoundsBrowseTarget struct {
	ShowRef string `json:"show_ref"`
}

type LocalBrowseTarget struct {
	Path string `json:"path"`
}

type NASBrowseTarget struct {
	SourceRef string `json:"source_ref"`
	Path      string `json:"path,omitempty"`
}

type AudibleBrowseTarget struct {
	RowID string `json:"row_id"`
}

type ExternalBrowseTarget struct {
	Provider    string `json:"provider"`
	MediaType   string `json:"media_type"`
	ProviderID  string `json:"provider_id"`
	ProviderURI string `json:"provider_uri,omitempty"`
	Source      string `json:"source,omitempty"`
}

type ExternalPlayTarget struct {
	Provider    string `json:"provider"`
	MediaType   string `json:"media_type"`
	ProviderID  string `json:"provider_id"`
	ProviderURI string `json:"provider_uri"`
	Source      string `json:"source,omitempty"`
}

type API struct {
	netStatus                   networkStatusRuntime
	netControl                  networkControlRuntime
	remote                      remoteRuntime
	streamKeyOnce               sync.Once
	streamKey                   string
	pluginTimers                pluginTimerState
	webShares                   atomic.Pointer[pluginWebShares] // set with the routes
	alarms                      alarmRuntime
	alarmSound                  alarmSounder
	statusBar                   statusBarRuntime
	pluginUpdates               pluginUpdateRuntime
	osUpdate                    osUpdateRuntime
	notesGuests                 atomic.Int32 // open Lost Notes sessions
	guests                      guestSessions
	links                       sync.Mutex   // held while the links browser is open
	linksOpen                   atomic.Bool
	linksBlockedMu              sync.Mutex
	linksBlocked                map[string]map[string]int // address, refused host, attempts
	smartListening              smartListeningReport
	inputs                      inputRuntime // freely assigned buttons and dials
	phones                      phoneRuntime
	announcements               announcer
	albumDial                   albumDial
	childLibs                   childLibraryState
	smartAlbumStop              smartAlbumStopState
	limitEnd                    limitEnd // daily limit and quiet times
	tileEnd                     limitEnd // limit of a single tile
	smartCaptureEpoch           atomic.Uint64
	smartScreenshots            smartScreenshotCache
	smartTelegram               telegramRuntime
	smartMQTT                   mqttRuntime
	haMaintenance               haMaintenance
	libraryScanMu               sync.Mutex
	haProviders                 haProviderCache
	maLibrary                   maLibraryCache
	mediaImportMu               sync.Mutex
	absImport                   absImportState
	opticalOperationMu          sync.Mutex
	cdImport                    cdImportState
	Telemetry                   *telemetry.Service
	HAV1                        *HAV1Security
	terminalMu                  sync.Mutex
	terminalActive              bool
	haPoweroffTimerMu           sync.Mutex
	haPoweroffTimerFiring       bool
	haBootID                    func() (string, error)                      // nil reads the kernel boot ID; tests simulate reboots
	haBootClock                 func(wall time.Time) (time.Duration, error) // nil reads CLOCK_BOOTTIME; tests derive it from the simulated wall time
	Player                      *core.Controller
	audioOutput                 audioOutputCache
	pairConnecting              atomic.Bool
	AudioAnalysis               *audioanalysis.Analyzer
	Library                     *library.Library
	Inputs                      InputConfig
	HomeConfig                  HomeConfig
	TTS                         TTSConfig
	TTSVoicesDir                string
	TTSPreviewHTTP              *http.Client
	AllowInsecureTTSPreviewURLs bool
	Power                       PowerConfig
	Store                       *store.Store
	releases                    releaseDiscoveryState
	Connectivity                *connectivity.Manager
	Discovery                   *discovery.Manager
	System                      func() SystemStatus
	power                       powerWatch
	poweringOff                 atomic.Bool
	nameClipMu                  sync.Mutex
	nameClipRunning             *nameClip
	ble                         bleService
	oled                        oledService
	oledQRUntil                 atomic.Int64 // unix nanoseconds
	InternetProbe               func(context.Context) bool // nil: probeInternet
	internet                    atomic.Int32               // internetState, see StartInternetMonitor
	internetStandby             atomic.Bool                // standby as the internet monitor sees it, without the standby lock
	internetTrigger             atomic.Pointer[chan struct{}]
	standby                     standbyState
	uiLocalPolls                atomic.Uint64 // requests of the screen's own UI
	uiLastPoll                  atomic.Int64  // UnixNano of the last one
	wled                        wledRuntime
	abs                         absStreaming
	TTSManager                  *tts.Manager
	runtimeTTSManager           atomic.Pointer[tts.Manager]
	pianoMu                     sync.Mutex
	pianoAudio                  *pianoStreamPlayer
	studio                      studioRuntime
	ttsConfigMu                 sync.Mutex
	ttsVoiceMu                  sync.Mutex
	uiReadyInit                 sync.Once
	uiReadyOnce                 sync.Once
	uiReadyCh                   chan struct{}
	uiScreenshotCaptureMu       sync.Mutex
	uiScreenshotRequested       atomic.Uint64
	uiScreenshotPlayerOnly      atomic.Uint64
	uiScreenshotSafeGeneration  atomic.Uint64
	uiScreenshotReady           atomic.Uint64
	uiMessageMu                 sync.RWMutex
	uiMessageID                 atomic.Uint64
	uiMessage                   uiMessageState
	haPairingDisplay            uiMessageState
	uiActivityGeneration        atomic.Uint64
	powerState                  powerStateTracker
	UIScreenshotPath            string
	Spotify                     spotify.PlaybackManager
	Lyrics                      *lyrics.Resolver
	// SpotifyPauseConfirmPollInterval/SpotifyPauseTimeout override
	// pauseSpotifyIfPlaying's confirmation-poll cadence and overall
	// per-call budget (SRV-001). Zero means the real defaults (see
	// spotifyPauseConfirmPollInterval/spotifyPauseDefaultTimeout); tests
	// set both to a few milliseconds so a blocked-Pause/timeout test
	// never makes the suite slow.
	SpotifyPauseConfirmPollInterval time.Duration
	SpotifyPauseTimeout             time.Duration
	telegramPowerMu                 sync.Mutex
	telegramPowerSending            bool
	photoActivityMu                 sync.Mutex
	photoActivityActive             bool
	photoActivityAt                 time.Time
	photoActivityFraction           time.Duration
	photoActivityDirty              bool
	gameActivityMu                  sync.Mutex // trusted touch UI is the only activity reporter
	gameActivityID                  string
	gameActivityAt                  time.Time
	gameActivityFraction            time.Duration
	gameActivityDirty               bool       // unflushed counters across host polls
	listeningStatusMu               sync.Mutex // synchronize completion snapshot against Admin resets
	spotifyExternalMatchMu          sync.Mutex
	spotifyExternalMatchRevision    int64
	maQuotaQueueMu                  sync.Mutex
	maQuotaQueueKey                 string
	maQuotaQueueUntil               time.Time
	maQuotaQueueKeys                []string
	spotifyArtistTileMu             sync.Mutex
	spotifyArtistTileKey            string
	spotifyArtistTileRevision       int64
	spotifyArtistTileUntil          time.Time
	spotifyArtistTileMatches        []string
	spotifyExternalMatchKey         string
	spotifyExternalMatchURI         string
	spotifyExternalMatchUntil       time.Time
	spotifyProgressMu               sync.Mutex
	spotifyProgressProfile          string
	spotifyProgressProfileKnown     bool
	spotifyProgressAwaitStart       bool
	spotifyProgressBlockedURI       string
	spotifyProgressSawIdle          bool
	spotifyProgressLast             store.Progress
	spotifyProgressLastSave         time.Time
	spotifyProgressContext          string
	spotifyProgressPendingContext   string
	spotifyProgressPendingFromMedia string
	spotifyProgressPendingTarget    string
	// spotifyProgressHold is the album context whose fresh category start
	// must not bury an older checkpoint yet (see armSpotifyProgressHold).
	spotifyProgressHold     string
	spotifyProgressHoldSeen bool
	// Spotify Web API album crawling (see spotify_crawl.go).
	CrawlTuning          *crawlTuning
	crawl                crawlQueue
	artistPrefetching    sync.Map // artist id -> prefetch running
	tidalApp             tidalAppState
	tidalCoverNext       sync.Map // private TIDAL cover retry slots; no network on Home render
	bg                   bgTaskQueue
	preload              preloadJob
	smartSync            smartSyncJob
	lastLimitMu          sync.Mutex
	lastLimit            *spotify.LimitEvent
	lastSpotifyUse       atomic.Int64
	SpotifyAuth          *spotify.AuthManager
	SpotifyWebAPI        *spotify.WebAPIClient
	SpotifyDeviceName    string
	spotifyVolumeHandoff spotifyVolumeHandoff
	// spotifyVolumeEnforcer sends box volume corrections to Soloist.
	spotifyVolumeEnforcer     spotifyVolumeEnforcer
	spotifyVolumeEnforcerInit sync.Once
	spotifyStreamGate         spotifyStreamGate
	gallery                   galleryRuntime
	jellyfinCode              jellyfinQuickConnect
	spotifyActivationMu       sync.Mutex
	// SpotifyEmbed reads public embed/oEmbed pages (no Web API quota); nil
	// disables that source. See spotify_sources.go.
	SpotifyEmbed               *spotify.EmbedClient
	SpotifyAllowed             func() bool
	spotifyRuntimeMu           sync.Mutex
	spotifyRuntimeCtx          context.Context
	spotifyRuntimeCancel       context.CancelFunc
	spotifyManagerMu           sync.Mutex
	spotifyServiceSyncPending  bool // guarded by cppPolicyMu during settings saves
	SpotifyConfigDir           string
	AudibleHelperPath          string
	AudiblePythonPath          string
	AudibleStateDir            string
	audibleLoginMu             sync.Mutex
	audibleLogin               *audibleLoginSession
	audibleSyncMu              sync.Mutex
	audibleReady               atomic.Bool
	audibleHLSOnce             sync.Once
	spotifyStartMute           spotifyStartMute
	displaySignal              displaySignalState
	nowPlayingMu               sync.Mutex
	nowPlayingLast             string
	nowPlayingCoverFetches     sync.Map
	audibleHLSBridge           *audibleHLSBridge
	audibleLibraryMu           sync.RWMutex
	audibleLibrary             []audibleSyncItem
	Podcast                    *podcast.Client
	podcastOnce                sync.Once
	PodcastDownloadHTTP        *http.Client
	PodcastOfflineDir          string
	ApplePodcasts              *applepodcastsprovider.Client
	applePodcastsOnce          sync.Once
	podcastOfflineMu           sync.Mutex
	podcastOfflineTransfers    map[string]podcastOfflineTransfer
	podcastOfflineTransferSeq  uint64
	podcastOfflineSyncing      map[string]bool
	ARDSounds                  *ardsoundsprovider.Client
	ardSoundsOnce              sync.Once
	nasInit                    sync.Once
	nasMu                      sync.RWMutex
	nasStatus                  map[string]NASRuntimeStatus
	nasScan                    NASScanStatus
	nasTrigger                 chan struct{}
	nasRescanRequested         atomic.Bool
	nasMediaConfigMu           sync.Mutex   // serializes NAS configuration changes and local deletion
	nasMediaWrites             sync.RWMutex // active NAS writers exclude local deletion
	nasTrashMu                 sync.Mutex   // after nasMediaWrites
	nasTrashPurged             atomic.Int64
	nasLocalCopyMu             sync.Mutex
	nasLocalCopyJobs           map[string]NASLocalCopyStatus
	nasLocalCopyLastScheduled  map[string]time.Time
	nasLocalCopyCancels        map[string]context.CancelFunc
	NewAudioBackend            func() audio.Backend
	Version                    string
	MusicDir                   string
	ColoringPagesDir           string
	GalleryDir                 string
	BackupDir                  string
	SplashStateDir             string
	SplashAssetsDir            string
	splashMu                   sync.Mutex // the link to the next start picture
	RFIDReaderFactory          RFIDReaderFactory
	PN532ReaderFactory         RFIDReaderFactory
	PN532GPIOUARTReaderFactory RFIDReaderFactory
	PN532SPIReaderFactory      RFIDReaderFactory
	PN532I2CReaderFactory      RFIDReaderFactory
	PN5180ReaderFactory        RFIDReaderFactory
	RC522ReaderFactory         RFIDReaderFactory
	RFIDSysfsRoot              string
	RFIDByIDRoot               string
	RFIDSerialByIDRoot         string
	RFIDDevRoot                string
	rfidStateInit              sync.Once
	rfidStateValue             *rfidState
	GPIOBackend                gpio.Backend
	gpioMu                     sync.Mutex
	gpioManager                *gpio.ButtonManager
	jackMu                     sync.Mutex
	jackDetector               *gpio.StateDetector
	jackError                  string
	rotaryMu                   sync.Mutex
	rotaryManager              *gpio.RotaryManager
	rotaryPressManager         *gpio.ButtonManager
	fanMu                      sync.Mutex
	fanManager                 *gpio.FanManager
	ledMu                      sync.Mutex
	ledManager                 *gpio.LEDManager
	ArtworkCache               *artwork.Cache
	// AllowInsecureArtworkURLs disables validateArtworkCoverURL's
	// https-only/no-private-host check -- production always leaves this
	// false; tests set it to true so they can point a cover url at a
	// local httptest server (which is http:// and loopback by
	// construction) without weakening the real SSRF guard.
	AllowInsecureArtworkURLs bool
	DeviceRoot               string
	libraryMu                sync.RWMutex
	downloadBusy             atomic.Bool
	coverSearch              coverSearchState
	cdFormats                cdFormatCache
	libraryPublishMu         sync.Mutex // serialize library + Player.SetLibrary publication
	embeddedCovers           embeddedCoverState
	usb                      usbMediaState
	// NASIndexDir holds the NAS index snapshots (empty disables them).
	NASIndexDir           string
	mupihatCacheMu        sync.Mutex
	mupihatCacheValue     MuPiHATStatus
	mupihatCacheAt        time.Time
	batteryEstimate       batteryEstimator
	systemSoundInit       sync.Once
	systemSoundRuntime    *systemSoundPlayer
	startupSoundOnce      sync.Once
	shutdownSoundPlayed   atomic.Bool
	audibleProbeMu        sync.Mutex
	audibleProbeAt        time.Time
	audibleProbeConnected bool
	audibleProbeErr       string
	lastButtonSoundMu     sync.Mutex
	lastButtonSoundAt     time.Time
	uiRestartGeneration   atomic.Uint64
	adminSessionInit      sync.Once
	restoreMu             sync.Mutex       // serializes backup restores
	homeCache             homeCache        // last encoded /api/home body, see home_cache.go
	mediaCatalogState     mediaCatalogState
	mediaSearchIndex      mediaSearchIndex // normalized NAS titles, refreshed only when library snapshot changes
	adminSessions         *adminSessionStore
	appPairingMu          sync.Mutex
	appPairingChallenge   appPairingChallenge
	backgroundInit        sync.Once
	backgroundCtx         context.Context
	backgroundCancel      context.CancelFunc
	backgroundWG          sync.WaitGroup
	cppPolicyMu           sync.Mutex // serializes local ceiling and route policy changes
	maVolumeMu            sync.Mutex
	maVolumeUpdated       time.Time
	maVolumeFetching      bool
	maVolumeKnown         bool
	maVolumeValue         int
	maVolumeTurnInit      sync.Once
	maVolumeTurn          chan struct{} // one volume change of the local MA player at a time
	maStarts              int           // local MA starts in flight, guarded by maVolumeMu
	maStartUntil          time.Time     // accepted local MA start that may not be reported yet
	// Independently started Music Assistant streams need an idle-power guard.
	sendspinProbeMu         sync.Mutex
	sendspinProbeRefreshMu  sync.Mutex // network/PipeWire I/O never holds sendspinProbeMu
	sendspinProbeAt         time.Time
	maPosition              maPositionClock
	sendspinProbePlaying    bool
	sendspinProbeAudible    bool // actual running stream; distinct from paused queue ownership
	sendspinProbeUnknown    bool // fail closed for idle shutdown if both probes fail
	sendspinProbeMeta       map[string]any
	sendspinAnsweredAt      time.Time      // last time Music Assistant told the state of this player
	sendspinTitleEndSince   time.Time      // the title shown has reached its end
	sendspinPauseIntent     map[string]any // successful explicit pause on this physical box
	sendspinPauseUntil      time.Time      // bounded protection against stale MA status after pause
	sendspinControlPending  bool           // pin a verified source while its transport command is in flight
	sendspinResumeUntil     time.Time      // bounded grace for an accepted MA transition
	sendspinSkipPending     bool           // keep the previous source during an acknowledged skip
	sendspinProbeUpdating   bool
	sendspinProbeGeneration uint64 // reject a refresh started before a source handoff
	sendspinHandoffBlocked  bool   // previous MA session must not reappear after local playback
	sendspinHandoffMedia    string // identifies the MA title that yielded to local playback
	sendspinHandoffSawIdle  bool
	profileSwitchMu         sync.Mutex
	touchSleepMu            sync.Mutex
	touchSleepPINFailures   int
	touchSleepBlockedUntil  time.Time
	profilePINFailures      int
	profilePINBlockedUntil  time.Time
	parentalRuntimeMu       sync.Mutex
	parentalRuntimeLoaded   bool
	parentalRuntime         store.ParentalRuntimeState
	parentalRuntimeSaved    []byte // JSON last loaded or written; nil forces the next flush
	parentalRuntimeFailing  bool   // the last flush failed; logged once until a write succeeds
	ttsPreRenderMu          sync.Mutex
	ttsPreRenderCtx         context.Context
	ttsPreRenderCancel      context.CancelFunc
	ttsPreRenderWG          sync.WaitGroup

	// Power-off by a timer, see timer_poweroff.go.
	timerFireMu          sync.Mutex // one at a time, with its shutdown sound
	timerPowerMu         sync.Mutex // hand-over and cancel; guards the fields below
	timerPowerAcceptedAt time.Time
	sleepPoweroffGen     uint64      // a new value withdraws a pending power-off
	sleepPoweroffFiring  atomic.Bool // the shutdown sound is playing

	// RequireAdminPassword enforces the first-run password (audit
	// FINDING-011): until an Admin password exists, the Admin API only
	// answers the setup routes (see adminSetupRoute). The backend binary
	// enables it; tests of unrelated Admin routes keep the open default.
	RequireAdminPassword bool

	// UIReadyMarker is created once the touchscreen UI reports ready, so
	// boot services ordered after the UI (scripts/wait-ui-ready.sh) need
	// not poll the journal. Empty disables it, as in tests.
	UIReadyMarker string
}

func jsonResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, status int, err error) {
	if errors.Is(err, core.ErrNASUnavailable) {
		jsonResponse(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error(), "code": "nas_unavailable"})
		return
	}
	var newer *pluginapps.NeedsNewerError
	if errors.As(err, &newer) {
		jsonResponse(w, status, map[string]string{"error": err.Error(), "code": "incompatible", "min_ng": newer.NG})
		return
	}
	if errors.Is(err, errMAReferenceOutdated) {
		jsonResponse(w, http.StatusNotFound, map[string]string{"error": err.Error(), "code": "music_reference_outdated"})
		return
	}
	if errors.Is(err, errMAAutoplayRefused) {
		jsonResponse(w, http.StatusBadGateway, map[string]string{"error": err.Error(), "code": "music_autoplay_refused"})
		return
	}
	jsonResponse(w, status, map[string]string{"error": err.Error()})
}

// maxJSONRequestBody bounds every JSON request body, so a LAN client cannot
// make the Pi buffer an arbitrarily large document in memory.
const maxJSONRequestBody = 256 << 10

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return fmt.Errorf("Content-Type must be application/json")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONRequestBody)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	return nil
}
func (a *API) CurrentTTSManager() *tts.Manager {
	if manager := a.runtimeTTSManager.Load(); manager != nil {
		return manager
	}
	// Tests and non-deferred callers can keep constructing API with the
	// legacy field directly. Production startup leaves it nil and installs
	// the real manager atomically after UI_READY.
	return a.TTSManager
}

func (a *API) SetRuntimeTTSManager(manager *tts.Manager) {
	if manager != nil {
		a.runtimeTTSManager.Store(manager)
	}
}

func (a *API) UIReadySignal() <-chan struct{} {
	a.uiReadyInit.Do(func() { a.uiReadyCh = make(chan struct{}) })
	return a.uiReadyCh
}

func (a *API) markUIReady() {
	a.UIReadySignal()
	a.uiReadyOnce.Do(func() {
		close(a.uiReadyCh)
		if a.UIReadyMarker == "" {
			return
		}
		// The runtime directory is tmpfs: the marker means "ready in this
		// boot", like MUPIBOX_UI_READY in this boot's journal.
		if err := os.WriteFile(a.UIReadyMarker, nil, 0o644); err != nil {
			log.Printf("UI ready marker not written: %v", err)
		}
	})
}

func (a *API) backgroundContext() context.Context {
	a.backgroundInit.Do(func() { a.backgroundCtx, a.backgroundCancel = context.WithCancel(context.Background()) })
	return a.backgroundCtx
}

// runBackground launches a tracked, cancellable background task (bulk TTS
// content registration triggered by a library rescan, a language/voice
// switch, rebuild or fill-missing). Tracked by a WaitGroup and bound to a
// context cancelled by Shutdown, so stopping the server never leaves a
// detached goroutine racing a store that is about to close.
func (a *API) runBackground(fn func(ctx context.Context)) {
	ctx := a.backgroundContext()
	a.backgroundWG.Add(1)
	go func() {
		defer a.backgroundWG.Done()
		fn(ctx)
	}()
}

// Shutdown cancels and waits for every tracked runBackground task. Call
// this once during graceful server shutdown, before closing the store.
func (a *API) Shutdown() {
	a.stopOLED()
	a.wledShutdown()
	a.standby.mu.Lock()
	started := a.standby.started
	a.standby.mu.Unlock()
	if started {
		noteBackendStopped()
	}
	screenCtx, screenCancel := context.WithTimeout(context.Background(), 12*time.Second)
	a.StopScreenCast(screenCtx)
	screenCancel()
	// Before background work stops: the last Audible position should reach
	// the account; whatever does not stays pending for the next start.
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 6*time.Second)
	a.FlushAudiblePositions(flushCtx)
	flushCancel()
	a.backgroundContext()
	a.backgroundCancel()
	a.backgroundWG.Wait()
	if a.Spotify != nil {
		a.observeSpotifyProgress(a.Spotify.Status(), true)
	}
	a.FlushSpotifyUsage()
	if manager := a.CurrentTTSManager(); manager != nil {
		manager.Stop()
	}
	a.stopPiano()
	a.studioStop()
	a.phoneStream().Stop()
	a.StopRFIDReaders()
	a.stopBLEReader()
	a.StopFanManager()
	a.StopLEDManager()
	a.StopRotaryManager()
	a.StopHeadphoneDetector()
	a.StopButtonManager()
	a.StopInputs()
}

func (a *API) librarySnapshot() *library.Library {
	a.libraryMu.RLock()
	defer a.libraryMu.RUnlock()
	return a.Library
}
func (a *API) rescanLibrary() error {
	a.libraryScanMu.Lock()
	defer a.libraryScanMu.Unlock()
	current := a.librarySnapshot()
	if current == nil {
		return fmt.Errorf("library unavailable")
	}
	next, err := library.Scan(current.Root)
	if err != nil {
		return err
	}
	a.libraryPublishMu.Lock()
	defer a.libraryPublishMu.Unlock()
	// Pick up the most recent NAS snapshot while publishing. A long local
	// scan can overlap a NAS refresh; using the snapshot captured before
	// the local scan would erase freshly indexed NAS media.
	a.libraryMu.Lock()
	if latest := a.Library; latest != nil {
		for _, root := range latest.Roots {
			if filepath.Clean(root) != filepath.Clean(next.Root) {
				next.Roots = append(next.Roots, root)
			}
		}
		for _, folder := range latest.Folders {
			if folder.Source != "" {
				next.Folders = append(next.Folders, folder)
			}
		}
	}
	library.ApplyTrackOrder(next.Folders)
	a.Library = next
	a.libraryMu.Unlock()
	if a.Player != nil {
		a.Player.SetLibrary(next)
	}
	a.scheduleEmbeddedCoverPrefetch()
	// A library rescan only queues proactive speech when automatic
	// pre-rendering is enabled. Artwork/library data itself is unaffected.
	a.runAutomaticTTSPreRendering(func(ctx context.Context) { a.registerLibrarySpeech(ctx) })
	return nil
}
func (a *API) localDirectories() ([]library.Directory, error) {
	lib := a.librarySnapshot()
	if lib == nil {
		return nil, fmt.Errorf("library unavailable")
	}
	return library.Directories(lib.Root)
}
// cleanLocalRowPath returns the folder a local row points to, relative to the
// music root; empty means the whole library.
func cleanLocalRowPath(ref string) string {
	clean := pathpkg.Clean(strings.Trim(strings.ReplaceAll(ref, "\\", "/"), "/"))
	if clean == "." {
		return ""
	}
	return clean
}

func (a *API) localLibraryItems(row HomeRowConfig) []HomeItem {
	if a.librarySnapshot() == nil {
		return []HomeItem{}
	}
	selected := ""
	if row.SourceType == "path" {
		selected = cleanLocalRowPath(row.SourceRef)
	}
	if selected != "" {
		if item, ok := a.selectedLocalPathItem(selected); ok {
			return []HomeItem{item}
		}
		return []HomeItem{}
	}

	// Phase 28: an entire-library row is one hierarchical browser entry, not a
	// flat dump of every playable leaf directory onto Home. If the row itself
	// is configured as a collection, that collection already provides the
	// parent card, so expose the root children directly inside it instead of
	// inserting an unnecessary second "Local media" level.
	if row.Collection {
		return a.localBrowseHomeItems("")
	}
	if root, ok := a.localLibraryRootItem(row); ok {
		return []HomeItem{root}
	}
	return []HomeItem{}
}
func (a *API) resumeItems(row HomeRowConfig) []HomeItem {
	if a.Store == nil {
		return []HomeItem{}
	}
	limit, err := strconv.Atoi(strings.TrimSpace(row.SourceRef))
	if err != nil || limit < 1 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	return a.buildResumeItems(limit)
}

func homeConfigFromNavigation(nav store.Navigation) HomeConfig {
	out := HomeConfig{Categories: make([]HomeCategoryConfig, 0, len(nav.Categories))}
	for _, c := range nav.Categories {
		categorySort := strings.TrimSpace(c.SortMode)
		if categorySort == "" {
			categorySort = "alpha_asc"
		}
		cat := HomeCategoryConfig{ID: c.ID, Labels: c.Labels, Rows: make([]HomeRowConfig, 0, len(c.Rows)), SortMode: categorySort, FlattenChildren: c.FlattenChildren}
		for _, r := range c.Rows {
			cat.Rows = append(cat.Rows, HomeRowConfig{ID: r.ID, Labels: r.Labels, Provider: r.Provider, SourceType: r.SourceType, SourceRef: r.SourceRef, SortMode: r.SortMode, DisplayMode: r.DisplayMode, Collection: r.Collection})
		}
		out.Categories = append(out.Categories, cat)
	}
	return out
}
func (a *API) currentHomeConfig() HomeConfig {
	if a.Store != nil {
		if nav, err := a.Store.LoadNavigation(); err == nil {
			return homeConfigFromNavigation(nav)
		}
	}
	return a.HomeConfig
}

// Sort rendered rows only after provider metadata has been resolved. Non-collection
// labels are not necessarily visible. Preserve each row's own ordering and the
// stored order for manual mode and ties.
func sortRenderedCategoryRows(rows []HomeRow, mode, language string) {
	if mode == "" {
		mode = "alpha_asc"
	}
	if mode != "alpha_asc" && mode != "alpha_desc" {
		return
	}
	key := func(row HomeRow) string {
		if len(row.Items) > 0 && strings.TrimSpace(row.Items[0].Title) != "" {
			return row.Items[0].Title
		}
		return firstText(resolveLabel(row.Labels, language), row.ID)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		cmp := compareNaturalTitle(key(rows[i]), key(rows[j]))
		if mode == "alpha_desc" {
			return cmp > 0
		}
		return cmp < 0
	})
}

func (a *API) Home() Home {
	rawCfg := a.currentHomeConfig()
	profileRuntime := a.parentalRuntimeSnapshot()
	cfg := profileHomeConfig(rawCfg, a.childView(profileRuntime, profileRuntime.ActiveProfile))
	parental := a.parentalSettings()
	if len(rawCfg.Categories) == 0 && len(cfg.Categories) == 0 && !profileLibraryRestricted(profileRuntime) {
		cfg.Categories = []HomeCategoryConfig{{ID: "music", Labels: map[string]string{"de": "Musik", "en": "Music"}, Rows: []HomeRowConfig{{ID: "local-library", Labels: map[string]string{"de": "Lokale Musik", "en": "Local music"}, Provider: "local-library"}}}}
	}
	categories := make([]HomeCategory, 0, len(cfg.Categories))
	sortLanguage := "de"
	if a.Store != nil {
		if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok && strings.TrimSpace(settings.Language) != "" {
			sortLanguage = settings.Language
		}
	}
	for _, category := range cfg.Categories {
		out := HomeCategory{ID: category.ID, Labels: category.Labels, Rows: []HomeRow{}, SpeechSourceType: "category", SpeechSourceRef: category.ID}
		categoryRows := category.Rows
		groupedRows := mixedCollectionMemberIDs(category.Rows)
		for _, row := range categoryRows {
			if groupedRows[row.ID] {
				continue
			}
			if parentalProviderBlocked(parental, row.Provider) {
				continue
			}
			items := a.homeItemsForRow(row)
			if !row.Collection && category.FlattenChildren && len(category.Rows) == 1 && len(items) == 1 && items[0].Capabilities.CanBrowse {
				if children, ok := a.flattenHomeChildren(items[0]); ok && len(children) > 0 {
					items = children
				}
			}
			// Flattened Spotify albums have stable names and release dates;
			// respect the same sort preference as standalone album cards.
			items = parentalFilterItems(parental, items)
			sortHomeItems(items, row.SortMode)
			if row.DisplayMode != "" && row.DisplayMode != "inherit" {
				for i := range items {
					items[i].DisplayMode = row.DisplayMode
				}
			}
			if rowIsCollection(row) && len(items) > 0 {
				items = []HomeItem{a.collectionHomeItem(row, items)}
			}
			for i := range items {
				normalizeHomeItemTargets(&items[i])
				if b, ok := tileChoice(items[i]); ok {
					items[i].TileQuotaID = tileQuotaKey(b.Kind, b.Ref)
				}
				if (row.Provider == "local-library" || row.Provider == "nas-library") && items[i].BrowseTarget != nil {
					items[i].BrowseTarget.SortMode = row.SortMode
				}
				setHomeItemRequirement(&items[i])
			}
			out.Rows = append(out.Rows, HomeRow{ID: row.ID, Labels: row.Labels, Items: items, DisplayMode: row.DisplayMode})
		}
		sortRenderedCategoryRows(out.Rows, category.SortMode, sortLanguage)
		if parental.Enabled && len(out.Rows) == 0 {
			continue
		}
		categories = append(categories, out)
	}
	categories = a.usbHomeCategories(categories)
	if favs, _, err := a.favoriteItems(); err == nil && len(favs) > 0 {
		favs = parentalFilterItems(parental, favs)
		if len(favs) > 0 {
			categories = append([]HomeCategory{{
				ID:     "__favorites",
				Labels: map[string]string{"de": "Favoriten", "en": "Favorites"},
				Rows:   []HomeRow{{ID: "__favorites-row", Labels: map[string]string{"de": "Favoriten", "en": "Favorites"}, Items: favs}},
			}}, categories...)
		}
	}
	for i := range categories {
		categories[i].Cover = a.userMediaArtworkURL("category", categories[i].ID)
	}
	return Home{Categories: categories, GroupCovers: a.communityGroupCovers()}
}

// compareNumberRuns compares decimal runs without integer overflow.
func compareNumberRuns(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if a == "" {
		a = "0"
	}
	if b == "" {
		b = "0"
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return strings.Compare(a, b)
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// compareNaturalTitle compares numeric substrings as numbers instead of
// character-by-character (e.g. "Folge 2" before "Folge 10").
func compareNaturalTitle(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for len(a) > 0 && len(b) > 0 {
		if isASCIIDigit(a[0]) && isASCIIDigit(b[0]) {
			i, j := 0, 0
			for i < len(a) && isASCIIDigit(a[i]) {
				i++
			}
			for j < len(b) && isASCIIDigit(b[j]) {
				j++
			}
			if n := compareNumberRuns(a[:i], b[:j]); n != 0 {
				return n
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] < b[0] {
			return -1
		}
		if a[0] > b[0] {
			return 1
		}
		a, b = a[1:], b[1:]
	}
	if len(a) > 0 {
		return 1
	}
	if len(b) > 0 {
		return -1
	}
	return 0
}

func firstNumberInTitle(title string) (string, bool) {
	for i := 0; i < len(title); i++ {
		if !isASCIIDigit(title[i]) {
			continue
		}
		j := i + 1
		for j < len(title) && isASCIIDigit(title[j]) {
			j++
		}
		return title[i:j], true
	}
	return "", false
}

// sortHomeItems applies row-level ordering without destroying provider order
// for ties, undated items, or manually sorted collections.
// sortableHomeItemDate preserves the configured added-date semantics for
// online providers, while local/NAS items use their indexed file modification
// timestamp (rather than silently sorting every item as an unknown date).
func sortableHomeItemDate(item HomeItem) string {
	if item.Provider == "local-library" || item.Provider == "nas-library" {
		return item.ModifiedAt
	}
	return item.CreatedAt
}

// sortHomeItems reorders items in place per mode (see store.ValidSortModes),
// ROADMAP.md "Category Sorting". "manual" (including "" and any
// unrecognized value) is a no-op: items already arrive in the
// provider-specific *ItemsForRow function's own order, which for every
// current provider already is the admin/insertion order this mode means.
// sort.SliceStable is used throughout so items tied on the sort key (equal
// titles or missing timestamps) keep their existing relative order.
// For date_asc/date_desc, items without timestamps trail in both directions.
// Local and NAS timestamps are file modification times, not added dates.
func sortHomeItems(items []HomeItem, mode string) {
	switch mode {
	case "alpha_asc", "alpha_desc":
		descending := mode == "alpha_desc"
		sort.SliceStable(items, func(i, j int) bool {
			cmp := compareNaturalTitle(items[i].Title, items[j].Title)
			if descending {
				return cmp > 0
			}
			return cmp < 0
		})
	case "natural_asc", "natural_desc":
		descending := mode == "natural_desc"
		sort.SliceStable(items, func(i, j int) bool {
			cmp := compareNaturalTitle(items[i].Title, items[j].Title)
			if descending {
				return cmp > 0
			}
			return cmp < 0
		})
	case "numeric_asc", "numeric_desc":
		descending := mode == "numeric_desc"
		sort.SliceStable(items, func(i, j int) bool {
			a, aok := firstNumberInTitle(items[i].Title)
			b, bok := firstNumberInTitle(items[j].Title)
			if !aok {
				return false
			}
			if !bok {
				return true
			}
			cmp := compareNumberRuns(a, b)
			if cmp == 0 {
				cmp = compareNaturalTitle(items[i].Title, items[j].Title)
			}
			if descending {
				return cmp > 0
			}
			return cmp < 0
		})
	case "date_asc", "date_desc":
		descending := mode == "date_desc"
		sort.SliceStable(items, func(i, j int) bool {
			a, b := sortableHomeItemDate(items[i]), sortableHomeItemDate(items[j])
			if a == "" {
				return false
			}
			if b == "" {
				return true
			}
			if descending {
				return a > b
			}
			return a < b
		})
	}
}

func (a *API) currentSettings() (store.BoxSettings, error) {
	if a.Store != nil {
		v, ok, err := a.Store.LoadBoxSettings()
		if err != nil {
			return store.BoxSettings{}, err
		}
		if ok {
			return v, nil
		}
	}
	maxVolume := 60
	if a.Player != nil {
		if status := a.Player.Status(); status.MaxVolume > 0 {
			maxVolume = status.MaxVolume
		}
	}
	return store.BoxSettings{Language: "de", AdminLanguage: "en", TTS: store.TTSSettings{Enabled: a.TTS.Enabled, Language: a.TTS.Language, Provider: a.TTS.Provider}, Power: store.PowerSettings{IdleShutdownMinutes: a.Power.IdleShutdownMinutes}, Audio: store.AudioSettings{StartupVolume: min(30, maxVolume), MaxVolume: maxVolume}, Display: store.DisplaySettings{Brightness: 100, UISize: "large"}, Bluetooth: store.BluetoothSettings{Enabled: false}, Theme: "modern-dark", Player: store.PlayerSettings{SeekStepSeconds: 10, SeekButtons: "on", Mode: "dedicated", MiniPlayerSize: "standard", CoverLaunchAnimation: "on", SourceBadges: "off", VisualizerStyle: "off", VisualizerIntensity: "normal", VisualizerPlacement: "cover"}}, nil
}
func (a *API) wifiAdapters() ([]connectivity.WiFiAdapter, string, string, error) {
	if a.Connectivity == nil {
		return nil, "", "", fmt.Errorf("connectivity manager unavailable")
	}
	adapters, err := a.Connectivity.ListWiFiAdapters()
	if err != nil {
		return nil, "", "", err
	}
	settings, err := a.currentSettings()
	if err != nil {
		return nil, "", "", err
	}
	configured := ""
	configuredMAC := strings.TrimSpace(strings.ToLower(settings.WiFi.PrimaryMAC))
	if configuredMAC != "" {
		for _, adapter := range adapters {
			if strings.ToLower(adapter.MAC) == configuredMAC {
				configured = adapter.Interface
				break
			}
		}
	}
	if configured == "" {
		legacyName := strings.TrimSpace(settings.WiFi.PrimaryInterface)
		for _, adapter := range adapters {
			if adapter.Interface == legacyName {
				configured = legacyName
				break
			}
		}
	}
	if configured == "" {
		for _, adapter := range adapters {
			if adapter.Usable && adapter.State == "up" {
				configured = adapter.Interface
				break
			}
		}
	}
	if configured == "" && len(adapters) > 0 {
		configured = adapters[0].Interface
	}
	// Preferred is only the stored user choice (by MAC). Selected/active is what
	// is actually usable right now: a preferred adapter that is down or has no
	// address must not be reported as the current adapter while another one
	// carries a working connection.
	for index := range adapters {
		// Enabled is DietPi's real state (from connectivity.ListWiFiAdapters).
		adapters[index].Preferred = adapters[index].Interface == configured
	}
	selected := ""
	for _, adapter := range adapters { // 1. the preferred adapter, if it really works
		if adapter.Preferred && adapter.Usable && adapter.Connected {
			selected = adapter.Interface
		}
	}
	if selected == "" {
		for _, adapter := range adapters { // 2. any adapter that really works
			if adapter.Usable && adapter.Connected {
				selected = adapter.Interface
				break
			}
		}
	}
	if selected == "" {
		for _, adapter := range adapters { // 3. nothing connected yet: the preferred one that is up
			if adapter.Preferred && adapter.Usable && adapter.Enabled {
				selected = adapter.Interface
			}
		}
	}
	if selected == "" {
		for _, adapter := range adapters {
			if adapter.Usable && adapter.State == "up" {
				selected = adapter.Interface
				break
			}
		}
	}
	for index := range adapters {
		adapters[index].Selected = adapters[index].Interface == selected
	}
	return adapters, configured, selected, nil
}
func (a *API) networkAdapters() ([]connectivity.NetworkAdapter, string, string, error) {
	if a.Connectivity == nil {
		return nil, "", "", fmt.Errorf("connectivity manager unavailable")
	}
	adapters, err := a.Connectivity.ListNetworkAdapters()
	if err != nil {
		return nil, "", "", err
	}
	settings, err := a.currentSettings()
	if err != nil {
		return nil, "", "", err
	}
	configured := ""
	configuredMAC := strings.TrimSpace(strings.ToLower(settings.WiFi.PrimaryMAC))
	for _, adapter := range adapters {
		if configuredMAC != "" && strings.EqualFold(adapter.MAC, configuredMAC) {
			configured = adapter.Interface
			break
		}
	}
	if configured == "" {
		legacy := strings.TrimSpace(settings.WiFi.PrimaryInterface)
		for _, adapter := range adapters {
			if adapter.Interface == legacy {
				configured = legacy
				break
			}
		}
	}
	if configured == "" {
		for _, adapter := range adapters {
			if adapter.Enabled && adapter.Connected {
				configured = adapter.Interface
				break
			}
		}
	}
	if configured == "" && len(adapters) > 0 {
		configured = adapters[0].Interface
	}
	for i := range adapters {
		adapters[i].Preferred = adapters[i].Interface == configured
	}
	selected := ""
	for _, adapter := range adapters {
		if adapter.Preferred && adapter.Enabled && adapter.Connected {
			selected = adapter.Interface
			break
		}
	}
	if selected == "" {
		for _, adapter := range adapters {
			if adapter.Enabled && adapter.Connected {
				selected = adapter.Interface
				break
			}
		}
	}
	if selected == "" {
		selected = configured
	}
	for i := range adapters {
		adapters[i].Selected = adapters[i].Interface == selected
	}
	return adapters, configured, selected, nil
}

func (a *API) wifiAdapter(name string) (connectivity.WiFiAdapter, error) {
	adapters, _, _, err := a.wifiAdapters()
	if err != nil {
		return connectivity.WiFiAdapter{}, err
	}
	for _, adapter := range adapters {
		if adapter.Interface == name {
			if !adapter.Enabled {
				return adapter, fmt.Errorf("Wi-Fi adapter %s is not enabled", name)
			}
			if !adapter.Usable {
				return adapter, fmt.Errorf("Wi-Fi adapter %s is not ready", name)
			}
			return adapter, nil
		}
	}
	return connectivity.WiFiAdapter{}, fmt.Errorf("unknown Wi-Fi adapter %s", name)
}

type savedWiFiView struct {
	Priority *int                      `json:"priority,omitempty"`
	SSID     string                    `json:"ssid"`
	Current  bool                      `json:"current"`
	IPv4     store.WiFiNetworkSettings `json:"ipv4"`
}

func wifiProfileConfigs(profiles map[string]store.WiFiNetworkSettings) []connectivity.WiFiProfileConfig {
	result := make([]connectivity.WiFiProfileConfig, 0, len(profiles))
	for ssid, profile := range profiles {
		result = append(result, connectivity.WiFiProfileConfig{
			SSID: ssid, Mode: profile.Mode, Address: profile.Address,
			Gateway: profile.Gateway, DNS: append([]string(nil), profile.DNS...),
		})
	}
	sort.Slice(result, func(i, j int) bool { return strings.ToLower(result[i].SSID) < strings.ToLower(result[j].SSID) })
	return result
}

func (a *API) savedWiFiNetworks(ctx context.Context, iface string) ([]savedWiFiView, error) {
	if a.Connectivity == nil {
		return nil, fmt.Errorf("connectivity manager unavailable")
	}
	settings, err := a.currentSettings()
	if err != nil {
		return nil, err
	}
	networks, listErr := a.Connectivity.SavedWiFiNetworksWithPriority(ctx, iface)
	if listErr != nil {
		result := make([]savedWiFiView, 0, len(settings.WiFi.Profiles))
		for ssid, profile := range settings.WiFi.Profiles {
			result = append(result, savedWiFiView{SSID: ssid, Current: false, IPv4: profile})
		}
		sort.Slice(result, func(i, j int) bool { return strings.ToLower(result[i].SSID) < strings.ToLower(result[j].SSID) })
		return result, nil
	}
	result := make([]savedWiFiView, 0, len(networks))
	for _, network := range networks {
		profile, ok := settings.WiFi.Profiles[network.SSID]
		if !ok || profile.Mode == "" {
			profile.Mode = "dhcp"
		}
		result = append(result, savedWiFiView{SSID: network.SSID, Current: network.Current, IPv4: profile, Priority: network.Priority})
	}
	return result, nil
}

func (a *API) applyWiFiProfiles(ctx context.Context, settings store.BoxSettings, iface string) error {
	if a.Connectivity == nil {
		return fmt.Errorf("connectivity manager unavailable")
	}
	profiles := wifiProfileConfigs(settings.WiFi.Profiles)
	if err := a.Connectivity.ApplyWiFiProfiles(ctx, profiles, settings.WiFi.PowerSave); err != nil {
		return err
	}
	if err := a.Connectivity.SyncWiFiProfileIDs(ctx, iface, profiles); err != nil {
		return err
	}
	return nil
}

func selectWiFiAdapter(w http.ResponseWriter, r *http.Request, a *API, iface string) {
	_ = r
	if a.Store == nil || a.Connectivity == nil {
		problem(w, 503, fmt.Errorf("persistent connectivity settings unavailable"))
		return
	}
	detected, err := a.Connectivity.ListWiFiAdapters()
	if err != nil {
		problem(w, 503, err)
		return
	}
	var target *connectivity.WiFiAdapter
	for _, adapter := range detected {
		if adapter.Interface == strings.TrimSpace(iface) {
			copy := adapter
			target = &copy
			break
		}
	}
	if target == nil {
		problem(w, 400, fmt.Errorf("preferred Wi-Fi adapter was not detected"))
		return
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		if err == nil {
			err = fmt.Errorf("settings not initialized")
		}
		problem(w, 500, err)
		return
	}
	settings.WiFi.PrimaryInterface = target.Interface
	settings.WiFi.PrimaryMAC = strings.ToLower(target.MAC)
	// The enabled/disabled state of the other adapters lives in DietPi's
	// configuration, not in MuPiBox's settings (interface names are not stable).
	settings.WiFi.DisabledInterfaces = nil
	if err = a.Store.SaveBoxSettings(settings); err != nil {
		problem(w, 400, err)
		return
	}
	go func(name string, powerSave bool) {
		time.Sleep(750 * time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), 125*time.Second)
		defer cancel()
		if switchErr := a.Connectivity.SelectWiFiAdapter(ctx, name, powerSave); switchErr != nil {
			log.Printf("Wi-Fi adapter switch to %s failed: %v", name, switchErr)
		}
	}(target.Interface, settings.WiFi.PowerSave)
	jsonResponse(w, http.StatusAccepted, map[string]any{"primary_interface": target.Interface, "primary_mac": settings.WiFi.PrimaryMAC, "switch_scheduled": true})
}
func (a *API) Handler() http.Handler {
	if err := a.pluginTimers.initialize(a.Store); err != nil {
		log.Print("community timer storage unavailable")
	}
	mux := http.NewServeMux()
	a.registerRemoteRoutes(mux)
	a.registerNightPlaceRoutes(mux)
	a.registerNetworkStatusRoutes(mux)
	a.registerNetworkControlRoutes(mux)
	a.registerTelemetryRoutes(mux)
	a.registerRetroSkinRoutes(mux)
	a.registerMaintenanceRoutes(mux)
	a.registerAdminDashboardRoutes(mux)
	a.registerFirstRunRoutes(mux)
	a.registerAdminTerminalRoutes(mux)
	a.registerUpdateRoutes(mux)
	a.registerAboutRoutes(mux)
	a.registerAppPairingRoutes(mux)
	a.registerParentalControlRoutes(mux)
	a.registerAppIconRoutes(mux)
	a.registerAdminQRRoutes(mux)
	a.registerSystemRoutes(mux)
	a.registerRemoteDisplayRoutes(mux)
	a.registerScreenCastRoutes(mux)
	a.registerTTSRoutes(mux)
	a.registerAudioRoutes(mux)
	a.registerSystemSoundRoutes(mux)
	a.registerNotificationSoundRoutes(mux)
	a.registerTonstudioRoutes(mux)
	a.registerPluginAppsRoutes(mux)
	a.registerCommunityThemeRoutes(mux)
	a.registerGalleryRoutes(mux)
	a.registerLyricsRoutes(mux)
	a.registerDisplayRoutes(mux)
	a.registerDisplayPowerRoutes(mux)
	a.registerStandbyRoutes(mux)
	a.registerWLEDRoutes(mux)
	a.registerPowerButtonDiagnosticsRoute(mux)
	a.registerIdlePowerRoutes(mux)
	a.registerTimerRoutes(mux)
	a.registerAlarmRoutes(mux)
	a.registerAlarmControlRoutes(mux)
	a.registerLogRoutes(mux)
	a.registerDiagnosticRoutes(mux)
	a.registerSplashRoutes(mux)
	a.registerSpotifyRoutes(mux)
	a.registerNowPlayingRoutes(mux)
	a.registerTIDALRoutes(mux)
	a.registerResumeRoutes(mux)
	a.registerSpotifyAuthRoutes(mux)
	a.registerSpotifyLimitRoutes(mux)
	a.registerSpotifySourceRoutes(mux)
	a.registerSpotifyBulkRoutes(mux)
	a.registerSpotifyCtxAlbumRoutes(mux)
	a.registerSpotifyPreloadRoutes(mux)
	a.registerSpotifySmartSyncRoutes(mux)
	a.registerSpotifyContentRoutes(mux)
	a.registerAudibleRoutes(mux)
	a.registerRadioRoutes(mux)
	a.registerExternalMediaRoutes(mux)
	a.registerJellyfinLoginRoutes(mux)
	a.registerSendspinRoutes(mux)
	a.registerOutputTargetRoutes(mux)
	a.registerHeadphoneRoutes(mux)
	a.registerPodcastRoutes(mux)
	a.registerPodcastRuleRoutes(mux)
	a.registerDisplayExtrasRoutes(mux)
	a.registerOwnScreenRoutes(mux)
	a.registerOLEDRoutes(mux)
	a.registerBLEReaderRoutes(mux)
	a.registerOLEDPictureRoutes(mux)
	a.registerApplePodcastsRoutes(mux)
	a.registerPodcastOfflineRoutes(mux)
	a.registerARDSoundsRoutes(mux)
	a.registerLocalBrowseRoutes(mux)
	a.registerLocalLibraryManageRoutes(mux)
	a.registerCDImportRoutes(mux)
	a.registerAudiobookshelfCheck(mux)
	a.registerAudiobookshelfImport(mux)
	a.registerAudiobookshelf(mux)
	a.registerLocalUploadRoutes(mux)
	a.registerMediaLibrarySearchRoutes(mux)
	a.registerLibraryReleaseRoutes(mux)
	a.registerNASRoutes(mux)
	a.registerUSBMediaRoutes(mux)
	a.registerWireGuardValidationRoute(mux)
	a.registerCollectionRoutes(mux)
	a.registerFavoriteRoutes(mux)
	a.registerListeningStatusRoutes(mux)
	a.registerListeningAdminRoutes(mux)
	a.registerLibraryDownloadRoutes(mux)
	a.registerCoverSearchRoutes(mux)
	a.registerCoverChoiceRoutes(mux)
	a.registerProviderContentRoutes(mux)
	a.registerMuPiHATStatusRoutes(mux)
	a.registerBatteryHistoryRoutes(mux)
	a.registerPowerStateRoutes(mux)
	a.registerMuPiHATCoreRoutes(mux)
	a.registerOnOffShimRoutes(mux)
	a.registerRFIDRoutes(mux)
	a.registerPhoneRoutes(mux)
	a.registerGPIOHardwareRoutes(mux)
	a.registerGPIOInventoryRoutes(mux)
	a.registerInputRoutes(mux)
	a.registerFanPWMRoutes(mux)
	a.registerUISystemIndicatorsRoutes(mux)
	a.registerHeadlessStatusRoutes(mux)
	a.registerArtworkRoutes(mux)
	a.registerUserMediaArtworkRoutes(mux)
	a.registerUIScreenshotRoutes(mux)
	a.registerHomeAssistantRoutes(mux)
	a.registerHomeAssistantV1Routes(mux)
	a.registerSmartHomeMQTT(mux)
	a.registerSmartHomeTelegram(mux)
	a.registerAppSmartHomeRoutes(mux)
	a.registerAppScreenshotRoutes(mux)
	mux.HandleFunc("POST /api/ui/ready", func(w http.ResponseWriter, r *http.Request) {
		host, _, splitErr := net.SplitHostPort(r.RemoteAddr)
		if splitErr != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
			problem(w, http.StatusForbidden, fmt.Errorf("ui ready marker is local-only"))
			return
		}
		a.markUIReady()
		log.Printf("MUPIBOX_UI_READY")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		a.enforceParentalControl(r.Context())
		jsonResponse(w, 200, a.Player.Status())
	})
	mux.HandleFunc("GET /api/audio/output", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.currentAudioOutput(r.Context()))
	})
	mux.HandleFunc("GET /api/audio-analysis", func(w http.ResponseWriter, r *http.Request) {
		if a.AudioAnalysis == nil {
			jsonResponse(w, http.StatusOK, audioanalysis.Snapshot{Available: false, AgeMS: -1, Source: "pipewire-bus"})
			return
		}
		jsonResponse(w, http.StatusOK, a.AudioAnalysis.Snapshot())
	})
	mux.HandleFunc("GET /api/system", func(w http.ResponseWriter, r *http.Request) { jsonResponse(w, 200, a.currentSystemStatus()) })
	mux.HandleFunc("GET /api/connectivity/adapters", func(w http.ResponseWriter, r *http.Request) {
		adapters, primary, selected, err := a.networkAdapters()
		if err != nil {
			problem(w, 503, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"adapters": adapters, "primary_interface": primary, "selected_interface": selected})
	})
	mux.HandleFunc("PUT /api/connectivity/adapter", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("persistent connectivity settings unavailable"))
			return
		}
		var request struct {
			Interface           string `json:"interface,omitempty"`
			MAC                 string `json:"mac,omitempty"`
			PowerSave           *bool  `json:"power_save,omitempty"`
			DisableRTW88DeepLPS *bool  `json:"disable_rtw88_deep_lps,omitempty"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		request.Interface = strings.TrimSpace(request.Interface)
		request.MAC = strings.ToLower(strings.TrimSpace(request.MAC))
		adapters, _, _, err := a.networkAdapters()
		if err != nil {
			problem(w, 503, err)
			return
		}
		var target *connectivity.NetworkAdapter
		if request.MAC != "" {
			for _, adapter := range adapters {
				if strings.EqualFold(adapter.MAC, request.MAC) {
					copy := adapter
					target = &copy
					break
				}
			}
		} else {
			for _, adapter := range adapters {
				if adapter.Interface == request.Interface {
					copy := adapter
					target = &copy
					break
				}
			}
		}
		if target == nil {
			problem(w, 400, fmt.Errorf("network adapter was not detected"))
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = fmt.Errorf("settings not initialized")
			}
			problem(w, 500, err)
			return
		}
		settings.WiFi.PrimaryInterface = target.Interface
		settings.WiFi.PrimaryMAC = strings.ToLower(target.MAC)
		settings.WiFi.DisableOnboard = false
		settings.WiFi.DisabledInterfaces = nil
		if request.PowerSave != nil {
			settings.WiFi.PowerSave = *request.PowerSave
		}
		if request.DisableRTW88DeepLPS != nil {
			settings.WiFi.DisableRTW88DeepLPS = *request.DisableRTW88DeepLPS
		}
		stabilityChanged, stabilityErr := a.Connectivity.ApplyWiFiStability(r.Context(), settings.WiFi.DisableRTW88DeepLPS)
		if stabilityErr != nil {
			problem(w, 502, stabilityErr)
			return
		}
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, 400, err)
			return
		}
		go func(iface string, powerSave bool) {
			time.Sleep(750 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 125*time.Second)
			defer cancel()
			if switchErr := a.Connectivity.SelectNetworkAdapter(ctx, iface, powerSave); switchErr != nil {
				log.Printf("network adapter switch to %s failed: %v", iface, switchErr)
			}
		}(target.Interface, settings.WiFi.PowerSave)
		jsonResponse(w, http.StatusAccepted, map[string]any{
			"primary_interface": target.Interface, "primary_mac": settings.WiFi.PrimaryMAC,
			"power_save":             settings.WiFi.PowerSave,
			"disable_rtw88_deep_lps": settings.WiFi.DisableRTW88DeepLPS,
			"switch_scheduled":       true, "reboot_required": stabilityChanged,
		})
	})
	mux.HandleFunc("GET /api/connectivity/wifi/adapters", func(w http.ResponseWriter, r *http.Request) {
		adapters, primary, selected, err := a.wifiAdapters()
		if err != nil {
			problem(w, 503, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"adapters": adapters, "primary_interface": primary, "selected_interface": selected})
	})
	mux.HandleFunc("POST /api/connectivity/wifi/adapters/state", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
			return
		}
		var request struct {
			Interface string `json:"interface"`
			Enabled   bool   `json:"enabled"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		if !request.Enabled {
			problem(w, 400, fmt.Errorf("select another network adapter instead of disabling the active adapter"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 95*time.Second)
		err = a.Connectivity.SetWiFiAdapterState(ctx, request.Interface, true, settings.WiFi.PowerSave)
		cancel()
		if err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"interface": request.Interface, "enabled": true})
	})
	mux.HandleFunc("PUT /api/connectivity/wifi/preferences", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("persistent connectivity settings unavailable"))
			return
		}
		var preferences store.WiFiSettings
		if err := decode(w, r, &preferences); err != nil {
			problem(w, 400, err)
			return
		}
		detected, err := a.Connectivity.ListWiFiAdapters()
		if err != nil {
			problem(w, 503, err)
			return
		}
		var target *connectivity.WiFiAdapter
		for _, adapter := range detected {
			if adapter.Interface == preferences.PrimaryInterface {
				copy := adapter
				target = &copy
				break
			}
		}
		if target == nil {
			problem(w, 400, fmt.Errorf("preferred Wi-Fi adapter was not detected"))
			return
		}
		onboardFound := false
		for _, adapter := range detected {
			if adapter.Onboard {
				onboardFound = true
				break
			}
		}
		if preferences.DisableOnboard && (!onboardFound || len(detected) < 2 || target.Onboard) {
			problem(w, 400, fmt.Errorf("onboard Wi-Fi can only be disabled when a second adapter is selected"))
			return
		}
		// Never trade a working connection for an unproven one: the selected
		// external adapter must already be connected before onboard Wi-Fi may be
		// disabled (the box was locked out this way before).
		if preferences.DisableOnboard && !target.Connected {
			problem(w, 409, fmt.Errorf("connect the selected Wi-Fi adapter to a network first; onboard Wi-Fi is only disabled once another adapter is online"))
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = fmt.Errorf("settings not initialized")
			}
			problem(w, 500, err)
			return
		}
		onboardChanged := settings.WiFi.DisableOnboard != preferences.DisableOnboard
		settings.WiFi.PrimaryInterface = target.Interface
		settings.WiFi.PrimaryMAC = strings.ToLower(target.MAC)
		settings.WiFi.DisableOnboard = preferences.DisableOnboard
		settings.WiFi.DisabledInterfaces = nil
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, 400, err)
			return
		}
		if onboardChanged {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			if err = a.Connectivity.SetOnboardWiFiDisabled(ctx, preferences.DisableOnboard); err != nil {
				cancel()
				problem(w, 502, err)
				return
			}
			cancel()
		}
		go func(iface string, powerSave bool) {
			time.Sleep(750 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 125*time.Second)
			defer cancel()
			if err := a.Connectivity.SelectWiFiAdapter(ctx, iface, powerSave); err != nil {
				log.Printf("Wi-Fi adapter switch to %s failed: %v", iface, err)
			}
		}(target.Interface, settings.WiFi.PowerSave)
		// Onboard Wi-Fi is now enabled/disabled through DietPi (no config.txt
		// overlay), so no reboot is needed.
		jsonResponse(w, 202, map[string]any{"primary_interface": target.Interface, "primary_mac": settings.WiFi.PrimaryMAC, "switch_scheduled": true, "restart_required": false})
	})
	mux.HandleFunc("GET /api/connectivity/wifi/saved", func(w http.ResponseWriter, r *http.Request) {
		iface := strings.TrimSpace(r.URL.Query().Get("interface"))
		networks, err := a.savedWiFiNetworks(r.Context(), iface)
		if err != nil {
			problem(w, 503, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"networks": networks})
	})
	mux.HandleFunc("PUT /api/connectivity/wifi/saved/priority", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
			return
		}
		var request struct {
			SSID      string `json:"ssid"`
			Interface string `json:"interface"`
			Priority  *int   `json:"priority"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		if request.Priority == nil || *request.Priority < 0 || *request.Priority > 100 {
			problem(w, 400, fmt.Errorf("Wi-Fi priority must be between 0 and 100"))
			return
		}
		if err := a.Connectivity.SetSavedWiFiPriority(r.Context(), request.Interface, request.SSID, *request.Priority); err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"ssid": request.SSID, "priority": *request.Priority})
	})
	mux.HandleFunc("PUT /api/connectivity/wifi/saved/profile", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("persistent connectivity settings unavailable"))
			return
		}
		var request struct {
			SSID      string                    `json:"ssid"`
			Interface string                    `json:"interface,omitempty"`
			IPv4      store.WiFiNetworkSettings `json:"ipv4"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		settings, _, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if settings.WiFi.Profiles == nil {
			settings.WiFi.Profiles = map[string]store.WiFiNetworkSettings{}
		}
		settings.WiFi.Profiles[request.SSID] = request.IPv4
		settings = store.NormalizeBoxSettings(settings)
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, 400, err)
			return
		}
		if err = a.applyWiFiProfiles(r.Context(), settings, request.Interface); err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"ssid": request.SSID, "ipv4": settings.WiFi.Profiles[request.SSID]})
	})
	mux.HandleFunc("POST /api/connectivity/wifi/saved/assign-static", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("persistent connectivity settings unavailable"))
			return
		}
		var request struct {
			SSID      string `json:"ssid"`
			Interface string `json:"interface,omitempty"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		request.Interface = strings.TrimSpace(request.Interface)
		if request.SSID == "" {
			problem(w, 400, fmt.Errorf("SSID is required"))
			return
		}
		if request.Interface == "" || request.Interface == "auto" {
			_, _, selected, err := a.wifiAdapters()
			if err != nil {
				problem(w, 503, err)
				return
			}
			request.Interface = selected
		}
		networks, err := a.Connectivity.SavedWiFiNetworks(r.Context(), request.Interface)
		if err != nil {
			problem(w, 502, err)
			return
		}
		current := false
		for _, network := range networks {
			if network.SSID == request.SSID && network.Current {
				current = true
				break
			}
		}
		if !current {
			problem(w, 409, fmt.Errorf("DHCP values can only be adopted from the currently connected Wi-Fi network"))
			return
		}
		ipv4, err := a.Connectivity.CurrentIPv4Config(r.Context(), request.Interface)
		if err != nil {
			problem(w, 502, err)
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = fmt.Errorf("settings not initialized")
			}
			problem(w, 500, err)
			return
		}
		if settings.WiFi.Profiles == nil {
			settings.WiFi.Profiles = map[string]store.WiFiNetworkSettings{}
		}
		profile := store.WiFiNetworkSettings{
			Mode: "static", Address: ipv4.Address, Gateway: ipv4.Gateway,
			DNS: append([]string(nil), ipv4.DNS...),
		}
		settings.WiFi.Profiles[request.SSID] = profile
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, 400, err)
			return
		}
		if err = a.applyWiFiProfiles(r.Context(), settings, request.Interface); err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"ssid": request.SSID, "ipv4": profile})
	})
	mux.HandleFunc("DELETE /api/connectivity/wifi/saved", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("persistent connectivity settings unavailable"))
			return
		}
		var request struct {
			SSID      string `json:"ssid"`
			Interface string `json:"interface,omitempty"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		settings, _, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		request.Interface = strings.TrimSpace(request.Interface)
		adapters, primary, selected, listErr := a.wifiAdapters()
		if listErr != nil {
			problem(w, 503, listErr)
			return
		}
		if request.Interface == "" || request.Interface == "auto" || request.Interface == "all" {
			request.Interface = selected
			if request.Interface == "" {
				request.Interface = primary
			}
		}
		wasEnabled := true
		found := false
		for _, adapter := range adapters {
			if adapter.Interface == request.Interface {
				found = true
				wasEnabled = adapter.Enabled
				break
			}
		}
		if !found {
			problem(w, 400, fmt.Errorf("Wi-Fi adapter was not detected"))
			return
		}
		if !wasEnabled {
			ctx, cancel := context.WithTimeout(r.Context(), 95*time.Second)
			enableErr := a.Connectivity.SetWiFiAdapterState(ctx, request.Interface, true, settings.WiFi.PowerSave)
			cancel()
			if enableErr != nil {
				problem(w, 502, enableErr)
				return
			}
		}
		if err := a.Connectivity.ForgetWiFi(r.Context(), request.Interface, request.SSID); err != nil {
			problem(w, 502, err)
			return
		}
		delete(settings.WiFi.Profiles, request.SSID)
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, 500, err)
			return
		}
		if err = a.Connectivity.ApplyWiFiProfiles(r.Context(), wifiProfileConfigs(settings.WiFi.Profiles), settings.WiFi.PowerSave); err != nil {
			problem(w, 502, err)
			return
		}
		if !wasEnabled {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if disableErr := a.Connectivity.SetWiFiAdapterState(ctx, request.Interface, false, settings.WiFi.PowerSave); disableErr != nil {
				log.Printf("temporary Wi-Fi adapter %s could not be disabled after deleting %q: %v", request.Interface, request.SSID, disableErr)
			}
			cancel()
		}
		jsonResponse(w, 200, map[string]bool{"forgotten": true})
	})
	mux.HandleFunc("GET /api/connectivity/wifi/status", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
			return
		}
		iface := strings.TrimSpace(r.URL.Query().Get("interface"))
		status, err := a.Connectivity.WiFiConnectionStatus(r.Context(), iface)
		if err != nil {
			problem(w, 503, err)
			return
		}
		jsonResponse(w, 200, status)
	})
	mux.HandleFunc("GET /api/connectivity/wifi", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
			return
		}
		requested := strings.TrimSpace(r.URL.Query().Get("interface"))
		adapters, primary, selected, err := a.wifiAdapters()
		if err != nil {
			problem(w, 503, err)
			return
		}
		iface := requested
		if iface == "" || iface == "all" || iface == "auto" {
			iface = selected
			if iface == "" {
				iface = primary
			}
			if iface == "" && len(adapters) > 0 {
				iface = adapters[0].Interface
			}
		}
		var target *connectivity.WiFiAdapter
		for _, adapter := range adapters {
			if adapter.Interface == iface {
				copy := adapter
				target = &copy
				break
			}
		}
		if target == nil {
			problem(w, 409, fmt.Errorf("no Wi-Fi adapter was detected"))
			return
		}
		if !target.Enabled || !target.Usable {
			settings, settingsErr := a.currentSettings()
			if settingsErr != nil {
				problem(w, 500, settingsErr)
				return
			}
			enableCtx, cancel := context.WithTimeout(r.Context(), 95*time.Second)
			enableErr := a.Connectivity.SetWiFiAdapterState(enableCtx, iface, true, settings.WiFi.PowerSave)
			cancel()
			if enableErr != nil {
				problem(w, 502, fmt.Errorf("enable Wi-Fi adapter %s for scan: %w", iface, enableErr))
				return
			}
		}
		networks, err := a.Connectivity.ScanWiFiOn(r.Context(), iface)
		if err != nil {
			problem(w, 503, err)
			return
		}
		// Only advertise profiles actually present on the selected supplicant,
		// never the IP-settings fallback or stored credentials.
		savedCtx, savedCancel := context.WithTimeout(r.Context(), 2*time.Second)
		saved, _ := a.Connectivity.SavedWiFiNetworks(savedCtx, iface)
		savedCancel()
		savedSSIDs := make([]string, 0, len(saved))
		for _, profile := range saved {
			savedSSIDs = append(savedSSIDs, profile.SSID)
		}
		jsonResponse(w, 200, map[string]any{"interface": iface, "networks": networks, "saved_ssids": savedSSIDs})
	})
	mux.HandleFunc("POST /api/connectivity/wifi/connect", func(w http.ResponseWriter, r *http.Request) {
		if a.networkBusy(w, r) {
			return
		}
		if a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
			return
		}
		var request connectivity.WiFiConnectRequest
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		request.Interface = strings.TrimSpace(request.Interface)
		if request.Interface == "" || request.Interface == "auto" || request.Interface == "all" {
			_, _, selected, err := a.wifiAdapters()
			if err != nil {
				problem(w, 503, err)
				return
			}
			request.Interface = selected
		}
		adapter, err := a.wifiAdapter(request.Interface)
		if err != nil {
			problem(w, 409, err)
			return
		}
		if err := a.Connectivity.ConnectWiFi(r.Context(), request); err != nil {
			if errors.Is(err, connectivity.ErrWiFiWrongKey) {
				log.Print("Wi-Fi association failed: wrong key")
				jsonResponse(w, 502, map[string]string{"error": "Wi-Fi password rejected", "code": "wifi_wrong_key"})
				return
			}
			// Do not log raw tool output, SSIDs or credentials.
			log.Print("Wi-Fi association or profile configuration failed")
			problem(w, 502, err)
			return
		}
		if a.Store != nil {
			settings, _, loadErr := a.Store.LoadBoxSettings()
			if loadErr != nil {
				problem(w, 500, loadErr)
				return
			}
			if settings.WiFi.Profiles == nil {
				settings.WiFi.Profiles = map[string]store.WiFiNetworkSettings{}
			}
			if _, ok := settings.WiFi.Profiles[request.SSID]; !ok {
				settings.WiFi.Profiles[request.SSID] = store.WiFiNetworkSettings{Mode: "dhcp"}
				if saveErr := a.Store.SaveBoxSettings(settings); saveErr != nil {
					problem(w, 500, saveErr)
					return
				}
			}
			profileCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
			defer cancel()
			if applyErr := a.applyWiFiProfiles(profileCtx, settings, request.Interface); applyErr != nil {
				problem(w, 502, applyErr)
				return
			}
			// Choosing a network does not make an additional adapter the main one.
			if !request.SaveOnly && !adapter.Additional {
				go func(iface string, powerSave bool) {
					ctx, cancel := context.WithTimeout(context.Background(), 125*time.Second)
					defer cancel()
					if switchErr := a.Connectivity.SelectNetworkAdapter(ctx, iface, powerSave); switchErr != nil {
						log.Printf("post-connect adapter selection for %s failed: %v", iface, switchErr)
					}
				}(request.Interface, settings.WiFi.PowerSave)
			}
		}
		jsonResponse(w, 200, map[string]bool{"connected": !request.SaveOnly, "saved": true})
	})
	mux.HandleFunc("GET /api/connectivity/bluetooth", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if !settings.Bluetooth.Enabled {
			problem(w, 409, fmt.Errorf("Bluetooth is disabled"))
			return
		}
		var devices []connectivity.BluetoothDevice
		if r.URL.Query().Get("scan") == "1" {
			if err = a.Connectivity.EnsureBluetoothReady(r.Context()); err != nil {
				problem(w, 503, err)
				return
			}
			devices, err = a.Connectivity.ScanBluetooth(r.Context())
		} else {
			devices, err = a.Connectivity.KnownBluetooth(r.Context())
		}
		if err != nil {
			if r.URL.Query().Get("scan") == "1" {
				log.Printf("bluetooth discovery failed: %v", err)
			}
			problem(w, 503, err)
			return
		}
		if r.URL.Query().Get("scan") == "1" {
			log.Printf("bluetooth discovery completed: %d devices", len(devices))
		}
		for i := range devices {
			if name := strings.TrimSpace(settings.Bluetooth.DeviceNames[strings.ToUpper(devices[i].Address)]); name != "" {
				devices[i].Name = name
			}
		}
		jsonResponse(w, 200, map[string]any{"enabled": true, "devices": devices})
	})
	mux.HandleFunc("POST /api/connectivity/bluetooth/command", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if !settings.Bluetooth.Enabled {
			problem(w, 409, fmt.Errorf("Bluetooth is disabled"))
			return
		}
		var request struct {
			Action  string `json:"action"`
			Address string `json:"address"`
		}
		if err = decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		request.Action = strings.ToLower(strings.TrimSpace(request.Action))
		request.Address = strings.ToUpper(strings.TrimSpace(request.Address))
		selectedID := "bluetooth:" + request.Address

		// A manual disconnect/remove from Admin must be authoritative. If this
		// device is the selected output, switch the persisted route to local
		// first; otherwise the Bluetooth reconnect monitor would immediately
		// reconnect it and make a press on "Disconnect" look inverted.
		// The other headphone of a pair keeps playing if it is connected.
		partner := settings.Output.BluetoothPartner()
		ofPair := partner != "" && (strings.EqualFold(partner, request.Address) || strings.EqualFold(settings.Output.TargetID, selectedID))
		if (request.Action == "disconnect" || request.Action == "remove") &&
			(ofPair || strings.EqualFold(strings.TrimSpace(settings.Output.TargetID), selectedID)) {
			next := "local"
			if ofPair {
				other := partner
				if strings.EqualFold(partner, request.Address) {
					other = settings.Output.BluetoothPair[0]
				}
				if connected, checkErr := a.Connectivity.SelectedBluetoothAudioConnected(r.Context(), other); checkErr == nil && connected {
					next = "bluetooth:" + other
				}
			}
			if _, err = a.selectOutputTarget(r.Context(), next); err != nil {
				problem(w, 502, err)
				return
			}
			if request.Action == "disconnect" {
				jsonResponse(w, 200, map[string]bool{"ok": true})
				return
			}
		}
		if request.Action == "pair" || request.Action == "connect" {
			if err = a.Connectivity.EnsureBluetoothReady(r.Context()); err != nil {
				problem(w, 503, err)
				return
			}
		}
		if err = a.Connectivity.BluetoothCommand(r.Context(), request.Action, request.Address); err != nil {
			problem(w, 502, err)
			return
		}

		if ofPair && request.Action != "remove" {
			// It joins the other headphone; selecting it would end the pair.
			jsonResponse(w, 200, map[string]bool{"ok": true})
			return
		}
		if request.Action == "remove" {
			if err = a.forgetHeadphonePair(request.Address); err != nil {
				problem(w, 500, err)
				return
			}
		}

		// Explicitly pairing/connecting an audio sink from Admin means the user
		// intends to hear audio there. Wait briefly for BlueZ to publish the
		// Audio Sink UUID/Connected state, then make the same output selection
		// the child-facing "Play on …" picker would make. This also restarts the
		// central audio bus at the right moment instead of relying on a later
		// disconnect/reconnect race to make sound appear.
		if request.Action == "pair" || request.Action == "connect" {
			readyCtx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
			ready, readyErr := a.waitBluetoothAudioReady(readyCtx, request.Address)
			cancel()
			if readyErr != nil {
				problem(w, 502, readyErr)
				return
			}
			if ready {
				if _, err = a.selectOutputTarget(r.Context(), selectedID); err != nil {
					problem(w, 502, err)
					return
				}
			}
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/ui-state", func(w http.ResponseWriter, r *http.Request) {
		state := a.uiStateResponse()
		if _, remote := remoteAppScope(r.Context()); requestIsLoopback(r) && !remote {
			state.HAPairing = a.haV1CurrentDisplay()
			if touchRequestIsLocal(r) && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == "" {
				profile := a.touchProfileState()
				state.TouchProfiles = &profile
				if status := a.phoneStream().Status(); status.Connected || status.PairingSeconds > 0 {
					state.Phone = &status
				}
				state.RFIDAppPending = a.hasRFIDAppLaunch()
				state.CommunityTimerPending = !state.Standby && a.hasPluginTimerLaunch()
				state.RFIDPlayerGeneration = a.rfidPlayerRequest()
				state.Alarm = a.ringingAlarm()
				state.AlarmDue = a.alarmHoldsPower(time.Now())
				state.StatusBarRevision = a.statusBarRevisionAt(time.Now())
				state.Updating = a.updateOnDisplay()
			}
		}
		jsonResponse(w, 200, state)
		a.standby.uiPolls.Add(1)
		if requestIsLoopback(r) {
			a.uiLocalPolls.Add(1)
			a.uiLastPoll.Store(time.Now().UnixNano())
		}
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/rfid-launch", a.claimRFIDApp)
	mux.HandleFunc("POST /api/plugin-apps/touch/timer-launch", a.claimPluginTimer)
	mux.HandleFunc("POST /api/ui/activity", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, fmt.Errorf("UI activity marker is local-only"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]uint64{"activity_generation": a.noteUIActivity()})
	})
	mux.HandleFunc("GET /api/library", func(w http.ResponseWriter, r *http.Request) {
		lib := a.librarySnapshot()
		if lib == nil {
			problem(w, 503, fmt.Errorf("library unavailable"))
			return
		}
		// Admin's RFID assignment works from this inventory. Include the
		// metadata-derived virtual local folders as well as physical folders and
		// playlists, so every concrete Phase-28 playback target can be taught
		// from Admin while the child-facing QML remains free of RFID setup.
		folders := append([]library.Folder(nil), lib.Folders...)
		for _, folder := range lib.Metadata.Playable {
			folders = append(folders, folder)
		}
		sort.SliceStable(folders, func(i, j int) bool {
			if folders[i].Kind != folders[j].Kind {
				return folders[i].Kind < folders[j].Kind
			}
			return strings.ToLower(folders[i].Name) < strings.ToLower(folders[j].Name)
		})
		jsonResponse(w, 200, folders)
	})
	mux.HandleFunc("GET /api/home", a.serveHome)
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		boxID := ""
		if a.Store != nil {
			// Best-effort: a box id is groundwork for later discovery/
			// pairing, never something that should fail an otherwise
			// working /api/info response.
			if id, err := a.Store.GetOrCreateBoxID(); err == nil {
				boxID = id
			}
		}
		// "language" is the box's global content/TTS language (see
		// resolveLabel in labels.go) -- exposed unauthenticated on
		// /api/info alongside theme/tts/display, same as those, so the
		// native QML UI and the browser player can resolve multilingual
		// category/media labels the same way the backend (TTS
		// registration, RFID-binding display) already does, instead of
		// each guessing a language independently.
		now := time.Now()
		settings = a.profileAppearance(settings, now)
		effectiveDisplayBrightness, displayNightActive := store.EffectiveDisplayBrightnessAt(settings.Display, now)
		// The public info endpoint only needs to know if a birthday animation
		// is due today, not the private recurring birthday calendar.
		birthdayEffectDate := ""
		if settings.Display.EffectsMode == "auto" {
			enabled := false
			for _, season := range settings.Display.EffectsSeasons {
				if season == "birthday" {
					enabled = true
					break
				}
			}
			if enabled {
				for _, date := range settings.Display.EffectsBirthdays {
					if date == now.Format("01-02") {
						birthdayEffectDate = date
						break
					}
				}
			}
		}
		settings.Display.EffectsBirthdays = nil
		settings.Display.NightPlace = nil
		jsonResponse(w, 200, map[string]any{"effects_birthday_today": birthdayEffectDate, "version": a.Version, "simulation": a.Inputs.Simulate, "backend": a.Player.Status().Backend, "language": settings.Language, "tts": settings.TTS, "power": settings.Power, "display": settings.Display, "display_policy": map[string]any{"brightness": effectiveDisplayBrightness, "night_active": displayNightActive}, "illumination": settings.Illumination, "content_display": settings.ContentDisplay, "theme": settings.Theme, "custom_theme": settings.CustomTheme, "theme_night_overrides": settings.ThemeNightOverrides, "player": settings.Player, "bluetooth": settings.Bluetooth, "parental_control": a.parentalStatusAt(now), "games_startup_volume": settings.Audio.StartupVolume, "volume_step_percent": settings.Audio.VolumeStepPercent, "games": store.GamesServiceSettings{Enabled: false, AllowedGames: []string{}}, "system_sounds": map[string]any{"button_enabled": settings.Audio.ButtonSoundEnabled}, "mupihat": map[string]any{"enabled": settings.MuPiHAT.Enabled, "battery_icon_style": settings.MuPiHAT.BatteryIconStyle, "battery_image_percent": settings.MuPiHAT.BatteryImagePercent, "battery_shutdown_percent": settings.MuPiHAT.BatteryShutdownPercent}, "app_background_revision": a.appBackgroundRevision(), "extras": a.displayExtras(), "own_screens": a.ownScreens(), "settings_persistent": a.Store != nil, "box_id": boxID})
	})
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, map[string]string{"status": "ok", "version": a.Version})
	})
	mux.HandleFunc("GET /api/admin/auth", func(w http.ResponseWriter, r *http.Request) {
		_, protected, err := a.adminPasswordHash()
		if err != nil {
			problem(w, 500, err)
			return
		}
		setupRequired := a.RequireAdminPassword && !protected
		jsonResponse(w, 200, map[string]bool{
			"protected":     protected,
			"authenticated": (!protected && !setupRequired) || (protected && a.adminAuthenticated(r)),
			// setup_required: the Admin UI must ask for a first password
			// before anything else; password_required: it can be changed
			// but not removed.
			"setup_required":    setupRequired,
			"password_required": a.RequireAdminPassword,
		})
	})
	mux.HandleFunc("POST /api/admin/login", func(w http.ResponseWriter, r *http.Request) {
		if !a.loginAllowed(r) {
			problem(w, http.StatusTooManyRequests, fmt.Errorf("too many login attempts; try again later"))
			return
		}
		var request struct {
			Password string `json:"password"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		encoded, protected, err := a.adminPasswordHash()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if !protected {
			problem(w, 409, fmt.Errorf("admin password is not configured"))
			return
		}
		if !verifyAdminPassword(encoded, request.Password) {
			a.recordLogin(r, false)
			problem(w, 401, fmt.Errorf("invalid password"))
			return
		}
		a.recordLogin(r, true)
		if err = a.newAdminSession(w, r); err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"authenticated": true})
	})
	mux.HandleFunc("POST /api/admin/logout", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			_, _ = a.Connectivity.SetRemoteDisplay(ctx, false, 0)
			cancel()
		}
		if err := a.clearAdminSessions(w, r); err != nil {
			problem(w, http.StatusInternalServerError, fmt.Errorf("could not revoke admin sessions: %w", err))
			return
		}
		jsonResponse(w, 200, map[string]bool{"authenticated": false})
	})
	mux.HandleFunc("PUT /api/admin/password", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		var request struct {
			CurrentPassword string `json:"current_password"`
			NewPassword     string `json:"new_password"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		current, protected, err := a.adminPasswordHash()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if protected && !verifyAdminPassword(current, request.CurrentPassword) {
			problem(w, 403, fmt.Errorf("current password is invalid"))
			return
		}
		encoded, err := hashAdminPassword(request.NewPassword)
		if err != nil {
			problem(w, 400, err)
			return
		}
		if !protected && a.RequireAdminPassword {
			claimed, claimErr := a.Store.ClaimInitialAdminPassword(encoded)
			if claimErr != nil {
				problem(w, 500, claimErr)
				return
			}
			if !claimed {
				problem(w, http.StatusConflict, errors.New("Admin password was already set"))
				return
			}
		} else if err = a.Store.SaveAdminPasswordHash(encoded); err != nil {
			problem(w, 500, err)
			return
		}
		if err := a.clearAdminSessions(w, r); err != nil {
			problem(w, http.StatusInternalServerError, fmt.Errorf("could not revoke admin sessions: %w", err))
			return
		}
		if err = a.newAdminSession(w, r); err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"protected": true, "authenticated": true})
	})
	mux.HandleFunc("DELETE /api/admin/password", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		var request struct {
			CurrentPassword string `json:"current_password"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, 400, err)
			return
		}
		current, protected, err := a.adminPasswordHash()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if protected && !verifyAdminPassword(current, request.CurrentPassword) {
			problem(w, 403, fmt.Errorf("current password is invalid"))
			return
		}
		if a.RequireAdminPassword {
			// Removing it would reopen the first-run setup to every device
			// in the LAN; changing it stays possible.
			problem(w, http.StatusConflict, fmt.Errorf("the Admin password can be changed but not removed"))
			return
		}
		if settings, ok, loadErr := a.Store.LoadBoxSettings(); loadErr != nil {
			problem(w, 500, loadErr)
			return
		} else if ok && settings.ParentalControl.Enabled {
			problem(w, 409, fmt.Errorf("disable parental control before removing the Admin password"))
			return
		}
		if err = a.Store.SaveAdminPasswordHash(""); err != nil {
			problem(w, 500, err)
			return
		}
		if err := a.clearAdminSessions(w, r); err != nil {
			problem(w, http.StatusInternalServerError, fmt.Errorf("could not revoke admin sessions: %w", err))
			return
		}
		jsonResponse(w, 200, map[string]bool{"protected": false, "authenticated": true})
	})
	mux.HandleFunc("GET /api/admin/smart-home", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if !ok {
			problem(w, 404, fmt.Errorf("settings not initialized"))
			return
		}
		var status discovery.Status
		if a.Discovery != nil {
			status = a.Discovery.Status()
		} else {
			boxID, _ := a.Store.GetOrCreateBoxID()
			status = discovery.Status{Enabled: settings.SmartHome.HomeAssistantDiscovery == "enabled", Service: discovery.ServiceTypeFQDN, BoxID: boxID, Version: a.Version, APIVersion: discovery.APIVersion}
		}
		status.Enabled = settings.SmartHome.HomeAssistantDiscovery == "enabled"
		jsonResponse(w, 200, status)
	})
	mux.HandleFunc("GET /api/admin/settings", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		v, ok, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if !ok {
			problem(w, 404, fmt.Errorf("settings not initialized"))
			return
		}
		// A private developer release may have persisted an enabled native
		// TIDAL experiment. Do not expose that stale flag to the public
		// admin form; runtime access is still gated separately.
		if !tidalExperimentalBuildAllowed() {
			v.Providers.TIDAL = store.TIDALExperimentalSettings{}
		}
		jsonResponse(w, 200, v)
	})
	mux.HandleFunc("PUT /api/admin/settings/admin-language", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		var req struct {
			AdminLanguage string `json:"admin_language"`
		}
		if err := decode(w, r, &req); err != nil {
			problem(w, 400, err)
			return
		}
		req.AdminLanguage = strings.ToLower(strings.TrimSpace(req.AdminLanguage))
		if !store.ValidAdminLanguages[req.AdminLanguage] {
			problem(w, 400, fmt.Errorf("admin_language must be one of en, de, fr, es, it, nl or sv"))
			return
		}
		updated, err := a.Store.UpdateAdminLanguage(req.AdminLanguage)
		if err != nil {
			problem(w, 500, err)
			return
		}
		if !updated {
			problem(w, 404, fmt.Errorf("settings not initialized"))
			return
		}
		jsonResponse(w, 200, map[string]string{"admin_language": req.AdminLanguage})
	})
	mux.HandleFunc("PUT /api/admin/settings", func(w http.ResponseWriter, r *http.Request) {
		a.cppPolicyMu.Lock()
		defer a.cppPolicyMu.Unlock()
		tidalRuntimeSettingsMu.Lock()
		defer tidalRuntimeSettingsMu.Unlock()
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		var v store.BoxSettings
		if err := decode(w, r, &v); err != nil {
			problem(w, 400, err)
			return
		}
		v = store.NormalizeBoxSettings(v)
		current, _, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		keepHeadphonePair(current, &v)
		if !tidalExperimentalBuildAllowed() {
			// A fresh activation remains forbidden. A legacy enabled flag
			// carried by the full settings form must not block other saves.
			// Clear both flags so a future developer build requires consent
			// again. Credentials and content are not modified.
			if v.Providers.TIDAL.Enabled && !current.Providers.TIDAL.Enabled {
				problem(w, http.StatusForbidden, errors.New("TIDAL experiment requires a local developer build and explicit runtime opt-in"))
				return
			}
			v.Providers.TIDAL = store.TIDALExperimentalSettings{}
		}
		if v.Services.Sendspin.Engine == "cpp" && v.Services.Sendspin.Enabled {
			if !cppLabAvailable() {
				problem(w, http.StatusForbidden, errors.New("C++ Sendspin is not installed in this release"))
				return
			}
			if current.Services.Sendspin.Engine != "cpp" || !current.Services.Sendspin.Enabled {
				_, protected, err := a.adminPasswordHash()
				if err != nil || !protected {
					problem(w, http.StatusForbidden, errors.New("Set an Admin password before enabling C++ Sendspin"))
					return
				}
			}
		}
		if v.ParentalControl.Enabled && !current.ParentalControl.Enabled {
			_, protected, passwordErr := a.adminPasswordHash()
			if passwordErr != nil {
				problem(w, 500, passwordErr)
				return
			}
			if !protected {
				problem(w, 400, fmt.Errorf("set an Admin password before enabling parental control"))
				return
			}
		}
		if v.Providers.TIDAL.Enabled && !current.Providers.TIDAL.Enabled {
			_, protected, passwordErr := a.adminPasswordHash()
			if passwordErr != nil {
				problem(w, 500, passwordErr)
				return
			}
			if !protected {
				problem(w, 400, fmt.Errorf("set an Admin password before enabling experimental TIDAL"))
				return
			}
		}
		if v.RemoteAccess.Enabled && !current.RemoteAccess.Enabled {
			_, protected, passwordErr := a.adminPasswordHash()
			if passwordErr != nil {
				problem(w, 500, passwordErr)
				return
			}
			if !protected {
				problem(w, 400, fmt.Errorf("set an Admin password before enabling remote access"))
				return
			}
		}
		// Samba and Wi-Fi are applied through dedicated endpoints so a generic
		// settings save can never accidentally change privileged network state.
		v.Samba = current.Samba
		v.WiFi = current.WiFi
		// The update source is changed only through the update channel
		// endpoint, which asks for an explicit confirmation of sources other
		// than releases.mupibox.de (audit FINDING-012).
		v.Update = current.Update
		// The Waveshare 4.3" touch driver runs as root in the system agent and
		// is switched only through PUT /api/admin/display/touch-driver.
		v.Display.Waveshare43TouchDriver = current.Display.Waveshare43TouchDriver
		// The Qt scene rotation is set only through PUT
		// /api/admin/display/ui-rotation. The admin settings page rebuilds the
		// display object from its form fields without these keys, so taking
		// them from the payload reset a chosen rotation on every save.
		v.Display.NativeUIRotation = current.Display.NativeUIRotation
		v.Display.NativeUIRotationConfigured = current.Display.NativeUIRotationConfigured
		v.Display.NativeUIRotationPolicyVersion = current.Display.NativeUIRotationPolicyVersion
		// Community theme IDs are never trusted from the settings payload.
		// Reject absent or broken installed themes before persisting the choice.
		if strings.Contains(v.Theme, ".") {
			if _, themeErr := themePackManager().Lookup(v.Theme); themeErr != nil {
				problem(w, 400, fmt.Errorf("selected community theme is unavailable"))
				return
			}
		}
		for _, rule := range v.ThemeNightOverrides {
			for _, target := range []string{rule.DayTheme, rule.NightTheme} {
				if target == "" || themepacks.IsBuiltin(target) {
					continue
				}
				if strings.Contains(target, ".") {
					if _, err := themePackManager().Lookup(target); err != nil {
						problem(w, 400, fmt.Errorf("scheduled community theme is unavailable"))
						return
					}
				} else {
					problem(w, 400, fmt.Errorf("unknown scheduled theme"))
					return
				}
			}
		}
		// Validate the complete effective settings before any privileged
		// hardware action. A bad battery profile or GPIO value must never
		// partially change boot configuration and only fail afterwards.
		if err = store.ValidateBoxSettings(v); err != nil {
			problem(w, 400, err)
			return
		}
		if err = a.checkInputPins(current, v); err != nil {
			problem(w, 400, err)
			return
		}
		// A conflict that was there before must not block other settings.
		if err = a.checkHeadphoneContact(v); err != nil &&
			(v.Buttons.HeadphoneDetect != current.Buttons.HeadphoneDetect || a.checkHeadphoneContact(current) == nil) {
			problem(w, 400, err)
			return
		}
		if v.Display.AppBackgroundSource == "library" {
			if _, ok := a.splashDesignerTemplatePath(v.Display.AppBackgroundID); !ok {
				problem(w, 400, fmt.Errorf("selected application background is unavailable"))
				return
			}
		}
		if v.Display.AppBackgroundSource == "custom" {
			if _, statErr := os.Stat(a.appBackgroundCustomPath()); statErr != nil {
				problem(w, 400, fmt.Errorf("custom application background is unavailable"))
				return
			}
		}
		cppRouteChanged := current.Output.TargetID != v.Output.TargetID || current.Output.HeadphonesSink != v.Output.HeadphonesSink || current.Audio.Device != v.Audio.Device
		cppLimitChanged := store.EffectiveOutputMaxVolume(current) != store.EffectiveOutputMaxVolume(v)
		// The first public C++ test is intentionally local-primary only.
		// Require a separate switch to Go before changing the audio route.
		if cppLabSettingsSelected(current) && (cppRouteChanged ||
			current.MuPiHAT.AudioEnabled != v.MuPiHAT.AudioEnabled ||
			current.Output.HeadphonesEnabled != v.Output.HeadphonesEnabled ||
			current.Bluetooth.Enabled != v.Bluetooth.Enabled) {
			problem(w, http.StatusConflict, errors.New("Switch Sendspin to Go before changing audio hardware or output"))
			return
		}

		if cppRouteChanged || cppLimitChanged {
			if err := a.prepareCppPolicy(r.Context(), current, v, cppRouteChanged); err != nil {
				problem(w, 502, err)
				return
			}
		}
		if current.Bluetooth.Enabled != v.Bluetooth.Enabled {
			if a.Connectivity == nil {
				problem(w, 503, fmt.Errorf("connectivity manager unavailable"))
				return
			}
			if err = a.Connectivity.SetBluetoothEnabled(r.Context(), v.Bluetooth.Enabled); err != nil {
				problem(w, 502, err)
				return
			}
		}
		// Retire the MuPiHAT overlay before adopting the SHIM or a plain GPIO button.
		mupihatRebootRequired := false
		if current.MuPiHAT.Enabled && !v.MuPiHAT.Enabled {
			if a.Connectivity == nil {
				problem(w, 503, fmt.Errorf("system agent unavailable"))
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			mupihatRebootRequired, _, _, err = a.Connectivity.SetMuPiHATCore(ctx, false)
			cancel()
			if err != nil {
				problem(w, 502, err)
				return
			}
		}
		// The OnOff SHIM goes first: switching from it to a MuPiHAT in one
		// save removes its block before the MuPiHAT core is written.
		onOffShimRebootRequired := false
		if current.OnOffShim.Enabled != v.OnOffShim.Enabled {
			if a.Connectivity == nil {
				problem(w, 503, fmt.Errorf("system agent unavailable"))
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			shimChanged, _, _, shimErr := a.Connectivity.SetOnOffShim(ctx, v.OnOffShim.Enabled)
			cancel()
			if shimErr != nil {
				problem(w, 502, shimErr)
				return
			}
			onOffShimRebootRequired = shimChanged
		}
		if current.MuPiHAT.Enabled != v.MuPiHAT.Enabled {
			if a.Connectivity == nil {
				problem(w, 503, fmt.Errorf("system agent unavailable"))
				return
			}
			var ctx context.Context
			var cancel context.CancelFunc
			if v.MuPiHAT.Enabled {
				ctx, cancel = context.WithTimeout(r.Context(), 20*time.Second)
				coreChanged, _, _, coreErr := a.Connectivity.SetMuPiHATCore(ctx, true)
				cancel()
				if coreErr != nil {
					problem(w, 502, coreErr)
					return
				}
				mupihatRebootRequired = mupihatRebootRequired || coreChanged
			}
			if v.MuPiHAT.Enabled {
				// Enabling MuPiHAT switches the audio output to its built-in
				// MAX98357A as long as only the Pi's onboard audio (or nothing)
				// is in use -- a fresh DietPi selects onboard audio, so "none"
				// alone almost never matched. An external card chosen on
				// purpose (USB, HiFiBerry, ...) is never replaced.
				ctx, cancel = context.WithTimeout(r.Context(), 12*time.Second)
				dietPiAudio, statusErr := a.Connectivity.DietPiSoundCards(ctx)
				cancel()
				if statusErr == nil && !adafruitStereoOverlayConfigured() && muPiHATShouldClaimAudio(dietPiAudio.Current, v.Audio.Device) {
					ctx, cancel = context.WithTimeout(r.Context(), 12*time.Second)
					audioChanged, asoundChanged, audioErr := a.Connectivity.SetMuPiHATAudio(ctx, true)
					cancel()
					if audioErr != nil {
						problem(w, 502, audioErr)
						return
					}
					mupihatRebootRequired = mupihatRebootRequired || audioChanged
					v.MuPiHAT.AudioEnabled = true
					v.Audio.Device = "alsa/dmix:CARD=MAX98357A,DEV=0"
					if asoundChanged {
						restartCtx, restartCancel := context.WithTimeout(context.Background(), 8*time.Second)
						if restartErr := a.Connectivity.RestartSpotifyService(restartCtx); restartErr != nil {
							log.Printf("spotify service restart after automatic MuPiHAT audio setup failed, continuing: %v", restartErr)
						}
						restartCancel()
					}
				}
			} else {
				ctx, cancel = context.WithTimeout(r.Context(), 12*time.Second)
				audioChanged, _, audioErr := a.Connectivity.SetMuPiHATAudio(ctx, false)
				cancel()
				if audioErr != nil {
					problem(w, 502, audioErr)
					return
				}
				mupihatRebootRequired = mupihatRebootRequired || audioChanged
				v.MuPiHAT.AudioEnabled = false
				if current.MuPiHAT.AudioEnabled {
					v.Audio.Device = ""
				}
			}
			a.mupihatCacheMu.Lock()
			a.mupihatCacheAt = time.Time{}
			a.mupihatCacheMu.Unlock()
		}
		if current.System != v.System {
			if a.Connectivity == nil {
				problem(w, 503, fmt.Errorf("system agent unavailable"))
				return
			}
			tuning := connectivity.SystemTuning{}
			if v.System.SwapPolicy != "keep" && v.System.SwapPolicy != current.System.SwapPolicy {
				enabled := v.System.SwapPolicy == "enabled"
				tuning.SwapEnabled = &enabled
			}
			if v.System.WaitOnlinePolicy != "keep" && v.System.WaitOnlinePolicy != current.System.WaitOnlinePolicy {
				enabled := v.System.WaitOnlinePolicy == "enabled"
				tuning.WaitOnlineEnabled = &enabled
			}
			if v.System.PerformanceMode != current.System.PerformanceMode {
				tuning.PerformanceMode = v.System.PerformanceMode
			}
			if v.System.InitialTurboSeconds != current.System.InitialTurboSeconds {
				seconds := v.System.InitialTurboSeconds
				tuning.InitialTurboSeconds = &seconds
			}
			if v.System.SDOverclockMHz != current.System.SDOverclockMHz {
				mhz := v.System.SDOverclockMHz
				tuning.SDOverclockMHz = &mhz
			}
			ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
			err = a.Connectivity.ApplySystemTuning(ctx, tuning)
			cancel()
			if err != nil {
				problem(w, 502, err)
				return
			}
		}
		if current.Providers.TIDAL.Enabled && !v.Providers.TIDAL.Enabled {
			if err := a.revokePrivateTIDALRuntime(r.Context()); err != nil {
				problem(w, http.StatusConflict, err)
				return
			}
		}
		// Stop the old C++ receiver before committing a switch to Go or
		// disabling Sendspin. A failed stop must not leave the old receiver
		// running under a different saved output policy.
		if cppLabSettingsSelected(current) && !cppLabSettingsSelected(v) {
			if a.Connectivity == nil {
				problem(w, http.StatusServiceUnavailable, errors.New("Sendspin system agent unavailable"))
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
			stopErr := a.Connectivity.SetSendspinService(ctx, false)
			cancel()
			if stopErr != nil {
				problem(w, http.StatusBadGateway, stopErr)
				return
			}
		}
		save := a.Store.SaveBoxSettings
		if r.URL.Query().Get("spotify_terms") == "true" {
			save = a.Store.SaveBoxSettingsWithSpotifyTerms
		}
		if err = save(v); err != nil {
			problem(w, 400, err)
			return
		}
		go a.releaseHeadphones(current.Output)
		a.applyTrackOrder(v.Player.TrackOrder)
		a.statusBarChanged() // community apps may have been switched on or off
		if a.SpotifyWebAPI != nil && current.Providers.Spotify.Country != v.Providers.Spotify.Country {
			a.SpotifyWebAPI.SetMarket(v.Providers.Spotify.Country)
		}
		a.TTS = TTSConfig{Enabled: v.TTS.Enabled, Language: v.TTS.Language, Provider: v.TTS.Provider}
		a.Power = PowerConfig{IdleShutdownMinutes: v.Power.IdleShutdownMinutes}
		saved, _, _ := a.Store.LoadBoxSettings()
		if err := a.syncBootSplash(saved); err != nil {
			log.Printf("boot splash sync failed: %v", err)
		}
		if splashRandom(saved) && !splashRandom(current) {
			// Just switched on: the very next start already shows another one.
			if err := a.rotateBootSplash(); err != nil {
				log.Printf("boot splash rotation failed: %v", err)
			}
		}
		hardwareWarnings := []string{}
		spotifyEnabled := saved.Providers.SpotifyAllowed()
		if current.Providers.SpotifyAllowed() != spotifyEnabled {
			a.syncSpotifyRuntime(spotifyEnabled)
		}
		if a.Connectivity != nil && (current.Providers.SpotifyAllowed() != spotifyEnabled || a.spotifyServiceSyncPending) {
			if err := a.syncSpotifyServices(spotifyEnabled); err != nil {
				hardwareWarnings = append(hardwareWarnings, "Spotify: "+err.Error())
			}
		}
		// On a route change retain the zero cap until a verified retarget.
		// Ordinary limit changes may raise the policy only after persistence.
		if cppLimitChanged && !cppRouteChanged && cppLabSettingsSelected(current) && cppLabSettingsSelected(saved) {
			if err := a.finishCppPolicy(r.Context(), saved); err != nil {
				hardwareWarnings = append(hardwareWarnings, "C++ volume ceiling: "+err.Error())
			}
		}

		// Max volume is a safety limit: enforce it immediately on the active
		// player and all input paths, not just at the next backend restart.
		// Startup volume remains the level for the next backend launch.
		maxVolumeRequiresRestart := false
		if a.Player != nil && a.Player.Status().MaxVolume != store.EffectiveOutputMaxVolume(saved) {
			if volumeErr := a.Player.SetMaxVolume(store.EffectiveOutputMaxVolume(saved)); volumeErr != nil {
				maxVolumeRequiresRestart = true
				message := fmt.Sprintf("audio.max_volume: could not apply live (%v); backend restart required", volumeErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			} else {
				log.Printf("audio policy: applied max=%d immediately, current volume=%d", store.EffectiveOutputMaxVolume(saved), a.Player.Status().Volume)
				a.pushBoxVolumeToSpotify("admin max volume changed")
			}
		}
		if a.Player != nil && saved.Audio.Loudness != current.Audio.Loudness {
			if err := a.Player.SetLoudness(saved.Audio.Loudness); err != nil {
				hardwareWarnings = append(hardwareWarnings, "audio.loudness: "+err.Error())
			}
		}
		if saved.Power.StandbyEnabled != current.Power.StandbyEnabled {
			if !saved.Power.StandbyEnabled {
				_ = a.ExitStandby("standby mode switched off")
			}
			// Do not acknowledge a working power key before the host has
			// actually applied the logind handover. A failed async request
			// used to be invisible to the Admin UI.
			var powerKeyErr error
			if a.Connectivity == nil {
				powerKeyErr = errors.New("system agent unavailable")
			} else {
				ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
				_, powerKeyErr = a.Connectivity.SetPowerKeyMode(ctx, saved.Power.StandbyEnabled)
				cancel()
			}
			if powerKeyErr != nil {
				message := fmt.Sprintf("power button standby: %v", powerKeyErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
		}
		if on := func(s store.BoxSettings) bool { return s.Services.CommunityApps != nil && s.Services.CommunityApps.Enabled }; on(current) != on(saved) {
			a.integrationsChanged()
		}
		if current.Services.Sendspin != saved.Services.Sendspin || (saved.Services.Sendspin.Enabled && current.Audio.Device != saved.Audio.Device) ||
			(saved.Services.Sendspin.Enabled && saved.Services.Sendspin.Engine == "cpp" &&
				(current.Providers.MusicAssistant.ServerURL != saved.Providers.MusicAssistant.ServerURL ||
					current.Providers.MusicAssistant.Enabled != saved.Providers.MusicAssistant.Enabled)) {
			if a.Connectivity == nil {
				message := "Sendspin service: system agent unavailable"
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			} else {
				ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
				serviceErr := a.Connectivity.SetSendspinService(ctx, saved.Services.Sendspin.Enabled)
				cancel()
				if serviceErr != nil {
					message := fmt.Sprintf("Sendspin service: %v", serviceErr)
					hardwareWarnings = append(hardwareWarnings, message)
					log.Printf("%s", message)
				}
			}
		}
		if current.Buttons.HeadphoneDetect != saved.Buttons.HeadphoneDetect {
			a.StopHeadphoneDetector()
		}
		if current.Buttons != saved.Buttons {
			if hwErr := a.StartButtonManager(saved.Buttons); hwErr != nil {
				message := fmt.Sprintf("hardware buttons: %v", hwErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
			if hwErr := a.StartLEDManager(saved.Buttons); hwErr != nil {
				message := fmt.Sprintf("button LEDs: %v", hwErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
		}
		if current.Buttons != saved.Buttons || current.Illumination != saved.Illumination || current.Display.NightEnabled != saved.Display.NightEnabled || current.Display.NightBrightness != saved.Display.NightBrightness || !reflect.DeepEqual(current.Display.NightWindows, saved.Display.NightWindows) {
			brightness := store.EffectiveIlluminationBrightnessAt(saved.Display, saved.Illumination, false, time.Now())
			if _, hwErr := a.SetLEDBrightness(brightness); hwErr != nil {
				message := fmt.Sprintf("button LED brightness: %v", hwErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
		}
		if current.Rotary != saved.Rotary {
			if hwErr := a.StartRotaryManager(saved.Rotary); hwErr != nil {
				message := fmt.Sprintf("volume rotary: %v", hwErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
		}
		if current.Fan != saved.Fan {
			if hwErr := a.StartFanManager(saved.Fan); hwErr != nil {
				message := fmt.Sprintf("fan control: %v", hwErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
		}
		if current.Buttons.HeadphoneDetect != saved.Buttons.HeadphoneDetect {
			if hwErr := a.StartHeadphoneDetector(saved); hwErr != nil {
				hardwareWarnings = append(hardwareWarnings, "headphone detector: "+hwErr.Error())
				log.Printf("headphone detector: %v", hwErr)
			}
		}
		if current.SmartHome != saved.SmartHome && a.Discovery != nil {
			if discoveryErr := a.Discovery.SetEnabled(saved.SmartHome.HomeAssistantDiscovery == "enabled"); discoveryErr != nil {
				message := fmt.Sprintf("home assistant discovery: %v", discoveryErr)
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
		}
		if saved.MuPiHAT.Enabled && (current.MuPiHAT.CurrentLimitMA != saved.MuPiHAT.CurrentLimitMA ||
			current.MuPiHAT.SelectedBattery != saved.MuPiHAT.SelectedBattery ||
			current.MuPiHAT.Enabled != saved.MuPiHAT.Enabled) {
			// Apply a changed input current limit right away instead of waiting for
			// the next status poll, and tell the admin when the charger refuses it.
			a.invalidateMuPiHATCache()
			applyCtx, applyCancel := context.WithTimeout(r.Context(), 8*time.Second)
			if status := a.MuPiHATStatus(applyCtx); status.InputCurrentLimitError != "" {
				message := "MuPiHAT input current limit: " + status.InputCurrentLimitError
				hardwareWarnings = append(hardwareWarnings, message)
				log.Printf("%s", message)
			}
			applyCancel()
		}
		powerButtonRebootRequired := false
		if current.PowerButton.Enabled != v.PowerButton.Enabled || (v.PowerButton.Enabled && current.PowerButton.Pin != v.PowerButton.Pin) {
			if a.Connectivity == nil {
				problem(w, 503, fmt.Errorf("system agent unavailable"))
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			powerButtonRebootRequired, _, _, err = a.Connectivity.SetPowerButton(ctx, v.PowerButton.Enabled, v.PowerButton.Pin)
			cancel()
			if err != nil {
				problem(w, 502, err)
				return
			}
		}
		restartRequired := []string{}
		if maxVolumeRequiresRestart || (a.Player == nil && store.EffectiveOutputMaxVolume(saved) != store.EffectiveOutputMaxVolume(current)) {
			restartRequired = append(restartRequired, "audio.max_volume")
		}
		if saved.Audio.StartupVolume != current.Audio.StartupVolume {
			restartRequired = append(restartRequired, "audio.startup_volume")
		}
		if saved.Audio.Device != current.Audio.Device {
			restartRequired = append(restartRequired, "audio.device")
		}
		if mupihatRebootRequired {
			restartRequired = append(restartRequired, "mupihat.enabled")
		}
		if powerButtonRebootRequired {
			restartRequired = append(restartRequired, "power_button")
		}
		if onOffShimRebootRequired {
			restartRequired = append(restartRequired, "onoff_shim.enabled")
		}
		if current.System.InitialTurboSeconds != v.System.InitialTurboSeconds {
			restartRequired = append(restartRequired, "system.initial_turbo_seconds")
		}
		if current.System.SDOverclockMHz != v.System.SDOverclockMHz {
			restartRequired = append(restartRequired, "system.sd_overclock_mhz")
		}
		if current.Providers.Spotify.PlaybackBackend != v.Providers.Spotify.PlaybackBackend {
			restartRequired = append(restartRequired, "providers.spotify.playback_backend")
		}
		jsonResponse(w, 200, map[string]any{"settings": saved, "restart_required": restartRequired, "runtime_warnings": hardwareWarnings})
	})
	mux.HandleFunc("GET /api/admin/navigation", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		v, err := a.Store.LoadNavigation()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, v)
	})
	mux.HandleFunc("GET /api/admin/local-directories", func(w http.ResponseWriter, r *http.Request) {
		directories, err := a.localDirectories()
		if err != nil {
			problem(w, 500, err)
			return
		}
		lib := a.librarySnapshot()
		jsonResponse(w, 200, map[string]any{"root": lib.Root, "directories": directories})
	})
	mux.HandleFunc("POST /api/admin/library/rescan", func(w http.ResponseWriter, r *http.Request) {
		if err := a.rescanLibrary(); err != nil {
			problem(w, 500, err)
			return
		}
		directories, err := a.localDirectories()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"directories": directories, "folders": len(a.librarySnapshot().Folders)})
	})
	mux.HandleFunc("POST /api/admin/ui/restart", func(w http.ResponseWriter, r *http.Request) {
		generation := a.uiRestartGeneration.Add(1)
		// A hanging UI never reads the number above.
		if a.uiSilent(time.Now()) && !a.inStandby() {
			go a.restartHangingUI(context.Background())
		}
		jsonResponse(w, 202, map[string]uint64{"restart_generation": generation})
	})
	mux.HandleFunc("PUT /api/admin/navigation", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, 503, fmt.Errorf("persistent store unavailable"))
			return
		}
		var v store.Navigation
		if err := decode(w, r, &v); err != nil {
			problem(w, 400, err)
			return
		}
		if err := validateARDSoundsNavigation(v); err != nil {
			problem(w, 400, err)
			return
		}
		if err := a.rescanLibrary(); err != nil {
			problem(w, 500, err)
			return
		}
		previous, previousErr := a.Store.LoadNavigation()
		if err := a.Store.SaveNavigation(v); err != nil {
			problem(w, 400, err)
			return
		}
		if previousErr == nil {
			a.forgetRemovedCategoryPictures(previous, v)
		}
		a.refreshConfiguredPodcastCaches()
		a.runAutomaticTTSPreRendering(func(ctx context.Context) {
			// A handful of categories/rows at most. When automatic pre-rendering
			// is disabled these stay lazy and are synthesized on first speech.
			a.registerNavigationSpeech(ctx)
		})
		jsonResponse(w, 200, v)
	})
	mux.HandleFunc("GET /api/cover/{id}", func(w http.ResponseWriter, r *http.Request) {
		lib := a.librarySnapshot()
		if lib == nil {
			http.NotFound(w, r)
			return
		}
		f, ok := lib.Folder(r.PathValue("id"))
		if ok && f.CoverPath == "" && f.EmbeddedCoverPath != "" {
			a.serveEmbeddedFolderCover(w, r, lib, f)
			return
		}
		if !ok || f.CoverPath == "" {
			http.NotFound(w, r)
			return
		}
		if err := lib.Validate(f.CoverPath); err != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, f.CoverPath)
	})
	// The companion app uses the provider-neutral transport API for
	// Spotify Connect and local playback alike. Unlike /api/command,
	// it never starts an unintended local player when Spotify is active.
	mux.HandleFunc("POST /api/transport", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Action TransportCommand `json:"action"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		switch request.Action {
		case CommandPlayPause, CommandNext, CommandPrevious:
		default:
			problem(w, http.StatusBadRequest, fmt.Errorf("unsupported transport action %q", request.Action))
			return
		}
		if err := a.ExecuteTransport(r.Context(), request.Action); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusOK, a.nowPlaying())
	})
	mux.HandleFunc("POST /api/command", func(w http.ResponseWriter, r *http.Request) {
		var cmd core.Command
		if err := decode(w, r, &cmd); err != nil {
			problem(w, 400, err)
			return
		}
		// Direct player UI launches may restore an unfinished folder, while
		// simulated hardware inputs retain their independent restart policy.
		cmd.ResumeFolder = cmd.Action == "folder"
		a.execute(w, cmd)
	})
	mux.HandleFunc("POST /api/input", func(w http.ResponseWriter, r *http.Request) {
		if !a.Inputs.Simulate {
			http.NotFound(w, r)
			return
		}
		var in Input
		if err := decode(w, r, &in); err != nil {
			problem(w, 400, err)
			return
		}
		cmd, err := a.ResolveInput(in)
		if err != nil {
			problem(w, 400, err)
			return
		}
		a.execute(w, cmd)
	})
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	// Safari/iOS blocks mixed active content when the public HTTPS companion
	// app tries to call this box over local HTTP. Serve the same app locally
	// as a same-origin fallback under /app/ so pairing/control can stay fully
	// local without weakening TLS or proxying commands through the cloud.
	mux.HandleFunc("GET /app", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/app/", http.StatusTemporaryRedirect)
	})
	mux.Handle("GET /app/", http.StripPrefix("/app/", webapp.Handler()))
	// webui.Handler()'s static admin.js/index.html/app.js are served
	// straight from the embedded FS, whose files carry a zero ModTime --
	// http.FileServer therefore emits no Last-Modified/ETag either, so
	// without an explicit header a browser is left to its own heuristics.
	// That can and did serve a stale admin bundle across deploys (looking
	// like features such as the sort-mode dropdown or RFID assignment
	// "disappeared", when the server was actually already serving the
	// current version -- see the Phase 10 acceptance follow-up). Scoped to
	// webui.Handler() only, NOT applied blanket to every response: unlike
	// these un-versioned filenames, GET /api/artwork/{file} (registered
	// separately below) serves content-hash-addressed files straight from
	// disk via http.ServeFile, which already does the right thing
	// (Last-Modified/ETag, safe long-lived caching since a changed cover
	// gets a new hash/filename) -- forcing no-store there too would only
	// discard that and make every Home render re-download every cover.
	mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		webui.Handler().ServeHTTP(w, r)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Browsers do not consistently include ws:// and wss:// in CSP
		// 'self'. Without an explicit connect-src a WebSocket handshake can
		// be blocked by CSP in Chrome before it reaches the terminal API,
		// surfacing only as a generic close code 1006. Bind the permission to
		// the *exact requested host and port*, not all websocket endpoints.
		// RejectForeignHosts (outer LAN listener) validates the Host header;
		// the terminal itself also enforces Origin == Host and Admin auth.
		wsHost := webSocketHost(r)
		policy := fmt.Sprintf("default-src 'self'; connect-src 'self' ws://%s wss://%s; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'", wsHost, wsHost)
		// Media library covers may be hosted on a provider's HTTPS CDN.
		// This image-only exception applies to browser library pages, never
		// terminal documents, API responses or executable external content.
		if r.URL.Path == "/library/" || r.URL.Path == "/library/index.html" ||
			r.URL.Path == "/admin/" || r.URL.Path == "/admin/index.html" {
			policy = strings.Replace(policy, "img-src 'self' data:", "img-src 'self' data: https:", 1)
		}
		if r.URL.Path == "/admin/terminal-wterm.html" {
			// Only this trusted local shell document may be framed by the
			// same-origin admin settings page. No external website can embed it.
			policy = strings.Replace(policy, "frame-ancestors 'none'", "frame-ancestors 'self'", 1)
			// The third-party wterm terminal (only on this page) compiles its
			// pinned local Zig/WASM core in the browser. Keep normal JavaScript
			// and all other Admin pages same-origin only; do not allow
			// unsafe-eval or broaden network/connect permissions.
			// WTerm renders terminal cell colors as dynamic inline style
			// attributes (renderer.js builds colored <span style="...">).
			// Without this scoped exception CSP silently discards ANSI SGR
			// colors and htop/printf appear monochrome in Chrome and Firefox.
			// Allow style attributes ONLY in this shell document; keep CSS
			// stylesheets same-origin and script eval/inline scripts forbidden.
			policy += "; script-src 'self' 'wasm-unsafe-eval'; style-src-elem 'self'; style-src-attr 'unsafe-inline'"
		}
		w.Header().Set("Content-Security-Policy", policy)

		trustedApp := setTrustedAppCORS(w, r)
		appClient := trustedApp || embeddedLocalAppRequest(r)
		if trustedApp && r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// The HTTPS companion PWA is the only permitted cross-origin caller.
		// Before pairing it may only read /api/app/info and redeem the
		// one-time pairing code. Every other API request needs its bearer
		// token, even on boxes without an Admin password configured.
		if appClient && strings.HasPrefix(r.URL.Path, "/api/") &&
			r.URL.Path != "/api/app/info" && r.URL.Path != "/api/app/pair" &&
			!a.appBearerAuthenticated(r) {
			problem(w, http.StatusUnauthorized, fmt.Errorf("app pairing required"))
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !trustedApp {
				if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
					problem(w, 403, fmt.Errorf("cross-site request denied"))
					return
				}
				if origin := r.Header.Get("Origin"); origin != "" {
					u, err := url.Parse(origin)
					scheme := "http"
					if r.TLS != nil {
						scheme = "https"
					}
					if err != nil || u.Host != r.Host || u.Scheme != scheme {
						problem(w, 403, fmt.Errorf("origin denied"))
						return
					}
				}
			}
		}
		if !a.authorizeRequest(w, r) {
			return
		}
		if !a.parentalRequestAllowed(w, r) {
			return
		}
		if spotifyRequiresPermission(r) && !a.spotifyUseAllowed() {
			problem(w, http.StatusForbidden, spotify.ErrUseDisabled)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// localPlaybackActions are core.Command actions that can make the local
// player start or resume producing audio. Used to arbitrate against Spotify
// (see pauseSpotifyIfPlaying): two independent music sources must never
// play over each other, even though the shared dmix device would technically
// allow it -- see docs/spotify.md and the Phase 3A architecture report.
var localPlaybackActions = map[string]bool{
	"folder": true, "single": true, "resume": true, "play": true, "toggle": true,
	"next": true, "previous": true, "select_track": true, "radio": true, "podcast": true, "ard-sounds": true, "audible": true, "jellyfin": true, "audiobookshelf": true, "tidal": true, "optical": true,
}

// spotifyPauseConfirmPollInterval is the default cadence
// pauseSpotifyIfPlaying polls at while confirming a pause actually took
// effect. See API.SpotifyPauseConfirmPollInterval for the test override.
const (
	spotifyPauseConfirmPollInterval = 100 * time.Millisecond
	spotifyPauseDefaultTimeout      = 3 * time.Second
)

// errSpotifyPauseNotConfirmed is returned by pauseSpotifyIfPlaying when
// Spotify accepted the Pause command but never actually reported
// no-longer-playing before the confirmation deadline -- see its doc
// comment. A distinct sentinel (not just any error) so callers that might
// one day want to special-case it can, without string-matching.
var errSpotifyPauseNotConfirmed = errors.New("spotify did not confirm pause before timeout")

// pauseSpotifyIfPlaying is the local-starts-so-Spotify-yields half of the
// audio arbitration; the other half lives in WireSpotifyArbitration's event
// handler (Spotify becomes externally active while local plays).
//
// SRV-001: this call used to fire Pause and return immediately, letting
// the caller start local playback before Spotify had actually finished
// pausing. go-librespot's Manager re-fetches a fresh status on every
// WebSocket event *and* on its own 1s periodic poll (see
// internal/providers/spotify.Manager.periodicRefresh) -- while a pause is
// still slowly taking effect (observed to take 2-3s under load), one of
// those refreshes can legitimately observe "still playing" and hand that
// status to WireSpotifyArbitration's handler. If local has *already*
// started playing by the time that stale-but-freshly-fetched status
// arrives, the handler cannot tell it apart from a genuine new external
// takeover and incorrectly pauses the local playback that was just
// started by this very request.
//
// The fix is pure sequencing, not a new lock: block here, polling a fresh
// (uncached) status, until Spotify is confirmed no longer playing *before*
// returning to the caller. While blocked, local has not started yet, so
// WireSpotifyArbitration's own guard (`a.Player.Status().State ==
// "playing"`) is false for any event that arrives in this window -- a
// provably safe no-op, with no new shared state needed to achieve it. A
// *genuine* new external resume that arrives after this function returns
// (i.e. after Spotify was actually, if briefly, confirmed paused) is
// indistinguishable from -- and is correctly treated as -- a fresh
// takeover, exactly preserving Spotify Connect's existing external-control
// behavior (see WireSpotifyArbitration).
//
// SRV-001 follow-up: a failed or never-confirmed Pause used to be treated
// as best-effort, letting the caller start local over it anyway -- which
// could leave Spotify and local both genuinely playing at once, exactly
// the dual-audio outcome the whole arbitration exists to prevent. Every
// caller must now check the returned error and abort its own local-start
// instead of proceeding; a nil error means either Spotify was never
// playing (nothing to wait for) or it is now confirmed paused.
func (a *API) pauseSpotifyIfPlaying(action string) error {
	if localPlaybackActions[action] {
		if err := a.pauseMusicAssistantForLocalPlayback(); err != nil {
			return err
		}
	}
	if !localPlaybackActions[action] {
		return nil
	}
	return a.pauseSpotifyForOtherPlayback()
}

// Unlike pauseSpotifyIfPlaying, this helper does not pause Music Assistant.
func (a *API) pauseSpotifyForOtherPlayback() error {
	if a.Spotify == nil || !a.Spotify.Status().Playing() {
		return nil
	}
	timeout := a.SpotifyPauseTimeout
	if timeout <= 0 {
		timeout = spotifyPauseDefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := a.Spotify.Client()
	if err := client.Pause(ctx); err != nil {
		return fmt.Errorf("pause spotify: %w", err)
	}
	interval := a.SpotifyPauseConfirmPollInterval
	if interval <= 0 {
		interval = spotifyPauseConfirmPollInterval
	}
	for {
		status, err := client.FetchStatus(ctx)
		if err == nil && !status.Playing() {
			return nil
		}
		select {
		case <-ctx.Done():
			return errSpotifyPauseNotConfirmed
		case <-time.After(interval):
		}
	}
}

func (a *API) execute(w http.ResponseWriter, cmd core.Command) {
	if err := a.parentalCommandAllowed(cmd); err != nil {
		problem(w, http.StatusForbidden, err)
		return
	}
	if (cmd.Action == "volume" || cmd.Action == "volume_delta") && a.volumeFollowsMusicAssistant() {
		relative := cmd.Action == "volume_delta"
		if _, err := a.setSendspinBoxVolume(context.Background(), int(cmd.Value), relative); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, a.Player.Status())
		return
	}
	// Right after a start the screen still shows the previous player. The
	// title that just started is playing, so "toggle" means pause. "stop" is
	// left out: the screen sends it on its own to clear the previous player.
	action := map[string]string{"play": "play", "pause": "pause", "toggle": "pause", "next": "next", "previous": "previous"}[cmd.Action]
	if action != "" {
		follows, err := a.awaitMusicAssistantStart(context.Background())
		if err == nil && follows {
			err = a.controlLocalMusicAssistant(context.Background(), action)
		}
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if follows {
			jsonResponse(w, http.StatusOK, a.Player.Status())
			return
		}
	}
	if err := a.pauseSpotifyIfPlaying(cmd.Action); err != nil {
		problem(w, http.StatusConflict, err)
		return
	}
	if err := a.Player.Execute(cmd); err != nil {
		problem(w, 400, err)
		return
	}
	if cmd.Action == "volume" || cmd.Action == "volume_delta" {
		a.pushBoxVolumeToSpotify("box volume command")
	}
	jsonResponse(w, 200, a.Player.Status())
}
func (a *API) ResolveInput(in Input) (core.Command, error) {
	switch in.Module {
	case "button":
		if cmd, ok := a.Inputs.Buttons[in.ID]; ok {
			return cmd, nil
		}
	case "rfid":
		if folder, ok := a.Inputs.RFID[in.ID]; ok {
			return core.Command{Action: "folder", FolderID: folder}, nil
		}
	}
	return core.Command{}, fmt.Errorf("unmapped input")
}
