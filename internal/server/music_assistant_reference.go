package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"mupibox/internal/store"
)

// errMAReferenceOutdated means that Music Assistant answers but does not find
// a stored title. Only a person can decide what replaces it.
var errMAReferenceOutdated = errors.New("Music Assistant does not find this title; check the music service there or assign the title again")

// maStatusError is an answer of the Music Assistant server itself, unlike a
// connection failure, which says nothing about the requested title.
type maStatusError struct {
	status int
	detail string
}

func (e *maStatusError) Error() string {
	return fmt.Sprintf("Music Assistant returned HTTP %d: %s", e.status, e.detail)
}

// maCommandError is the same answer from servers that report a failed command
// inside a successful HTTP response.
type maCommandError struct {
	code   int
	detail string
}

func (e *maCommandError) Error() string {
	if e.detail != "" {
		return fmt.Sprintf("Music Assistant error %d: %s", e.code, e.detail)
	}
	return fmt.Sprintf("Music Assistant error %d", e.code)
}

// errMAAutoplayRefused means that Music Assistant answers but does not turn off
// autoplay. Nothing is started then, or titles nobody chose could follow.
var errMAAutoplayRefused = errors.New("Music Assistant could not turn off autoplay, so the title was not started; check Music Assistant")

// disableMAAutoplay turns off autoplay on the queue of this box. The legacy
// command is also an alias for autoplay on newer Music Assistant servers.
func disableMAAutoplay(ctx context.Context, baseURL, token, queueID string) error {
	err := maCall(ctx, baseURL, token, "player_queues/dont_stop_the_music", map[string]any{
		"queue_id": queueID, "dont_stop_the_music_enabled": false,
	}, nil)
	var status *maStatusError
	var command *maCommandError
	if errors.As(err, &status) || errors.As(err, &command) {
		log.Printf("Music Assistant refused to turn off autoplay: %v", err)
		return errMAAutoplayRefused
	}
	if err != nil {
		return fmt.Errorf("disable Music Assistant autoplay on the local queue: %w", err)
	}
	return nil
}

type maProviderInstance struct {
	Type       string `json:"type"`
	Domain     string `json:"domain"`
	InstanceID string `json:"instance_id"`
	Available  bool   `json:"available"`
	// True for services such as Spotify whose IDs mean the same title in every
	// account. Files, Plex or Jellyfin have IDs of their own per instance.
	Streaming bool `json:"is_streaming_provider"`
}

// findMAInstance looks up a stored instance. If it is gone, replacement is the
// instance that serves the same titles now: setting up a service again gives
// it a new instance ID, while the IDs of its titles stay the same. As in
// Music Assistant itself this applies to streaming services only, so it can
// never select another title.
func findMAInstance(providers []maProviderInstance, instance string) (stored *maProviderInstance, replacement string) {
	domain, _, numbered := strings.Cut(instance, "--")
	for i, p := range providers {
		if p.InstanceID == instance || (!numbered && p.Domain == instance) {
			return &providers[i], ""
		}
		if numbered && replacement == "" && p.Domain == domain && p.Type == "music" && p.Streaming && p.Available {
			replacement = p.InstanceID
		}
	}
	return nil, replacement
}

// hasMAInstanceLimit reports whether a parental time limit names titles of
// this instance. Their playback under another ID would not be counted.
func hasMAInstanceLimit(r store.ParentalRuntimeState, instance string) bool {
	has := func(budgets map[string]store.TileBudget) bool {
		for _, b := range budgets {
			if b.Minutes > 0 && strings.HasPrefix(b.Kind, "ma-") && strings.HasPrefix(b.Ref, instance+"://") {
				return true
			}
		}
		return false
	}
	p, ok := r.CurrentProfile()
	return has(r.Tiles) || (ok && has(p.Tiles))
}

// currentMAReference explains why Music Assistant refused a stored title. It
// returns the address under which the same title is available now,
// errMAReferenceOutdated, or the original error if the address is not the
// reason. The stored assignment itself is never changed here.
func (a *API) currentMAReference(ctx context.Context, uri string, refused error) (string, error) {
	instance, title, ok := strings.Cut(uri, "://")
	var status *maStatusError
	if !ok || strings.HasPrefix(instance, "http") || !errors.As(refused, &status) {
		return "", refused
	}
	// Servers before 2.11 answer every failed command with 500.
	unknown := func(code int) bool {
		return code == http.StatusNotFound || code == http.StatusInternalServerError
	}
	if !unknown(status.status) && status.status != http.StatusBadRequest && status.status != http.StatusServiceUnavailable {
		return "", refused
	}
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return "", refused
	}
	if instance != "library" {
		var providers []maProviderInstance
		if err := maCall(ctx, cfg.ServerURL, token, "providers", nil, &providers); err != nil || len(providers) == 0 {
			return "", refused
		}
		stored, replacement := findMAInstance(providers, instance)
		if stored == nil {
			if replacement == "" || (a.parentalSettings().Enabled && hasMAInstanceLimit(a.parentalRuntimeSnapshot(), instance)) {
				return "", errMAReferenceOutdated
			}
			log.Printf("Music Assistant: %s is gone, playing a stored title from %s", instance, replacement)
			return replacement + "://" + title, nil
		}
		if !stored.Available {
			return "", refused // the service may come back
		}
	}
	if !unknown(status.status) {
		return "", refused
	}
	// The source exists, so ask for the title itself. A library number is
	// only valid in the Music Assistant database that assigned it.
	lookup := maCall(ctx, cfg.ServerURL, token, "music/item_by_uri", map[string]any{"uri": uri}, nil)
	if errors.As(lookup, &status) && unknown(status.status) {
		return "", errMAReferenceOutdated
	}
	return "", refused
}
