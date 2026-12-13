package main

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

// decodeConfig mirrors run()'s own decode+migrate sequence, so this test
// exercises exactly the code path a real config.json goes through.
func decodeConfig(t *testing.T, jsonText string) (config, error) {
	t.Helper()
	cfg := config{Listen: "127.0.0.1:8090", MusicDir: "./music", DatabasePath: "./var/mupibox.db", Backend: "mpv"}
	d := json.NewDecoder(bytes.NewReader([]byte(jsonText)))
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return config{}, err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		t.Fatal("test config must be a single JSON object")
	}
	cfg.migrate()
	return cfg, nil
}

func TestPlaybackAudioDeviceAlwaysUsesCentralPipeWireBus(t *testing.T) {
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Audio: store.AudioSettings{Device: "alsa/dmix:CARD=MAX98357A,DEV=0", StartupVolume: 30, MaxVolume: 100},
	})
	for _, enabled := range []bool{false, true} {
		settings.Providers.Spotify.Enabled = enabled
		for _, backend := range []string{"go-librespot", "soloist"} {
			settings.Providers.Spotify.PlaybackBackend = backend
			if got := playbackAudioDevice(settings); got != centralPipeWireDevice {
				t.Fatalf("enabled=%v backend=%s got %q want %q", enabled, backend, got, centralPipeWireDevice)
			}
		}
	}
}

func TestOldConfigWithDeprecatedTTSPiperBinaryFieldStillStarts(t *testing.T) {
	cfg, err := decodeConfig(t, `{
		"listen": "0.0.0.0:8090",
		"database_path": "/var/lib/mupibox-ng/mupibox.db",
		"music_dir": "/srv/mupibox/music",
		"backend": "mpv",
		"tts_piper_binary": "/usr/local/lib/mupibox-ng/piper/piper",
		"tts_voices_dir": "/usr/local/share/mupibox-ng/voices",
		"tts_cache_dir": "/var/lib/mupibox-ng/tts"
	}`)
	if err != nil {
		t.Fatalf("old config with the deprecated field must still decode: %v", err)
	}
	if cfg.TTSPiperPython != "/usr/local/lib/mupibox-ng/piper/piper" {
		t.Fatalf("expected the deprecated value migrated into TTSPiperPython, got %q", cfg.TTSPiperPython)
	}
}

func TestCurrentConfigWithTTSPiperPythonIsUnaffectedByMigration(t *testing.T) {
	cfg, err := decodeConfig(t, `{
		"listen": "0.0.0.0:8090",
		"database_path": "/var/lib/mupibox-ng/mupibox.db",
		"music_dir": "/srv/mupibox/music",
		"backend": "mpv",
		"tts_piper_python": "/usr/local/lib/mupibox-ng/piper-venv/bin/python3"
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TTSPiperPython != "/usr/local/lib/mupibox-ng/piper-venv/bin/python3" {
		t.Fatalf("current field must pass through unchanged, got %q", cfg.TTSPiperPython)
	}
	if cfg.TTSPiperBinaryDeprecated != "" {
		t.Fatalf("expected the deprecated field to stay empty, got %q", cfg.TTSPiperBinaryDeprecated)
	}
}

func TestCurrentFieldWinsIfBothOldAndNewArePresent(t *testing.T) {
	cfg, err := decodeConfig(t, `{
		"listen": "0.0.0.0:8090",
		"database_path": "/var/lib/mupibox-ng/mupibox.db",
		"music_dir": "/srv/mupibox/music",
		"backend": "mpv",
		"tts_piper_python": "/current/python3",
		"tts_piper_binary": "/old/piper"
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TTSPiperPython != "/current/python3" {
		t.Fatalf("the current field must win over the deprecated one, got %q", cfg.TTSPiperPython)
	}
}

func TestGenuineUnknownConfigFieldIsStillRejected(t *testing.T) {
	// A real typo/unsupported field must not be silently swallowed just
	// because we now tolerate one specific known-renamed field.
	_, err := decodeConfig(t, `{
		"listen": "0.0.0.0:8090",
		"database_path": "/var/lib/mupibox-ng/mupibox.db",
		"music_dir": "/srv/mupibox/music",
		"backend": "mpv",
		"tts_piper_pythn": "/typo/path"
	}`)
	if err == nil {
		t.Fatal("expected a genuine unknown field (typo) to be rejected")
	}
}

func TestPreferredWiFiTargetsUsesStableMAC(t *testing.T) {
	adapters := []connectivity.WiFiAdapter{
		{Interface: "wlonboard", MAC: "02:99:00:00:00:10", Onboard: true},
		{Interface: "wlx08beac135c05", MAC: "02:99:00:00:00:01"},
	}
	preferred, onboard, preferredIsOnboard := preferredWiFiTargets(adapters, "02:99:00:00:00:01", "stale")
	if preferred != "wlx08beac135c05" || onboard != "wlonboard" || preferredIsOnboard {
		t.Fatalf("unexpected targets: %q %q %v", preferred, onboard, preferredIsOnboard)
	}
}

func TestPreferredWiFiTargetsCanUseOnboardHint(t *testing.T) {
	adapters := []connectivity.WiFiAdapter{{Interface: "wlonboard", Onboard: true}}
	preferred, onboard, preferredIsOnboard := preferredWiFiTargets(adapters, "", "wlonboard")
	if preferred != "wlonboard" || onboard != "wlonboard" || !preferredIsOnboard {
		t.Fatalf("unexpected targets: %q %q %v", preferred, onboard, preferredIsOnboard)
	}
}

func TestStaticWiFiProfileRepairDetectsTransientDHCP(t *testing.T) {
	profile := store.WiFiNetworkSettings{
		Mode: "static", Address: "192.168.249.85/23", Gateway: "192.168.249.1",
		DNS: []string{"192.168.249.1"},
	}
	if !staticWiFiProfileNeedsRepair(profile, connectivity.IPv4Config{
		Address: "192.168.3.140/23", Gateway: "192.168.249.1",
	}) {
		t.Fatal("transient DHCP address must trigger restoration of the stored static profile")
	}
	if staticWiFiProfileNeedsRepair(profile, connectivity.IPv4Config{
		Address: "192.168.249.85/23", Gateway: "192.168.249.1",
	}) {
		t.Fatal("matching static address must not be reapplied")
	}
	profile.Mode = "dhcp"
	if staticWiFiProfileNeedsRepair(profile, connectivity.IPv4Config{
		Address: "192.168.3.140/23", Gateway: "192.168.249.1",
	}) {
		t.Fatal("DHCP profiles must never be treated as static repair candidates")
	}
}
