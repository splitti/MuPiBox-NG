package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

// Covers for album folders without a picture, looked up at iTunes and Deezer.
// Only the folder names leave the box, and only after parents switch it on. A
// cover is taken for a clear match only; parents can discard it.

const (
	coverRunLimit    = 50 // albums per run
	coverImageLimit  = 5 << 20
	coverAnswerLimit = 1 << 20
	coverRetryAfter  = 24 * time.Hour // an album that could not be asked
	coverErrorLimit  = 3              // in a row: the services or the network are away
)

type coverSearchState struct {
	run     sync.Mutex // one run at a time
	mu      sync.Mutex // changes of the results and found pictures; never held over the network
	trigger chan struct{}
	once    sync.Once
	running bool
	stateMu sync.Mutex // guards running

	// replaced by tests
	itunes, deezer string
	openlibrary    string
	imageHost      func(*url.URL) bool
	pause          time.Duration
}

func (a *API) coverSearchRuntime() *coverSearchState {
	s := &a.coverSearch
	s.once.Do(func() {
		s.trigger = make(chan struct{}, 1)
		if s.itunes == "" {
			s.itunes, s.deezer = "https://itunes.apple.com/search", "https://api.deezer.com/search/album"
			s.openlibrary = "https://openlibrary.org/search.json"
		}
		if s.imageHost == nil {
			s.imageHost = func(u *url.URL) bool {
				host := u.Hostname()
				return u.Scheme == "https" && (strings.HasSuffix(host, ".mzstatic.com") || strings.HasSuffix(host, ".dzcdn.net") ||
					host == "covers.openlibrary.org" || host == "archive.org" || strings.HasSuffix(host, ".us.archive.org"))
			}
			s.pause = 4 * time.Second // the services limit the request rate
		}
	})
	return s
}

var coverGenericName = regexp.MustCompile(`^(cd|disc|teil|folge|track)?\d*$`)

// coverName reduces a title to letters and digits, without remarks in brackets.
func coverName(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range strings.ToLower(s) {
		switch {
		case r == '(' || r == '[':
			depth++
		case (r == ')' || r == ']') && depth > 0:
			depth--
		case depth == 0 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
		}
	}
	return b.String()
}

type onlineCover struct{ title, artist, image string }

// clearCover accepts a title match only if one artist has it: the parent
// folder decides between several.
func clearCover(candidates []onlineCover, album, parent string) string {
	var hits, byParent []onlineCover
	for _, c := range candidates {
		if c.image == "" || coverName(c.title) != coverName(album) {
			continue
		}
		hits = append(hits, c)
		if parent != "" && coverName(c.artist) == coverName(parent) {
			byParent = append(byParent, c)
		}
	}
	if len(byParent) > 0 {
		return byParent[0].image
	}
	for _, c := range hits {
		if coverName(c.artist) != coverName(hits[0].artist) {
			return ""
		}
	}
	if len(hits) == 0 {
		return ""
	}
	return hits[0].image
}

func (s *coverSearchState) client() *http.Client {
	return &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !s.imageHost(r.URL) {
			return errors.New("redirect refused")
		}
		return nil
	}}
}

func (s *coverSearchState) get(ctx context.Context, address string, limit int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MuPiBox")
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err == nil && len(data) > limit {
		err = errors.New("answer too large")
	}
	return data, err
}

// find returns the image address of a clear match, "" if both services answered
// without one, and an error if the question stays open.
func (s *coverSearchState) find(ctx context.Context, album, parent string) (string, error) {
	term := strings.TrimSpace(parent + " " + album)
	var itunes struct {
		Results []struct {
			Title  string `json:"collectionName"`
			Artist string `json:"artistName"`
			Image  string `json:"artworkUrl100"`
		} `json:"results"`
	}
	raw, err := s.get(ctx, s.itunes+"?"+url.Values{"media": {"music"}, "entity": {"album"}, "limit": {"15"}, "country": {"DE"}, "term": {term}}.Encode(), coverAnswerLimit)
	if err == nil {
		err = json.Unmarshal(raw, &itunes)
	}
	if err != nil {
		return "", err
	}
	var candidates []onlineCover
	for _, r := range itunes.Results {
		candidates = append(candidates, onlineCover{r.Title, r.Artist, strings.Replace(r.Image, "100x100bb", "600x600bb", 1)})
	}
	if found := clearCover(candidates, album, parent); found != "" {
		return found, nil
	}
	var deezer struct {
		Error *struct{} `json:"error"`
		Data  []struct {
			Title  string `json:"title"`
			Image  string `json:"cover_big"`
			Artist struct {
				Name string `json:"name"`
			} `json:"artist"`
		} `json:"data"`
	}
	raw, err = s.get(ctx, s.deezer+"?"+url.Values{"limit": {"15"}, "q": {term}}.Encode(), coverAnswerLimit)
	if err == nil {
		err = json.Unmarshal(raw, &deezer)
	}
	if err == nil && deezer.Error != nil {
		err = errors.New("deezer refused the question")
	}
	if err != nil {
		return "", err
	}
	candidates = candidates[:0]
	for _, r := range deezer.Data {
		candidates = append(candidates, onlineCover{r.Title, r.Artist.Name, r.Image})
	}
	return clearCover(candidates, album, parent), nil
}

func (s *coverSearchState) image(ctx context.Context, address string) ([]byte, string, error) {
	u, err := url.Parse(address)
	if err != nil || !s.imageHost(u) {
		return nil, "", errors.New("image address refused")
	}
	raw, err := s.get(ctx, address, coverImageLimit)
	if err != nil {
		return nil, "", err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width < 100 || cfg.Height < 100 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, "", errors.New("unusable picture")
	}
	return raw, format, nil
}

// wantsCover: an album of the own music with no picture of any kind.
func (a *API) wantsCover(f library.Folder) bool {
	return f.Kind == "" && !isUSBSource(f.Source) && len(f.Tracks) > 0 && f.Relative != "" && f.Relative != "." &&
		f.CoverPath == "" && f.EmbeddedCoverPath == "" && a.localFolderArtwork(f) == library.DefaultCover &&
		!coverGenericName.MatchString(coverName(f.Name))
}

// writeCoverFile puts cover.jpg next to a local album's files. It never
// replaces a file and never leaves the library.
func writeCoverFile(lib *library.Library, f library.Folder, raw []byte) error {
	root, err := os.OpenRoot(lib.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.Join(filepath.FromSlash(f.Relative), "cover.jpg")
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = out.Write(raw)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		_ = root.Remove(name)
	}
	return err
}

// runCoverSearch asks for up to coverRunLimit albums that were not asked before.
func (a *API) runCoverSearch(ctx context.Context) {
	s := a.coverSearchRuntime()
	s.run.Lock()
	defer s.run.Unlock()
	lib := a.librarySnapshot()
	if a.Store == nil || a.ArtworkCache == nil || lib == nil {
		return
	}
	s.setRunning(true)
	defer s.setRunning(false)
	asked, failures := 0, 0
	settings, err := a.Store.CoverSearch()
	if err != nil || !settings.Enabled {
		return
	}
	results, err := a.Store.CoverResults()
	if err != nil {
		return
	}
	for _, f := range lib.Folders {
		if ctx.Err() != nil || asked >= coverRunLimit {
			return
		}
		// A found entry whose picture is gone again (restore, cleanup) is
		// left to wantsCover like an unknown album.
		if r, done := results[f.ID]; done && r.State != "found" && (r.State != "failed" || time.Since(time.Unix(r.At, 0)) < coverRetryAfter) {
			continue
		}
		if !a.wantsCover(f) {
			continue
		}
		// Switched off while waiting: nothing more is sent.
		if settings, err = a.Store.CoverSearch(); err != nil || !settings.Enabled {
			return
		}
		if asked > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.pause):
			}
		}
		// Rejected by a parent since the run began: not asked again.
		if current, err := a.Store.CoverResults(); err != nil || current[f.ID].State == "rejected" {
			continue
		}
		asked++
		parent := path.Base(path.Dir(filepath.ToSlash(f.Relative)))
		if parent == "." || parent == "/" {
			parent = ""
		}
		address, err := s.find(ctx, f.Name, parent)
		var raw []byte
		var format string
		if err == nil && address != "" {
			raw, format, err = s.image(ctx, address)
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if a.noteCoverFailure(f.ID) != nil {
				return
			}
			if failures++; failures >= coverErrorLimit {
				return
			}
			continue
		}
		failures = 0
		if a.keepCoverResult(lib, f, raw, format, settings.SaveFile) != nil {
			return
		}
	}
}

func (a *API) noteCoverFailure(folderID string) error {
	s := a.coverSearchRuntime()
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.ChosenCover(folderID) != "" {
		return nil
	}
	results, err := a.Store.CoverResults()
	if err != nil {
		return err
	}
	results[folderID] = store.CoverResult{State: "failed", At: time.Now().Unix()}
	return a.Store.SaveCoverResults(results)
}

// keepCoverResult stores the answer for one album; without a picture, that none
// was found. A picture chosen meanwhile stays.
func (a *API) keepCoverResult(lib *library.Library, f library.Folder, raw []byte, format string, saveFile bool) error {
	s := a.coverSearchRuntime()
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.userMediaArtworkURL("local-folder", f.ID) != "" {
		return nil
	}
	results, err := a.Store.CoverResults()
	if err != nil {
		return err
	}
	result := store.CoverResult{State: "none", At: time.Now().Unix()}
	if raw != nil {
		if _, err := a.ArtworkCache.Put(userMediaArtworkKey("local-folder", f.ID), raw, "image/"+format); err != nil {
			return err
		}
		result.State = "found"
		// A NAS medium and a copy kept in step with one stay unchanged.
		protected, _, copied, err := a.localMediaCopyProtection(filepath.ToSlash(f.Relative))
		if saveFile && f.Source == "" && format == "jpeg" && err == nil && !protected && !copied && writeCoverFile(lib, f, raw) == nil {
			result.File = fileChecksum(raw)
		}
	}
	results[f.ID] = result
	return a.Store.SaveCoverResults(results)
}

func (s *coverSearchState) setRunning(v bool) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	s.running = v
}

func (s *coverSearchState) isRunning() bool {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.running
}

func (a *API) triggerCoverSearch() {
	select {
	case a.coverSearchRuntime().trigger <- struct{}{}:
	default:
	}
}

// StartCoverSearch looks for new albums after the start and every six hours.
func (a *API) StartCoverSearch(ctx context.Context) {
	s := a.coverSearchRuntime()
	go func() {
		wait := 3 * time.Minute
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.trigger:
			case <-time.After(wait):
			}
			wait = 6 * time.Hour
			a.runCoverSearch(ctx)
		}
	}()
}

// forgetCoverResult: parents chose a picture themselves or discarded the found
// one, so it is no longer the search's to remove.
func (a *API) forgetCoverResult(folderID string) {
	if a.Store == nil {
		return
	}
	s := a.coverSearchRuntime()
	s.mu.Lock()
	defer s.mu.Unlock()
	results, err := a.Store.CoverResults()
	if err != nil {
		return
	}
	if r, ok := results[folderID]; ok && r.State == "found" {
		delete(results, folderID)
		_ = a.Store.SaveCoverResults(results)
	}
}

// discardCover removes a found cover and remembers not to ask again.
func (a *API) discardCover(folderID string) error {
	s := a.coverSearchRuntime()
	s.mu.Lock()
	defer s.mu.Unlock()
	results, err := a.Store.CoverResults()
	if err != nil {
		return err
	}
	r, ok := results[folderID]
	if !ok || r.State != "found" {
		return errors.New("no found cover for this album")
	}
	if err := a.ArtworkCache.Delete(userMediaArtworkKey("local-folder", folderID)); err != nil {
		return err
	}
	// Only the file the search wrote goes; a picture parents put there stays.
	if lib := a.librarySnapshot(); r.File != "" && lib != nil {
		if f, ok := lib.Folder(folderID); ok && f.Source == "" {
			if root, err := os.OpenRoot(lib.Root); err == nil {
				name := filepath.Join(filepath.FromSlash(f.Relative), "cover.jpg")
				if info, err := root.Lstat(name); err == nil && info.Mode().IsRegular() && info.Size() <= coverImageLimit {
					if data, err := root.ReadFile(name); err == nil && fileChecksum(data) == r.File {
						_ = root.Remove(name)
					}
				}
				root.Close()
			}
		}
	}
	results[folderID] = store.CoverResult{State: "rejected", At: time.Now().Unix()}
	return a.Store.SaveCoverResults(results)
}

func fileChecksum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type foundCover struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Cover string `json:"cover"`
}

func (a *API) registerCoverSearchRoutes(mux *http.ServeMux) {
	ready := func(w http.ResponseWriter) bool {
		if a.Store == nil || a.ArtworkCache == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("artwork cache unavailable"))
			return false
		}
		return true
	}
	answer := func(w http.ResponseWriter) {
		settings, err := a.Store.CoverSearch()
		results, err2 := a.Store.CoverResults()
		if err = errors.Join(err, err2); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		lib := a.librarySnapshot()
		found, none, rejected := []foundCover{}, 0, 0
		ids := make([]string, 0, len(results))
		for id := range results {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(x, y string) int { return int(results[y].At - results[x].At) })
		for _, id := range ids {
			switch results[id].State {
			case "none", "failed":
				none++
			case "rejected":
				rejected++
			case "found":
				if lib == nil || len(found) >= 200 {
					continue
				}
				if f, ok := lib.Folder(id); ok {
					found = append(found, foundCover{ID: id, Name: f.Name, Cover: a.userMediaArtworkURL("local-folder", id)})
				}
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"enabled": settings.Enabled, "save_file": settings.SaveFile,
			"running": a.coverSearchRuntime().isRunning(), "found": found, "none": none, "rejected": rejected})
	}
	mux.HandleFunc("GET /api/admin/cover-search", func(w http.ResponseWriter, r *http.Request) {
		if ready(w) {
			answer(w)
		}
	})
	mux.HandleFunc("PUT /api/admin/cover-search", func(w http.ResponseWriter, r *http.Request) {
		var input store.CoverSearch
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if !ready(w) {
			return
		}
		if err := a.Store.SaveCoverSearch(input); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if input.Enabled {
			a.triggerCoverSearch()
		}
		answer(w)
	})
	// Search now; retry asks again for albums without a match or discarded ones.
	mux.HandleFunc("POST /api/admin/cover-search", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Retry string `json:"retry"` // "", "none", "rejected"
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if !ready(w) {
			return
		}
		if settings, err := a.Store.CoverSearch(); err != nil || !settings.Enabled {
			problem(w, http.StatusConflict, errors.New("cover search is switched off"))
			return
		}
		if input.Retry == "none" || input.Retry == "rejected" {
			s := a.coverSearchRuntime()
			s.mu.Lock()
			results, err := a.Store.CoverResults()
			if err == nil {
				for id, result := range results {
					if result.State == input.Retry || input.Retry == "none" && result.State == "failed" {
						delete(results, id)
					}
				}
				err = a.Store.SaveCoverResults(results)
			}
			s.mu.Unlock()
			if err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
		}
		a.triggerCoverSearch()
		answer(w)
	})
	mux.HandleFunc("DELETE /api/admin/cover-search/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !ready(w) {
			return
		}
		if err := a.discardCover(r.PathValue("id")); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		answer(w)
	})
}
