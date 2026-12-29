package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/gpio"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func inputAPI(t *testing.T, inputs store.InputSettings) (*API, *gpio.SimulatedBackend) {
	t.Helper()
	a, _, _ := finishAPI(t, store.ParentalControlSettings{})
	backend := &gpio.SimulatedBackend{}
	a.GPIOBackend = backend
	if err := a.Store.SaveInputSettings(inputs); err != nil {
		t.Fatal(err)
	}
	if err := a.StartInputs(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.StopInputs)
	return a, backend
}

func press(line *gpio.SimulatedLine, held time.Duration) {
	line.Inject(gpio.Edge{Pressed: true, At: time.Now()})
	time.Sleep(held)
	line.Inject(gpio.Edge{At: time.Now()})
}

func TestFreeButtonShortAndLong(t *testing.T) {
	a, b := inputAPI(t, store.InputSettings{Keys: []store.InputKey{{Pin: 5, HoldMS: 500, Short: store.InputAction{Do: "next"}, Long: store.InputAction{Do: "restart"}}, {Pin: 6}}})
	if n := len(b.Lines()); n != 1 {
		t.Fatalf("%d lines open; one without an action stays free", n)
	}
	press(b.Lines()[0], 60*time.Millisecond)
	waitFor(t, "next title", 2*time.Second, func() bool { return a.Player.Status().Index == 1 })
	press(b.Lines()[0], 700*time.Millisecond)
	waitFor(t, "from the beginning", 2*time.Second, func() bool { st := a.Player.Status(); return st.Index == 0 && st.State == "playing" })
}

func TestInputActions(t *testing.T) {
	a, _ := inputAPI(t, store.InputSettings{})
	run := func(act store.InputAction) {
		t.Helper()
		if err := a.runInputAction(act, "test"); err != nil {
			t.Fatalf("%s: %v", act.Do, err)
		}
	}
	before := a.Player.Status().Volume
	if a.Player.Status().MaxVolume != 60 {
		t.Fatal(a.Player.Status().MaxVolume)
	}
	_ = a.Player.Execute(core.Command{Action: "volume", Value: 20})
	run(store.InputAction{Do: "volume_up", Step: 10})
	if v := a.Player.Status().Volume; v != 26 {
		t.Fatalf("volume %d (before %d)", v, before)
	}
	_ = a.Player.Execute(core.Command{Action: "volume", Value: 59})
	run(store.InputAction{Do: "volume_up", Step: 10})
	if v := a.Player.Status().Volume; v != 60 {
		t.Fatalf("above the maximum: %d", v)
	}
	run(store.InputAction{Do: "shuffle"})
	if !a.Player.Status().Shuffle {
		t.Fatal("shuffle")
	}
	run(store.InputAction{Do: "stop"})
	if a.Player.Status().State != "stopped" {
		t.Fatal(a.Player.Status().State)
	}
	run(store.InputAction{Do: "show_address"})
	if m := a.currentUIMessage(); m == nil || m.Kind != "address" {
		t.Fatalf("%+v", m)
	}
	if a.runInputAction(store.InputAction{Do: "reboot"}, "test") == nil {
		t.Fatal("unknown action")
	}
}

func TestInputActionsKeepTheLock(t *testing.T) {
	a, _ := inputAPI(t, store.InputSettings{})
	folder := a.Player.Status().FolderID
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true })
	settings, _, _ := a.Store.LoadBoxSettings()
	settings.ParentalControl.Enabled = true
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	for _, act := range []store.InputAction{{Do: "restart"}, {Do: "next"}, {Do: "forward"}, {Do: "play", TargetType: "local-folder", Target: folder}} {
		if a.runInputAction(act, "test") == nil {
			t.Errorf("%s during quiet time", act.Do)
		}
	}
	if err := a.runInputAction(store.InputAction{Do: "stop"}, "test"); err != nil {
		t.Fatal(err)
	}
}

func TestSpotifyRestartWithoutAlbumGoesToTheStart(t *testing.T) {
	a, _ := inputAPI(t, store.InputSettings{})
	_ = a.Player.Execute(core.Command{Action: "stop"})
	a.Spotify = &fakeSpotifyManager{client: &fakeSpotifyClient{}, status: spotify.Status{Connected: true, ContextURI: "spotify:artist:1", Track: &spotify.Track{URI: "spotify:track:1", PositionMS: 9000, DurationMS: 60000}}}
	for _, do := range []string{"restart", "forward", "rewind", "stop"} {
		if err := a.runInputAction(store.InputAction{Do: do}, "test"); err != nil {
			t.Fatalf("%s: %v", do, err)
		}
	}
}

func TestDialSelectsTitles(t *testing.T) {
	d := &inputDial{settings: store.InputDial{Right: store.InputAction{Do: "volume_up"}, Left: store.InputAction{Do: "volume_down"}}}
	now := time.Now()
	check := func(step int, at time.Duration, want string) {
		t.Helper()
		if got := d.turn(step, now.Add(at)).Do; got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
	check(1, 0, "volume_up")
	d.toggle(now)
	check(1, 9*time.Second, "next")
	check(-1, 18*time.Second, "previous") // every turn starts the time again
	check(-1, 29*time.Second, "volume_down")
	d.toggle(now.Add(30 * time.Second))
	d.toggle(now.Add(31 * time.Second))
	check(1, 32*time.Second, "volume_up")
}

func TestProfileButton(t *testing.T) {
	a, b := inputAPI(t, store.InputSettings{Profiles: []store.ProfileKey{{Profile: "p111111", Pin: 5}, {Profile: "p222222", Pin: 6, AskPIN: true}}})
	hash, err := hashAdminPassword("profile-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.Profiles["p111111"] = store.ParentalProfile{Name: "One", PINHash: hash}
		r.Profiles["p222222"] = store.ParentalProfile{Name: "Two", PINHash: hash}
	})
	press(b.Lines()[0], 60*time.Millisecond)
	waitFor(t, "switched at once", 2*time.Second, func() bool { return a.touchProfileState().Active == "p111111" })
	if a.verifyTouchProfile("p222222", "1234", time.Now()) == nil {
		t.Fatal("switching on the display is off")
	}
	press(b.Lines()[1], 60*time.Millisecond)
	waitFor(t, "PIN asked", 2*time.Second, func() bool { return a.touchProfileState().Asked != nil })
	st := a.touchProfileState()
	if st.Active != "p111111" || st.Asked.ID != "p222222" || !st.Asked.PINRequired {
		t.Fatalf("%+v", st)
	}
	now := time.Now()
	if a.verifyTouchProfile("p222222", "9999", now) == nil || a.verifyTouchProfile("p111111", "1234", now) == nil {
		t.Fatal("wrong PIN or another profile")
	}
	if err := a.verifyTouchProfile("p222222", "1234", now); err != nil {
		t.Fatal(err)
	}
	if a.verifyTouchProfile("p222222", "1234", now.Add(2*time.Minute)) == nil {
		t.Fatal("asked too long ago")
	}
}

func TestInputPinConflicts(t *testing.T) {
	a, _ := inputAPI(t, store.InputSettings{Keys: []store.InputKey{{Name: "Fan", Pin: 5}}})
	box, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	next := box
	next.Fan.Enabled, next.Fan.Pin = true, 5
	if a.checkInputPins(box, next) == nil {
		t.Fatal("the fan took the line of a button")
	}
	if err := a.checkInputPins(next, next); err != nil {
		t.Fatalf("an old conflict blocks other settings: %v", err)
	}
	if err := a.checkInputPins(box, box); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.SaveBoxSettings(next); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerInputRoutes(mux)
	put := func(body string) int {
		r := httptest.NewRequest(http.MethodPut, "/api/admin/inputs", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	for body, want := range map[string]int{
		`{"keys":[{"pin":5}]}`:                         409,
		`{"keys":[{"pin":99}]}`:                        400,
		`{"profiles":[{"profile":"p999999","pin":7}]}`: 400,
		`{"keys":[{"pin":22,"short":{"do":"next"}}]}`:  200,
	} {
		if got := put(body); got != want {
			t.Errorf("%s: %d", body, got)
		}
	}
}

func TestBootConfigurationTakesGPIOLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=spi=on\ndtoverlay=max98357a\ndtoverlay=gpio-poweroff,gpiopin=4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := bootGPIOConfigPath
	bootGPIOConfigPath = func() string { return path }
	t.Cleanup(func() { bootGPIOConfigPath = old })

	for pin, taken := range map[int]bool{4: true, 9: true, 18: true, 22: false} {
		users := gpioUsers{inputs: store.InputSettings{Keys: []store.InputKey{{Pin: pin}}}}
		if got := inputPinConflicts(store.BoxSettings{}, users)[pin] != ""; got != taken {
			t.Errorf("button on GPIO %d taken = %v", pin, got)
		}
		var box store.BoxSettings
		box.Buttons.HeadphoneDetect.Pin = pin
		if got := (&API{}).checkHeadphoneContact(box) != nil; got != taken {
			t.Errorf("headphone contact on GPIO %d refused = %v", pin, got)
		}
	}
}

// A contact on a line that something else is set up to use went on working
// before the check saw it. It must not go dead with an update.
func TestHeadphoneContactStartsDespiteAnOldConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	if err := os.WriteFile(path, []byte("dtparam=spi=on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := bootGPIOConfigPath
	bootGPIOConfigPath = func() string { return path }
	t.Cleanup(func() { bootGPIOConfigPath = old })
	backend := &gpio.SimulatedBackend{}
	a := &API{GPIOBackend: backend}
	var box store.BoxSettings
	box.Buttons.HeadphoneDetect = store.GPIOButtonPin{Pin: 7, DebounceMS: 50}
	if a.checkHeadphoneContact(box) == nil {
		t.Fatal("no conflict to start with")
	}
	_ = a.StartHeadphoneDetector(box) // the simulated line has no level to read
	if len(backend.Lines()) != 1 {
		t.Fatal("the contact was not even tried")
	}
	a.StopHeadphoneDetector()
}
