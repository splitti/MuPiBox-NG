package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	ardsoundsprovider "mupibox/internal/providers/ardsounds"
)

// A stable disk cache survives backend restarts. ARD's in-memory PeekShow
// metadata alone disappears on every restart and left Home covers empty.
func ardSoundsShowArtworkKey(showID string) string {
	return "ard-sounds:show:" + showID
}

func (a *API) cachedARDSoundsArtwork(showID string) string {
	if a.ArtworkCache == nil || showID == "" {
		return ""
	}
	if path := a.ArtworkCache.CachedPath(ardSoundsShowArtworkKey(showID)); path != "" {
		return "/api/artwork/" + filepath.Base(path)
	}
	return ""
}

func (a *API) cacheARDSoundsShowArtwork(ctx context.Context, showID, remote string) error {
	if a.ArtworkCache == nil {
		return nil
	}
	if a.cachedARDSoundsArtwork(showID) != "" {
		return nil
	}
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return errors.New("no ARD Sounds cover URL")
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(remote); err != nil {
			return fmt.Errorf("ARD Sounds cover URL rejected: %w", err)
		}
	}
	_, err := a.ArtworkCache.Fetch(ctx, ardSoundsShowArtworkKey(showID), remote)
	return err
}

func (a *API) scheduleARDSoundsArtwork(showID, remote string) {
	if a.ArtworkCache == nil || a.cachedARDSoundsArtwork(showID) != "" {
		return
	}
	a.runBackground(func(ctx context.Context) {
		if err := a.cacheARDSoundsShowArtwork(ctx, showID, remote); err != nil {
			log.Printf("ard-sounds: artwork for %s could not be cached: %v", showID, err)
		}
	})
}

// StartARDSoundsArtwork only retrieves show title+image metadata, not episode
// lists. It runs entirely in the background once the internet monitor is ready,
// and retries transient failures without delaying startup or Home requests.
// Saved covers survive Wi-Fi interruptions and subsequent backend restarts.
func (a *API) StartARDSoundsArtwork(ctx context.Context) {
	if a.ArtworkCache == nil {
		return
	}
	go func() {
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			up, _ := networkState()
			if !a.internetAvailable(up) {
				timer.Reset(3 * time.Second)
				continue
			}
			failed := false
			seen := make(map[string]bool)
			for _, category := range a.currentHomeConfig().Categories {
				for _, row := range category.Rows {
					if ctx.Err() != nil {
						return
					}
					if row.Provider != "ard-sounds" || row.SourceType != "show" {
						continue
					}
					id, err := ardsoundsprovider.ParseShowReference(row.SourceRef)
					if err != nil || seen[id] || a.cachedARDSoundsArtwork(id) != "" {
						continue
					}
					seen[id] = true
					fetchCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
					_, remote, err := a.ardSoundsClient().FetchShowArtwork(fetchCtx, id)
					if err == nil {
						err = a.cacheARDSoundsShowArtwork(fetchCtx, id, remote)
					}
					cancel()
					if err != nil {
						failed = true
						log.Printf("ard-sounds: show cover %s retry pending: %v", id, err)
					}
				}
			}
			if failed {
				timer.Reset(45 * time.Second)
			} else {
				timer.Reset(90 * time.Second)
			}
		}
	}()
}
