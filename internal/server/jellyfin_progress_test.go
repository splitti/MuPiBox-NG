package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/library"
)

func jellyfinStatus(id string, state string, position, duration float64, session uint64) core.Status {
	return core.Status{State: state, Index: 0, Position: position, Duration: duration, PlaybackSession: session,
		Queue: []library.Track{{ID: "jellyfin:" + id, Provider: "jellyfin"}}}
}

func TestJellyfinReporterFollowsThePlayer(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	take := func(r *jellyfinReporter) []string {
		out := []string{}
		for _, report := range r.waiting {
			out = append(out, fmt.Sprintf("%s:%d:%t", report.itemID, report.positionMS, report.played))
		}
		r.waiting = nil
		return out
	}
	expect := func(r *jellyfinReporter, step string, want ...string) {
		t.Helper()
		if got := take(r); !reflect.DeepEqual(got, append([]string{}, want...)) {
			t.Fatalf("%s: reported %v, want %v", step, got, want)
		}
	}
	r := &jellyfinReporter{}
	r.observe(jellyfinStatus("a", "playing", 10, 1000, 1), now)
	expect(r, "the first five percent")
	r.observe(jellyfinStatus("a", "playing", 60, 1000, 1), now)
	expect(r, "after the first step", "a:60000:false")
	r.observe(jellyfinStatus("a", "playing", 75, 1000, 1), now)
	expect(r, "between two steps")
	r.observe(jellyfinStatus("a", "paused", 80, 1000, 1), now)
	expect(r, "pause", "a:80000:false")
	r.observe(jellyfinStatus("a", "paused", 80, 1000, 1), now)
	expect(r, "still paused")
	r.observe(jellyfinStatus("a", "playing", 950, 1000, 1), now)
	expect(r, "near the end", "a:0:true")
	r.observe(jellyfinStatus("b", "playing", 1, 1000, 1), now)
	expect(r, "next title, the last one is already played")
	r.observe(jellyfinStatus("b", "playing", 90, 1000, 1), now)
	r.observe(jellyfinStatus("b", "playing", 100, 1000, 1), now)
	take(r)
	r.observe(core.Status{State: "stopped", Index: -1}, now)
	expect(r, "stop reports the last place", "b:100000:false")
	r.observe(core.Status{State: "playing", Index: 0, Position: 500, Duration: 1000,
		Queue: []library.Track{{ID: "x", Provider: "local"}}}, now)
	expect(r, "titles of the box itself are never reported")
	// A song has no position in Jellyfin, but it counts as played.
	r.observe(jellyfinStatus("lied", "playing", 100, 200, 2), now)
	expect(r, "a song in the middle")
	r.observe(jellyfinStatus("lied", "playing", 190, 200, 2), now)
	expect(r, "a song near its end", "lied:0:true")
}

func TestJellyfinReportsReachTheAccountLater(t *testing.T) {
	var mu sync.Mutex
	calls, down := []string{}, true
	jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		// Jellyfin 12 only reads this header.
		if !strings.Contains(r.Header.Get("Authorization"), `Token="jf-token"`) {
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/Users/Me" {
			_, _ = io.WriteString(w, `{"Id":"user-1","Name":"Sample"}`)
			return
		}
		if down {
			http.Error(w, "away", http.StatusServiceUnavailable)
			return
		}
		var body struct {
			Ticks int64  `json:"PlaybackPositionTicks"`
			Heard string `json:"LastPlayedDate"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, strings.TrimSpace(fmt.Sprintf("%s %s %s %d %s", r.Method, r.URL.Path, r.URL.RawQuery, body.Ticks, body.Heard)))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer jelly.Close()
	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "jellyfin", jelly.URL, "jf-token")
	if api.jellyfinShares() {
		t.Fatal("sharing must be off by default")
	}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	r := &jellyfinReporter{}
	r.add(jellyfinReport{itemID: "a", positionMS: 60_000, at: now})
	r.add(jellyfinReport{itemID: "a", positionMS: 90_000, at: now})
	r.add(jellyfinReport{itemID: "b", played: true, at: now})
	r.send(context.Background(), api, now)
	if len(r.waiting) != 2 || r.delay != jellyfinRetryMin {
		t.Fatalf("after a failure: %+v", r)
	}
	mu.Lock()
	down = false
	mu.Unlock()
	r.send(context.Background(), api, now.Add(time.Second))
	if len(calls) != 0 {
		t.Fatal("asked again at once")
	}
	r.send(context.Background(), api, now.Add(time.Hour))
	want := []string{"POST /UserItems/a/UserData userId=user-1 900000000 2026-12-30T12:00:00Z",
		"POST /UserPlayedItems/b userId=user-1&datePlayed=2026-12-30T12%3A00%3A00Z 0"}
	if !reflect.DeepEqual(calls, want) || len(r.waiting) != 0 {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestJellyfinAccountStart(t *testing.T) {
	box := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	later := box.Add(time.Hour)
	for name, test := range map[string]struct {
		children []spotifyChild
		index    int
		startMS  int64
		ok       bool
	}{
		"never heard":           {children: []spotifyChild{{}, {}}},
		"begun on a phone":      {children: []spotifyChild{{}, {heardMS: 70_000, heardAt: later}}, index: 1, startMS: 70_000, ok: true},
		"finished on a phone":   {children: []spotifyChild{{heardAll: true, heardAt: later}, {}}, index: 1, ok: true},
		"the last one finished": {children: []spotifyChild{{}, {heardAll: true, heardAt: later}}, index: 0, ok: true},
		"the box is newer":      {children: []spotifyChild{{heardMS: 70_000, heardAt: box.Add(-time.Hour)}, {}}},
		"only its own report":   {children: []spotifyChild{{heardMS: 70_000, heardAt: box.Add(5 * time.Second)}, {}}},
	} {
		index, startMS, ok := jellyfinAccountStart(test.children, box)
		if ok != test.ok || ok && (index != test.index || startMS != test.startMS) {
			t.Errorf("%s: %d %d %t", name, index, startMS, ok)
		}
	}
}

func TestJellyfinAudioIsNotCutAndCanBeSmall(t *testing.T) {
	asked := make(chan string, 4)
	jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), `Token="jf-token"`) {
			http.Error(w, "sign in", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/Users/Me" {
			_, _ = io.WriteString(w, `{"Id":"user-1","Name":"Sample"}`)
			return
		}
		asked <- r.URL.Path + "?" + r.URL.RawQuery
		_, _ = io.WriteString(w, "ton")
	}))
	defer jelly.Close()
	if jellyfinStreamClient.Timeout != 0 {
		t.Fatal("a limit for the whole answer cuts every long title")
	}
	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "jellyfin", jelly.URL, "jf-token")
	play := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		api.proxyJellyfinAudio(w, httptest.NewRequest(http.MethodGet, "/", nil), "t1")
		if w.Code != http.StatusOK || w.Body.String() != "ton" {
			t.Fatalf("audio = %d %q", w.Code, w.Body.String())
		}
		return <-asked
	}
	if got := play(); got != "/Audio/t1/stream?static=true" {
		t.Fatalf("original = %s", got)
	}
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Providers.Jellyfin.SmallStream = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := play(); !strings.HasPrefix(got, "/Audio/t1/universal?") || !strings.Contains(got, "audioBitRate=192000") || !strings.Contains(got, "userId=user-1") {
		t.Fatalf("small = %s", got)
	}
}

func TestJellyfinItemWithoutDates(t *testing.T) {
	for _, date := range []string{`null`, `""`, `"gestern"`, `"2026-12-30T12:00:00.1234567Z"`} {
		var item jellyfinItem
		if err := json.Unmarshal([]byte(`{"Id":"a","UserData":{"Played":true,"LastPlayedDate":`+date+`}}`), &item); err != nil {
			t.Errorf("%s: %v", date, err)
		}
		if got := !jellyfinDate(item.UserData.LastPlayedDate).IsZero(); got != strings.Contains(date, "2026") {
			t.Errorf("%s: date read = %t", date, got)
		}
	}
}
