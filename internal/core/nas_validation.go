package core

import (
	"context"
	"errors"
	"time"
)

var ErrNASUnavailable = errors.New("NAS not reachable; select the title again")

var ErrUSBUnavailable = errors.New("USB medium not available; select the title again")

// detachableProvider names media that can vanish or stall while in use.
func detachableProvider(provider string) bool { return provider == "nas" || provider == "usb" }

func detachedError(provider string) error {
	if provider == "usb" {
		return ErrUSBUnavailable
	}
	return ErrNASUnavailable
}

func awaitNASValidation(ctx context.Context, result <-chan error, limit time.Duration) error {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-result:
		if ctx.Err() != nil || err != nil {
			return ErrNASUnavailable
		}
		return nil
	case <-timer.C:
		return ErrNASUnavailable
	case <-ctx.Done():
		return ErrNASUnavailable
	}
}
