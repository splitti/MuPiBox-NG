package server

// The photo endpoints are reachable only from an authenticated, trusted
// on-device plugin runner. Binary payloads bypass the JSON bridge entirely.
import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"mupibox/internal/pluginapps"
)

// Bound simultaneous untrusted binary uploads before allocating a photo body.
var photoUploadSlots = make(chan struct{}, 2)

func pluginPhotoGranted(manager *pluginapps.Manager, id string) bool {
	app, err := manager.Lookup(id)
	if err != nil || !app.Enabled {
		return false
	}
	effective, grantErr := manager.EffectivePermissions(id)
	if grantErr != nil {
		return false
	}
	for _, p := range effective {
		if p == "photo-save" {
			return true
		}
	}
	return false
}

func (a *API) handlePluginPhotos(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string) {
	bucket, ok := pluginapps.PhotoBucket(r.URL.Query().Get("bucket"))
	if !ok {
		problem(w, 400, errors.New("invalid photo bucket"))
		return
	}
	if !pluginPhotoGranted(manager, id) {
		problem(w, 403, errors.New("photo-save permission not granted"))
		return
	}
	if r.Method == http.MethodGet {
		photos, err := manager.PhotosList(id, bucket)
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"photos": photos, "maxBytes": pluginapps.MaxPhotoStorageBytes})
		return
	}
	if r.Method != http.MethodPost {
		problem(w, 405, errors.New("unsupported photo operation"))
		return
	}
	mime := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if mime != "image/jpeg" && mime != "image/png" {
		problem(w, 415, errors.New("JPEG or PNG required"))
		return
	}
	select {
	case photoUploadSlots <- struct{}{}:
		defer func() { <-photoUploadSlots }()
	default:
		problem(w, 429, errors.New("photo upload busy"))
		return
	}
	if r.ContentLength > pluginapps.MaxPhotoBytes {
		problem(w, 413, errors.New("photo exceeds 8 MiB"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, pluginapps.MaxPhotoBytes+1))
	if err != nil {
		problem(w, 400, errors.New("could not read image"))
		return
	}
	if int64(len(body)) > pluginapps.MaxPhotoBytes {
		problem(w, 413, errors.New("photo exceeds 8 MiB"))
		return
	}
	photo, err := manager.PhotosSave(id, body, mime, bucket)
	if err != nil {
		switch {
		case errors.Is(err, pluginapps.ErrPhotoInvalid):
			problem(w, 400, err)
		case errors.Is(err, pluginapps.ErrPhotoQuota):
			problem(w, 507, err)
		default:
			problem(w, 500, err)
		}
		return
	}
	jsonResponse(w, 201, photo)
}

func (a *API) handlePluginPhotoItem(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id, photoID string) {
	bucket, ok := pluginapps.PhotoBucket(r.URL.Query().Get("bucket"))
	if !ok {
		problem(w, 400, errors.New("invalid photo bucket"))
		return
	}
	if !pluginPhotoGranted(manager, id) {
		problem(w, 403, errors.New("photo-save permission not granted"))
		return
	}
	if r.Method == http.MethodDelete {
		err := manager.PhotosDelete(id, photoID, bucket)
		if errors.Is(err, pluginapps.ErrPhotoNotFound) {
			problem(w, 404, err)
			return
		}
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
		return
	}
	photo, raw, err := manager.PhotosGet(id, photoID, bucket)
	if errors.Is(err, pluginapps.ErrPhotoNotFound) {
		problem(w, 404, err)
		return
	}
	if err != nil {
		problem(w, 500, err)
		return
	}
	w.Header().Set("Content-Type", photo.MIMEType)
	w.Header().Set("Content-Length", strconv.FormatInt(photo.Size, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}
