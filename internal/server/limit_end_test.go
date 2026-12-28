package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

type endingAudio struct {
	audio.Simulated
	snapshot audio.Snapshot
}

func (e *endingAudio) Snapshot() (audio.Snapshot, error) { return e.snapshot, nil }

func finishAPI(t *testing.T, parental store.ParentalControlSettings) (*API, *endingAudio, func()) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"1.wav", "2.wav", "3.wav"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := library.Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	backend := &endingAudio{snapshot: audio.Snapshot{Position: 5, Duration: 60}}
	player, err := core.New(lib, backend, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { player.Close() })
	parental.Enabled = true
	a := &API{Store: parentalTestSettings(t, parental), Player: player}
	play := func() {
		if err := player.Execute(core.Command{Action: "folder", FolderID: lib.Folders[0].ID}); err != nil {
			t.Fatal(err)
		}
	}
	play()
	return a, backend, play
}

func seen(a *API) {
	id, _ := a.playbackIdentity()
	a.limitEnd.sawPlaying(id, time.Now())
}

// useUp makes the daily limit reached from now on.
func useUp(a *API) {
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.ListeningSeconds[parentalDayKey(time.Now())] = 600
	})
}

func dailyLimit(end string) store.ParentalControlSettings {
	limits := map[string]int{}
	for day := range store.ValidParentalWeekdays {
		limits[day] = 10
	}
	return store.ParentalControlSettings{DailyLimitsEnabled: true, DailyLimitsMinutes: limits, LimitEnd: end}
}

func TestLimitStopsAtOnceByDefault(t *testing.T) {
	a, _, _ := finishAPI(t, dailyLimit(""))
	seen(a)
	useUp(a)
	a.enforceParentalControl(context.Background())
	if state := a.Player.Status().State; state != "paused" {
		t.Fatalf("state %s", state)
	}
}

func TestLimitLetsTitleFinish(t *testing.T) {
	a, b, _ := finishAPI(t, dailyLimit("track"))
	ctx := context.Background()
	seen(a)
	useUp(a)
	a.enforceParentalControl(ctx)
	status := a.parentalStatusAt(time.Now())
	if state := a.Player.Status().State; state != "playing" || !status.Locked || status.Finishing != "track" {
		t.Fatalf("state %s, status %+v", state, status)
	}
	// Nothing new while the title finishes.
	if a.ExecuteTransport(ctx, CommandNext) == nil {
		t.Fatal("next during the lock")
	}
	b.snapshot.Ended = true
	a.Player.Tick()
	if st := a.Player.Status(); st.State != "stopped" || st.Index != 1 {
		t.Fatalf("the next title must not start: %+v", st)
	}
	a.enforceParentalControl(ctx)
	if a.parentalStatusAt(time.Now()).Finishing != "" {
		t.Fatal("still finishing")
	}
}

func TestLimitLetsAlbumFinishForALimitedTime(t *testing.T) {
	settings := dailyLimit("queue")
	settings.LimitEndMaxMinutes = 5
	a, b, _ := finishAPI(t, settings)
	ctx := context.Background()
	seen(a)
	useUp(a)
	a.enforceParentalControl(ctx)
	b.snapshot.Ended = true
	a.Player.Tick()
	b.snapshot.Ended = false
	a.enforceParentalControl(ctx)
	if st := a.Player.Status(); st.State != "playing" || st.Index != 1 {
		t.Fatalf("the album goes on: %+v", st)
	}
	a.limitEnd.mu.Lock()
	a.limitEnd.until = time.Now().Add(-time.Second)
	a.limitEnd.mu.Unlock()
	a.enforceParentalControl(ctx)
	if state := a.Player.Status().State; state != "paused" {
		t.Fatalf("longer than allowed: %s", state)
	}
	// No second chance by pressing play somewhere else.
	_ = a.Player.Execute(core.Command{Action: "play"})
	a.enforceParentalControl(ctx)
	if state := a.Player.Status().State; state != "paused" {
		t.Fatalf("second chance: %s", state)
	}
}

func TestPlaybackStartedDuringLockGetsNoFinish(t *testing.T) {
	a, _, play := finishAPI(t, dailyLimit("queue"))
	useUp(a)
	play()
	a.enforceParentalControl(context.Background())
	if state := a.Player.Status().State; state != "paused" {
		t.Fatalf("state %s", state)
	}
}

func TestQuietNowStopsAFinishingTitle(t *testing.T) {
	a, _, _ := finishAPI(t, dailyLimit("track"))
	ctx := context.Background()
	seen(a)
	useUp(a)
	a.enforceParentalControl(ctx)
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true })
	a.enforceParentalControl(ctx)
	if state := a.Player.Status().State; state != "paused" {
		t.Fatalf("state %s", state)
	}
}

func TestMoreTimeTakesTheEndBack(t *testing.T) {
	a, b, _ := finishAPI(t, dailyLimit("track"))
	ctx := context.Background()
	seen(a)
	useUp(a)
	a.enforceParentalControl(ctx)
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.DailyExtensionMinutes[parentalDayKey(time.Now())] = 30
	})
	a.enforceParentalControl(ctx)
	b.snapshot.Ended = true
	a.Player.Tick()
	if st := a.Player.Status(); st.State != "playing" || st.Index != 1 {
		t.Fatalf("with more time the album goes on: %+v", st)
	}
}

func TestHoldFollowsTitleAndAlbumOfOtherPlayers(t *testing.T) {
	now := time.Now()
	id := nowPlayingIdentity{source: "spotify", track: "t1", album: "a1"}
	next := nowPlayingIdentity{source: "spotify", track: "t2", album: "a1"}
	for mode, wantNext := range map[string]bool{"track": false, "queue": true} {
		var l limitEnd
		l.sawPlaying(id, now)
		if held, started := l.hold(id, true, mode, time.Hour, now); !held || !started {
			t.Fatal("not granted")
		}
		if held, _ := l.hold(id, true, mode, time.Hour, now.Add(time.Minute)); !held {
			t.Fatal("same title")
		}
		if held, _ := l.hold(next, true, mode, time.Hour, now.Add(2*time.Minute)); held != wantNext {
			t.Fatalf("%s: next title held=%v", mode, held)
		}
		other := nowPlayingIdentity{source: "spotify", track: "t9", album: "a9"}
		if held, _ := l.hold(other, true, mode, time.Hour, now.Add(3*time.Minute)); held {
			t.Fatal("another album")
		}
	}
	var gap limitEnd
	gap.sawPlaying(id, now)
	gap.hold(id, true, "queue", time.Hour, now)
	if held, _ := gap.hold(nowPlayingIdentity{source: "spotify"}, false, "queue", time.Hour, now.Add(3*time.Second)); !held {
		t.Fatal("the pause between two titles ends the album")
	}
	if held, _ := gap.hold(next, true, "queue", time.Hour, now.Add(5*time.Second)); !held {
		t.Fatal("next title after the gap")
	}
	if held, _ := gap.hold(next, false, "queue", time.Hour, now.Add(20*time.Second)); held {
		t.Fatal("paused for good")
	}
	var radio limitEnd
	radio.sawPlaying(nowPlayingIdentity{source: "local", live: true}, now)
	if held, _ := radio.hold(nowPlayingIdentity{source: "local", live: true}, true, "queue", time.Hour, now); held {
		t.Fatal("radio has no end")
	}
}

func TestTileLimitLetsTitleFinish(t *testing.T) {
	a, _, _ := finishAPI(t, store.ParentalControlSettings{LimitEnd: "track"})
	// Noon: half an hour later is still the same day of the budget.
	y, m, d := time.Now().Date()
	folder, now := a.Player.Status().FolderID, time.Date(y, m, d, 12, 0, 0, 0, time.Local)
	id := tileQuotaKey("folder", folder)
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.Tiles[id] = store.TileBudget{Kind: "folder", Ref: folder, Title: "Books", Minutes: 1, Day: parentalDayKey(now), Used: 57}
	})
	ctx := context.Background()
	a.accountAndEnforceTiles(ctx, now, 2)
	a.accountAndEnforceTiles(ctx, now.Add(2*time.Second), 2)
	if state := a.Player.Status().State; state != "playing" || a.tileEnd.current() != "track" {
		t.Fatalf("state %s", state)
	}
	a.accountAndEnforceTiles(ctx, now.Add(31*time.Minute), 2)
	if state := a.Player.Status().State; state != "paused" {
		t.Fatalf("after the longest time: %s", state)
	}
}

func TestDayStart(t *testing.T) {
	budgetDayStart.Store(4)
	t.Cleanup(func() { budgetDayStart.Store(0) })
	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 30, 0, 0, time.UTC) } // 2 March is a Monday
	if parentalDayKey(at(3, 3)) != "2026-03-02" || parentalWeekdayKey(at(3, 3)) != "mon" {
		t.Fatal("before four it is still yesterday")
	}
	if parentalDayKey(at(3, 4)) != "2026-03-03" || parentalWeekdayKey(at(3, 4)) != "tue" {
		t.Fatal("the new day")
	}
	// Quiet times follow the calendar.
	windows := []store.ParentalQuietWindow{{Name: "night", Enabled: true, Weekdays: []string{"tue"}, Start: "01:00", End: "05:00"}}
	settings := store.ParentalControlSettings{Enabled: true, QuietWindows: windows}
	if effectiveParentalQuietWindow(settings, store.ParentalRuntimeState{}, at(3, 3)) != "night" {
		t.Fatal("a quiet time on Tuesday morning belongs to Tuesday")
	}
}

type modeClient struct {
	fakeSpotifyClient
	shuffle []bool
	repeat  []string
}

func (m *modeClient) SetShuffle(_ context.Context, on bool) error {
	m.shuffle = append(m.shuffle, on)
	return nil
}
func (m *modeClient) SetRepeat(_ context.Context, mode string) error {
	m.repeat = append(m.repeat, mode)
	return nil
}

func TestSpotifyPlayModesOnlyForMusic(t *testing.T) {
	ctx, client := context.Background(), &modeClient{}
	music := spotify.Status{Connected: true, Track: &spotify.Track{URI: "spotify:track:1"}}
	if err := setSpotifyShuffle(ctx, client, music, true); err != nil || len(client.shuffle) != 1 {
		t.Fatal(err)
	}
	if err := setSpotifyRepeat(ctx, client, music, nextRepeat(music.RepeatMode())); err != nil || client.repeat[0] != "all" {
		t.Fatal(err, client.repeat)
	}
	episode := spotify.Status{Connected: true, Track: &spotify.Track{URI: "spotify:episode:1"}}
	if setSpotifyShuffle(ctx, client, episode, true) == nil || setSpotifyRepeat(ctx, client, episode, "all") == nil {
		t.Fatal("offered for spoken word")
	}
	if setSpotifyShuffle(ctx, &fakeSpotifyClient{}, music, true) == nil {
		t.Fatal("a client without modes")
	}
}

func TestNothingElseFinishesOnAnotherTitlesTime(t *testing.T) {
	now := time.Now()
	allowed := nowPlayingIdentity{source: "spotify", track: "b", album: "b"}
	usedUp := nowPlayingIdentity{source: "spotify", track: "a", album: "a"}
	for _, mode := range []string{"track", "queue"} {
		var l limitEnd
		l.sawPlaying(allowed, now)
		if held, _ := l.hold(usedUp, true, mode, time.Hour, now); held {
			t.Fatalf("%s: a used up tile plays on after another title", mode)
		}
	}
	episode := nowPlayingIdentity{source: "spotify", track: "e1", album: "show", episode: true}
	following := nowPlayingIdentity{source: "spotify", track: "e2", album: "show", episode: true}
	var l limitEnd
	l.sawPlaying(episode, now)
	if held, _ := l.hold(episode, true, "queue", time.Hour, now); !held {
		t.Fatal("an episode may finish")
	}
	if held, _ := l.hold(following, true, "queue", time.Hour, now.Add(time.Second)); held {
		t.Fatal("the next episode started")
	}
}

func allDay() []store.ParentalQuietWindow {
	days := []string{}
	for day := range store.ValidParentalWeekdays {
		days = append(days, day)
	}
	return []store.ParentalQuietWindow{{Name: "all day", Enabled: true, Weekdays: days, Start: "00:00", End: "23:59"}, {Name: "last minute", Enabled: true, Weekdays: days, Start: "23:59", End: "00:00"}}
}

func setWindows(t *testing.T, a *API, windows []store.ParentalQuietWindow) {
	t.Helper()
	settings, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.ParentalControl.QuietWindows = windows
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
}

func TestStricterLimitWins(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name             string
		daily, quiet     string
		first            string
		sleep            bool
		want, wantFinish string
	}{
		{"quiet time during the daily limit's end", "queue", "", "daily", false, "paused", ""},
		{"daily limit during a quiet time's end", "", "queue", "quiet", false, "paused", ""},
		{"title beats album", "track", "queue", "quiet", false, "playing", "track"},
		{"sleep timer", "queue", "queue", "daily", true, "paused", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			settings := dailyLimit(tt.daily)
			settings.QuietEnd = tt.quiet
			a, _, _ := finishAPI(t, settings)
			seen(a)
			if tt.first == "daily" {
				useUp(a)
			} else {
				setWindows(t, a, allDay())
			}
			a.enforceParentalControl(ctx)
			if state := a.Player.Status().State; state != "playing" {
				t.Fatalf("first limit: %s", state)
			}
			switch {
			case tt.sleep:
				a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
					r.SleepTimerEndsAt = time.Now().Add(-time.Second).Format(time.RFC3339)
				})
			case tt.first == "daily":
				setWindows(t, a, allDay())
			default:
				useUp(a)
			}
			a.enforceParentalControl(ctx)
			if state, finish := a.Player.Status().State, a.limitEnd.current(); state != tt.want || finish != tt.wantFinish {
				t.Fatalf("state %s, finishing %q", state, finish)
			}
		})
	}
}

func TestProfileLimitLetsTitleFinish(t *testing.T) {
	a, _, _ := finishAPI(t, store.ParentalControlSettings{LimitEnd: "track"})
	seen(a)
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		now := time.Now()
		r.Profiles["kid"] = store.ParentalProfile{Name: "Kid", ListeningLimits: map[string]int{parentalWeekdayKey(now): 1}, ListeningSeconds: map[string]int64{parentalDayKey(now): 60}}
		r.ActiveProfile = "kid"
	})
	a.enforceParentalControl(context.Background())
	if state := a.Player.Status().State; state != "playing" || a.limitEnd.current() != "track" {
		t.Fatalf("state %s", state)
	}
}

func TestSpotifyPauseDuringLock(t *testing.T) {
	a, _, _ := finishAPI(t, dailyLimit("track"))
	a.Spotify = &fakeSpotifyManager{client: &fakeSpotifyClient{}, status: spotify.Status{Connected: true, Track: &spotify.Track{URI: "spotify:track:1"}}}
	useUp(a)
	mux := http.NewServeMux()
	a.registerSpotifyRoutes(mux)
	for action, want := range map[string]int{"pause": 200, "volume": 200, "seek": 200, "play": 403, "resume": 403, "next": 403, "previous": 403, "shuffle": 403, "repeat": 403} {
		r := httptest.NewRequest(http.MethodPost, "/api/spotify/command", strings.NewReader(`{"action":"`+action+`","value":10,"mode":"all"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		if !a.parentalRequestAllowed(w, r) {
			t.Fatalf("%s: rejected before the route", action)
		}
		mux.ServeHTTP(w, r)
		if ok := w.Code < 300; ok != (want == 200) || !ok && w.Code != want {
			t.Errorf("%s: %d %s", action, w.Code, w.Body)
		}
	}
}
