package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/debuglog"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

// "Share the listening position with Jellyfin" (off by default, as in
// MuPiBox Classic): the box tells the Jellyfin account how far a title was
// heard, and an album started anew continues where the account stopped, also
// when somebody listened on a phone in between.
//
// The position is written to the account's own data of the title. The session
// reports of Jellyfin's apps would not do: they are lost for a server API
// key, which belongs to no user. Needs Jellyfin 10.9 or newer.
const (
	jellyfinReportEvery = 5 * time.Second
	// While a title plays, the account is updated this often.
	jellyfinReportStepMS = 30_000
	// Jellyfin's own defaults: titles under five minutes and the first
	// five percent have no position, from ninety percent on it is played.
	jellyfinMinDurationMS = 5 * 60_000
	jellyfinMinPercent    = 5
	jellyfinPlayedPercent = 90
	// Reports that wait while the server is away; the oldest are dropped.
	jellyfinWaitingMax = 50
	jellyfinRetryMin   = 30 * time.Second
	jellyfinRetryMax   = 10 * time.Minute
)

type jellyfinReport struct {
	itemID     string
	positionMS int64
	played     bool
	at         time.Time // when it was heard, not when it was sent
}

// jellyfinReporter turns what the player shows into reports. It is used by
// one goroutine only.
type jellyfinReporter struct {
	itemID     string
	session    uint64
	positionMS int64
	durationMS int64
	sentMS     int64
	sentPlayed bool
	waiting    []jellyfinReport
	retryAt    time.Time
	delay      time.Duration
}

func jellyfinReportFor(itemID string, positionMS, durationMS int64) (jellyfinReport, bool) {
	if itemID == "" || durationMS <= 0 || positionMS <= 0 {
		return jellyfinReport{}, false
	}
	percent := positionMS * 100 / durationMS
	switch {
	case percent >= jellyfinPlayedPercent:
		return jellyfinReport{itemID: itemID, played: true}, true
	case durationMS < jellyfinMinDurationMS || percent < jellyfinMinPercent:
		return jellyfinReport{}, false
	}
	return jellyfinReport{itemID: itemID, positionMS: positionMS}, true
}

func (r *jellyfinReporter) add(report jellyfinReport) {
	for i, old := range r.waiting {
		if old.itemID == report.itemID {
			r.waiting = append(r.waiting[:i], r.waiting[i+1:]...)
			break
		}
	}
	r.waiting = append(r.waiting, report)
	if over := len(r.waiting) - jellyfinWaitingMax; over > 0 {
		r.waiting = append([]jellyfinReport(nil), r.waiting[over:]...)
	}
}

// settle queues the last known position of the current title.
func (r *jellyfinReporter) settle(now time.Time) {
	report, ok := jellyfinReportFor(r.itemID, r.positionMS, r.durationMS)
	if !ok || r.sentPlayed || !report.played && report.positionMS == r.sentMS {
		return
	}
	report.at = now
	r.add(report)
	r.sentMS, r.sentPlayed = report.positionMS, report.played
}

// observe looks at the player once.
func (r *jellyfinReporter) observe(status core.Status, now time.Time) {
	itemID := ""
	if status.Index >= 0 && status.Index < len(status.Queue) && status.State != "stopped" && status.State != "idle" {
		if track := status.Queue[status.Index]; track.Provider == "jellyfin" {
			itemID = strings.TrimPrefix(track.ID, "jellyfin:")
		}
	}
	if itemID != r.itemID || status.PlaybackSession != r.session {
		r.settle(now)
		r.itemID, r.session = itemID, status.PlaybackSession
		r.positionMS, r.durationMS, r.sentMS, r.sentPlayed = 0, 0, 0, false
	}
	if itemID == "" {
		return
	}
	position, duration := int64(status.Position*1000), int64(status.Duration*1000)
	if duration > 0 {
		r.durationMS = duration
	}
	if r.sentPlayed && position < r.positionMS {
		r.sentPlayed = false // started over or repeated
	}
	r.positionMS = position
	moved := position - r.sentMS
	if status.State != "playing" || moved >= jellyfinReportStepMS || moved <= -jellyfinReportStepMS {
		r.settle(now)
	}
}

func (a *API) jellyfinShares() bool {
	if a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && settings.Providers.Jellyfin.Enabled && settings.Providers.Jellyfin.ShareProgress
}

// send delivers the waiting reports, oldest first, and waits longer after
// every failure. It never touches the playback.
func (r *jellyfinReporter) send(ctx context.Context, a *API, now time.Time) {
	if len(r.waiting) == 0 || now.Before(r.retryAt) {
		return
	}
	user, cfg, token, err := a.jellyfinMe(ctx)
	for err == nil && len(r.waiting) > 0 {
		if err = jellyfinSendReport(ctx, cfg, token, user.ID, r.waiting[0]); err == nil {
			debuglog.Printf("jellyfin: reported item=%s pos=%dms played=%t", r.waiting[0].itemID, r.waiting[0].positionMS, r.waiting[0].played)
			r.waiting = r.waiting[1:]
		}
	}
	if err == nil {
		r.retryAt, r.delay = time.Time{}, 0
		return
	}
	r.delay = min(max(2*r.delay, jellyfinRetryMin), jellyfinRetryMax)
	r.retryAt = now.Add(r.delay)
	log.Printf("jellyfin: listening position not shared, retry in %s: %s", r.delay, debuglog.Line(err.Error()))
}

func jellyfinSendReport(ctx context.Context, cfg store.RemoteMediaProviderSettings, token, userID string, report jellyfinReport) error {
	item, user := url.PathEscape(report.itemID), "?userId="+url.QueryEscape(userID)
	heard := report.at.UTC().Format(time.RFC3339)
	if report.played {
		return jellyfinRequest(ctx, cfg.ServerURL, token, http.MethodPost, "/UserPlayedItems/"+item+user+"&datePlayed="+url.QueryEscape(heard), nil)
	}
	body, err := json.Marshal(map[string]any{
		"PlaybackPositionTicks": report.positionMS * 10_000,
		"LastPlayedDate":        heard,
	})
	if err != nil {
		return err
	}
	return jellyfinRequestBody(ctx, cfg.ServerURL, token, http.MethodPost, "/UserItems/"+item+"/UserData"+user, bytes.NewReader(body), nil)
}

// StartJellyfinProgress watches the player while sharing is switched on.
func (a *API) StartJellyfinProgress(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(jellyfinReportEvery)
		defer ticker.Stop()
		reporter := jellyfinReporter{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if a.Player == nil {
				continue
			}
			status := a.Player.Status()
			playing := status.Index >= 0 && status.Index < len(status.Queue) && status.Queue[status.Index].Provider == "jellyfin"
			if !playing && reporter.itemID == "" && len(reporter.waiting) == 0 {
				continue
			}
			if !a.jellyfinShares() {
				reporter = jellyfinReporter{}
				continue
			}
			reporter.observe(status, time.Now())
			sendCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			reporter.send(sendCtx, a, time.Now())
			cancel()
		}
	}()
}

func (a *API) jellyfinSmallStream() bool {
	if a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && settings.Providers.Jellyfin.SmallStream
}

// jellyfinSeconds asks for the length of one title; 0 when it is unknown.
func (a *API) jellyfinSeconds(ctx context.Context, itemID string) float64 {
	user, cfg, token, err := a.jellyfinMe(ctx)
	if err != nil {
		return 0
	}
	var found jellyfinItemsResponse
	params := url.Values{"userId": {user.ID}, "ids": {itemID}}
	if err := jellyfinRequest(ctx, cfg.ServerURL, token, http.MethodGet, "/Items?"+params.Encode(), &found); err != nil || len(found.Items) != 1 {
		return 0
	}
	return float64(found.Items[0].RunTimeTicks) / 10_000_000
}

// playJellyfinTrack plays one title.
func (a *API) playJellyfinTrack(ctx context.Context, itemID, title, cover string, restart bool) error {
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	if strings.TrimSpace(itemID) == "" {
		return errors.New("jellyfin track_id is required")
	}
	if err := a.pauseSpotifyIfPlaying("jellyfin"); err != nil {
		return err
	}
	track := library.Track{ID: "jellyfin:" + itemID, Title: title, Provider: "jellyfin",
		ResumePolicy: "position", Path: a.jellyfinStreamURL(itemID)}
	if a.jellyfinSmallStream() {
		track.Seconds = a.jellyfinSeconds(ctx, itemID)
	}
	return a.Player.Execute(core.Command{Action: "jellyfin", Queue: []library.Track{track}, Cover: cover,
		ContextID: "jellyfin", ContextTitle: "Jellyfin", Restart: restart})
}

// jellyfinDate is zero for a title nobody heard.
func jellyfinDate(value string) time.Time {
	date, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return date
}

// jellyfinAccountStart says where the account stopped in an album: a title
// begun and not finished, or else the title after the last one played. ok is
// false when the account knows nothing newer than localAt: the box's own
// reports come back with nearly the same time and are less exact than the
// position the box keeps.
func jellyfinAccountStart(children []spotifyChild, localAt time.Time) (index int, startMS int64, ok bool) {
	last := time.Time{}
	for i, child := range children {
		at := child.heardAt
		if at.IsZero() || !at.After(localAt.Add(time.Minute)) || !at.After(last) || !child.heardAll && child.heardMS <= 0 {
			continue
		}
		last, ok = at, true
		index, startMS = i, child.heardMS
		if child.heardAll {
			index, startMS = (i+1)%len(children), 0
		}
	}
	return index, startMS, ok
}
