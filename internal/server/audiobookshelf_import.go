package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"mupibox/internal/providers/audiobookshelf"
)

type absAdminRequest struct {
	ServerURL        string   `json:"server_url"`
	Token            string   `json:"token"`
	AllowPrivateHTTP bool     `json:"allow_private_http"`
	LibraryID        string   `json:"library_id"`
	BookID           string   `json:"book_id"`
	BookIDs          []string `json:"book_ids"`
	Confirm          bool     `json:"confirm"`
}

const absMaxBatchBooks = 8
const absMaxBatchBytes int64 = 4 << 30

var errABSAlreadyImported = errors.New("audiobook already imported")

type absImportStatus struct {
	cdImportStatus
	Books     int    `json:"books"`
	Book      int    `json:"book"`
	Imported  int    `json:"imported"`
	Skipped   int    `json:"skipped"`
	ErrorCode string `json:"error_code,omitempty"`
}
type absImportState struct {
	mu     sync.Mutex
	status absImportStatus
	cancel context.CancelFunc
}

func (s *absImportState) snapshot() absImportStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.status
	if out.State == "" {
		out.State = "idle"
	}
	return out
}
func (s *absImportState) running() bool { return s.snapshot().State == "running" }
func absRequestedBooks(in absAdminRequest) ([]string, error) {
	ids := in.BookIDs
	if in.BookID != "" {
		if len(ids) != 0 {
			return nil, errors.New("choose book_id or book_ids")
		}
		ids = []string{in.BookID}
	}
	if len(ids) == 0 || len(ids) > absMaxBatchBooks {
		return nil, errors.New("select one to eight audiobooks")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !audiobookshelf.ValidID(id) || seen[id] {
			return nil, errors.New("invalid or duplicate book id")
		}
		seen[id] = true
	}
	return ids, nil
}

// Only the native provider can supply a real importer. The interface also
// permits filesystem/cancellation tests without bypassing the network policy.
type absImporter interface {
	Plan(context.Context, string, string) (audiobookshelf.Plan, error)
	ImportKey(audiobookshelf.Plan) (string, error)
	Download(context.Context, string, audiobookshelf.Track, io.Writer) error
	DownloadCover(context.Context, string, io.Writer) error
}

func absFolderTitle(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() > 90 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		out = "Audiobook"
	}
	return out
}

// Recognize previous imports even when the provider changes the title.
func absAlreadyImported(ctx context.Context, dst *os.Root, key string) (bool, error) {
	dir, err := dst.Open(".")
	if err != nil {
		return false, err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		names, err := dir.Readdirnames(128)
		for _, name := range names {
			if strings.HasSuffix(name, "-abs-"+key) && !strings.HasPrefix(name, ".") {
				info, statErr := dst.Lstat(name)
				if statErr != nil {
					return false, statErr
				}
				if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
					return true, nil
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

func (a *API) importAudiobook(ctx context.Context, c absImporter, p audiobookshelf.Plan) (string, error) {
	if a.MusicDir == "" || p.Size <= 0 || p.Size > audiobookshelf.MaxBookBytes {
		return "", errors.New("invalid import size or directory")
	}
	root, err := os.OpenRoot(a.MusicDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err = root.Mkdir("Audiobookshelf", 0750); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := root.Lstat("Audiobookshelf")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("unsafe Audiobookshelf directory")
	}
	dst, err := root.OpenRoot("Audiobookshelf")
	if err != nil {
		return "", err
	}
	defer dst.Close()
	key, err := c.ImportKey(p)
	if err != nil {
		return "", err
	}
	already, err := absAlreadyImported(ctx, dst, key)
	if err != nil {
		return "", err
	}
	if already {
		return "", errABSAlreadyImported
	}
	if err := ensureNASLocalCapacity(a.MusicDir, p.Size); err != nil {
		return "", err
	}
	var rnd [12]byte
	if _, err = rand.Read(rnd[:]); err != nil {
		return "", err
	}
	suffix := hex.EncodeToString(rnd[:])
	stage := ".partial-" + suffix
	if err = dst.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = dst.RemoveAll(stage)
		}
	}()
	staging, err := dst.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	defer staging.Close()
	for i, track := range p.Tracks {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if err = ensureNASLocalCapacity(a.MusicDir, track.Size); err != nil {
			return "", err
		}
		a.absImport.mu.Lock()
		a.absImport.status.Track = i + 1
		a.absImport.mu.Unlock()
		file, err := staging.OpenFile(fmt.Sprintf("%03d%s", i+1, track.Ext), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
		if err != nil {
			return "", err
		}
		tctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
		err = c.Download(tctx, p.ID, track, file)
		cancel()
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	// A missing/invalid cover must not discard a valid audiobook. The
	// optional download shares the same authenticated and pinned transport.
	if ensureNASLocalCapacity(a.MusicDir, audiobookshelf.MaxCoverBytes) == nil {
		if cover, openErr := staging.OpenFile("cover.jpg", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640); openErr == nil {
			coverCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			coverErr := c.DownloadCover(coverCtx, p.ID, cover)
			cancel()
			if coverErr == nil {
				coverErr = cover.Sync()
			}
			closeErr := cover.Close()
			if coverErr != nil || closeErr != nil {
				if err := staging.Remove("cover.jpg"); err != nil {
					return "", err
				}
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	final := absFolderTitle(p.Title) + "-abs-" + key
	if err = staging.Close(); err != nil {
		return "", err
	}
	if _, err = dst.Lstat(final); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("audiobook destination already exists")
	}
	if err = dst.Rename(stage, final); err != nil {
		return "", err
	}
	committed = true
	return filepath.Join("Audiobookshelf", final), nil
}
func (a *API) registerAudiobookshelfImport(mux *http.ServeMux) {
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) {
			return false
		}
		if !a.adminAuthenticated(r) || (r.Method != "GET" && !sameOriginBrowserTerminal(r)) {
			problem(w, 403, errors.New("authenticated same-origin Admin required"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/audiobookshelf/import", func(w http.ResponseWriter, r *http.Request) {
		if authorized(w, r) {
			jsonResponse(w, 200, a.absImport.snapshot())
		}
	})
	mux.HandleFunc("POST /api/admin/audiobookshelf/import", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		var in absAdminRequest
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if decode(w, r, &in) != nil || !in.Confirm || len(in.ServerURL) > 1024 || !audiobookshelf.ValidID(in.LibraryID) {
			problem(w, 400, errors.New("confirm selected book import"))
			return
		}
		ids, err := absRequestedBooks(in)
		if err != nil {
			problem(w, 400, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		c, err := audiobookshelf.New(ctx, in.ServerURL, in.Token, in.AllowPrivateHTTP)
		if err != nil {
			problem(w, 400, err)
			return
		}
		libs, err := c.Libraries(ctx)
		if err != nil {
			c.Close()
			problem(w, 502, err)
			return
		}
		permitted := false
		for _, l := range libs {
			if l.ID == in.LibraryID {
				permitted = true
				break
			}
		}
		if !permitted {
			c.Close()
			problem(w, 403, errors.New("library not authorized"))
			return
		}
		a.mediaImportMu.Lock()
		defer a.mediaImportMu.Unlock()
		if a.absImport.running() || a.cdImport.running() {
			c.Close()
			problem(w, 409, errors.New("another media import is running"))
			return
		}
		jobCtx, jobCancel := context.WithTimeout(a.backgroundContext(), 90*time.Minute)
		a.absImport.mu.Lock()
		a.absImport.status = absImportStatus{cdImportStatus: cdImportStatus{State: "running"}, Books: len(ids)}
		a.absImport.cancel = jobCancel
		a.absImport.mu.Unlock()
		a.runBackground(func(_ context.Context) {
			defer c.Close()
			defer jobCancel()
			result := a.runABSImport(jobCtx, c, in.LibraryID, ids)
			a.absImport.mu.Lock()
			a.absImport.status = result
			a.absImport.cancel = nil
			a.absImport.mu.Unlock()
		})
		jsonResponse(w, 202, a.absImport.snapshot())
	})
	mux.HandleFunc("POST /api/admin/audiobookshelf/import/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		a.absImport.mu.Lock()
		if a.absImport.cancel != nil {
			a.absImport.cancel()
		}
		a.absImport.mu.Unlock()
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
}

func (a *API) runABSImport(ctx context.Context, c absImporter, libraryID string, ids []string) absImportStatus {
	result := absImportStatus{cdImportStatus: cdImportStatus{State: "done"}, Books: len(ids)}
	var totalBytes int64
	for i, id := range ids {
		result.Book = i + 1
		if ctx.Err() != nil {
			result.State = "cancelled"
			break
		}
		planCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		plan, err := c.Plan(planCtx, libraryID, id)
		cancel()
		if err != nil {
			result.State = "failed"
			result.ErrorCode = "provider"
			break
		}
		if totalBytes+plan.Size > absMaxBatchBytes {
			result.State = "failed"
			result.ErrorCode = "batch_limit"
			break
		}
		result.Track = 0
		result.Total = len(plan.Tracks)
		a.absImport.mu.Lock()
		a.absImport.status = result
		a.absImport.status.State = "running"
		a.absImport.mu.Unlock()
		folder, err := a.importAudiobook(ctx, c, plan)
		if errors.Is(err, errABSAlreadyImported) {
			result.Skipped++
			continue
		}
		if err != nil {
			result.State = "failed"
			result.ErrorCode = "import"
			break
		}
		totalBytes += plan.Size
		result.Imported++
		result.Folder = folder
		result.Track = len(plan.Tracks)
	}
	if ctx.Err() != nil {
		result.State = "cancelled"
		result.ErrorCode = ""
	}
	// Even if a later item failed or was cancelled, completed books are durable.
	if result.Imported > 0 {
		if err := a.rescanLibrary(); err != nil {
			result.Message = "import saved; refresh media library manually"
		}
	}
	return result
}
