package server

// Child-safe reverse Home Assistant integration. No HA token, URL, arbitrary
// service name, or raw entity attributes are ever exposed to a plugin.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type childHAEntity struct {
	ID      string   `json:"entity_id"`
	Name    string   `json:"name"`
	Actions []string `json:"actions"`
}
type childHAConfig struct {
	Enabled         bool            `json:"enabled"`
	URL             string          `json:"url"`
	Token           string          `json:"token,omitempty"`
	TokenConfigured bool            `json:"tokenConfigured,omitempty"`
	ClearToken      bool            `json:"clearToken,omitempty"`
	Entities        []childHAEntity `json:"entities"`
}

var childHALock sync.Mutex
var childHAEntityID = regexp.MustCompile(`^(light|switch|scene)\.[a-z0-9_]{1,90}$`)

func childHAConfigPath() string {
	return filepath.Join(pluginAppManager().Root, "integrations", "homeassistant.json")
}
func validateChildHAConfig(cfg childHAConfig) (childHAConfig, error) {
	if len(cfg.Token) > 4096 || strings.ContainsAny(cfg.Token, "\r\n\x00") {
		return cfg, errors.New("invalid Home Assistant token")
	}
	if len(cfg.Entities) > 32 {
		return cfg, errors.New("at most 32 approved entities")
	}
	if cfg.URL != "" {
		u, err := url.Parse(cfg.URL)
		if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
			return cfg, errors.New("HA URL must be a plain http(s) address without path or credentials")
		}
		ip := net.ParseIP(u.Hostname())
		if ip == nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
			return cfg, errors.New("HA URL must use an explicit local private IP address")
		}
		if u.Port() != "" {
			if _, err := net.LookupPort("tcp", u.Port()); err != nil {
				return cfg, errors.New("invalid HA port")
			}
		}
	}
	if cfg.Enabled && (cfg.URL == "" || cfg.Token == "") {
		return cfg, errors.New("enabled Home Assistant requires URL and token")
	}
	seen := map[string]bool{}
	for i := range cfg.Entities {
		e := &cfg.Entities[i]
		e.ID = strings.TrimSpace(e.ID)
		e.Name = strings.TrimSpace(e.Name)
		if !childHAEntityID.MatchString(e.ID) || len(e.Name) > 80 || seen[e.ID] {
			return cfg, errors.New("invalid/duplicate HA entity")
		}
		seen[e.ID] = true
		actions := map[string]bool{}
		for _, action := range e.Actions {
			if action != "turn_on" && action != "turn_off" {
				return cfg, errors.New("unsupported HA action")
			}
			if e.ID[:6] == "scene." && action == "turn_off" {
				return cfg, errors.New("scenes cannot turn off")
			}
			if actions[action] {
				return cfg, errors.New("duplicate HA action")
			}
			actions[action] = true
		}
	}
	return cfg, nil
}
func loadChildHAConfig() (childHAConfig, error) {
	childHALock.Lock()
	defer childHALock.Unlock()
	var cfg childHAConfig
	data, err := os.ReadFile(childHAConfigPath())
	if os.IsNotExist(err) {
		return childHAConfig{Entities: []childHAEntity{}}, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return validateChildHAConfig(cfg)
}
func saveChildHAConfig(cfg childHAConfig) error {
	childHALock.Lock()
	defer childHALock.Unlock()
	cfg.TokenConfigured = false
	cfg.ClearToken = false
	good, err := validateChildHAConfig(cfg)
	if err != nil {
		return err
	}
	path := childHAConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	blob, err := json.MarshalIndent(good, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".ha-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(blob); err != nil {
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
	return os.Rename(f.Name(), path)
}
func (a *API) registerChildHARoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/plugin-apps/homeassistant", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		cfg, err := loadChildHAConfig()
		if err != nil {
			problem(w, 500, err)
			return
		}
		cfg.TokenConfigured = cfg.Token != ""
		cfg.Token = ""
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, cfg)
	})
	// Works before anything is saved or switched on, so parents can pick
	// their devices from the list.
	mux.HandleFunc("POST /api/admin/plugin-apps/homeassistant/test", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var in struct {
			URL   string `json:"url"`
			Token string `json:"token"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, 400, err)
			return
		}
		old, err := loadChildHAConfig()
		if err != nil {
			problem(w, 500, err)
			return
		}
		address, token := childHAAddress(in.URL), strings.TrimSpace(in.Token)
		if token == "" {
			token = storedHAToken(old, address)
		}
		code := ""
		cfg, err := validateChildHAConfig(childHAConfig{URL: address, Token: token})
		switch {
		case err != nil || cfg.URL == "":
			code = "address"
		case cfg.Token == "":
			code = "token_needed"
		}
		if code != "" {
			jsonResponse(w, 400, map[string]any{"error": "homeassistant:" + code})
			return
		}
		cfg.Enabled = true // only for this request
		entities, err := childHAChoices(r.Context(), cfg)
		if err != nil {
			code = "response"
			switch {
			case errors.Is(err, errHAUnreachable):
				code = "unreachable"
			case errors.Is(err, errHAToken):
				code = "token"
			}
			jsonResponse(w, http.StatusBadGateway, map[string]any{"error": "homeassistant:" + code})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"entities": entities})
	})
	mux.HandleFunc("PUT /api/admin/plugin-apps/homeassistant", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var cfg childHAConfig
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		d.DisallowUnknownFields()
		if err := d.Decode(&cfg); err != nil {
			problem(w, 400, err)
			return
		}
		if len(cfg.Token) > 4096 {
			problem(w, 400, errors.New("HA token too long"))
			return
		}
		old, err := loadChildHAConfig()
		if err != nil {
			problem(w, 500, err)
			return
		}
		cfg.URL, cfg.Token = childHAAddress(cfg.URL), strings.TrimSpace(cfg.Token)
		if _, err := validateChildHAConfig(childHAConfig{URL: cfg.URL}); err != nil {
			jsonResponse(w, 400, map[string]any{"error": "homeassistant:address"})
			return
		}
		if len(cfg.Entities) > 32 {
			jsonResponse(w, 400, map[string]any{"error": "homeassistant:too_many"})
			return
		}
		if cfg.Token == "" && !cfg.ClearToken {
			cfg.Token = storedHAToken(old, cfg.URL)
			if cfg.Token == "" && cfg.Enabled {
				jsonResponse(w, 400, map[string]any{"error": "homeassistant:token_needed"})
				return
			}
		}
		if cfg.ClearToken {
			cfg.Token = ""
		}
		if err := saveChildHAConfig(cfg); err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
}
func childHAClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return errors.New("HA redirect blocked") }}
}

var (
	errHAUnreachable = errors.New("Home Assistant connection failed")
	errHAToken       = errors.New("Home Assistant rejected the token")
)

const maxHAChoices = 1000

// childHAChoices lists what parents may approve: lights, switches and scenes,
// with the names Home Assistant shows.
func childHAChoices(ctx context.Context, cfg childHAConfig) ([]map[string]string, error) {
	blob, err := callChildHA(ctx, cfg, "GET", "/api/states", nil)
	if err != nil {
		return nil, err
	}
	var all []struct {
		EntityID   string `json:"entity_id"`
		State      string `json:"state"`
		Attributes struct {
			Name any `json:"friendly_name"`
		} `json:"attributes"`
	}
	if err := json.Unmarshal(blob, &all); err != nil {
		return nil, errors.New("invalid HA entity response")
	}
	out := []map[string]string{}
	for _, entry := range all {
		if !childHAEntityID.MatchString(entry.EntityID) || len(out) == maxHAChoices {
			continue
		}
		name, _ := entry.Attributes.Name.(string)
		if runes := []rune(strings.TrimSpace(name)); len(runes) > 40 {
			name = string(runes[:40])
		} else {
			name = string(runes)
		}
		out = append(out, map[string]string{"entity_id": entry.EntityID, "name": name, "state": entry.State})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["entity_id"] < out[j]["entity_id"] })
	return out, nil
}

// childHAAddress accepts the address as a browser shows it, with a final slash.
func childHAAddress(raw string) string {
	return strings.TrimSuffix(strings.TrimSpace(raw), "/")
}

// storedHAToken keeps the token with the server it was entered for: a changed
// address has to be confirmed by entering the token again.
func storedHAToken(old childHAConfig, address string) string {
	if old.URL != address {
		return ""
	}
	return old.Token
}

func callChildHA(ctx context.Context, cfg childHAConfig, method, path string, payload any) ([]byte, error) {
	if !cfg.Enabled {
		return nil, errors.New("Home Assistant child access disabled")
	}
	var body io.Reader
	if payload != nil {
		blob, _ := json.Marshal(payload)
		body = bytes.NewReader(blob)
	}
	req, err := http.NewRequestWithContext(ctx, method, cfg.URL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := childHAClient().Do(req)
	if err != nil {
		return nil, errHAUnreachable
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, errHAToken
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("Home Assistant returned HTTP %d", res.StatusCode)
	}
	blob, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, errors.New("Home Assistant response unavailable")
	}
	if len(blob) >= 8<<20 {
		return nil, errors.New("Home Assistant response too large")
	}
	return blob, nil
}
func (a *API) pluginChildHA(w http.ResponseWriter, r *http.Request, method string, payload json.RawMessage) {
	cfg, err := loadChildHAConfig()
	if err != nil {
		problem(w, 500, err)
		return
	}
	if !cfg.Enabled {
		problem(w, 403, errors.New("Home Assistant child integration disabled"))
		return
	}
	switch method {
	case "homeassistant.list":
		blob, err := callChildHA(r.Context(), cfg, "GET", "/api/states", nil)
		if err != nil {
			problem(w, 502, err)
			return
		}
		var all []struct {
			EntityID string `json:"entity_id"`
			State    string `json:"state"`
		}
		if err := json.Unmarshal(blob, &all); err != nil {
			problem(w, 502, errors.New("invalid HA entity response"))
			return
		}
		states := map[string]string{}
		for _, entry := range all {
			states[entry.EntityID] = entry.State
		}
		rows := make([]map[string]any, 0, len(cfg.Entities))
		for _, approved := range cfg.Entities {
			name := approved.Name
			if name == "" {
				name = approved.ID
			}
			value, ok := states[approved.ID]
			if !ok {
				value = "unavailable"
			}
			rows = append(rows, map[string]any{"entity_id": approved.ID, "name": name, "state": value, "actions": approved.Actions})
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"entities": rows})
	case "homeassistant.command":
		var arg struct {
			EntityID string `json:"entity_id"`
			Action   string `json:"action"`
		}
		if err := json.Unmarshal(payload, &arg); err != nil {
			problem(w, 400, errors.New("invalid command"))
			return
		}
		valid := false
		for _, approved := range cfg.Entities {
			if approved.ID == arg.EntityID {
				for _, action := range approved.Actions {
					if action == arg.Action {
						valid = true
					}
				}
			}
		}
		if !valid {
			problem(w, 403, errors.New("HA action not on child allowlist"))
			return
		}
		domain := strings.SplitN(arg.EntityID, ".", 2)[0]
		_, err := callChildHA(r.Context(), cfg, "POST", "/api/services/"+domain+"/"+arg.Action, map[string]string{"entity_id": arg.EntityID})
		if err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	default:
		problem(w, 400, errors.New("unsupported HA method"))
	}
}
