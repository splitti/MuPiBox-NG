package pluginapps

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const MaxAppAdminSettingsBytes = 64 << 10

var ErrAppAdminSettingsRevision = errors.New("community app admin settings revision mismatch")

func canonicalAppAdminJSON(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > MaxAppAdminSettingsBytes {
		return nil, errors.New("community app settings exceed 64 KiB")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return nil, errors.New("community app settings must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var settings map[string]json.RawMessage
	if err := dec.Decode(&settings); err != nil {
		return nil, fmt.Errorf("invalid admin settings: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("unexpected trailing admin JSON")
	}
	if settings == nil {
		return nil, errors.New("admin settings must be a JSON object")
	}
	canonical, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	if len(canonical) > MaxAppAdminSettingsBytes {
		return nil, errors.New("admin settings exceed 64 KiB")
	}
	return canonical, nil
}

func adminSettingsRev(payload []byte) string {
	checksum := sha256.Sum256(payload)
	return hex.EncodeToString(checksum[:])
}
func (m *Manager) adminSettingsFile(id string) string {
	return filepath.Join(m.dataDir(), id, ".admin", "settings.json")
}

// AppAdminSettingsGet is exclusively called from the authenticated Admin API.
// The dot-prefixed private subtree is NOT exposed by ordinary app storage.get.
func (m *Manager) AppAdminSettingsGet(id string) (json.RawMessage, string, error) {
	if !CheckID(id) {
		return nil, "", os.ErrNotExist
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	app, err := m.Lookup(id)
	if err != nil {
		return nil, "", err
	}
	if !app.Enabled {
		return nil, "", os.ErrPermission
	}
	payload, err := os.ReadFile(m.adminSettingsFile(id))
	if errors.Is(err, os.ErrNotExist) {
		payload = []byte("{}")
	} else if err != nil {
		return nil, "", err
	}
	if len(payload) > MaxAppAdminSettingsBytes || !json.Valid(payload) {
		return nil, "", errors.New("invalid saved app admin settings")
	}
	effective, err := EffectiveAdminSettingsValue(app.AdminSettings, payload)
	if err != nil {
		return nil, "", err
	}
	return effective, adminSettingsRev(payload), nil
}

// Compare-and-swap and atomic same-directory rename prevent lost updates and
// corruption. The path is host-derived from a validated installed app id.
func (m *Manager) AppAdminSettingsSet(id string, payload []byte, expectedRevision string) (string, error) {
	if !CheckID(id) || len(expectedRevision) != 64 {
		return "", os.ErrPermission
	}
	value, err := canonicalAppAdminJSON(payload)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	app, err := m.Lookup(id)
	if err != nil {
		return "", err
	}
	if !app.Enabled {
		return "", os.ErrPermission
	}
	if app.AdminSettings != nil {
		var settings map[string]json.RawMessage
		if err := json.Unmarshal(value, &settings); err != nil {
			return "", err
		}
		if err := ValidateAdminSettingsValue(app.AdminSettings, settings); err != nil {
			return "", err
		}
	}
	target := m.adminSettingsFile(id)
	previous, err := os.ReadFile(target)
	if errors.Is(err, os.ErrNotExist) {
		previous = []byte("{}")
	} else if err != nil {
		return "", err
	}
	if adminSettingsRev(previous) != expectedRevision {
		return "", ErrAppAdminSettingsRevision
	}
	folder := filepath.Dir(target)
	if err := os.MkdirAll(folder, 0700); err != nil {
		return "", err
	}
	temp, err := os.CreateTemp(folder, ".admin-settings-")
	if err != nil {
		return "", err
	}
	defer os.Remove(temp.Name())
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return "", err
	}
	if _, err = temp.Write(value); err != nil {
		temp.Close()
		return "", err
	}
	if err = temp.Sync(); err != nil {
		temp.Close()
		return "", err
	}
	if err = temp.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(temp.Name(), target); err != nil {
		return "", err
	}
	if dir, err := os.Open(folder); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return adminSettingsRev(value), nil
}
