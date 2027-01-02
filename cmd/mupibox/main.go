package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mupibox/internal/telemetry"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/audio"
	"mupibox/internal/audioanalysis"
	"mupibox/internal/btaudio"
	"mupibox/internal/certificate"
	"mupibox/internal/connectivity"
	"mupibox/internal/core"
	"mupibox/internal/discovery"
	"mupibox/internal/library"
	"mupibox/internal/logredact"
	"mupibox/internal/lyrics"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/remoteclient"
	"mupibox/internal/server"
	"mupibox/internal/store"
	"mupibox/internal/tts"
	"mupibox/internal/tts/manifest"
	"mupibox/internal/updater"
)

var version = "0.1.0-dev"

type config struct {
	Listen       string `json:"listen"`
	MusicDir     string `json:"music_dir"`
	DatabasePath string `json:"database_path"`
	Backend      string `json:"backend"`
	// AllowUnprotectedAdmin keeps the Admin API open while no Admin password
	// exists. Development only (simulated backend, screenshot scripts);
	// boxes always require the first-run password (audit FINDING-011).
	AllowUnprotectedAdmin bool `json:"allow_unprotected_admin"`
	// TTS bootstrap paths (deployment layout, not user-editable settings --
	// see CLAUDE.md's config.json/SQLite split). Empty means the default
	// under DatabasePath's directory (cache) or the standard install
	// location (voices, matching scripts/install-tts-voices.sh).
	TTSVoicesDir string `json:"tts_voices_dir"`
	TTSCacheDir  string `json:"tts_cache_dir"`
	// TTSPiperPython is the Python interpreter with piper-tts installed
	// (see scripts/install-piper-engine.sh). piper1-gpl (the maintained
	// successor to the archived rhasspy/piper) ships only as a PyPI
	// package invoked as "<python> -m piper", not a standalone binary, so
	// this must point at an interpreter, not an executable named "piper".
	TTSPiperPython string `json:"tts_piper_python"`
	// TTSPiperBinaryDeprecated is the pre-piper1-gpl field name. Accepted
	// (not rejected by DisallowUnknownFields) purely so a config.json
	// written before that migration keeps starting the service; migrate()
	// copies it into TTSPiperPython and logs a deprecation warning. Real
	// typos in any *other* field are still caught, since only this one
	// known-renamed name is special-cased here.
	TTSPiperBinaryDeprecated string `json:"tts_piper_binary,omitempty"`
}

// migrate normalizes deprecated config field names into their current
// equivalent. Called once right after decoding; every other reader of cfg
// only ever sees the current field.
func (c *config) migrate() {
	if c.TTSPiperPython == "" && c.TTSPiperBinaryDeprecated != "" {
		log.Printf("config: \"tts_piper_binary\" is deprecated, use \"tts_piper_python\" instead (still honoring it for now)")
		c.TTSPiperPython = c.TTSPiperBinaryDeprecated
	}
}

const officialReleaseManifest = "https://releases.mupibox.de/manifest.json"

// migratePromotedUpdateChannel is the one-time bridge for boxes that existed
// before Auto became the default. Legacy installations stored Development as
// their implicit default. The first runtime that knows the new policy promotes
// that exact official/default combination to Auto and records a marker. A
// later deliberate user choice of Development is therefore respected.
func migratePromotedUpdateChannel(stateStore *store.Store, settings store.BoxSettings, runtimeVersion string) (store.BoxSettings, error) {
	if stateStore == nil || settings.Update.AutoPromotionMigrated {
		return settings, nil
	}
	if settings.Update.Channel == string(updater.ChannelDevelopment) &&
		settings.Update.ManifestSource == officialReleaseManifest {
		settings.Update.Channel = string(updater.ChannelAuto)
	}
	settings.Update.AutoPromotionMigrated = true
	if err := stateStore.SaveBoxSettings(settings); err != nil {
		return settings, err
	}
	return settings, nil
}

func defaultNavigation() store.Navigation {
	return store.Navigation{Categories: []store.Category{
		{ID: "audiobooks", Labels: map[string]string{"de": "Hörbücher", "en": "Audiobooks", "fr": "Livres audio", "es": "Audiolibros", "it": "Audiolibri", "nl": "Luisterboeken", "sv": "Ljudböcker"}, Rows: []store.Row{}},
		{ID: "music", Labels: map[string]string{"de": "Musik", "en": "Music", "fr": "Musique", "es": "Música", "it": "Musica", "nl": "Muziek", "sv": "Musik"}, Rows: []store.Row{{ID: "local-library", Labels: map[string]string{"de": "Lokale Medien", "en": "Local media", "fr": "Médias locaux", "es": "Medios locales", "it": "Media locali", "nl": "Lokale media", "sv": "Lokala medier"}, Provider: "local-library", SourceType: "library"}}},
		{ID: "radio", Labels: map[string]string{"de": "Radio", "en": "Radio", "fr": "Radio", "es": "Radio", "it": "Radio", "nl": "Radio", "sv": "Radio"}, Rows: []store.Row{}},
		{ID: "podcasts", Labels: map[string]string{"de": "Podcasts", "en": "Podcasts", "fr": "Podcasts", "es": "Podcasts", "it": "Podcast", "nl": "Podcasts", "sv": "Poddar"}, Rows: []store.Row{}},
	}}
}

const centralPipeWireDevice = "pipewire/mupibox_audio_bus"

func playbackAudioDevice(settings store.BoxSettings) string {
	// Provider/output selection is deliberately outside mpv now. Every local
	// source enters the same virtual PipeWire sink; the bus service routes that
	// stream to the selected MuPiHAT/HDMI/USB/Bluetooth output and exposes one
	// provider-neutral monitor for the visualizer analyzer.
	return centralPipeWireDevice
}

// applySoftMemoryLimit lets the GC collect earlier on small boards instead
// of letting the heap grow to twice the live size: a scan of a NAS share with
// 100k+ audio files otherwise peaked at ~300 MB on a 1 GB Pi that also runs
// the Qt UI. An explicit GOMEMLIMIT in the environment always wins.
func applySoftMemoryLimit() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "MemTotal:" {
			continue
		}
		kib, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || kib <= 0 {
			return
		}
		limit := min(kib*1024/4, 1<<30)
		debug.SetMemoryLimit(limit)
		log.Printf("soft memory limit %d MiB", limit>>20)
		return
	}
}

func run() error {
	applySoftMemoryLimit()
	startupStarted := time.Now()
	startupMark := func(label string) {
		log.Printf("MUPIBOX_STARTUP_MARK %s +%dms", label, time.Since(startupStarted).Milliseconds())
	}
	path := flag.String("config", "", "JSON configuration file")
	showVersion := flag.Bool("version", false, "print version")
	checkSpotify := flag.Bool("check-spotify", false, "exit successfully only if Spotify is enabled and its terms are confirmed")
	ttsPrintManifest := flag.Bool("tts-print-manifest", false, "print the built-in Piper voice manifest as TSV (id, language, voice_family, quality, tier, model_url, config_url, license, source_url, speaker_id, model_id) and exit")
	ttsSyncVoicesDir := flag.String("tts-sync-voices", "", "reconcile a downloaded voices directory against the manifest into the database (requires -config) and exit")
	checkDatabase := flag.String("check-database", "", "check the integrity of a database file nobody writes to (for example an update backup) without changing it, and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	if *checkDatabase != "" {
		os.Exit(checkDatabaseFile(*checkDatabase, os.Stdout, os.Stderr))
	}
	if *ttsPrintManifest {
		return printTTSManifest()
	}
	cfg := config{Listen: "127.0.0.1:8090", MusicDir: "./music", DatabasePath: "./var/mupibox.db", Backend: "mpv"}
	if *path != "" {
		f, err := os.Open(*path)
		if err != nil {
			return err
		}
		defer f.Close()
		d := json.NewDecoder(f)
		d.DisallowUnknownFields()
		if err = d.Decode(&cfg); err != nil {
			return err
		}
		var extra any
		if d.Decode(&extra) != io.EOF {
			return errors.New("expected one config object")
		}
		cfg.migrate()
	}
	if *checkSpotify {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		allowed, err := store.SpotifyAllowedOnDisk(ctx, cfg.DatabasePath)
		if err != nil {
			return err
		}
		if !allowed {
			return spotify.ErrUseDisabled
		}
		return nil
	}
	stateStore, err := store.Open(cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer stateStore.Close()
	if reset, err := server.ApplyAdminPasswordReset(stateStore, filepath.Dir(cfg.DatabasePath)); err != nil {
		log.Printf("admin password reset failed: %v", err)
	} else if reset {
		log.Printf("admin password removed on request (%s); the Admin UI asks for a new one", server.AdminPasswordResetFile)
	}
	if *ttsSyncVoicesDir != "" {
		return syncTTSVoices(stateStore, *ttsSyncVoicesDir)
	}
	if renewed, err := server.ApplyBoxIdentityRenewal(stateStore, filepath.Dir(cfg.DatabasePath), server.PluginAppsDir()); err != nil {
		log.Printf("new box identity: %v", err)
	} else if renewed {
		log.Printf("this box has a new identity on request; Home Assistant, apps and browsers must be paired again")
	}
	settings, err := stateStore.EnsureBoxSettings(store.BoxSettings{
		Language:                "de",
		AdminLanguage:           "en",
		AdminLanguageAutoDetect: true,
		TTS:                     store.TTSSettings{Enabled: false, Language: "de", Provider: ""},
		Power:                   store.PowerSettings{IdleShutdownMinutes: 0, StandbyBluetoothOff: true},
		Audio:                   store.AudioSettings{Device: "alsa", StartupVolume: 30, MaxVolume: 60},
		Display:                 store.DisplaySettings{IdleOffMinutes: 0, Brightness: 100, UISize: "large"},
		Bluetooth:               store.BluetoothSettings{Enabled: false},
		Theme:                   "modern-dark",
	})
	if err != nil {
		return fmt.Errorf("initialize settings: %w", err)
	}
	if err = stateStore.EnsureNavigation(defaultNavigation()); err != nil {
		return fmt.Errorf("initialize navigation: %w", err)
	}
	if err = server.MigrateLegacyCommunityApps(stateStore); err != nil {
		log.Printf("Community Apps migration pending: %v", err)
	} else if migrated, ok, loadErr := stateStore.LoadBoxSettings(); loadErr == nil && ok {
		settings = migrated
	}
	settings, err = migratePromotedUpdateChannel(stateStore, settings, version)
	if err != nil {
		return fmt.Errorf("migrate promoted update channel: %w", err)
	}
	startupMark("settings-ready")
	// Tags of unchanged files come from this cache, so a boot only stats the
	// music folder instead of reading every file (see library.MetadataCache).
	library.UseMetadataCache(library.OpenMetadataCache(filepath.Join(filepath.Dir(cfg.DatabasePath), "library-metadata.json")))
	library.SetTrackOrder(library.ParseTrackOrder(settings.Player.TrackOrder))
	lib, err := library.Scan(cfg.MusicDir)
	if err != nil {
		return fmt.Errorf("scan music: %w", err)
	}
	startupMark("library-ready")
	runtimeAudioDevice := playbackAudioDevice(settings)

	var backend audio.Backend
	switch cfg.Backend {
	case "mpv":
		backend = &audio.MPV{Device: runtimeAudioDevice}
	case "simulated":
		backend = &audio.Simulated{}
	default:
		return fmt.Errorf("unknown backend %q", cfg.Backend)
	}
	effectiveMax := store.EffectiveOutputMaxVolume(settings)
	p, err := core.NewWithInitialVolume(lib, backend, effectiveMax, min(settings.Audio.StartupVolume, effectiveMax))
	if err != nil {
		return err
	}
	// Record the policy actually applied at backend start for audio diagnosis.
	log.Printf("audio policy: applied startup=%d max=%d backend=%s", p.Status().Volume, p.Status().MaxVolume, backend.Name())
	if err := p.SetLoudness(settings.Audio.Loudness); err != nil {
		log.Printf("audio policy: loudness not applied: %v", err)
	}
	p.SetProgressRepository(stateStore)
	defer p.Close()
	newAudioBackend := func() audio.Backend {
		if cfg.Backend == "mpv" {
			return &audio.MPV{Device: runtimeAudioDevice}
		}
		return &audio.Simulated{}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	audioAnalyzer := audioanalysis.New()
	go audioAnalyzer.Run(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); p.Run(ctx) }()
	defer func() { cancel(); <-workerDone }()
	connectivityManager := connectivity.New()
	// Remote Display is deliberately ephemeral: a backend restart must
	// never inherit an already-enabled session from the longer-lived
	// privileged system agent. Best effort keeps startup compatible with an
	// older/missing agent during upgrades.
	remoteResetCtx, remoteResetCancel := context.WithTimeout(ctx, 2*time.Second)
	if _, err := connectivityManager.SetRemoteDisplay(remoteResetCtx, false, 0); err != nil {
		log.Printf("remote display reset on backend start skipped: %v", err)
	}
	remoteResetCancel()
	defer func() {
		remoteStopCtx, remoteStopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer remoteStopCancel()
		if _, err := connectivityManager.SetRemoteDisplay(remoteStopCtx, false, 0); err != nil {
			log.Printf("remote display cleanup on backend stop skipped: %v", err)
		}
	}()
	if settings.WiFi.PrimaryMAC == "" && settings.WiFi.PrimaryInterface == "" {
		if adapters, listErr := connectivityManager.ListWiFiAdapters(); listErr == nil {
			for _, adapter := range adapters {
				if !adapter.Onboard {
					continue
				}
				settings.WiFi.PrimaryInterface = adapter.Interface
				settings.WiFi.PrimaryMAC = strings.ToLower(adapter.MAC)
				settings.WiFi.PowerSave = false
				if saveErr := stateStore.SaveBoxSettings(settings); saveErr != nil {
					log.Printf("Default onboard Wi-Fi preference could not be saved: %v", saveErr)
				} else {
					log.Printf("Network default: onboard Wi-Fi %s selected by hardware identity", adapter.Interface)
				}
				break
			}
		}
	}
	// PrimaryInterface is only a runtime hint. Hardware identity lives in
	// PrimaryMAC, so refresh the hint whenever kernel wlanN enumeration changes.
	if settings.WiFi.PrimaryMAC != "" {
		if adapters, listErr := connectivityManager.ListNetworkAdapters(); listErr == nil {
			for _, adapter := range adapters {
				if !strings.EqualFold(adapter.MAC, settings.WiFi.PrimaryMAC) {
					continue
				}
				if settings.WiFi.PrimaryInterface != adapter.Interface {
					oldName := settings.WiFi.PrimaryInterface
					settings.WiFi.PrimaryInterface = adapter.Interface
					if saveErr := stateStore.SaveBoxSettings(settings); saveErr != nil {
						log.Printf("Network interface hint refresh %s -> %s could not be saved: %v", oldName, adapter.Interface, saveErr)
					} else {
						log.Printf("Network interface hint refreshed from %s to %s for MAC %s", oldName, adapter.Interface, settings.WiFi.PrimaryMAC)
					}
				}
				break
			}
		}
	}
	tuning := connectivity.SystemTuning{PerformanceMode: settings.System.PerformanceMode}
	if _, statErr := os.Stat("/run/mupibox-system-agent/control.sock"); statErr == nil {
		// None of these host-maintenance actions is required before the local
		// HTTP API/player can serve the QML UI. Keep them completely off the
		// interactive boot path: slow Samba/systemd/network work must never
		// turn into a blank or unusable startup screen.
		go func() {
			applyContext, applyCancel := context.WithTimeout(ctx, 35*time.Second)
			if applyErr := connectivityManager.ApplySystemTuning(applyContext, tuning); applyErr != nil {
				log.Printf("System tuning could not be applied: %v", applyErr)
			}
			applyCancel()
		}()
		// Wi-Fi maintenance stays completely off the interactive boot path, but
		// profile preparation and adapter recovery must be serialized. Running
		// them concurrently used to race dietpi-network: a preferred USB adapter
		// could come up with a transient DHCP lease while the per-SSID static
		// profile was being written, then keep that DHCP address until reboot.
		go connectivityManager.KeepWiFiScanHint(ctx, func() string {
			return activeWiFiInterface(connectivityManager, settings.WiFi)
		})
		go func() {
			wifi := settingsAfterNetworkChange(ctx, stateStore, connectivityManager, settings.WiFi)
			prepareWiFiRoaming(ctx, connectivityManager, wifi)
			if wifi.PrimaryMAC != "" || wifi.PrimaryInterface != "" {
				keepPreferredWiFi(ctx, connectivityManager, wifi)
			}
		}()
		if settings.Samba.Enabled {
			go func() {
				sambaContext, sambaCancel := context.WithTimeout(ctx, 65*time.Second)
				defer sambaCancel()
				if applyErr := connectivityManager.ApplySamba(sambaContext, connectivity.SambaConfig{Enabled: true, Mode: settings.Samba.Mode, ShareName: settings.Samba.ShareName, Workgroup: settings.Samba.Workgroup}); applyErr != nil {
					log.Printf("Samba configuration could not be applied: %v", applyErr)
				}
			}()
		}
	}
	go func() {
		bluetoothContext, bluetoothCancel := context.WithTimeout(ctx, 25*time.Second)
		defer bluetoothCancel()
		if bluetoothErr := connectivityManager.SetBluetoothEnabled(bluetoothContext, settings.Bluetooth.Enabled); bluetoothErr != nil {
			log.Printf("Bluetooth service could not be aligned with settings: %v", bluetoothErr)
		}
	}()
	startupMark("host-maintenance-dispatched")
	spotifyConfigDir := filepath.Join(filepath.Dir(cfg.DatabasePath), "spotify")
	// The Spotify Connect device name follows the box's own Linux hostname
	// (see docs/spotify.md's "one source of truth" rule) -- go-librespot
	// never gets an independently stored name. Falls back to "MuPiBox" only
	// if the hostname genuinely cannot be read.
	spotifyDeviceName := "MuPiBox"
	if hostname, hostErr := os.Hostname(); hostErr == nil && hostname != "" {
		spotifyDeviceName = hostname
	}
	if spotifyErr := spotify.WriteConfig(spotify.Config{
		ConfigDir: spotifyConfigDir, AudioDevice: settings.Audio.Device, DeviceName: spotifyDeviceName,
		APIPort: spotify.DefaultAPIPort, PersistCredentials: true,
	}); spotifyErr != nil {
		log.Printf("spotify: could not write go-librespot config: %v", spotifyErr)
	}
	soloistAPIKey, _, soloistKeyErr := stateStore.LoadSpotifySoloistAPIKey()
	if soloistKeyErr != nil {
		log.Printf("spotify: could not load Soloist API key: %v", soloistKeyErr)
	}
	effectiveSpotifyBackend, spotifyFallback := spotify.EffectivePlaybackBackend(settings.Providers.Spotify.PlaybackBackend, soloistAPIKey)
	if spotifyFallback {
		log.Printf("spotify: Soloist selected but no API key is configured; temporarily falling back to go-librespot")
	}
	if err := spotify.WriteSoloistRuntimeConfig(spotifyConfigDir, soloistAPIKey, effectiveSpotifyBackend, settings.Audio.StartupVolume); err != nil {
		log.Printf("spotify: could not write Spotify runtime config: %v", err)
	}
	var spotifyManager spotify.PlaybackManager
	if effectiveSpotifyBackend == "soloist" {
		soloist := spotify.NewSoloistManager(spotify.SoloistWebSocketURL)
		soloist.SetLoginRecovery(spotify.SoloistLoginRecovery{
			MarkerPath: filepath.Join(spotifyConfigDir, "soloist-paired"),
			Reachable: func(ctx context.Context) bool {
				return stateStore.SpotifyAllowed() && spotify.SpotifyReachable(ctx)
			},
			Restart: connectivityManager.RestartSoloist,
		})
		spotifyManager = soloist
		log.Printf("spotify: playback backend=soloist")
	} else {
		spotifyManager = spotify.NewManager(fmt.Sprintf("http://127.0.0.1:%d", spotify.DefaultAPIPort))
		log.Printf("spotify: playback backend=go-librespot")
	}
	// Web API: catalog metadata plus the narrow Connect transfer used to
	// recover the first Spotify play after a reboot. Actual playback still
	// stays on spotifyManager/go-librespot (or Soloist). The account is
	// authorized with PKCE (client_id only); the family's optional client
	// secret gives the catalog app tokens, which Spotify does not end after
	// six months like an account authorization.
	spotifyAuth := spotify.NewAuthManager(stateStore)
	spotifyAuth.SetClientID(settings.Providers.Spotify.ClientID)
	if secret, ok, err := stateStore.LoadSpotifyClientSecret(); err == nil && ok {
		spotifyAuth.SetClientSecret(secret)
	}
	spotifyWebAPI := spotify.NewWebAPIClient(spotifyAuth.CatalogAccessToken)
	spotifyWebAPI.SetUserTokenSource(spotifyAuth.AccessToken)
	spotifyWebAPI.SetTokenInvalidator(spotifyAuth.InvalidateToken)
	spotifyWebAPI.SetMarket(settings.Providers.Spotify.Country)
	spotifyEmbed := spotify.NewEmbedClient()
	// Artwork cache directory lives alongside backups/spotify config under
	// the database's own directory -- same "runtime state next to the DB,
	// never inside the read-only install path" rule as everything else
	// here (see docs/persistence.md).
	artworkCache := artwork.New(filepath.Join(filepath.Dir(cfg.DatabasePath), "artwork-cache"))
	// Admin-supplied cover URLs are attacker-influenced input (see
	// internal/server's validateArtworkCoverURL and the SSRF guard docs
	// there) -- the cache must never use the plain default client for
	// them.
	artworkCache.Client = artwork.NewSafeClient(artwork.DisallowLocalAndPrivate, 8*time.Second)
	api := &server.API{Player: p, AudioAnalysis: audioAnalyzer, Library: lib, Store: stateStore, Connectivity: connectivityManager, Version: version, MusicDir: cfg.MusicDir, ColoringPagesDir: filepath.Join(filepath.Dir(cfg.MusicDir), "coloringpages"), GalleryDir: filepath.Join(cfg.MusicDir, "Fotos"), BackupDir: filepath.Join(filepath.Dir(cfg.DatabasePath), "backups"), SplashStateDir: filepath.Dir(cfg.DatabasePath), NASIndexDir: filepath.Dir(cfg.DatabasePath), SplashAssetsDir: "/opt/mupibox-release/current/ui/qtquick/assets", Spotify: spotifyManager, SpotifyAuth: spotifyAuth, SpotifyWebAPI: spotifyWebAPI, SpotifyDeviceName: spotifyDeviceName, SpotifyEmbed: spotifyEmbed, SpotifyAllowed: stateStore.SpotifyAllowed, SpotifyConfigDir: spotifyConfigDir, ArtworkCache: artworkCache, Lyrics: lyrics.NewResolver(filepath.Join(filepath.Dir(cfg.DatabasePath), "lyrics-cache")), NewAudioBackend: newAudioBackend, TTSVoicesDir: configuredTTSVoicesDir(cfg), Telemetry: telemetry.New(filepath.Dir(cfg.DatabasePath), stateStore), RequireAdminPassword: !cfg.AllowUnprotectedAdmin}
	api.UIReadyMarker = uiReadyMarkerPath
	spotify.GateNetwork(stateStore.SpotifyAllowed, spotifyAuth, spotifyWebAPI, spotifyEmbed, api.SpotifyRequestContext)
	discoveryManager, discoveryErr := discovery.NewManager(stateStore, version, cfg.Listen)
	if discoveryErr != nil {
		log.Printf("home assistant discovery unavailable, continuing without mDNS: %v", discoveryErr)
	} else {
		api.Discovery = discoveryManager
		defer discoveryManager.Close()
		if settings.SmartHome.HomeAssistantDiscovery == "enabled" {
			if err := discoveryManager.SetEnabled(true); err != nil {
				log.Printf("home assistant discovery could not start, continuing without mDNS: %v", err)
			}
		}
	}
	// Wire arbitration before starting Run: an already-active Connect session
	// at startup (box restarted while Spotify was playing) fires its first
	// status refresh as soon as the event stream connects, and events are not
	// replayed -- registering the handler after Run started could miss it.
	if err := api.SyncBootSplashFromStore(); err != nil {
		log.Printf("boot splash sync failed: %v", err)
	}
	go api.RotateBootSplash(ctx)
	api.InitializeProfileProgress()
	api.WireSpotifyArbitration()
	api.WireSpotifyLimits()
	api.StartInternetMonitor(ctx)
	go api.Telemetry.Run(ctx, version)
	api.StartARDSoundsArtwork(ctx)
	p.SetStreamTroubleHandler(api.RequestInternetCheck)
	api.StartNASManager(ctx)
	api.StartEmbeddedCoverPrefetch(ctx)
	p.SetFolderCover(func(id string) string { return api.ChosenCover(id) })
	api.StartCoverSearch(ctx)
	api.StartOLED(ctx)
	api.StartBLEReader(ctx)
	api.StartPodcastMarkRefresh(ctx)
	api.StartAudibleSync(ctx)
	api.StartAudiblePositionPush(ctx)
	api.StartJellyfinProgress(ctx)
	api.StartSendspinActivityMonitor(ctx)
	api.StartParentalControlMonitor(ctx)
	api.StartHAPoweroffTimerMonitor(ctx)
	api.StartAlarmMonitor(ctx)
	api.StartSmartHomeMQTT()
	api.StartSmartHomeTelegram()
	api.StartSmartAlbumStop()
	api.StartMuPiHATBatteryMonitor(ctx)
	api.StartStandbyManager(ctx)
	api.StartUIWatchdog(ctx)
	api.StartWiFiWatchdog(ctx)
	api.StartWLED(ctx)
	// Route a disconnected selected Bluetooth output back to the local speaker.
	// Starting after the standby manager lets us distinguish a real disconnect
	// from intentionally powering Bluetooth down during standby.
	go (&btaudio.Monitor{
		Source:     api.BluetoothMonitorSource(),
		Suspended:  api.StandbyActive,
		TryHandoff: api.TryBluetoothHandoff,
		Enabled: func() bool {
			current, ok, loadErr := stateStore.LoadBoxSettings()
			return loadErr == nil && ok && current.Bluetooth.Enabled
		},
		DesiredAddress: func() string {
			current, ok, loadErr := stateStore.LoadBoxSettings()
			if loadErr != nil || !ok {
				return ""
			}
			target := strings.TrimSpace(current.Output.TargetID)
			if !strings.HasPrefix(target, "bluetooth:") {
				return ""
			}
			return strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(target, "bluetooth:")))
		},
		OnDisconnect: func(_ context.Context, address string) {
			if volumeErr := api.RememberOutputVolume("bluetooth:" + address); volumeErr != nil {
				log.Printf("bluetooth audio: could not remember headset volume: %v", volumeErr)
			}
		},
		OnUnavailable: func(_ context.Context, address string) bool {
			if api.StandbyActive() {
				return false // Standby may intentionally disable Bluetooth temporarily.
			}
			preferred, err := preferredBluetoothOutput(stateStore, address)
			if err != nil {
				log.Printf("bluetooth audio: cannot read preferred output: %v", err)
				return false
			}
			if !preferred {
				return true // User explicitly selected local or another output.
			}
			log.Printf("bluetooth audio: selected device %s unavailable; using local output until it reconnects", address)
			if volumeErr := api.RestoreOutputVolume("local"); volumeErr != nil {
				log.Printf("bluetooth audio: could not apply safe local volume: %v", volumeErr)
			}
			restartCtx, restartCancel := context.WithTimeout(context.Background(), 20*time.Second)
			restartErr := connectivityManager.RetargetAudioBus(restartCtx)
			restartCancel()
			if restartErr != nil {
				log.Printf("bluetooth audio: temporary local fallback restart deferred: %v", restartErr)
				return false
			}
			return true
		},
		OnConnect: func(connectCtx context.Context, address string) {
			go func() {
				current, ok, loadErr := stateStore.LoadBoxSettings()
				if loadErr != nil || !ok || !strings.EqualFold(current.Output.TargetID, "bluetooth:"+address) {
					return // Do not override a later explicit local selection.
				}
				if volumeErr := api.RestoreOutputVolume("bluetooth:" + address); volumeErr != nil {
					log.Printf("bluetooth audio: could not restore headset volume: %v", volumeErr)
				}
				// Source.BluetoothAudioSinkReady already confirmed the real
				// bluez_output sink. No fixed one-second guess and, importantly,
				// no repeated 100% default-sink volume changes.
				routeCtx, routeCancel := context.WithTimeout(connectCtx, 20*time.Second)
				defer routeCancel()
				if routeErr := connectivityManager.RetargetAudioBus(routeCtx); routeErr != nil {
					log.Printf("bluetooth audio: could not retarget central audio bus: %v", routeErr)
				}
				api.ConnectMissingHeadphone()
			}()
		},
	}).Run(ctx)
	go api.AlignSpotifyServices()
	// GPIO controls are optional modules: missing/misconfigured hardware must
	// never block startup. Buttons, the volume rotary and fan control can be
	// enabled independently and all share the validated BCM pin namespace.
	// GPIO buttons, LEDs, rotary, fan and the RFID reader cost 0.5-0.75 s at
	// boot on a Pi 4 (sysfs PWM export, device scans). They start right after
	// the HTTP listener instead of before it; every manager is mutex-guarded
	// because settings changes restart them at runtime anyway.
	hardwareDone := make(chan struct{})
	startHardware := func() {
		defer close(hardwareDone)
		if ctx.Err() != nil {
			return
		}
		if err := api.StartHeadphoneDetector(settings); err != nil {
			log.Printf("headphone detector unavailable: %v", err)
		}
		if settings.Buttons.Enabled {
			if err := api.StartButtonManager(settings.Buttons); err != nil {
				log.Printf("gpio buttons unavailable, continuing without them: %v", err)
			}
		}
		if err := api.StartLEDManager(settings.Buttons); err != nil {
			log.Printf("button LEDs unavailable, continuing without them: %v", err)
		} else {
			_, _ = api.SetLEDBrightness(store.EffectiveIlluminationBrightnessAt(settings.Display, settings.Illumination, false, time.Now()))
		}
		if settings.Rotary.Enabled {
			if err := api.StartRotaryManager(settings.Rotary); err != nil {
				log.Printf("volume rotary unavailable, continuing without it: %v", err)
			}
		}
		if settings.Fan.Enabled {
			if err := api.StartFanManager(settings.Fan); err != nil {
				log.Printf("fan control unavailable, continuing without it: %v", err)
			}
		}
		// Readers are re-resolved by their stable identity, not by trusting a
		// possibly-stale /dev/input/eventN across this restart -- see docs
		// "RFID-Geräteidentität stabilisieren".
		if settings.RFID.Enabled {
			api.StartRFIDReaders(settings.RFID)
		}
		if err := api.StartInputs(); err != nil {
			log.Printf("free buttons or dials unavailable, continuing without them: %v", err)
		}
		if err := api.StartRemote(); err != nil {
			log.Printf("remote control unavailable, continuing without it: %v", err)
		}
		if err := api.StartPhoneStream(); err != nil {
			log.Printf("phone stream unavailable, continuing without it: %v", err)
		}
		startupMark("hardware-ready")
	}
	// TTS/Piper is deliberately not part of the interactive boot path.
	// On Pi-class hardware the manager/engine setup costs well over a second
	// of cold CPU/SD work. Let QML + the local HTTP API become usable first,
	// then initialise TTS. Headless/recovery boots still get TTS after a
	// bounded timeout if no UI_READY signal ever arrives.
	ttsInitDone := make(chan struct{})
	go func() {
		defer close(ttsInitDone)
		select {
		case <-api.UIReadySignal():
			log.Printf("tts: UI ready, starting deferred engine initialization")
		case <-time.After(10 * time.Second):
			log.Printf("tts: UI ready timeout, starting deferred engine initialization")
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			return
		}
		manager := newTTSManager(stateStore, cfg)
		startupMark("tts-manager-deferred-ready")
		if manager == nil {
			return
		}
		if ctx.Err() != nil {
			manager.Stop()
			return
		}
		if settings.TTS.Enabled && settings.TTS.VoiceID != "" {
			if _, ok, genErr := stateStore.CurrentTTSGeneration(); genErr == nil && !ok {
				if _, switchErr := manager.SwitchLanguage(context.Background(), tts.Config{
					Enabled: true, Language: settings.TTS.Language, VoiceID: settings.TTS.VoiceID, Provider: settings.TTS.Provider,
					ProviderRegion: settings.TTS.ProviderRegion, BackgroundCPUPercent: settings.TTS.BackgroundCPUPercent,
				}); switchErr != nil {
					log.Printf("tts: could not start initial cache generation: %v", switchErr)
				}
			}
			manager.Start()
		}
		api.SetRuntimeTTSManager(manager)
		if settings.TTS.Enabled && settings.TTS.VoiceID != "" {
			api.ScheduleAutomaticTTSPreRendering()
		}
	}()
	if secure, secureErr := server.NewHAV1Security(filepath.Join(filepath.Dir(cfg.DatabasePath), server.HomeAssistantIdentityDir)); secureErr == nil {
		api.HAV1 = secure
	} else {
		log.Printf("HA v1 security unavailable: %v", secureErr)
	}
	startupMark("ha-security-ready")
	handler := api.Handler()
	startupMark("handler-ready")
	additionalHosts, hostErr := stateStore.LoadAdditionalHostnames()
	if hostErr != nil {
		log.Printf("Ignoring invalid additional hostnames: %v", hostErr)
		additionalHosts = nil
	}
	publicCertificate := &certificate.Live{Path: certificate.LiveFile}
	if api.HAV1 != nil {
		if boxID, idErr := stateStore.GetOrCreateBoxID(); idErr == nil {
			if err := homeAssistantTLS(ctx, handler, api.HAV1, boxID, settings.SmartHome.HomeAssistantDiscovery == "enabled", publicCertificate, additionalHosts...); err != nil {
				log.Printf("HA v1 HTTPS disabled: %v", err)
			}
		}
	}
	startupMark("ha-tls-ready")
	go remoteclient.New(stateStore, handler).Run(ctx)
	// LAN HTTP and both HTTPS listeners enforce the configured Host policy.
	httpServer := &http.Server{Addr: cfg.Listen, Handler: server.RejectForeignHostsExcept(handler, publicCertificate.Allows, additionalHosts...), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	// Port 80 forwards to this listener: those requests are not local.
	httpServer.Handler, httpServer.ConnContext = server.MarkForwarded(httpServer.Handler), server.ForwardedConnContext
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		c, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err := httpServer.Shutdown(c); err != nil {
			_ = httpServer.Close()
		}
	}()
	go startHardware()
	go api.RunUSBMedia(ctx)
	startupPlaybackDone := make(chan struct{})
	go func() { defer close(startupPlaybackDone); api.RunStartupPlayback(ctx) }()
	startupMark("http-listen")
	// Startup audio is triggered by the native UI only after its first Home
	// payload is loaded. Keeping it out of the HTTP-listen path prevents a
	// boot jingle from firing while the splash/empty UI is still visible.
	log.Printf("MuPiBox %s: http://%s, backend=%s, folders=%d, database=%s", version, cfg.Listen, backend.Name(), len(lib.Folders), cfg.DatabasePath)
	err = httpServer.ListenAndServe()
	cancel()
	<-shutdownDone
	<-ttsInitDone
	<-hardwareDone
	<-startupPlaybackDone
	// Cancel and wait for any in-flight background content registration
	// (library rescan, language switch, rebuild, fill-missing) before the
	// deferred TTS manager stop and database close run below -- otherwise
	// those goroutines would keep writing to a store that is about to
	// disappear underneath them.
	api.Shutdown()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
func printTTSManifest() error {
	voices, err := manifest.Load()
	if err != nil {
		return err
	}
	for _, v := range manifest.Selectable(voices) {
		speaker := ""
		if v.SpeakerID != nil {
			speaker = fmt.Sprint(*v.SpeakerID)
		}
		fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			v.ID(), v.Language, v.VoiceFamily, v.Quality, v.Tier, v.ModelURL, v.ConfigURL, v.License, v.SourceURL, speaker, v.ModelID())
	}
	return nil
}

// newTTSManager builds the internal/tts.Manager used for the runtime
// server. It never returns an error: any failure (engine binary missing,
// cgroup delegation unavailable, ...) is logged and results in a nil
// manager, so a broken TTS setup can never stop MuPiBox from starting --
// the admin API and UI report the failure instead (see
// internal/server/tts_admin.go).
func configuredTTSVoicesDir(cfg config) string {
	if strings.TrimSpace(cfg.TTSVoicesDir) != "" {
		return cfg.TTSVoicesDir
	}
	return "/usr/local/share/mupibox-ng/voices"
}

func newTTSManager(stateStore *store.Store, cfg config) *tts.Manager {
	voicesDir := configuredTTSVoicesDir(cfg)
	if _, err := tts.SyncInstalledVoices(stateStore, voicesDir); err != nil {
		log.Printf("tts: voice sync failed, continuing without it: %v", err)
	}
	cacheDir := cfg.TTSCacheDir
	if cacheDir == "" {
		cacheDir = filepath.Join(filepath.Dir(cfg.DatabasePath), "tts")
	}
	cgroupPath, cgErr := tts.DetectOwnCgroupPath()
	if cgErr != nil {
		cgroupPath = ""
	}
	limiter := tts.NewAutoCPULimiter(cgroupPath, nil)
	pythonBin := cfg.TTSPiperPython
	if pythonBin == "" {
		pythonBin = "/usr/local/lib/mupibox-ng/piper-venv/bin/python3"
	}
	// One cache/queue manager serves both local Piper and online providers.
	// Routing stays provider-neutral: each persisted TTSVoice names the
	// concrete engine that renders it, so adding another online backend does
	// not create a second cache/state machine.
	engines := []tts.Engine{
		tts.NewAzureEngine(func() (tts.AzureCredentials, error) {
			settings, ok, err := stateStore.LoadBoxSettings()
			if err != nil {
				return tts.AzureCredentials{}, err
			}
			if !ok {
				return tts.AzureCredentials{}, errors.New("settings not initialized")
			}
			key, configured, err := stateStore.LoadTTSProviderAPIKey("azure")
			if err != nil {
				return tts.AzureCredentials{}, err
			}
			if !configured {
				return tts.AzureCredentials{}, errors.New("Azure Speech API key is not configured")
			}
			return tts.AzureCredentials{Region: settings.TTS.ProviderRegion, APIKey: key}, nil
		}, nil),
		tts.NewGoogleTranslateEngine(nil),
		tts.NewGoogleCloudEngine(func() (tts.GoogleCloudServiceAccount, error) {
			raw, configured, err := stateStore.LoadTTSProviderServiceAccount("google-cloud")
			if err != nil {
				return tts.GoogleCloudServiceAccount{}, err
			}
			if !configured {
				return tts.GoogleCloudServiceAccount{}, errors.New("Google Cloud TTS service account is not configured")
			}
			return tts.ParseGoogleCloudServiceAccount(raw)
		}, nil),
	}
	// WarmPiperEngine keeps one loaded local voice model resident across
	// renders. A broken/missing Piper install must not disable online TTS,
	// therefore it is optional inside the router rather than fatal here.
	piperEngine, err := tts.NewWarmPiperEngine(pythonBin, limiter, cacheDir, nil)
	if err != nil {
		log.Printf("tts: local Piper engine unavailable, online TTS remains available: %v", err)
	} else {
		engines = append(engines, piperEngine)
	}
	manager := tts.NewManager(stateStore, tts.NewRoutingEngine(engines...), cacheDir, tts.StaticSystemTexts{}, nil)
	if err := manager.Recover(); err != nil {
		log.Printf("tts: startup recovery failed: %v", err)
	}
	// A previous boot may have left proactive LOW/NORMAL work in the queue.
	// If automatic pre-rendering is currently disabled, do not resurrect that
	// backlog merely because the synthesis worker starts again. HIGH jobs are
	// interactive/system-critical and are deliberately preserved.
	if settings, ok, settingsErr := stateStore.LoadBoxSettings(); settingsErr != nil {
		log.Printf("tts: could not load startup pre-render policy: %v", settingsErr)
	} else if ok {
		if removed, cleanupErr := cleanupDisabledStartupTTSPreRendering(stateStore, settings); cleanupErr != nil {
			log.Printf("tts: could not cancel stale startup pre-render jobs: %v", cleanupErr)
		} else if removed > 0 {
			log.Printf("tts: pre-rendering disabled; removed %d stale background jobs", removed)
		}
	}
	return manager
}

func cleanupDisabledStartupTTSPreRendering(stateStore *store.Store, settings store.BoxSettings) (int64, error) {
	if stateStore == nil || (settings.TTS.Enabled && settings.TTS.PreRenderingEnabled) {
		return 0, nil
	}
	gen, hasGen, err := stateStore.CurrentTTSGeneration()
	if err != nil || !hasGen {
		return 0, err
	}
	return stateStore.CancelPendingTTSPreRenderJobs(gen.ID)
}

func syncTTSVoices(stateStore *store.Store, voicesDir string) error {
	report, err := tts.SyncInstalledVoices(stateStore, voicesDir)
	if err != nil {
		return err
	}
	log.Printf("tts voices synced: installed=%d missing=%d", len(report.Installed), len(report.Missing))
	for _, id := range report.Missing {
		log.Printf("tts voice not installed (model/config file missing): %s", id)
	}
	return nil
}

func storedWiFiProfileConfigs(profiles map[string]store.WiFiNetworkSettings) []connectivity.WiFiProfileConfig {
	result := make([]connectivity.WiFiProfileConfig, 0, len(profiles))
	for ssid, profile := range profiles {
		result = append(result, connectivity.WiFiProfileConfig{
			SSID: ssid, Mode: profile.Mode, Address: profile.Address,
			Gateway: profile.Gateway, DNS: append([]string(nil), profile.DNS...),
		})
	}
	return result
}

// settingsAfterNetworkChange waits while a network change is open: the previous
// configuration may be on its way back, and nothing here must get in between.
// It returns the settings that go with the outcome.
func settingsAfterNetworkChange(ctx context.Context, st *store.Store, manager *connectivity.Manager, current store.WiFiSettings) store.WiFiSettings {
	for unknown, waited := 0, false; ctx.Err() == nil; waited = true {
		open, err := server.SettleNetworkChange(ctx, st, manager)
		if err != nil && !open && !errors.Is(err, connectivity.ErrNetworkUnsupported) {
			// The agent may still be starting. Do not wait for it forever.
			if unknown++; unknown > 15 {
				log.Printf("Wi-Fi startup: last network change unknown: %v", err)
				break
			}
		} else if !open {
			break
		}
		if !waited {
			log.Print("Wi-Fi startup: waiting for the last network change")
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	if st != nil {
		if settings, ok, err := st.LoadBoxSettings(); err == nil && ok {
			return settings.WiFi
		}
	}
	return current
}

func prepareWiFiRoaming(ctx context.Context, manager *connectivity.Manager, settings store.WiFiSettings) {
	profiles := storedWiFiProfileConfigs(settings.Profiles)
	applyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	started := time.Now()
	err := manager.ApplyWiFiProfiles(applyCtx, profiles, settings.PowerSave)
	cancel()
	log.Printf("Wi-Fi startup: roaming profiles applied in %s (err=%v)", time.Since(started).Round(time.Millisecond), err)
	if err != nil {
		log.Printf("Wi-Fi roaming preparation failed: %v", err)
		return
	}
	// Also recover disabled saved networks when there are no custom IP profiles.
	syncCtx, syncCancel := context.WithTimeout(ctx, 10*time.Second)
	err = manager.SyncWiFiProfileIDs(syncCtx, "", profiles)
	syncCancel()
	if err != nil {
		log.Printf("Wi-Fi profile IDs could not be synced yet: %v", err)
	}
}

const preferredWiFiGrace = 30 * time.Second

func preferredWiFiTargets(adapters []connectivity.WiFiAdapter, primaryMAC, primaryInterface string) (preferred string, onboard string, preferredIsOnboard bool) {
	for _, adapter := range adapters {
		if adapter.Onboard && onboard == "" {
			onboard = adapter.Interface
		}
		if primaryMAC != "" && strings.EqualFold(adapter.MAC, primaryMAC) {
			preferred = adapter.Interface
			preferredIsOnboard = adapter.Onboard
		}
	}
	if preferred == "" && primaryInterface != "" {
		for _, adapter := range adapters {
			if adapter.Interface == primaryInterface {
				preferred = adapter.Interface
				preferredIsOnboard = adapter.Onboard
				break
			}
		}
	}
	return
}

// activeWiFiInterface is the adapter whose wpa_supplicant currently runs:
// the one preferred in the admin page, otherwise any adapter with a running
// supplicant (after a fallback to onboard Wi-Fi).
func activeWiFiInterface(manager *connectivity.Manager, settings store.WiFiSettings) string {
	adapters, err := manager.ListWiFiAdapters()
	if err != nil {
		return ""
	}
	preferred, _, _ := preferredWiFiTargets(adapters, settings.PrimaryMAC, settings.PrimaryInterface)
	for _, adapter := range adapters {
		if adapter.Interface == preferred && adapter.Managed {
			return preferred
		}
	}
	for _, adapter := range adapters {
		if adapter.Managed {
			return adapter.Interface
		}
	}
	return preferred
}

func currentWiFiSSIDOn(ctx context.Context, manager *connectivity.Manager, iface string) string {
	networks, err := manager.SavedWiFiNetworks(ctx, iface)
	if err != nil {
		return ""
	}
	for _, network := range networks {
		if network.Current {
			return network.SSID
		}
	}
	return ""
}

func staticWiFiProfileNeedsRepair(profile store.WiFiNetworkSettings, current connectivity.IPv4Config) bool {
	if profile.Mode != "static" {
		return false
	}
	return strings.TrimSpace(current.Address) != strings.TrimSpace(profile.Address) ||
		strings.TrimSpace(current.Gateway) != strings.TrimSpace(profile.Gateway)
}

func repairPreferredWiFiProfile(ctx context.Context, manager *connectivity.Manager, settings store.WiFiSettings, iface string) error {
	ssidCtx, ssidCancel := context.WithTimeout(ctx, 5*time.Second)
	ssid := currentWiFiSSIDOn(ssidCtx, manager, iface)
	ssidCancel()
	if ssid == "" {
		return nil
	}
	profile, ok := settings.Profiles[ssid]
	if !ok || profile.Mode != "static" {
		return nil
	}

	currentCtx, currentCancel := context.WithTimeout(ctx, 5*time.Second)
	current, err := manager.CurrentIPv4Config(currentCtx, iface)
	currentCancel()
	if err == nil && !staticWiFiProfileNeedsRepair(profile, current) {
		return nil
	}

	// A transient DietPi enable may have started DHCP before MuPiBox's
	// wpa-roam profile was ready. Apply the saved static profile to the live
	// interface once, then immediately restore the roaming config for future
	// SSID changes and boots.
	applyCtx, applyCancel := context.WithTimeout(ctx, 70*time.Second)
	err = manager.ApplyIPv4(applyCtx, connectivity.IPv4Config{
		Mode: "static", Interface: iface, Address: profile.Address,
		Gateway: profile.Gateway, DNS: append([]string(nil), profile.DNS...),
	})
	applyCancel()
	if err != nil {
		return fmt.Errorf("apply stored static profile for %q: %w", ssid, err)
	}

	profiles := storedWiFiProfileConfigs(settings.Profiles)
	restoreCtx, restoreCancel := context.WithTimeout(ctx, 20*time.Second)
	err = manager.ApplyWiFiProfiles(restoreCtx, profiles, settings.PowerSave)
	restoreCancel()
	if err != nil {
		return fmt.Errorf("restore Wi-Fi roaming profile after static repair: %w", err)
	}
	syncCtx, syncCancel := context.WithTimeout(ctx, 10*time.Second)
	err = manager.SyncWiFiProfileIDs(syncCtx, iface, profiles)
	syncCancel()
	if err != nil {
		return fmt.Errorf("sync Wi-Fi profile IDs after static repair: %w", err)
	}
	log.Printf("Wi-Fi startup: restored static profile %s on %s for SSID %q", profile.Address, iface, ssid)
	return nil
}

// preferredWiFiAppearWait bounds how long startup waits for the preferred
// adapter to register. A USB stick loads its driver and firmware after the
// backend starts (9 s into the kernel on a Pi 4, the backend asked at 8.4 s);
// giving up at once left the box on the weaker onboard Wi-Fi.
var preferredWiFiAppearWait = 30 * time.Second

func waitForPreferredWiFiAdapter(ctx context.Context, list func() ([]connectivity.WiFiAdapter, error), settings store.WiFiSettings, wait time.Duration) ([]connectivity.WiFiAdapter, error) {
	deadline := time.Now().Add(wait)
	for {
		adapters, err := list()
		if err != nil {
			return nil, err
		}
		if preferred, _, _ := preferredWiFiTargets(adapters, settings.PrimaryMAC, settings.PrimaryInterface); preferred != "" || !time.Now().Before(deadline) {
			return adapters, nil
		}
		select {
		case <-ctx.Done():
			return adapters, nil
		case <-time.After(time.Second):
		}
	}
}

func waitForPreferredWiFiPath(ctx context.Context, manager *connectivity.Manager, iface string) error {
	timer := time.NewTimer(preferredWiFiGrace)
	defer timer.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var last error
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		last = manager.CheckWiFiPath(probeCtx, iface)
		cancel()
		if last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		case <-timer.C:
			return fmt.Errorf("%s has no working path after %s: %w", iface, preferredWiFiGrace, last)
		}
	}
}

func enablePreferredWiFi(ctx context.Context, manager *connectivity.Manager, settings store.WiFiSettings, iface string) error {
	var last error
	for attempt := 1; attempt <= 2; attempt++ {
		enableCtx, cancel := context.WithTimeout(ctx, 95*time.Second)
		last = manager.SetWiFiAdapterState(enableCtx, iface, true, settings.PowerSave)
		cancel()
		if last == nil {
			break
		}
		log.Printf("Preferred Wi-Fi adapter %s enable attempt %d failed: %v", iface, attempt, last)
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(3 * time.Second):
			}
		}
	}
	if last != nil {
		return last
	}
	return waitForPreferredWiFiPath(ctx, manager, iface)
}

func keepPreferredWiFi(ctx context.Context, manager *connectivity.Manager, settings store.WiFiSettings) {
	adapters, err := waitForPreferredWiFiAdapter(ctx, manager.ListWiFiAdapters, settings, preferredWiFiAppearWait)
	if err != nil {
		log.Printf("Wi-Fi startup: adapters could not be listed: %v", err)
		return
	}
	preferred, onboard, preferredIsOnboard := preferredWiFiTargets(adapters, settings.PrimaryMAC, settings.PrimaryInterface)
	if preferred == "" {
		log.Printf("Wi-Fi startup: preferred adapter %s/%s not present after %s; leaving the current adapter", settings.PrimaryMAC, settings.PrimaryInterface, preferredWiFiAppearWait)
		return
	}

	// If more than one Wi-Fi adapter is still boot-enabled (for example after
	// an older fallback), never let two adapters consume the same per-SSID
	// static address. Bring the preferred adapter up temporarily via DHCP,
	// prove that path, then disable the others before restoring its static
	// profile. In the normal one-adapter case no DHCP detour is needed.
	otherWiFiEnabled := false
	for _, adapter := range adapters {
		if adapter.Interface != preferred && adapter.Enabled && !adapter.Additional {
			otherWiFiEnabled = true
			break
		}
	}
	log.Printf("Wi-Fi startup: preferred adapter %s, other adapter boot-enabled=%t", preferred, otherWiFiEnabled)
	if otherWiFiEnabled {
		dhcpCtx, dhcpCancel := context.WithTimeout(ctx, 75*time.Second)
		dhcpErr := manager.ApplyIPv4(dhcpCtx, connectivity.IPv4Config{Mode: "dhcp", Interface: preferred})
		dhcpCancel()
		if dhcpErr != nil {
			log.Printf("Preferred Wi-Fi adapter %s could not be prepared with temporary DHCP: %v", preferred, dhcpErr)
		}
	}

	activationCtx, activationCancel := context.WithTimeout(ctx, 180*time.Second)
	err = enablePreferredWiFi(activationCtx, manager, settings, preferred)
	activationCancel()
	if err == nil {
		switchCtx, switchCancel := context.WithTimeout(ctx, 125*time.Second)
		err = manager.SelectWiFiAdapter(switchCtx, preferred, settings.PowerSave)
		switchCancel()
		if err != nil {
			log.Printf("Preferred Wi-Fi adapter final selection failed: %v", err)
			return
		}

		repairCtx, repairCancel := context.WithTimeout(ctx, 120*time.Second)
		repairErr := repairPreferredWiFiProfile(repairCtx, manager, settings, preferred)
		repairCancel()
		if repairErr != nil {
			// Keep the proven DHCP path instead of falling back/locking the box
			// out; the saved static profile remains in settings and can be
			// retried on the next startup.
			log.Printf("Preferred Wi-Fi static profile repair failed; keeping working path: %v", repairErr)
		}
		return
	}

	if preferredIsOnboard || settings.DisableOnboard || onboard == "" || onboard == preferred {
		log.Printf("Preferred Wi-Fi adapter %s could not be restored: %v", preferred, err)
		return
	}
	log.Printf("Preferred Wi-Fi adapter %s could not be restored (%v); falling back to %s", preferred, err, onboard)
	fallbackCtx, fallbackCancel := context.WithTimeout(ctx, 125*time.Second)
	fallbackErr := manager.SelectWiFiAdapter(fallbackCtx, onboard, settings.PowerSave)
	fallbackCancel()
	if fallbackErr != nil {
		log.Printf("Onboard Wi-Fi fallback failed: %v", fallbackErr)
	}
}

// uiReadyMarkerPath lies in the RuntimeDirectory of mupibox-ng.service;
// scripts/wait-ui-ready.sh checks for the file.
const uiReadyMarkerPath = "/run/mupibox-ng/ui-ready"

func main() {
	// Every log line passes the credential/signed-URL redaction before it
	// reaches the journal (audit FINDING-013).
	log.SetOutput(logredact.NewWriter(os.Stderr))
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
