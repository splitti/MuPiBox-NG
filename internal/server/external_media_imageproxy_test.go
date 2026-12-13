package server

import (
    "net/http"
    "net/http/httptest"
    "testing"
)

// Music Assistant 2.10.x accepts only 0, 80, 160, 256, 512 and 1024 as
// imageproxy sizes. The previously requested 400px returned HTTP 400.
func TestMusicAssistantImageProxyUsesSupportedSize(t *testing.T) {
    const imageID = "dc090ee7"
    ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        if r.URL.Path != "/imageproxy/"+imageID {
            t.Errorf("unexpected Music Assistant image path %q", r.URL.Path)
            http.NotFound(w, r)
            return
        }
        if got := r.Header.Get("Authorization"); got != "Bearer ma-token" {
            t.Errorf("unexpected Music Assistant auth header %q", got)
            http.Error(w, "unauthorized", http.StatusUnauthorized)
            return
        }
        if got := r.URL.Query().Get("size"); got != "512" {
            http.Error(w, "unsupported Music Assistant image size: "+got, http.StatusBadRequest)
            return
        }
        w.Header().Set("Content-Type", "image/png")
        _, _ = w.Write([]byte("test-image"))
    }))
    defer ma.Close()

    api, db := externalMediaTestAPI(t)
    setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")

    got := httptest.NewRecorder()
    api.Handler().ServeHTTP(got, httptest.NewRequest(http.MethodGet, "/api/external/music-assistant/image/"+imageID, nil))
    if got.Code != http.StatusOK {
        t.Fatalf("image status=%d body=%q", got.Code, got.Body.String())
    }
    if ct := got.Header().Get("Content-Type"); ct != "image/png" {
        t.Errorf("image content type=%q, want image/png", ct)
    }
    if got.Body.String() != "test-image" {
        t.Errorf("image body=%q, want test-image", got.Body.String())
    }
}

func TestJellyfinImageProxyKeepsOriginalSizeAndTag(t *testing.T) {
    jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        if r.URL.Path != "/Items/album-1/Images/Primary" {
            t.Errorf("unexpected Jellyfin image path %q", r.URL.Path)
            http.NotFound(w, r)
            return
        }
        if got := r.Header.Get("X-Emby-Token"); got != "jf-token" {
            t.Errorf("unexpected Jellyfin token %q", got)
            http.Error(w, "unauthorized", http.StatusUnauthorized)
            return
        }
        query := r.URL.Query()
        if query.Get("maxWidth") != "400" || query.Get("quality") != "90" || query.Get("tag") != "cover-tag" {
            t.Errorf("unexpected Jellyfin image parameters %q", r.URL.RawQuery)
            http.Error(w, "unexpected parameters", http.StatusBadRequest)
            return
        }
        w.Header().Set("Content-Type", "image/jpeg")
        _, _ = w.Write([]byte("jellyfin-image"))
    }))
    defer jelly.Close()

    api, db := externalMediaTestAPI(t)
    setExternalSettings(t, db, "jellyfin", jelly.URL, "jf-token")

    got := httptest.NewRecorder()
    api.Handler().ServeHTTP(got, httptest.NewRequest(http.MethodGet, "/api/external/jellyfin/image/album-1?tag=cover-tag", nil))
    if got.Code != http.StatusOK || got.Body.String() != "jellyfin-image" {
        t.Fatalf("Jellyfin image status=%d body=%q", got.Code, got.Body.String())
    }
}
