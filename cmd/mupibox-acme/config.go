package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"strings"
	"syscall"
)

// config is written by the system agent (cmd/mupibox-system-agent/
// certificate.go) and reaches this program as a systemd credential. The agent
// has already validated it; testdata/config.json is the shared contract.
type config struct {
	Enabled  bool   `json:"enabled"`
	FQDN     string `json:"fqdn"`
	Provider string `json:"provider"`
	// DelegateZone: _acme-challenge.<FQDN> is a CNAME into this zone, so the
	// credentials on the box never reach the zone of the FQDN itself.
	DelegateZone  string            `json:"delegate_zone,omitempty"`
	TermsAccepted bool              `json:"terms_accepted"`
	Revision      string            `json:"revision"`
	Credentials   map[string]string `json:"credentials,omitempty"`
}

const maxFile = 64 << 10

// readRegular never follows a link and never reads a device or an endless
// file: the publishing step runs as root on files of an unprivileged user.
func readRegular(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() || info.Size() > maxFile {
		return nil, fmt.Errorf("%s: not a small regular file", path)
	}
	return io.ReadAll(io.LimitReader(f, maxFile))
}

func readJSON(path string, into any) error {
	raw, err := readRegular(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// writeFile replaces path in one step and never leaves a half-written file.
func writeFile(path string, data []byte, mode os.FileMode, gid int) error {
	tmp := path + ".new"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	_, err = f.Write(data)
	if err == nil && gid >= 0 {
		err = f.Chown(-1, gid)
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeJSON(path string, value any, mode os.FileMode, gid int) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeFile(path, raw, mode, gid)
}

// delegateTarget is the record the CNAME has to point to. It carries the name
// of the box, so several boxes can share one zone and a token can be limited
// to exactly this record. The agent shows the same name to the user.
func delegateTarget(fqdn, zone string) string {
	label := strings.ReplaceAll(fqdn, ".", "-")
	if len(label) > 63 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(fqdn))
		label = strings.TrimRight(label[:54], "-") + fmt.Sprintf("-%08x", h.Sum32())
	}
	return "_acme-challenge." + label + "." + zone + "."
}

// redact removes every credential from a message of a DNS provider or CA.
func (c config) redact(message string) string {
	for _, secret := range c.Credentials {
		if len(secret) > 3 {
			message = strings.ReplaceAll(message, secret, "***")
		}
	}
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > 400 {
		message = strings.ToValidUTF8(message[:400], "") + "…"
	}
	return message
}
