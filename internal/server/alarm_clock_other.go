//go:build !linux

package server

func kernelClockSynced() bool { return false }
