package tidalapp

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

// Service is the program that talks to TIDAL. It is part of this binary, so
// that a release and its service always fit together.
//
//go:embed service.py
var Service string

// Requirements and BuildRequirements name every package with its checksum.
//
//go:embed requirements.lock
var Requirements string

//go:embed build-requirements.lock
var BuildRequirements string

const (
	// Socket is where the service listens, for the group of the core only.
	Socket = "/run/mupibox-tidal-app/socket"
	// Runtime holds the Python packages; the sign-in is kept elsewhere.
	Runtime = "/var/lib/mupibox-tidal-app"
)

// Status is what the system agent knows about the service.
type Status struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Busy      bool   `json:"busy"`
	Failed    bool   `json:"failed"`
	Reason    string `json:"reason,omitempty"` // python, build or files
}

// Fingerprint changes with the packages and with the box's Python: either
// needs a new installation.
func Fingerprint(python string) string {
	sum := sha256.Sum256([]byte(python + "\n" + BuildRequirements + "\n" + Requirements))
	return hex.EncodeToString(sum[:])
}
