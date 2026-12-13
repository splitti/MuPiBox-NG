package webui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTerminalFontIsServedFromEmbeddedAdminResources(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/admin/fonts/NotoSansMono-Regular.ttf", nil)
	w := httptest.NewRecorder()
	Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("bundled terminal font not served: HTTP %d", w.Code)
	}
	body := w.Body.Bytes()
	if len(body) < 50000 || !bytes.HasPrefix(body, []byte{0, 1, 0, 0}) {
		t.Fatalf("terminal font is not the bundled TrueType file (%d bytes)", len(body))
	}
}
