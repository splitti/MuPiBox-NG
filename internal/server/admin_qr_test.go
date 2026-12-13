package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	qrcode "github.com/skip2/go-qrcode"
)

func TestAdminLinkQR(t *testing.T) {
	h := (&API{}).Handler()

	t.Run("valid IPv4", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/admin-link-qr?host=192.168.249.85", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Content-Type"); got != "image/png" {
			t.Fatalf("content-type=%q", got)
		}
		if !bytes.HasPrefix(w.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
			t.Fatal("response is not a PNG image")
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("cache-control=%q", got)
		}
		want, err := qrcode.Encode("http://192.168.249.85:8090/", qrcode.Medium, adminQRSize)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(w.Body.Bytes(), want) {
			t.Fatal("QR code must encode the root Admin URL http://192.168.249.85:8090/")
		}
	})

	t.Run("invalid host rejected", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/admin-link-qr?host=example.com", nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "valid admin host IPv4 address required") {
			t.Fatalf("unexpected error body=%s", w.Body.String())
		}
	})
}
