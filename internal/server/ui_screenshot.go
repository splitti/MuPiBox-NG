package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"
)

const defaultUIScreenshotPath = "/run/mupibox-ui/screenshot.png"

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

func (a *API) uiScreenshotPath() string {
	if a.UIScreenshotPath != "" {
		return a.UIScreenshotPath
	}
	return defaultUIScreenshotPath
}

func (a *API) captureTouchscreenScreenshot(ctx context.Context) ([]byte, error) {
	return a.captureTouchscreenScreenshotMode(ctx, false)
}
func (a *API) captureTouchscreenScreenshotMode(ctx context.Context, playerOnly bool) ([]byte, error) {
	a.uiScreenshotCaptureMu.Lock()
	defer a.uiScreenshotCaptureMu.Unlock()

	generation := a.uiScreenshotRequested.Load() + 1
	if playerOnly {
		a.uiScreenshotPlayerOnly.Store(generation)
	} else {
		a.uiScreenshotPlayerOnly.Store(0)
	}
	a.uiScreenshotRequested.Store(generation)
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for a.uiScreenshotReady.Load() < generation {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("touchscreen screenshot timed out: %w", ctx.Err())
		case <-ticker.C:
		}
	}

	if playerOnly && a.uiScreenshotSafeGeneration.Load() != generation {
		return nil, errors.New("automatic screenshot refused by UI")
	}
	image, err := os.ReadFile(a.uiScreenshotPath())
	if err != nil {
		return nil, fmt.Errorf("read touchscreen screenshot: %w", err)
	}
	if len(image) < len(pngSignature) || !bytes.Equal(image[:len(pngSignature)], pngSignature) {
		return nil, errors.New("touchscreen screenshot is not a PNG image")
	}
	return image, nil
}

func (a *API) registerUIScreenshotRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ui/screenshot-request", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("UI screenshot request is local-only"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]uint64{"generation": a.uiScreenshotRequested.Load()})
	})
	mux.HandleFunc("POST /api/ui/screenshot-ready", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("UI screenshot marker is local-only"))
			return
		}
		var input struct {
			Generation uint64 `json:"generation"`
			SafePlayer bool   `json:"safe_player,omitempty"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		requested := a.uiScreenshotRequested.Load()
		if input.Generation == 0 || input.Generation > requested {
			problem(w, http.StatusBadRequest, errors.New("invalid UI screenshot generation"))
			return
		}
		if input.Generation == requested && input.SafePlayer && touchRequestIsLocal(r) && r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == "" {
			a.uiScreenshotSafeGeneration.Store(input.Generation)
		}
		for {
			ready := a.uiScreenshotReady.Load()
			if input.Generation <= ready || a.uiScreenshotReady.CompareAndSwap(ready, input.Generation) {
				break
			}
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"ready": true})
	})
}
