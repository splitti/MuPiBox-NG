package pluginapps

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// One owner-managed selection outside the app-writable storage namespace.
// A stale selection never authorizes or installs a package.
func (m *Manager) autostartLocked() (string, error) {
	raw, err := os.ReadFile(filepath.Join(m.Root, "autostart"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	if id != "" && !CheckID(id) {
		return "", nil
	}
	return id, nil
}

func (m *Manager) Autostart() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, err := m.autostartLocked()
	if err != nil || id == "" {
		return id, err
	}
	app, err := m.Lookup(id)
	if err != nil || !app.Enabled {
		return "", nil
	}
	return id, nil
}

func (m *Manager) SetAutostart(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == "" {
		return m.clearAutostartLocked("")
	}
	if !CheckID(id) {
		return errors.New("invalid autostart app")
	}
	app, err := m.Lookup(id)
	if err != nil || !app.Enabled {
		return errors.New("autostart requires an installed, enabled app")
	}
	if err = os.MkdirAll(m.Root, 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.Root, ".autostart-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(id + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(m.Root, "autostart"))
}

func (m *Manager) clearAutostartLocked(id string) error {
	if id != "" {
		current, err := m.autostartLocked()
		if err != nil {
			return err
		}
		if current != id {
			return nil
		}
	}
	err := os.Remove(filepath.Join(m.Root, "autostart"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
