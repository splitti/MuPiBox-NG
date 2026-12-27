package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// The remote control has its own settings key instead of a field in
// BoxSettings: a settings save from another Admin page cannot wipe it, and an
// older release after a rollback never sees it.
const remoteSettingKey = "input.remote"

// RemoteSettings selects one Bluetooth input device as remote control.
type RemoteSettings struct {
	// Address is the Bluetooth address, empty when no remote is selected.
	// /dev/input/eventN changes with every reconnect and is never stored.
	Address string `json:"address,omitempty"`
	Name    string `json:"name,omitempty"`
	// Keys overrides the default actions, keyed by the decimal Linux key code.
	Keys map[string]string `json:"keys,omitempty"`
}

// RemoteActions are the actions a key can have. Power actions are deliberately
// missing: they need a confirmation and the PIN.
var RemoteActions = []string{"none", "play_pause", "previous", "next", "volume_up", "volume_down", "output_switch"}

var remoteAddress = regexp.MustCompile(`^([0-9A-F]{2}:){5}[0-9A-F]{2}$`)

const remoteMaxKeys = 48

// Normalize validates the settings and returns them in their stored form.
func (r RemoteSettings) Normalize() (RemoteSettings, error) {
	r.Address = strings.ToUpper(strings.TrimSpace(r.Address))
	r.Name = strings.TrimSpace(r.Name)
	if r.Address == "" {
		r.Name = ""
	} else if !remoteAddress.MatchString(r.Address) {
		return r, errors.New("invalid remote address")
	}
	if len([]rune(r.Name)) > 100 {
		r.Name = string([]rune(r.Name)[:100])
	}
	if len(r.Keys) > remoteMaxKeys {
		return r, errors.New("too many remote keys")
	}
	for code, action := range r.Keys {
		n, err := strconv.Atoi(code)
		// 0x2ff is KEY_MAX.
		if err != nil || n <= 0 || n > 0x2ff || strconv.Itoa(n) != code {
			return r, errors.New("invalid remote key")
		}
		known := false
		for _, a := range RemoteActions {
			known = known || a == action
		}
		if !known {
			return r, errors.New("invalid remote action")
		}
	}
	return r, nil
}

// LoadRemoteSettings returns the zero value when nothing was saved.
func (s *Store) LoadRemoteSettings() (RemoteSettings, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, remoteSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return RemoteSettings{}, nil
	}
	if err != nil {
		return RemoteSettings{}, err
	}
	var v RemoteSettings
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return RemoteSettings{}, err
	}
	return v.Normalize()
}

func (s *Store) SaveRemoteSettings(v RemoteSettings) error {
	v, err := v.Normalize()
	if err != nil {
		return err
	}
	return s.saveStructSetting(remoteSettingKey, v)
}
