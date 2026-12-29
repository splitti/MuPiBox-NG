package server

import (
	"bytes"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestOwnScreens(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{})
	a := &API{Store: db, SplashStateDir: t.TempDir()}
	mux := http.NewServeMux()
	a.registerOwnScreenRoutes(mux)
	upload := func(slot string, raw []byte) int {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("image", "x.png")
		if err != nil {
			t.Fatal(err)
		}
		part.Write(raw)
		form.Close()
		req := httptest.NewRequest("POST", "/api/admin/own-screens/"+slot, &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 800, 480))); err != nil {
		t.Fatal(err)
	}
	if len(a.ownScreens()) != 0 || call("GET", "/api/own-screens/battery").Code != 404 {
		t.Fatal("pictures before any upload")
	}
	if code := upload("battery", picture.Bytes()); code != 200 {
		t.Fatal(code)
	}
	if w := call("GET", "/api/own-screens/battery"); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal(w.Code, w.Header())
	}
	if upload("battery", []byte("not a picture")) == 200 || a.ownScreens()["battery"] == 0 {
		t.Fatal("a bad file replaced or removed the picture")
	}
	if upload("boot", picture.Bytes()) != 404 || call("DELETE", "/api/admin/own-screens/..").Code == 200 {
		t.Fatal("unknown screen accepted")
	}
	if call("DELETE", "/api/admin/own-screens/battery").Code != 200 || len(a.ownScreens()) != 0 {
		t.Fatal("not removed")
	}
	if err := db.SaveAdminPasswordHash("synthetic-hash"); err != nil {
		t.Fatal(err)
	}
	full := a.Handler()
	for _, route := range []string{"GET /api/admin/own-screens", "POST /api/admin/own-screens/update", "DELETE /api/admin/own-screens/update"} {
		method, path, _ := strings.Cut(route, " ")
		w := httptest.NewRecorder()
		full.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Error(route, w.Code)
		}
	}
}
