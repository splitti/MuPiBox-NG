package main

import (
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestARM64Build(t *testing.T) {
	if testing.Short() {
		t.Skip("cross build skipped in short mode")
	}
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(t.TempDir(), "mupibox-arm64"), ".")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=arm64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ARM64 build: %v\n%s", err, out)
	}
}

func TestQtQuickSourceHasNoObjectSeparators(t *testing.T) {
	mainSource, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "Main.qml"))
	if err != nil {
		t.Fatal(err)
	}
	appSource, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "App.qml"))
	if err != nil {
		t.Fatal(err)
	}
	updateSource, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "Update.qml"))
	if err != nil {
		t.Fatal(err)
	}
	invalid := regexp.MustCompile(`}\s*;\s*[A-Z][A-Za-z0-9_]*\s*\{`)
	for name, source := range map[string][]byte{"Main.qml": mainSource, "App.qml": appSource, "Update.qml": updateSource} {
		if match := invalid.Find(source); match != nil {
			t.Fatalf("%s: invalid semicolon between QML objects: %q", name, match)
		}
		if strings.Count(string(source), "{") != strings.Count(string(source), "}") {
			t.Fatalf("%s: unbalanced QML braces", name)
		}
	}
	source := append(append([]byte{}, mainSource...), appSource...)
	font, err := os.Stat(filepath.Join("..", "..", "ui", "qtquick", "assets", "PressStart2P-Regular.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	if font.Size() < 10000 {
		t.Fatalf("bundled retro font is unexpectedly small: %d bytes", font.Size())
	}
	text := string(source)
	// Phase 11 licensing audit: Qt Quick Virtual Keyboard is GPLv3-only in
	// the open-source Qt edition (no LGPL option) -- replaced with
	// MuPiBox's own MupiKeyboard.qml component so MuPiBox-NG's own code
	// can stay Apache-2.0. See docs/claude/local-ai.md / ROADMAP.md.
	if strings.Contains(text, "import QtQuick.VirtualKeyboard") || strings.Contains(text, "InputPanel {") {
		t.Fatal("GPLv3-only Qt virtual keyboard must not be wired into the touchscreen UI")
	}
	if !strings.Contains(text, "MupiKeyboard {") {
		t.Fatal("MuPiBox's own on-screen keyboard is not wired into the touchscreen UI")
	}
	if strings.Contains(text, "wifiKeyboardRows") || strings.Contains(text, "adminHintVisible") {
		t.Fatal("legacy touchscreen keyboard or device admin overlay is still present")
	}
	keyboardComponent, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "MupiKeyboard.qml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(keyboardComponent), "import QtQuick.VirtualKeyboard") || strings.Contains(string(keyboardComponent), "InputPanel {") {
		t.Fatal("MupiKeyboard.qml must not use the GPLv3-only Qt virtual keyboard")
	}
	service, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ui.service"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(service), "QT_IM_MODULE=qtvirtualkeyboard") {
		t.Fatal("Qt virtual keyboard input method must not be enabled in the UI service")
	}
	if !strings.Contains(string(service), "ExecCondition=/opt/mupibox-release/current/scripts/wait-drm-ready.sh") ||
		strings.Contains(string(service), "ExecStartPre=/opt/mupibox-release/current/scripts/wait-drm-ready.sh") {
		t.Fatal("touchscreen UI must skip headless systems via the DRM ExecCondition instead of entering a restart loop")
	}
	if !strings.Contains(string(service), "RuntimeDirectory=mupibox-ui") ||
		!strings.Contains(string(service), "RuntimeDirectoryMode=0750") {
		t.Fatal("touchscreen UI must own a private runtime directory for native screenshot capture")
	}
	appText := string(appSource)
	for _, required := range []string{
		`property string appBackgroundSource`,
		`id: appBackgroundImage`,
		`/api/background/`,
		`app_background_source`,
		`app_background_adjustment`,
		`property var customThemeSettings`,
		`ThemeDefs.resolve(themeName, customThemeSettings)`,
		`custom_theme`,
	} {
		if !strings.Contains(appText, required) {
			t.Fatalf("box-wide application background wiring missing %q", required)
		}
	}
	themeDefs, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "ThemeDefs.js"))
	if err != nil {
		t.Fatal(err)
	}
	themeDefsText := string(themeDefs)
	for _, required := range []string{"function customTheme", "customFonts", `id === "custom"`} {
		if !strings.Contains(themeDefsText, required) {
			t.Fatalf("custom theme resolver missing %q", required)
		}
	}
	for _, required := range []string{
		`grabToImage(function(result)`,
		`data.screenshot_generation`,
		`saveToFile("/run/mupibox-ui/screenshot.png")`,
		`/api/ui/screenshot-ready`,
		`generation < screenshotRequestedGeneration`,
	} {
		if !strings.Contains(appText, required) {
			t.Fatalf("native touchscreen screenshot handshake missing %q", required)
		}
	}
	systemAdmin, err := os.ReadFile(filepath.Join("..", "..", "internal", "server", "system_admin.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(systemAdmin), "a.captureTouchscreenScreenshot(ctx)") ||
		strings.Contains(string(systemAdmin), "a.Connectivity.CaptureScreenshot(ctx)") {
		t.Fatal("Admin screenshot must use the native QML capture path instead of ffmpeg/kmsgrab")
	}
	waitDRM, err := os.ReadFile(filepath.Join("..", "..", "scripts", "wait-drm-ready.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(waitDRM), "skipping touchscreen UI") || !strings.Contains(string(waitDRM), "exit 1") ||
		!strings.Contains(string(waitDRM), "$c/status") || !strings.Contains(string(waitDRM), "connected") {
		t.Fatal("DRM readiness condition must require a connected display and fail cleanly on headless systems")
	}
	backendService, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ng.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(backendService), "PrivateTmp=false") || strings.Contains(string(backendService), "PrivateTmp=true") {
		t.Fatal("backend PrivateTmp isolation breaks wpa_cli reply sockets")
	}
	if !strings.Contains(string(backendService), "ReadWritePaths=/tmp") {
		t.Fatal("backend must allow wpa_cli to create its shared /tmp reply socket")
	}
	if !strings.Contains(string(backendService), "-/srv/mupibox/sounds") {
		t.Fatal("backend must tolerate a missing system-sound directory during upgrades from releases that predate system sounds")
	}

	agentService, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-system-agent.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(agentService), "RuntimeDirectory=mupibox-system-agent") || !strings.Contains(string(agentService), "CapabilityBoundingSet=") {
		t.Fatal("restricted system agent service is incomplete")
	}
	if !strings.Contains(string(agentService), "ProtectSystem=strict") {
		t.Fatal("long-running system agent must keep ProtectSystem=strict")
	}
	for _, line := range strings.Split(string(agentService), "\n") {
		if !strings.HasPrefix(line, "ReadWritePaths=") {
			continue
		}
		for _, path := range strings.Fields(strings.TrimPrefix(line, "ReadWritePaths=")) {
			if path == "/etc" {
				t.Fatal("long-running system agent must not receive broad /etc write access; system password changes use a transient unit")
			}
		}
	}
	if !strings.Contains(string(agentService), "-/run/samba") {
		t.Fatal("system agent must tolerate a missing Samba runtime directory on fresh installs")
	}
	if !strings.Contains(string(agentService), "/var/lib/mupibox-ng/updates") {
		t.Fatal("system agent must be able to write the narrow update handoff directory under ProtectSystem=strict")
	}
	if !strings.Contains(string(agentService), "CAP_SYS_ADMIN") || !strings.Contains(string(agentService), "/srv/mupibox") {
		t.Fatal("system agent must retain the narrow DRM capability and screencast output path")
	}
	agentSource, err := os.ReadFile(filepath.Join("..", "..", "cmd", "mupibox-system-agent", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	agentText := string(agentSource)
	if !strings.Contains(agentText, "privilegedSystemctl = runPrivilegedSystemctl") ||
		!strings.Contains(agentText, "privilegedSystemctl(ctx, args...)") ||
		!strings.Contains(agentText, "return ensureUnitsEnabled(ctx, units, true)") {
		t.Fatal("Samba enable/disable must run systemctl outside the ProtectSystem=strict filesystem sandbox")
	}
	accountSource, err := os.ReadFile(filepath.Join("..", "..", "cmd", "mupibox-system-agent", "system_accounts.go"))
	if err != nil {
		t.Fatal(err)
	}
	accountText := string(accountSource)
	if !strings.Contains(accountText, `runCommandInput(ctx, input, "systemd-run"`) || !strings.Contains(accountText, `--property=ReadWritePaths=/etc`) {
		t.Fatal("Linux password changes must use a narrow transient unit instead of weakening the long-running system agent sandbox")
	}
	syncSystemd, err := os.ReadFile(filepath.Join("..", "..", "scripts", "sync-runtime-systemd.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(syncSystemd), "systemctl try-restart mupibox-system-agent.service") {
		t.Fatal("post-update systemd sync must restart the system agent so new sandbox permissions take effect")
	}
	for _, path := range [][]string{
		{"..", "..", "scripts", "install-from-release.sh"},
		{"..", "..", "scripts", "run-artifact-update.sh"},
	} {
		raw, readErr := os.ReadFile(filepath.Join(path...))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !strings.Contains(string(raw), "0770") {
			t.Fatalf("%s must keep the updater handoff directory group-writable", filepath.Join(path...))
		}
	}
	wireplumberService, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-wireplumber.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wireplumberService), "ExecStartPost=/opt/mupibox-release/current/scripts/check-wireplumber-audio.sh") ||
		!strings.Contains(string(wireplumberService), "Restart=on-failure") {
		t.Fatal("WirePlumber must validate its first ALSA probe via check-wireplumber-audio.sh and self-heal through Restart=on-failure")
	}
	// Without this rule a paired phone plays past the volume limit and every
	// lock, so it must be in the package and in the folder the service reads.
	const phoneRule = "deploy/wireplumber/wireplumber.conf.d/50-mupibox-phone.conf"
	if !strings.Contains(string(wireplumberService), "Environment=WIREPLUMBER_CONFIG_DIR=/opt/mupibox-release/current/deploy/wireplumber:/etc/wireplumber:/usr/share/wireplumber\n") {
		t.Fatal("WirePlumber does not read the rules of the release")
	}
	rule, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(phoneRule)))
	if err != nil || !strings.Contains(string(rule), "~bluez_input.*") || !strings.Contains(string(rule), "node.autoconnect = false") {
		t.Fatalf("the rule for phones is missing: %v", err)
	}
	inventory, err := os.ReadFile(filepath.Join("..", "..", "release", "runtime-inputs.json"))
	if err != nil || !strings.Contains(string(inventory), `"`+phoneRule+`"`) {
		t.Fatalf("the rule for phones is not packaged: %v", err)
	}
	wireplumberCheck, err := os.ReadFile(filepath.Join("..", "..", "scripts", "check-wireplumber-audio.sh"))
	if err != nil {
		t.Fatal(err)
	}
	wpCheck := string(wireplumberCheck)
	// The 2026-11-03 ALSA recovery also covers I2S and USB devices, not
	// only bcm2835. Never modify volume/mute while checking for sinks.
	if !strings.Contains(wpCheck, "has_sink()") ||
		!strings.Contains(wpCheck, "non_hdmi_cards") ||
		!strings.Contains(wpCheck, "selected_target") ||
		!strings.Contains(wpCheck, "retry_limit") ||
		!strings.Contains(wpCheck, "exit 75") ||
		strings.Contains(wpCheck, "wpctl set-volume") {
		t.Fatal("WirePlumber must protect healthy/non-local outputs and perform bounded, non-invasive ALSA recovery")
	}
	audioBusService, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-audio-bus.service"))
	if err != nil {
		t.Fatal(err)
	}
	audioBus := string(audioBusService)
	if !strings.Contains(audioBus, "run-audio-bus.sh") || !strings.Contains(audioBus, "Before=mupibox-ng.service") ||
		strings.Contains(audioBus, "playback-backend") {
		t.Fatal("central PipeWire audio bus must start before playback and must not depend on a Spotify backend")
	}
	busScript, err := os.ReadFile(filepath.Join("..", "..", "scripts", "run-audio-bus.sh"))
	if err != nil {
		t.Fatal(err)
	}
	busText := string(busScript)
	selector, err := os.ReadFile(filepath.Join("..", "..", "scripts", "select-audio-target.py"))
	if err != nil {
		t.Fatal(err)
	}
	selectorText := string(selector)
	for _, required := range []string{"mupibox_audio_bus", "pw-loopback", "wpctl set-default", "select-audio-target.py"} {
		if !strings.Contains(busText, required) {
			t.Fatalf("central PipeWire audio bus wiring missing %q", required)
		}
	}
	if !strings.Contains(selectorText, "bluetooth:") || !strings.Contains(selectorText, "raise SystemExit(3)") || !strings.Contains(busText, "seq 1 150") {
		t.Fatal("selected Bluetooth output must wait for its exact A2DP sink instead of silently falling back to local audio")
	}
	if !strings.Contains(selectorText, "MAX98357A") || !strings.Contains(selectorText, "raise SystemExit(4)") {
		t.Fatal("MuPiHAT audio must never silently fall back to HDMI")
	}
	installer, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install-from-release.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(installer), "virtualkeyboard") {
		t.Fatal("GPLv3-only Qt virtual keyboard package must not be installed by the DietPi installer")
	}
	if !strings.Contains(string(installer), "mupibox-system-agent") || !strings.Contains(string(installer), "mupibox-artifact-update@.service") {
		t.Fatal("DietPi installer does not install maintenance services")
	}
	if !strings.Contains(string(installer), `install-tts-voices.sh" --mandatory-only`) {
		t.Fatal("DietPi installer must keep optional TTS voices on-demand instead of downloading the full catalog")
	}
}

func TestFreshInstallDisplayPath(t *testing.T) {
	read := func(path ...string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(path...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	bootstrap := read("..", "..", "scripts", "install.sh")
	if strings.ContainsRune(bootstrap, rune(1)) {
		t.Fatal(`public bootstrap contains an ASCII control-A byte; sed capture replacements must use \1`)
	}
	if strings.Count(bootstrap, `*/\1/p'`) < 6 {
		t.Fatal("public bootstrap must preserve all six sed capture replacements used for channel and release parsing")
	}
	if !strings.Contains(bootstrap, "waveshare-5-dsi") || !strings.Contains(bootstrap, "HARDWARE_PROFILE") {
		t.Fatal("public bootstrap does not propagate the display hardware profile")
	}
	for _, required := range []string{
		"ensure_trusted_clock",
		"http://releases.mupibox.de/",
		"tty_notice",
		"write_bootstrap_status",
		`$progress % complete`,
	} {
		if !strings.Contains(bootstrap, required) {
			t.Fatalf("public bootstrap is missing early clock/display handling %q", required)
		}
	}
	autoinstall := read("..", "..", "scripts", "dietpi-autoinstall.sh")
	if !strings.Contains(autoinstall, `"$bootstrap/install.sh" auto "$HARDWARE_PROFILE"`) {
		t.Fatal("DietPi first-run autoinstaller must use automatic channel priority")
	}
	for _, channel := range []string{"stable", "alpha", "test", "development"} {
		if !strings.Contains(bootstrap, channel) {
			t.Fatalf("public bootstrap auto-selection must know channel %q", channel)
		}
	}
	if !strings.Contains(bootstrap, "Stable > Alpha > Test > Development") {
		t.Fatal("public bootstrap must document automatic channel priority")
	}
	if !strings.Contains(bootstrap, "candidate_artifact_url") ||
		!strings.Contains(bootstrap, "A signed channel document may intentionally contain null") {
		t.Fatal("public bootstrap Auto selection must skip signed but unpublished/null channels")
	}
	for _, profile := range []string{
		"dietpi-mupibox.txt",
		"dietpi-mupibox-lan.txt",
		"dietpi-mupibox-wifi.txt",
		"dietpi-mupibox-waveshare-5-dsi-lan.txt",
		"dietpi-mupibox-waveshare-5-dsi-wifi.txt",
		"dietpi-mupibox-waveshare-4.3-dsi-lan.txt",
		"dietpi-mupibox-waveshare-4.3-dsi-wifi.txt",
	} {
		dietpi := read("..", "..", "deploy", profile)
		if !strings.Contains(dietpi, "AUTO_SETUP_TIMEZONE=Europe/Berlin") {
			t.Fatalf("%s must default new MuPiBox installs to Europe/Berlin", profile)
		}
		if !strings.Contains(dietpi, "AUTO_SETUP_INSTALL_SOFTWARE_ID=\n") ||
			strings.Contains(dietpi, "AUTO_SETUP_INSTALL_SOFTWARE_ID=200") {
			t.Fatalf("%s must not provision optional DietPi Dashboard on first boot", profile)
		}
		if !strings.Contains(dietpi, "AUTO_UNMASK_LOGIND=1") {
			t.Fatalf("%s must unmask systemd-logind so gpio-shutdown/MuPiHAT KEY_POWER events work", profile)
		}
	}
	if !strings.Contains(autoinstall, "ensure_release_clock") || !strings.Contains(autoinstall, "timedatectl set-ntp true") {
		t.Fatal("DietPi first-run autoinstaller must recover stale Raspberry Pi clocks before HTTPS downloads")
	}
	installer := read("..", "..", "scripts", "install-from-release.sh")
	if !strings.Contains(installer, "configure-waveshare-5-dsi.sh") || !strings.Contains(installer, "configure-waveshare-4.3-dsi.sh") || !strings.Contains(installer, `"progress": $progress`) {
		t.Fatal("fresh installer is missing Waveshare configuration or progress reporting")
	}
	waveshare43 := read("..", "..", "scripts", "configure-waveshare-4.3-dsi.sh")
	if !strings.Contains(waveshare43, "dtoverlay=vc4-kms-dsi-waveshare-800x480") || !strings.Contains(waveshare43, "LEGACY_PANEL_OVERLAY='dtoverlay=vc4-kms-dsi-7inch'") {
		t.Fatal("Waveshare 4.3-inch installer must use the dedicated 800x480 overlay and migrate the old generic 7-inch overlay")
	}
	if strings.Contains(bootstrap, `start_bootstrap_display "$TMP"`) {
		t.Fatal("fresh bootstrap must not start Qt/EGLFS while DietPi first-run still owns tty1")
	}
	if !strings.Contains(installer, "Progress: %3d%%") ||
		!strings.Contains(installer, "Please do not power off.") ||
		!strings.Contains(bootstrap, "Please do not power off.") ||
		!strings.Contains(installer, "systemctl start mupibox-update-display.service") ||
		!strings.Contains(installer, "GRAPHICAL_DISPLAY_ACTIVE") {
		t.Fatal("fresh installer must keep English tty1 fallback progress and hand over to the graphical display only after release setup")
	}
	if !strings.Contains(installer, "MUPIBOX_LANGUAGE:-en") {
		t.Fatal("fresh installer display must default to English")
	}
	if !strings.Contains(installer, "install-piper-engine.sh") || !strings.Contains(installer, "install-tts-voices.sh") || !strings.Contains(installer, "--mandatory-only") {
		t.Fatal("fresh release installer must provision Piper and the mandatory TTS voice set")
	}
	voiceInstaller := read("..", "..", "scripts", "install-tts-voices.sh")
	if !strings.Contains(voiceInstaller, "model_id") || !strings.Contains(voiceInstaller, `model_path="$VOICES_DIR/$model_id.onnx"`) {
		t.Fatal("TTS voice installer must reuse shared multi-speaker model files by model_id")
	}
	if !strings.Contains(installer, "/srv/mupibox/sounds") ||
		!strings.Contains(installer, `-exec install -m 0664 -o mupibox -g mupibox {} /srv/mupibox/sounds/`) {
		t.Fatal("fresh release installer must create the system-sound directory and install bundled sounds before first backend start")
	}
	if !strings.Contains(installer, "chown -R mupibox:mupibox /var/lib/mupibox-ng") {
		t.Fatal("fresh release installer must normalize runtime state ownership after root-side dependency setup")
	}
	if !strings.Contains(installer, "dbus libpam-systemd") || !strings.Contains(installer, "systemctl unmask systemd-logind.service") {
		t.Fatal("fresh release installer must enable systemd-logind power-key handling for MuPiHAT gpio-shutdown")
	}
	if !strings.Contains(installer, "rpi-bcm2835-3.5mm") ||
		!strings.Contains(installer, "10#$rpi_model != 5") ||
		!strings.Contains(installer, "FINAL_REBOOT_REQUIRED=1") {
		t.Fatal("fresh install must default Raspberry Pi 3/4 to the 3.5 mm jack while excluding Pi 5")
	}
	mainSource := read("..", "..", "cmd", "mupibox", "main.go")
	if !strings.Contains(mainSource, `store.AudioSettings{Device: "alsa"`) {
		t.Fatal("fresh MuPiBox settings must use the ALSA system default playback device")
	}
	stageRuntime := read("..", "..", "release", "runtime-inputs.json")
	systemdSync := read("..", "..", "scripts", "sync-runtime-systemd.sh")
	dependencySync := read("..", "..", "scripts", "sync-runtime-dependencies.sh")
	updateQML := read("..", "..", "ui", "qtquick", "Update.qml")
	appQML := read("..", "..", "ui", "qtquick", "App.qml")
	if !strings.Contains(stageRuntime, "mupi-install.jpg") || !strings.Contains(stageRuntime, "mupi-battery-empty.png") ||
		!strings.Contains(updateQML, `source: fallback ? "assets/mupi-install.jpg" : "file:///var/lib/mupibox-ng/own-update.jpg"`) {
		t.Fatal("runtime must ship and use the dedicated MuPi install/update artwork")
	}
	if !strings.Contains(stageRuntime, "RetryCoverImage.qml") || !strings.Contains(appQML, "RetryCoverImage") {
		t.Fatal("runtime must ship and use retry-capable media artwork loading")
	}
	if !strings.Contains(appQML, "criticalBatteryScreenVisible") ||
		!strings.Contains(appQML, "criticalBatteryPercent") || !strings.Contains(appQML, "criticalBatteryRecoverPercent") ||
		!strings.Contains(appQML, "battery_image_percent") || !strings.Contains(appQML, "mupi-battery-empty.png") {
		t.Fatal("player UI must show the child-readable critical-battery artwork at the configured threshold with hysteresis")
	}
	if !strings.Contains(appQML, "property real backgroundScale: Math.max(width / backgroundDesignWidth, height / backgroundDesignHeight)") || !strings.Contains(appQML, "id: backgroundCanvas") {
		t.Fatal("application/theme backgrounds must cover non-5:3 displays independently from the logical content canvas")
	}
	if !strings.Contains(stageRuntime, "sync-runtime-dependencies.sh") || !strings.Contains(systemdSync, "sync-runtime-dependencies.sh") {
		t.Fatal("artifact updates must ship and invoke the runtime dependency synchronizer")
	}
	if !strings.Contains(dependencySync, "install-tts-voices.sh") || !strings.Contains(dependencySync, "--mandatory-only") {
		t.Fatal("artifact update dependency sync must provision mandatory TTS voices")
	}
	if !strings.Contains(dependencySync, "ensure_power_key_support") || !strings.Contains(dependencySync, "systemctl unmask systemd-logind.service") || !strings.Contains(dependencySync, "libpam-systemd") {
		t.Fatal("artifact updates must repair DietPi systemd-logind power-key handling for existing MuPiHAT boxes")
	}
	if strings.Contains(stageRuntime, "ensure-dietpi-dashboard.sh") {
		t.Fatal("NG runtime must not ship DietPi Dashboard installer")
	}
	if !strings.Contains(stageRuntime, "update-soloist.sh") ||
		!strings.Contains(stageRuntime, "mupibox-soloist-update@.service") ||
		!strings.Contains(stageRuntime, "mupibox-soloist-update.timer") {
		t.Fatal("runtime must ship the automatic Spotify Soloist updater and timer")
	}
	soloistUpdater := read("..", "..", "scripts", "update-soloist.sh")
	if !strings.Contains(soloistUpdater, "AUTO_WINDOW_DAYS=14") ||
		!strings.Contains(soloistUpdater, "LIFETIME_DAYS=90") ||
		!strings.Contains(soloistUpdater, "soloist_release_arm64.tar.gz") ||
		!strings.Contains(soloistUpdater, "soloist-api-key") {
		t.Fatal("Soloist updater must honor the 90-day lifetime, update 14 days early, use Spotify's ARM64 archive, and preserve local key state")
	}
	soloistTimer := read("..", "..", "deploy", "mupibox-soloist-update.timer")
	if !strings.Contains(soloistTimer, "OnUnitActiveSec=24h") || !strings.Contains(soloistTimer, "Persistent=true") {
		t.Fatal("Soloist automatic update timer must run daily and catch up after downtime")
	}
	updateCLI := read("..", "..", "cmd", "mupi-update", "main.go")
	if !strings.Contains(updateCLI, "sync-runtime-systemd.sh") || !strings.Contains(updateCLI, "runPostUpdateSync") {
		t.Fatal("terminal updater must run the active target release's post-update synchronization")
	}
	if !strings.Contains(updateCLI, "whiptail") || !strings.Contains(updateCLI, "Specific published version") ||
		!strings.Contains(updateCLI, "Advanced manifest/version") {
		t.Fatal("terminal updater must provide the interactive Phase-30 update TUI")
	}
	if !strings.Contains(systemdSync, "bluetooth gpio") || !strings.Contains(systemdSync, "mupibox_groups_changed") {
		t.Fatal("runtime sync must keep the mupibox user in the gpio device-access group")
	}
	freshInstaller := read("..", "..", "scripts", "install-from-release.sh")
	if !strings.Contains(freshInstaller, "bluetooth gpio") {
		t.Fatal("fresh release installer must add mupibox to the gpio group when available")
	}
	// The new source repository builds unsigned artifacts only. The private
	// publisher has its own acceptance gate; do not copy credentials or FTPS
	// publication scripts into the public source tree.
	packer := read("..", "..", "scripts", "package-device-test.py")
	verifier := read("..", "..", "scripts", "verify-device-package.py")
	for _, token := range []string{"BUILD-PROVENANCE.json", "SOURCE_COMMIT", "SHA256SUMS"} {
		if !strings.Contains(packer, token) {
			t.Fatalf("package provenance missing %q", token)
		}
	}
	if !strings.Contains(verifier, "Incomplete device package") || !strings.Contains(verifier, "Runtime source differs") {
		t.Fatal("package verifier must enforce the exact runtime inventory and source bytes")
	}
	launcher := read("..", "..", "scripts", "run-update-display.sh")
	if !strings.Contains(launcher, "QT_QPA_PLATFORM=eglfs") || !strings.Contains(launcher, "linuxfb:fb=/dev/fb0") || !strings.Contains(launcher, "QT_QUICK_BACKEND=software") {
		t.Fatal("install/update display launcher must support both EGLFS and pre-KMS linuxfb")
	}
	if !strings.Contains(launcher, "clean_stop") || !strings.Contains(launcher, `trap clean_stop TERM INT`) {
		t.Fatal("install/update display launcher must treat a controlled service stop as success")
	}
	service := read("..", "..", "deploy", "mupibox-update-display.service")
	if !strings.Contains(service, "run-update-display.sh") || strings.Contains(service, "wait-drm-ready.sh") {
		t.Fatal("install/update display service must delegate backend selection to run-update-display.sh")
	}
	for _, item := range []struct{ profile, hardware string }{
		{"dietpi-mupibox-waveshare-5-dsi-lan.txt", "waveshare-5-dsi"},
		{"dietpi-mupibox-waveshare-5-dsi-wifi.txt", "waveshare-5-dsi"},
		{"dietpi-mupibox-waveshare-4.3-dsi-lan.txt", "waveshare-4.3-dsi"},
		{"dietpi-mupibox-waveshare-4.3-dsi-wifi.txt", "waveshare-4.3-dsi"},
	} {
		content := read("..", "..", "deploy", item.profile)
		if !strings.Contains(content, "hardware="+item.hardware) {
			t.Fatalf("%s does not select the expected Waveshare hardware profile %s", item.profile, item.hardware)
		}
	}
	for _, profile := range []string{
		"dietpi-mupibox.txt",
		"dietpi-mupibox-lan.txt",
		"dietpi-mupibox-wifi.txt",
		"dietpi-mupibox-waveshare-5-dsi-lan.txt",
		"dietpi-mupibox-waveshare-5-dsi-wifi.txt",
		"dietpi-mupibox-waveshare-4.3-dsi-lan.txt",
		"dietpi-mupibox-waveshare-4.3-dsi-wifi.txt",
	} {
		content := read("..", "..", "deploy", profile)
		if !strings.Contains(content, "CONFIG_NTP_MODE=2") {
			t.Fatalf("%s must use DietPi's boot + daily time sync mode for reliable first-run setup", profile)
		}
	}
}

func TestPhase18GlobalDisplayScalingWiring(t *testing.T) {
	appRaw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "App.qml"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(appRaw)
	for _, required := range []string{
		`property real uiTierFactor: uiSize === "normal" ? 0.88 : (uiSize === "xlarge" ? 1.24 : 1.0)`,
		`function playerSize(value)`,
		`function systemSize(value)`,
		`property real playerRightColumnMinWidth: uiSize === "normal" ? 390 : (uiSize === "xlarge" ? 496 : 430)`,
		`font.pixelSize: root.playerSize(23)`,
		`width: root.transportSize(68); height: width`,
		`function transportSize(value) { return Math.round(playerSize(value) * playerTransportScale) }`,
		`id: outputCloseButton`,
		`id: bluetoothCloseButton`,
		`id: wifiCloseButton`,
		`height: root.systemSize(54)`,
	} {
		if !strings.Contains(app, required) {
			t.Fatalf("Phase 18 global scaling wiring missing %q", required)
		}
	}

	storeRaw, err := os.ReadFile(filepath.Join("..", "..", "internal", "store", "store.go"))
	if err != nil {
		t.Fatal(err)
	}
	store := string(storeRaw)
	if !strings.Contains(store, `display.ui_size must be normal, large or xlarge`) ||
		!strings.Contains(store, `v.Display.UISize = "large"`) {
		t.Fatal("Phase 18 requires three validated UI-size tiers with Normal as the fresh-install default")
	}

	adminRaw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	admin := string(adminRaw)
	for _, option := range []string{`value="normal" data-i18n="ui_size_small"`, `value="large" data-i18n="ui_size_normal"`, `value="xlarge" data-i18n="ui_size_large"`} {
		if !strings.Contains(admin, option) {
			t.Fatalf("Phase 18 Admin size selector missing %q", option)
		}
	}
}

func TestPhase14PlayerModeWiring(t *testing.T) {
	read := func(path ...string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(path...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	app := read("..", "..", "ui", "qtquick", "App.qml")
	for _, required := range []string{
		`property string playerMode: "dedicated"`,
		`readonly property bool miniPlayerVisible: playerMode === "persistent"`,
		`function stopPlaybackForDedicatedExit()`,
		`root.command({"action": "stop"})`,
		`root.spotifyCommand({"action": "pause"})`,
		`visible: root.miniPlayerVisible`,
		`id: queueOverviewHeader`,
		`x: root.playerSize(24); y: root.playerSize(12); width: root.playerSize(170); height: parent.height - root.playerSize(24)`,
		`id: queueOverviewCoverBox`,
		`id: playerVisualizer`,
		`root.effectivePlayerVisualizerStyle()`,
	} {
		if !strings.Contains(app, required) {
			t.Fatalf("Phase 14 Player wiring missing %q", required)
		}
	}

	visualizer := read("..", "..", "ui", "qtquick", "PlayerVisualizer.qml")
	for _, required := range []string{`visualStyle === "retro-peak"`, `visualStyle === "fog"`, `visualStyle === "fireflies"`, `visualStyle === "aurora"`, `visualStyle === "particle-orb"`} {
		if !strings.Contains(visualizer, required) {
			t.Fatalf("Phase 14 Player visualizer missing %q", required)
		}
	}

	admin := read("..", "..", "webui", "static", "admin", "index.html")
	if !strings.Contains(admin, `name="player_mode"`) ||
		!strings.Contains(admin, `name="player_visualizer_style"`) ||
		!strings.Contains(admin, `name="player_visualizer_intensity"`) ||
		!strings.Contains(admin, `name="player_visualizer_placement"`) ||
		!strings.Contains(admin, `data-player-visualizer-choice="retro-peak"`) ||
		!strings.Contains(admin, `data-player-visualizer-choice="particle-orb"`) ||
		!strings.Contains(admin, `data-settings-scope="player"`) {
		t.Fatal("Admin must expose scoped Player mode and visualization settings")
	}
	adminJS := read("..", "..", "webui", "static", "admin", "admin.js")
	if strings.Contains(adminJS, "id:'dietpi'") || strings.Contains(admin, "dietpi-dashboard-panel") {
		t.Fatal("DietPi Dashboard must not be exposed in NG Admin")
	}
	adminCSS := read("..", "..", "webui", "static", "admin", "admin.css")
	if !strings.Contains(admin, `id="tts-local-catalog" hidden`) ||
		!strings.Contains(adminJS, `$('tts2-prerender').checked=ttsMode()==='local'`) ||
		!strings.Contains(adminJS, `catalog.hidden=ttsMode()!=='local'||section?.dataset.activeSubview!=='voices'`) ||
		!strings.Contains(adminJS, `if(view==='tts')syncTTSLocalCatalogVisibility()`) ||
		!strings.Contains(adminJS, `button[data-subview="voices"]`) ||
		!strings.Contains(adminJS, `card.hidden=!local`) ||
		!strings.Contains(adminJS, `tab.hidden=!local`) ||
		!strings.Contains(adminJS, `section.dataset.ttsMode=online?'online':'local'`) ||
		!strings.Contains(adminCSS, `#tts-view:not([data-active-subview="voices"]) #tts-local-catalog`) ||
		!strings.Contains(adminCSS, `#tts-view:not([data-tts-mode="local"]) .admin-subnav button[data-subview="voices"]`) {
		t.Fatal("TTS Voices navigation and local catalog must only be visible for local Piper TTS on the Voices subview")
	}
	if !strings.Contains(adminJS, `case 'player':`) ||
		!strings.Contains(adminJS, `next.player=form.player;`) ||
		!strings.Contains(adminJS, `player:{...(settings?.player||{})`) ||
		!strings.Contains(adminJS, `mode:field('player_mode').value`) ||
		!strings.Contains(adminJS, `local_album_tap_mode:field('player_local_album_tap_mode')`) ||
		!strings.Contains(adminJS, `local_album_tap_overrides:JSON.parse(`) ||
		!strings.Contains(adminJS, `visualizer_style:field('player_visualizer_style').value`) ||
		!strings.Contains(adminJS, `visualizer_intensity:field('player_visualizer_intensity').value`) ||
		!strings.Contains(adminJS, `visualizer_placement:field('player_visualizer_placement').value`) {
		t.Fatal("Admin Player mode and visualization must round-trip through the scoped settings payload")
	}

}

func TestCompanionVolumeUsesNormalizedPercentScale(t *testing.T) {
	appPath := filepath.Join("..", "..", "webapp", "app.js")
	appSource, err := os.ReadFile(appPath)
	if err != nil {
		t.Fatal(err)
	}
	app := string(appSource)
	for _, required := range []string{
		"function normalizedVolumePercent(volume,max)",
		"return Math.round(raw/limit*100)",
		"function rawVolumeFromPercent(percent,max)",
		"return Math.round(limit*pct/100)",
		"$('volume').max='100'",
		"rawVolumeFromPercent(event.target.value,currentVolumeMax)",
	} {
		if !strings.Contains(app, required) {
			t.Fatalf("companion app normalized volume wiring missing %q", required)
		}
	}

	adminPath := filepath.Join("..", "..", "webui", "static", "admin", "admin.js")
	adminSource, err := os.ReadFile(adminPath)
	if err != nil {
		t.Fatal(err)
	}
	admin := string(adminSource)
	for _, required := range []string{
		"function normalizedBoxVolumePercent(volume,max)",
		"function rawBoxVolumeFromPercent(percent,max)",
		"slider.max='100'",
		"rawBoxVolumeFromPercent(value,mobileRuntimeMaxVolume)",
	} {
		if !strings.Contains(admin, required) {
			t.Fatalf("mobile Admin normalized volume wiring missing %q", required)
		}
	}

	qmlPath := filepath.Join("..", "..", "ui", "qtquick", "App.qml")
	qmlSource, err := os.ReadFile(qmlPath)
	if err != nil {
		t.Fatal(err)
	}
	qml := string(qmlSource)
	if !strings.Contains(qml, "return Number(root.playerState.max_volume || 60)") {
		t.Fatal("touchscreen must normalize every provider, including Spotify, against the box max_volume ceiling")
	}
}

func TestCompanionSafariUsesEmbeddedLocalFallback(t *testing.T) {
	appSource, err := os.ReadFile(filepath.Join("..", "..", "webapp", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(appSource)
	for _, required := range []string{
		"function iOSLocalAppURL(base,code,fallback='')",
		"u.pathname='/app/'",
		"isIOSDevice() && location.protocol==='https:'",
		"location.href=iOSLocalAppURL(preferred,code,fallback)",
		"if(isEmbeddedLocalApp())",
		"pair.url=location.origin",
	} {
		if !strings.Contains(app, required) {
			t.Fatalf("Safari local-app fallback missing %q", required)
		}
	}

	serverSource, err := os.ReadFile(filepath.Join("..", "..", "internal", "server", "server.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(serverSource), `mux.Handle("GET /app/", http.StripPrefix("/app/", webapp.Handler()))`) {
		t.Fatal("backend must serve the embedded companion app under /app/")
	}
	if _, err := os.Stat(filepath.Join("..", "..", "webapp", "webapp.go")); err != nil {
		t.Fatal("embedded companion app package missing:", err)
	}
}

func TestAdminContentEditingFollowsAdminLanguage(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "admin.js"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	if !strings.Contains(js, `function activeContentLanguage(){return(settings?.admin_language||settings?.language||'en')`) {
		t.Fatal("Admin content editor must use Admin language before the legacy box-language fallback")
	}
	if !strings.Contains(js, `labels?.en||labels?.de`) {
		t.Fatal("Admin label fallback must prefer English before legacy German")
	}
	if !strings.Contains(js, `translations=selected==='en'?english:{...english,...localized}`) {
		t.Fatal("additional Admin locales must inherit missing keys from canonical English")
	}
	if !strings.Contains(js, `const SUPPORTED_ADMIN_LANGUAGES=['en','de','fr','es','it','nl','sv']`) ||
		!strings.Contains(js, `function browserAdminLanguage()`) ||
		!strings.Contains(js, `if(s.admin_language_auto_detect)`) ||
		!strings.Contains(js, `admin_language_auto_detect:false`) {
		t.Fatal("fresh Admin UI must detect a supported browser language exactly once and manual saves must disable detection")
	}
	mainRaw, err := os.ReadFile(filepath.Join("..", "..", "cmd", "mupibox", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mainRaw), `AdminLanguageAutoDetect: true`) {
		t.Fatal("fresh installs must opt into one-time browser language detection")
	}

	htmlRaw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlRaw)
	for _, option := range []string{`value="en">English`, `value="de">Deutsch`, `value="fr">Français`, `value="es">Español`, `value="it">Italiano`, `value="nl">Nederlands`, `value="sv">Svenska`} {
		if !strings.Contains(html, option) {
			t.Fatalf("Admin language selector missing %q", option)
		}
	}
}

func TestPhase21UserMediaArtworkAdminWiring(t *testing.T) {
	jsRaw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "admin.js"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(jsRaw)
	for _, required := range []string{
		`/api/admin/media-artwork?kind=`,
		`function userMediaArtworkEditor(`,
		`function localMediaArtworkManager(`,
		`userMediaArtworkEditor('collection',row.id,row.provider)`,
		`userMediaArtworkEditor('local-directory',selected,'local-library')`,
	} {
		if !strings.Contains(js, required) {
			t.Fatalf("Phase 21 Admin artwork wiring missing %q", required)
		}
	}
}

func TestPhase23SystemSoundLifecycleWiring(t *testing.T) {
	appRaw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "App.qml"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(appRaw)
	for _, required := range []string{
		`property bool startupSoundReadyReported: false`,
		`function reportStartupSoundReady()`,
		`/api/ui/system-sound/startup-ready`,
		`homeReady = true`,
		`reportStartupSoundReady()`,
	} {
		if !strings.Contains(app, required) {
			t.Fatalf("Phase 23 startup/UI wiring missing %q", required)
		}
	}

	mainRaw, err := os.ReadFile(filepath.Join("..", "..", "cmd", "mupibox", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mainRaw), `PlayConfiguredSystemSound("startup")`) {
		t.Fatal("startup sound must not fire from backend process startup before the UI is ready")
	}

	unitRaw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-shutdown-sound.service"))
	if err != nil {
		t.Fatal(err)
	}
	unit := string(unitRaw)
	for _, required := range []string{
		`After=mupibox-ng.service mupibox-audio-bus.service mupibox-wireplumber.service mupibox-pipewire.service dbus.service`,
		`RemainAfterExit=yes`,
		`ExecStop=/opt/mupibox-release/current/scripts/play-shutdown-sound.sh`,
		`TimeoutStopSec=30`,
	} {
		if !strings.Contains(unit, required) {
			t.Fatalf("Phase 23 shutdown guard unit missing %q", required)
		}
	}

	scriptRaw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "play-shutdown-sound.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptRaw)
	for _, required := range []string{
		`systemctl is-system-running`,
		`stopping`,
		`/api/internal/system-sound/shutdown-blocking`,
		`--max-time 28`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("Phase 23 shutdown guard script missing %q", required)
		}
	}

	htmlRaw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlRaw)
	for _, id := range []string{`id="restore-start-sound"`, `id="restore-shutdown-sound"`, `id="restore-battery-sound"`} {
		if !strings.Contains(html, id) {
			t.Fatalf("Phase 23 restore-default control missing %q", id)
		}
	}
}

func TestPhase28AdminRFIDAndMetadataWiring(t *testing.T) {
	appRaw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "App.qml"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(appRaw)
	for _, forbidden := range []string{
		`/api/ui/rfid/assign`,
		`rfidMediaActionOverlay`,
		`function mediaLongPress(item)`,
	} {
		if strings.Contains(app, forbidden) {
			t.Fatalf("Phase 28 RFID setup must stay out of the child-facing native UI: found %q", forbidden)
		}
	}

	adminRaw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "admin.js"))
	if err != nil {
		t.Fatal(err)
	}
	admin := string(adminRaw)
	for _, required := range []string{
		`function renderLocalFolderRFID(`,
		`renderRFIDAssignControl(slot,'local-folder',folder.id,true,true)`,
		`function localRFIDTargetLabel(`,
	} {
		if !strings.Contains(admin, required) {
			t.Fatalf("Phase 28 Admin RFID assignment wiring missing %q", required)
		}
	}

	metadataRaw, err := os.ReadFile(filepath.Join("..", "..", "internal", "library", "metadata.go"))
	if err != nil {
		t.Fatal(err)
	}
	metadata := string(metadataRaw)
	for _, required := range []string{`TPE1`, `TALB`, `TIT1`, `SERIES`, `parseVorbisComments`} {
		if !strings.Contains(metadata, required) {
			t.Fatalf("Phase 28 embedded-metadata parser missing %q", required)
		}
	}

	playlistRaw, err := os.ReadFile(filepath.Join("..", "..", "internal", "library", "playlists.go"))
	if err != nil {
		t.Fatal(err)
	}
	playlist := string(playlistRaw)
	for _, required := range []string{`.m3u`, `.m3u8`, `.pls`, `resolveLocalPlaylistEntry`} {
		if !strings.Contains(playlist, required) {
			t.Fatalf("Phase 28 local-playlist parser missing %q", required)
		}
	}
}

func TestLCARSThemeUsesPureBlackBackground(t *testing.T) {
	themeRaw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "ThemeDefs.js"))
	if err != nil {
		t.Fatal(err)
	}
	theme := string(themeRaw)
	start := strings.Index(theme, `"lcars": {`)
	end := strings.Index(theme[start:], `"dreamy-pastel": {`)
	if start < 0 || end < 0 {
		t.Fatal("LCARS theme block not found")
	}
	lcars := theme[start : start+end]
	if strings.Contains(lcars, `backgroundImage:`) {
		t.Fatal("LCARS theme must not define image artwork; its background is intentionally pure black")
	}
	if !strings.Contains(lcars, `bg: "#000000"`) {
		t.Fatal("LCARS theme background must remain pure black (#000000)")
	}

	// LCARS still has its own start screen. It is deliberately independent
	// from the actual theme background and must not be reused by ThemeDefs.
	splashRaw, err := os.ReadFile(filepath.Join("..", "..", "internal", "server", "splash_admin.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(splashRaw), `return "mupibox-startscreen-lcars.jpg"`) {
		t.Fatal("LCARS start screen mapping is missing")
	}
}

func TestLCARSPlayerArtworkAndHeaderPolish(t *testing.T) {
	appRaw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "App.qml"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(appRaw)
	for _, required := range []string{
		`RetryCoverImage { id: playerCover; fallbackSource: root.coverPlaceholderSource; anchors.fill: parent; anchors.margins: playerCoverBox.coverInset;`,
		`active: root.playerView && !root.playerQueueViewOpen && playerCoverBox.roundedMaskSupported`,
		`&& playerCoverBox.maxCornerRadius > playerCoverBox.coverInset`,
		`topLeftRadius: root.visualCorner("player.cover", "topLeft", radius)`,
		`bottomLeftRadius: root.visualCorner("player.cover", "bottomLeft", radius)`,
		`topRightRadius: Math.max(0, Math.min(playerCoverBox.side / 2, playerCoverBox.topRightRadius) - playerCoverBox.coverInset)`,
		`bottomLeftRadius: Math.max(0, Math.min(playerCoverBox.side / 2, playerCoverBox.bottomLeftRadius) - playerCoverBox.coverInset)`,
		`Math.ceil(maxCornerRadius * (1 - Math.SQRT1_2))`,
		`source: "StorybookCoverMask.qml"`,
		`visible: root.floatingChrome || playerCoverBox.frameBorderWidth > 0`,
		`topLeftRadius: Math.max(0, Math.min(playerCoverBox.side / 2, playerCoverBox.topLeftRadius) - playerCoverBox.coverInset)`,
		`root.lcarsChrome ? root.playerSize(5)`,
		`bottomLeftRadius: 0`,
		`bottomRightRadius: 0`,
		`? (playerHeaderCollection.visible ? 14 : 34)`,
	} {
		if !strings.Contains(app, required) {
			t.Fatalf("LCARS player polish wiring missing %q", required)
		}
	}
}

func TestArkStorybookThemeWiring(t *testing.T) {
	themeRaw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "ThemeDefs.js"))
	if err != nil {
		t.Fatal(err)
	}
	theme := string(themeRaw)
	for _, required := range []string{
		`"ark-storybook": {`,
		`chromeStyle: "storybook"`,
		`font: "Fredoka"`,
		`fontFile: "assets/fonts/Fredoka-Variable.ttf"`,
		`backgroundImage: "assets/backgrounds/piratenbucht.png"`,
		`mascotAwake: "assets/backgrounds/piratenbucht-maskottchen-wach.png"`,
		`mascotSleeping: "assets/mupi-sleeping.png"`,
		`coverPlaceholder: "assets/backgrounds/piratenbucht-cover-platzhalter.png"`,
		`control: "#1F6F8B"`,
		`playAccent: "#F5B83D"`,
		`statusAlpha: 0.0`,
	} {
		if !strings.Contains(theme, required) {
			t.Fatalf("Ark storybook theme missing %q", required)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "..", "ui", "qtquick", "assets", "backgrounds", "piratenbucht.png")); err != nil {
		t.Fatalf("Piratenbucht storybook background missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join("..", "..", "ui", "qtquick", "assets", "fonts", "Fredoka-Variable.ttf")); err != nil {
		t.Fatalf("Piratenbucht Fredoka font missing: %v", err)
	}
	for _, asset := range []string{"piratenbucht-maskottchen-wach.png", "piratenbucht-maskottchen.png", "piratenbucht-cover-platzhalter.png"} {
		if _, err := os.Stat(filepath.Join("..", "..", "ui", "qtquick", "assets", "backgrounds", asset)); err != nil {
			t.Fatalf("Piratenbucht asset %s missing: %v", asset, err)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "..", "LICENSES", "font-fredoka.txt")); err != nil {
		t.Fatalf("Piratenbucht Fredoka license missing: %v", err)
	}

	appRaw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "App.qml"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(appRaw)
	for _, required := range []string{
		`readonly property bool storybookChrome: themeDef.chromeStyle === "storybook"`,
		`id: storybookTrackCountPill`,
		`id: storybookStatusGroupSurface`,
		`statusIconsRow.width - statusBar.iconsStartX + 12`,
		`height: 44`,
		`visible: root.bluetoothEnabled`,
		`width: root.storybookChrome ? parent.width * 0.72 : parent.width`,
		`property real coverH: cardH * (root.storybookChrome ? 0.82 : 0.87)`,
		`id: horizCoverAlphaMask`,
		`id: coverflowCoverAlphaMask`,
		`visible: !!root.themeDef.mascotAwake`,
		`source: parent.visible ? (root.themeDef.mascotAwake || "") : ""`,
		`readonly property bool illustrated: !!root.themeDef.mascotSleeping`,
		`source: familyPauseScreen.visible ? (root.themeDef.mascotSleeping || "") : ""`,
		`visible: root.storybookChrome`,
		`color: "#FFFFFF"`,
		`property color playerControlTextColor: themeDef.controlText || textColor`,
		`property color playerMainColor: themeDef.playAccent || accentColor`,
		`anchors.topMargin: root.playerSize(root.storybookChrome`,
	} {
		if !strings.Contains(app, required) {
			t.Fatalf("Ark storybook native UI wiring missing %q", required)
		}
	}

	adminRaw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(adminRaw), `<option value="ark-storybook">Pirate Cove · Storybook</option>`) {
		t.Fatal("Ark storybook theme missing from Admin theme selector")
	}
}

func TestPhase31BaseImageBuildPipelineWiring(t *testing.T) {
	buildRaw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "build-base-image.sh"))
	if err != nil {
		t.Fatal(err)
	}
	build := string(buildRaw)
	for _, required := range []string{
		`AUTO_SETUP_CUSTOM_SCRIPT_EXEC=0`,
		`Automation_Custom_Script.sh`,
		`MUPIBOX_HARDWARE_PROFILE`,
		`mupibox-base-image.json`,
		`dietpi-wifi.txt`,
		`sha256sum`,
		`losetup --find --show --partscan`,
	} {
		if !strings.Contains(build, required) {
			t.Fatalf("Phase 31 base-image builder missing %q", required)
		}
	}

	verifyRaw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "verify-base-image.sh"))
	if err != nil {
		t.Fatal(err)
	}
	verify := string(verifyRaw)
	for _, required := range []string{
		`dietpi.txt`, `dietpi-wifi.txt`, `Automation_Custom_Script.sh`, `mupibox-base-image.json`,
		`AUTO_SETUP_AUTOMATED=1`, `AUTO_SETUP_CUSTOM_SCRIPT_EXEC=0`,
	} {
		if !strings.Contains(verify, required) {
			t.Fatalf("Phase 31 base-image verifier missing %q", required)
		}
	}

	workflowRaw, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "source-ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(workflowRaw)
	for _, required := range []string{"scripts/build-base-image.sh --check --profile", "waveshare-5-dsi-lan", "waveshare-4.3-dsi-wifi"} {
		if !strings.Contains(workflow, required) {
			t.Fatalf("base image template checks missing %q", required)
		}
	}
	stageRaw, err := os.ReadFile(filepath.Join("..", "..", "release", "runtime-inputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	stage := string(stageRaw)
	for _, required := range []string{
		`build-base-image.sh`, `verify-base-image.sh`, `dietpi-autoinstall.sh`,
		`dietpi-mupibox-waveshare-5-dsi-lan.txt`, `dietpi-mupibox-waveshare-4.3-dsi-wifi.txt`,
	} {
		if !strings.Contains(stage, required) {
			t.Fatalf("Phase 31 runtime image tooling not allowlisted: missing %q", required)
		}
	}
}

func TestAdminLocalePacksCompleteAndPlaceholderSafe(t *testing.T) {
	readLocale := func(language string) map[string]string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "locales", language+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]string
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode %s locale: %v", language, err)
		}
		return out
	}

	english := readLocale("en")
	placeholderRE := regexp.MustCompile(`\{[A-Za-z0-9_]+\}`)
	for _, language := range []string{"fr", "es", "it", "nl", "sv"} {
		locale := readLocale(language)
		if len(locale) != len(english) {
			t.Fatalf("%s Admin locale has %d keys, English has %d", language, len(locale), len(english))
		}
		for key, source := range english {
			translated, ok := locale[key]
			if !ok || strings.TrimSpace(translated) == "" {
				t.Fatalf("%s Admin locale missing non-empty key %q", language, key)
			}
			sourcePH := placeholderRE.FindAllString(source, -1)
			translatedPH := placeholderRE.FindAllString(translated, -1)
			if strings.Join(sourcePH, "|") != strings.Join(translatedPH, "|") {
				t.Fatalf("%s Admin locale changed placeholders for %q: %q -> %q", language, key, source, translated)
			}
		}
	}
}

func TestOnlyBackendReachesSystemAgentSocket(t *testing.T) {
	// The agent socket is a root RPC reachable by the whole mupibox group. The
	// backend is the only legitimate client, so network-facing daemons and the UI
	// must not even see it.
	for _, name := range []string{"mupibox-spotify", "mupibox-soloist", "mupibox-sendspin", "mupibox-ui"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", name+".service"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "InaccessiblePaths=-/run/mupibox-system-agent") {
			t.Errorf("%s.service must hide /run/mupibox-system-agent from its process", name)
		}
	}
}

// A local file imported by the QML UI that the runtime stager does not copy
// makes the UI fail to load on the Pi (found when ScreensaverWorm.js was added).
// Keep the physical power-button clip off arbitrary touchscreen gestures.
// Root TapHandler also sees volume and seek gestures, including drag releases.
func TestTouchFeedbackDoesNotFirePhysicalPowerButtonSound(t *testing.T) {
	app, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "App.qml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(app)
	// Touch activity must be tracked by a passive PointHandler in a layer above
	// every control: a handler inside root only sees touches on empty areas,
	// so kids apps (piano, games, coloring book) fell into the idle sequence.
	layer := strings.Index(text, "id: touchActivityLayer")
	if layer < 0 || !strings.Contains(text[layer:], "PointHandler {") || !strings.Contains(text[layer:], "root.noteTouchActivity()") {
		t.Fatal("touch activity layer with a passive PointHandler unexpectedly removed")
	}
	if !strings.Contains(text, "z: 100000") {
		t.Fatal("touch activity layer must stay above every other item")
	}
	if strings.Contains(text, "playButtonSound()") || strings.Contains(text, "/api/ui/system-sound/button") {
		t.Fatal("touch UI must never send the physical power-button sound")
	}
}

func TestRuntimeStagerShipsEveryLocalQMLImport(t *testing.T) {
	stager, err := os.ReadFile(filepath.Join("..", "..", "release", "runtime-inputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join("..", "..", "ui", "qtquick", "*.qml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no QML files found: %v", err)
	}
	importRE := regexp.MustCompile(`(?m)^import\s+"([^"]+)"`)
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range importRE.FindAllStringSubmatch(string(raw), -1) {
			if strings.HasPrefix(match[1], "..") || strings.Contains(match[1], "/") {
				continue
			}
			if !strings.Contains(string(stager), "ui/qtquick/"+match[1]) {
				t.Errorf("%s imports %q but release/runtime-inputs.json does not include it", filepath.Base(file), match[1])
			}
		}
	}
}

// The MuPiHAT input current limit (IINDPM profile) was dropped from the Admin
// during a hardware-view rework while the stored setting stayed behind. Keep
// the control, its load/save wiring, the separate status block and all
// translations in place.
func TestAdminMuPiHATInputCurrentLimitControl(t *testing.T) {
	read := func(parts ...string) string {
		raw, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	html := read("webui", "static", "admin", "index.html")
	script := read("webui", "static", "admin", "admin.js")
	for _, required := range []string{
		`name="mupihat_current"`, `id="mupihat-input-limit"`, `id="mupihat-input-limit-status"`,
		`data-i18n="mupihat_input_limit_hint"`, `data-i18n="mupihat_input_limit_warning"`,
	} {
		if !strings.Contains(html, required) {
			t.Errorf("admin HTML lost %s", required)
		}
	}
	for _, required := range []string{
		`{ma:1790,key:'safe'`, `{ma:2200,key:'medium'`, `{ma:2700,key:'high'`,
		`field('mupihat_current').value=String(v.mupihat.current_limit_ma||1790)`,
		`current_limit_ma:Number(field('mupihat_current').value)||`,
		`renderInputLimitStatus(status)`, `status.input_current_target_ma`, `status.input_current_limit_ma`,
		`status.input_current_regulating`, `status.input_current_limit_error`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("admin.js lost %s", required)
		}
	}
	keys := []string{
		"mupihat_power_title", "mupihat_input_limit", "mupihat_input_limit_hint", "mupihat_input_limit_warning",
		"mupihat_input_limit_usbc_note", "mupihat_limit_safe", "mupihat_limit_medium", "mupihat_limit_high",
		"mupihat_limit_safe_hint", "mupihat_limit_medium_hint", "mupihat_limit_high_hint",
		"mupihat_limit_configured", "mupihat_limit_not_applied", "mupihat_limit_readback",
		"mupihat_limit_regulating", "mupihat_limit_error",
	}
	for _, language := range []string{"de", "en", "nl", "fr", "es", "it", "sv"} {
		var locale map[string]string
		if err := json.Unmarshal([]byte(read("webui", "static", "admin", "locales", language+".json")), &locale); err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			if strings.TrimSpace(locale[key]) == "" {
				t.Errorf("locale %s is missing %q", language, key)
			}
		}
	}
}

// TestIdleUIDoesNotRedrawContinuously guards the idle CPU budget on the Pi:
// a running animation keeps Qt's threaded render loop drawing 60 frames/s,
// even for a hidden item and with the backlight off, and a poll that
// reassigns an unchanged object redraws the screen on every poll.
func TestIdleUIDoesNotRedrawContinuously(t *testing.T) {
	for _, name := range []string{"App.qml", "Update.qml", "ThemeBackdrop.qml", "PlayerVisualizer.qml"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", name))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(raw), "\n")
		for i, line := range lines {
			if !strings.Contains(line, "loops: Animation.Infinite") {
				continue
			}
			window := strings.Join(lines[max(0, i-3):min(len(lines), i+4)], "\n")
			if !strings.Contains(window, "running:") {
				t.Errorf("%s:%d: endless animation without a running condition", name, i+1)
			}
		}
	}
	app := string(mustReadFile(t, filepath.Join("..", "..", "ui", "qtquick", "App.qml")))
	if strings.Contains(app, "id: pianoGuideTimer") || strings.Contains(app, "id: pianoLayer") {
		t.Error("retired Piano must not run any animation in the core")
	}
	for _, guard := range []string{
		`data.state === "playing" || !root.samePollPayload(data, playerState)`,
		`data.playing || !root.samePollPayload(data, spotifyState)`,
		`!root.samePollPayload(nextWifiStatus, wifiStatus)`,
		`root.batteryViewKey(data) !== root.batteryViewKey(mupihatStatus)`,
		// Home is fetched conditionally; a 304 must not count as a failure.
		`{"If-None-Match": homeETag}`,
		`xhr.status === 304 && requestHeaders && requestHeaders["If-None-Match"]`,
	} {
		if !strings.Contains(app, guard) {
			t.Errorf("poll must skip unchanged payloads: %s", guard)
		}
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestShippedQMLModulesAreInstalledOnUpdate guards the 0.1.0-test.8
// regression: App.qml started importing Qt5Compat, the installers got the
// package, the update path did not, and updated boxes stayed on the boot
// splash. Every QML module a shipped file imports must map to a Debian
// package that the installers install and, unless every box has had it since
// the first public release, that sync-runtime-dependencies.sh installs too.
func TestShippedQMLModulesAreInstalledOnUpdate(t *testing.T) {
	packages := map[string]string{
		"QtQuick":                    "qml6-module-qtquick",
		"QtQuick.Window":             "qml6-module-qtquick-window",
		"QtQuick.Controls":           "qml6-module-qtquick-controls",
		"QtQuick.Shapes":             "qml6-module-qtquick-controls", // Debian: controls depends on qml6-module-qtquick-shapes
		"Qt5Compat.GraphicalEffects": "qml6-module-qt5compat-graphicaleffects",
	}
	baseline := map[string]bool{"qml6-module-qtquick": true, "qml6-module-qtquick-window": true, "qml6-module-qtquick-controls": true}
	root := filepath.Join("..", "..")
	read := func(parts ...string) string {
		return string(mustReadFile(t, filepath.Join(append([]string{root}, parts...)...)))
	}
	stage := read("release", "runtime-inputs.json")
	installers := map[string]string{
		"install-from-release.sh": read("scripts", "install-from-release.sh"),
	}
	update := read("scripts", "sync-runtime-dependencies.sh")
	shipped := regexp.MustCompile(`ui/qtquick/([A-Za-z0-9]+\.qml)`).FindAllStringSubmatch(stage, -1)
	if len(shipped) < 5 {
		t.Fatalf("found only %d shipped QML files in runtime-inputs.json", len(shipped))
	}
	importLine := regexp.MustCompile(`(?m)^import\s+([A-Za-z0-9.]+)`)
	needed := map[string]string{}
	for _, file := range shipped {
		for _, m := range importLine.FindAllStringSubmatch(read("ui", "qtquick", file[1]), -1) {
			// Optional: installed only when a parent switches videos on, so
			// only the clip player may import it and only a Loader load that.
			if m[1] == "QtMultimedia" && file[1] == "VideoClip.qml" {
				continue
			}
			pkg, ok := packages[m[1]]
			if !ok {
				t.Errorf("%s imports %s: add its Debian package to this test and to the installers/update path", file[1], m[1])
				continue
			}
			needed[pkg] = file[1]
		}
	}
	for pkg, file := range needed {
		for name, script := range installers {
			if !strings.Contains(script, pkg) {
				t.Errorf("%s (needed by %s) is missing from %s", pkg, file, name)
			}
		}
		if !baseline[pkg] && !strings.Contains(update, pkg) {
			t.Errorf("%s (needed by %s) is not installed by sync-runtime-dependencies.sh, so updated boxes lack it", pkg, file)
		}
	}
	if !strings.Contains(read("scripts", "ensure-gallery-video.sh"), "qml6-module-qtmultimedia") {
		t.Error("the video module is not installed by its script")
	}
	if app := read("ui", "qtquick", "App.qml"); !strings.Contains(app, `source: active ? "VideoClip.qml" : ""`) || strings.Contains(app, "VideoClip {") {
		t.Error("App.qml must load VideoClip.qml through a Loader only")
	}
	// A missing optional module must cost only the effect, not the whole UI.
	if strings.Contains(read("ui", "qtquick", "App.qml"), "import Qt5Compat") {
		t.Error("App.qml must not import Qt5Compat directly; load StorybookCoverMask.qml through a Loader")
	}
	if !strings.Contains(read("ui", "qtquick", "Main.qml"), "MUPIBOX_UI_LOAD_FAILED") {
		t.Error("Main.qml must log when App.qml fails to load instead of silently keeping the splash")
	}
	if unit := read("deploy", "mupibox-ui.service"); !strings.Contains(unit, "StandardError=journal") {
		t.Error("mupibox-ui.service must send QML errors to the journal, not to tty1 behind the UI")
	}
}

// TestAvailabilityTestMirrorsApp keeps ui/qtquick/tests/tst_availability.qml
// honest: it copies App.qml's availability functions, and a copy that drifts
// would test code the box never runs.
func TestAvailabilityTestMirrorsApp(t *testing.T) {
	app := string(mustReadFile(t, filepath.Join("..", "..", "ui", "qtquick", "App.qml")))
	mirror := string(mustReadFile(t, filepath.Join("..", "..", "ui", "qtquick", "tests", "tst_availability.qml")))
	for _, name := range []string{"itemAvailable(item)", "markInternetUnavailable(now)", "markSpotifyUnready(now)"} {
		want, ok := qmlFunctionBody(app, name)
		if !ok {
			t.Fatalf("App.qml has no function %s", name)
		}
		got, ok := qmlFunctionBody(mirror, name)
		if !ok {
			t.Fatalf("tst_availability.qml has no function %s", name)
		}
		if got != want {
			t.Errorf("tst_availability.qml's %s differs from App.qml:\n%s\nvs\n%s", name, got, want)
		}
	}
}

// qmlFunctionBody returns the body of "function name {...}" with
// whitespace collapsed, matching braces.
func qmlFunctionBody(source, name string) (string, bool) {
	start := strings.Index(source, "function "+name+" {")
	if start < 0 {
		return "", false
	}
	open := start + len("function "+name+" ")
	depth := 0
	for i := open; i < len(source); i++ {
		switch source[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return strings.Join(strings.Fields(source[open:i+1]), " "), true
			}
		}
	}
	return "", false
}

// TestBootSplashPaintsOnlyOnKMSAndNeverHoldsTheUI guards the boot order of the
// splash: a first paint on the firmware framebuffer was blanked again by the
// vc4 takeover (splash, black, splash), so the screen stays black until KMS
// and the splash is painted once; the hold runs in the background so the UI
// does not wait for it.
func TestBootSplashPaintsOnlyOnKMSAndNeverHoldsTheUI(t *testing.T) {
	script := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "boot-splash-handover.sh")))
	if strings.Count(script, "/usr/bin/fbi ") != 1 {
		t.Fatal("the splash must be painted by a single fbi call")
	}
	paint := strings.Index(script, "/usr/bin/fbi ")
	wait := strings.Index(script, "# Wait for vc4 KMS to replace simplefb.")
	call := strings.Index(script, "paint kms")
	if paint < 0 || wait < 0 || call < wait {
		t.Fatal("the splash must wait for vc4 KMS before painting")
	}
	if !strings.Contains(script, `-a -t 1 -1 "$IMAGE" </dev/tty1 >/dev/null 2>&1 &`) {
		t.Fatal("the splash hold must run in the background so the UI can start")
	}
}

// TestStandbyPowerKeyDropInIsWritable: the system agent writes the logind
// drop-in for standby mode; systemd only honours ReadWritePaths entries that
// exist, so every install path must create the directory.
func TestStandbyPowerKeyDropInIsWritable(t *testing.T) {
	unit := string(mustReadFile(t, filepath.Join("..", "..", "deploy", "mupibox-system-agent.service")))
	if !strings.Contains(unit, "-/etc/systemd/logind.conf.d") {
		t.Fatal("system agent cannot write the standby power-button drop-in")
	}
	for _, script := range []string{"sync-runtime-systemd.sh", "install-from-release.sh"} {
		text := string(mustReadFile(t, filepath.Join("..", "..", "scripts", script)))
		if !strings.Contains(text, "install -d -m 0755 /etc/systemd/logind.conf.d") {
			t.Fatalf("%s does not create /etc/systemd/logind.conf.d", script)
		}
	}
}

// TestAdminUpdateRunsHostPreparation: since INST-001 the Admin update did
// not run sync-runtime-systemd.sh, so groups, the standby logind drop-in
// directory, masks and newly enabled units were missing on boxes updated
// from the Admin page. The engine now runs it before the confirmation
// reboot, and the post-confirmation unit runs it again (the bridge for boxes
// whose older updater still skips it); both write the persistent update log.
func TestAdminUpdateRunsHostPreparation(t *testing.T) {
	updaterMain := string(mustReadFile(t, filepath.Join("..", "mupibox-updater", "main.go")))
	if !strings.Contains(updaterMain, `"--reboot-pending"`) || !strings.Contains(updaterMain, "engine.HostSync = hostSync") {
		t.Fatal("the updater does not run the host preparation before the reboot")
	}
	unit := string(mustReadFile(t, filepath.Join("..", "..", "deploy", "mupibox-runtime-dependencies-sync.service")))
	if !strings.Contains(unit, "ExecStart=/opt/mupibox-release/current/scripts/run-post-update-sync.sh") {
		t.Fatal("the post-confirmation unit does not run the host sync")
	}
	post := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "run-post-update-sync.sh")))
	if !strings.Contains(post, `sync-runtime-systemd.sh" "$ROOT" --post-boot`) || !strings.Contains(post, "tee -a") {
		t.Fatal("run-post-update-sync.sh must run the post-boot sync into the update log")
	}
	sync := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "sync-runtime-systemd.sh")))
	for _, want := range []string{`""|--reboot-pending|--post-boot)`, `"$MODE" != "--reboot-pending" && -x "$ROOT/scripts/sync-runtime-dependencies.sh"`, "logind_dir_created=1"} {
		if !strings.Contains(sync, want) {
			t.Fatalf("sync-runtime-systemd.sh misses %q", want)
		}
	}
	stage := string(mustReadFile(t, filepath.Join("..", "..", "release", "runtime-inputs.json")))
	verify := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "verify-device-package.py")))
	if !strings.Contains(stage, "run-post-update-sync.sh") || !strings.Contains(verify, "Incomplete device package") {
		t.Fatal("run-post-update-sync.sh is not shipped")
	}
	wrapper := string(mustReadFile(t, filepath.Join("..", "..", "scripts", "run-artifact-update.sh")))
	if !strings.Contains(wrapper, `exec > >(tee -a "$LOG_DIR/$LOG_NAME") 2>&1`) || !strings.Contains(wrapper, `"$LOG_DIR/current"`) {
		t.Fatal("the update wrapper does not write the persistent update log")
	}
}

func TestAdminQuickControlsDefaultKeepsExplicitDeepLinks(t *testing.T) {
	admin, err := os.ReadFile(filepath.Join("..", "..", "webui", "static", "admin", "admin.js"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(admin)
	if !strings.Contains(js, `const view=document.querySelector('[data-admin-view="'+parts[0]+'"]')?parts[0]:'quick'`) ||
		!strings.Contains(js, "showView(view,parts[1]||adminDefaultSubview(view))") ||
		!strings.Contains(js, "if(location.hash===hash)showView(view,selected);else location.hash=hash") {
		t.Fatal("Plain /admin/ must open Quick controls while explicit Admin hash routes remain navigable")
	}
}

// Unrelated Admin views must never acquire an update overlay from either
// cached update status or a late polling response. Only the actual Updates
// subview is allowed to display the branded update progress panel.
func TestAdminUpdateLoaderOnlyOnUpdatesSubview(t *testing.T) {
	js := string(mustReadFile(t, filepath.Join("..", "..", "webui", "static", "admin", "admin.js")))
	for _, required := range []string{
		"function adminUpdatePageVisible()",
		"section.dataset.activeSubview==='updates'",
		"!section.hidden",
		"if(name!=='maintenance'||requestedSubview!=='updates')",
		"setMupiLoading('update',false);",
		"setMupiLoading('update',running&&adminUpdatePageVisible(),",
		"mupiLoadingTasks.has('update')&&adminUpdatePageVisible()",
	} {
		if !strings.Contains(js, required) {
			t.Errorf("Update overlay route guard missing %q", required)
		}
	}
	if strings.Contains(js, "setMupiLoading('update',running,") {
		t.Error("Update polling must not cover Maintenance overview")
	}
}

func TestMuPiLoadingBrandOverlayIsPackagedAndStateDriven(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(parts ...string) string {
		raw, err := os.ReadFile(filepath.Join(append([]string{root}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	qml := read("ui", "qtquick", "MupiLoading.qml")
	stage := read("release", "runtime-inputs.json")
	main := read("ui", "qtquick", "Main.qml")
	update := read("ui", "qtquick", "Update.qml")
	app := read("ui", "qtquick", "App.qml")
	for _, token := range []string{
		"interval: 700", "loading.visible && !loading.delayElapsed",
		"onVisibleChanged: if (!visible) delayElapsed = false",
		"source: \"assets/mupi-loading-mascot.png\"",
		"source: \"assets/mupi-loading-wordmark.png\"",
		"scrimOpacity: 0.45", "loading.hasProgress",
	} {
		if !strings.Contains(qml, token) {
			t.Errorf("QML loading component missing %q", token)
		}
	}
	for _, asset := range []string{"mupi-loading-mascot.png", "mupi-loading-wordmark.png"} {
		if !strings.Contains(stage, "webui/static/admin/assets/"+asset) {
			t.Errorf("Touch brand asset missing from runtime stage: %s", asset)
		}
	}
	// Keep the branded component packaged for a later opt-in, but no Touch
	// surface should instantiate it. This deliberately does not alter Admin.
	if !strings.Contains(stage, "ui/qtquick/MupiLoading.qml") {
		t.Error("Branded QML loading component must stay staged for future reuse")
	}
	for name, source := range map[string]string{
		"Main.qml":   main,
		"Update.qml": update,
		"App.qml":    app,
	} {
		if strings.Contains(source, "MupiLoading {") {
			t.Errorf("Branded Touch loading must remain disabled in %s", name)
		}
	}
	if !strings.Contains(main, "id: bootSplashImage") ||
		!strings.Contains(main, "visible: opacity > 0.01") {
		t.Error("Original boot image must stay visible until the Touch UI is ready")
	}
	if !strings.Contains(update, "id: statusText") ||
		!strings.Contains(update, "id: progressText") ||
		!strings.Contains(update, "id: track") {
		t.Error("The original update screen must retain status, numeric progress and bar")
	}
	if !strings.Contains(app, "root.galleryBusy ?") ||
		!strings.Contains(app, `root.trUi("gallery.loading_albums")`) {
		t.Error("Gallery must keep its ordinary, non-branded loading label")
	}
	html := read("webui", "static", "admin", "index.html")
	js := read("webui", "static", "admin", "admin.js")
	if !strings.Contains(js, "MUPI_LOADING_DELAY_MS=700") ||
		!strings.Contains(js, "startedAt:previous?.startedAt??Date.now()") ||
		!strings.Contains(js, "mupiLoadingDelayTimer=setTimeout(renderMupiLoading,remaining)") {
		t.Error("Admin loading must wait 700ms and preserve task start across polls")
	}

	css := read("webui", "static", "admin", "admin.css")
	for _, id := range []string{"mupi-loading", "mupi-loading-message", "mupi-loading-detail",
		"mupi-loading-track", "mupi-loading-fill", "mupi-loading-percent", "mupi-loading-dismiss"} {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("Missing Admin loading element %q", id)
		}
	}
	for _, ref := range []string{
		"setMupiLoading('bootstrap',true", "setMupiLoading('bootstrap',false)",
		"setMupiLoading('update',running", "setMupiLoading('update',false)",
		"mupiLoadingDismissed=true",
	} {
		if !strings.Contains(js, ref) {
			t.Errorf("Missing activity lifecycle %q", ref)
		}
	}
	if !strings.Contains(css, "@media (prefers-reduced-motion: reduce)") ||
		!strings.Contains(css, ".mupi-loading[hidden]") {
		t.Error("Missing accessible reduced-motion brand loading styles")
	}
	if strings.Contains(css, "mupi-brand-light-sweep") ||
		strings.Contains(css, ".mupi-loading-brand::after") {
		t.Error("Admin brand loader must not draw an animated highlight across the mascot or wordmark")
	}
	start := strings.Index(css, ".mupi-loading {")
	end := strings.Index(css, ".mupi-loading-content {")
	if start < 0 || end <= start {
		t.Fatal("Admin brand overlay styles missing")
	}
	overlayCSS := css[start:end]
	if !strings.Contains(overlayCSS, "background: rgba(7, 10, 18, 0.45);") ||
		!strings.Contains(overlayCSS, "backdrop-filter: none;") ||
		!strings.Contains(overlayCSS, "pointer-events: none;") ||
		strings.Contains(overlayCSS, "radial-gradient(") {
		t.Error("Admin loading overlay must dim the current page by 45 percent without blurring it or blocking underlying controls")
	}
	for _, selector := range []string{
		".mupi-loading-content > #mupi-loading-message",
		".mupi-loading-content > #mupi-loading-detail",
		".mupi-loading-content > #mupi-loading-percent",
		".mupi-loading-content > #mupi-loading-dismiss",
		"pointer-events: auto;",
		".mupi-loading-track[data-determinate=\"true\"]",
	} {
		if !strings.Contains(css, selector) {
			t.Errorf("Loading status and progress must remain visible and optional dismissal clickable: missing %s", selector)
		}
	}
	if strings.Contains(css, ".mupi-loading-content > #mupi-loading-track,") ||
		strings.Contains(css, ".mupi-loading-content > #mupi-loading-dismiss { display: none !important; }") {
		t.Error("Admin operation text, progress or dismiss button must not be visually hidden")
	}
	for _, imageName := range []string{"mupi-loading-mascot.png", "mupi-loading-wordmark.png"} {
		asset := filepath.Join(root, "webui", "static", "admin", "assets", imageName)
		info, err := os.Stat(asset)
		if err != nil || info.Size() < 500 {
			t.Errorf("Admin branded loading art missing: %s (%v)", asset, err)
		}
		if !strings.Contains(html, "/admin/assets/"+imageName) {
			t.Errorf("Branded loading art not referenced by Admin: %s", imageName)
		}
		file, err := os.Open(asset)
		if err != nil {
			t.Fatal(err)
		}
		image, err := png.Decode(file)
		file.Close()
		if err != nil {
			t.Fatalf("Invalid transparent PNG %s: %v", imageName, err)
		}
		_, _, _, alpha := image.At(image.Bounds().Min.X, image.Bounds().Min.Y).RGBA()
		if alpha != 0 {
			t.Errorf("Branded image must have a transparent corner: %s", imageName)
		}
	}
	if strings.Contains(html, ".webp") || strings.Contains(css, "mask-image: radial-gradient(ellipse 73% 75%") {
		t.Error("Admin loading must use the genuine transparent PNGs without radial masks or stale image references")
	}
	if strings.Contains(html, "mupi-loading-word\"") {
		t.Error("Generic font-only loading brand should be replaced by original logo")
	}
}

// Optional Dashboard config writes must use a freshly mounted directory,
// not weaker sandbox permissions on the persistent system agent.

func TestFanHardwarePWMAdminOptInFlow(t *testing.T) {
	root := filepath.Join("..", "..")
	html := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "index.html")))
	js := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "admin.js")))
	for _, value := range []string{
		"id=\"fan-pwm-status\"", "id=\"fan-pwm-activate\"", "id=\"fan-pwm-reboot\"",
	} {
		if !strings.Contains(html, value) {
			t.Errorf("Admin fan PWM control missing: %s", value)
		}
	}
	for _, value := range []string{
		"async function loadFanPWMStatus()",
		"async function activateFanPWM()",
		"window.confirm(t('fan_pwm_confirm'",
		"request('/api/admin/fan/pwm',{method:'POST'",
		"$('fan-pwm-activate').onclick=activateFanPWM;",
		"void loadFanPWMStatus();",
	} {
		if !strings.Contains(js, value) {
			t.Errorf("Fan PWM setup is not explicit and user-confirmed: %s", value)
		}
	}
}

// The overlay is shared by fan and power LED. Keep a single reversible
// control with explicit confirmation and a link from the LED settings.
func TestFanPWMAdminDisableAndSharedLEDLayout(t *testing.T) {
	root := filepath.Join("..", "..")
	html := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "index.html")))
	js := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "admin.js")))
	css := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "admin.css")))
	for _, token := range []string{
		"id=\"fan-pwm-deactivate\"", "id=\"fan-pwm-settings\"",
		"class=\"fan-settings-stack\"", "data-i18n=\"fan_curve_title\"",
		"data-i18n=\"fan_diagnostics_title\"", "href=\"#hardware/fan\"",
		"data-i18n=\"buttons_pwm_shared_hint\"",
	} {
		if !strings.Contains(html, token) {
			t.Errorf("Fan/LED UI missing %q", token)
		}
	}
	for _, token := range []string{
		"async function deactivateFanPWM()",
		"window.confirm(t('fan_pwm_disable_confirm'",
		"request('/api/admin/fan/pwm',{method:'DELETE'})",
		"disable.hidden=!data.can_disable;",
		"$('fan-pwm-deactivate').onclick=deactivateFanPWM;",
	} {
		if !strings.Contains(js, token) {
			t.Errorf("Safe reverse PWM setup UI missing %q", token)
		}
	}
	for _, token := range []string{
		".fan-settings-stack { display:grid; gap:18px;",
		".fan-settings-block { min-width:0; padding:18px 20px;",
		"@media(max-width:720px)",
	} {
		if !strings.Contains(css, token) {
			t.Errorf("Fan spacing/responsive styles missing %q", token)
		}
	}
}

// The experimental SD controller switch is not exposed in Admin. The
// protected host-agent recovery path remains available for servicing old
// installations that previously opted in.
func TestSDControllerOptionNotExposedInAdmin(t *testing.T) {
	root := filepath.Join("..", "..")
	html := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "index.html")))
	js := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "admin.js")))
	css := string(mustReadFile(t, filepath.Join(root, "webui", "static", "admin", "admin.css")))
	for name, source := range map[string]string{"html": html, "js": js, "css": css} {
		for _, value := range []string{"sd-controller-settings", "sd-controller-disable", "sd-controller-restore", "sd_controller_title", "loadSDControllerStatus"} {
			if strings.Contains(source, value) {
				t.Errorf("unused SD controller option leaked into Admin %s: %s", name, value)
			}
		}
	}
	if !strings.Contains(html, "id=\"bootloader-settings\"") ||
		!strings.Contains(js, "loadBootloader();") {
		t.Fatal("removing SD controller controls must preserve EEPROM boot order Admin features")
	}
}

// TestSpotifyPartialQueueNeverPretendsToBeFull makes the distinction
// between Spotify's own playback context and MuPiBox's incomplete metadata
// view visible in the only QML file actually deployed on the device.
func TestSpotifyPartialQueueNeverPretendsToBeFull(t *testing.T) {
	app := string(mustReadFile(t, filepath.Join("..", "..", "ui", "qtquick", "App.qml")))
	for _, marker := range []string{
		"property bool spotifyQueueComplete: true",
		"property string spotifyQueueIncompleteReason:",
		"data.incomplete_reason",
		"spotifyQueueCompletionPoll",
		`root.trUi("spotify.track_limit")`,
		`root.trUi("spotify.partial_tracklist")`,
		"_spotifyQueueRequestFor",
	} {
		if !strings.Contains(app, marker) {
			t.Errorf("partial Spotify queue support missing %q", marker)
		}
	}
	spotifySource := string(mustReadFile(t, filepath.Join("..", "..", "internal", "server", "spotify_content.go")))
	if !strings.Contains(spotifySource, "home.SpotifyPlayURI = \"spotify:\" + item.ProviderType + \":\" + item.ProviderID") {
		t.Fatal("a saved Spotify playlist must play its full context URI, not the partial embed list")
	}
}

// Keep the minimal native-QML home scroll test tied to the deployed logic.
// This regression covers a status tick with the same categories and an
// actual content change: neither may snap the Home ListView to row one.
func TestHomeScrollRegressionMirrorsApp(t *testing.T) {
	app := string(mustReadFile(t, filepath.Join("..", "..", "ui", "qtquick", "App.qml")))
	mirror := string(mustReadFile(t, filepath.Join("..", "..", "ui", "qtquick", "tests", "tst_homescroll.qml")))
	name := "refreshHomeVisibleCategories(contentChanged)"
	actual, ok := qmlFunctionBody(app, name)
	if !ok {
		t.Fatal("App.qml lost stable home model refresh")
	}
	expected, ok := qmlFunctionBody(mirror, name)
	if !ok || actual != expected {
		t.Fatalf("Home scroll test no longer mirrors the deployed function; update together")
	}
	if !strings.Contains(app, "model: root.homeVisibleCategories") ||
		strings.Contains(app, "model: root.categories.filter") {
		t.Fatal("Home ListView still has an unstable status-dependent JS-array model")
	}
}
