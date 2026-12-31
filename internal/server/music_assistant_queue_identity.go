package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"mupibox/internal/store"
)

type maIdentity struct {
	URI       string `json:"uri"`
	MediaType string `json:"media_type"`
}
type maQueueMedia struct {
	maIdentity
	Album   *maIdentity  `json:"album"`
	Artists []maIdentity `json:"artists"`
}
type maQueueItemIdentity struct {
	ID       string        `json:"queue_item_id"`
	Duration float64       `json:"duration"`
	Media    *maQueueMedia `json:"media_item"`
	Origin   *struct {
		Container *maIdentity `json:"container"`
	} `json:"origin"`
}
type maQueueIdentity struct {
	ID       string               `json:"queue_id"`
	Active   *bool                `json:"active"`
	Ended    *bool                `json:"ended"`
	Items    int                  `json:"items"`
	Index    *int                 `json:"current_index"`
	State    string               `json:"state"`
	Shuffle  *bool                `json:"shuffle_enabled"`
	Autoplay *bool                `json:"autoplay_enabled"`
	Repeat   string               `json:"repeat_mode"`
	Elapsed  float64              `json:"elapsed_time"`
	Current  *maQueueItemIdentity `json:"current_item"`
}

func (a *API) readMAQueueIdentity(ctx context.Context, id string) (maQueueIdentity, error) {
	var q maQueueIdentity
	if id == "" {
		return q, errors.New("local MA queue ID unavailable")
	}
	cfg, token, e := a.externalProviderConfig("music-assistant")
	if e != nil {
		return q, e
	}
	if !cfg.Enabled {
		return q, errors.New("Music Assistant disabled")
	}
	if e = maCall(ctx, cfg.ServerURL, token, "player_queues/get", map[string]any{"queue_id": id}, &q); e != nil {
		return q, e
	}
	if q.ID != id || q.Active == nil || !*q.Active {
		return q, errors.New("local MA queue identity unavailable")
	}
	return q, nil
}

// maQueueAtLastItem reports whether nothing follows the current title. If the
// queue cannot be read, the answer is no.
func (a *API) maQueueAtLastItem(ctx context.Context, id string) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	q, err := a.readMAQueueIdentity(ctx, id)
	return err == nil && q.Index != nil && q.Items > 0 && *q.Index == q.Items-1 && q.Repeat == "off"
}

func (a *API) readMAQueueItems(ctx context.Context, id string, count int) ([]maQueueItemIdentity, error) {
	if count < 1 || count > 500 {
		return nil, errors.New("unsupported MA queue size")
	}
	cfg, token, e := a.externalProviderConfig("music-assistant")
	if e != nil {
		return nil, e
	}
	if !cfg.Enabled {
		return nil, errors.New("Music Assistant disabled")
	}
	var items []maQueueItemIdentity
	e = maCall(ctx, cfg.ServerURL, token, "player_queues/items", map[string]any{"queue_id": id, "limit": count, "offset": 0}, &items)
	if e != nil {
		return nil, e
	}
	if len(items) != count {
		return nil, errors.New("incomplete MA queue listing")
	}
	return items, nil
}
func maContextQuotaType(kind string) bool {
	return kind == "album" || kind == "artist" || kind == "playlist"
}
func maQueueItemTileKeys(keys map[string]bool, item *maQueueItemIdentity) {
	if item == nil || item.Media == nil {
		return
	}
	addTileKey(keys, "ma-track", item.Media.URI)
	if item.Media.Album != nil {
		addTileKey(keys, "ma-context", item.Media.Album.URI)
	}
	for _, artist := range item.Media.Artists {
		addTileKey(keys, "ma-context", artist.URI)
	}
	if item.Origin != nil && item.Origin.Container != nil && maContextQuotaType(item.Origin.Container.MediaType) {
		addTileKey(keys, "ma-context", item.Origin.Container.URI)
	}
}
func hasMAContextQuota(r store.ParentalRuntimeState) bool {
	for _, b := range r.Tiles {
		if b.Kind == "ma-context" {
			return true
		}
	}
	if p, ok := r.CurrentProfile(); ok {
		for _, b := range p.Tiles {
			if b.Kind == "ma-context" {
				return true
			}
		}
	}
	return false
}

// One small cached read per active queue. Older servers without identity
// fields cannot be guessed from titles. No queue calls without context quotas.
func (a *API) maContextTileKeys(keys map[string]bool, player map[string]any, state string) {
	if !hasMAContextQuota(a.parentalRuntimeSnapshot()) {
		return
	}
	id := maText(player["id"])
	media, _ := player["current_media"].(map[string]any)
	uri := maText(media["uri"])
	if id == "" || uri == "" {
		return
	}
	a.maQuotaQueueMu.Lock()
	defer a.maQuotaQueueMu.Unlock()
	a.sendspinProbeMu.Lock()
	generation := a.sendspinProbeGeneration
	a.sendspinProbeMu.Unlock()
	key := id + "\x00" + uri + "\x00" + state + "\x00" + fmt.Sprint(generation)
	if key == a.maQuotaQueueKey && time.Now().Before(a.maQuotaQueueUntil) {
		for _, id := range a.maQuotaQueueKeys {
			keys[id] = true
		}
		return
	}
	call, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	q, e := a.readMAQueueIdentity(call, id)
	a.maQuotaQueueKey = key
	a.maQuotaQueueUntil = time.Now().Add(2 * time.Second)
	a.maQuotaQueueKeys = nil
	if e != nil || q.Current == nil || q.Current.Media == nil || (q.Current.Media.URI != uri && maText(player["active_source"]) != id) || !strings.EqualFold(q.State, state) {
		return
	}
	matched := map[string]bool{}
	maQueueItemTileKeys(matched, q.Current)
	for id := range matched {
		keys[id] = true
		a.maQuotaQueueKeys = append(a.maQuotaQueueKeys, id)
	}
}
