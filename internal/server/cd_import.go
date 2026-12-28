package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Native, admin-only import. No shell, no custom commands, no
// raw sector access from a plugin, no copy-protection circumvention.
const cdImportBinary = "/usr/bin/cdparanoia"
const cdImportMaxBytes int64 = 900 << 20
const cdImportReserveBytes uint64 = 512 << 20
const cdImportConfirmation = "UNPROTECTED_PRIVATE_COPY"

type cdImportStatus struct {
	State   string `json:"state"`
	Track   int    `json:"track"`
	Total   int    `json:"total"`
	Message string `json:"message,omitempty"`
	Folder  string `json:"folder,omitempty"`
}
type cdImportState struct {
	mu     sync.Mutex
	status cdImportStatus
	cancel context.CancelFunc
}

func (s *cdImportState) snapshot() cdImportStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.status
	if out.State == "" {
		out.State = "idle"
	}
	return out
}
func (s *cdImportState) running() bool { return s.snapshot().State == "running" }
func cdImportSize(d opticalDiscInfo) (int64, error) {
	if !d.AudioOnly || !opticalMBID.MatchString(d.DiscID) || d.First != 1 || d.Last < 1 || d.Last > 99 || d.Tracks != d.Last || len(d.TrackList) != d.Tracks {
		return 0, errors.New("only standard audio-only CDs are supported")
	}
	var total int64
	for i, t := range d.TrackList {
		if t.Number != i+1 || math.IsNaN(t.Duration) || math.IsInf(t.Duration, 0) || t.Duration <= 0 || t.Duration > 90*60 {
			return 0, errors.New("invalid audio CD track")
		}
		total += int64(math.Round(t.Duration*44100))*4 + 16384
		if total > cdImportMaxBytes {
			return 0, errors.New("CD exceeds import size limit")
		}
	}
	return total, nil
}

type cdImportBoundedWriter struct {
	w         io.Writer
	remaining int64
	written   int64
}

func (b *cdImportBoundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > b.remaining {
		return 0, errors.New("CD track exceeds expected size")
	}
	n, err := b.w.Write(p)
	b.remaining -= int64(n)
	b.written += int64(n)
	return n, err
}
func cdImportToolAvailable() bool {
	info, err := os.Stat(cdImportBinary)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

var readCDImportTrack = func(ctx context.Context, device string, track int, w io.Writer) error {
	if !opticalIDPattern.MatchString(device) || track < 1 || track > 99 {
		return errors.New("invalid drive or track")
	}
	cmd := exec.CommandContext(ctx, cdImportBinary, "-q", "-X", "-d", "/dev/"+device, "-w", "--", strconv.Itoa(track), "-")
	cmd.Stdout = w
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	return cmd.Run()
}

func cdImportCheckDisc(expected opticalDiscInfo) error {
	if !knownOpticalDrive(expected.Device) {
		return errors.New("drive disconnected")
	}
	current, err := readOpticalDisc(expected.Device)
	if err != nil || !current.AudioOnly || current.DiscID != expected.DiscID {
		return errors.New("disc changed or not an audio-only CD")
	}
	return nil
}
func (a *API) importCD(ctx context.Context, d opticalDiscInfo, tags cdImportTags, format string) (string, error) {
	if err := validateCDImportTags(tags, d.Tracks); err != nil {
		return "", err
	}
	size, err := cdImportSize(d)
	if err != nil {
		return "", err
	}
	if a.MusicDir == "" {
		return "", errors.New("media directory unavailable")
	}
	_, free, err := nasLocalFilesystemSpace(a.MusicDir)
	if err != nil || free < uint64(size)+cdImportReserveBytes {
		return "", errors.New("not enough free storage")
	}
	root, err := os.OpenRoot(a.MusicDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err = root.Mkdir("CD-Import", 0750); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := root.Lstat("CD-Import")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("unsafe import directory")
	}
	dest, err := root.OpenRoot("CD-Import")
	if err != nil {
		return "", err
	}
	defer dest.Close()
	var rnd [12]byte
	if _, err = rand.Read(rnd[:]); err != nil {
		return "", err
	}
	suffix := hex.EncodeToString(rnd[:])
	stage := ".partial-" + suffix
	if err = dest.Mkdir(stage, 0700); err != nil {
		return "", err
	}
	committed := false
	defer func() {
		if !committed {
			_ = dest.RemoveAll(stage)
		}
	}()
	staging, err := dest.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	defer staging.Close()
	for index, t := range d.TrackList {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if err = cdImportCheckDisc(d); err != nil {
			return "", err
		}
		a.cdImport.mu.Lock()
		a.cdImport.status.Track = t.Number
		a.cdImport.mu.Unlock()
		name := fmt.Sprintf("%02d", t.Number)
		if label := cdImportSafeName(tags.Tracks[index].Title); label != "" {
			name += " - " + label
		}
		base := name
		name += ".wav"
		f, e := staging.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0640)
		if e != nil {
			return "", e
		}
		expected := int64(math.Round(t.Duration*44100)) * 4
		output := &cdImportBoundedWriter{w: f, remaining: expected + 4096}
		trackCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		e = readCDImportTrack(trackCtx, d.Device, t.Number, output)
		cancel()
		var header [12]byte
		_, headerErr := f.ReadAt(header[:], 0)
		if e == nil && headerErr == nil {
			e = tagCDWAV(f, expected, tags, index)
		}
		closeErr := f.Close()
		if e != nil || headerErr != nil || closeErr != nil || string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" || output.written < expected || output.written > expected+4096 {
			return "", errors.New("audio reading failed or was incomplete; import discarded")
		}
		if format != "" && format != "wav" {
			if e = convertCDTrack(ctx, filepath.Join(a.MusicDir, "CD-Import", stage, base), format, tags, index); e != nil {
				return "", errors.New("conversion failed; import discarded")
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = cdImportCheckDisc(d); err != nil {
		return "", err
	}
	label := cdImportSafeName(strings.TrimSpace(tags.AlbumArtist + " - " + tags.Album))
	if tags.Album == "" || label == "" {
		label = "CD-" + d.DiscID
	}
	final := label + "-" + suffix
	if err = staging.Close(); err != nil {
		return "", err
	}
	if err = dest.Rename(stage, final); err != nil {
		return "", err
	}
	committed = true
	return filepath.Join("CD-Import", final), nil
}
func (a *API) registerCDImportRoutes(mux *http.ServeMux) {
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if !a.requireAdminProtected(w, r) {
			return false
		}
		if !a.adminAuthenticated(r) {
			problem(w, 403, errors.New("Admin authentication required"))
			return false
		}
		if r.Method != "GET" && !sameOriginBrowserTerminal(r) {
			problem(w, 403, errors.New("same-origin Admin request required"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/cd-import", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		state := a.cdImport.snapshot()
		drives := []opticalDrive{}
		if state.State != "running" {
			drives = scanOpticalDrives()
		}
		jsonResponse(w, 200, map[string]any{"available": cdImportToolAvailable(), "status": state, "drives": drives, "formats": a.cdFormats.formats(r.Context())})
	})
	mux.HandleFunc("GET /api/admin/cd-import/disc", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		a.opticalOperationMu.Lock()
		defer a.opticalOperationMu.Unlock()
		id := r.URL.Query().Get("device")
		if a.cdImport.running() || !knownOpticalDrive(id) {
			problem(w, 409, errors.New("drive unavailable"))
			return
		}
		d, err := readOpticalDisc(id)
		if err != nil {
			problem(w, 409, errors.New("no readable audio CD"))
			return
		}
		jsonResponse(w, 200, d)
	})
	mux.HandleFunc("POST /api/admin/cd-import/metadata", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		var input struct {
			Device string `json:"device"`
			DiscID string `json:"discId"`
		}
		if decode(w, r, &input) != nil || !opticalMBID.MatchString(input.DiscID) {
			problem(w, 400, errors.New("invalid CD identity"))
			return
		}
		a.opticalOperationMu.Lock()
		if a.cdImport.running() || !knownOpticalDrive(input.Device) {
			a.opticalOperationMu.Unlock()
			problem(w, 409, errors.New("drive unavailable"))
			return
		}
		d, err := readOpticalDisc(input.Device)
		a.opticalOperationMu.Unlock()
		if err != nil || d.DiscID != input.DiscID || !d.AudioOnly {
			problem(w, 409, errors.New("disc changed or unreadable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		album, err := lookupOpticalAlbum(ctx, d)
		if err != nil {
			problem(w, 404, errors.New("no online metadata for this CD"))
			return
		}
		a.opticalOperationMu.Lock()
		defer a.opticalOperationMu.Unlock()
		if a.cdImport.running() || cdImportCheckDisc(d) != nil {
			problem(w, 409, errors.New("disc changed or unreadable"))
			return
		}
		album.CoverData = "" // no artwork transfer in the tag editor
		jsonResponse(w, 200, album)
	})
	mux.HandleFunc("POST /api/admin/cd-import/start", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		var input struct {
			Device  string        `json:"device"`
			DiscID  string        `json:"discId"`
			Confirm string        `json:"confirm"`
			Tags    *cdImportTags `json:"tags,omitempty"`
			Format  string        `json:"format,omitempty"`
		}
		if decode(w, r, &input) != nil || input.Confirm != cdImportConfirmation || !opticalMBID.MatchString(input.DiscID) {
			problem(w, 400, errors.New("explicit confirmation of permitted unprotected private copy required"))
			return
		}
		if !a.cdFormats.valid(r.Context(), input.Format) {
			problem(w, 400, errors.New("this audio format is not available"))
			return
		}
		a.mediaImportMu.Lock()
		defer a.mediaImportMu.Unlock()
		a.opticalOperationMu.Lock()
		defer a.opticalOperationMu.Unlock()
		if a.absImport.running() || a.cdImport.running() || !cdImportToolAvailable() || !knownOpticalDrive(input.Device) || a.opticalSourceOnDevice(input.Device) {
			problem(w, 409, errors.New("CD import unavailable or drive busy"))
			return
		}
		d, err := readOpticalDisc(input.Device)
		if err != nil || d.DiscID != input.DiscID {
			problem(w, 409, errors.New("disc changed or unreadable"))
			return
		}
		if _, err = cdImportSize(d); err != nil {
			problem(w, 409, err)
			return
		}
		tags := defaultCDImportTags(d.Tracks)
		if input.Tags != nil {
			tags = *input.Tags
		}
		if err := validateCDImportTags(tags, d.Tracks); err != nil {
			problem(w, 400, err)
			return
		}
		for i := range tags.Tracks {
			if strings.TrimSpace(tags.Tracks[i].Title) == "" {
				tags.Tracks[i].Title = fmt.Sprintf("Track %02d", i+1)
			}
		}
		ctx, cancel := context.WithTimeout(a.backgroundContext(), 90*time.Minute)
		a.cdImport.mu.Lock()
		a.cdImport.status = cdImportStatus{State: "running", Total: d.Tracks}
		a.cdImport.cancel = cancel
		a.cdImport.mu.Unlock()
		a.runBackground(func(_ context.Context) {
			defer cancel()
			folder, err := a.importCD(ctx, d, tags, input.Format)
			result := cdImportStatus{State: "done", Folder: folder, Track: d.Tracks, Total: d.Tracks}
			if err != nil {
				result.State = "failed"
				result.Message = err.Error()
				if ctx.Err() != nil {
					result.State = "cancelled"
					result.Message = "import cancelled"
				}
			} else if ctx.Err() == nil {
				if err = a.rescanLibrary(); err != nil {
					result.Message = "import saved; refresh media library manually"
				}
			}
			a.cdImport.mu.Lock()
			a.cdImport.status = result
			a.cdImport.cancel = nil
			a.cdImport.mu.Unlock()
		})
		jsonResponse(w, 202, a.cdImport.snapshot())
	})
	mux.HandleFunc("POST /api/admin/cd-import/cancel", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		a.cdImport.mu.Lock()
		if a.cdImport.cancel != nil {
			a.cdImport.cancel()
		}
		a.cdImport.mu.Unlock()
		jsonResponse(w, 200, map[string]bool{"ok": true})
	})
}
