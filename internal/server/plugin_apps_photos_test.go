package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

func photoFixturePackage(t *testing.T, id string, permissions []string) []byte {
	t.Helper()
	original := examplePluginPayload(t)
	zipReader, err := zip.NewReader(bytes.NewReader(original), int64(len(original)))
	if err != nil {
		t.Fatal(err)
	}
	var result bytes.Buffer
	out := zip.NewWriter(&result)
	for _, entry := range zipReader.File {
		in, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		if entry.Name == "manifest.json" {
			var manifest map[string]any
			if err := json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
			manifest["id"] = id
			manifest["permissions"] = permissions
			data, err = json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
		}
		target, err := out.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := target.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return result.Bytes()
}

func TestPluginPhotosTouchAuthorizationAndTransfer(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	withPhoto := "community.photobox"
	other := "community.otherbox"
	for _, app := range []struct {
		id          string
		permissions []string
	}{
		{withPhoto, []string{"photo-save", "camera"}},
		{other, []string{"storage"}},
	} {
		pkg := photoFixturePackage(t, app.id, app.permissions)
		if _, err := manager.Install(pkg, app.permissions); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 90}, Theme: "modern-dark", Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}}})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	request := func(method, path string, body []byte, mime, token, remote, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = remote
		req.Host = host
		if token != "" {
			req.Header.Set("X-MuPiBox-Touch-Session", token)
		}
		if mime != "" {
			req.Header.Set("Content-Type", mime)
		}
		record := httptest.NewRecorder()
		handler.ServeHTTP(record, req)
		return record
	}
	const host = "127.0.0.1:8090"
	const local = "127.0.0.1:5678"
	const outside = "192.168.249.10:8000"
	session := func(id string) string {
		recorder := request("GET", "/plugin-apps/touch?id="+id, nil, "", "", local, host)
		if recorder.Code != 200 {
			t.Fatalf("touch login %d: %s", recorder.Code, recorder.Body.String())
		}
		token := regexp.MustCompile(`data-token="([a-f0-9]{64})"`).FindStringSubmatch(recorder.Body.String())
		if len(token) != 2 {
			t.Fatal("no session token")
		}
		return token[1]
	}
	token := session(withPhoto)
	alienToken := session(other)
	base := "/api/plugin-apps/touch/" + withPhoto + "/photos"
	im := image.NewRGBA(image.Rect(0, 0, 30, 20))
	im.Set(4, 5, color.RGBA{R: 255, G: 100, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	verify := func(method, path string, bytes []byte, mime, accessToken, remote, host string, expected int) *httptest.ResponseRecorder {
		recorder := request(method, path, bytes, mime, accessToken, remote, host)
		if recorder.Code != expected {
			t.Fatalf("%s %s expected %d, got %d: %s", method, path, expected, recorder.Code, recorder.Body.String())
		}
		return recorder
	}
	verify("POST", base, data, "image/png", "", local, host, 403)
	verify("POST", base, data, "image/png", token, outside, host, 403)
	verify("POST", base, data, "image/png", token, local, "evil.example", 403)
	verify("POST", base, data, "image/png", alienToken, local, host, 403)
	verify("POST", base, data, "image/png", token, local, host, 201)
	response := verify("GET", base, nil, "", token, local, host, 200)
	var listing struct {
		Photos []pluginapps.Photo `json:"photos"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil || len(listing.Photos) != 1 {
		t.Fatalf("list: %+v err %v", listing, err)
	}
	photoID := listing.Photos[0].ID
	if !strings.HasSuffix(photoID, ".png") {
		t.Fatal(photoID)
	}
	got := verify("GET", base+"/"+photoID, nil, "", token, local, host, 200)
	if !bytes.Equal(got.Body.Bytes(), data) || got.Header().Get("Content-Type") != "image/png" {
		t.Fatal("image corrupted on retrieval")
	}
	verify("POST", base, data, "image/jpeg", token, local, host, 400)
	verify("POST", base, []byte("not png"), "image/png", token, local, host, 400)
	verify("POST", base, data, "application/octet-stream", token, local, host, 415)
	verify("POST", base, bytes.Repeat([]byte("X"), int(pluginapps.MaxPhotoBytes)+1), "image/png", token, local, host, 413)
	verify("GET", base+"/bad-name", nil, "", token, local, host, 404)
	verify("GET", "/api/plugin-apps/touch/"+other+"/photos", nil, "", alienToken, local, host, 403)
	verify("GET", "/api/plugin-apps/touch/"+other+"/photos/"+photoID, nil, "", alienToken, local, host, 403)
	verify("DELETE", "/api/plugin-apps/touch/"+other+"/photos/"+photoID, nil, "", alienToken, local, host, 403)
	verify("GET", base+"/"+photoID, nil, "", token, outside, host, 403)
	verify("DELETE", base+"/"+photoID, nil, "", token, local, host, 200)
	verify("GET", base+"/"+photoID, nil, "", token, local, host, 404)
	// The old JSON bridge must not accept image methods or unscoped uploads.
	verify("POST", "/api/plugin-apps/touch/"+withPhoto+"/bridge", []byte(`{"method":"photos.save","payload":{}}`), "application/json", token, local, host, 400)
	if !strings.Contains(pluginAppRunnerScript, "photos.save") || !strings.Contains(pluginAppRunnerScript, "body:blob") {
		t.Fatal("trusted parent does not forward binary photo content")
	}
	// Privileged photo endpoints and session tokens must not be exposed by
	// the SDK bridge injected into the untrusted iframe.
	if strings.Contains(pluginAppBridgeScript, "/photos/") || strings.Contains(pluginAppBridgeScript, "X-MuPiBox-Touch-Session") {
		t.Fatal("privileged photo request leaked into iframe bridge")
	}
	// Token revocation is immediate.
	pluginTouchTokens.revoke(token)
	verify("GET", base, nil, "", token, local, host, 403)
}
