//go:build linux

package server

import "syscall"

// Only a trusted OS/release owner may supply the executable that runs QML.
// The untrusted app archive is always mounted separately as inert data.
func qtGuestRootOwned(stat any) bool {
	details, ok := stat.(*syscall.Stat_t)
	return ok && details.Uid == 0
}
