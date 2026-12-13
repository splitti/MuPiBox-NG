package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/debuglog"
	"mupibox/internal/store"
)

// Audible sync schedule (audit FINDING-008b). The full library listing
// (purchases, finished flags, every position: 1 + N/25 requests and a Python
// start) used to run every 90 s, also in standby. Now:
//   - the library is listed at start and every audibleLibrarySyncInterval
//     (and on demand from the admin page);
//   - cross-device positions are fetched every audiblePositionSyncInterval,
//     only for the books the box shows (content and "Zuletzt gehört") --
//     usually a single request. Starting a book reads Audible's current
//     position with the license anyway, so nothing depends on this being
//     fast;
//   - nothing runs in standby; failures back off up to audibleSyncRetryMax.
//
// Position pushes (StartAudiblePositionPush) are independent of this
// schedule: throttling the library listing never delays or loses them.
const (
	audibleLibrarySyncInterval  = 12 * time.Hour
	audiblePositionSyncInterval = 30 * time.Minute
	audibleSyncCheckEvery       = time.Minute
	audibleSyncRetryMin         = 30 * time.Second
	audibleSyncRetryMax         = 15 * time.Minute
	// audibleLibraryLimit bounds the paged library listing.
	audibleLibraryLimit = 5000
	// audiblePositionSyncMaxASINs bounds the books of one position sync.
	audiblePositionSyncMaxASINs = 100
)

type audibleSyncPayload struct {
	Connected bool              `json:"connected"`
	Items     []audibleSyncItem `json:"items"`
}

type audibleSyncItem struct {
	ASIN            string   `json:"asin"`
	Title           string   `json:"title"`
	Authors         []string `json:"authors"`
	Narrators       []string `json:"narrators"`
	Cover           string   `json:"cover"`
	RuntimeMinutes  float64  `json:"runtime_minutes"`
	PurchaseDate    string   `json:"purchase_date"`
	PercentComplete float64  `json:"percent_complete"`
	IsFinished      bool     `json:"is_finished"`
	PositionMS      int64    `json:"position_ms"`
	LastUpdated     string   `json:"last_updated"`
	FinishedAt      string   `json:"finished_at"`
}

func parseAudibleTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			if parsed.Location() == time.Local {
				parsed = parsed.UTC()
			}
			return parsed.UTC()
		}
	}
	return time.Time{}
}

func laterAudibleTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (a *API) audibleProviderEnabled() bool {
	if a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && settings.Providers.Audible.Enabled
}

func (a *API) audibleAuthPresent() bool {
	_, _, stateDir := a.audiblePaths()
	for _, name := range []string{"auth.json", "auth.key"} {
		info, err := os.Stat(filepath.Join(stateDir, name))
		if err != nil || info.IsDir() {
			return false
		}
	}
	return true
}

func decodeAudibleSyncPayload(result map[string]any) (audibleSyncPayload, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return audibleSyncPayload{}, err
	}
	var payload audibleSyncPayload
	if err = json.Unmarshal(raw, &payload); err != nil {
		return audibleSyncPayload{}, err
	}
	return payload, nil
}

func (a *API) cacheAudibleLibrary(result map[string]any) error {
	payload, err := decodeAudibleSyncPayload(result)
	if err != nil {
		return err
	}
	items := append([]audibleSyncItem(nil), payload.Items...)
	a.audibleLibraryMu.Lock()
	a.audibleLibrary = items
	a.audibleLibraryMu.Unlock()
	return nil
}

func (a *API) audibleLibrarySnapshot() []audibleSyncItem {
	a.audibleLibraryMu.RLock()
	defer a.audibleLibraryMu.RUnlock()
	return append([]audibleSyncItem(nil), a.audibleLibrary...)
}

func (a *API) audibleCachedCover(asin, fallback string) string {
	if a.ArtworkCache != nil && strings.TrimSpace(asin) != "" {
		if diskPath := a.ArtworkCache.CachedPath("audible:probe:" + asin); diskPath != "" {
			return "/api/artwork/" + filepath.Base(diskPath)
		}
	}
	return strings.TrimSpace(fallback)
}

func (a *API) cacheAudibleCover(ctx context.Context, asin, remote string) (string, error) {
	asin = strings.TrimSpace(asin)
	remote = strings.TrimSpace(remote)
	if a.ArtworkCache == nil {
		return "", errors.New("artwork cache is not available")
	}
	if asin == "" || remote == "" {
		return "", errors.New("Audible artwork requires ASIN and cover URL")
	}
	if diskPath := a.ArtworkCache.CachedPath("audible:probe:" + asin); diskPath != "" {
		return "/api/artwork/" + filepath.Base(diskPath), nil
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(remote); err != nil {
			return "", err
		}
	}
	diskPath, err := a.ArtworkCache.Fetch(ctx, "audible:probe:"+asin, remote)
	if err != nil {
		return "", err
	}
	return "/api/artwork/" + filepath.Base(diskPath), nil
}

func (a *API) importAudibleProgress(result map[string]any) (int, error) {
	if a.Store == nil {
		return 0, nil
	}
	payload, err := decodeAudibleSyncPayload(result)
	if err != nil {
		return 0, fmt.Errorf("decode Audible sync payload: %w", err)
	}
	return a.importAudibleItems(payload.Items)
}

// importAudibleItems applies Audible's positions (library sync or position
// sync) to the local checkpoints; see the rules inside.
func (a *API) importAudibleItems(items []audibleSyncItem) (int, error) {
	cloud, err := a.Store.AudibleCloudPositions()
	if err != nil {
		return 0, err
	}
	// What the account holds now. A local checkpoint that differs from it
	// is pending and pushed by StartAudiblePositionPush.
	cloudNow := map[string]int64{}
	defer func() {
		if err := a.Store.SetAudibleCloudPositions(cloudNow); err != nil {
			log.Printf("audible: record cloud positions: %v", err)
		}
	}()
	activeASIN, _, _, active := a.audiblePlayerSnapshot()
	imported := 0
	for _, item := range items {
		asin := strings.TrimSpace(item.ASIN)
		if asin == "" {
			continue
		}
		// The playing book belongs to the player; its position reaches the
		// account through the push, never the other way round mid-listen.
		if active && asin == activeASIN {
			continue
		}

		existing, found, loadErr := a.Store.LoadProgress("audible", "", asin)
		if loadErr != nil {
			return imported, loadErr
		}
		cloudNow[asin] = max(0, item.PositionMS)

		remoteUpdated := laterAudibleTime(parseAudibleTime(item.LastUpdated), parseAudibleTime(item.FinishedAt))
		if lastCloud, known := cloud[asin]; known {
			// No wall clocks (audit FINDING-004): a local checkpoint that
			// differs from the last known cloud position has not been
			// pushed yet and wins -- unless another device moved further
			// in the meantime, then the further position wins the conflict.
			unsynced := found && !existing.Completed &&
				existing.PositionMS >= store.AudibleMinSyncPositionMS && existing.PositionMS != lastCloud
			cloudMovedFurther := !item.IsFinished && item.PositionMS != lastCloud && item.PositionMS > existing.PositionMS
			if unsynced && !cloudMovedFurther {
				continue
			}
		} else if found && !remoteUpdated.IsZero() && existing.UpdatedAt.After(remoteUpdated) {
			// First sync after the upgrade (no cloud knowledge yet): keep the
			// previous timestamp rule once. The newer local checkpoint then
			// differs from the cloud position recorded above and is pushed.
			continue
		}

		durationMS := int64(item.RuntimeMinutes * 60_000)
		positionMS := item.PositionMS
		// Audible's own account-wide finished flag is authoritative. A
		// position close to the end is still resumable when Audible itself
		// says the book is unfinished (e.g. credits or a few minutes left).
		completed := item.IsFinished

		// No remote position exists yet. A finished flag can still retire a
		// previously-saved Resume entry; otherwise there is nothing to import.
		if positionMS <= 0 {
			if !completed || !found {
				continue
			}
			positionMS = existing.PositionMS
			if durationMS <= 0 {
				durationMS = existing.DurationMS
			}
		}

		if remoteUpdated.IsZero() {
			if found && !existing.UpdatedAt.IsZero() {
				remoteUpdated = existing.UpdatedAt
			} else {
				remoteUpdated = time.Now().UTC()
			}
		}

		progress := store.Progress{
			Provider:     "audible",
			MediaID:      asin,
			ContextID:    asin,
			PositionMS:   max(int64(0), positionMS),
			DurationMS:   max(int64(0), durationMS),
			Completed:    completed,
			Title:        strings.TrimSpace(item.Title),
			Subtitle:     strings.Join(item.Authors, ", "),
			Cover:        a.audibleCachedCover(asin, item.Cover),
			ContextTitle: strings.TrimSpace(item.Title),
			UpdatedAt:    remoteUpdated,
		}
		if progress.Title == "" {
			progress.Title = "Audible"
		}
		if found &&
			existing.PositionMS == progress.PositionMS &&
			existing.DurationMS == progress.DurationMS &&
			existing.Completed == progress.Completed &&
			existing.ContextID == progress.ContextID &&
			existing.Title == progress.Title &&
			existing.Subtitle == progress.Subtitle &&
			existing.Cover == progress.Cover &&
			existing.ContextTitle == progress.ContextTitle &&
			existing.UpdatedAt.Equal(progress.UpdatedAt) {
			continue
		}
		if err = a.Store.SaveProgress(progress); err != nil {
			return imported, err
		}
		imported++
	}
	return imported, nil
}

func (a *API) syncAudibleProgress(ctx context.Context) (int, error) {
	if a.Store == nil || !a.audibleProviderEnabled() || !a.audibleHelperAvailable() || !a.audibleAuthPresent() {
		a.audibleReady.Store(false)
		return 0, nil
	}
	a.audibleSyncMu.Lock()
	defer a.audibleSyncMu.Unlock()

	result, err := a.runAudibleHelper(ctx, "sync", "--limit", strconv.Itoa(audibleLibraryLimit))
	if err != nil {
		a.audibleReady.Store(false)
		return 0, err
	}
	if connected, _ := result["connected"].(bool); !connected {
		a.audibleReady.Store(false)
		return 0, errors.New("Audible account is not connected")
	}
	if err = a.cacheAudibleLibrary(result); err != nil {
		a.audibleReady.Store(false)
		return 0, err
	}
	imported, err := a.importAudibleProgress(result)
	a.audibleReady.Store(err == nil)
	return imported, err
}

// syncAudiblePositions fetches Audible's positions of the books the box
// shows (content rows and unfinished local checkpoints) without the library
// listing, and imports them with the library's metadata.
func (a *API) syncAudiblePositions(ctx context.Context) (int, error) {
	if a.Store == nil || !a.audibleProviderEnabled() || !a.audibleHelperAvailable() || !a.audibleAuthPresent() {
		return 0, nil
	}
	asins := a.audibleRelevantASINs()
	if len(asins) == 0 {
		return 0, nil
	}
	a.audibleSyncMu.Lock()
	defer a.audibleSyncMu.Unlock()
	result, err := a.runAudibleHelper(ctx, "positions", asins...)
	if err != nil {
		return 0, err
	}
	payload, err := decodeAudibleSyncPayload(result)
	if err != nil {
		return 0, err
	}
	items := make([]audibleSyncItem, 0, len(payload.Items))
	for _, position := range payload.Items {
		book, ok := a.audibleItemByASIN(position.ASIN)
		if !ok {
			continue // no longer in the library: the next library sync decides
		}
		book.PositionMS, book.LastUpdated = position.PositionMS, position.LastUpdated
		items = append(items, book)
	}
	return a.importAudibleItems(items)
}

var audibleASINPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,20}$`)

// audibleRelevantASINs lists the books whose cross-device position the box
// shows: selected in a content row, or with an unfinished local checkpoint
// ("Zuletzt gehört"). Only well-formed ASINs, never more than
// audiblePositionSyncMaxASINs.
func (a *API) audibleRelevantASINs() []string {
	seen := map[string]bool{}
	var out []string
	add := func(asin string) {
		asin = strings.TrimSpace(asin)
		if asin == "" || seen[strings.ToUpper(asin)] || !audibleASINPattern.MatchString(asin) || len(out) >= audiblePositionSyncMaxASINs {
			return
		}
		seen[strings.ToUpper(asin)] = true
		out = append(out, asin)
	}
	if entries, err := a.Store.ListRecentProgress(audiblePositionSyncMaxASINs * 4); err == nil {
		for _, p := range entries {
			if p.Provider == "audible" {
				add(p.MediaID)
			}
		}
	}
	content := a.audibleContentASINs()
	for _, book := range a.audibleLibrarySnapshot() {
		if _, selected := content[strings.ToUpper(book.ASIN)]; selected {
			add(book.ASIN)
		}
	}
	return out
}

// audibleSyncDue decides what the sync loop runs now: the library listing
// (first run, after audibleLibrarySyncInterval, or while Audible is not
// ready), else the position sync after audiblePositionSyncInterval. Nothing
// in standby or during a failure backoff.
func audibleSyncDue(now, lastLibrary, lastPositions, retryAt time.Time, ready, standby bool) (library, positions bool) {
	if standby || now.Before(retryAt) {
		return false, false
	}
	if !ready || lastLibrary.IsZero() || now.Sub(lastLibrary) >= audibleLibrarySyncInterval {
		return true, false
	}
	return false, now.Sub(lastPositions) >= audiblePositionSyncInterval
}

// StartAudibleSync waits for real internet connectivity instead of an
// arbitrary boot delay. Work stays in a goroutine and never blocks the UI.
// A successful library sync unlocks Audible cards; see the schedule at the
// top of this file.
func (a *API) StartAudibleSync(ctx context.Context) {
	go func() {
		timer := time.NewTimer(0)
		defer timer.Stop()
		var lastLibrary, lastPositions, retryAt time.Time
		retry := time.Duration(0)
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			up, _ := networkState()
			if !a.internetAvailable(up) || !a.audibleProviderEnabled() || !a.audibleHelperAvailable() || !a.audibleAuthPresent() {
				a.audibleReady.Store(false)
				timer.Reset(2 * time.Second)
				continue
			}
			timer.Reset(audibleSyncCheckEvery)
			libraryDue, positionsDue := audibleSyncDue(time.Now(), lastLibrary, lastPositions, retryAt, a.audibleReady.Load(), a.StandbyActive())
			if !libraryDue && !positionsDue {
				continue
			}
			var imported int
			var err error
			if libraryDue {
				// Paged library plus one positions request per 25 books.
				syncCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
				imported, err = a.syncAudibleProgress(syncCtx)
				cancel()
			} else {
				syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
				imported, err = a.syncAudiblePositions(syncCtx)
				cancel()
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				retry = min(max(2*retry, audibleSyncRetryMin), audibleSyncRetryMax)
				retryAt = time.Now().Add(retry)
				log.Printf("audible: sync failed (retry in %s): %s", retry, debuglog.Line(err.Error()))
				timer.Reset(min(retry, audibleSyncCheckEvery))
				continue
			}
			retry, retryAt = 0, time.Time{}
			if libraryDue {
				lastLibrary = time.Now()
			}
			lastPositions = time.Now()
			if imported > 0 {
				log.Printf("audible: synchronized %d cross-client progress records", imported)
			}
		}
	}()
}
