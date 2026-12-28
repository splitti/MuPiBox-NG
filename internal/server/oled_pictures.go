package server

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/oled"
)

// Own pictures for the small display, and the small picture of a card.

var oledSlots = []string{"boot", "idle", "update", "rest"}

const maxOLEDUpload = 2 << 20

func (a *API) oledPicturePath(slot string) string {
	if strings.TrimSpace(a.SplashStateDir) == "" {
		return ""
	}
	for _, known := range oledSlots {
		if slot == known {
			return filepath.Join(a.SplashStateDir, "oled-"+known+".png")
		}
	}
	return ""
}

// readOLEDUpload takes a PNG or JPEG and turns it into dots of the given height.
func readOLEDUpload(w http.ResponseWriter, r *http.Request, height int) (*oled.Frame, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxOLEDUpload)
	file, _, err := r.FormFile("image")
	if err != nil {
		return nil, errors.New("image is missing or too large")
	}
	defer file.Close()
	var raw bytes.Buffer
	if _, err := raw.ReadFrom(file); err != nil {
		return nil, errors.New("image is too large")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw.Bytes()))
	if err != nil || (format != "png" && format != "jpeg") {
		return nil, errors.New("image must be JPEG or PNG")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, errors.New("image dimensions are unsupported")
	}
	img, _, err := image.Decode(&raw)
	if err != nil {
		return nil, errors.New("image could not be decoded")
	}
	return oled.FromImage(img, height), nil
}

func writeOLEDPNG(w interface{ Write([]byte) (int, error) }, f *oled.Frame) error {
	img := image.NewGray(image.Rect(0, 0, oled.Width, f.Height))
	for i, on := range f.Pix {
		if on {
			img.Pix[i] = 255
		}
	}
	return png.Encode(w, img)
}

func (a *API) oledPictures() map[string]int64 {
	out := map[string]int64{}
	for _, slot := range oledSlots {
		if info, err := os.Stat(a.oledPicturePath(slot)); err == nil {
			out[slot] = info.ModTime().UnixMilli()
		}
	}
	return out
}

func (a *API) registerOLEDPictureRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/oled/pictures", func(w http.ResponseWriter, _ *http.Request) {
		jsonResponse(w, http.StatusOK, a.oledPictures())
	})
	mux.HandleFunc("GET /api/admin/oled/pictures/{slot}", func(w http.ResponseWriter, r *http.Request) {
		path := a.oledPicturePath(r.PathValue("slot"))
		if _, err := os.Stat(path); err != nil {
			problem(w, http.StatusNotFound, errors.New("no picture"))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, path)
	})
	mux.HandleFunc("POST /api/admin/oled/pictures/{slot}", func(w http.ResponseWriter, r *http.Request) {
		path := a.oledPicturePath(r.PathValue("slot"))
		if path == "" {
			problem(w, http.StatusNotFound, errors.New("unknown screen"))
			return
		}
		frame, err := readOLEDUpload(w, r, 64)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		var out bytes.Buffer
		if err = writeOLEDPNG(&out, frame); err == nil {
			err = os.MkdirAll(a.SplashStateDir, 0750)
		}
		if err == nil {
			err = os.WriteFile(path+".new", out.Bytes(), 0640)
		}
		if err == nil {
			err = os.Rename(path+".new", path)
		}
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, a.oledPictures())
	})
	mux.HandleFunc("DELETE /api/admin/oled/pictures/{slot}", func(w http.ResponseWriter, r *http.Request) {
		path := a.oledPicturePath(r.PathValue("slot"))
		if path == "" {
			problem(w, http.StatusNotFound, errors.New("unknown screen"))
			return
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, a.oledPictures())
	})

	// The picture of a card, shown in place of the large time.
	mux.HandleFunc("GET /api/admin/rfid/cards/{id}/oled-image", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		binding, err := a.Store.GetRFIDBindingByID(r.PathValue("id"))
		var data []byte
		if err == nil {
			data, err = a.Store.RFIDOLEDImage(binding.TagUID)
		}
		frame, bad := oled.FromBytes(50, data)
		if err != nil || bad != nil {
			problem(w, http.StatusNotFound, errors.New("this card has no picture"))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_ = writeOLEDPNG(w, frame)
	})
	mux.HandleFunc("POST /api/admin/rfid/cards/{id}/oled-image", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		frame, err := readOLEDUpload(w, r, 50)
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		err = a.Store.SetRFIDOLEDImage(r.PathValue("id"), frame.Bytes())
		if errors.Is(err, sql.ErrNoRows) {
			problem(w, http.StatusNotFound, err)
			return
		}
		if err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("DELETE /api/admin/rfid/cards/{id}/oled-image", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		if err := a.Store.DeleteRFIDOLEDImage(r.PathValue("id")); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
}

// oledCardTag is the card whose medium plays right now, "" otherwise.
func (a *API) oledCardTag() string {
	state := a.rfidLazyInit()
	state.mu.Lock()
	owned := state.cardPlayback
	state.mu.Unlock()
	switch {
	case owned.uid == "" || owned.lifted:
		return ""
	case owned.spotifyURI != "":
		if !a.spotifyStillFromCard(owned) {
			return ""
		}
	case a.Player == nil || a.localPlaybackSession() != owned.session:
		return ""
	}
	return owned.uid
}
