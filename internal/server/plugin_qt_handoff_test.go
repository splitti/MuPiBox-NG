package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Use the same manager for the signed-off runner data and the guest broker's
// disposable app. Both games may legitimately persist a key named "best".
func TestQtRunnerAndGuestKeepSeparateScores(t *testing.T) {
	path := os.Getenv("MUPI_RUN_PREVIEW_PACKAGE")
	if path == "" {
		t.Skip("set MUPI_RUN_PREVIEW_PACKAGE to test the released runner alongside the guest")
	}
	a, manager := sdkTestFixture(t, []string{"storage"})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := manager.Install(raw, []string{"audio", "controller", "storage"})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	a.registerPluginAppsTouchRoutes(mux, manager)
	token, err := pluginTouchTokens.new(runner.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer pluginTouchTokens.revoke(token)
	touch := func(command string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "http://127.0.0.1:8090/api/plugin-apps/touch/"+runner.ID+"/bridge", strings.NewReader(command))
		r.RemoteAddr = "127.0.0.1:33111"
		r.Header.Set("X-MuPiBox-Touch-Session", token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	get := `{"method":"storage.get","payload":{"key":"best"}}`
	if w := touch(`{"method":"storage.set","payload":{"key":"best","value":39}}`); w.Code != 200 {
		t.Fatalf("runner set: %d %s", w.Code, w.Body)
	}
	guest := func(commands ...string) []json.RawMessage {
		t.Helper()
		var out bytes.Buffer
		commands = append(commands, `{"method":"app.exit","payload":{}}`)
		err := a.serveQtGuestIPC(context.Background(), strings.NewReader(strings.Join(commands, "\n")+"\n"), &out, manager, "community.tictactoe")
		if err != nil {
			t.Fatal(err)
		}
		dec := json.NewDecoder(&out)
		var values []json.RawMessage
		for range commands {
			var reply struct {
				Status int
				Body   struct{ Value json.RawMessage }
			}
			if err := dec.Decode(&reply); err != nil || reply.Status != 200 {
				t.Fatalf("guest SDK response: status=%d err=%v", reply.Status, err)
			}
			values = append(values, reply.Body.Value)
		}
		return values
	}
	replies := guest(get, `{"method":"storage.set","payload":{"key":"best","value":7}}`, get)
	if string(replies[0]) != "null" || string(replies[2]) != "7" {
		t.Fatalf("guest scores before and after writing: %s, %s", replies[0], replies[2])
	}
	w := touch(get)
	var result struct{ Value int }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Value != 39 {
		t.Fatalf("runner score after guest exit: %d %s", w.Code, w.Body)
	}
	pluginTouchTokens.revokeApp(runner.ID)
	if w := touch(get); w.Code != 403 {
		t.Fatalf("retired runner session: %d", w.Code)
	}
	if got := guest(get)[0]; string(got) != "7" {
		t.Fatalf("guest score after runner revocation: %s", got)
	}
}
