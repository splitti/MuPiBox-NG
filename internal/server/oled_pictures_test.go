package server

import (
	"bytes"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mupibox/internal/oled"
	"mupibox/internal/store"
)

func pictureUpload(t *testing.T, mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 256, 100))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("image", "p.png")
	if err := png.Encode(part, img); err != nil {
		t.Fatal(err)
	}
	form.Close()
	r := httptest.NewRequest("POST", path, &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestOLEDOwnAndCardPictures(t *testing.T) {
	a := &API{Store: parentalTestSettings(t, store.ParentalControlSettings{}), SplashStateDir: t.TempDir()}
	mux := http.NewServeMux()
	a.registerOLEDPictureRoutes(mux)
	if w := pictureUpload(t, mux, "/api/admin/oled/pictures/idle"); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := pictureUpload(t, mux, "/api/admin/oled/pictures/other"); w.Code != 404 {
		t.Fatal(w.Code)
	}
	settings := store.DefaultOLEDSettings()
	settings.Idle = "picture"
	view := &oledView{api: a, settings: settings, startedAt: time.Now().Add(-time.Minute)}
	state, _, dark, _ := view.next(time.Now())
	if dark || state.View != oled.ViewPicture || state.Picture == nil || !state.Picture.Pix[32*oled.Width+64] {
		t.Fatal("idle picture not shown:", state.View)
	}

	card, err := a.Store.CreateRFIDBinding("", "04AABBCC", "player-action", "pause")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/rfid/cards/" + card.ID + "/oled-image"
	if w := pictureUpload(t, mux, path); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if img, err := png.Decode(w.Body); w.Code != 200 || err != nil || img.Bounds().Dy() != 50 {
		t.Fatal(w.Code, err)
	}
	// The picture leaves with the card.
	if err := a.Store.DeleteRFIDBinding(card.ID); err != nil {
		t.Fatal(err)
	}
	if tags, err := a.Store.RFIDOLEDImageTags(); err != nil || len(tags) != 0 {
		t.Fatal(tags, err)
	}
}
