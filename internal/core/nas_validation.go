package core

import (
	"context"
	"errors"
	"time"
)

var ErrNASUnavailable = errors.New("NAS not reachable; select the title again")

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
