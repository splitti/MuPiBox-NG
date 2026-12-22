package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// A registered browser may open one community app, and read the folders
// approved at that moment, without a new QR code. Only an admin can register
// one, and the registration ends when the admin revokes it, when the app is
// removed, or after pluginWebDeviceIdle without use.
const (
	pluginWebDeviceLimit    = 16 // for all apps together
	pluginWebDeviceIdle     = 180 * 24 * time.Hour
	pluginWebDeviceLabelMax = 60
	pluginWebDevicesFile    = "web-devices.json"
	pluginWebDeviceDay      = time.DateOnly
)

var (
	errTooManyWebDevices = errors.New("too many registered browsers; revoke one first")
	errWebDeviceLabel    = errors.New("invalid name for the browser")
)

type pluginWebDevice struct {
	ID         string `json:"id"`
	AppID      string `json:"app_id"`
	Label      string `json:"label,omitempty"`
	KeyHash    string `json:"key_hash"` // SHA-256; the key itself is only in the browser
	Scope      string `json:"scope,omitempty"`
	HTTPS      bool   `json:"https,omitempty"` // paired over HTTPS: the cookie stays Secure
	CreatedOn  string `json:"created_on"`
	LastUsedOn string `json:"last_used_on"` // a day, so it is written at most once a day
}

// expired is false while the clock is behind the last use, as it is on a Pi
// without RTC before the first time sync.
func (d pluginWebDevice) expired(now time.Time) bool {
	used, err := time.Parse(pluginWebDeviceDay, d.LastUsedOn)
	return err != nil || now.Sub(used) >= pluginWebDeviceIdle
}

// pluginWebDevices keeps the registrations in their own file. The settings
// table is part of every backup, and a restore would bring revoked browsers
// back.
type pluginWebDevices struct {
	mu     sync.Mutex
	path   string
	loaded bool
	list   []pluginWebDevice
}

// loadLocked fails if the file exists but cannot be read. Callers must not
// take that for an empty list: a revocation would look successful.
func (s *pluginWebDevices) loadLocked() ([]pluginWebDevice, error) {
	if s.loaded {
		return s.list, nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	s.loaded = true
	if err == nil {
		if err := json.Unmarshal(raw, &s.list); err != nil {
			log.Printf("CommunityApps: registered browsers are unreadable and must be paired again: %v", err)
			s.list = nil
		}
	}
	return s.list, nil
}

// saveLocked replaces the file in one step. Memory changes only if it worked.
func (s *pluginWebDevices) saveLocked(list []pluginWebDevice) error {
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".web-devices-*.tmp") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(raw)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), s.path)
	}
	if err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	s.loaded, s.list = true, list
	return nil
}

func cleanWebDeviceLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if !utf8.ValidString(label) || utf8.RuneCountInString(label) > pluginWebDeviceLabelMax || strings.ContainsFunc(label, unicode.IsControl) {
		return "", errWebDeviceLabel
	}
	return label, nil
}

// liveLocked leaves out expired registrations, which then no longer count.
func (s *pluginWebDevices) liveLocked(now time.Time) ([]pluginWebDevice, error) {
	list, err := s.loadLocked()
	var kept []pluginWebDevice
	for _, device := range list {
		if !device.expired(now) {
			kept = append(kept, device)
		}
	}
	return kept, err
}

// room returns nil if one more browser can be registered.
func (s *pluginWebDevices) room(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.liveLocked(now)
	if err == nil && len(list) >= pluginWebDeviceLimit {
		err = errTooManyWebDevices
	}
	return err
}

func (s *pluginWebDevices) register(appID, label, scope, token string, https bool, now time.Time) error {
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	key := shareTokenKey(token)
	day := now.UTC().Format(pluginWebDeviceDay)
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.liveLocked(now)
	if err != nil {
		return err
	}
	if len(list) >= pluginWebDeviceLimit {
		return errTooManyWebDevices
	}
	return s.saveLocked(append(list, pluginWebDevice{ID: hex.EncodeToString(id[:]), AppID: appID, Label: label,
		KeyHash: hex.EncodeToString(key[:]), Scope: scope, HTTPS: https, CreatedOn: day, LastUsedOn: day}))
}

// find returns the registration a browser presents for an app.
func (s *pluginWebDevices) find(appID, token string, now time.Time) (pluginWebDevice, bool) {
	if s == nil || len(token) != 64 {
		return pluginWebDevice{}, false
	}
	key := shareTokenKey(token)
	want := []byte(hex.EncodeToString(key[:]))
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.loadLocked()
	if err != nil {
		log.Printf("CommunityApps: cannot read registered browsers: %v", err)
	}
	for _, device := range list {
		if subtle.ConstantTimeCompare([]byte(device.KeyHash), want) == 1 {
			return device, device.AppID == appID && !device.expired(now)
		}
	}
	return pluginWebDevice{}, false
}

// used notes the day of the last use and reports whether it was a new one.
func (s *pluginWebDevices) used(id string, now time.Time) bool {
	day := now.UTC().Format(pluginWebDeviceDay)
	s.mu.Lock()
	defer s.mu.Unlock()
	loaded, _ := s.loadLocked()
	list := append([]pluginWebDevice(nil), loaded...)
	for i := range list {
		if list[i].ID != id || list[i].LastUsedOn >= day {
			continue
		}
		list[i].LastUsedOn = day
		if err := s.saveLocked(list); err != nil {
			log.Printf("CommunityApps: cannot store the last use of a registered browser: %v", err)
			s.list = list // do not try to write with every request
		}
		return true
	}
	return false
}

// remove revokes one registration of an app, or all of them with an empty id.
func (s *pluginWebDevices) remove(appID, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before, err := s.loadLocked()
	if err != nil {
		return false, err
	}
	var kept []pluginWebDevice
	for _, device := range before {
		if device.AppID != appID || (id != "" && device.ID != id) {
			kept = append(kept, device)
		}
	}
	if len(kept) == len(before) {
		return false, nil
	}
	return true, s.saveLocked(kept)
}

// pluginWebDeviceView is what Admin sees: never the key or its hash.
type pluginWebDeviceView struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Folders    []string `json:"folders"`
	CreatedOn  string   `json:"created_on"`
	LastUsedOn string   `json:"last_used_on"`
	ExpiresOn  string   `json:"expires_on"`
}

func (s *pluginWebDevices) view(appID string, now time.Time) (devices []pluginWebDeviceView, total int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	devices = []pluginWebDeviceView{}
	list, err := s.liveLocked(now)
	for _, device := range list {
		total++
		if device.AppID != appID {
			continue
		}
		folders := []string{}
		if device.Scope != "" {
			_ = json.Unmarshal([]byte(device.Scope), &folders)
		}
		used, _ := time.Parse(pluginWebDeviceDay, device.LastUsedOn)
		devices = append(devices, pluginWebDeviceView{ID: device.ID, Label: device.Label, Folders: folders, CreatedOn: device.CreatedOn,
			LastUsedOn: device.LastUsedOn, ExpiresOn: used.Add(pluginWebDeviceIdle).Format(pluginWebDeviceDay)})
	}
	return devices, total, err
}
