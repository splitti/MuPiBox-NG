package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func cameraFixturePackage(t *testing.T) []byte {
	t.Helper()
	raw := examplePluginPayload(t)
	original, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var updated bytes.Buffer
	out := zip.NewWriter(&updated)
	for _, f := range original.File {
		rd, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := io.ReadAll(rd)
		rd.Close()
		if err != nil {
			t.Fatal(err)
		}
		if f.Name == "manifest.json" {
			var manifest map[string]any
			if err := json.Unmarshal(payload, &manifest); err != nil {
				t.Fatal(err)
			}
			manifest["permissions"] = []string{"camera", "storage"}
			payload, err = json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
		}
		wr, err := out.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wr.Write(payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return updated.Bytes()
}
func TestPluginCameraTouchConsentAndIsolation(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	packageBytes := cameraFixturePackage(t)
	manager := pluginAppManager()
	installed, err := manager.Install(packageBytes, []string{"camera", "storage"})
	if err != nil {
		t.Fatal(err)
	}
	oldList, oldCapture := webcamList, webcamCapture
	webcamList = func() []cameraDeviceInfo { return []cameraDeviceInfo{{ID: "video0", Name: "Test UVC camera"}} }
	captureCount := 0
	webcamCapture = func(_ context.Context, device string) ([]byte, error) {
		if device != "video0" {
			t.Fatalf("capture escaped allowed device: %s", device)
		}
		captureCount++
		im := image.NewRGBA(image.Rect(0, 0, 16, 16))
		im.SetRGBA(3, 3, color.RGBA{R: 255, A: 255})
		var b bytes.Buffer
		if err := jpeg.Encode(&b, im, nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes(), nil
	}
	t.Cleanup(func() { webcamList = oldList; webcamCapture = oldCapture })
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
	const host = "127.0.0.1:8090"
	call := func(method, target, body, remote, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.RemoteAddr = remote
		req.Host = host
		if token != "" {
			req.Header.Set("X-MuPiBox-Touch-Session", token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	local := "127.0.0.1:55000"
	external := "192.168.249.50:55555"
	page := call("GET", "/plugin-apps/touch?id="+installed.ID, "", local, "")
	if page.Code != 200 {
		t.Fatalf("runner %d: %s", page.Code, page.Body.String())
	}
	marker := regexp.MustCompile(`data-token="([0-9a-f]{64})"`).FindStringSubmatch(page.Body.String())
	if len(marker) != 2 {
		t.Fatal("no token")
	}
	token := marker[1]
	uri := "/api/plugin-apps/touch/" + installed.ID + "/bridge"
	rpc := func(method string, body any, remote, tok string) *httptest.ResponseRecorder {
		payload, _ := json.Marshal(map[string]any{"method": method, "payload": body})
		return call("POST", uri, string(payload), remote, tok)
	}
	if r := rpc("camera.list", map[string]any{}, external, token); r.Code != 403 {
		t.Fatalf("remote list %d", r.Code)
	}
	if r := rpc("camera.list", map[string]any{}, local, ""); r.Code != 403 {
		t.Fatalf("no token list %d", r.Code)
	}
	if r := rpc("camera.list", map[string]any{}, local, token); r.Code != 200 || !strings.Contains(r.Body.String(), "video0") {
		t.Fatalf("list %d %s", r.Code, r.Body)
	}
	if r := rpc("camera.frame", map[string]any{}, local, token); r.Code != 403 {
		t.Fatalf("capture without consent %d", r.Code)
	}
	if r := rpc("camera.enable", map[string]any{"id": "../../video0"}, local, token); r.Code != 404 {
		t.Fatalf("path accepted: %d", r.Code)
	}
	if r := rpc("camera.enable", map[string]any{"id": "video0"}, local, token); r.Code != 200 {
		t.Fatalf("enable failed %d %s", r.Code, r.Body)
	}
	r := rpc("camera.frame", map[string]any{}, local, token)
	if r.Code != 200 {
		t.Fatalf("capture %d %s", r.Code, r.Body)
	}
	var result struct {
		Image string `json:"image"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	payload, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(result.Image, "data:image/jpeg;base64,"))
	if err != nil || !bytesHasJPEGFrame(payload) {
		t.Fatal("invalid JPEG capture")
	}
	if captureCount != 1 {
		t.Fatalf("unexpected camera invocations %d", captureCount)
	}
	if r := rpc("camera.frame", map[string]any{}, local, token); r.Code != 403 {
		t.Fatalf("frame rate bypass: %d", r.Code)
	}
	touchCameraSessions.mu.Lock()
	cs := touchCameraSessions.sessions[token]
	cs.lastFrame = time.Now().Add(-2 * time.Second)
	touchCameraSessions.sessions[token] = cs
	touchCameraSessions.mu.Unlock()
	if r := rpc("camera.frame", map[string]any{}, local, token); r.Code != 200 {
		t.Fatalf("next frame failed %d %s", r.Code, r.Body)
	}
	if r := rpc("camera.disable", map[string]any{}, local, token); r.Code != 200 {
		t.Fatalf("stop failed %d", r.Code)
	}
	if r := rpc("camera.frame", map[string]any{}, local, token); r.Code != 403 {
		t.Fatalf("camera remained open: %d", r.Code)
	}
	pluginTouchTokens.revoke(token)
	if r := rpc("camera.enable", map[string]any{"id": "video0"}, local, token); r.Code != 403 {
		t.Fatalf("revoked session enabled camera %d", r.Code)
	}
	if r := call("POST", "/api/admin/plugin-apps/"+installed.ID+"/bridge", `{"method":"camera.enable","payload":{"id":"video0"}}`, local, ""); r.Code == 200 {
		t.Fatal("Admin browser preview accessed camera")
	}

	// Parental approval is opt-in and must be backed by saved box settings.
	if r := rpc("camera.enable", map[string]any{"id": "video0", "parental_approved": true}, local, token); r.Code != 403 {
		t.Fatalf("revoked touch session unexpectedly used automatic approval: %d", r.Code)
	}
	settings.ParentalControl.Enabled = true
	settings.ParentalControl.CameraApprovedApps = []string{installed.ID}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	approvedPage := call("GET", "/plugin-apps/touch?id="+installed.ID, "", local, "")
	if approvedPage.Code != 200 || !strings.Contains(approvedPage.Body.String(), `data-camera-auto="true"`) {
		t.Fatalf("parent-approved app did not receive trusted runner approval: %d", approvedPage.Code)
	}
	approvedMatch := regexp.MustCompile(`data-token="([0-9a-f]{64})"`).FindStringSubmatch(approvedPage.Body.String())
	if len(approvedMatch) != 2 {
		t.Fatal("new touch session missing")
	}
	approvedToken := approvedMatch[1]
	if r := rpc("camera.enable", map[string]any{"id": "video0", "parental_approved": true}, local, approvedToken); r.Code != 200 {
		t.Fatalf("preapproved camera did not start: %d %s", r.Code, r.Body)
	}
	if r := rpc("camera.frame", map[string]any{}, local, approvedToken); r.Code != 200 {
		t.Fatalf("preapproved camera did not capture: %d %s", r.Code, r.Body)
	}
	if err := api.revokePluginCameraApproval(installed.ID); err != nil {
		t.Fatal(err)
	}
	if api.parentalCameraApproved(installed.ID) {
		t.Fatal("approval remains after revocation")
	}
	if r := rpc("camera.frame", map[string]any{}, local, approvedToken); r.Code != 403 {
		t.Fatalf("parental revocation did not stop active camera: %d", r.Code)
	}
	if r := rpc("camera.enable", map[string]any{"id": "video0", "parental_approved": true}, local, approvedToken); r.Code != 403 {
		t.Fatalf("parental revocation did not block auto-enable: %d", r.Code)
	}
	settings.ParentalControl.CameraApprovedApps = []string{installed.ID}
	settings.ParentalControl.Enabled = false
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if api.parentalCameraApproved(installed.ID) {
		t.Fatal("disabled parental control kept auto camera grant")
	}
}
func TestCameraFrameBoundaries(t *testing.T) {
	if bytesHasJPEGFrame([]byte("not a jpeg")) {
		t.Fatal("invalid JPEG accepted")
	}
	if !bytesHasJPEGFrame([]byte{0xff, 0xd8, 0x99, 0xff, 0xd9}) {
		t.Fatal("valid jpeg framing rejected")
	}
	w := &sizeLimitedWriter{limit: 8}
	if _, err := w.Write([]byte("1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("12345")); err == nil {
		t.Fatal("oversized frame accepted")
	}
	for _, s := range []string{"video0", "video12", "video999"} {
		if !cameraDeviceID.MatchString(s) {
			t.Error(s)
		}
	}
	for _, s := range []string{"/dev/video0", "../video0", "video00", "video-1", "video1000", "video1;touch /tmp/evil"} {
		if cameraDeviceID.MatchString(s) {
			t.Error(s)
		}
	}
}
