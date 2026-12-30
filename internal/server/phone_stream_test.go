package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/core"
	"mupibox/internal/store"
)

const testPhone = "02:00:00:00:00:01"

// phoneTools puts stand-ins for the Bluetooth and audio programs in PATH.
type phoneTools struct {
	t    *testing.T
	dir  string
	turn int
}

func newPhoneTools(t *testing.T) *phoneTools {
	t.Helper()
	// Not t.TempDir: a stand-in still finishing may write while the test cleans
	// up, which must not fail it.
	dir, err := os.MkdirTemp("", "phonetools")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 100 {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Log("left behind:", dir)
	})
	p := &phoneTools{t: t, dir: dir}
	for name, script := range map[string]string{
		"busctl":       `case "$*" in *GetManagedObjects*) cat objects;; *) echo "busctl $*" >>log;; esac`,
		"dbus-monitor": `exec tail -n0 -s0.02 -F kick`,
		"bluetoothctl": "echo 'Agent registered'; read x; echo 'Default agent request successful'; exec cat",
		"pw-loopback":  `echo open >>log; exec sleep 600`,
		"pw-dump":      `cat graph`,
		"wpctl":        `echo "wpctl $*" >>log`,
		"pw-link":      `echo "pw-link $*" >>log`,
	} {
		if err := os.WriteFile(filepath.Join(p.dir, name), []byte("#!/bin/sh\ncd "+p.dir+"\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p.write("log", "")
	p.write("kick", "")
	node := func(id int, name string) string {
		return fmt.Sprintf(`{"id":%d,"type":"PipeWire:Interface:Node","info":{"props":{"node.name":%q}}}`, id, name)
	}
	port := func(id, node int, direction, channel string) string {
		return fmt.Sprintf(`{"id":%d,"type":"PipeWire:Interface:Port","info":{"direction":%q,"props":{"node.id":%d,"audio.channel":%q}}}`, id, direction, node, channel)
	}
	p.write("graph", "["+strings.Join([]string{node(10, "bluez_input.02_00_00_00_00_01.2"), port(11, 10, "output", "FL"), port(12, 10, "output", "FR"),
		node(20, "mupibox_phone_in"), port(21, 20, "input", "FL"), port(22, 20, "input", "FR"), node(30, "mupibox_phone_stream")}, ",")+"]")
	p.phone(true, "idle", "paused")
	t.Setenv("PATH", p.dir+":"+os.Getenv("PATH"))
	return p
}

func (p *phoneTools) write(name, text string) {
	p.t.Helper()
	// Renamed into place: a reader never sees half of it.
	if name != "kick" && name != "log" {
		if err := os.WriteFile(filepath.Join(p.dir, name+".new"), []byte(text), 0o644); err != nil {
			p.t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(p.dir, name+".new"), filepath.Join(p.dir, name)); err != nil {
			p.t.Fatal(err)
		}
		return
	}
	f, err := os.OpenFile(filepath.Join(p.dir, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		p.t.Fatal(err)
	}
	defer f.Close()
	_, _ = f.WriteString(text)
}

func (p *phoneTools) phone(paired bool, transport, status string) {
	p.t.Helper()
	v := func(value any) map[string]any { return map[string]any{"data": value} }
	const adapter = "/org/bluez/hci0"
	path := adapter + "/dev_02_00_00_00_00_01"
	objects := map[string]any{
		adapter: map[string]any{"org.bluez.Adapter1": map[string]any{"Powered": v(true)}},
		path: map[string]any{"org.bluez.Device1": map[string]any{"Address": v(testPhone), "Alias": v("Phone"), "Paired": v(paired), "Connected": v(paired),
			"ServicesResolved": v(true), "UUIDs": v([]string{"0000110a-0000-1000-8000-00805f9b34fb"})}},
		path + "/fd0":     map[string]any{"org.bluez.MediaTransport1": map[string]any{"UUID": v("0000110b-0000"), "State": v(transport)}},
		path + "/player0": map[string]any{"org.bluez.MediaPlayer1": map[string]any{"Status": v(status), "Track": v(map[string]any{"Title": v("Song")})}},
	}
	raw, err := json.Marshal(map[string]any{"data": []any{objects}})
	if err != nil {
		p.t.Fatal(err)
	}
	p.write("objects", string(raw))
	p.turn++
	p.write("kick", fmt.Sprintln("signal", p.turn))
}

func (p *phoneTools) count(part string) int {
	raw, _ := os.ReadFile(filepath.Join(p.dir, "log"))
	return strings.Count(string(raw), part)
}

func phoneAPI(t *testing.T, parental store.ParentalControlSettings) (*API, *phoneTools) {
	t.Helper()
	tools := newPhoneTools(t)
	a, _, _ := finishAPI(t, parental)
	startPhone(t, a)
	return a, tools
}

func startPhone(t *testing.T, a *API) {
	t.Helper()
	if _, err := a.Store.ChangePhoneStream(func(v *store.PhoneStreamSettings) {
		v.Enabled, v.Phones = true, []store.PhoneDevice{{Address: testPhone, Name: "Phone"}}
	}); err != nil {
		t.Fatal(err)
	}
	if err := a.StartPhoneStream(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.phoneStream().Stop)
	waitFor(t, "the phone", 5*time.Second, func() bool { return a.phoneStream().Status().Connected })
}

func (p *phoneTools) play(a *API) {
	p.t.Helper()
	links := p.count("pw-link")
	p.phone(true, "pending", "playing")
	waitFor(p.t, "the phone to be heard", 5*time.Second, func() bool { return p.count("pw-link") == links+2 && a.nowPlaying().Source == phoneProvider })
	// Once somebody listens, BlueZ reports the transport as active. A phone that
	// kept waiting would be connected anew after waitingGrace, and rightly so.
	p.phone(true, "active", "playing")
}

func TestPhonePausesTheBoxAndTheBoxThePhone(t *testing.T) {
	a, tools := phoneAPI(t, store.ParentalControlSettings{})
	if a.Player.Status().State != "playing" || a.nowPlaying().Source != "local" {
		t.Fatal("the box should play first")
	}
	tools.play(a)
	if a.Player.Status().State != "paused" {
		t.Fatal("the box plays on")
	}
	now := a.nowPlaying()
	if now.State != "playing" || now.Title != "Song" || !now.Live || !a.parentalPlaybackActive() || !a.idleAudioSessionActive() {
		t.Fatalf("%+v", now)
	}
	// The volume keys of the box, up to its limit.
	for range 30 {
		if err := a.ExecuteTransport(context.Background(), CommandVolumeUp); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the volume limit", 3*time.Second, func() bool { return tools.count("wpctl set-volume 30 0.60") == 1 })
	if err := a.ExecuteTransport(context.Background(), CommandNext); err != nil || tools.count("MediaPlayer1 Next") != 1 {
		t.Fatal("next did not reach the phone", err)
	}
	if err := a.Player.Execute(core.Command{Action: "play"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the box to take over", 3*time.Second, func() bool { return a.nowPlaying().Source == "local" && tools.count("MediaPlayer1 Pause") == 1 })
	time.Sleep(700 * time.Millisecond)
	if a.Player.Status().State != "playing" || a.phoneStream().Playing() {
		t.Fatal("the phone took over again")
	}
}

func TestPhoneObeysTheParents(t *testing.T) {
	a, tools := phoneAPI(t, store.ParentalControlSettings{BlockedProviders: []string{phoneProvider}})
	tools.phone(true, "pending", "playing")
	waitFor(t, "the refusal", 5*time.Second, func() bool { return a.phoneStream().Status().Refused && tools.count("MediaPlayer1 Pause") == 1 })
	if tools.count("open") != 0 || a.Player.Status().State != "playing" {
		t.Fatal("a blocked phone was heard or stopped the box")
	}
	settings, _, _ := a.Store.LoadBoxSettings()
	settings.ParentalControl.BlockedProviders = nil
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	tools.phone(true, "idle", "paused")
	time.Sleep(500 * time.Millisecond)
	tools.play(a)
	settings, _, _ = a.Store.LoadBoxSettings()
	settings.ParentalControl.BlockedProviders = []string{phoneProvider}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	a.enforceParentalControl(context.Background())
	if a.phoneStream().Playing() || a.nowPlaying().Source == phoneProvider {
		t.Fatal("still heard after it was blocked")
	}
	if err := a.controlPhone(context.Background(), CommandForward); err == nil {
		t.Fatal("a phone cannot be wound")
	}
}

func TestPhoneYieldsToAlarmProfileAndStandby(t *testing.T) {
	a, tools := phoneAPI(t, store.ParentalControlSettings{})
	tools.play(a)
	a.pauseForAlarm(context.Background())
	if a.phoneStream().Playing() {
		t.Fatal("louder than the alarm")
	}
	tools.phone(true, "idle", "paused")
	time.Sleep(500 * time.Millisecond)
	a.alarms.mu.Lock()
	a.alarms.loaded, a.alarms.state.Ringing = true, "a"
	a.alarms.mu.Unlock()
	if err := (phoneHost{a}).Claim(context.Background()); err == nil {
		t.Fatal("a phone ends the alarm")
	}
	a.alarms.mu.Lock()
	a.alarms.state.Ringing = ""
	a.alarms.mu.Unlock()
	tools.play(a)
	if err := a.pauseBeforeProfileSwitch(context.Background(), "another"); err != nil || a.phoneStream().Playing() {
		t.Fatal("plays on for the next child", err)
	}
}

func TestPhoneWaitsForAnnouncement(t *testing.T) {
	a, tools := phoneAPI(t, store.ParentalControlSettings{})
	tools.play(a)
	interruption := a.interruptPlaybackForTTS()
	if a.phoneStream().Playing() || a.nowPlaying().State != "paused" {
		t.Fatal("the phone talks over the announcement")
	}
	tools.phone(true, "idle", "paused")
	interruption.resumeAfter(0)
	if tools.count("MediaPlayer1 Play") != 1 {
		t.Fatal("the phone does not go on")
	}
}

func TestPhoneInStandby(t *testing.T) {
	tools := newPhoneTools(t)
	a, _ := standbyTestAPI(t, nil)
	startPhone(t, a)
	tools.play(a)
	if err := a.EnterStandby("test"); err != nil {
		t.Fatal(err)
	}
	if a.phoneStream().Playing() {
		t.Fatal("plays on in standby")
	}
	if err := (phoneHost{a}).Claim(context.Background()); err == nil {
		t.Fatal("a phone plays in standby")
	}
	if err := a.ExitStandby("test"); err != nil {
		t.Fatal(err)
	}
	if err := (phoneHost{a}).Claim(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPhoneAdministration(t *testing.T) {
	tools := newPhoneTools(t)
	tools.phone(false, "idle", "")
	a, _, _ := finishAPI(t, store.ParentalControlSettings{})
	a.Connectivity = &connectivity.Manager{}
	t.Cleanup(func() { a.phoneStream().Stop() })
	mux := http.NewServeMux()
	a.registerPhoneRoutes(mux)
	call := func(method, path, body string, want int) phoneAdminState {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		var state phoneAdminState
		_ = json.Unmarshal(w.Body.Bytes(), &state)
		return state
	}
	if s := call("GET", "/api/admin/phone", "", 200); s.Enabled || s.PairMinutes != 2 || len(s.Phones) != 0 {
		t.Fatalf("%+v", s)
	}
	call("PUT", "/api/admin/phone", `{"enabled":true}`, 409) // Bluetooth is off
	settings, _, _ := a.Store.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/admin/phone/pairing", "", 409) // the phone stream is off
	call("PUT", "/api/admin/phone", `{"pair_minutes":60}`, 400)
	if s := call("PUT", "/api/admin/phone", `{"enabled":true,"pair_minutes":5}`, 200); !s.Enabled || s.PairMinutes != 5 {
		t.Fatalf("%+v", s)
	}
	if s := call("POST", "/api/admin/phone/pairing", "", 200); s.Status.PairingSeconds < 295 {
		t.Fatalf("%+v", s)
	}
	tools.phone(true, "idle", "paused")
	waitFor(t, "the pairing", 5*time.Second, func() bool { return len(call("GET", "/api/admin/phone", "", 200).Phones) == 1 })
	call("DELETE", "/api/admin/phone/pairing", "", 200)
	if tools.count("Trusted b true") != 1 || tools.count("Discoverable b false") != 1 {
		t.Fatal("not trusted or still visible")
	}
	if w := httptest.NewRecorder(); true {
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/phone", nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), testPhone) {
			t.Fatalf("the display gets the address: %s", w.Body)
		}
	}
	call("DELETE", "/api/admin/phone/phones/02:00:00:00:00:09", "", 404)
	call("DELETE", "/api/admin/phone/phones/x", "", 400)
	if s := call("DELETE", "/api/admin/phone/phones/02:00:00:00:00:01", "", 200); len(s.Phones) != 0 || s.Status.Connected {
		t.Fatalf("%+v", s)
	}
	if tools.count("RemoveDevice o /org/bluez/hci0/dev_02_00_00_00_00_01") != 1 {
		t.Fatal("not unpaired")
	}
	call("PUT", "/api/admin/phone", `{"enabled":false}`, 200)
}

func TestPhonePairButton(t *testing.T) {
	a, tools := phoneAPI(t, store.ParentalControlSettings{})
	if err := a.runInputAction(store.InputAction{Do: "phone_pair"}, "button"); err != nil {
		t.Fatal(err)
	}
	if a.phoneStream().Status().PairingSeconds < 100 || tools.count("Discoverable b true") != 1 {
		t.Fatal("not visible")
	}
}
