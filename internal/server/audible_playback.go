package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/debuglog"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

type audiblePlaybackResponse struct {
	Playable      bool   `json:"playable"`
	StreamURL     string `json:"stream_url"`
	ContentFormat string `json:"content_format"`
	PositionMS    int64  `json:"position_ms"`
	ACRAvailable  bool   `json:"acr_available"`
	Reason        string `json:"reason"`
}

func (a *API) audibleItemByASIN(asin string) (audibleSyncItem, bool) {
	asin = strings.TrimSpace(asin)
	for _, item := range a.audibleLibrarySnapshot() {
		if item.ASIN == asin {
			return item, true
		}
	}
	return audibleSyncItem{}, false
}

func (a *API) audibleHomeItem(book audibleSyncItem) HomeItem {
	asin := strings.TrimSpace(book.ASIN)
	title := strings.TrimSpace(book.Title)
	if title == "" {
		title = "Audible"
	}
	subtitle := strings.Join(book.Authors, ", ")
	if subtitle == "" {
		subtitle = strings.Join(book.Narrators, ", ")
	}
	return HomeItem{
		ID:               "audible-" + asin,
		Kind:             "audible-book",
		Title:            title,
		Subtitle:         subtitle,
		Cover:            a.audibleCachedCover(asin, book.Cover),
		ResumePolicy:     "position",
		Provider:         "audible",
		OfflineAvailable: false,
		AudiblePlayASIN:  asin,
		Capabilities:     CapabilitiesForKind("audible-book"),
		CreatedAt:        strings.TrimSpace(book.PurchaseDate),
	}
}

func parseAudibleSelection(sourceType, sourceRef string) []string {
	sourceType = strings.TrimSpace(sourceType)
	sourceRef = strings.TrimSpace(sourceRef)
	if sourceRef == "" {
		return nil
	}
	if sourceType == "book" {
		return []string{sourceRef}
	}
	if sourceType != "collection" {
		return nil
	}
	var values []string
	if err := json.Unmarshal([]byte(sourceRef), &values); err != nil {
		return nil
	}
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func (a *API) audibleContentASINs() map[string]struct{} {
	allowed := map[string]struct{}{}
	cfg := a.currentHomeConfig()
	for _, category := range cfg.Categories {
		for _, row := range category.Rows {
			if row.Provider != "audible" {
				continue
			}
			for _, asin := range parseAudibleSelection(row.SourceType, row.SourceRef) {
				asin = strings.ToUpper(strings.TrimSpace(asin))
				if asin != "" {
					allowed[asin] = struct{}{}
				}
			}
		}
	}
	return allowed
}

func (a *API) audibleCollectionBooks(row HomeRowConfig) []audibleSyncItem {
	refs := parseAudibleSelection(row.SourceType, row.SourceRef)
	if len(refs) == 0 {
		return nil
	}
	out := make([]audibleSyncItem, 0, len(refs))
	for _, asin := range refs {
		if book, ok := a.audibleItemByASIN(asin); ok {
			out = append(out, book)
		}
	}
	return out
}

func (a *API) audibleLibraryItems(row HomeRowConfig) []HomeItem {
	if !a.audibleProviderEnabled() {
		return []HomeItem{}
	}
	books := a.audibleCollectionBooks(row)
	if len(books) == 0 {
		return []HomeItem{}
	}
	if row.SourceType == "book" {
		return []HomeItem{a.audibleHomeItem(books[0])}
	}

	// Multiple selected Audible books behave exactly like multiple Spotify,
	// radio or local items: by default they are shown directly. The generic
	// row.Collection flag is the only switch that adds a named intermediate
	// collection level.
	items := make([]HomeItem, 0, len(books))
	for _, book := range books {
		items = append(items, a.audibleHomeItem(book))
	}
	return items
}

type audibleBrowseItem struct {
	ProviderType string            `json:"provider_type"`
	ProviderID   string            `json:"provider_id"`
	Name         string            `json:"name"`
	Subtitle     string            `json:"subtitle,omitempty"`
	Cover        string            `json:"cover,omitempty"`
	Capabilities MediaCapabilities `json:"capabilities"`
}

type audibleBrowseResponse struct {
	ParentType string              `json:"parent_type"`
	ParentID   string              `json:"parent_id"`
	Items      []audibleBrowseItem `json:"items"`
	Complete   bool                `json:"complete"`
	Total      int                 `json:"total"`
}

func (a *API) audibleCollectionRow(rowID string) (HomeRowConfig, bool) {
	rowID = strings.TrimSpace(rowID)
	if rowID == "" {
		return HomeRowConfig{}, false
	}
	cfg := a.currentHomeConfig()
	for _, category := range cfg.Categories {
		for _, row := range category.Rows {
			if row.ID == rowID && row.Provider == "audible" && row.SourceType == "collection" {
				return row, true
			}
		}
	}
	return HomeRowConfig{}, false
}

func (a *API) audibleCollectionChildren(rowID string) audibleBrowseResponse {
	response := audibleBrowseResponse{
		ParentType: "audible-collection", ParentID: rowID,
		Items: []audibleBrowseItem{}, Complete: true,
	}
	row, ok := a.audibleCollectionRow(rowID)
	if !ok {
		return response
	}
	for _, book := range a.audibleCollectionBooks(row) {
		subtitle := strings.Join(book.Authors, ", ")
		if subtitle == "" {
			subtitle = strings.Join(book.Narrators, ", ")
		}
		response.Items = append(response.Items, audibleBrowseItem{
			ProviderType: "audible-book",
			ProviderID:   book.ASIN,
			Name:         book.Title,
			Subtitle:     subtitle,
			Cover:        a.audibleCachedCover(book.ASIN, book.Cover),
			Capabilities: CapabilitiesForKind("audible-book"),
		})
	}
	response.Total = len(response.Items)
	return response
}

func (a *API) resolveAudiblePlayback(ctx context.Context, asin string) (audiblePlaybackResponse, error) {
	asin = strings.TrimSpace(asin)
	if asin == "" {
		return audiblePlaybackResponse{}, errors.New("Audible ASIN is required")
	}
	if !a.audibleProviderEnabled() {
		return audiblePlaybackResponse{}, errors.New("Audible provider is disabled")
	}
	if !a.audibleHelperAvailable() || !a.audibleAuthPresent() {
		return audiblePlaybackResponse{}, errors.New("Audible account is not connected")
	}
	result, err := a.runAudibleHelper(ctx, "playback", asin)
	if err != nil {
		return audiblePlaybackResponse{}, err
	}
	var response audiblePlaybackResponse
	raw, _ := json.Marshal(result)
	if err = json.Unmarshal(raw, &response); err != nil {
		return audiblePlaybackResponse{}, err
	}
	if !response.Playable || strings.TrimSpace(response.StreamURL) == "" {
		if response.Reason == "" {
			response.Reason = "Audible stream is not playable"
		}
		return response, errors.New(response.Reason)
	}
	return response, nil
}

func (a *API) playAudible(ctx context.Context, asin string) error {
	return a.playAudibleWithRestart(ctx, asin, false)
}

// playAudibleWithRestart starts an Audible book. Every normal start resumes
// (audit FINDING-001): from the local checkpoint, or from the position the
// Audible account reported with the license when that one is newer; see
// chooseAudibleStart. restart is the explicit "from the beginning".
func (a *API) playAudibleWithRestart(ctx context.Context, asin string, restart bool) error {
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	asin = strings.TrimSpace(asin)
	profile := a.activeProgressProfile()
	localOnly := profile != ""
	if err := a.checkTileKeys(a.mediaTileKeys("audible", asin, asin), time.Now()); err != nil {
		return err
	}
	var (
		local                   store.Progress
		localFound              bool
		cloudBefore, cloudAfter int64
		knownBefore, knownAfter bool
	)
	if a.Store != nil && !localOnly {
		cloudBefore, knownBefore, _ = a.Store.AudibleCloudPosition(asin)
	}
	playback, err := a.resolveAudiblePlayback(ctx, asin)
	if err != nil {
		return err
	}
	if a.Store != nil {
		var loadErr error
		if local, localFound, loadErr = a.Store.LoadProgress("audible", store.ProfileProgressAccount(profile, "audible", ""), asin); loadErr != nil {
			return loadErr
		}
		if !localOnly {
			cloudAfter, knownAfter, _ = a.Store.AudibleCloudPosition(asin)
		}
	}
	// A push or library sync that finished while the license request ran
	// makes the reported position possibly older than what we now know.
	remoteFresh := knownBefore == knownAfter && cloudBefore == cloudAfter
	book, found := a.audibleItemByASIN(asin)
	title := strings.TrimSpace(book.Title)
	cover := a.audibleCachedCover(asin, book.Cover)
	if !found && localFound {
		title = strings.TrimSpace(local.Title)
		if strings.TrimSpace(local.Cover) != "" {
			cover = local.Cover
		}
	}
	if title == "" {
		title = "Audible"
	}
	var startMS int64
	if !restart {
		remoteMS := playback.PositionMS
		if localOnly {
			remoteMS = 0
		}
		decision := chooseAudibleStart(local, localFound, cloudAfter, knownAfter, remoteMS, remoteFresh && !localOnly, int64(book.RuntimeMinutes*60_000))
		startMS = decision.StartMS
		log.Printf("audible: start asin=%s local=%dms cloud=%dms(known=%t) remote=%dms chosen=%dms reason=%s",
			asin, local.PositionMS, cloudAfter, knownAfter, playback.PositionMS, startMS, decision.Reason)
	}
	if remoteFresh && !localOnly && a.Store != nil {
		// What the account holds right now, read with the license: a local
		// checkpoint that differs from it is pushed by the position sync.
		if err := a.Store.SetAudibleCloudPosition(asin, playback.PositionMS); err != nil {
			log.Printf("audible: record cloud position for %s: %v", asin, err)
		}
	}
	streamURL := playback.StreamURL
	var parts []core.StreamPart
	bridged, err := a.registerAudibleStream(ctx, asin, streamURL)
	switch {
	case err == nil:
		streamURL = bridged[0].URL
		if len(bridged) > 1 {
			for _, part := range bridged {
				parts = append(parts, core.StreamPart{URL: part.URL, StreamPart: library.StreamPart{
					Offset: part.Offset, Duration: part.Duration, Total: bridged[len(bridged)-1].Offset + bridged[len(bridged)-1].Duration,
				}})
			}
			log.Printf("audible: %s plays as %d parts (book longer than %.1f h)", asin, len(parts), audibleHLSMaxSeconds/3600)
		}
	case errors.Is(err, errAudibleHLSFormat):
		// A format the bridge does not know: the direct stream is the
		// only option. The error embeds the signed URL; never log its query.
		log.Printf("audible: %s plays without timestamp bridge: %s", asin, debuglog.Line(err.Error()))
	default:
		// Network trouble: the direct stream would hit the same CDN, and
		// without timestamps a resume there reads the book from the start
		// and ends at once (audit FINDING-002). Report instead.
		log.Printf("audible: %s stream unavailable: %s", asin, debuglog.Line(err.Error()))
		return errors.New("Audible-Stream gerade nicht erreichbar, bitte später erneut versuchen")
	}
	// Do not apply a position selected for another profile after a slow license or stream lookup.
	a.profileSwitchMu.Lock()
	defer a.profileSwitchMu.Unlock()
	if profile != a.activeProgressProfile() {
		return errors.New("profile changed; select the book again")
	}
	if err := a.pauseSpotifyIfPlaying("audible"); err != nil {
		return err
	}
	return a.Player.Execute(core.Command{Restart: restart, StartMS: startMS,
		Action: "audible", StreamURL: streamURL, Parts: parts,
		Title: title, TrackID: asin, Cover: cover,
		ContextID: asin, ContextTitle: title,
	})
}

// audibleRegisterAttempts bounds the bridge setup: a short network hiccup is
// retried, a lasting outage ends in a clear error instead of a loop.
const audibleRegisterAttempts = 3

// registerAudibleStream sets up the timestamp bridge, retrying network
// errors with a short backoff. Format errors are returned at once.
func (a *API) registerAudibleStream(ctx context.Context, asin, streamURL string) ([]audibleHLSPart, error) {
	delay := 500 * time.Millisecond
	for attempt := 1; ; attempt++ {
		parts, err := a.audibleHLS().register(ctx, streamURL)
		if err == nil || errors.Is(err, errAudibleHLSFormat) || attempt >= audibleRegisterAttempts || ctx.Err() != nil {
			return parts, err
		}
		log.Printf("audible: %s stream setup attempt %d failed, retrying: %s", asin, attempt, debuglog.Line(err.Error()))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		delay *= 3
	}
}

// audibleStartDecision is where a normal Audible start resumes, and why
// (logged, so a wrong resume can be traced without guessing).
type audibleStartDecision struct {
	StartMS int64
	Reason  string
}

// chooseAudibleStart picks the resume position of a normal (non-restart)
// Audible start. Inputs: the local checkpoint, the last position known to be
// stored in the Audible account (cloudMS, from our own pushes and syncs) and
// the position Audible reported just now with the license (remoteMS, 0 =
// unknown; remoteFresh=false when a sync raced the request).
//
// No wall clocks are compared (the Pi has no RTC, audit FINDING-004), and
// the larger value is not taken blindly -- a deliberate rewind on either
// device must survive:
//
//   - a local checkpoint that differs from cloudMS has not reached Audible
//     yet ("unsynced") and wins;
//   - otherwise a remote position that differs from cloudMS was set by
//     another device and wins;
//   - only when both sides changed is the further position taken, so a
//     conflict never silently discards hours of listening.
func chooseAudibleStart(local store.Progress, localFound bool, cloudMS int64, cloudKnown bool, remoteMS int64, remoteFresh bool, runtimeMS int64) audibleStartDecision {
	durationMS := local.DurationMS
	if runtimeMS > 0 {
		durationMS = runtimeMS
	}
	usable := func(positionMS int64) bool {
		return positionMS >= store.AudibleMinSyncPositionMS && (durationMS <= 0 || positionMS < durationMS-3000)
	}
	localUsable := localFound && !local.Completed && usable(local.PositionMS)
	localUnsynced := localUsable && cloudKnown && local.PositionMS != cloudMS
	remoteUsable := usable(remoteMS)
	remoteMoved := remoteFresh && cloudKnown && remoteUsable && remoteMS != cloudMS
	switch {
	case localUnsynced && remoteMoved && remoteMS > local.PositionMS:
		return audibleStartDecision{remoteMS, "conflict-cloud-further"}
	case localUnsynced:
		return audibleStartDecision{local.PositionMS, "local-unsynced"}
	case remoteMoved:
		return audibleStartDecision{remoteMS, "cloud-newer"}
	case localFound && local.Completed:
		return audibleStartDecision{0, "finished"}
	case localUsable:
		return audibleStartDecision{local.PositionMS, "local"}
	case remoteUsable:
		return audibleStartDecision{remoteMS, "cloud"}
	}
	return audibleStartDecision{0, "beginning"}
}

func (a *API) pushAudiblePosition(ctx context.Context, asin string, positionMS int64) error {
	asin = strings.TrimSpace(asin)
	if asin == "" || positionMS <= 0 {
		return nil
	}
	_, err := a.runAudibleHelper(ctx, "position", asin, strconv.FormatInt(positionMS, 10))
	return err
}

func (a *API) audiblePlayerSnapshot() (asin string, positionMS int64, state string, ok bool) {
	if a.Player == nil {
		return "", 0, "", false
	}
	status := a.Player.Status()
	if status.Index < 0 || status.Index >= len(status.Queue) {
		return "", 0, status.State, false
	}
	track := status.Queue[status.Index]
	if track.Provider != "audible" || strings.TrimSpace(track.ID) == "" {
		return "", 0, status.State, false
	}
	return track.ID, int64(status.Position * 1000), status.State, true
}

// audiblePushBackoff spaces out position pushes that keep failing. Each push
// starts the Python Audible helper, and a failed push never updates the
// last-pushed state, so without it an expired login or an unreachable
// Audible API made the 5 s poll start a new Python process every 5 s for the
// whole playback -- seconds of CPU per start on a Pi 3. A different book is
// tried at once; a successful push resets the delay.
type audiblePushBackoff struct {
	asin    string
	retryAt time.Time
	delay   time.Duration
}

const (
	audiblePushRetryMin = 30 * time.Second
	audiblePushRetryMax = 10 * time.Minute
)

func (b *audiblePushBackoff) allow(asin string, now time.Time) bool {
	return asin != b.asin || !now.Before(b.retryAt)
}

func (b *audiblePushBackoff) failed(asin string, now time.Time) {
	if asin != b.asin || b.delay == 0 {
		b.asin, b.delay = asin, audiblePushRetryMin
	} else {
		b.delay = min(2*b.delay, audiblePushRetryMax)
	}
	b.retryAt = now.Add(b.delay)
}

func (b *audiblePushBackoff) succeeded() {
	*b = audiblePushBackoff{}
}

const (
	audiblePushInterval = 5 * time.Second
	// audiblePushPlayingDeltaMS: while a book plays, Audible is updated
	// about every 30 s of listening; pause, stop, a book switch, a seek
	// and shutdown are pushed at once.
	audiblePushPlayingDeltaMS = 30_000
	// audiblePushBatch bounds the Python helper starts per round when an
	// offline backlog is caught up.
	audiblePushBatch = 3
	// audiblePushAll is the backoff key: failures (offline, expired login)
	// concern the account, not a single book.
	audiblePushAll = "*"
)

// StartAudiblePositionPush keeps the Audible account in step with the local
// checkpoints. The local checkpoint (written and guarded by core.Controller)
// is the single source: whatever differs from the last position known to be
// in the account is pending and pushed, so a book switch, pause, stop and an
// offline phase all catch up without separate code paths (audit
// FINDING-003). Pending state lives in the database and survives restarts.
func (a *API) StartAudiblePositionPush(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(audiblePushInterval)
		defer ticker.Stop()
		var backoff audiblePushBackoff
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			a.pushPendingAudiblePositions(ctx, &backoff, false)
		}
	}()
}

// pushPendingAudiblePositions pushes local Audible checkpoints the account
// does not have yet. final also pushes the playing book regardless of the
// 30 s throttle (shutdown). It never blocks playback: it only reads the
// player status and runs while no library sync compares positions.
func (a *API) pushPendingAudiblePositions(ctx context.Context, backoff *audiblePushBackoff, final bool) {
	if a.Store == nil || !a.audibleProviderEnabled() || a.activeProgressProfile() != "" {
		return
	}
	pending, err := a.Store.PendingAudiblePositions(4 * audiblePushBatch)
	if err != nil || len(pending) == 0 {
		return
	}
	if !a.audibleHelperAvailable() || !a.audibleAuthPresent() {
		return
	}
	if up, _ := networkState(); !a.internetAvailable(up) {
		return
	}
	// The library sync decides per book whether the local or the remote
	// position wins; a push landing in the middle would make it compare
	// against a stale remote value.
	if !a.audibleSyncMu.TryLock() {
		return
	}
	defer a.audibleSyncMu.Unlock()
	activeASIN, _, state, active := a.audiblePlayerSnapshot()
	pushed := 0
	for _, p := range pending {
		if !final && active && state == "playing" && p.ASIN == activeASIN &&
			p.LocalMS > p.CloudMS-audiblePushPlayingDeltaMS && p.LocalMS < p.CloudMS+audiblePushPlayingDeltaMS {
			continue
		}
		now := time.Now()
		if !backoff.allow(audiblePushAll, now) {
			return
		}
		pushCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		err := a.pushAudiblePosition(pushCtx, p.ASIN, p.LocalMS)
		cancel()
		if err != nil {
			backoff.failed(audiblePushAll, now)
			log.Printf("audible: position push failed (asin=%s, retry in %s): %s", p.ASIN, backoff.delay, debuglog.Line(err.Error()))
			return
		}
		backoff.succeeded()
		if err := a.Store.SetAudibleCloudPosition(p.ASIN, p.LocalMS); err != nil {
			log.Printf("audible: record pushed position for %s: %v", p.ASIN, err)
		}
		debuglog.Printf("audible: push asin=%s pos=%dms prev=%dms", p.ASIN, p.LocalMS, p.CloudMS)
		if pushed++; pushed >= audiblePushBatch {
			return
		}
	}
}

// FlushAudiblePositions saves the player's checkpoint and pushes every
// pending Audible position once. Bounded by ctx so shutdown never waits for
// an unreachable network; what does not make it stays pending in the
// database and is pushed after the next start.
func (a *API) FlushAudiblePositions(ctx context.Context) {
	if a.Player != nil {
		if err := a.Player.SaveCheckpoint(); err != nil {
			log.Printf("audible: final checkpoint: %v", err)
		}
	}
	var backoff audiblePushBackoff
	a.pushPendingAudiblePositions(ctx, &backoff, true)
}

func (a *API) audibleResumeItem(progress store.Progress) (HomeItem, bool) {
	if strings.TrimSpace(progress.MediaID) == "" {
		return HomeItem{}, false
	}
	title := strings.TrimSpace(progress.Title)
	if title == "" {
		if book, ok := a.audibleItemByASIN(progress.MediaID); ok {
			title = book.Title
		}
	}
	if title == "" {
		title = "Audible"
	}
	cover := progress.Cover
	if book, ok := a.audibleItemByASIN(progress.MediaID); ok {
		cover = a.audibleCachedCover(book.ASIN, book.Cover)
	}
	target := &ResumeTarget{
		Provider: "audible", MediaID: progress.MediaID,
		ContextID: progress.MediaID, PositionMS: progress.PositionMS,
	}
	return HomeItem{
		ID: "resume-audible-" + progress.MediaID, Kind: "resume",
		Title: title, Subtitle: resumeSubtitle(progress, progress.Subtitle),
		Cover: cover, ResumePolicy: "position", Provider: "audible",
		OfflineAvailable: false, ResumeTarget: target,
		Capabilities: MediaCapabilities{CanPlay: true, HasArtwork: cover != ""},
		CreatedAt:    progress.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}, true
}
