package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// HAV1Security is separate from legacy NG authentication and admin sessions.
type HAV1Security struct {
	mu              sync.Mutex
	Dir             string
	SPKIFingerprint string
	pending         *haV1Pending
	armedUntil      time.Time
	tokens          map[string]haV1Token
	failures        int
	lastStart       time.Time
}
type haV1Token struct {
	ClientID   string   `json:"client_id"`
	ClientName string   `json:"client_name"`
	Scopes     []string `json:"scopes"`
}
type haV1Pending struct {
	ID         string
	CodeHash   [32]byte
	ClientID   string
	ClientName string
	Scopes     []string
	Expires    time.Time
	Failures   int
}

func NewHAV1Security(dir string) (*HAV1Security, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &HAV1Security{Dir: dir, tokens: map[string]haV1Token{}}
	b, err := os.ReadFile(filepath.Join(dir, "clients.json"))
	if err == nil {
		if err = json.Unmarshal(b, &s.tokens); err != nil {
			return nil, fmt.Errorf("invalid ha token store: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return s, nil
}
func haRandom(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func haCode() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	v := uint64(b[0])<<24 | uint64(b[1])<<16 | uint64(b[2])<<8 | uint64(b[3])
	return fmt.Sprintf("%06d", v%1000000), nil
}
func (s *HAV1Security) saveLocked() error {
	b, err := json.Marshal(s.tokens)
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.Dir, "clients.new")
	if err = os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.Dir, "clients.json"))
}

// arm returns true when an unexpired pairing is already in progress.
// Reopening Admin must never invalidate the code that HA is prompting for.
func (s *HAV1Security) arm() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil && time.Now().Before(s.pending.Expires) {
		return true
	}
	s.armedUntil = time.Now().Add(60 * time.Second)
	s.pending = nil
	return false
}
func (s *HAV1Security) start(clientID, clientName string, scopes []string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.After(s.armedUntil) {
		return "", "", fmt.Errorf("pairing_not_enabled")
	}
	if s.pending != nil && now.Before(s.pending.Expires) {
		return "", "", fmt.Errorf("pairing_in_progress")
	}
	if now.Sub(s.lastStart) < 3*time.Second {
		return "", "", fmt.Errorf("rate_limited")
	}
	id, err := haRandom(16)
	if err != nil {
		return "", "", err
	}
	code, err := haCode()
	if err != nil {
		return "", "", err
	}
	s.pending = &haV1Pending{ID: id, CodeHash: sha256.Sum256([]byte(code)), ClientID: clientID, ClientName: clientName, Scopes: scopes, Expires: now.Add(300 * time.Second)}
	s.lastStart = now
	s.armedUntil = time.Time{}
	return id, code, nil
}
func (s *HAV1Security) confirm(id, clientID, code string) (string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending
	if p == nil || p.ID != id {
		return "", nil, fmt.Errorf("pairing_expired")
	}
	if time.Now().After(p.Expires) || p.Failures >= 5 {
		s.pending = nil
		return "", nil, fmt.Errorf("pairing_expired")
	}
	hash := sha256.Sum256([]byte(code))
	if clientID != p.ClientID || subtle.ConstantTimeCompare(hash[:], p.CodeHash[:]) != 1 {
		p.Failures++
		if p.Failures >= 5 {
			s.pending = nil
		}
		return "", nil, fmt.Errorf("invalid_pairing_code")
	}
	token, err := haRandom(32)
	if err != nil {
		return "", nil, err
	}
	digest := sha256.Sum256([]byte(token))
	previous := make(map[string]haV1Token, len(s.tokens))
	for key, grant := range s.tokens {
		previous[key] = grant
	}
	// A new pairing replaces the previous authorization of this client.
	for key, grant := range s.tokens {
		if grant.ClientID == p.ClientID {
			delete(s.tokens, key)
		}
	}
	s.tokens[hex.EncodeToString(digest[:])] = haV1Token{ClientID: p.ClientID, ClientName: p.ClientName, Scopes: p.Scopes}
	if err = s.saveLocked(); err != nil {
		s.tokens = previous
		return "", nil, err
	}
	s.pending = nil
	return token, p.Scopes, nil
}
func (s *HAV1Security) authorized(token, scope string) bool {
	if token == "" {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	client, ok := s.tokens[hex.EncodeToString(digest[:])]
	if !ok {
		return false
	}
	for _, granted := range client.Scopes {
		if granted == scope {
			return true
		}
	}
	return false
}
func (s *HAV1Security) revoke(token string) error {
	digest := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	key := hex.EncodeToString(digest[:])
	previous, ok := s.tokens[key]
	delete(s.tokens, key)
	if err := s.saveLocked(); err != nil {
		if ok {
			s.tokens[key] = previous
		}
		return err
	}
	return nil
}
func haV1Bearer(r *http.Request) string {
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
}
func (s *HAV1Security) tokenExists(token string) bool {
	d := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.tokens[hex.EncodeToString(d[:])]
	return ok
}
func (s *HAV1Security) ownedBy(token, clientID string) bool {
	d := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tokens[hex.EncodeToString(d[:])]
	return ok && t.ClientID == clientID
}

func (s *HAV1Security) pairingPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pending != nil && time.Now().Before(s.pending.Expires)
}
