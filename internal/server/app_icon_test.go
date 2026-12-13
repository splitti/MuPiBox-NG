package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func pairedAppRequest(method, target string, body []byte, contentType, token string) *http.Request {
	r := localRequest(method, target, "", trustedMuPiBoxAppOrigin)
	r.Body = http.NoBody
	if body != nil {
		r.Body = ioNopCloser{bytes.NewReader(body)}
		r.ContentLength = int64(len(body))
	}
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

type ioNopCloser struct{ *bytes.Reader }

func (ioNopCloser) Close() error { return nil }

func TestAppIconUploadReadAndDelete(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	token := "app-icon-test-token"
	if _, err := db.CreateAppPairing("Phone", token); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	a := &API{Store: db, SplashStateDir: stateDir}
	h := a.Handler()

	img := image.NewNRGBA(image.Rect(0, 0, 96, 96))
	img.SetNRGBA(10, 10, color.NRGBA{R: 255, G: 20, B: 120, A: 120})
	var pngBody bytes.Buffer
	if err := png.Encode(&pngBody, img); err != nil {
		t.Fatal(err)
	}

	var upload bytes.Buffer
	writer := multipart.NewWriter(&upload)
	part, err := writer.CreateFormFile("icon", "box.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(pngBody.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	postW := httptest.NewRecorder()
	postReq := pairedAppRequest(http.MethodPost, "http://mupibox.local/api/app/icon", upload.Bytes(), writer.FormDataContentType(), token)
	h.ServeHTTP(postW, postReq)
	if postW.Code != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", postW.Code, postW.Body.String())
	}
	var uploadResult struct {
		Custom   bool   `json:"custom"`
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal(postW.Body.Bytes(), &uploadResult); err != nil || !uploadResult.Custom || uploadResult.Revision == "" {
		t.Fatalf("unexpected upload response: %s err=%v", postW.Body.String(), err)
	}

	path := filepath.Join(stateDir, "app-icon.png")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, alpha := decoded.At(10, 10).RGBA()
	if alpha == 0xffff {
		t.Fatal("PNG alpha channel was lost")
	}

	getW := httptest.NewRecorder()
	getReq := pairedAppRequest(http.MethodGet, "http://mupibox.local/api/app/icon", nil, "", token)
	h.ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK {
		t.Fatalf("get status=%d body=%s", getW.Code, getW.Body.String())
	}
	if got := getW.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("content type=%q", got)
	}

	infoW := httptest.NewRecorder()
	infoReq := localRequest(http.MethodGet, "http://mupibox.local/api/app/info", "", trustedMuPiBoxAppOrigin)
	h.ServeHTTP(infoW, infoReq)
	if infoW.Code != http.StatusOK {
		t.Fatalf("info status=%d body=%s", infoW.Code, infoW.Body.String())
	}
	var info struct {
		Custom   bool   `json:"app_icon_custom"`
		Revision string `json:"app_icon_revision"`
	}
	if err := json.Unmarshal(infoW.Body.Bytes(), &info); err != nil || !info.Custom || info.Revision == "" {
		t.Fatalf("unexpected app info: %s err=%v", infoW.Body.String(), err)
	}

	deleteW := httptest.NewRecorder()
	deleteReq := pairedAppRequest(http.MethodDelete, "http://mupibox.local/api/app/icon", nil, "", token)
	h.ServeHTTP(deleteW, deleteReq)
	if deleteW.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", deleteW.Code, deleteW.Body.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("icon still exists after delete: err=%v", err)
	}
}

func TestAppIconRequiresPairing(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db, SplashStateDir: t.TempDir()}
	h := a.Handler()

	w := httptest.NewRecorder()
	r := localRequest(http.MethodGet, "http://mupibox.local/api/app/icon", "", trustedMuPiBoxAppOrigin)
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
