package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestAdminLanguageSupportsPhase19LocalesAndClearsAutoDetect(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.BoxSettings{
		Language:                "de",
		AdminLanguage:           "en",
		AdminLanguageAutoDetect: true,
		TTS:                     store.TTSSettings{Language: "de"},
		Audio:                   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:                 store.DisplaySettings{Brightness: 100},
		Theme:                   "modern-dark",
	}
	if _, err := db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	h := api.Handler()

	for _, language := range []string{"en", "de", "fr", "es", "it", "nl", "sv"} {
		req := httptest.NewRequest(http.MethodPut, "/api/admin/settings/admin-language", strings.NewReader(`{"admin_language":"`+language+`"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("language %s status=%d body=%s", language, w.Code, w.Body.String())
		}
		var response map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response["admin_language"] != language {
			t.Fatalf("language %s response=%#v", language, response)
		}
		saved, ok, err := db.LoadBoxSettings()
		if err != nil || !ok {
			t.Fatalf("load settings after %s: ok=%v err=%v", language, ok, err)
		}
		if saved.AdminLanguage != language || saved.AdminLanguageAutoDetect {
			t.Fatalf("language %s not persisted / auto-detect not cleared: %#v", language, saved)
		}
	}

	req := httptest.NewRequest(http.MethodPut, "/api/admin/settings/admin-language", strings.NewReader(`{"admin_language":"xx"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unsupported Admin language status=%d body=%s", w.Code, w.Body.String())
	}
}
