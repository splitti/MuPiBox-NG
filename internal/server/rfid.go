package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	ardsoundsprovider "mupibox/internal/providers/ardsounds"
	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

// defaultRFIDSysfsRoot is where DetectCandidateReaders looks for evdev
// devices in production; tests override RFIDSysfsRoot on API directly.
const defaultRFIDSysfsRoot = "/sys/class/input"

// defaultRFIDByIDRoot is where udev keeps stable per-device symlinks in
// production (see internal/rfid.DeviceIdentity's ByID field); tests
// override RFIDByIDRoot on API directly, same pattern as RFIDSysfsRoot.
const defaultRFIDByIDRoot = "/dev/input/by-id"
const defaultRFIDSerialByIDRoot = "/dev/serial/by-id"
const defaultRFIDDevRoot = "/dev"

// errRFIDReaderNotPresent is StartRFIDReaderFromSettings' distinguishable
// "nothing to do" outcome: the configured reader simply is not plugged in
// right now. Never logged as an error by callers -- see cmd/mupibox's
// startup wiring and docs "Reader temporär abwesend -> klarer Status,
// kein Crash".
var errRFIDReaderNotPresent = errors.New("rfid reader not currently connected")

// validRFIDDevicePath restricts the admin-supplied device_path (see
// registerRFIDRoutes' POST /api/admin/rfid/reader) to an actual evdev
// input device node. Without this, an authenticated admin's device_path
// input would be passed straight to os.OpenFile with no restriction at
// all -- not exploitable for disclosure (the file is only opened
// read-only and scanned for evdev-shaped structs, never echoed back), but
// still an unnecessary path-traversal-shaped gap the project's own rule
// explicitly calls out: "Device-Pfade ebenfalls nicht ungeprüft aus
// Webeingaben übernehmen".
var validRFIDDevicePath = regexp.MustCompile(`^/dev/input/event[0-9]+$`)
var validPN532SerialPath = regexp.MustCompile(`^/dev/(?:tty(?:USB|ACM)[0-9]+|serial/by-id/[A-Za-z0-9._:+-]+)$`)
var validRC522SPIPath = regexp.MustCompile(`^/dev/spidev0\.[01]$`)
var validPN532I2CPath = regexp.MustCompile(`^/dev/i2c-1$`)
var validPN532GPIOUARTPath = regexp.MustCompile(`^/dev/(?:serial0|ttyAMA0|ttyS0)$`)

// RFIDReaderFactory opens a concrete Reader for a selected device. The
// production default (see cmd/mupibox's wiring) is
// rfid.NewHIDKeyboardWedgeReader; tests inject a fake so no real
// /dev/input access is ever needed to exercise this file.
type RFIDReaderFactory func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error)

// rfidState is the live (non-persisted) RFID runtime state: which reader is
// currently open and the learn-mode workflow's in-flight capture. Bindings
// themselves live in the store (see internal/store/rfid.go); this is only
// "what is happening right now".
type rfidState struct {
	mu sync.Mutex
	// Scans are serialized across reconnecting readers while playback is
	// starting. mu itself is never held across an audio/provider operation.
	scanMu           sync.Mutex
	lastPlayedUID    string
	lastPlayedAt     time.Time
	lastWasRestart   bool
	appLaunchID      string
	appLaunchUntil   time.Time
	playerGeneration uint64
	playerUntil      time.Time
	lastAppTag       string
	lastAppScan      time.Time
	cardPlayback     rfidCardPlayback
	reader           rfid.Reader
	learnMode        bool
	learnStartedAt   time.Time
	learnExpired     bool
	learnedTagUID    string
	learnedAt        time.Time
	// lastConnectError records the outcome of the most recent
	// (re)connect attempt for the admin status endpoint -- in particular
	// rfid.ErrAmbiguousReader, which must be surfaced rather than
	// silently retried forever (see docs "mehrere passende Geräte ->
	// eindeutig behandeln"). Cleared on every successful StartRFIDReader.
	lastConnectError error
	// Last failed selection is separate from the still-active reader and is
	// only shown as a fallback when the attempted connection failed.
	lastAttempt *rfid.ReaderInfo
}

// rfidLearnTimeout ends a learn mode nobody finished: after it, cards play
// their binding again instead of being swallowed by a forgotten admin tab.
const rfidLearnTimeout = 60 * time.Second

// rfidLearnedTagTTL limits how long a captured card may still be saved.
const rfidLearnedTagTTL = 10 * time.Minute

// An actual second scan, not an HID duplicate shortly after the first.
// Readers already suppress duplicates (default 1.5s), this adds a second
// safeguard against rapid retransmissions without needing card-removal APIs.
const rfidDoubleScanWindow = 10 * time.Second
const rfidRepeatScanMinGap = 2 * time.Second

// scanReplayDecision must be called with s.mu held. A different card or an
// expired window begins a new pair. The third scan after a restart begins a
// new pair as well (resume -> restart -> resume).
func (s *rfidState) scanReplayDecision(tag string, now time.Time, enabled bool) (restart, ignore bool) {
	if !enabled {
		return false, false
	}
	if tag != s.lastPlayedUID || s.lastPlayedAt.IsZero() {
		return false, false
	}
	elapsed := now.Sub(s.lastPlayedAt)
	if elapsed >= 0 && elapsed < rfidRepeatScanMinGap {
		return false, true
	}
	if elapsed > rfidDoubleScanWindow || elapsed < 0 || s.lastWasRestart {
		return false, false
	}
	return true, false
}

func (s *rfidState) clearScanReplay() {
	s.lastPlayedUID = ""
	s.lastPlayedAt = time.Time{}
	s.lastWasRestart = false
}

// expireLearnLocked ends a timed-out learn mode and forgets a captured card
// that was never saved. Caller holds s.mu.
func (s *rfidState) expireLearnLocked(now time.Time) {
	if s.learnMode && now.Sub(s.learnStartedAt) > rfidLearnTimeout {
		s.learnMode = false
		s.learnExpired = true
	}
	if s.learnedTagUID != "" && now.Sub(s.learnedAt) > rfidLearnedTagTTL {
		s.learnedTagUID = ""
	}
}

// finishLearn ends learn mode and drops the captured card.
func (s *rfidState) finishLearn() {
	s.mu.Lock()
	s.learnMode = false
	s.learnExpired = false
	s.learnedTagUID = ""
	s.mu.Unlock()
}

func (a *API) rfidLazyInit() *rfidState {
	a.rfidStateInit.Do(func() { a.rfidStateValue = &rfidState{} })
	return a.rfidStateValue
}

func (a *API) rfidReaderFactory(readerType rfid.ReaderType) RFIDReaderFactory {
	switch readerType {
	case rfid.ReaderTypePN5180SPI:
		if a.PN5180ReaderFactory != nil {
			return a.PN5180ReaderFactory
		}
		return a.openPN5180
	case rfid.ReaderTypePN532I2C:
		if a.PN532I2CReaderFactory != nil {
			return a.PN532I2CReaderFactory
		}
		return func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
			return rfid.NewPN532I2CReader(readerID, devicePath, name, time.Duration(debounceMS)*time.Millisecond)
		}
	case rfid.ReaderTypePN532SPI:
		if a.PN532SPIReaderFactory != nil {
			return a.PN532SPIReaderFactory
		}
		return func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
			return rfid.NewPN532SPIReader(readerID, devicePath, name, time.Duration(debounceMS)*time.Millisecond)
		}
	case rfid.ReaderTypePN532GPIOUART:
		if a.PN532GPIOUARTReaderFactory != nil {
			return a.PN532GPIOUARTReaderFactory
		}
		return func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
			return rfid.NewPN532GPIOUARTReader(readerID, devicePath, name, time.Duration(debounceMS)*time.Millisecond)
		}
	case rfid.ReaderTypeRC522SPI:
		if a.RC522ReaderFactory != nil {
			return a.RC522ReaderFactory
		}
		return func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
			return rfid.NewRC522SPIReader(readerID, devicePath, name, time.Duration(debounceMS)*time.Millisecond)
		}
	case rfid.ReaderTypePN532UART:
		if a.PN532ReaderFactory != nil {
			return a.PN532ReaderFactory
		}
		return func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
			return rfid.NewPN532UARTReader(readerID, devicePath, name, time.Duration(debounceMS)*time.Millisecond)
		}
	default:
		if a.RFIDReaderFactory != nil {
			return a.RFIDReaderFactory
		}
		return func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
			return rfid.NewHIDKeyboardWedgeReader(readerID, devicePath, name, time.Duration(debounceMS)*time.Millisecond)
		}
	}
}

func (a *API) rfidSysfsRoot() string {
	if a.RFIDSysfsRoot != "" {
		return a.RFIDSysfsRoot
	}
	return defaultRFIDSysfsRoot
}

func (a *API) rfidByIDRoot() string {
	if a.RFIDByIDRoot != "" {
		return a.RFIDByIDRoot
	}
	return defaultRFIDByIDRoot
}

func (a *API) rfidSerialByIDRoot() string {
	if a.RFIDSerialByIDRoot != "" {
		return a.RFIDSerialByIDRoot
	}
	return defaultRFIDSerialByIDRoot
}

func (a *API) rfidDevRoot() string {
	if a.RFIDDevRoot != "" {
		return a.RFIDDevRoot
	}
	return defaultRFIDDevRoot
}

func normalizeRFIDReaderType(readerType rfid.ReaderType) rfid.ReaderType {
	if readerType == "" {
		return rfid.ReaderTypeHIDKeyboardWedge
	}
	return readerType
}

// StartRFIDReader opens devicePath as the active reader, persists the
// selection (so the admin portal can show "which reader" across restarts)
// -- including a freshly (re)computed DeviceIdentity for devicePath, so
// every explicit selection (an admin picking a candidate, or a successful
// migration fallback in StartRFIDReaderFromSettings) keeps the stored
// identity in sync with reality -- and starts consuming its tag events in
// the background. Replaces any previously open reader (closing it first)
// -- there is always at most one active reader.
//
// devicePath is trusted here: this is called either with a path the admin
// just picked from DetectCandidateReaders' own live scan, or with a path
// StartRFIDReaderFromSettings itself just re-resolved from a stored
// identity -- never with an unvalidated raw path from settings.
func (a *API) StartRFIDReader(devicePath, name string) (rfid.ReaderInfo, error) {
	return a.StartRFIDReaderWithType(rfid.ReaderTypeHIDKeyboardWedge, devicePath, name)
}

// StartRFIDReaderWithType opens either the legacy USB-HID keyboard-wedge
// reader or a PN532 exposed through USB/UART. The selected type is persisted
// so the same transport is restored after a reboot.
func (a *API) StartRFIDReaderWithType(readerType rfid.ReaderType, devicePath, name string) (rfid.ReaderInfo, error) {
	readerType = normalizeRFIDReaderType(readerType)
	if readerType != rfid.ReaderTypeHIDKeyboardWedge && readerType != rfid.ReaderTypePN532UART && readerType != rfid.ReaderTypeRC522SPI && readerType != rfid.ReaderTypePN532SPI && readerType != rfid.ReaderTypePN532GPIOUART && readerType != rfid.ReaderTypePN532I2C && readerType != rfid.ReaderTypePN5180SPI {
		return rfid.ReaderInfo{}, fmt.Errorf("unsupported rfid reader type %q", readerType)
	}

	if readerType == rfid.ReaderTypeHIDKeyboardWedge && a.Store != nil {
		if r, err := a.Store.LoadRemoteSettings(); err == nil && a.inputOwnedBy(r.Address, devicePath) {
			return rfid.ReaderInfo{}, errors.New("this device is the selected remote control")
		}
	}

	state := a.rfidLazyInit()
	settings, ok, err := a.currentBoxSettingsOrDefault()
	if err != nil {
		return rfid.ReaderInfo{}, err
	}
	debounceMS := settings.RFID.DebounceMS
	readerID := "reader-" + string(readerType) + "-" + devicePath
	// The same device, or a PN5180 with its exclusively held GPIO lines,
	// cannot be opened a second time: let go of the old reader first.
	state.mu.Lock()
	var held rfid.Reader
	if state.reader != nil {
		if info := state.reader.Info(); info.DevicePath == devicePath || info.Type == rfid.ReaderTypePN5180SPI {
			held, state.reader = state.reader, nil
		}
	}
	state.mu.Unlock()
	if held != nil {
		_ = held.Close()
	}
	reader, err := a.rfidReaderFactory(readerType)(readerID, devicePath, name, debounceMS)
	if err != nil {
		attempted := rfid.ReaderInfo{
			ReaderID: readerID, Type: readerType, DevicePath: devicePath,
			Name: name, Status: rfid.ReaderStatusDisconnected,
		}
		state.mu.Lock()
		state.lastConnectError = err
		state.lastAttempt = &attempted
		state.mu.Unlock()
		return rfid.ReaderInfo{}, err
	}

	if reporter, can := reader.(rfid.RemovalReporter); can {
		reporter.ReportRemovals(func() bool { return a.rfidRemoveAction() != "" })
	}

	state.mu.Lock()
	old := state.reader
	state.reader = reader
	state.lastConnectError = nil
	state.lastAttempt = nil
	state.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}

	a.runBackground(func(ctx context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case ev, chOk := <-reader.Events():
				if !chOk {
					return
				}
				a.handleRFIDTag(ev)
			}
		}
	})

	if ok && a.Store != nil {
		settings.RFID.SelectedReaderID = readerID
		settings.RFID.SelectedReaderType = string(readerType)
		settings.RFID.SelectedReaderDevicePath = devicePath
		settings.RFID.SelectedReaderName = name
		if readerType == rfid.ReaderTypeHIDKeyboardWedge {
			settings.RFID.SelectedReaderIdentity = store.RFIDReaderIdentity{}
			if identity, found := rfid.IdentityForDevicePath(a.rfidSysfsRoot(), a.rfidByIDRoot(), devicePath); found {
				settings.RFID.SelectedReaderIdentity = store.RFIDReaderIdentity(identity)
			}
		} else {
			// PN532 USB/UART candidates prefer /dev/serial/by-id, which is
			// itself the stable identity. An evdev identity must never leak
			// across when switching reader types.
			settings.RFID.SelectedReaderIdentity = store.RFIDReaderIdentity{}
		}
		_ = a.Store.SaveBoxSettings(settings)
	}
	return reader.Info(), nil
}

// StartRFIDReaderFromSettings restores the selected transport. HID readers
// keep their existing stable evdev identity/re-resolution. PN532 USB/UART
// uses the persisted serial path; candidate detection prefers
// /dev/serial/by-id so that path remains stable across ttyUSB renumbering.
func (a *API) StartRFIDReaderFromSettings(settings store.RFIDSettings) (rfid.ReaderInfo, error) {
	readerType := normalizeRFIDReaderType(rfid.ReaderType(settings.SelectedReaderType))
	devicePath := settings.SelectedReaderDevicePath

	if readerType == rfid.ReaderTypeHIDKeyboardWedge {
		identity := rfid.DeviceIdentity(settings.SelectedReaderIdentity)
		if !identity.Empty() {
			resolved, found, err := rfid.ResolveDeviceIdentity(a.rfidSysfsRoot(), a.rfidByIDRoot(), identity)
			if err != nil {
				state := a.rfidLazyInit()
				state.mu.Lock()
				state.lastConnectError = err
				state.mu.Unlock()
				return rfid.ReaderInfo{}, err
			}
			if !found {
				state := a.rfidLazyInit()
				state.mu.Lock()
				state.lastConnectError = errRFIDReaderNotPresent
				state.mu.Unlock()
				return rfid.ReaderInfo{}, errRFIDReaderNotPresent
			}
			devicePath = resolved
		}
	}
	if devicePath == "" {
		return rfid.ReaderInfo{}, errRFIDReaderNotPresent
	}
	if readerType == rfid.ReaderTypeRC522SPI && !validRC522SPIPath.MatchString(devicePath) {
		return rfid.ReaderInfo{}, fmt.Errorf("invalid RC522 SPI path %q", devicePath)
	}
	if readerType == rfid.ReaderTypePN532SPI && !validRC522SPIPath.MatchString(devicePath) {
		return rfid.ReaderInfo{}, fmt.Errorf("invalid PN532 SPI path %q", devicePath)
	}
	if readerType == rfid.ReaderTypePN5180SPI && !validRC522SPIPath.MatchString(devicePath) {
		return rfid.ReaderInfo{}, fmt.Errorf("invalid PN5180 SPI path %q", devicePath)
	}
	if readerType == rfid.ReaderTypePN532I2C && !validPN532I2CPath.MatchString(devicePath) {
		return rfid.ReaderInfo{}, fmt.Errorf("invalid PN532 I2C path %q", devicePath)
	}
	if readerType == rfid.ReaderTypePN532GPIOUART && !validPN532GPIOUARTPath.MatchString(devicePath) {
		return rfid.ReaderInfo{}, fmt.Errorf("invalid PN532 GPIO UART path %q", devicePath)
	}
	if readerType == rfid.ReaderTypePN532UART && !validPN532SerialPath.MatchString(devicePath) {
		return rfid.ReaderInfo{}, fmt.Errorf("invalid PN532 USB serial path %q", devicePath)
	}
	info, err := a.StartRFIDReaderWithType(readerType, devicePath, settings.SelectedReaderName)
	if err != nil && (readerType == rfid.ReaderTypePN532UART || readerType == rfid.ReaderTypeRC522SPI || readerType == rfid.ReaderTypePN532SPI || readerType == rfid.ReaderTypePN532GPIOUART || readerType == rfid.ReaderTypePN532I2C || readerType == rfid.ReaderTypePN5180SPI) && errors.Is(err, os.ErrNotExist) {
		state := a.rfidLazyInit()
		state.mu.Lock()
		state.lastConnectError = errRFIDReaderNotPresent
		state.mu.Unlock()
		return rfid.ReaderInfo{}, errRFIDReaderNotPresent
	}
	return info, err
}

// StopRFIDReader closes the currently active reader, if any.
func (a *API) StopRFIDReader() {
	state := a.rfidLazyInit()
	state.mu.Lock()
	reader := state.reader
	state.reader = nil
	state.mu.Unlock()
	if reader != nil {
		_ = reader.Close()
	}
}

func (a *API) currentBoxSettingsOrDefault() (store.BoxSettings, bool, error) {
	if a.Store == nil {
		return store.BoxSettings{}, false, nil
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return settings, ok, err
}

// handleRFIDTag is the one place a scanned tag turns into either a learn-
// mode capture or a playback attempt -- never both, and an unrecognized
// tag outside learn mode never triggers playback (see docs "unbekannter
// Tag -> keine Wiedergabe").
func (a *API) handleRFIDTag(ev rfid.TagEvent) {
	a.noteUIActivity()
	state := a.rfidLazyInit()
	state.scanMu.Lock()
	defer state.scanMu.Unlock()
	if ev.Removed {
		a.handleRFIDRemoval(ev)
		return
	}
	state.mu.Lock()
	state.expireLearnLocked(time.Now())
	if state.learnMode {
		state.playerUntil = time.Time{}
		// Learn mode captures exactly one card; the next one plays again.
		state.learnMode = false
		state.appLaunchID = ""
		state.clearScanReplay()
		state.learnedTagUID = ev.TagUID
		state.learnedAt = time.Now()
		state.mu.Unlock()
		return
	}
	if state.learnedTagUID != "" && state.learnedTagUID == ev.TagUID {
		// The captured card still lies on the reader (readers re-report it
		// after the debounce window); it waits to be saved, not played.
		state.mu.Unlock()
		return
	}
	state.mu.Unlock()

	if a.Store == nil {
		return
	}
	settings, exists, settingsErr := a.Store.LoadBoxSettings()
	if settingsErr != nil {
		log.Printf("rfid/barcode settings unavailable: %v", settingsErr)
		return
	}
	enabled := exists && settings.RFID.DoubleScanRestart
	now := time.Now()
	state.mu.Lock()
	restart, ignore := state.scanReplayDecision(ev.TagUID, now, enabled)
	if !ignore {
		// Supersede the previous presentation on a new actionable scan.
		state.playerUntil = time.Time{}
	}
	state.mu.Unlock()
	if ignore {
		return
	}
	binding, found, err := a.Store.GetRFIDBindingByTagUID(ev.TagUID)
	if err != nil || !found {
		state.mu.Lock()
		state.appLaunchID = ""
		state.lastAppTag = ""
		state.clearScanReplay()
		state.mu.Unlock()
		return
	}
	// App launches are short-lived local UI requests, never playback targets.
	if binding.TargetType == "community-app" {
		state.mu.Lock()
		repeat := state.lastAppTag == ev.TagUID && now.Sub(state.lastAppScan) < 5*time.Second
		state.lastAppTag, state.lastAppScan = ev.TagUID, now
		state.clearScanReplay()
		state.mu.Unlock()
		if !repeat {
			a.queueRFIDApp(binding.TargetID, now)
		}
		return
	}
	state.mu.Lock()
	state.appLaunchID = ""
	state.lastAppTag = ""
	state.mu.Unlock()
	// Cards with actions must not enter media resume/double-scan logic.
	// The existing scanMu serializes scans across reader reconnections.
	if binding.TargetType == "player-action" || binding.TargetType == "reward-daily-time" {
		state.mu.Lock()
		state.clearScanReplay()
		state.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var actionErr error
		if binding.TargetType == "reward-daily-time" {
			actionErr = a.redeemRFIDTimeReward(binding, now)
		} else {
			actionErr = a.executeRFIDPlayerAction(ctx, binding.TargetID)
		}
		if actionErr != nil {
			log.Printf("rfid card action %s: %v", binding.TargetType, actionErr)
		}
		return
	}
	target, err := a.resolveRFIDTarget(binding)
	if err != nil {
		state.mu.Lock()
		state.clearScanReplay()
		state.mu.Unlock()
		log.Printf("rfid/barcode target resolution failed: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !restart && a.cardStillPlaying(ev.TagUID, target) {
		return
	}
	if a.continueLiftedCard(ctx, ev.TagUID, target) {
		if exists && settings.RFID.OpenNowPlaying {
			state.mu.Lock()
			state.playerGeneration++
			state.playerUntil = time.Now().Add(12 * time.Second)
			state.mu.Unlock()
		}
		return
	}
	if enabled && !restart {
		var resume *ResumeTarget
		resume, err = a.rfidResumeTarget(target)
		if err == nil && resume != nil {
			err = a.ExecutePlaybackTarget(ctx, PlaybackTarget{Resume: resume})
		} else if err == nil {
			err = a.ExecutePlaybackTarget(ctx, target)
		}
	} else {
		target.Restart = restart
		err = a.ExecutePlaybackTarget(ctx, target)
	}
	if err == nil {
		a.rememberCardPlayback(ev.TagUID, target)
	}
	state.mu.Lock()
	if err == nil && exists && settings.RFID.OpenNowPlaying {
		state.playerGeneration++
		state.playerUntil = time.Now().Add(12 * time.Second)
	}
	if err != nil || !enabled {
		state.clearScanReplay()
	} else {
		state.lastPlayedUID = ev.TagUID
		state.lastPlayedAt = time.Now()
		state.lastWasRestart = restart
	}
	state.mu.Unlock()
	if err != nil {
		log.Printf("rfid/barcode playback failed (type=%s, restart=%t): %v", target.Type, restart, err)
	}
}

// rfidPlayerRequest exposes a short-lived generation only to the local native UI.
func (a *API) rfidPlayerRequest() uint64 {
	state := a.rfidLazyInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	if time.Now().Before(state.playerUntil) {
		return state.playerGeneration
	}
	return 0
}

// rfidResumeTarget looks up the newest unfinished checkpoint belonging to
// this exact medium. The scan must never resume some other album/playlist.
// This is opt-in; the normal RFID behaviour remains unchanged by default.
func (a *API) rfidResumeTarget(target PlaybackTarget) (*ResumeTarget, error) {
	if a.Store == nil {
		return nil, nil
	}
	policy := a.activeProgressPolicy()
	entries, err := a.Store.ListRecentProgressWithPolicy(policy.Profile, policy.AudibleShared, 500)
	if err != nil {
		return nil, err
	}
	var folderIDs map[string]int
	if target.Type == "local-folder" || target.Type == "local-playlist" {
		if lib := a.librarySnapshot(); lib != nil {
			if folder, ok := lib.Folder(target.ID); ok {
				folderIDs = make(map[string]int, len(folder.Tracks))
				for i, track := range folder.Tracks {
					folderIDs[track.ID] = i
				}
			}
		}
	}
	spotifyURI, spotifyTarget := spotifyURIForTarget(target)
	spotifyAccount := ""
	if spotifyTarget && a.Spotify != nil {
		spotifyAccount = a.Spotify.Status().Username
	}
	for _, p := range entries {
		if p.Completed || p.PositionMS < 5000 || progressLooksCompleted(p) {
			continue
		}
		resume := &ResumeTarget{Provider: p.Provider, AccountID: p.AccountID, MediaID: p.MediaID, ContextID: p.ContextID, ItemIndex: p.ItemIndex, PositionMS: p.PositionMS}
		switch {
		case (target.Type == "local-folder" || target.Type == "local-playlist") && (p.Provider == "local" || p.Provider == "nas" || p.Provider == "usb"):
			index, found := folderIDs[p.MediaID]
			if found && p.ContextID == target.ID {
				resume.ItemIndex = index
				return resume, nil
			}
		case spotifyTarget && p.Provider == "spotify" && spotifyAccount != "":
			if p.ContextID == spotifyURI && p.AccountID == spotifyAccount {
				return resume, nil
			}
		case target.Type == "audible-book" && p.Provider == "audible":
			if p.MediaID == target.ID {
				return resume, nil
			}
		case target.Type == "ard-sounds-episode" && p.Provider == "ard-sounds":
			if p.MediaID == target.ID {
				return resume, nil
			}
		case target.Type == "ard-sounds-show" && p.Provider == "ard-sounds":
			if p.ContextID == target.ID {
				return resume, nil
			}
		case target.Type == "podcast-feed" && p.Provider == "podcast":
			if p.ContextID == target.ID {
				return resume, nil
			}
		}
	}
	return nil, nil
}

// resolveRFIDTarget turns a stored binding into a PlaybackTarget.
// "navigation-row" is resolved indirectly through the current navigation
// state (never duplicated into the binding itself, see docs "RFID
// speichert eine Referenz"): a local-library row maps to its folder, a
// Spotify row maps to its bound item only when the row has exactly one --
// an ambiguous (0 or >1 item) row is a clear error rather than a guess.
func (a *API) resolveRFIDTarget(binding store.RFIDBinding) (PlaybackTarget, error) {
	switch binding.TargetType {
	case "local-folder", "spotify-artist", "spotify-album", "spotify-playlist", "radio-station", "ard-sounds-episode", "audible-book", audiobookshelfTargetType:
		return PlaybackTarget{Type: binding.TargetType, ID: binding.TargetID}, nil
	case "navigation-row":
		return a.resolveNavigationRowTarget(binding.TargetID)
	default:
		return PlaybackTarget{}, fmt.Errorf("unknown rfid target_type %q", binding.TargetType)
	}
}

func (a *API) resolveNavigationRowTarget(rowID string) (PlaybackTarget, error) {
	if a.Store == nil {
		return PlaybackTarget{}, errors.New("store unavailable")
	}
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return PlaybackTarget{}, err
	}
	for _, category := range nav.Categories {
		for _, row := range category.Rows {
			if row.ID != rowID {
				continue
			}
			// A navigation row may contain a single playable medium, but
			// never a collection. This applies to legacy navigation-row tags
			// as well as new bindings (including mixed/provider collections).
			if row.Collection || row.Provider == "mixed-collection" {
				return PlaybackTarget{}, fmt.Errorf("navigation row %q is a collection; RFID only supports individual media", rowID)
			}
			if row.Provider == "spotify" {
				items, err := a.Store.ListSpotifyContentItems(row.ID)
				if err != nil {
					return PlaybackTarget{}, err
				}
				if len(items) != 1 {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q does not resolve to exactly one spotify item (has %d)", rowID, len(items))
				}
				targetType := "spotify-" + items[0].ProviderType
				if !store.BindableRFIDTargetType(targetType) {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q is not a Spotify album or playlist", rowID)
				}
				return PlaybackTarget{Type: targetType, ID: items[0].ProviderID}, nil
			}
			if row.Provider == "tidal" {
				if row.SourceType != "album" && row.SourceType != "playlist" && row.SourceType != "track" {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q is a TIDAL browsing container, not one playable item", rowID)
				}
				return PlaybackTarget{Provider: "tidal", Type: row.SourceType, ID: row.SourceRef}, nil
			}
			if row.Provider == "radio" {
				stations, err := a.Store.ListRadioStations(row.ID)
				if err != nil {
					return PlaybackTarget{}, err
				}
				if len(stations) != 1 {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q does not resolve to exactly one radio station (has %d)", rowID, len(stations))
				}
				return PlaybackTarget{Type: "radio-station", ID: stations[0].ID}, nil
			}
			if row.Provider == "audible" {
				if row.SourceType != "book" || strings.TrimSpace(row.SourceRef) == "" {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q does not resolve to a single Audible audiobook", rowID)
				}
				return PlaybackTarget{Type: "audible-book", ID: row.SourceRef}, nil
			}
			if row.Provider == absProvider {
				books, err := a.Store.ListAudiobookshelfContent(row.ID)
				if err != nil {
					return PlaybackTarget{}, err
				}
				if len(books) != 1 {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q does not resolve to exactly one audiobook (has %d)", rowID, len(books))
				}
				return PlaybackTarget{Type: audiobookshelfTargetType, ID: books[0].BookID}, nil
			}
			if row.Provider == "podcast" {
				if err := podcastprovider.ValidateFeedURL(row.SourceRef); err != nil {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q has invalid podcast feed: %w", rowID, err)
				}
				// Headless RFID has no browse screen. Binding a podcast row
				// therefore means "play the latest playable episode".
				return PlaybackTarget{Type: "podcast-feed", ID: row.SourceRef}, nil
			}
			if row.Provider == "ard-sounds" {
				if _, err := ardsoundsprovider.ParseShowReference(row.SourceRef); err != nil {
					return PlaybackTarget{}, fmt.Errorf("navigation row %q has invalid ARD Sounds show: %w", rowID, err)
				}
				// Same headless semantic as podcast rows: a show-level card
				// starts its newest playable episode. Exact episodes can also be
				// bound directly through target_type ard-sounds-episode.
				return PlaybackTarget{Type: "ard-sounds-show", ID: row.SourceRef}, nil
			}
			if row.Provider != "local-library" || row.SourceType != "path" || strings.TrimSpace(row.SourceRef) == "" {
				return PlaybackTarget{}, fmt.Errorf("navigation row %q does not designate a single RFID-playable album or playlist", rowID)
			}
			return PlaybackTarget{Type: "local-folder", ID: row.SourceRef}, nil
		}
	}
	return PlaybackTarget{}, fmt.Errorf("navigation row %q not found", rowID)
}

// validateRFIDAssignmentTarget enforces the distinction between an
// individual media target and a collection at the authenticated API boundary.
// The generic navigation-row target is intentionally retained for single
// podcast/radio/album rows but must never open or play a collection.
func (a *API) validateRFIDAssignmentTarget(targetType, targetID string) error {
	if targetType == "community-app" {
		_, err := rfidEnabledApp(targetID)
		return err
	}
	if targetType == "player-action" {
		if !validRFIDPlayerAction(targetID) {
			return errors.New("unknown RFID player action")
		}
		return nil
	}
	if targetType == "reward-daily-time" {
		return errors.New("create or edit reward cards using the dedicated cards API")
	}
	if targetType != "navigation-row" {
		return nil // concrete media types have a strict allowlist in store
	}
	_, err := a.resolveNavigationRowTarget(targetID)
	return err
}

// rfidBindingView adds a server-resolved, human-readable label to a stored
// binding -- resolution happens here, never in the admin JavaScript (see
// docs "Resolver im Backend, nicht im Admin-JavaScript"). Resolvable=false
// means the target could not be looked up right now (deleted folder,
// never-added Spotify item, unknown navigation row); the raw target_type/
// target_id are always still present underneath for that fallback, see
// docs "Fallback auf technische Darstellung".
type rfidBindingView struct {
	store.RFIDBinding
	TargetLabel string                `json:"target_label"`
	Resolvable  bool                  `json:"resolvable"`
	Reward      *store.RFIDRewardCard `json:"reward,omitempty"`
}

func rfidBindingViews(bindings []store.RFIDBinding, resolve func(store.RFIDBinding) (string, bool)) []rfidBindingView {
	out := make([]rfidBindingView, 0, len(bindings))
	for _, b := range bindings {
		label, ok := resolve(b)
		out = append(out, rfidBindingView{RFIDBinding: b, TargetLabel: label, Resolvable: ok})
	}
	return out
}

// resolveRFIDBindingLabel turns a stored binding into "<Quelle> · <Name>",
// e.g. "Lokal · Format-Test" or "Spotify · Die drei Fragezeichen Kids".
// Falls back to the raw technical target_type/target_id (resolvable=false)
// if the target can no longer be looked up -- a deleted local folder, a
// Spotify item that was never added (or was since removed) from any
// navigation row, or an unknown navigation row. Spotify lookups are
// intentionally local-only (already-added content items), never a live
// Spotify API call: this renders in the admin bindings list, which must
// stay fast and must not fail just because Spotify is unreachable.
func (a *API) resolveRFIDBindingLabel(b store.RFIDBinding) (label string, resolvable bool) {
	switch b.TargetType {
	case "community-app":
		if app, err := rfidEnabledApp(b.TargetID); err == nil {
			return "Community-App · " + app.Name, true
		}
		return "Community-App · " + b.TargetID, false
	case "player-action":
		return rfidPlayerActionLabel(b.TargetID), true
	case "reward-daily-time":
		return "Belohnung · Zusatzzeit", true
	case "local-folder":
		if lib := a.librarySnapshot(); lib != nil {
			if f, ok := lib.Folder(b.TargetID); ok {
				return "Lokal · " + f.Name, true
			}
		}
		return "Lokal · " + b.TargetID, false
	case "spotify-artist", "spotify-album", "spotify-playlist":
		providerType := strings.TrimPrefix(b.TargetType, "spotify-")
		if a.Store != nil {
			if item, found, err := a.Store.FindSpotifyContentItemByProvider(providerType, b.TargetID); err == nil && found {
				return "Spotify · " + item.DisplayName, true
			}
		}
		return "Spotify · " + b.TargetID, false
	case "audible-book":
		if book, ok := a.audibleItemByASIN(b.TargetID); ok {
			if title := strings.TrimSpace(book.Title); title != "" {
				return "Audible · " + title, true
			}
		}
		if a.Store != nil {
			if progress, found, err := a.Store.LoadProgress("audible", a.activeProgressPolicy().Account("audible", ""), b.TargetID); err == nil && found && strings.TrimSpace(progress.Title) != "" {
				return "Audible · " + strings.TrimSpace(progress.Title), true
			}
		}
		return "Audible · " + b.TargetID, false
	case audiobookshelfTargetType:
		if title := a.audiobookTitle(b.TargetID); title != "" {
			return "Audiobookshelf · " + title, true
		}
		return "Audiobookshelf · " + b.TargetID, false
	case "radio-station":
		if a.Store != nil {
			if station, found, err := a.Store.GetRadioStationByID(b.TargetID); err == nil && found {
				return "Radio · " + station.DisplayName, true
			}
		}
		return "Radio · " + b.TargetID, false
	case "ard-sounds-episode":
		if episode, show, ok := a.ardSoundsClient().PeekEpisode(b.TargetID); ok {
			label := strings.TrimSpace(episode.Title)
			if label == "" {
				label = b.TargetID
			}
			if strings.TrimSpace(show.Title) != "" {
				label = show.Title + " · " + label
			}
			return "ARD Sounds · " + label, true
		}
		if a.Store != nil {
			if progress, found, err := a.Store.LoadProgress("ard-sounds", store.ProfileProgressAccount(a.activeProgressProfile(), "ard-sounds", ""), b.TargetID); err == nil && found && strings.TrimSpace(progress.Title) != "" {
				label := strings.TrimSpace(progress.Title)
				if strings.TrimSpace(progress.ContextTitle) != "" {
					label = progress.ContextTitle + " · " + label
				}
				return "ARD Sounds · " + label, true
			}
		}
		return "ARD Sounds · " + b.TargetID, false
	case "navigation-row":
		if a.Store != nil {
			if nav, err := a.Store.LoadNavigation(); err == nil {
				for _, category := range nav.Categories {
					for _, row := range category.Rows {
						if row.ID == b.TargetID {
							if row.Collection {
								return "Sammlung · " + resolveLabel(row.Labels, a.boxLanguage()), true
							}
							return "Quelle · " + row.Provider, true
						}
					}
				}
			}
		}
		return "Regal · " + b.TargetID, false
	default:
		return b.TargetType + ":" + b.TargetID, false
	}
}

type rfidStatusResponse struct {
	Enabled         bool             `json:"enabled"`
	Reader          *rfid.ReaderInfo `json:"reader,omitempty"`
	AttemptedReader *rfid.ReaderInfo `json:"attempted_reader,omitempty"`
	// LastError surfaces the most recent (re)connect failure -- in
	// particular "multiple devices match" (rfid.ErrAmbiguousReader),
	// which the admin must resolve by reselecting explicitly rather than
	// have it silently retried. Never set for the normal "not currently
	// connected" case (errRFIDReaderNotPresent) -- an absent reader is not
	// an error, see docs "Reader temporär abwesend -> klarer Status".
	LastError string `json:"last_error,omitempty"`
}

func (a *API) rfidStatus() rfidStatusResponse {
	settings, _, _ := a.currentBoxSettingsOrDefault()
	resp := rfidStatusResponse{Enabled: settings.RFID.Enabled}
	state := a.rfidLazyInit()
	state.mu.Lock()
	reader := state.reader
	lastErr := state.lastConnectError
	attempt := state.lastAttempt
	state.mu.Unlock()
	if reader != nil {
		info := reader.Info()
		resp.Reader = &info
	}
	if lastErr != nil && !errors.Is(lastErr, errRFIDReaderNotPresent) {
		resp.LastError = lastErr.Error()
		resp.AttemptedReader = attempt
	}
	return resp
}

func (a *API) registerRFIDRoutes(mux *http.ServeMux) {
	a.registerRFIDCardRoutes(mux)
	mux.HandleFunc("GET /api/admin/rfid/candidates", func(w http.ResponseWriter, r *http.Request) {
		candidates := rfid.DetectCandidateReaders(a.rfidSysfsRoot())
		candidates = append(candidates, rfid.DetectPN532UARTCandidates(a.rfidSerialByIDRoot(), a.rfidDevRoot())...)
		candidates = append(candidates, rfid.DetectRC522SPICandidates(a.rfidDevRoot())...)
		candidates = append(candidates, rfid.DetectPN532GPIOUARTCandidates(a.rfidDevRoot())...)
		candidates = append(candidates, rfid.DetectPN532SPICandidates(a.rfidDevRoot())...)
		candidates = append(candidates, rfid.DetectPN532I2CCandidates(a.rfidDevRoot())...)
		candidates = append(candidates, rfid.DetectPN5180Candidates(a.rfidDevRoot())...)
		jsonResponse(w, http.StatusOK, map[string]any{"candidates": candidates})
	})
	mux.HandleFunc("GET /api/admin/rfid/status", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.rfidStatus())
	})
	mux.HandleFunc("POST /api/admin/rfid/reader", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			DevicePath string          `json:"device_path"`
			Name       string          `json:"name"`
			ReaderType rfid.ReaderType `json:"reader_type"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.DevicePath == "" {
			problem(w, http.StatusBadRequest, errors.New("device_path is required"))
			return
		}
		readerType := normalizeRFIDReaderType(input.ReaderType)
		switch readerType {
		case rfid.ReaderTypeHIDKeyboardWedge:
			if !validRFIDDevicePath.MatchString(input.DevicePath) {
				problem(w, http.StatusBadRequest, errors.New("HID reader device_path must be /dev/input/eventN"))
				return
			}
		case rfid.ReaderTypePN532UART:
			if !validPN532SerialPath.MatchString(input.DevicePath) {
				problem(w, http.StatusBadRequest, errors.New("PN532 device_path must be /dev/ttyUSBn, /dev/ttyACMn or /dev/serial/by-id/<device>"))
				return
			}
		case rfid.ReaderTypePN532GPIOUART:
			if !validPN532GPIOUARTPath.MatchString(input.DevicePath) {
				problem(w, http.StatusBadRequest, errors.New("PN532 GPIO UART must use /dev/serial0, /dev/ttyAMA0 or /dev/ttyS0"))
				return
			}
		case rfid.ReaderTypePN5180SPI:
			if !validRC522SPIPath.MatchString(input.DevicePath) {
				problem(w, http.StatusBadRequest, errors.New("PN5180 must use /dev/spidev0.0 or /dev/spidev0.1"))
				return
			}
		case rfid.ReaderTypePN532I2C:
			if !validPN532I2CPath.MatchString(input.DevicePath) {
				problem(w, http.StatusBadRequest, errors.New("PN532 I2C must use /dev/i2c-1"))
				return
			}
		case rfid.ReaderTypePN532SPI:
			if !validRC522SPIPath.MatchString(input.DevicePath) {
				problem(w, http.StatusBadRequest, errors.New("PN532 SPI must use /dev/spidev0.0 or /dev/spidev0.1"))
				return
			}
		case rfid.ReaderTypeRC522SPI:
			if !validRC522SPIPath.MatchString(input.DevicePath) {
				problem(w, http.StatusBadRequest, errors.New("RC522 device_path must be /dev/spidev0.0 or /dev/spidev0.1"))
				return
			}
		default:
			problem(w, http.StatusBadRequest, errors.New("unsupported reader_type"))
			return
		}
		info, err := a.StartRFIDReaderWithType(readerType, input.DevicePath, input.Name)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, info)
	})
	mux.HandleFunc("POST /api/admin/rfid/reader/disconnect", func(w http.ResponseWriter, r *http.Request) {
		a.StopRFIDReader()
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/admin/rfid/learn/start", func(w http.ResponseWriter, r *http.Request) {
		state := a.rfidLazyInit()
		state.mu.Lock()
		state.learnMode = true
		state.appLaunchID = ""
		state.lastAppTag = ""
		state.learnStartedAt = time.Now()
		state.learnExpired = false
		state.learnedTagUID = ""
		state.mu.Unlock()
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/admin/rfid/learn/cancel", func(w http.ResponseWriter, r *http.Request) {
		a.rfidLazyInit().finishLearn()
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/admin/rfid/learn/status", func(w http.ResponseWriter, r *http.Request) {
		state := a.rfidLazyInit()
		state.mu.Lock()
		defer state.mu.Unlock()
		state.expireLearnLocked(time.Now())
		jsonResponse(w, http.StatusOK, map[string]any{
			"waiting": state.learnMode && state.learnedTagUID == "",
			"tag_uid": state.learnedTagUID,
			"expired": state.learnExpired && state.learnedTagUID == "",
		})
	})
	mux.HandleFunc("GET /api/admin/rfid/bindings", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		bindings, err := a.Store.ListRFIDBindings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		views := rfidBindingViews(bindings, a.resolveRFIDBindingLabel)
		for i := range views {
			if views[i].TargetType != "reward-daily-time" {
				continue
			}
			if reward, err := a.Store.GetRFIDRewardCard(views[i].ID); err == nil {
				views[i].Reward = &reward
				views[i].TargetLabel = reward.Name
				views[i].Resolvable = true
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"bindings": views})
	})
	mux.HandleFunc("POST /api/admin/rfid/bindings", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			TagUID     string `json:"tag_uid"`
			TargetType string `json:"target_type"`
			TargetID   string `json:"target_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.validateRFIDAssignmentTarget(input.TargetType, input.TargetID); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		tagUID := input.TagUID
		readerID := ""
		if tagUID == "" {
			// Fall back to whatever learn mode just captured -- the admin
			// portal's "Karte vorhalten" step.
			tagUID = a.learnedRFIDTag()
		}
		if tagUID == "" {
			problem(w, http.StatusBadRequest, errors.New("no tag_uid provided and none captured by learn mode"))
			return
		}
		binding, err := a.Store.CreateRFIDBinding(readerID, tagUID, input.TargetType, input.TargetID)
		if err != nil {
			// A typo in the target keeps the scanned card for a second try;
			// a card that is bound elsewhere is dropped.
			if errors.Is(err, store.ErrRFIDTagAlreadyBound) {
				a.rfidLazyInit().finishLearn()
			}
			rfidBindingProblem(w, err)
			return
		}
		a.rfidLazyInit().finishLearn()
		label, resolvable := a.resolveRFIDBindingLabel(binding)
		jsonResponse(w, http.StatusOK, rfidBindingView{RFIDBinding: binding, TargetLabel: label, Resolvable: resolvable})
	})
	mux.HandleFunc("PUT /api/admin/rfid/bindings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		var input struct {
			TagUID     string `json:"tag_uid"`
			TargetType string `json:"target_type"`
			TargetID   string `json:"target_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.validateRFIDAssignmentTarget(input.TargetType, input.TargetID); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		// Legacy media editors must not silently overwrite reward definitions;
		// use the transactional cards endpoint for changes of card kind.
		if current, err := a.Store.GetRFIDBindingByID(r.PathValue("id")); err == nil && current.TargetType == "reward-daily-time" {
			problem(w, http.StatusConflict, errors.New("reward card must be edited in the RFID cards manager"))
			return
		}
		// Without tag_uid only the target changes; with it (the portal sends
		// the newly scanned card) the binding moves to that card.
		var binding store.RFIDBinding
		var err error
		if strings.TrimSpace(input.TagUID) == "" {
			binding, err = a.Store.UpdateRFIDBinding(r.PathValue("id"), input.TargetType, input.TargetID)
		} else {
			binding, err = a.Store.RebindRFIDBinding(r.PathValue("id"), input.TagUID, input.TargetType, input.TargetID)
		}
		if err != nil {
			// A typo in the target keeps the scanned card for a second try;
			// a card that is bound elsewhere is dropped.
			if errors.Is(err, store.ErrRFIDTagAlreadyBound) {
				a.rfidLazyInit().finishLearn()
			}
			rfidBindingProblem(w, err)
			return
		}
		a.rfidLazyInit().finishLearn()
		label, resolvable := a.resolveRFIDBindingLabel(binding)
		jsonResponse(w, http.StatusOK, rfidBindingView{RFIDBinding: binding, TargetLabel: label, Resolvable: resolvable})
	})
	mux.HandleFunc("DELETE /api/admin/rfid/bindings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		if err := a.Store.DeleteRFIDBinding(r.PathValue("id")); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
}

// learnedRFIDTag returns the card captured by learn mode, if still valid.
func (a *API) learnedRFIDTag() string {
	state := a.rfidLazyInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	state.expireLearnLocked(time.Now())
	return state.learnedTagUID
}

func rfidBindingProblem(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrRFIDTagAlreadyBound) {
		jsonResponse(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "rfid_tag_already_bound"})
		return
	}
	problem(w, http.StatusBadRequest, err)
}
