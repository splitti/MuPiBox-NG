package server

// Audiobookshelf streaming for the community app. The core holds address and
// token, streams through a loopback proxy and keeps the position in each book
// per profile. Apps only see book IDs.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/providers/audiobookshelf"
	"mupibox/internal/store"
)

const (
	absProvider   = "audiobookshelf"
	absStreamBase = "http://127.0.0.1:8090/api/audiobookshelf/stream/"
	absDetailFor  = 10 * time.Minute
	// The address of the server is looked up again after this time.
	absClientFor = 5 * time.Minute
)

// Replaced by tests.
var (
	absTick = 5 * time.Second
	// Ticks between two uploads while a book plays.
	absPushEvery = 6
	// Positions are written this often while playing, and at once on pause.
	absSaveEvery = 10 * time.Second
)

type absStreaming struct {
	mu      sync.Mutex
	client  *audiobookshelf.Client
	made    time.Time
	key     string
	details map[string]absDetail
	cancel  context.CancelFunc // of the position watcher
	// streamKey is part of every stream address: the box's web port forwards
	// to the core, so "from this machine" says nothing about the caller.
	streamKey string
	// now has a lock of its own: the player reads it while it is locked
	// itself, so this one is never held during network access.
	nowMu sync.Mutex
	now   *absListening
	// positions are read, changed and written under this lock
	positions sync.Mutex
}

// absListening is the book that was started last.
type absListening struct {
	book     audiobookshelf.BookDetail
	profile  string
	current  float64
	finished bool
}

type absDetail struct {
	book audiobookshelf.BookDetail
	at   time.Time
}

// absClient reuses the connection while server and token stay the same.
func (a *API) absClient(ctx context.Context) (*audiobookshelf.Client, error) {
	if a.Store == nil {
		return nil, errors.New("store unavailable")
	}
	cfg, err := a.Store.LoadAudiobookshelf()
	if err != nil {
		return nil, err
	}
	token, err := a.Store.LoadAudiobookshelfToken()
	if err != nil {
		return nil, err
	}
	if cfg.ServerURL == "" || token == "" {
		return nil, errors.New("Audiobookshelf is not set up")
	}
	key := cfg.ServerURL + "\x00" + token + "\x00" + strconv.FormatBool(cfg.AllowPrivateHTTP)
	a.abs.mu.Lock()
	defer a.abs.mu.Unlock()
	if a.abs.client != nil && a.abs.key == key && time.Since(a.abs.made) < absClientFor {
		return a.abs.client, nil
	}
	client, err := audiobookshelf.New(ctx, cfg.ServerURL, token, cfg.AllowPrivateHTTP)
	if err != nil {
		return nil, err
	}
	a.absResetLocked()
	a.abs.client, a.abs.key, a.abs.made = client, key, time.Now()
	return client, nil
}

func (a *API) absResetLocked() {
	if a.abs.client != nil {
		a.abs.client.Close()
	}
	a.abs.client, a.abs.key, a.abs.details = nil, "", nil
}

// absDropAfter forgets the connection when the server could not be reached:
// its address may have changed.
func (a *API) absDropAfter(err error) {
	if errors.Is(err, audiobookshelf.ErrUnreachable) {
		a.abs.mu.Lock()
		a.absResetLocked()
		a.abs.mu.Unlock()
	}
}

func (a *API) absStreamKey() string {
	a.abs.mu.Lock()
	defer a.abs.mu.Unlock()
	if a.abs.streamKey == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return ""
		}
		a.abs.streamKey = hex.EncodeToString(raw)
	}
	return a.abs.streamKey
}

// absResumeAt tells the player where to start a file again, after stop and
// play for instance. It is called with the player locked.
func (a *API) absResumeAt(trackID string) int64 {
	a.abs.nowMu.Lock()
	defer a.abs.nowMu.Unlock()
	now := a.abs.now
	if now == nil || now.finished {
		return 0
	}
	part, offset := now.book.Locate(now.current)
	if part >= len(now.book.Parts) || trackID != "abs:"+now.book.ID+":"+now.book.Parts[part].Ino {
		return 0
	}
	return int64(offset * 1000)
}

// absBook returns a book of an approved library only.
func (a *API) absBook(ctx context.Context, id string) (audiobookshelf.BookDetail, *audiobookshelf.Client, error) {
	var none audiobookshelf.BookDetail
	client, err := a.absClient(ctx)
	if err != nil {
		return none, nil, err
	}
	cfg, err := a.Store.LoadAudiobookshelf()
	if err != nil {
		return none, nil, err
	}
	a.abs.mu.Lock()
	cached, ok := a.abs.details[id]
	a.abs.mu.Unlock()
	if !ok || time.Since(cached.at) > absDetailFor {
		book, err := client.Detail(ctx, id)
		if err != nil {
			return none, nil, err
		}
		cached = absDetail{book: book, at: time.Now()}
		a.abs.mu.Lock()
		if a.abs.details == nil || len(a.abs.details) >= 64 {
			a.abs.details = map[string]absDetail{}
		}
		a.abs.details[id] = cached
		a.abs.mu.Unlock()
	}
	if !slices.Contains(cfg.Libraries, cached.book.LibraryID) {
		return none, nil, errors.New("this book is not in an approved library")
	}
	return cached.book, client, nil
}

func (a *API) absProfile() string {
	if a.Store == nil {
		return ""
	}
	runtime, err := a.Store.LoadParentalRuntime()
	if err != nil {
		return ""
	}
	return runtime.ActiveProfile
}

func (a *API) absProfileExists(profile string) bool {
	if profile == "" {
		return true
	}
	runtime, err := a.Store.LoadParentalRuntime()
	if err != nil {
		return false
	}
	_, ok := runtime.Profiles[profile]
	return ok
}

// absSyncs says whether this profile exchanges progress with the server.
func (a *API) absSyncs(profile string) bool {
	cfg, err := a.Store.LoadAudiobookshelf()
	return err == nil && cfg.Sync && cfg.SyncProfile == profile
}

func (a *API) absSavePosition(profile, id string, v store.AudiobookPosition) {
	a.abs.positions.Lock()
	defer a.abs.positions.Unlock()
	_ = a.Store.SaveAudiobookPosition(profile, id, v)
}

// absPush uploads one position; what cannot be sent stays marked as pending.
func (a *API) absPush(ctx context.Context, profile, id string, v store.AudiobookPosition) {
	// Without an app the position stays marked and is sent later.
	if !a.absSyncs(profile) || !a.integrationActive(absProvider) {
		return
	}
	client, err := a.absClient(ctx)
	if err != nil {
		return
	}
	// Someone may have listened further elsewhere while the box was offline.
	remote, found, err := client.Progress(ctx, id)
	if err == nil && !(found && remote.LastUpdate > v.At) {
		err = client.SaveProgress(ctx, id, audiobookshelf.Progress{CurrentTime: v.Current, Duration: v.Duration, Finished: v.Finished, LastUpdate: v.At})
	}
	a.absDropAfter(err)
	// Only the flag changes, and only if the box has not moved on meanwhile.
	a.abs.positions.Lock()
	defer a.abs.positions.Unlock()
	if now, loadErr := a.Store.AudiobookPositions(profile); loadErr == nil && now[id].At == v.At {
		// A book that is gone from the server is not tried forever.
		v.Pending = err != nil && !errors.Is(err, audiobookshelf.ErrNotFound)
		_ = a.Store.SaveAudiobookPosition(profile, id, v)
	}
}

// absFlush sends what waited for the server, a few books at a time.
func (a *API) absFlush(ctx context.Context, profile string) {
	if !a.absSyncs(profile) || !a.integrationActive(absProvider) {
		return
	}
	all, err := a.Store.AudiobookPositions(profile)
	if err != nil {
		return
	}
	sent := 0
	for id, v := range all {
		if v.Pending && sent < 5 && ctx.Err() == nil {
			a.absPush(ctx, profile, id, v)
			sent++
		}
	}
}

func (a *API) absPlay(ctx context.Context, id string, restart bool) error {
	if !a.integrationActive(absProvider) {
		return errIntegrationInactive
	}
	book, client, err := a.absBook(ctx, id)
	if err != nil {
		return err
	}
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	key := a.absStreamKey()
	if key == "" {
		return errors.New("no random numbers available")
	}
	profile := a.absProfile()
	positions, err := a.Store.AudiobookPositions(profile)
	if err != nil {
		return err
	}
	stored, known := positions[id]
	// Only listening changes At and Pending; taking the server's position does
	// not make it a new one.
	if a.absSyncs(profile) {
		remote, found, err := client.Progress(ctx, id)
		a.absDropAfter(err)
		if err == nil && found && (!known || remote.LastUpdate > stored.At) {
			stored.Current, stored.Finished, stored.At, stored.Pending = remote.CurrentTime, remote.Finished, remote.LastUpdate, false
			known = true
		}
	}
	if restart || stored.Finished {
		stored.Current, stored.Finished = 0, false
	}
	stored.Title, stored.Library, stored.Duration = book.Title, book.LibraryID, book.Duration()
	part, offset := book.Locate(stored.Current)
	stored.Current = book.Offset(part, offset)
	queue := make([]library.Track, len(book.Parts))
	for i, p := range book.Parts {
		title := book.Title
		if len(book.Parts) > 1 {
			title += " (" + strconv.Itoa(i+1) + "/" + strconv.Itoa(len(book.Parts)) + ")"
		}
		// The position is kept per book here, so the player keeps none.
		queue[i] = library.Track{ID: "abs:" + id + ":" + p.Ino, Title: title, Provider: absProvider,
			ResumePolicy: "none", Path: absStreamBase + key + "/" + id + "/" + p.Ino}
	}
	if err := a.pauseSpotifyIfPlaying(absProvider); err != nil {
		return err
	}
	listening := &absListening{book: book, profile: profile, current: stored.Current}
	a.abs.nowMu.Lock()
	a.abs.now = listening
	a.abs.nowMu.Unlock()
	a.Player.SetResumePosition(a.absResumeAt)
	if known {
		a.absSavePosition(profile, id, stored)
	}
	if err := a.Player.Execute(core.Command{Action: absProvider, Queue: queue, ItemIndex: part,
		StartMS: int64(offset * 1000), Restart: offset < 1, ContextID: "abs:" + id,
		ContextTitle: book.Title, Cover: "/api/audiobookshelf/cover/" + id}); err != nil {
		return err
	}
	a.absWatch(listening, stored)
	return nil
}

// absSample reads the position in the book from the player. position is -1
// while there is none, ours is false once another source took over.
func (a *API) absSample(book audiobookshelf.BookDetail) (position float64, state string, ours bool) {
	status := a.Player.Status()
	if status.Index < 0 || status.Index >= len(status.Queue) {
		return 0, "", false
	}
	track := status.Queue[status.Index]
	if track.Provider != absProvider || !strings.HasPrefix(track.ID, "abs:"+book.ID+":") {
		return 0, "", false
	}
	if status.State == "stopped" || !(status.Position > 0) {
		return -1, status.State, true
	}
	return book.Offset(status.Index, status.Position), status.State, true
}

// absWatch follows one book until another source or profile takes over. A
// stopped player keeps its queue, so the book can be started again.
func (a *API) absWatch(listening *absListening, last store.AudiobookPosition) {
	ctx, cancel := context.WithCancel(context.Background())
	a.abs.mu.Lock()
	if a.abs.cancel != nil {
		a.abs.cancel()
	}
	a.abs.cancel = cancel
	a.abs.mu.Unlock()
	book, profile := listening.book, listening.profile
	a.runBackground(func(background context.Context) {
		defer cancel()
		stop := context.AfterFunc(background, cancel)
		defer stop()
		dirty, written := false, time.Now()
		write := func() {
			// Nothing is written back for a profile deleted meanwhile.
			if dirty && a.absProfileExists(profile) {
				a.absSavePosition(profile, book.ID, last)
				dirty, written = false, time.Now()
			}
		}
		push := func(ctx context.Context) {
			write()
			if last.Pending && a.absProfileExists(profile) {
				ctx, done := context.WithTimeout(ctx, 8*time.Second)
				defer done()
				a.absPush(ctx, profile, book.ID, last)
				// Sent or not, the store knows; the next move marks it again.
				last.Pending = false
			}
		}
		changed := func() {
			// Always newer than before, even if the box's clock is behind.
			last.At, last.Pending, dirty = max(time.Now().UnixMilli(), last.At+1), a.absSyncs(profile), true
			a.abs.nowMu.Lock()
			listening.current, listening.finished = last.Current, last.Finished
			a.abs.nowMu.Unlock()
		}
		tick := time.NewTicker(absTick)
		defer tick.Stop()
		ticks, before := 0, "playing"
		for {
			select {
			case <-ctx.Done():
				write()
				return
			case <-tick.C:
			}
			position, state, ours := a.absSample(book)
			if !ours || a.absProfile() != profile {
				push(background)
				return
			}
			if state == "stopped" {
				// Stopped near the end of the last file: the book is done.
				if before != state {
					if !last.Finished && last.Duration-last.Current <= math.Max(15, 2*absTick.Seconds()) {
						last.Finished, last.Current = true, last.Duration
						changed()
					}
					push(ctx)
					before = state
				}
				continue
			}
			if position >= 0 && math.Abs(position-last.Current) >= 1 {
				last.Current, last.Finished = position, false
				changed()
			}
			paused := before == "playing" && state != "playing"
			ticks++
			switch {
			case paused || (state == "playing" && ticks >= absPushEvery):
				ticks = 0
				push(ctx)
			case time.Since(written) >= absSaveEvery || state != "playing":
				write()
			}
			before = state
		}
	})
}

type absAppBook struct {
	audiobookshelf.Book
	Position float64 `json:"position,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Finished bool    `json:"finished,omitempty"`
}

// absProblem gives apps a stable code they can put into words. The bridge host
// passes only the message on, so the code is the message.
func absProblem(w http.ResponseWriter, err error) {
	code, status := "unavailable", http.StatusBadGateway
	switch {
	case errors.Is(err, audiobookshelf.ErrUnauthorized):
		code = "token"
	case errors.Is(err, errParentalPlaybackLocked):
		code, status = "locked", http.StatusForbidden
	case errors.Is(err, errIntegrationInactive):
		code, status = "inactive", http.StatusForbidden
	case strings.Contains(err.Error(), "not set up"):
		code, status = "setup", http.StatusConflict
	}
	// The messages of the client name no address and no token.
	log.Printf("audiobookshelf: %v", err)
	jsonResponse(w, status, map[string]any{"error": "audiobookshelf:" + code})
}

// audiobookshelfBridge answers the app bridge. The caller has checked the
// permission.
func (a *API) audiobookshelfBridge(w http.ResponseWriter, r *http.Request, method string, params json.RawMessage) {
	fail := func(w http.ResponseWriter, err error) {
		a.absDropAfter(err)
		absProblem(w, err)
	}
	var in struct {
		Library string `json:"library"`
		Page    int    `json:"page"`
		ID      string `json:"id"`
		Restart bool   `json:"restart"`
	}
	if len(params) > 0 && json.Unmarshal(params, &in) != nil {
		problem(w, 400, errors.New("invalid request"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if err := a.parentalPlaybackAllowed(absProvider); err != nil {
		fail(w, errParentalPlaybackLocked)
		return
	}
	switch method {
	case "audiobookshelf.books":
		client, err := a.absClient(ctx)
		if err != nil {
			fail(w, err)
			return
		}
		cfg, err := a.Store.LoadAudiobookshelf()
		if err != nil {
			fail(w, err)
			return
		}
		all, err := client.Libraries(ctx)
		if err != nil {
			fail(w, err)
			return
		}
		libraries := []audiobookshelf.Library{}
		for _, l := range all {
			if slices.Contains(cfg.Libraries, l.ID) {
				libraries = append(libraries, l)
			}
		}
		if len(libraries) == 0 {
			fail(w, errors.New("Audiobookshelf is not set up: no library approved"))
			return
		}
		chosen := libraries[0].ID
		if in.Library != "" {
			if !slices.Contains(cfg.Libraries, in.Library) {
				problem(w, 403, errors.New("library not approved"))
				return
			}
			chosen = in.Library
		}
		page, err := client.Books(ctx, chosen, in.Page)
		if err != nil {
			fail(w, err)
			return
		}
		profile := a.absProfile()
		a.absFlush(ctx, profile)
		positions, _ := a.Store.AudiobookPositions(profile)
		books := []absAppBook{}
		for _, b := range page.Books {
			p := positions[b.ID]
			books = append(books, absAppBook{Book: b, Position: p.Current, Duration: p.Duration, Finished: p.Finished})
		}
		recent := []absAppBook{}
		for id, p := range positions {
			if !p.Finished && p.Current > 0 && slices.Contains(cfg.Libraries, p.Library) {
				recent = append(recent, absAppBook{Book: audiobookshelf.Book{ID: id, Title: p.Title}, Position: p.Current, Duration: p.Duration})
			}
		}
		sort.Slice(recent, func(i, j int) bool { return positions[recent[i].ID].At > positions[recent[j].ID].At })
		if len(recent) > 6 {
			recent = recent[:6]
		}
		jsonResponse(w, 200, map[string]any{"libraries": libraries, "library": chosen, "books": books, "total": page.Total, "recent": recent})
	case "audiobookshelf.cover":
		_, client, err := a.absBook(ctx, in.ID)
		if err != nil {
			fail(w, err)
			return
		}
		var image bytes.Buffer
		if err := client.DownloadCover(ctx, in.ID, &image); err != nil {
			fail(w, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"image": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(image.Bytes())})
	case "audiobookshelf.play":
		if err := a.absPlay(ctx, in.ID, in.Restart); err != nil {
			fail(w, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"started": true})
	default:
		problem(w, 404, errors.New("unknown method"))
	}
}

// proxyAudiobook streams one file to the local player. It is not for the
// network: anyone else would use the box's access to the server.
func (a *API) proxyAudiobook(w http.ResponseWriter, r *http.Request) {
	key := a.absStreamKey()
	if key == "" || subtle.ConstantTimeCompare([]byte(r.PathValue("key")), []byte(key)) != 1 || !requestIsLoopback(r) {
		problem(w, 403, errors.New("local player only"))
		return
	}
	// A stopped book stays in the queue of the player.
	if !a.integrationActive(absProvider) {
		absProblem(w, errIntegrationInactive)
		return
	}
	book, client, err := a.absBook(r.Context(), r.PathValue("book"))
	if err != nil {
		absProblem(w, err)
		return
	}
	ino := r.PathValue("ino")
	if !slices.ContainsFunc(book.Parts, func(p audiobookshelf.Part) bool { return p.Ino == ino }) {
		problem(w, 404, errors.New("no such file in this book"))
		return
	}
	resp, err := client.Stream(r.Context(), book.ID, ino, r.Header.Get("Range"))
	if err != nil {
		absProblem(w, err)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (a *API) registerAudiobookshelf(mux *http.ServeMux) {
	a.registerAudiobookshelfContent(mux)
	mux.HandleFunc("GET /api/audiobookshelf/stream/{key}/{book}/{ino}", a.proxyAudiobook)
	mux.HandleFunc("GET /api/audiobookshelf/cover/{book}", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		if !a.integrationActive(absProvider) {
			problem(w, 404, errors.New("no cover"))
			return
		}
		_, client, err := a.absBook(ctx, r.PathValue("book"))
		var image bytes.Buffer
		if err == nil {
			err = client.DownloadCover(ctx, r.PathValue("book"), &image)
		}
		if err != nil {
			problem(w, 404, errors.New("no cover"))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		_, _ = w.Write(image.Bytes())
	})
	answer := func(w http.ResponseWriter) {
		cfg, err := a.Store.LoadAudiobookshelf()
		if err != nil {
			problem(w, 500, err)
			return
		}
		token, _ := a.Store.LoadAudiobookshelfToken()
		jsonResponse(w, 200, map[string]any{"config": cfg, "token_configured": token != ""})
	}
	mux.HandleFunc("GET /api/admin/audiobookshelf/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) || a.Store == nil {
			return
		}
		answer(w)
	})
	mux.HandleFunc("PUT /api/admin/audiobookshelf/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) || a.Store == nil {
			return
		}
		var in struct {
			store.AudiobookshelfConfig
			Token string `json:"token"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, 400, err)
			return
		}
		cfg := in.AudiobookshelfConfig
		cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
		if len(cfg.ServerURL) > 1024 || len(cfg.Libraries) > 64 || len(in.Token) > 4096 || len(cfg.SyncProfile) > 128 ||
			slices.ContainsFunc(cfg.Libraries, func(id string) bool { return !audiobookshelf.ValidID(id) }) {
			problem(w, 400, errors.New("invalid Audiobookshelf settings"))
			return
		}
		if cfg.Libraries == nil {
			cfg.Libraries = []string{}
		}
		old, err := a.Store.LoadAudiobookshelf()
		if err != nil {
			problem(w, 500, err)
			return
		}
		token := strings.TrimSpace(in.Token)
		moved := old.ServerURL != cfg.ServerURL
		if token == "" && !moved {
			token, _ = a.Store.LoadAudiobookshelfToken()
		}
		// A saved token never travels to a different address.
		if cfg.ServerURL != "" && token != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			client, err := audiobookshelf.New(ctx, cfg.ServerURL, token, cfg.AllowPrivateHTTP)
			if err != nil {
				problem(w, 400, err)
				return
			}
			client.Close()
		}
		if err := a.Store.SaveAudiobookshelfToken(token); err != nil {
			problem(w, 500, err)
			return
		}
		if err := a.Store.SaveAudiobookshelf(cfg); err != nil {
			problem(w, 500, err)
			return
		}
		// Another server: its book is not to go on playing. Saved positions stay,
		// the address may only have been written differently.
		if moved {
			a.absStopPlaying()
		}
		a.abs.mu.Lock()
		a.absResetLocked()
		a.abs.mu.Unlock()
		if moved {
			a.abs.nowMu.Lock()
			a.abs.now = nil
			a.abs.nowMu.Unlock()
		}
		answer(w)
	})
	mux.HandleFunc("GET /api/admin/audiobookshelf/libraries", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		client, err := a.absClient(ctx)
		if err != nil {
			problem(w, 400, err)
			return
		}
		libraries, err := client.Libraries(ctx)
		if err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"libraries": libraries})
	})
}
