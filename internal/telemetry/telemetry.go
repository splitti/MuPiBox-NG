// Package telemetry implements voluntary, local-admin-controlled monthly installation statistics.
// No serial or hardware data is read or sent unless the admin explicitly opts in.
package telemetry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"mupibox/internal/store"
)

const ConsentVersion = "2026-11-07-v2"
const ReportURL = "https://stat.mupibox.de/api/v1/report.php"
const EraseURL = "https://stat.mupibox.de/api/v1/erase.php"

type persisted struct {
	Enabled                bool     `json:"enabled"`
	ConsentVersion         string   `json:"consent_version,omitempty"`
	Token                  string   `json:"token,omitempty"`
	PendingDeleteToken     string   `json:"pending_delete_token,omitempty"` // Old single-token format; migrated on load.
	PendingDeleteTokens    []string `json:"pending_delete_tokens,omitempty"`
	LastReport             string   `json:"last_report,omitempty"`
	LastVersion            string   `json:"last_version,omitempty"`
	LastReminderMonth      string   `json:"last_reminder_month,omitempty"`
	DonationPopupEnabled   *bool    `json:"donation_popup_enabled,omitempty"`
	StatisticsPopupEnabled *bool    `json:"statistics_popup_enabled,omitempty"`
	LastDonationMonth      string   `json:"last_donation_month,omitempty"`
}
type Status struct {
	Enabled                bool   `json:"enabled"`
	ConsentVersion         string `json:"consent_version"`
	LastReport             string `json:"last_report,omitempty"`
	LastVersion            string `json:"last_version,omitempty"`
	PendingDeletion        bool   `json:"pending_deletion"`
	Endpoint               string `json:"endpoint"`
	LastError              string `json:"last_error,omitempty"`
	LastReminderMonth      string `json:"last_reminder_month,omitempty"`
	DonationPopupEnabled   bool   `json:"donation_popup_enabled"`
	StatisticsPopupEnabled bool   `json:"statistics_popup_enabled"`
	LastDonationMonth      string `json:"last_donation_month,omitempty"`
}
type Service struct {
	mu        sync.Mutex
	path      string
	client    *http.Client
	trigger   chan bool
	lastError string
	reportURL string
	eraseURL  string
	settings  *store.Store
}

func New(dataDir string, settings ...*store.Store) *Service {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	var source *store.Store
	if len(settings) > 0 {
		source = settings[0]
	}
	transport.ResponseHeaderTimeout = 6 * time.Second
	return &Service{
		path:    filepath.Join(dataDir, "telemetry-consent.json"),
		client:  &http.Client{Timeout: 8 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		trigger: make(chan bool, 1), reportURL: ReportURL, eraseURL: EraseURL, settings: source,
	}
}
func (s *Service) load() (persisted, error) {
	var p persisted
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(raw, &p); err != nil {
		return persisted{}, err
	}
	if p.PendingDeleteToken != "" {
		p.PendingDeleteTokens = append(p.PendingDeleteTokens, p.PendingDeleteToken)
		p.PendingDeleteToken = ""
	}
	if p.ConsentVersion != ConsentVersion { // New collection purposes require explicit renewed consent.
		if p.Enabled && p.Token != "" {
			// Old opt-in cannot authorize new hardware fields. Revoke its
			// unarchived device rows, even if the owner never opens Admin.
			p.PendingDeleteTokens = append(p.PendingDeleteTokens, p.Token)
			p.Token = ""
		}
		p.Enabled = false
		p.LastReport = ""
		p.LastVersion = ""
	}
	return p, nil
}
func (s *Service) save(p persisted) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".telemetry-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path)
}
func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
func enabledByDefault(value *bool) bool { return value == nil || *value }
func (s *Service) Status() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.load()
	if err != nil {
		return Status{}, err
	}
	return Status{Enabled: p.Enabled, ConsentVersion: ConsentVersion, LastReport: p.LastReport,
		LastVersion: p.LastVersion, PendingDeletion: len(p.PendingDeleteTokens) > 0, Endpoint: ReportURL, LastError: s.lastError, LastReminderMonth: p.LastReminderMonth,
		DonationPopupEnabled:   enabledByDefault(p.DonationPopupEnabled),
		StatisticsPopupEnabled: enabledByDefault(p.StatisticsPopupEnabled),
		LastDonationMonth:      p.LastDonationMonth}, nil
}
func (s *Service) SetEnabled(enabled bool) error {
	s.mu.Lock()
	p, err := s.load()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if p.Enabled == enabled && p.ConsentVersion == ConsentVersion {
		s.mu.Unlock()
		return nil
	}
	if enabled {
		token, err := randomToken()
		if err != nil {
			s.mu.Unlock()
			return err
		}
		p.Enabled = true
		p.Token = token
		p.ConsentVersion = ConsentVersion
		p.LastReport = ""
		p.LastVersion = ""
	} else {
		if p.Token != "" {
			p.PendingDeleteTokens = append(p.PendingDeleteTokens, p.Token)
		}
		p.Enabled = false
		p.Token = ""
		p.LastReport = ""
		p.LastVersion = ""
		p.ConsentVersion = ConsentVersion
	}
	err = s.save(p)
	s.mu.Unlock()
	if err == nil {
		s.Trigger()
	}
	return err
}

// MarkReminderShown records only the UTC calendar month locally. It is not a
// telemetry report and never contacts stat.mupibox.de.
func (s *Service) MarkReminderShown() (Status, error) {
	s.mu.Lock()
	p, err := s.load()
	if err != nil {
		s.mu.Unlock()
		return Status{}, err
	}
	if !p.Enabled && enabledByDefault(p.StatisticsPopupEnabled) {
		p.LastReminderMonth = time.Now().UTC().Format("2006-01")
		err = s.save(p)
	}
	s.mu.Unlock()
	if err != nil {
		return Status{}, err
	}
	return s.Status()
}

// Popup preferences are local-only. They never enable or disable statistics collection.
func (s *Service) SetPopupPreferences(donations, statistics bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.load()
	if err != nil {
		return err
	}
	p.DonationPopupEnabled = &donations
	p.StatisticsPopupEnabled = &statistics
	return s.save(p)
}

// The month marker is local to the box, shared across admin browsers.
func (s *Service) MarkDonationShown() (Status, error) {
	s.mu.Lock()
	p, err := s.load()
	if err == nil && enabledByDefault(p.DonationPopupEnabled) {
		p.LastDonationMonth = time.Now().UTC().Format("2006-01")
		err = s.save(p)
	}
	s.mu.Unlock()
	if err != nil {
		return Status{}, err
	}
	return s.Status()
}

func (s *Service) Trigger() { s.queue(false) }

// TriggerNow forces one report only on explicit authenticated admin request.
func (s *Service) TriggerNow() { s.queue(true) }
func (s *Service) queue(force bool) {
	select {
	case s.trigger <- force:
	default:
		if force {
			select {
			case <-s.trigger:
			default:
			}
			select {
			case s.trigger <- true:
			default:
			}
		}
	}
}
func (s *Service) Run(ctx context.Context, version string) {
	s.process(ctx, version)
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.process(ctx, version)
		case force := <-s.trigger:
			s.processReport(ctx, version, force)
		}
	}
}
func (s *Service) process(ctx context.Context, version string) {
	s.processReport(ctx, version, false)
}

func (s *Service) processReport(ctx context.Context, version string, force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	p, err := s.load()
	if err != nil {
		s.lastError = "Local configuration unavailable"
		return
	}
	if len(p.PendingDeleteTokens) > 0 {
		serial, err := readPiSerial()
		if err != nil {
			s.lastError = "Device serial unavailable for deletion"
			return
		}
		for len(p.PendingDeleteTokens) > 0 {
			erase := map[string]any{"product": "ng", "serial": serial, "token": p.PendingDeleteTokens[0]}
			if err := s.post(ctx, s.eraseURL, erase); err != nil {
				s.lastError = "Deletion request unsuccessful"
				return
			}
			p.PendingDeleteTokens = p.PendingDeleteTokens[1:]
			if err := s.save(p); err != nil {
				s.lastError = "Could not save deletion status"
				return
			}
		}
	}
	if !p.Enabled || p.ConsentVersion != ConsentVersion || p.Token == "" {
		s.lastError = ""
		return
	}
	if last, err := time.Parse(time.RFC3339, p.LastReport); err == nil && time.Since(last) < 24*time.Hour && p.LastVersion == version && !force {
		return
	}
	serial, err := readPiSerial()
	if err != nil {
		s.lastError = "Pi serial not available"
		return
	}
	info := collectInfo()
	audio := s.soundSetup()
	// Hardware category describes the configured local soundcard, not the
	// currently selected Bluetooth/Music Assistant playback route.
	info.Audio = configuredAudioCategory(audio.Primary, info.Audio)
	body := map[string]any{"product": "ng", "consent": true, "consent_version": ConsentVersion, "serial": serial,
		"token": p.Token, "version": version, "pi_model": info.Model, "os_name": info.OS,
		"debian_major": info.Debian, "display_size": info.Display, "audio_category": info.Audio,
		"audio_route": audio.Route, "primary_audio_device": audio.Primary,
		"mupihat_state": audio.MuPiHAT, "hifiberry_state": audio.HiFiBerry,
		"onoffshim_state": audio.OnOffSHIM,
		"controller":      info.Controller, "webcam": info.Webcam}
	if err = s.post(ctx, s.reportURL, body); err != nil {
		s.lastError = "Statistics server unavailable"
		return
	}
	p.LastReport = time.Now().UTC().Format(time.RFC3339)
	p.LastVersion = version
	if err = s.save(p); err != nil {
		s.lastError = "Could not save report status"
		return
	}
	s.lastError = ""
}
func (s *Service) post(ctx context.Context, destination string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, destination, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MuPiBox-NG-Stat/1")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("statistics HTTP status %d", resp.StatusCode)
	}
	return nil
}

type hardwareInfo struct {
	Model      string
	OS         string
	Debian     string
	Display    string
	Audio      string
	Controller *bool
	Webcam     *bool
}

var serialPattern = regexp.MustCompile(`^[0-9a-f]{8,32}$`)
var modePattern = regexp.MustCompile(`^([1-9][0-9]{2,4})x([1-9][0-9]{2,4})$`)

func readPiSerial() (string, error) {
	for _, path := range []string{"/proc/device-tree/serial-number", "/sys/firmware/devicetree/base/serial-number"} {
		if b, err := os.ReadFile(path); err == nil {
			v := strings.ToLower(strings.TrimSpace(strings.Trim(string(b), "\x00")))
			v = strings.TrimPrefix(v, "0x")
			if serialPattern.MatchString(v) {
				return v, nil
			}
		}
	}
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			v := strings.SplitN(line, ":", 2)
			if len(v) == 2 && strings.EqualFold(strings.TrimSpace(v[0]), "Serial") {
				x := strings.ToLower(strings.TrimSpace(v[1]))
				if serialPattern.MatchString(x) {
					return x, nil
				}
			}
		}
	}
	return "", errors.New("no Raspberry Pi serial")
}
func readText(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Trim(string(b), "\x00"))
}
func parseRelease(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, "ID=") {
			v := strings.Trim(strings.TrimPrefix(line, "ID="), "\"'")
			v = strings.TrimSpace(v)
			if regexp.MustCompile(`^[a-zA-Z0-9._+-]{1,48}$`).MatchString(v) {
				return v
			}
		}
	}
	return "unknown"
}
func collectInfo() hardwareInfo {
	v := hardwareInfo{Model: "unknown", OS: "unknown", Debian: "unknown", Display: "unknown", Audio: "unknown"}
	model := readText("/proc/device-tree/model")
	if model == "" {
		model = readText("/sys/firmware/devicetree/base/model")
	}
	if model != "" {
		if i := strings.Index(model, " Rev "); i > 0 {
			model = model[:i]
		}
		if len(model) <= 80 && regexp.MustCompile(`^[A-Za-z0-9 ._+()\-]+$`).MatchString(model) {
			v.Model = model
		}
	}
	v.OS = parseRelease(readText("/etc/os-release"))
	if _, err := os.Stat("/boot/dietpi"); err == nil {
		v.OS = "dietpi"
	}
	debian := strings.TrimSpace(strings.Split(readText("/etc/debian_version"), ".")[0])
	if regexp.MustCompile(`^[0-9]{1,3}$`).MatchString(debian) {
		v.Debian = debian
	}
	modes, _ := filepath.Glob("/sys/class/drm/card*-*/modes")
	for _, path := range modes {
		if mode := strings.TrimSpace(strings.Split(readText(path), "\n")[0]); modePattern.MatchString(mode) {
			v.Display = mode
			break
		}
	}
	cards := strings.ToLower(readText("/proc/asound/cards"))
	switch {
	case strings.Contains(cards, "hifiberry") || strings.Contains(cards, "i2s") || strings.Contains(cards, "snd_rpi"):
		v.Audio = "i2s"
	case strings.Contains(cards, "usb"):
		v.Audio = "usb"
	case strings.Contains(cards, "hdmi"):
		v.Audio = "hdmi"
	case strings.Contains(cards, "analog"):
		v.Audio = "analog"
	case cards != "":
		v.Audio = "other"
	}
	sticks, _ := filepath.Glob("/dev/input/js*")
	if len(sticks) > 0 {
		yes := true
		v.Controller = &yes
	} else {
		entries, _ := filepath.Glob("/sys/class/input/event*/device/name")
		found := false
		for _, p := range entries {
			n := strings.ToLower(readText(p))
			if strings.Contains(n, "gamepad") || strings.Contains(n, "controller") || strings.Contains(n, "joystick") {
				found = true
				break
			}
		}
		v.Controller = &found
	}
	cameras, _ := filepath.Glob("/sys/class/video4linux/video*/name")
	if len(cameras) == 0 {
		no := false
		v.Webcam = &no
	} else {
		found := false
		for _, p := range cameras {
			n := strings.ToLower(readText(p))
			devicePath, _ := filepath.EvalSymlinks(filepath.Join(filepath.Dir(p), "device"))
			// USB UVC devices often report only a marketing name like "eMeet C960".
			if strings.Contains(n, "uvc") || strings.Contains(n, "usb") || strings.Contains(n, "camera") ||
				strings.Contains(strings.ToLower(devicePath), "/usb") {
				found = true
				break
			}
		}
		if found {
			yes := true
			v.Webcam = &yes
		}
	}
	return v
}
