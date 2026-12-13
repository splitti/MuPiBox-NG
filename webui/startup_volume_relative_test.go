package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminStartupVolumeUsesRelativeDisplayScaleAndShowsEffectivePreview(t *testing.T) {
	handler := Handler()
	read := func(path string) string {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, recorder.Code)
		}
		return recorder.Body.String()
	}
	html := read("/admin/")
	for _, token := range []string{"name=\"startup_volume\"", "name=\"max_volume\"",
		"id=\"startup-volume-preview\"", "data-i18n=\"startup_volume_relative_hint\""} {
		if !strings.Contains(html, token) {
			t.Errorf("UI lost relative startup control %q", token)
		}
	}
	js := read("/admin/admin.js")
	for _, token := range []string{"function startupVolumePercent(audio)", "function effectiveStartupVolume(percent,max)",
		"startup_volume_relative:true", "startup_volume_percent:Number(field('startup_volume').value)",
		"updateStartupVolumePreview()"} {
		if !strings.Contains(js, token) {
			t.Errorf("UI lost relative startup behavior %q", token)
		}
	}
	for _, lang := range []string{"de", "en", "fr", "es", "it", "nl", "sv"} {
		var pack map[string]string
		if err := json.Unmarshal([]byte(read("/admin/locales/"+lang+".json")), &pack); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"startup_volume_relative_label", "startup_volume_relative_hint", "startup_volume_preview", "startup_volume_invalid"} {
			if pack[key] == "" {
				t.Errorf("missing %s translation in %s", key, lang)
			}
		}
	}
}
