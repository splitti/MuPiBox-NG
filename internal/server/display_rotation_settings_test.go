package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"mupibox/internal/store"
)

// The admin settings page rebuilds the display object from its form fields
// and never sends the Qt scene rotation. A general save must keep it.
func TestGeneralSettingsSaveKeepsTheQtRotation(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: testPlayer(t)}
	handler := api.Handler()
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/display/ui-rotation", `{"rotation":270}`); w.Code != http.StatusOK {
		t.Fatalf("rotation: %d %s", w.Code, w.Body.String())
	}
	w := ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "")
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	display, _ := payload["display"].(map[string]any)
	for _, key := range []string{"native_ui_rotation", "native_ui_rotation_configured", "native_ui_rotation_policy_version"} {
		delete(display, key)
	}
	display["brightness"] = 70
	body, _ := json.Marshal(payload)
	if w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(body)); w.Code != http.StatusOK {
		t.Fatalf("settings save: %d %s", w.Code, w.Body.String())
	}
	saved, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Display.Brightness != 70 {
		t.Fatalf("the general save did not apply: brightness %d", saved.Display.Brightness)
	}
	if saved.Display.NativeUIRotation != 270 || !saved.Display.NativeUIRotationConfigured || saved.Display.NativeUIRotationPolicyVersion != 3 {
		t.Fatalf("Qt rotation lost: rotation=%d configured=%v policy=%d", saved.Display.NativeUIRotation, saved.Display.NativeUIRotationConfigured, saved.Display.NativeUIRotationPolicyVersion)
	}
}
