package main

import (
	"bytes"
	"crypto/x509"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"
)

// Replaced by tests; nil means the trust store of the system, which contains
// neither the staging CA nor anything a home network could make up.
var (
	publicRoots *x509.CertPool
	webGroup    = func() (int, error) {
		g, err := user.LookupGroup("mupibox")
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(g.Gid)
	}
)

type live struct {
	FQDN      string `json:"fqdn"`
	NotBefore int64  `json:"not_before"`
	NotAfter  int64  `json:"not_after"`
	Issuer    string `json:"issuer"`
}

type status struct {
	Test  *attempt `json:"test,omitempty"`
	Issue *attempt `json:"issue,omitempty"`
	Live  *live    `json:"live,omitempty"`
}

// publish runs as root after every "run", also after a failed or killed one.
// Everything in dir belongs to an unprivileged user and is only data here.
// The web server reads out; nothing in there is ever executed.
func publish(configPath, dir, out string, now time.Time) error {
	gid, err := webGroup()
	if err != nil {
		return err
	}
	// An existing directory keeps its owner: this one is created by root in
	// a directory only root can write to.
	if err := os.Mkdir(out, 0o750); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := errors.Join(os.Chown(out, -1, gid), os.Chmod(out, 0o750)); err != nil {
		return err
	}
	var c config
	if err := readJSON(configPath, &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	target := filepath.Join(out, pairFile)
	var s status
	if c.FQDN != "" {
		var r result
		if err := readJSON(filepath.Join(dir, resultFile), &r); err == nil {
			s.Test, s.Issue = r.Test, r.Issue
		}
	}
	var refused error
	keep := false
	if c.Enabled && c.FQDN != "" {
		old, _ := readRegular(target)
		if raw, err := readRegular(filepath.Join(dir, pairFile)); err == nil {
			next := split(raw)
			if _, err := next.check(c.FQDN, now, publicRoots, true); err != nil {
				refused = err
			} else if clean := next.join(); !bytes.Equal(clean, old) {
				if err := writeFile(target, clean, 0o640, gid); err != nil {
					return err
				}
				old = clean
			}
		}
		// A certificate that no longer fits falls back to the box's own CA.
		if leaf, err := split(old).check(c.FQDN, now, publicRoots, true); err == nil {
			keep = true
			s.Live = &live{c.FQDN, leaf.NotBefore.Unix(), leaf.NotAfter.Unix(), leaf.Issuer.CommonName}
		}
	}
	if !keep {
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if refused != nil && s.Issue != nil && s.Issue.OK {
			s.Issue = &attempt{At: s.Issue.At, Revision: s.Issue.Revision, Code: codeCertificate, Detail: c.redact(refused.Error())}
		}
	}
	return writeJSON(filepath.Join(out, "status.json"), s, 0o640, gid)
}
