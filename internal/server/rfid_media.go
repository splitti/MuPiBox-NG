package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
	podcastprovider "mupibox/internal/providers/podcast"
	"mupibox/internal/store"
)

// Cards for media of a Jellyfin server and the choice of a podcast episode.

const jellyfinTargetType = "jellyfin-item"

// jellyfinCardTarget reads "<album|playlist|track>:<id>". A whole artist has
// no single medium and gets no card.
func jellyfinCardTarget(targetID string) (mediaType, id string, err error) {
	mediaType, id, _ = strings.Cut(targetID, ":")
	if !slices.Contains([]string{"album", "playlist", "track"}, mediaType) || id == "" ||
		strings.IndexFunc(id, func(r rune) bool {
			return (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '-'
		}) >= 0 {
		return "", "", errors.New("Jellyfin card target must be album, playlist or track with its id")
	}
	return mediaType, id, nil
}

// jellyfinItemEntry finds a medium among the released Jellyfin entries.
func (a *API) jellyfinItemEntry(targetID string) (store.ExternalContentItem, bool) {
	mediaType, id, err := jellyfinCardTarget(targetID)
	if err != nil || a.Store == nil {
		return store.ExternalContentItem{}, false
	}
	for _, c := range a.currentHomeConfig().Categories {
		for _, row := range c.Rows {
			if row.Provider != "jellyfin" {
				continue
			}
			items, err := a.Store.ListExternalContentItems(row.ID, "jellyfin")
			if err != nil {
				continue
			}
			for _, item := range items {
				if item.ProviderID == id && item.MediaType == mediaType {
					return item, true
				}
			}
		}
	}
	return store.ExternalContentItem{}, false
}

// playJellyfinCollection plays an album or playlist as one queue and goes on
// with the title that was heard last in it.
func (a *API) playJellyfinCollection(ctx context.Context, target PlaybackTarget) error {
	children, err := a.jellyfinChildren(ctx, target.Type, target.ID)
	if err != nil {
		return err
	}
	if len(children.Items) == 0 {
		return errors.New("this Jellyfin medium has no titles")
	}
	queue := make([]library.Track, 0, len(children.Items))
	small := a.jellyfinSmallStream()
	for _, child := range children.Items {
		track := library.Track{ID: "jellyfin:" + child.ProviderID, Title: child.Name,
			Provider: "jellyfin", ResumePolicy: "position", Path: a.jellyfinStreamURL(child.ProviderID)}
		if small {
			track.Seconds = float64(child.DurationMS) / 1000
		}
		queue = append(queue, track)
	}
	contextID := "jellyfin:" + target.ID
	index, startMS := 0, int64(0)
	if !target.Restart && a.Store != nil {
		// Title by title: the list of recent ones leaves out finished titles.
		account := a.activeProgressPolicy().Account("jellyfin", "")
		var lastAt time.Time
		for i, track := range queue {
			p, found, err := a.Store.LoadProgress("jellyfin", account, track.ID)
			if err != nil {
				return err
			}
			if !found || p.ContextID != contextID || !p.UpdatedAt.After(lastAt) {
				continue
			}
			lastAt, index, startMS = p.UpdatedAt, i, p.PositionMS
			// A finished title: the next one, after the last the start.
			if p.Completed || progressLooksCompleted(p) {
				index, startMS = (i+1)%len(queue), 0
			}
		}
		if a.jellyfinShares() {
			if at, from, ok := jellyfinAccountStart(children.Items, lastAt); ok {
				index, startMS = at, from
			}
		}
	}
	if err := a.pauseSpotifyIfPlaying("jellyfin"); err != nil {
		return err
	}
	title := target.Name
	if title == "" {
		title = "Jellyfin"
	}
	return a.Player.Execute(core.Command{Action: "jellyfin", Queue: queue, ItemIndex: index,
		ContextID: contextID, ContextTitle: title, Cover: target.Cover, Restart: target.Restart, StartMS: startMS})
}

// pickPodcastEpisode is what a card starts: the episode somebody began, else
// the newest one not heard yet, else the newest.
func (a *API) pickPodcastEpisode(feed podcastprovider.Feed) (podcastprovider.Episode, error) {
	latest, err := latestPodcastEpisode(feed)
	if err != nil || a.Store == nil {
		return latest, err
	}
	account := a.activeProgressPolicy().Account("podcast", "")
	var begun, unheard podcastprovider.Episode
	var begunAt time.Time
	for _, ep := range feed.Episodes {
		p, found, err := a.Store.LoadProgress("podcast", account, ep.ID)
		if err != nil {
			return latest, nil
		}
		done := found && (p.Completed || progressLooksCompleted(p))
		if found && !done && !positionExpired(a.podcastMarks(), p, time.Now()) && p.PositionMS >= 5000 && (begun.ID == "" || p.UpdatedAt.After(begunAt)) {
			begun, begunAt = ep, p.UpdatedAt
		}
		if !done && (unheard.ID == "" || ep.Published.After(unheard.Published)) {
			unheard = ep
		}
	}
	switch {
	case begun.ID != "":
		return begun, nil
	case unheard.ID != "":
		return unheard, nil
	}
	return latest, nil
}

// pickCachedEpisode is the same choice among the downloaded episodes.
func (a *API) pickCachedEpisode(cached []podcastOfflineMeta) string {
	if chosen := a.chosenCached(cached[0].ContextID, cached); len(chosen) > 0 {
		cached = chosen
	}
	feed := podcastprovider.Feed{}
	for _, entry := range cached {
		published, _ := time.Parse(time.RFC3339, entry.PublishedAt)
		feed.Episodes = append(feed.Episodes, podcastprovider.Episode{ID: entry.MediaID, Published: published})
	}
	if ep, err := a.pickPodcastEpisode(feed); err == nil {
		return ep.ID
	}
	return cached[0].MediaID
}
