package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Screenshots require explicit permission. Automatic title screenshots additionally require a player-only capture.
// The cache holds at most one bounded image, with an unguessable short-lived handle.
const smartScreenshotChunk = 7680

type smartScreenshotCache struct {
	mu    sync.Mutex
	id    string
	data  string
	until time.Time
	next  time.Time
	epoch uint64
}

func (a *API) smartScreenshotBlocked() bool {
	if a.StandbyActive() || a.powerState.stage() == "off" || a.haV1CurrentDisplay() != nil || (a.HAV1 != nil && a.HAV1.pairingPending()) {
		return true
	}
	a.appPairingMu.Lock()
	defer a.appPairingMu.Unlock()
	return a.appPairingChallenge.Code != "" && time.Now().Before(a.appPairingChallenge.ExpiresAt)
}
func (a *API) smartCaptureScreenshot(ctx context.Context) ([]byte, error) {
	return a.smartCaptureScreenshotMode(ctx, false)
}
func (a *API) smartCaptureScreenshotMode(ctx context.Context, playerOnly bool) ([]byte, error) {
	epoch := a.smartCaptureEpoch.Load()
	if a.smartScreenshotBlocked() {
		return nil, errors.New("display off or pairing active")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, e := a.captureTouchscreenScreenshotMode(ctx, playerOnly)
	if e != nil || len(raw) > 8*1024*1024 || a.smartScreenshotBlocked() || epoch != a.smartCaptureEpoch.Load() {
		return nil, errors.New("screenshot unavailable")
	}
	out, e := smartScreenshotJPEG(raw)
	if e != nil || a.smartScreenshotBlocked() || epoch != a.smartCaptureEpoch.Load() {
		return nil, errors.New("screenshot unavailable")
	}
	return out, nil
}
func smartScreenshotJPEG(raw []byte) ([]byte, error) {
	cfg, e := png.DecodeConfig(bytes.NewReader(raw))
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, errors.New("invalid image")
	}
	img, e := png.Decode(bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	for _, maxSide := range []int{960, 640, 480, 320} {
		w, h := cfg.Width, cfg.Height
		if w > maxSide || h > maxSide {
			if w >= h {
				h = max(1, h*maxSide/w)
				w = maxSide
			} else {
				w = max(1, w*maxSide/h)
				h = maxSide
			}
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		b := img.Bounds()
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(x, y, img.At(b.Min.X+x*cfg.Width/w, b.Min.Y+y*cfg.Height/h))
			}
		}
		var buf bytes.Buffer
		if e = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 75}); e == nil && buf.Len() <= 100*1024 {
			return buf.Bytes(), nil
		}
	}
	return nil, errors.New("screenshot too large")
}
func (a *API) smartHomeScreenshot(w http.ResponseWriter, r *http.Request) {
	raw, e := a.smartCaptureScreenshot(r.Context())
	if e != nil {
		haV1Error(w, 503, "unavailable", "Screenshot unavailable (display off, pairing or capture error)")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}
func (a *API) registerAppScreenshotRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/app/screenshot/start", func(w http.ResponseWriter, r *http.Request) {
		if !a.appBearerHasScope(r, "parent") {
			haV1Error(w, 403, "forbidden", "Parent pairing required")
			return
		}
		cache := &a.smartScreenshots
		cache.mu.Lock()
		busy := time.Now().Before(cache.next)
		if !busy {
			cache.next = time.Now().Add(10 * time.Second)
		}
		cache.mu.Unlock()
		if busy {
			haV1Error(w, 429, "busy", "Screenshot cooldown")
			return
		}
		raw, e := a.smartCaptureScreenshot(r.Context())
		if e != nil {
			haV1Error(w, 503, "unavailable", "Screenshot unavailable")
			return
		}
		id, e := haRandom(24)
		if e != nil {
			haV1Error(w, 503, "unavailable", "Screenshot unavailable")
			return
		}
		data := base64.StdEncoding.EncodeToString(raw)
		cache.mu.Lock()
		cache.id = id
		cache.data = data
		cache.until = time.Now().Add(90 * time.Second)
		cache.epoch = a.smartCaptureEpoch.Load()
		cache.mu.Unlock()
		time.AfterFunc(90*time.Second, func() {
			cache.mu.Lock()
			defer cache.mu.Unlock()
			if cache.id == id {
				cache.data = ""
				cache.id = ""
			}
		})
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"id": id, "chunks": (len(data) + smartScreenshotChunk - 1) / smartScreenshotChunk})
	})
	mux.HandleFunc("POST /api/app/screenshot/chunk", func(w http.ResponseWriter, r *http.Request) {
		if !a.appBearerHasScope(r, "parent") {
			haV1Error(w, 403, "forbidden", "Parent pairing required")
			return
		}
		var in struct {
			ID    string `json:"id"`
			Index int    `json:"index"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		cache := &a.smartScreenshots
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if a.smartScreenshotBlocked() || cache.epoch != a.smartCaptureEpoch.Load() || time.Now().After(cache.until) || len(in.ID) != 48 || in.ID != cache.id || in.Index < 0 || in.Index > 20 {
			haV1Error(w, 404, "unavailable", "Screenshot expired or unavailable")
			return
		}
		start := in.Index * smartScreenshotChunk
		if start >= len(cache.data) {
			haV1Error(w, 404, "unavailable", "Chunk unavailable")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]string{"data": cache.data[start:min(start+smartScreenshotChunk, len(cache.data))]})
	})
}
func telegramSendScreenshot(ctx context.Context, token string, chatID int64, raw []byte) error {
	if !telegramTokenPattern.MatchString(token) || len(raw) == 0 || len(raw) > 100*1024 {
		return errors.New("invalid screenshot")
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if e := form.WriteField("chat_id", strconv.FormatInt(chatID, 10)); e != nil {
		return e
	}
	part, e := form.CreateFormFile("photo", "mupibox.jpg")
	if e != nil {
		return e
	}
	if _, e = part.Write(raw); e != nil {
		return e
	}
	if e = form.Close(); e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://api.telegram.org/bot"+token+"/sendPhoto", &body)
	if e != nil {
		return errors.New("telegram request failed")
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	res, e := telegramClient.Do(req)
	if e != nil {
		return errors.New("telegram unavailable")
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64*1024))
	if res.StatusCode != 200 {
		return errors.New("telegram photo rejected")
	}
	return nil
}
