package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/gpio"
	"mupibox/internal/rfid"
)

func TestUIActivityEndpointIsLocalOnlyAndIncrements(t *testing.T) {
	a := &API{}
	h := a.Handler()

	remote := httptest.NewRequest(http.MethodPost, "/api/ui/activity", strings.NewReader("{}"))
	remote.RemoteAddr = "192.0.2.10:12345"
	remote.Header.Set("Content-Type", "application/json")
	remoteW := httptest.NewRecorder()
	h.ServeHTTP(remoteW, remote)
	if remoteW.Code != http.StatusForbidden {
		t.Fatalf("remote activity status=%d body=%s", remoteW.Code, remoteW.Body.String())
	}

	local := httptest.NewRequest(http.MethodPost, "/api/ui/activity", strings.NewReader("{}"))
	local.RemoteAddr = "127.0.0.1:12345"
	local.Header.Set("Content-Type", "application/json")
	localW := httptest.NewRecorder()
	h.ServeHTTP(localW, local)
	if localW.Code != http.StatusOK {
		t.Fatalf("local activity status=%d body=%s", localW.Code, localW.Body.String())
	}
	if got := a.uiStateResponse().ActivityGeneration; got != 1 {
		t.Fatalf("activity generation=%d want 1", got)
	}
}

func TestHardwareInputsMarkUIActivity(t *testing.T) {
	a := &API{}
	a.onButtonPress(gpio.ActionPlayPause)
	a.onRotaryStep(1)
	a.handleRFIDTag(rfid.TagEvent{TagUID: "123"})
	if got := a.uiStateResponse().ActivityGeneration; got != 3 {
		t.Fatalf("activity generation=%d want 3", got)
	}
}
