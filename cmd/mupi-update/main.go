// Command mupi-update is the beginner-friendly terminal frontend to the
// shared manifest/artifact update engine. Interactive use prefers whiptail
// (available on DietPi); non-interactive flags remain available for automation.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"mupibox/internal/updater"
)

const (
	statusPath            = "/var/lib/mupibox-ng/updates/status.json"
	updaterPath           = "/opt/mupibox-release/current/bin/mupibox-updater"
	postUpdateSyncPath    = "/opt/mupibox-release/current/scripts/sync-runtime-systemd.sh"
	defaultManifestSource = "https://releases.mupibox.de/manifest.json"
	defaultDatabasePath   = "/var/lib/mupibox-ng/mupibox.db"
)

type configuredUpdateSettings struct {
	Channel        string `json:"channel"`
	ManifestSource string `json:"manifest_source"`
}

func main() {
	manifestOverride := flag.String("manifest", "", "override manifest source (https:// URL or file:// path)")
	channelOverride := flag.String("channel", "", "override update channel (auto|stable|alpha|test|development)")
	nonInteractive := flag.String("install", "", "non-interactive: install this exact published version")
	flag.Parse()

	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "mupi-update must be run as root (sudo mupi-update).")
		os.Exit(1)
	}

	configured := loadConfiguredUpdateSettings(defaultDatabasePath)
	manifestSource := firstNonEmpty(strings.TrimSpace(*manifestOverride), configured.ManifestSource, defaultManifestSource)
	channel := firstValidChannel(strings.TrimSpace(*channelOverride), configured.Channel, string(updater.ChannelAuto))

	layout := updater.Layout{Root: "/opt/mupibox-release"}
	current, _ := layout.CurrentVersion()
	if current == "" {
		current = "(unknown)"
	}

	if strings.TrimSpace(*nonInteractive) != "" {
		os.Exit(runInstall(manifestSource, channel, strings.TrimSpace(*nonInteractive)))
	}

	if terminalInteractive() {
		if _, err := exec.LookPath("whiptail"); err == nil {
			os.Exit(runTUI(current, manifestSource, channel))
		}
	}
	os.Exit(runPlainInteractive(current, manifestSource, channel))
}

func manifestSourceOrDefault(source string) string {
	source = strings.TrimSpace(source)
	if source == "" {
		return defaultManifestSource
	}
	return source
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func validChannel(value string) bool {
	switch value {
	case "auto", "stable", "alpha", "test", "development":
		return true
	default:
		return false
	}
}

func firstValidChannel(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if validChannel(value) {
			return value
		}
	}
	return string(updater.ChannelAuto)
}

// loadConfiguredUpdateSettings reads only box.settings.update from SQLite.
// mupi-update is root-run, so opening the application DB through the normal
// Store would risk creating root-owned SQLite WAL/SHM files. Python's sqlite3
// opens the database explicitly mode=ro instead, making this lookup side-effect
// free. Failure is intentionally non-fatal: the public automatic release
// defaults remain usable even when the settings DB is unavailable.
func loadConfiguredUpdateSettings(databasePath string) configuredUpdateSettings {
	fallback := configuredUpdateSettings{Channel: string(updater.ChannelAuto), ManifestSource: defaultManifestSource}
	const script = `import json, sqlite3, sys
db = sys.argv[1]
con = sqlite3.connect("file:" + db + "?mode=ro", uri=True)
row = con.execute("SELECT value FROM settings WHERE key='box.settings'").fetchone()
con.close()
if not row:
    raise SystemExit(2)
data = json.loads(row[0])
update = data.get("update") or {}
print(json.dumps({
    "channel": update.get("channel", ""),
    "manifest_source": update.get("manifest_source", "")
}))`
	output, err := exec.Command("python3", "-c", script, databasePath).Output()
	if err != nil {
		return fallback
	}
	var configured configuredUpdateSettings
	if err := json.Unmarshal(output, &configured); err != nil {
		return fallback
	}
	configured.Channel = firstValidChannel(configured.Channel, fallback.Channel)
	configured.ManifestSource = firstNonEmpty(configured.ManifestSource, fallback.ManifestSource)
	return configured
}

func terminalInteractive() bool {
	for _, file := range []*os.File{os.Stdin, os.Stderr} {
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

func runWhiptail(args ...string) (string, bool, error) {
	// Keep whiptail's screen I/O attached directly to the controlling TTY.
	// Capturing stdout while also using --output-fd 1 can make the entire
	// newt UI invisible on some SSH/PuTTY combinations. File descriptor 3 is
	// reserved only for the selected value, leaving stdout/stderr untouched.
	resultRead, resultWrite, err := os.Pipe()
	if err != nil {
		return "", false, err
	}
	defer resultRead.Close()

	all := append([]string{"--output-fd", "3"}, args...)
	cmd := exec.Command("whiptail", all...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{resultWrite}
	err = cmd.Run()
	_ = resultWrite.Close()

	var out bytes.Buffer
	if _, readErr := out.ReadFrom(resultRead); readErr != nil && err == nil {
		err = readErr
	}
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && (exitErr.ExitCode() == 1 || exitErr.ExitCode() == 255) {
			return "", false, nil
		}
		return "", false, err
	}
	return strings.TrimSpace(out.String()), true, nil
}

func tuiMessage(title, message string) {
	_, _, _ = runWhiptail("--title", title, "--msgbox", message, "12", "78")
}

func tuiConfirm(title, message string) bool {
	_, ok, err := runWhiptail("--title", title, "--yesno", message, "16", "82")
	return err == nil && ok
}

func tuiInput(title, prompt, initial string) (string, bool) {
	value, ok, err := runWhiptail("--title", title, "--inputbox", prompt, "12", "82", initial)
	return strings.TrimSpace(value), err == nil && ok
}

func tuiMenu(title, prompt string, items ...string) (string, bool) {
	value, ok, err := runWhiptail(append([]string{"--title", title, "--menu", prompt, "22", "92", "14"}, items...)...)
	return strings.TrimSpace(value), err == nil && ok
}

func runTUI(current, manifestSource, configuredChannel string) int {
	for {
		sourceLine := manifestSource
		if sourceLine == defaultManifestSource {
			sourceLine = "official releases.mupibox.de"
		}
		choice, ok := tuiMenu(
			"MuPiBox Update",
			fmt.Sprintf("Current version: %s\nConfigured channel: %s\nSource: %s\n\nChoose target:", current, configuredChannel, sourceLine),
			"auto", "Automatic (Stable > Alpha > Test > Development)",
			"stable", "Stable release",
			"alpha", "Alpha release",
			"test", "Test release",
			"development", "Development release",
			"specific", "Specific published version",
			"advanced", "Advanced manifest/version",
			"cancel", "Cancel",
		)
		if !ok || choice == "cancel" {
			return 0
		}
		switch choice {
		case "auto", "stable", "alpha", "test", "development":
			code, stay := tuiInstallLatest(current, manifestSource, updater.Channel(choice))
			if !stay {
				return code
			}
		case "specific":
			code, stay := tuiInstallSpecific(current, manifestSource)
			if !stay {
				return code
			}
		case "advanced":
			code, stay := tuiInstallAdvanced(current, manifestSource, configuredChannel)
			if !stay {
				return code
			}
		}
	}
}

func tuiInstallLatest(current, manifestSource string, channel updater.Channel) (int, bool) {
	engine := updater.New(updater.Layout{Root: "/opt/mupibox-release"}, updater.PersistentPaths{}, "", nil, nil, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	release, available, err := engine.Check(ctx, manifestSource, channel)
	if err != nil {
		tuiMessage("MuPiBox Update", "Could not check releases:\n\n"+err.Error())
		return 1, true
	}
	if release == nil {
		tuiMessage("MuPiBox Update", "No release is published on channel "+string(channel)+".")
		return 0, true
	}
	if release.Version == current {
		tuiMessage("MuPiBox Update", "Already installed:\n\n"+release.Version)
		return 0, true
	}
	// "Install latest" must never downgrade (audit E4); an older version is
	// only reachable through the explicit "specific version" entry.
	if !available {
		tuiMessage("MuPiBox Update", "No newer release on channel "+string(channel)+".\n\nInstalled: "+current+"\nPublished: "+release.Version+"\n\nUse \"Specific published version\" to install an older release deliberately.")
		return 0, true
	}
	warning := ""
	if channel != updater.ChannelStable {
		warning = "\n\nWARNING: This is not a Stable release and may contain unfinished changes."
	}
	if !tuiConfirm("Confirm update", fmt.Sprintf("Current: %s\nTarget: %s\nChannel: %s%s\n\nInstall this release?", current, release.Version, channel, warning)) {
		return 0, true
	}
	code := runInstall(manifestSource, string(channel), release.Version)
	if code == 0 {
		tuiMessage("MuPiBox Update", "Update completed successfully.\n\nInstalled: "+release.Version)
	} else {
		tuiMessage("MuPiBox Update", "Update failed. The updater status contains the failure/rollback result.")
	}
	return code, false
}

func tuiInstallSpecific(current, manifestSource string) (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	history, err := updater.LoadReleaseHistory(ctx, manifestSource)
	if err != nil {
		tuiMessage("Specific version", "Could not load the signed release history:\n\n"+err.Error())
		return 1, true
	}
	if len(history.Releases) == 0 {
		tuiMessage("Specific version", "No published releases are available.")
		return 0, true
	}
	limit := len(history.Releases)
	if limit > 30 {
		limit = 30
	}
	items := make([]string, 0, limit*2)
	entries := make(map[string]updater.ReleaseHistoryEntry, limit)
	for i := 0; i < limit; i++ {
		entry := history.Releases[i]
		key := fmt.Sprintf("%d", i+1)
		date := entry.PublishedAt
		if len(date) > 10 {
			date = date[:10]
		}
		items = append(items, key, fmt.Sprintf("%s  [%s]  %s", entry.Version, entry.Channel, date))
		entries[key] = entry
	}
	choice, ok := tuiMenu("Specific version", fmt.Sprintf("Current version: %s\nChoose one of the published signed releases:", current), items...)
	if !ok {
		return 0, true
	}
	entry, exists := entries[choice]
	if !exists {
		return 1, true
	}
	warning := ""
	if entry.Channel != updater.ChannelStable {
		warning = "\n\nWARNING: This is not a Stable release."
	}
	if !tuiConfirm("Confirm version switch", fmt.Sprintf("Current: %s\nTarget: %s\nChannel: %s%s\n\nSwitch to this release?", current, entry.Version, entry.Channel, warning)) {
		return 0, true
	}
	code := runInstall(manifestSource, string(entry.Channel), entry.Version)
	if code == 0 {
		tuiMessage("MuPiBox Update", "Version switch completed successfully.\n\nInstalled: "+entry.Version)
	} else {
		tuiMessage("MuPiBox Update", "Version switch failed. Check updater status for rollback details.")
	}
	return code, false
}

func tuiInstallAdvanced(current, manifestSource, configuredChannel string) (int, bool) {
	if !tuiConfirm("Advanced update", "Advanced mode accepts a custom manifest source and exact version.\n\nOnly continue if you trust the source. Custom/local manifests do not receive the official releases.mupibox.de signature requirement.") {
		return 0, true
	}
	source, ok := tuiInput("Advanced update", "Manifest source (https:// or file://):", manifestSource)
	if !ok || source == "" {
		return 0, true
	}
	channel, ok := tuiMenu(
		"Advanced update",
		"Select the channel that contains the exact version:",
		"stable", "Stable",
		"development", "Development",
		"test", "Test",
		"alpha", "Alpha",
	)
	if !ok {
		return 0, true
	}
	if !validChannel(channel) {
		channel = firstValidChannel(configuredChannel, string(updater.ChannelAuto))
	}
	version, ok := tuiInput("Advanced update", "Exact published version:", "")
	if !ok || version == "" {
		return 0, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	release, err := updater.ResolveExactRelease(ctx, source, updater.Channel(channel), version)
	if err != nil {
		tuiMessage("Advanced update", "The requested release could not be verified/resolved:\n\n"+err.Error())
		return 1, true
	}
	if !tuiConfirm("Confirm advanced update", fmt.Sprintf("Current: %s\nTarget: %s\nChannel: %s\nManifest: %s\n\nInstall this exact release?", current, release.Version, channel, source)) {
		return 0, true
	}
	code := runInstall(source, channel, release.Version)
	if code == 0 {
		tuiMessage("MuPiBox Update", "Advanced update completed successfully.\n\nInstalled: "+release.Version)
	} else {
		tuiMessage("MuPiBox Update", "Advanced update failed. Check updater status for rollback details.")
	}
	return code, false
}

func runPlainInteractive(current, manifestSource, channel string) int {
	fmt.Println("MuPiBox Update")
	fmt.Println()
	fmt.Printf("Current version: %s\n", current)
	fmt.Printf("Current channel: %s\n", channel)
	fmt.Println()

	engine := updater.New(updater.Layout{Root: "/opt/mupibox-release"}, updater.PersistentPaths{}, "", nil, nil, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	release, available, err := engine.Check(ctx, manifestSource, updater.Channel(channel))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Could not check for updates:", err)
		return 1
	}
	if release == nil {
		fmt.Println("Nothing published on this channel yet.")
		return 0
	}
	if !available {
		fmt.Printf("Already up to date at %s.\n", release.Version)
		return 0
	}

	fmt.Printf("Available: %s\n", release.Version)
	if release.Notes != "" {
		fmt.Printf("Notes: %s\n", release.Notes)
	}
	fmt.Println()
	fmt.Println("[ i ] Update to " + release.Version)
	fmt.Println("[ c ] Cancel")
	fmt.Print("> ")
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	if strings.EqualFold(strings.TrimSpace(line), "i") {
		return runInstall(manifestSource, channel, release.Version)
	}
	fmt.Println("Cancelled.")
	return 0
}

// runInstall shells out to cmd/mupibox-updater -- the one privileged
// orchestrator -- and then runs the activated release's idempotent runtime sync.
func runInstall(manifestSource, channel, version string) int {
	cmd := exec.Command(updaterPath,
		"-manifest="+manifestSource,
		"-channel="+channel,
		"-expect-version="+version,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "Update failed:", err)
		return 1
	}
	if err := runPostUpdateSync(); err != nil {
		fmt.Fprintln(os.Stderr, "Update installed, but runtime synchronization failed:", err)
		return 1
	}
	return 0
}

func runPostUpdateSync() error {
	if _, err := os.Stat(postUpdateSyncPath); err != nil {
		return fmt.Errorf("target release sync script unavailable: %w", err)
	}
	cmd := exec.Command("bash", postUpdateSyncPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
