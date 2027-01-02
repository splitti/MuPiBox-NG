package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/store"
)

// BoxIdentityRenewalFile asks the next backend start for a new identity of
// this box. A copied SD card has the box ID, the certificate key and all
// pairings of the original, so Home Assistant and the app mix up both boxes.
//
// The renewal waits for a start because the running backend holds the old
// identity in many places (certificate, discovery, MQTT, paired clients).
const BoxIdentityRenewalFile = "new-box-identity"

// HomeAssistantIdentityDir holds the certificate and the paired clients. It is
// only ever replaced as a whole: parts of it are refused as incomplete.
const HomeAssistantIdentityDir = "ha-v1"

// ApplyBoxIdentityRenewal performs a requested renewal and reports whether it
// did. It has to run before anything reads the identity. The request is removed
// last, so an interrupted renewal starts again and nothing can pair in between.
func ApplyBoxIdentityRenewal(st *store.Store, stateDir, pluginAppsDir string) (bool, error) {
	request := filepath.Join(stateDir, BoxIdentityRenewalFile)
	if _, err := os.Lstat(request); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	identity := filepath.Join(stateDir, HomeAssistantIdentityDir)
	former := identity + ".former"
	if err := os.RemoveAll(former); err != nil {
		return false, err
	}
	if err := os.Rename(identity, former); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.Remove(filepath.Join(pluginAppsDir, pluginWebDevicesFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := forgetMQTTIdentity(st); err != nil {
		return false, err
	}
	if err := st.RenewBoxID(); err != nil {
		return false, err
	}
	if err := os.RemoveAll(former); err != nil {
		return true, err
	}
	return true, os.Remove(request)
}

// forgetMQTTIdentity clears names made from the former box ID; they are made
// from the new one then. Names somebody chose stay. Topics that are retained at
// the broker are not touched, they belong to the original box.
func forgetMQTTIdentity(st *store.Store) error {
	raw, ok, err := st.LoadSmartHomeMQTT()
	if err != nil || !ok {
		return err
	}
	id, err := st.GetOrCreateBoxID()
	if err != nil {
		return nil // an unreadable ID made no names, and it is replaced now
	}
	var c mqttSettings
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return nil // MQTT is not running with settings it cannot read
	}
	before := c
	if strings.Contains(c.Prefix, id) {
		c.Prefix = ""
	}
	if !c.Classic && strings.Contains(c.ClientID, id) {
		c.ClientID = ""
	}
	if c == before {
		return nil
	}
	encoded, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return st.SaveSmartHomeMQTT(string(encoded))
}

func (a *API) registerBoxIdentityRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/system/identity", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil || a.SplashStateDir == "" {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		if !a.requireAdminProtected(w, r) {
			return
		}
		if err := os.WriteFile(filepath.Join(a.SplashStateDir, BoxIdentityRenewalFile), nil, 0600); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]bool{"reboot_required": true})
	})
}
