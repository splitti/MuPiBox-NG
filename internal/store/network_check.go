package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// Own targets of the manual connection check, in their own settings key.
const networkCheckKey = "network.check_targets"

const maxCheckTargets = 3

// A host name, not an address: the check also answers whether DNS works.
var checkHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)*[a-z][a-z0-9-]{0,62}$`)

// NormalizeCheckTargets validates "name" or "name:port" entries and returns
// them as name:port. An empty list means the built-in targets.
func NormalizeCheckTargets(in []string) ([]string, error) {
	out := []string{}
	for _, entry := range in {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		host, port := entry, "443"
		if strings.Contains(entry, ":") {
			var err error
			if host, port, err = net.SplitHostPort(entry); err != nil {
				return nil, errors.New("invalid check target")
			}
		}
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || len(host) > 253 || !checkHost.MatchString(host) {
			return nil, errors.New("invalid check target")
		}
		out = append(out, net.JoinHostPort(host, strconv.Itoa(n)))
	}
	if len(out) > maxCheckTargets {
		return nil, errors.New("too many check targets")
	}
	return out, nil
}

func (s *Store) LoadNetworkCheckTargets() ([]string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, networkCheckKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var v struct{ Targets []string }
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, err
	}
	return NormalizeCheckTargets(v.Targets)
}

func (s *Store) SaveNetworkCheckTargets(targets []string) ([]string, error) {
	targets, err := NormalizeCheckTargets(targets)
	if err != nil {
		return nil, err
	}
	return targets, s.saveStructSetting(networkCheckKey, struct{ Targets []string }{targets})
}
