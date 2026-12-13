package store

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

var dnsHostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// AdditionalHostnames accepts only explicit, ASCII DNS names (IDNs can use
// their A-label/punycode spelling). Never interpret a name as a pattern.
func AdditionalHostnames(raw string) ([]string, error) {
	if len(raw) > 8192 {
		return nil, fmt.Errorf("additional hostnames: input too long")
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 16 {
		return nil, fmt.Errorf("additional hostnames: at most 16 names")
	}
	var names []string
	seen := map[string]bool{}
	for _, part := range parts {
		name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(part)), ".")
		if len(name) > 253 || !strings.Contains(name, ".") || net.ParseIP(name) != nil {
			return nil, fmt.Errorf("additional hostnames: enter full DNS names, without URLs, ports or wildcards")
		}
		for _, label := range strings.Split(name, ".") {
			if !dnsHostLabel.MatchString(label) {
				return nil, fmt.Errorf("additional hostnames: invalid DNS label")
			}
		}
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	return names, nil
}

// Keep the allowlist in its own settings row so unrelated settings saves
// cannot overwrite a concurrent trust decision. Full backups include the
// settings table; portable content-only backups deliberately exclude it.
const additionalHostnamesKey = "network.additional_hostnames"

func (s *Store) LoadAdditionalHostnames() ([]string, error) {
	raw, _, err := s.loadSecretSetting(additionalHostnamesKey)
	if err != nil {
		return nil, err
	}
	return AdditionalHostnames(raw)
}

func (s *Store) SaveAdditionalHostnames(raw string) error {
	names, err := AdditionalHostnames(raw)
	if err != nil {
		return err
	}
	return s.saveSecretSetting(additionalHostnamesKey, strings.Join(names, ", "))
}
