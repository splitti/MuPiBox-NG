package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/artwork"
	podcastprovider "mupibox/internal/providers/podcast"
)

const defaultPodcastOfflineDir = "/var/lib/mupibox-ng/offline/podcasts"

type podcastOfflineMeta struct {
	Provider     string `json:"provider"`
	MediaID      string `json:"media_id"`
	ContextID    string `json:"context_id"`
	ContextTitle string `json:"context_title,omitempty"`
	Title        string `json:"title"`
	Subtitle     string `json:"subtitle,omitempty"`
	Cover        string `json:"cover,omitempty"`
	SourceURL    string `json:"source_url"`
	FileName     string `json:"file_name"`
	SizeBytes    int64  `json:"size_bytes"`
	DurationMS   int64  `json:"duration_ms,omitempty"`
	PublishedAt  string `json:"published_at,omitempty"`
	Pinned       bool   `json:"pinned"`
	DownloadedAt string `json:"downloaded_at"`
}

// Owner is the sole source of truth for who is allowed to mutate a given
// transfer. Minted once per successful reservePodcastTransfer call and
// threaded through to every later begin/update/finish call for that
// download (see downloadOfflineAudio) -- a caller presenting the wrong
// (or no) owner token can never transition, overwrite, or delete another
// caller's transfer, regardless of which code path it came from (manual
// download, auto-cache, or ARD Sounds, all of which share this same map).
// See PROV-001.
type podcastOfflineTransfer struct {
	Owner      uint64
	State      string
	Downloaded int64
	Total      int64
	Error      string
}

type podcastOfflineStatus struct {
	State       string `json:"state"`
	Progress    int    `json:"progress,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	Error       string `json:"error,omitempty"`
	ChildManage bool   `json:"child_manage"`
	CanDownload bool   `json:"can_download"`
	CanDelete   bool   `json:"can_delete"`
}

type storageStatus struct {
	TotalBytes        uint64  `json:"total_bytes"`
	UsedBytes         uint64  `json:"used_bytes"`
	FreeBytes         uint64  `json:"free_bytes"`
	FreePercent       float64 `json:"free_percent"`
	PodcastCacheBytes int64   `json:"podcast_cache_bytes"`
	NASLocalCopyBytes int64   `json:"nas_local_copy_bytes"`
	Warning           bool    `json:"warning"`
	Critical          bool    `json:"critical"`
}

func podcastOfflineKey(mediaID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(mediaID)))
	return hex.EncodeToString(sum[:16])
}

func (a *API) podcastOfflineDir() string {
	if strings.TrimSpace(a.PodcastOfflineDir) != "" {
		return filepath.Clean(a.PodcastOfflineDir)
	}
	return defaultPodcastOfflineDir
}

func (a *API) podcastOfflineMetaPath(mediaID string) string {
	return filepath.Join(a.podcastOfflineDir(), podcastOfflineKey(mediaID)+".json")
}

func (a *API) readPodcastOfflineMeta(mediaID string) (podcastOfflineMeta, bool) {
	raw, err := os.ReadFile(a.podcastOfflineMetaPath(mediaID))
	if err != nil {
		return podcastOfflineMeta{}, false
	}
	var meta podcastOfflineMeta
	if json.Unmarshal(raw, &meta) != nil || meta.MediaID != strings.TrimSpace(mediaID) || meta.FileName == "" {
		return podcastOfflineMeta{}, false
	}
	path := filepath.Join(a.podcastOfflineDir(), filepath.Base(meta.FileName))
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return podcastOfflineMeta{}, false
	}
	meta.SizeBytes = info.Size()
	return meta, true
}

func (a *API) offlineEntries(provider, contextID string) []podcastOfflineMeta {
	files, _ := filepath.Glob(filepath.Join(a.podcastOfflineDir(), "*.json"))
	out := make([]podcastOfflineMeta, 0, len(files))
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var meta podcastOfflineMeta
		if json.Unmarshal(raw, &meta) != nil || meta.Provider != provider || meta.ContextID != contextID || meta.MediaID == "" || meta.FileName == "" {
			continue
		}
		info, err := os.Stat(filepath.Join(a.podcastOfflineDir(), filepath.Base(meta.FileName)))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		meta.SizeBytes = info.Size()
		out = append(out, meta)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PublishedAt > out[j].PublishedAt })
	return out
}

func (a *API) podcastOfflineEntries(contextID string) []podcastOfflineMeta {
	return a.offlineEntries("podcast", contextID)
}

func (a *API) podcastPolicy(feedURL string) (mode string, childManage bool) {
	mode = "off"
	if a.Store == nil {
		return
	}
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return
	}
	// The files are there once for everybody, so the largest wish counts,
	// also of a child who is not listening now.
	wishes := a.podcastWishes()
	rank := map[string]int{"off": 0, "1": 1, "3": 3, "5": 5, "10": 10, "all": 1000000}
	for _, category := range nav.Categories {
		for _, row := range category.Rows {
			if row.Provider != "podcast" || strings.TrimSpace(row.SourceRef) != strings.TrimSpace(feedURL) {
				continue
			}
			candidate := row.OfflineCacheMode
			if candidate == "" {
				candidate = "off"
			}
			wanted := wishes[row.ID]
			if len(wanted) == 0 {
				wanted = []string{""}
			}
			for _, wish := range wanted {
				if wish == "" {
					wish = candidate
				}
				if rank[wish] > rank[mode] {
					mode = wish
				}
			}
			childManage = childManage || row.ChildOfflineDownloads
		}
	}
	return
}

func (a *API) podcastAutoQueued(feedURL, mediaID string) bool {
	mode, _ := a.podcastPolicy(feedURL)
	if mode == "" || mode == "off" {
		return false
	}
	a.podcastOfflineMu.Lock()
	syncing := a.podcastOfflineSyncing[podcastprovider.FeedID(feedURL)]
	a.podcastOfflineMu.Unlock()
	if !syncing {
		return false
	}
	feed, ok := a.podcastClient().Peek(feedURL)
	if !ok {
		return false
	}
	ordered := orderedPodcastEpisodes(feed)
	for _, ep := range ordered[:podcastCacheCount(mode, len(ordered))] {
		if ep.ID == mediaID {
			return true
		}
	}
	return false
}

func (a *API) offlineStatusFor(mediaID, provider string, canManage bool) podcastOfflineStatus {
	if meta, ok := a.readPodcastOfflineMeta(mediaID); ok && meta.Provider == provider {
		return podcastOfflineStatus{State: "offline", SizeBytes: meta.SizeBytes, ChildManage: canManage, CanDelete: canManage}
	}
	key := podcastOfflineKey(mediaID)
	a.podcastOfflineMu.Lock()
	transfer, active := a.podcastOfflineTransfers[key]
	a.podcastOfflineMu.Unlock()
	if active {
		progress := 0
		if transfer.Total > 0 {
			progress = int(transfer.Downloaded * 100 / transfer.Total)
			if progress > 99 && transfer.State == "downloading" {
				progress = 99
			}
		}
		return podcastOfflineStatus{State: transfer.State, Progress: progress, Error: transfer.Error, ChildManage: canManage}
	}
	return podcastOfflineStatus{State: "online", ChildManage: canManage, CanDownload: canManage}
}

func (a *API) podcastOfflineStatusFor(mediaID string, childManage bool) podcastOfflineStatus {
	return a.offlineStatusFor(mediaID, "podcast", childManage)
}

func directorySize(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (a *API) offlineStorageStatus() (storageStatus, error) {
	root := a.podcastOfflineDir()
	if err := os.MkdirAll(root, 0750); err != nil {
		return storageStatus{}, err
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return storageStatus{}, err
	}
	total := stat.Blocks * uint64(stat.Bsize)
	free := stat.Bavail * uint64(stat.Bsize)
	used := total - free
	percent := 0.0
	if total > 0 {
		percent = float64(free) * 100 / float64(total)
	}
	return storageStatus{
		TotalBytes: total, UsedBytes: used, FreeBytes: free, FreePercent: percent,
		PodcastCacheBytes: directorySize(root), NASLocalCopyBytes: a.nasLocalCopyStorageBytes(),
		Warning: percent <= 10, Critical: percent <= 5,
	}, nil
}

func podcastExtension(rawURL, contentType string) string {
	if parsed, err := url.Parse(rawURL); err == nil {
		ext := strings.ToLower(filepath.Ext(parsed.Path))
		switch ext {
		case ".mp3", ".m4a", ".mp4", ".aac", ".ogg", ".oga", ".opus", ".flac", ".wav":
			return ext
		}
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
		switch mediaType {
		case "audio/mpeg":
			return ".mp3"
		case "audio/mp4", "audio/x-m4a":
			return ".m4a"
		case "audio/aac":
			return ".aac"
		case "audio/ogg", "application/ogg":
			return ".ogg"
		case "audio/opus":
			return ".opus"
		case "audio/flac":
			return ".flac"
		case "audio/wav", "audio/x-wav":
			return ".wav"
		}
	}
	return ".audio"
}

// reservePodcastTransfer is the single, atomic entry point every download
// path -- manual, auto-cache, ARD Sounds -- must call before attempting a
// download for mediaID. It is the only place that ever mints an owner
// token; a caller that does not hold the token this returns must never
// call begin/update/finish for this mediaID (see PROV-001's ownership
// requirement). Returns ok=false, with no token, if a transfer for this
// mediaID is already queued or downloading -- the caller must then skip
// the download entirely and must not touch the existing transfer.
func (a *API) reservePodcastTransfer(mediaID string) (uint64, bool) {
	key := podcastOfflineKey(mediaID)
	a.podcastOfflineMu.Lock()
	defer a.podcastOfflineMu.Unlock()
	if a.podcastOfflineTransfers == nil {
		a.podcastOfflineTransfers = map[string]podcastOfflineTransfer{}
	}
	if current, ok := a.podcastOfflineTransfers[key]; ok && (current.State == "queued" || current.State == "downloading") {
		return 0, false
	}
	a.podcastOfflineTransferSeq++
	token := a.podcastOfflineTransferSeq
	a.podcastOfflineTransfers[key] = podcastOfflineTransfer{Owner: token, State: "queued"}
	return token, true
}

// beginPodcastTransfer transitions mediaID's transfer from "queued" to
// "downloading", but only for the caller that holds the exact token
// reservePodcastTransfer minted for it -- a caller presenting any other
// token (including one for a transfer that has since been reassigned, or
// no reservation at all) can never take over someone else's reservation.
func (a *API) beginPodcastTransfer(mediaID string, token uint64, total int64) bool {
	key := podcastOfflineKey(mediaID)
	a.podcastOfflineMu.Lock()
	defer a.podcastOfflineMu.Unlock()
	current, ok := a.podcastOfflineTransfers[key]
	if !ok || current.Owner != token {
		return false
	}
	current.State = "downloading"
	current.Total = total
	a.podcastOfflineTransfers[key] = current
	return true
}

// updatePodcastTransfer is a no-op for any caller that does not hold the
// transfer's current owner token -- defensive consistency only; in
// correct usage this can only ever be called by the one goroutine that
// already won beginPodcastTransfer.
func (a *API) updatePodcastTransfer(mediaID string, token uint64, downloaded, total int64) {
	key := podcastOfflineKey(mediaID)
	a.podcastOfflineMu.Lock()
	defer a.podcastOfflineMu.Unlock()
	current, ok := a.podcastOfflineTransfers[key]
	if !ok || current.Owner != token {
		return
	}
	current.State = "downloading"
	current.Downloaded = downloaded
	if total > 0 {
		current.Total = total
	}
	a.podcastOfflineTransfers[key] = current
}

// finishPodcastTransfer closes out mediaID's transfer -- but only if the
// caller still holds its current owner token. Any other caller (a
// rejected concurrent attempt, a stale/already-superseded reservation, a
// caller that never reserved at all) is a safe no-op: it can never
// delete, overwrite, or otherwise touch a transfer it does not own. This
// is the central fix for PROV-001.
func (a *API) finishPodcastTransfer(mediaID string, token uint64, err error) {
	key := podcastOfflineKey(mediaID)
	a.podcastOfflineMu.Lock()
	defer a.podcastOfflineMu.Unlock()
	current, ok := a.podcastOfflineTransfers[key]
	if !ok || current.Owner != token {
		return
	}
	if err == nil {
		delete(a.podcastOfflineTransfers, key)
		return
	}
	a.podcastOfflineTransfers[key] = podcastOfflineTransfer{Owner: token, State: "error", Error: err.Error()}
}

type offlineAudioSpec struct {
	Provider     string
	MediaID      string
	ContextID    string
	ContextTitle string
	Title        string
	Subtitle     string
	Cover        string
	SourceURL    string
	SourceMIME   string
	DurationMS   int64
	PublishedAt  string
}

// downloadOfflineAudio performs the actual download. token must be the
// exact owner token the caller received from a successful
// reservePodcastTransfer(spec.MediaID) call immediately beforehand --
// every path that reaches this function (manual podcast download,
// auto-cache, ARD Sounds) must already hold it. The defer below is set
// up as the very first statement specifically because ownership is
// already established by the time this function is ever called (see
// PROV-001): there is no path through this function that can ever call
// finish without having been handed a valid reservation first.
func (a *API) downloadOfflineAudio(ctx context.Context, spec offlineAudioSpec, pinned bool, token uint64) (err error) {
	defer func() { a.finishPodcastTransfer(spec.MediaID, token, err) }()
	if meta, ok := a.readPodcastOfflineMeta(spec.MediaID); ok {
		if meta.Provider != spec.Provider {
			return errors.New("offline media id collision")
		}
		return nil
	}
	storage, err := a.offlineStorageStatus()
	if err != nil {
		return err
	}
	if storage.Critical {
		return errors.New("offline download paused: less than 5% free storage")
	}
	if err = podcastprovider.ValidateAudioURL(spec.SourceURL); err != nil {
		return err
	}
	if !a.beginPodcastTransfer(spec.MediaID, token, 0) {
		// Defensive only -- the caller already holds this token from its
		// own successful reservation, so this cannot normally fail. If
		// ownership was somehow lost anyway, do not proceed as a second
		// writer.
		return nil
	}
	client := a.PodcastDownloadHTTP
	if client == nil {
		client = artwork.NewSafeClient(artwork.DisallowLocalAndPrivate, 2*time.Hour)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.SourceURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "MuPiBox-NG/Offline-Audio")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download offline audio: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("offline audio download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > 0 && uint64(resp.ContentLength) >= storage.FreeBytes {
		return errors.New("offline audio download does not fit into free storage")
	}
	a.updatePodcastTransfer(spec.MediaID, token, 0, resp.ContentLength)
	if err = os.MkdirAll(a.podcastOfflineDir(), 0750); err != nil {
		return err
	}
	key := podcastOfflineKey(spec.MediaID)
	contentType := resp.Header.Get("Content-Type")
	if strings.TrimSpace(contentType) == "" {
		contentType = spec.SourceMIME
	}
	ext := podcastExtension(spec.SourceURL, contentType)
	tmpPath := filepath.Join(a.podcastOfflineDir(), key+".part")
	finalName := key + ext
	finalPath := filepath.Join(a.podcastOfflineDir(), finalName)
	_ = os.Remove(tmpPath)
	file, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()
	buf := make([]byte, 256*1024)
	var written int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err = file.Write(buf[:n]); err != nil {
				return err
			}
			written += int64(n)
			a.updatePodcastTransfer(spec.MediaID, token, written, resp.ContentLength)
			if written%(8<<20) < int64(n) {
				current, statErr := a.offlineStorageStatus()
				if statErr == nil && current.Critical {
					return errors.New("offline audio download stopped: free storage fell below 5%")
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	for _, old := range []string{".mp3", ".m4a", ".mp4", ".aac", ".ogg", ".oga", ".opus", ".flac", ".wav", ".audio"} {
		if old != ext {
			_ = os.Remove(filepath.Join(a.podcastOfflineDir(), key+old))
		}
	}
	if err = os.Rename(tmpPath, finalPath); err != nil {
		return err
	}
	meta := podcastOfflineMeta{
		Provider: spec.Provider, MediaID: spec.MediaID, ContextID: spec.ContextID,
		ContextTitle: spec.ContextTitle, Title: spec.Title, Subtitle: spec.Subtitle,
		Cover: spec.Cover, SourceURL: spec.SourceURL, FileName: finalName,
		SizeBytes: written, DurationMS: spec.DurationMS, PublishedAt: spec.PublishedAt,
		Pinned: pinned, DownloadedAt: time.Now().UTC().Format(time.RFC3339),
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	metaTmp := a.podcastOfflineMetaPath(spec.MediaID) + ".tmp"
	if err = os.WriteFile(metaTmp, raw, 0640); err != nil {
		return err
	}
	return os.Rename(metaTmp, a.podcastOfflineMetaPath(spec.MediaID))
}

// downloadPodcastEpisode requires token, the owner token the caller
// already obtained from reservePodcastTransfer(ep.ID) -- see PROV-001.
func (a *API) downloadPodcastEpisode(ctx context.Context, feed podcastprovider.Feed, ep podcastprovider.Episode, pinned bool, token uint64) error {
	published := ""
	if !ep.Published.IsZero() {
		published = ep.Published.UTC().Format(time.RFC3339)
	}
	if err := a.downloadOfflineAudio(ctx, offlineAudioSpec{
		Provider: "podcast", MediaID: ep.ID, ContextID: feed.URL, ContextTitle: feed.Title,
		Title: ep.Title, Subtitle: podcastEpisodeSubtitle(ep), Cover: ep.ArtworkURL,
		SourceURL: ep.AudioURL, DurationMS: ep.DurationSec * 1000, PublishedAt: published,
	}, pinned, token); err != nil {
		return err
	}

	// Offline audio should not require the user to open the tile after the
	// next reboot just to get its artwork back. Cache both the episode image
	// and the feed tile image best-effort; the remote URL remains in the
	// offline metadata as a fallback if the regeneratable artwork cache is
	// ever cleared or restored without cached images.
	a.schedulePodcastArtwork(podcastEpisodeArtworkKey(ep.ID), ep.ArtworkURL)
	a.schedulePodcastArtwork(podcastFeedArtworkKey(feed.URL), feed.ArtworkURL)
	return nil
}

func (a *API) deletePodcastOffline(mediaID, contextID string, requirePinned bool) error {
	meta, ok := a.readPodcastOfflineMeta(mediaID)
	if !ok {
		return os.ErrNotExist
	}
	if strings.TrimSpace(contextID) != "" && meta.ContextID != strings.TrimSpace(contextID) {
		return errors.New("podcast offline item does not belong to this feed")
	}
	if requirePinned && !meta.Pinned {
		// Children may delete any visible offline episode, including one
		// originally filled by the automatic cache. This branch is retained
		// only for callers that explicitly want to restrict deletion.
		return errors.New("podcast offline item is managed automatically")
	}
	_ = os.Remove(filepath.Join(a.podcastOfflineDir(), filepath.Base(meta.FileName)))
	_ = os.Remove(a.podcastOfflineMetaPath(mediaID))
	return nil
}

func podcastCacheCount(mode string, total int) int {
	switch mode {
	case "1":
		return min(1, total)
	case "3":
		return min(3, total)
	case "5":
		return min(5, total)
	case "10":
		return min(10, total)
	case "all":
		return total
	default:
		return 0
	}
}

func orderedPodcastEpisodes(feed podcastprovider.Feed) []podcastprovider.Episode {
	items := append([]podcastprovider.Episode(nil), feed.Episodes...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Published.IsZero() && items[j].Published.IsZero() {
			return false
		}
		if items[i].Published.IsZero() {
			return false
		}
		if items[j].Published.IsZero() {
			return true
		}
		return items[i].Published.After(items[j].Published)
	})
	return items
}

func (a *API) schedulePodcastAutoCache(feed podcastprovider.Feed, mode string) {
	feed = a.chosenEpisodes(feed)
	count := podcastCacheCount(mode, len(feed.Episodes))
	if count == 0 {
		return
	}
	key := podcastprovider.FeedID(feed.URL)
	a.podcastOfflineMu.Lock()
	if a.podcastOfflineSyncing == nil {
		a.podcastOfflineSyncing = map[string]bool{}
	}
	if a.podcastOfflineSyncing[key] {
		a.podcastOfflineMu.Unlock()
		return
	}
	a.podcastOfflineSyncing[key] = true
	a.podcastOfflineMu.Unlock()
	a.runBackground(func(ctx context.Context) {
		defer func() {
			a.podcastOfflineMu.Lock()
			delete(a.podcastOfflineSyncing, key)
			a.podcastOfflineMu.Unlock()
		}()
		ordered := orderedPodcastEpisodes(feed)
		desired := map[string]bool{}
		for _, ep := range ordered[:count] {
			desired[ep.ID] = true
			if _, ok := a.readPodcastOfflineMeta(ep.ID); ok {
				continue
			}
			// PROV-001: auto-cache must use the exact same atomic
			// reservation every other download path uses, and must never
			// start a download (or touch any existing transfer state)
			// without first winning it. A failed reservation here means
			// someone else -- a manual download, a previous auto-cache
			// pass that has not finished yet -- already owns this
			// episode's transfer: skip it, not an error, and never clean
			// up state we do not own. The next scheduled cache refresh
			// will pick it up once the other transfer has concluded.
			token, owned := a.reservePodcastTransfer(ep.ID)
			if !owned {
				continue
			}
			if err := a.downloadPodcastEpisode(ctx, feed, ep, false, token); err != nil {
				break
			}
		}
		for _, meta := range a.podcastOfflineEntries(feed.URL) {
			if desired[meta.MediaID] || meta.Pinned {
				continue
			}
			if a.Store != nil {
				if used, err := a.Store.PodcastInUse(meta.MediaID); err != nil || used {
					continue
				}
			}
			_ = a.deletePodcastOffline(meta.MediaID, feed.URL, false)
		}
	})
}

// podcastWishes lists per media row how many episodes the children want to
// keep who have this podcast. "" stands for the setting of the row.
func (a *API) podcastWishes() map[string][]string {
	out := map[string][]string{}
	libs, err := a.childLibraries()
	if err != nil {
		log.Printf("podcasts of the children: %v", err)
		return out
	}
	r := a.parentalRuntimeSnapshot()
	own := map[string]bool{}
	for _, lib := range libs.Children {
		for row := range lib.Podcasts {
			own[row] = true
		}
	}
	for id := range r.Profiles {
		if len(own) == 0 {
			break
		}
		view := a.childView(r, id)
		for row := range own {
			if view.row(row) {
				out[row] = append(out[row], libs.Children[id].Podcasts[row])
			}
		}
	}
	return out
}

func (a *API) refreshConfiguredPodcastCaches() {
	if a.Store == nil {
		return
	}
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, category := range nav.Categories {
		for _, row := range category.Rows {
			feedURL := strings.TrimSpace(row.SourceRef)
			if row.Provider != "podcast" || seen[feedURL] {
				continue
			}
			seen[feedURL] = true
			mode, _ := a.podcastPolicy(feedURL)
			if mode == "off" {
				continue
			}
			a.runBackground(func(ctx context.Context) {
				fetchCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				feed, fetchErr := a.podcastClient().FetchFresh(fetchCtx, feedURL)
				if fetchErr == nil {
					a.schedulePodcastAutoCache(feed, mode)
				}
			})
		}
	}
}

func (a *API) registerPodcastOfflineRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/storage", func(w http.ResponseWriter, r *http.Request) {
		status, err := a.offlineStorageStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})
	mux.HandleFunc("GET /api/podcast/offline/file/{key}", func(w http.ResponseWriter, r *http.Request) {
		key := strings.ToLower(strings.TrimSpace(r.PathValue("key")))
		if len(key) != 32 {
			http.NotFound(w, r)
			return
		}
		for _, ch := range key {
			if !strings.ContainsRune("0123456789abcdef", ch) {
				http.NotFound(w, r)
				return
			}
		}
		files, _ := filepath.Glob(filepath.Join(a.podcastOfflineDir(), key+".*"))
		for _, path := range files {
			if strings.HasSuffix(path, ".json") || strings.HasSuffix(path, ".part") || strings.HasSuffix(path, ".tmp") {
				continue
			}
			http.ServeFile(w, r, path)
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /api/podcast/offline/status", func(w http.ResponseWriter, r *http.Request) {
		mediaID := strings.TrimSpace(r.URL.Query().Get("episode_id"))
		feedURL := strings.TrimSpace(r.URL.Query().Get("feed_url"))
		if mediaID == "" || podcastprovider.ValidateFeedURL(feedURL) != nil {
			problem(w, http.StatusBadRequest, errors.New("episode_id and valid feed_url are required"))
			return
		}
		_, childManage := a.podcastPolicy(feedURL)
		status := a.podcastOfflineStatusFor(mediaID, childManage)
		if status.State == "online" && a.podcastAutoQueued(feedURL, mediaID) {
			status.State = "queued"
			status.CanDownload = false
		}
		jsonResponse(w, http.StatusOK, status)
	})
	mux.HandleFunc("POST /api/podcast/offline/download", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			FeedURL   string `json:"feed_url"`
			EpisodeID string `json:"episode_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		_, childManage := a.podcastPolicy(input.FeedURL)
		if !childManage {
			problem(w, http.StatusForbidden, errors.New("manual podcast downloads are disabled for this feed"))
			return
		}
		storage, err := a.offlineStorageStatus()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if storage.Critical {
			problem(w, http.StatusInsufficientStorage, errors.New("less than 5% free storage"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		feed, err := a.podcastClient().FetchFresh(ctx, input.FeedURL)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		var episode *podcastprovider.Episode
		for i := range feed.Episodes {
			if feed.Episodes[i].ID == input.EpisodeID {
				episode = &feed.Episodes[i]
				break
			}
		}
		if episode == nil {
			problem(w, http.StatusNotFound, errors.New("podcast episode not found"))
			return
		}
		ep := *episode
		token, owned := a.reservePodcastTransfer(ep.ID)
		if !owned {
			jsonResponse(w, http.StatusAccepted, map[string]any{"started": false, "episode_id": ep.ID})
			return
		}
		// downloadPodcastEpisode itself owns the full reserve/finish
		// lifecycle for this token (see PROV-001) -- no separate finish
		// call needed or wanted here, on success or failure.
		a.runBackground(func(ctx context.Context) {
			_ = a.downloadPodcastEpisode(ctx, feed, ep, true, token)
		})
		jsonResponse(w, http.StatusAccepted, map[string]any{"started": true, "episode_id": ep.ID})
	})
	deleteOffline := func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			FeedURL   string `json:"feed_url"`
			EpisodeID string `json:"episode_id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		_, childManage := a.podcastPolicy(input.FeedURL)
		if !childManage {
			problem(w, http.StatusForbidden, errors.New("manual podcast downloads are disabled for this feed"))
			return
		}
		if err := a.deletePodcastOffline(input.EpisodeID, input.FeedURL, false); err != nil && !os.IsNotExist(err) {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"deleted": true, "episode_id": input.EpisodeID})
	}
	mux.HandleFunc("DELETE /api/podcast/offline", deleteOffline)
	mux.HandleFunc("POST /api/podcast/offline/delete", deleteOffline)
}
