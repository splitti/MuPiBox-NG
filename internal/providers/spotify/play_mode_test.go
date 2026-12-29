package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

func TestLibrespotPlayModes(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.URL.Path+" "+string(body))
		mu.Unlock()
	}))
	defer srv.Close()
	take := func() []string { mu.Lock(); defer mu.Unlock(); out := calls; calls = nil; return out }
	m := NewManager(srv.URL)
	client := m.Client().(PlayModeClient)
	ctx := context.Background()
	for mode, want := range map[string][]string{
		"one": {`/player/repeat_track {"repeat_track":true}`, `/player/repeat_context {"repeat_context":false}`},
		"all": {`/player/repeat_track {"repeat_track":false}`, `/player/repeat_context {"repeat_context":true}`},
		"off": {`/player/repeat_track {"repeat_track":false}`, `/player/repeat_context {"repeat_context":false}`},
	} {
		if err := client.SetRepeat(ctx, mode); err != nil {
			t.Fatal(err)
		}
		if got := take(); !slices.Equal(got, want) {
			t.Fatalf("%s: %v", mode, got)
		}
	}
	if client.SetRepeat(ctx, "twice") == nil || len(take()) != 0 {
		t.Fatal("unknown mode sent")
	}
	// Nothing to undo: only the play request.
	if err := m.Client().Play(ctx, "spotify:album:a", ""); err != nil {
		t.Fatal(err)
	}
	if got := take(); len(got) != 1 {
		t.Fatalf("plain start: %v", got)
	}
	// Another album starts in order, before it can be heard.
	m.setStatus(Status{Connected: true, ShuffleContext: true, RepeatContext: true})
	if err := m.Client().Play(ctx, "spotify:album:b", ""); err != nil {
		t.Fatal(err)
	}
	if got := take(); len(got) != 4 || got[0] != `/player/shuffle_context {"shuffle_context":false}` || !strings.HasPrefix(got[3], "/player/play") {
		t.Fatalf("start after shuffled music: %v", got)
	}
}

func TestSoloistPlayModes(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"auth_state","logged_in":true,"is_active":true}`))
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var in struct {
				Command string `json:"command"`
				Enabled *bool  `json:"enabled"`
			}
			_ = json.Unmarshal(raw, &in)
			entry := in.Command
			if in.Enabled != nil {
				entry += map[bool]string{true: " on", false: " off"}[*in.Enabled]
			}
			mu.Lock()
			calls = append(calls, entry)
			mu.Unlock()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"command_result","command":"`+in.Command+`"}`))
		}
	}))
	defer srv.Close()
	take := func() []string { mu.Lock(); defer mu.Unlock(); out := calls; calls = nil; return out }
	m := NewSoloistManager("ws" + strings.TrimPrefix(srv.URL, "http"))
	client := m.Client().(PlayModeClient)
	ctx := context.Background()
	for mode, want := range map[string][]string{
		"off": {"set_repeat_track off", "set_repeat_context off"},
		"all": {"set_repeat_track off", "set_repeat_context on"},
		"one": {"set_repeat_context off", "set_repeat_track on"},
	} {
		if err := client.SetRepeat(ctx, mode); err != nil {
			t.Fatal(err)
		}
		if got := take(); !slices.Equal(got, want) {
			t.Fatalf("%s: %v", mode, got)
		}
	}
	m.applyEvent(soloistEvent{Type: "options_changed", Options: &soloistOptions{Shuffle: true, Repeat: "track"}})
	if st := m.Status(); !st.ShuffleContext || st.RepeatMode() != "one" {
		t.Fatalf("options not read: %+v", st)
	}
	if err := m.Client().Play(ctx, "spotify:album:b", ""); err != nil {
		t.Fatal(err)
	}
	if got := take(); !slices.Equal(got, []string{"activate", "set_shuffle off", "set_repeat_track off", "set_repeat_context off", "play"}) {
		t.Fatalf("start after shuffled music: %v", got)
	}
}
