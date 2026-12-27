package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mupibox/internal/audio"
)

// systemSoundDir is a variable so tests can point it at a temporary directory.
var systemSoundDir = "/srv/mupibox/sounds"

const (
	maxSystemSoundUploadSize = 12 << 20
	shutdownSoundDrainGrace  = 500 * time.Millisecond
	defaultShutdownSoundID   = "shutdown_mupibox_chime"
)

type systemSoundAsset struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	File      string   `json:"-"`
	Events    []string `json:"events"`
	Author    string   `json:"author,omitempty"`
	License   string   `json:"license,omitempty"`
	SourceURL string   `json:"source_url,omitempty"`
	Custom    bool     `json:"custom,omitempty"`
}

type customSystemSoundMetadata struct {
	Name         string `json:"name"`
	Event        string `json:"event"`
	OriginalName string `json:"original_name,omitempty"`
}

var knownSystemSounds = map[string]systemSoundAsset{
	defaultAlarmSoundID: {
		ID: defaultAlarmSoundID, Name: "MuPiBox Morning Chime", Events: []string{"alarm"}, Author: "MuPiBox", License: "Project license",
	},
	defaultShutdownSoundID: {
		ID: defaultShutdownSoundID, Name: "MuPiBox Shutdown Chime", Events: []string{"shutdown"}, Author: "MuPiBox", License: "Project license",
	},
	"classic_startup": {
		ID: "classic_startup", Name: "MuPiBox Classic Startup", Events: []string{"startup"},
		Author: "Zeraora", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Zeraora/sounds/572773/",
	},
	"startup_retro_logo": {
		ID: "startup_retro_logo", Name: "Retro Audio Logo · cyberpunk/OS", Events: []string{"startup"},
		Author: "Breviceps", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Breviceps/sounds/564237/",
	},
	"startup_robot_awaken": {
		ID: "startup_robot_awaken", Name: "Robot Awakening · kurz & kräftig", Events: []string{"startup"},
		Author: "GammaGool", License: "CC0 1.0", SourceURL: "https://freesound.org/people/GammaGool/sounds/746988/",
	},
	"startup_soft_retro": {
		ID: "startup_soft_retro", Name: "Soft Retro Boot · freundlich", Events: []string{"startup"},
		Author: "xkeril", License: "CC0 1.0", SourceURL: "https://freesound.org/people/xkeril/sounds/827123/",
	},
	"startup_8bit_spaceship": {
		ID: "startup_8bit_spaceship", Name: "8-Bit Spaceship · retro", Events: []string{"startup"},
		Author: "JapanYoshiTheGamer", License: "CC0 1.0", SourceURL: "https://freesound.org/people/JapanYoshiTheGamer/sounds/361261/",
	},
	"startup_powerup_one": {
		ID: "startup_powerup_one", Name: "Power Up 1 · futuristisch", Events: []string{"startup"},
		Author: "Tissman", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Tissman/sounds/563586/",
	},
	"startup_powerup_two": {
		ID: "startup_powerup_two", Name: "Power Up 2 · futuristisch", Events: []string{"startup"},
		Author: "Tissman", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Tissman/sounds/563585/",
	},
	"startup_spacey": {
		ID: "startup_spacey", Name: "Spacey Power Up · sehr kurz", Events: []string{"startup"},
		Author: "GameAudio", License: "CC0 1.0", SourceURL: "https://freesound.org/people/GameAudio/sounds/220173/",
	},
	"startup_machine_powerup": {
		ID: "startup_machine_powerup", Name: "Machine Power Up · Sci-Fi", Events: []string{"startup"},
		Author: "michael_grinnell", License: "CC0 1.0", SourceURL: "https://freesound.org/people/michael_grinnell/sounds/512474/",
	},
	"startup_90s_os": {
		ID: "startup_90s_os", Name: "90s OS Startup · Jingle", Events: []string{"startup"},
		Author: "Johnmode", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Johnmode/sounds/818342/",
	},
	"startup_computer_music": {
		ID: "startup_computer_music", Name: "Computer Startup Music · klassisch", Events: []string{"startup"},
		Author: "Lumineve", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Lumineve/sounds/493700/",
	},
	"startup_console_logo": {
		ID: "startup_console_logo", Name: "Console Startup Logo · groß", Events: []string{"startup"},
		Author: "farzyno", License: "CC0 1.0", SourceURL: "https://freesound.org/people/farzyno/sounds/661296/",
	},
	"classic_shutdown": {
		ID: "classic_shutdown", Name: "MuPiBox Classic Shutdown", Events: []string{"shutdown"},
		Author: "Leszek_Szary", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Leszek_Szary/sounds/133283/",
	},
	"shutdown_tv": {
		ID: "shutdown_tv", Name: "TV Shutdown · sehr kurz", Events: []string{"shutdown"},
		Author: "LilMati", License: "CC0 1.0", SourceURL: "https://freesound.org/people/LilMati/sounds/523553/",
	},
	"shutdown_tv_off_short": {
		ID: "shutdown_tv_off_short", Name: "TV Off Short · CRT Snap", Events: []string{"shutdown"},
		Author: "snakebarney", License: "CC0 1.0", SourceURL: "https://freesound.org/people/snakebarney/sounds/138115/",
	},
	"shutdown_tv_off_vital": {
		ID: "shutdown_tv_off_vital", Name: "Turning TV Off · Electric Drop", Events: []string{"shutdown"},
		Author: "Cloud-10", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Cloud-10/sounds/648174/",
	},
	"shutdown_powerdown_short": {
		ID: "shutdown_powerdown_short", Name: "Powerdown · kurzer Synth Drop", Events: []string{"shutdown"},
		Author: "JustInvoke", License: "CC0 1.0", SourceURL: "https://freesound.org/people/JustInvoke/sounds/138488/",
	},
	"shutdown_scifi_device": {
		ID: "shutdown_scifi_device", Name: "Sci-Fi Device Off · markant", Events: []string{"shutdown"},
		Author: "squidge316", License: "CC0 1.0", SourceURL: "https://freesound.org/people/squidge316/sounds/443465/",
	},
	"shutdown_terminal": {
		ID: "shutdown_terminal", Name: "Terminal Switch Off · Retro Monitor", Events: []string{"shutdown"},
		Author: "LimitSnap_Creations", License: "CC0 1.0", SourceURL: "https://freesound.org/people/LimitSnap_Creations/sounds/395033/",
	},
	"shutdown_old_tv_radio": {
		ID: "shutdown_old_tv_radio", Name: "Old TV/Radio Switch · Vintage", Events: []string{"shutdown"},
		Author: "Kane53126", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Kane53126/sounds/257948/",
	},
	"shutdown_mng_powerdown": {
		ID: "shutdown_mng_powerdown", Name: "Mech Power Down · kompakt", Events: []string{"shutdown"},
		Author: "SergeyIonov", License: "CC0 1.0", SourceURL: "https://freesound.org/people/SergeyIonov/sounds/467405/",
	},
	"shutdown_machine_poweroff": {
		ID: "shutdown_machine_poweroff", Name: "Machine Power Off · Sci-Fi", Events: []string{"shutdown"},
		Author: "Skylar1146", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Skylar1146/sounds/395378/",
	},
	"shutdown_robotic": {
		ID: "shutdown_robotic", Name: "Robotic Shut Down · elektronisch", Events: []string{"shutdown"},
		Author: "Beetlemuse", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Beetlemuse/sounds/580085/",
	},
	"shutdown_generic_powerdown": {
		ID: "shutdown_generic_powerdown", Name: "Generic Power Down · Synth", Events: []string{"shutdown"},
		Author: "newagesoup", License: "CC0 1.0", SourceURL: "https://freesound.org/people/newagesoup/sounds/348249/",
	},
	"shutdown_tape": {
		ID: "shutdown_tape", Name: "Tape Machine Shutdown · Vintage", Events: []string{"shutdown"},
		Author: "marineiguana", License: "CC0 1.0", SourceURL: "https://freesound.org/people/marineiguana/sounds/264546/",
	},
	"classic_powerbutton": {
		ID: "classic_powerbutton", Name: "MuPiBox Classic Button", Events: []string{"button"},
		Author: "TheDweebMan", License: "CC0 1.0", SourceURL: "https://freesound.org/people/TheDweebMan/sounds/277215/",
	},
	"classic_lowbattery": {
		ID: "classic_lowbattery", Name: "MuPiBox Classic Low Battery", Events: []string{"battery"},
		Author: "Mattias \"Mattix\" Lahoud / LilMati", License: "CC0 1.0", SourceURL: "https://freesound.org/people/LilMati/sounds/445723/",
	},
	"battery_low_oyster": {
		ID: "battery_low_oyster", Name: "Low Battery · deutlich", Events: []string{"battery"},
		Author: "oysterqueen", License: "CC0 1.0", SourceURL: "https://freesound.org/people/oysterqueen/sounds/582986/",
	},
	"battery_alert_short": {
		ID: "battery_alert_short", Name: "Alert Short · kompakt", Events: []string{"battery"},
		Author: "Soundwarf", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Soundwarf/sounds/387533/",
	},
	"battery_8bit_alert": {
		ID: "battery_8bit_alert", Name: "8-Bit Alert · dringend", Events: []string{"battery"},
		Author: "SamsterBirdies", License: "CC0 1.0", SourceURL: "https://freesound.org/people/SamsterBirdies/sounds/371177/",
	},
	"battery_alert_bing": {
		ID: "battery_alert_bing", Name: "Alert Bing · freundlich", Events: []string{"battery"},
		Author: "philitup321", License: "CC0 1.0", SourceURL: "https://freesound.org/people/philitup321/sounds/204369/",
	},
	"battery_beep_ping": {
		ID: "battery_beep_ping", Name: "Beep Ping · klar", Events: []string{"battery"},
		Author: "qubodup", License: "CC0 1.0", SourceURL: "https://freesound.org/people/qubodup/sounds/238995/",
	},
	"battery_warning_modern": {
		ID: "battery_warning_modern", Name: "Modern Warning · UI", Events: []string{"battery"},
		Author: "Froey_", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Froey_/sounds/818442/",
	},
	"battery_hightech_alert": {
		ID: "battery_hightech_alert", Name: "High-Tech Alert · futuristisch", Events: []string{"battery"},
		Author: "Tissman", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Tissman/sounds/534819/",
	},
	"battery_notification": {
		ID: "battery_notification", Name: "Notification · weich", Events: []string{"battery"},
		Author: "Fupicat", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Fupicat/sounds/538149/",
	},
	"battery_error_beep": {
		ID: "battery_error_beep", Name: "Error Beep · markant", Events: []string{"battery"},
		Author: "TommasoMotteran", License: "CC0 1.0", SourceURL: "https://freesound.org/people/TommasoMotteran/sounds/859155/",
	},
	"button_normal_click": {
		ID: "button_normal_click", Name: "Normal Click · kurz & dezent", Events: []string{"button"},
		Author: "Breviceps", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Breviceps/sounds/448086/",
	},
	"button_trigger_switch": {
		ID: "button_trigger_switch", Name: "Trigger Switch · mechanisch", Events: []string{"button"},
		Author: "Breviceps", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Breviceps/sounds/457036/",
	},
	"button_pc_springy": {
		ID: "button_pc_springy", Name: "PC Power Button · federnd", Events: []string{"button"},
		Author: "ccovi", License: "CC0 1.0", SourceURL: "https://freesound.org/people/ccovi/sounds/718693/",
	},
	"button_phone_power": {
		ID: "button_phone_power", Name: "Phone Power Button · real", Events: []string{"button"},
		Author: "Sadiquecat", License: "CC0 1.0", SourceURL: "https://freesound.org/people/Sadiquecat/sounds/751902/",
	},
}

func systemSoundCatalog() []systemSoundAsset {
	entries, err := os.ReadDir(systemSoundDir)
	if err != nil {
		return []systemSoundAsset{}
	}
	out := make([]systemSoundAsset, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".wav" && ext != ".mp3" && ext != ".ogg" && ext != ".flac" {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ext)
		asset, known := knownSystemSounds[id]
		if !known {
			asset = systemSoundAsset{ID: id, Name: strings.ReplaceAll(id, "_", " "), License: "unknown", Events: []string{}}
			if strings.HasPrefix(id, "custom_") {
				if meta, metaErr := loadCustomSystemSoundMetadata(id); metaErr == nil && validSystemSoundEvent(meta.Event) {
					asset.Name = meta.Name
					asset.Events = []string{meta.Event}
					asset.Author = "Custom upload"
					asset.License = "User supplied"
					asset.Custom = true
				}
			}
		}
		asset.File = filepath.Join(systemSoundDir, entry.Name())
		out = append(out, asset)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func validSystemSoundEvent(event string) bool {
	switch event {
	case "button", "startup", "shutdown", "battery", "notification", "alarm":
		return true
	default:
		return false
	}
}

func customSystemSoundMetadataPath(id string) string {
	return filepath.Join(systemSoundDir, id+".json")
}

func loadCustomSystemSoundMetadata(id string) (customSystemSoundMetadata, error) {
	raw, err := os.ReadFile(customSystemSoundMetadataPath(id))
	if err != nil {
		return customSystemSoundMetadata{}, err
	}
	var meta customSystemSoundMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return customSystemSoundMetadata{}, err
	}
	meta.Name = strings.TrimSpace(meta.Name)
	meta.Event = strings.TrimSpace(meta.Event)
	if meta.Name == "" || !validSystemSoundEvent(meta.Event) {
		return customSystemSoundMetadata{}, errors.New("invalid custom system sound metadata")
	}
	return meta, nil
}

func supportedSystemSoundExtension(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".wav", ".mp3", ".ogg", ".flac":
		return strings.ToLower(filepath.Ext(name))
	default:
		return ""
	}
}

func validSystemSoundMagic(raw []byte, ext string) bool {
	switch ext {
	case ".wav":
		return len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WAVE"
	case ".ogg":
		return len(raw) >= 4 && string(raw[:4]) == "OggS"
	case ".flac":
		return len(raw) >= 4 && string(raw[:4]) == "fLaC"
	case ".mp3":
		return len(raw) >= 3 && (string(raw[:3]) == "ID3" || (raw[0] == 0xff && raw[1]&0xe0 == 0xe0))
	default:
		return false
	}
}

func safeCustomSystemSoundName(name, fallback string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = strings.TrimSpace(strings.TrimSuffix(filepath.Base(fallback), filepath.Ext(fallback)))
	}
	name = strings.Join(strings.Fields(name), " ")
	runes := []rune(name)
	if len(runes) > 80 {
		runes = runes[:80]
	}
	name = strings.TrimSpace(string(runes))
	if name == "" {
		return "Custom sound"
	}
	return name
}

func resolveSystemSound(id string) (systemSoundAsset, error) {
	for _, asset := range systemSoundCatalog() {
		if asset.ID == id {
			return asset, nil
		}
	}
	return systemSoundAsset{}, fmt.Errorf("system sound %q is not installed", id)
}

func resolveSystemSoundForEvent(id, event string) (systemSoundAsset, error) {
	asset, err := resolveSystemSound(id)
	if err != nil {
		return systemSoundAsset{}, err
	}
	for _, allowed := range asset.Events {
		if allowed == event {
			return asset, nil
		}
	}
	return systemSoundAsset{}, fmt.Errorf("system sound %q is not assigned to %s", id, event)
}

// errSystemSoundSuperseded is returned for any non-shutdown sound requested
// after an orderly shutdown/reboot claimed the player.
var errSystemSoundSuperseded = errors.New("system sound superseded by shutdown sound")

type systemSoundPlayer struct {
	mu      sync.Mutex
	current *exec.Cmd
	// shutdownClaimed is checked under mu in the same critical section that
	// kills the running clip, so a late startup/button/battery/preview sound
	// can never interrupt the shutdown sound (no check-then-act window).
	shutdownClaimed bool
}

func (p *systemSoundPlayer) claimShutdown(claimed bool) {
	p.mu.Lock()
	p.shutdownClaimed = claimed
	p.mu.Unlock()
}

func systemSoundCommandForDevice(ctx context.Context, path string, volume int, device string) *exec.Cmd {
	if volume < 0 {
		volume = 0
	}
	if volume > 100 {
		volume = 100
	}
	device = strings.TrimSpace(device)
	if device == "" {
		device = "pipewire/mupibox_audio_bus"
	}
	cmd := exec.CommandContext(ctx, "mpv",
		"--no-config",
		"--no-video",
		"--no-terminal",
		"--input-default-bindings=no",
		"--really-quiet",
		"--audio-device="+device,
		audio.FloatOutput,
		fmt.Sprintf("--volume=%d", volume),
		"--", path,
	)
	cmd.Env = os.Environ()
	return cmd
}

func systemSoundCommand(ctx context.Context, path string, volume int) *exec.Cmd {
	// Normal system sounds deliberately use the same central PipeWire bus as
	// every media provider. Phase 20's hardware test is the only path that may
	// address a detected device directly before it is persisted.
	return systemSoundCommandForDevice(ctx, path, volume, "pipewire/mupibox_audio_bus")
}

func (p *systemSoundPlayer) startOnDevice(ctx context.Context, asset systemSoundAsset, volume int, wait bool, device string) error {
	return p.launch(ctx, asset, volume, wait, device, false)
}

func (p *systemSoundPlayer) launch(ctx context.Context, asset systemSoundAsset, volume int, wait bool, device string, shutdown bool) error {
	p.mu.Lock()
	if p.shutdownClaimed && !shutdown {
		p.mu.Unlock()
		return errSystemSoundSuperseded
	}
	if p.current != nil && p.current.Process != nil {
		_ = p.current.Process.Kill()
	}
	cmd := systemSoundCommandForDevice(ctx, asset.File, volume, device)
	if err := cmd.Start(); err != nil {
		p.mu.Unlock()
		return err
	}
	p.current = cmd
	p.mu.Unlock()

	finish := func() error {
		err := cmd.Wait()
		p.mu.Lock()
		if p.current == cmd {
			p.current = nil
		}
		p.mu.Unlock()
		return err
	}
	if wait {
		return finish()
	}
	go func() {
		if err := finish(); err != nil && ctx.Err() == nil {
			log.Printf("system sound %s failed: %v", asset.ID, err)
		}
	}()
	return nil
}

func (p *systemSoundPlayer) start(ctx context.Context, asset systemSoundAsset, volume int, wait bool) error {
	return p.startOnDevice(ctx, asset, volume, wait, "pipewire/mupibox_audio_bus")
}

func (a *API) systemSoundPlayer() *systemSoundPlayer {
	a.systemSoundInit.Do(func() {
		a.systemSoundRuntime = &systemSoundPlayer{}
	})
	return a.systemSoundRuntime
}

func (a *API) configuredSystemSound(kind string) (systemSoundAsset, bool, error) {
	if a.Store == nil {
		return systemSoundAsset{}, false, errors.New("persistent store unavailable")
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		if err == nil {
			err = errors.New("settings are not initialized")
		}
		return systemSoundAsset{}, false, err
	}
	var id string
	var enabled bool
	switch kind {
	case "startup":
		id, enabled = settings.Audio.StartSoundID, settings.Audio.StartSoundEnabled
	case "shutdown":
		id, enabled = settings.Audio.ShutdownSoundID, settings.Audio.ShutdownSoundEnabled
	case "button":
		id, enabled = settings.Audio.ButtonSoundID, settings.Audio.ButtonSoundEnabled
	case "battery":
		id, enabled = settings.MuPiHAT.BatteryWarningSoundID, settings.MuPiHAT.BatteryWarningEnabled
	default:
		return systemSoundAsset{}, false, fmt.Errorf("unknown system sound event %q", kind)
	}
	if !enabled {
		return systemSoundAsset{}, false, nil
	}
	asset, err := resolveSystemSoundForEvent(id, kind)
	if err != nil && kind == "shutdown" && id != defaultShutdownSoundID {
		log.Printf("shutdown sound %q unavailable, using bundled fallback %q", id, defaultShutdownSoundID)
		asset, err = resolveSystemSoundForEvent(defaultShutdownSoundID, kind)
	}
	return asset, true, err
}

func (a *API) PlayConfiguredSystemSound(kind string) error {
	// Once an orderly shutdown/reboot has claimed the sound player, no lower-
	// priority startup/button/battery sound may interrupt the shutdown clip.
	// The player normally replaces the current short sound, which is useful for
	// UI feedback but wrong during the final power transition.
	if kind != "shutdown" && a.shutdownSoundPlayed.Load() {
		return nil
	}
	asset, enabled, err := a.configuredSystemSound(kind)
	if err != nil || !enabled {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := a.systemSoundPlayer().start(ctx, asset, a.currentBoxVolume(), false); err != nil {
		cancel()
		if errors.Is(err, errSystemSoundSuperseded) {
			return nil
		}
		return err
	}
	go func() {
		<-ctx.Done()
		cancel()
	}()
	return nil
}

func (a *API) playConfiguredSystemSoundBlocking(kind string, timeout time.Duration) (bool, error) {
	asset, enabled, err := a.configuredSystemSound(kind)
	if err != nil || !enabled {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if kind == "shutdown" {
		log.Printf("MUPIBOX_SHUTDOWN_SOUND_START id=%s", asset.ID)
	}
	volume := a.currentBoxVolume()
	if kind == "shutdown" {
		volume = a.shutdownSoundVolume()
	}
	if err := a.systemSoundPlayer().launch(ctx, asset, volume, true, "pipewire/mupibox_audio_bus", kind == "shutdown"); err != nil {
		if kind == "shutdown" && ctx.Err() != nil {
			// A clip that outlives its bound was killed on purpose. It still
			// counts as played: retrying would only delay the power transition
			// by another full timeout (admin path + systemd guard).
			log.Printf("MUPIBOX_SHUTDOWN_SOUND_TIMEOUT id=%s after %s", asset.ID, timeout)
			return true, nil
		}
		return false, err
	}
	if kind == "shutdown" {
		log.Printf("MUPIBOX_SHUTDOWN_SOUND_DONE id=%s", asset.ID)
	}
	return true, nil
}

func (a *API) PlayConfiguredSystemSoundBlocking(kind string, timeout time.Duration) error {
	_, err := a.playConfiguredSystemSoundBlocking(kind, timeout)
	return err
}

// PlayShutdownSoundOnceBlocking serializes every orderly power transition
// through the same shutdown sound. Admin shutdown/reboot, low-battery
// protection and the systemd guard may all reach this method; only the first
// successful caller plays the clip. This prevents duplicate playback while
// still letting the systemd guard cover GPIO/logind/manual power paths.
func (a *API) PlayShutdownSoundOnceBlocking(timeout time.Duration) error {
	return a.withShutdownSoundGuard(func() (bool, error) {
		return a.playConfiguredSystemSoundBlocking("shutdown", timeout)
	})
}

// Long-press feedback is deliberately short and starts at recognition, not
// on the key-down event. Respect both sound switches and the box volume.
// The same default chime serves as the fallback and is never played twice.
func (a *API) PlayLongPressShutdownSoundOnceBlocking(timeout time.Duration) error {
	return a.withShutdownSoundGuard(func() (bool, error) {
		settings := a.standbySettings()
		if !settings.Audio.ButtonSoundEnabled && !settings.Audio.ShutdownSoundEnabled {
			return false, nil
		}
		cue, cueErr := resolveSystemSoundForEvent(defaultShutdownSoundID, "shutdown")
		played := false
		if cueErr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			cueErr = a.systemSoundPlayer().launch(ctx, cue, a.shutdownSoundVolume(), true, "pipewire/mupibox_audio_bus", true)
			cancel()
			played = cueErr == nil
		}
		if cueErr != nil {
			log.Printf("long-press shutdown cue failed: %v", cueErr)
		}
		if settings.Audio.ShutdownSoundEnabled {
			asset, enabled, err := a.configuredSystemSound("shutdown")
			if err != nil || !enabled {
				return played, err
			}
			if !played || asset.ID != defaultShutdownSoundID {
				customPlayed, err := a.playConfiguredSystemSoundBlocking("shutdown", timeout)
				return played || customPlayed, err
			}
		}
		return played, cueErr
	})
}

// shutdownSoundVolume plays the shutdown sound no louder than the startup
// sound: at the box volume, capped at the configured startup volume. A child
// who listened at the maximum no longer gets a loud shutdown clip, and a
// quieter current volume still wins (classic #72).
func (a *API) shutdownSoundVolume() int {
	volume := a.currentBoxVolume()
	if a == nil || a.Store == nil {
		return volume
	}
	if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok && settings.Audio.StartupVolume > 0 && settings.Audio.StartupVolume < volume {
		return settings.Audio.StartupVolume
	}
	return volume
}

func (a *API) withShutdownSoundGuard(play func() (bool, error)) error {
	if !a.shutdownSoundPlayed.CompareAndSwap(false, true) {
		return nil
	}
	a.systemSoundPlayer().claimShutdown(true)
	played, err := play()
	if err != nil {
		waitForShutdownAudioDrain(played)
		// A transient failure before the actual poweroff should not suppress the
		// later systemd guard attempt.
		a.resetShutdownSoundGuard()
		return err
	}
	waitForShutdownAudioDrain(played)
	return nil
}

func waitForShutdownAudioDrain(played bool) {
	if !played {
		return
	}
	// mpv has finished decoding and handed the final samples to PipeWire,
	// but the central audio graph / hardware can still have a small tail
	// buffered. Keep the graph alive for that tail before systemd starts
	// tearing down the backend and audio services. Disabled shutdown sounds
	// deliberately skip this grace period, preserving the fast path.
	time.Sleep(shutdownSoundDrainGrace)
}

func (a *API) resetShutdownSoundGuard() {
	a.systemSoundPlayer().claimShutdown(false)
	a.shutdownSoundPlayed.Store(false)
}

func (a *API) playStartupSoundAfterUIReady() bool {
	started := false
	a.startupSoundOnce.Do(func() {
		started = true
		go func() {
			if err := a.PlayConfiguredSystemSound("startup"); err != nil {
				log.Printf("startup sound unavailable after UI ready, continuing: %v", err)
			}
		}()
	})
	return started
}

func (a *API) registerSystemSoundRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ui/system-sound/startup-ready", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("startup sound ready marker is local-only"))
			return
		}
		if a.playStartupSoundAfterUIReady() {
			log.Printf("MUPIBOX_STARTUP_SOUND_READY")
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/internal/system-sound/shutdown-blocking", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("shutdown sound guard is local-only"))
			return
		}
		if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/admin/system-sounds", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, map[string]any{"sounds": systemSoundCatalog()})
	})
	mux.HandleFunc("POST /api/admin/system-sounds/upload", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxSystemSoundUploadSize+1024*1024)
		if err := r.ParseMultipartForm(maxSystemSoundUploadSize); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid system sound upload"))
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		event := strings.TrimSpace(r.FormValue("event"))
		if !validSystemSoundEvent(event) {
			problem(w, http.StatusBadRequest, errors.New("event must be button, startup, shutdown, battery or notification"))
			return
		}
		file, header, err := r.FormFile("sound")
		if err != nil {
			problem(w, http.StatusBadRequest, errors.New("sound file is missing"))
			return
		}
		defer file.Close()
		ext := supportedSystemSoundExtension(header.Filename)
		if ext == "" {
			problem(w, http.StatusBadRequest, errors.New("sound must be WAV, MP3, OGG or FLAC"))
			return
		}
		raw, err := io.ReadAll(io.LimitReader(file, maxSystemSoundUploadSize+1))
		if err != nil || len(raw) == 0 || len(raw) > maxSystemSoundUploadSize {
			problem(w, http.StatusBadRequest, errors.New("sound file is empty or too large"))
			return
		}
		if !validSystemSoundMagic(raw, ext) {
			problem(w, http.StatusBadRequest, errors.New("sound file content does not match its format"))
			return
		}
		if err := os.MkdirAll(systemSoundDir, 0775); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		sum := sha256.Sum256(raw)
		id := fmt.Sprintf("custom_%s_%x", event, sum[:6])
		name := safeCustomSystemSoundName(r.FormValue("name"), header.Filename)
		path := filepath.Join(systemSoundDir, id+ext)
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, raw, 0664); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			problem(w, http.StatusInternalServerError, err)
			return
		}
		meta := customSystemSoundMetadata{Name: name, Event: event, OriginalName: filepath.Base(header.Filename)}
		metaRaw, _ := json.MarshalIndent(meta, "", "  ")
		metaPath := customSystemSoundMetadataPath(id)
		metaTmp := metaPath + ".tmp"
		if err := os.WriteFile(metaTmp, metaRaw, 0664); err != nil {
			_ = os.Remove(path)
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if err := os.Rename(metaTmp, metaPath); err != nil {
			_ = os.Remove(path)
			_ = os.Remove(metaTmp)
			problem(w, http.StatusInternalServerError, err)
			return
		}
		asset, err := resolveSystemSound(id)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusCreated, map[string]any{"sound": asset})
	})
	mux.HandleFunc("DELETE /api/admin/system-sounds/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.PathValue("id"))
		asset, err := resolveSystemSound(id)
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		if !asset.Custom {
			problem(w, http.StatusForbidden, errors.New("built-in system sounds cannot be deleted"))
			return
		}
		if err := os.Remove(asset.File); err != nil && !errors.Is(err, os.ErrNotExist) {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		_ = os.Remove(customSystemSoundMetadataPath(id))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/admin/system-sounds/preview", func(w http.ResponseWriter, r *http.Request) {
		if a.shutdownSoundPlayed.Load() {
			problem(w, http.StatusConflict, errors.New("shutdown sound has priority during power transition"))
			return
		}
		var input struct {
			ID string `json:"id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		asset, err := resolveSystemSound(strings.TrimSpace(input.ID))
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := a.systemSoundPlayer().start(ctx, asset, a.currentBoxVolume(), false); err != nil {
			cancel()
			if errors.Is(err, errSystemSoundSuperseded) {
				problem(w, http.StatusConflict, errors.New("shutdown sound has priority during power transition"))
				return
			}
			problem(w, http.StatusBadGateway, err)
			return
		}
		go func() {
			<-ctx.Done()
			cancel()
		}()
		jsonResponse(w, http.StatusAccepted, map[string]any{"playing": true, "id": asset.ID})
	})
	mux.HandleFunc("POST /api/ui/system-sound/button", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("button sound is local-only"))
			return
		}
		a.lastButtonSoundMu.Lock()
		if time.Since(a.lastButtonSoundAt) < 45*time.Millisecond {
			a.lastButtonSoundMu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		a.lastButtonSoundAt = time.Now()
		a.lastButtonSoundMu.Unlock()
		if err := a.PlayConfiguredSystemSound("button"); err != nil {
			if strings.Contains(err.Error(), "not installed") {
				problem(w, http.StatusNotFound, err)
				return
			}
			log.Printf("button sound: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
