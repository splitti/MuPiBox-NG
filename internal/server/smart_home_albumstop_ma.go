package server

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
)

// Only MA versions exposing an authoritative natural-end flag and complete
// queue identities are eligible. An idle player alone never means EOF.
type maAlbumArm struct {
	LocalSession      uint64
	LocalStopRevision uint64
	QueueID           string
	AlbumURI          string
	IDs               []string
	LastIndex         int
	NearEndAt         time.Time
}

func maQueueAlbum(item maQueueItemIdentity) string {
	if item.Media == nil || item.Media.MediaType != "track" || item.Duration <= 0 || math.IsNaN(item.Duration) || math.IsInf(item.Duration, 0) {
		return ""
	}
	if item.Origin != nil && item.Origin.Container != nil && item.Origin.Container.MediaType == "album" {
		return item.Origin.Container.URI
	}
	if item.Media.Album != nil {
		return item.Media.Album.URI
	}
	return ""
}
func maFiniteQueue(q maQueueIdentity) bool {
	return q.Active != nil && *q.Active && q.Ended != nil && q.Index != nil && q.Current != nil && q.Items > 0 && q.Items <= 500 &&
		q.Shuffle != nil && !*q.Shuffle && q.Autoplay != nil && !*q.Autoplay && q.Repeat == "off"
}
func makeMAAlbumArm(q maQueueIdentity, items []maQueueItemIdentity) (maAlbumArm, error) {
	var arm maAlbumArm
	if !maFiniteQueue(q) || *q.Ended || (q.State != "playing" && q.State != "paused") || len(items) != q.Items || *q.Index < 0 || *q.Index >= q.Items {
		return arm, errors.New("MA queue has no verified finite album completion")
	}
	arm.QueueID = q.ID
	arm.LastIndex = *q.Index
	seen := map[string]bool{}
	for _, it := range items {
		album := maQueueAlbum(it)
		if album == "" || it.ID == "" || seen[it.ID] || (arm.AlbumURI != "" && album != arm.AlbumURI) {
			return maAlbumArm{}, errors.New("MA queue is not one finite album")
		}
		arm.AlbumURI = album
		seen[it.ID] = true
		arm.IDs = append(arm.IDs, it.ID)
	}
	if q.Current.ID != arm.IDs[*q.Index] || maQueueAlbum(*q.Current) != arm.AlbumURI {
		return maAlbumArm{}, errors.New("MA queue changed")
	}
	return arm, nil
}
func sameMAAlbumItems(arm maAlbumArm, items []maQueueItemIdentity) bool {
	if len(items) != len(arm.IDs) {
		return false
	}
	for i, it := range items {
		if it.ID != arm.IDs[i] || maQueueAlbum(it) != arm.AlbumURI {
			return false
		}
	}
	return true
}

// Return wait, cancel or complete. Completion also requires recent actual
// playback close to the end of the last track, not a jump to an idle queue.
func stepMAAlbumArm(arm *maAlbumArm, q maQueueIdentity, now time.Time) string {
	if !maFiniteQueue(q) || q.ID != arm.QueueID || q.Items != len(arm.IDs) || *q.Index < arm.LastIndex || *q.Index < 0 || *q.Index >= len(arm.IDs) || q.Current.ID != arm.IDs[*q.Index] || maQueueAlbum(*q.Current) != arm.AlbumURI {
		return "cancel"
	}
	arm.LastIndex = *q.Index
	last := *q.Index == len(arm.IDs)-1
	if *q.Ended {
		if last && !arm.NearEndAt.IsZero() && now.Sub(arm.NearEndAt) <= 15*time.Second && (q.State == "idle" || q.State == "stopped") {
			return "complete"
		}
		return "cancel"
	}
	switch q.State {
	case "playing":
		if last && q.Elapsed > 0 && q.Elapsed >= q.Current.Duration-6 && q.Elapsed <= q.Current.Duration+2 {
			arm.NearEndAt = now
		} else {
			arm.NearEndAt = time.Time{}
		}
	case "paused", "buffering":
		// An old near-end observation cannot authorize a later manual stop.
		arm.NearEndAt = time.Time{}
	default:
		return "cancel"
	}
	return "wait"
}
func (a *API) prepareMAAlbumArm(ctx context.Context) (maAlbumArm, error) {
	var empty maAlbumArm
	state, player, e := a.musicAssistantLocalPlayback(ctx)
	if e != nil || (state != "playing" && state != "paused") {
		return empty, errors.New("No active local Music Assistant album")
	}
	id := maText(player["id"])
	q, e := a.readMAQueueIdentity(ctx, id)
	if e != nil || !maFiniteQueue(q) {
		return empty, errors.New("Music Assistant does not expose a verified queue-end signal")
	}
	items, e := a.readMAQueueItems(ctx, id, q.Items)
	if e != nil {
		return empty, e
	}
	arm, e := makeMAAlbumArm(q, items)
	if e != nil {
		return empty, e
	}
	// Verify the listing and the current position refer to the same queue.
	confirm, e := a.readMAQueueIdentity(ctx, id)
	if e != nil {
		return empty, e
	}
	if stepMAAlbumArm(&arm, confirm, time.Now()) != "wait" {
		return empty, errors.New("Music Assistant queue changed")
	}
	if a.Player != nil {
		arm.LocalSession, arm.LocalStopRevision, _, _ = a.Player.QueueEndArmState()
	}
	return arm, nil
}
func (a *API) maAlbumOtherPlayback() bool {
	if a.Spotify != nil && a.Spotify.Status().Playing() {
		return true
	}
	if a.Player != nil {
		st := a.Player.Status()
		if st.State == "playing" || st.State == "buffering" || st.State == "loading" {
			return true
		}
	}
	return false
}
func (a *API) maAlbumLocalUnchanged(arm maAlbumArm) bool {
	if a.Player == nil {
		return false
	}
	session, stop, _, _ := a.Player.QueueEndArmState()
	return session == arm.LocalSession && stop == arm.LocalStopRevision
}
func (a *API) verifiedMAAlbumEnd(ctx context.Context, arm maAlbumArm) bool {
	if a.maAlbumOtherPlayback() || !a.maAlbumLocalUnchanged(arm) {
		return false
	}
	q, e := a.readMAQueueIdentity(ctx, arm.QueueID)
	if e != nil || stepMAAlbumArm(&arm, q, time.Now()) != "complete" {
		return false
	}
	items, e := a.readMAQueueItems(ctx, arm.QueueID, len(arm.IDs))
	if e != nil || !sameMAAlbumItems(arm, items) {
		return false
	}
	state, player, e := a.musicAssistantLocalPlayback(ctx)
	return e == nil && maText(player["id"]) == arm.QueueID && (strings.EqualFold(state, "idle") || strings.EqualFold(state, "stopped")) && !a.maAlbumOtherPlayback()
}
func (a *API) checkMAAlbumStop(ctx context.Context, arm maAlbumArm, revision uint64) {
	s := &a.smartAlbumStop
	call, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	q, e := a.readMAQueueIdentity(call, arm.QueueID)
	cancel()
	decision := "cancel"
	if e == nil && !a.maAlbumOtherPlayback() && a.maAlbumLocalUnchanged(arm) {
		decision = stepMAAlbumArm(&arm, q, time.Now())
	}
	s.mu.Lock()
	if !s.armed || s.revision != revision || s.ma == nil {
		s.mu.Unlock()
		return
	}
	if decision == "cancel" {
		s.armed = false
		s.ma = nil
		s.mu.Unlock()
		return
	}
	s.ma = &arm
	if decision == "wait" {
		s.mu.Unlock()
		return
	}
	s.firing = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.firing = false
		if s.revision == revision {
			s.armed = false
			s.ma = nil
		}
		s.mu.Unlock()
	}()
	verify, done := context.WithTimeout(ctx, 5*time.Second)
	ok := a.verifiedMAAlbumEnd(verify, arm)
	done()
	if !ok || a.Connectivity == nil || ctx.Err() != nil {
		return
	}
	_ = a.PlayShutdownSoundOnceBlocking(25 * time.Second)
	// The shutdown sound can take time. Revalidate the authoritative ended
	// flag and queue fingerprint without requiring a second near-end sample.
	// Never let elapsed sound playback itself count as a new media session.
	arm.NearEndAt = time.Now()
	verify, done = context.WithTimeout(ctx, 5*time.Second)
	ok = a.verifiedMAAlbumEnd(verify, arm)
	done()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ok || ctx.Err() != nil || !s.armed || s.revision != revision || a.maAlbumOtherPlayback() || !a.maAlbumLocalUnchanged(arm) {
		a.resetShutdownSoundGuard()
		return
	}
	power, done := context.WithTimeout(ctx, 8*time.Second)
	defer done()
	if e = a.schedulePowerWithReason(power, "poweroff", "album"); e != nil {
		a.resetShutdownSoundGuard()
	}
}
func (a *API) cancelMAAlbumStop() {
	s := &a.smartAlbumStop
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ma != nil {
		s.revision++
		s.armed = false
		s.ma = nil
	}
}
