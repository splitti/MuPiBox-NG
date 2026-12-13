package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseBootTime(t *testing.T) {
	value := parseBootTime("Startup finished in 1.250s (kernel) + 3.400s (userspace) = 4.650s multi-user.target reached")
	if value.KernelMS != 1250 || value.UserspaceMS != 3400 || value.TotalMS != 4650 {
		t.Fatalf("unexpected boot time: %#v", value)
	}
}

func TestParseBootBlame(t *testing.T) {
	items := parseBootBlame("2.100s network.service\n 450ms audio.service\ninvalid\n", 10)
	if len(items) != 2 || items[0].Unit != "network.service" || items[0].DurationMS != 2100 || items[1].DurationMS != 450 {
		t.Fatalf("unexpected blame: %#v", items)
	}
}

func TestDurationMillis(t *testing.T) {
	for input, expected := range map[string]int64{"12ms": 12, "1.5s": 1500, "2min": 120000} {
		if actual := durationMillis(input); actual != expected {
			t.Fatalf("%s: got %d, want %d", input, actual, expected)
		}
	}
}

func TestParseInitialTurbo(t *testing.T) {
	if value := parseInitialTurbo("#initial_turbo=10\ninitial_turbo=30\n"); value != 30 {
		t.Fatalf("got %d, want 30", value)
	}
	if value := parseInitialTurbo("initial_turbo=0\n"); value != 0 {
		t.Fatalf("got %d, want disabled", value)
	}
}

func TestParseSDOverclock(t *testing.T) {
	if value := parseSDOverclock("#dtparam=sd_overclock=50\ndtparam=sd_overclock=100\n"); value != 100 {
		t.Fatalf("expected 100, got %d", value)
	}
	if value := parseSDOverclock("dtparam=audio=off\n"); value != 0 {
		t.Fatalf("expected 0 when unset, got %d", value)
	}
}

func TestSDOverclockSupported(t *testing.T) {
	tests := map[string]bool{
		"Raspberry Pi 2 Model B Rev 1.1":      true,
		"Raspberry Pi 3 Model B Plus Rev 1.3": true,
		"Raspberry Pi Zero 2 W Rev 1.0":       true,
		"Raspberry Pi 4 Model B Rev 1.5":      false,
		"Raspberry Pi 5 Model B Rev 1.0":      false,
		"":                                    false,
	}
	for model, expected := range tests {
		if actual := sdOverclockSupported(model); actual != expected {
			t.Errorf("%q: got %t, want %t", model, actual, expected)
		}
	}
}

func TestUIScreenshotHandshake(t *testing.T) {
	api := &API{UIScreenshotPath: filepath.Join(t.TempDir(), "screen.png")}
	mux := http.NewServeMux()
	api.registerUIScreenshotRoutes(mux)

	get := httptest.NewRequest(http.MethodGet, "/api/ui/screenshot-request", nil)
	get.RemoteAddr = "127.0.0.1:12345"
	getResult := httptest.NewRecorder()
	mux.ServeHTTP(getResult, get)
	if getResult.Code != http.StatusOK || !strings.Contains(getResult.Body.String(), `"generation":0`) {
		t.Fatalf("unexpected initial screenshot response: %d %s", getResult.Code, getResult.Body.String())
	}

	type captureResult struct {
		image []byte
		err   error
	}
	result := make(chan captureResult, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() {
		image, err := api.captureTouchscreenScreenshot(ctx)
		result <- captureResult{image: image, err: err}
	}()
	deadline := time.Now().Add(time.Second)
	for api.uiScreenshotRequested.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("screenshot request generation was not published")
		}
		time.Sleep(5 * time.Millisecond)
	}

	want := append(append([]byte(nil), pngSignature...), []byte("test-png")...)
	if err := os.WriteFile(api.UIScreenshotPath, want, 0o600); err != nil {
		t.Fatal(err)
	}

	ready := httptest.NewRequest(http.MethodPost, "/api/ui/screenshot-ready", strings.NewReader(`{"generation":1}`))
	ready.RemoteAddr = "127.0.0.1:12345"
	ready.Header.Set("Content-Type", "application/json")
	readyResult := httptest.NewRecorder()
	mux.ServeHTTP(readyResult, ready)
	if readyResult.Code != http.StatusOK {
		t.Fatalf("unexpected screenshot-ready response: %d %s", readyResult.Code, readyResult.Body.String())
	}

	select {
	case got := <-result:
		if got.err != nil {
			t.Fatal(got.err)
		}
		if !bytes.Equal(got.image, want) {
			t.Fatalf("unexpected screenshot bytes: %x", got.image)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("screenshot capture did not complete")
	}
}

func TestUIScreenshotRoutesRejectRemoteClients(t *testing.T) {
	api := &API{}
	mux := http.NewServeMux()
	api.registerUIScreenshotRoutes(mux)

	request := httptest.NewRequest(http.MethodGet, "/api/ui/screenshot-request", nil)
	request.RemoteAddr = "192.0.2.10:12345"
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("expected local-only route to reject remote client, got %d", response.Code)
	}
}
