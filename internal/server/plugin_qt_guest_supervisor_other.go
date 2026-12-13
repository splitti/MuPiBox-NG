//go:build !linux

package server

// Production Qt guest rendering requires Linux systemd isolation.
func qtGuestRootOwned(any) bool { return false }
