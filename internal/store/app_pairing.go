package store

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const appPairingsSettingKey = "app.pairings"

// AppPairing is persisted on the box. Only a SHA-256 digest of the bearer
// token is stored; the clear-text token exists only on the paired client.
type AppPairing struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	TokenHash     string `json:"token_hash"`
	Scope         string `json:"scope,omitempty"`
	RemoteChannel string `json:"remote_channel,omitempty"`
	RemoteKey     string `json:"remote_key,omitempty"`
	CreatedAt     string `json:"created_at"`
}

// AppPairingInfo is the non-secret shape returned to the local Admin UI.
type AppPairingInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Scope         string `json:"scope"`
	RemoteEnabled bool   `json:"remote_enabled"`
	CreatedAt     string `json:"created_at"`
}

// RemoteAppPairing is the box-internal material used by the outbound relay
// client. RemoteKey never leaves the box except once, over the already-local
// pairing response to the newly paired app.
type RemoteAppPairing struct {
	ID      string
	Scope   string
	Channel string
	Key     string
}

func NormalizeAppPairingScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "parent":
		return "parent"
	default:
		return "control"
	}
}

func normalizeAppPairingName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "MuPiBox App"
	}
	runes := []rune(name)
	if len(runes) > 80 {
		name = string(runes[:80])
	}
	return name
}

func appTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Store) loadAppPairings() ([]AppPairing, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, appPairingsSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []AppPairing{}, nil
	}
	if err != nil {
		return nil, err
	}
	var pairings []AppPairing
	if err := json.Unmarshal([]byte(raw), &pairings); err != nil {
		return nil, fmt.Errorf("decode app pairings: %w", err)
	}
	for _, pairing := range pairings {
		if pairing.ID == "" || pairing.TokenHash == "" || pairing.CreatedAt == "" {
			return nil, errors.New("decode app pairings: invalid entry")
		}
	}
	return pairings, nil
}

func (s *Store) saveAppPairings(pairings []AppPairing) error {
	return s.saveStructSetting(appPairingsSettingKey, pairings)
}

func (s *Store) CreateAppPairing(name, token string) (AppPairingInfo, error) {
	return s.CreateScopedAppPairing(name, token, "control")
}

func (s *Store) CreateScopedAppPairing(name, token, scope string) (AppPairingInfo, error) {
	return s.CreateScopedAppPairingWithRemote(name, token, scope, "", "")
}

func (s *Store) CreateScopedAppPairingWithRemote(name, token, scope, remoteChannel, remoteKey string) (AppPairingInfo, error) {
	if strings.TrimSpace(token) == "" {
		return AppPairingInfo{}, errors.New("app token must not be empty")
	}
	remoteChannel = strings.TrimSpace(remoteChannel)
	remoteKey = strings.TrimSpace(remoteKey)
	if (remoteChannel == "") != (remoteKey == "") {
		return AppPairingInfo{}, errors.New("remote channel and key must be provided together")
	}
	scope = NormalizeAppPairingScope(scope)
	pairings, err := s.loadAppPairings()
	if err != nil {
		return AppPairingInfo{}, err
	}
	id, err := newUUIDv4()
	if err != nil {
		return AppPairingInfo{}, err
	}
	createdAt := time.Now().UTC().Format(time.RFC3339Nano)
	entry := AppPairing{
		ID:            id,
		Name:          normalizeAppPairingName(name),
		TokenHash:     appTokenHash(token),
		Scope:         scope,
		RemoteChannel: remoteChannel,
		RemoteKey:     remoteKey,
		CreatedAt:     createdAt,
	}
	pairings = append(pairings, entry)
	if err := s.saveAppPairings(pairings); err != nil {
		return AppPairingInfo{}, err
	}
	return AppPairingInfo{ID: entry.ID, Name: entry.Name, Scope: entry.Scope, RemoteEnabled: entry.RemoteChannel != "" && entry.RemoteKey != "", CreatedAt: entry.CreatedAt}, nil
}

func (s *Store) UpdateAppPairingName(id, name string) (AppPairingInfo, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return AppPairingInfo{}, false, nil
	}
	pairings, err := s.loadAppPairings()
	if err != nil {
		return AppPairingInfo{}, false, err
	}
	for i := range pairings {
		if pairings[i].ID != id {
			continue
		}
		pairings[i].Name = normalizeAppPairingName(name)
		if err := s.saveAppPairings(pairings); err != nil {
			return AppPairingInfo{}, false, err
		}
		return AppPairingInfo{ID: pairings[i].ID, Name: pairings[i].Name, Scope: NormalizeAppPairingScope(pairings[i].Scope), RemoteEnabled: pairings[i].RemoteChannel != "" && pairings[i].RemoteKey != "", CreatedAt: pairings[i].CreatedAt}, true, nil
	}
	return AppPairingInfo{}, false, nil
}

func (s *Store) ListAppPairings() ([]AppPairingInfo, error) {
	pairings, err := s.loadAppPairings()
	if err != nil {
		return nil, err
	}
	result := make([]AppPairingInfo, 0, len(pairings))
	for _, pairing := range pairings {
		result = append(result, AppPairingInfo{
			ID: pairing.ID, Name: pairing.Name, Scope: NormalizeAppPairingScope(pairing.Scope), RemoteEnabled: pairing.RemoteChannel != "" && pairing.RemoteKey != "", CreatedAt: pairing.CreatedAt,
		})
	}
	return result, nil
}

func (s *Store) ListRemoteAppPairings() ([]RemoteAppPairing, error) {
	pairings, err := s.loadAppPairings()
	if err != nil {
		return nil, err
	}
	result := make([]RemoteAppPairing, 0, len(pairings))
	for _, pairing := range pairings {
		if strings.TrimSpace(pairing.RemoteChannel) == "" || strings.TrimSpace(pairing.RemoteKey) == "" {
			continue
		}
		result = append(result, RemoteAppPairing{
			ID: pairing.ID, Scope: NormalizeAppPairingScope(pairing.Scope),
			Channel: pairing.RemoteChannel, Key: pairing.RemoteKey,
		})
	}
	return result, nil
}

func (s *Store) AuthenticateAppTokenScope(token string) (string, bool, error) {
	if strings.TrimSpace(token) == "" {
		return "", false, nil
	}
	actual := sha256.Sum256([]byte(token))
	pairings, err := s.loadAppPairings()
	if err != nil {
		return "", false, err
	}
	for _, pairing := range pairings {
		expected, err := hex.DecodeString(pairing.TokenHash)
		if err != nil || len(expected) != sha256.Size {
			continue
		}
		if subtle.ConstantTimeCompare(actual[:], expected) == 1 {
			return NormalizeAppPairingScope(pairing.Scope), true, nil
		}
	}
	return "", false, nil
}

func (s *Store) AuthenticateAppToken(token string) (bool, error) {
	if strings.TrimSpace(token) == "" {
		return false, nil
	}
	actual := sha256.Sum256([]byte(token))
	pairings, err := s.loadAppPairings()
	if err != nil {
		return false, err
	}
	matched := 0
	for _, pairing := range pairings {
		expected, err := hex.DecodeString(pairing.TokenHash)
		if err != nil || len(expected) != sha256.Size {
			continue
		}
		matched |= subtle.ConstantTimeCompare(actual[:], expected)
	}
	return matched == 1, nil
}

func (s *Store) DeleteAppPairing(id string) (bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return false, nil
	}
	pairings, err := s.loadAppPairings()
	if err != nil {
		return false, err
	}
	filtered := make([]AppPairing, 0, len(pairings))
	deleted := false
	for _, pairing := range pairings {
		if pairing.ID == id {
			deleted = true
			continue
		}
		filtered = append(filtered, pairing)
	}
	if !deleted {
		return false, nil
	}
	return true, s.saveAppPairings(filtered)
}
