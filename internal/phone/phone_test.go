package phone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	phoneA = "02:00:00:00:00:01"
	phoneB = "02:00:00:00:00:02"
)

// ---- a box, a BlueZ and an audio graph without hardware ----

type fakeDevice struct {
	address, transport, status, icon string
	paired, connected, resolved      bool
	uuids                            []string
	noPlayer                         bool
	node                             int
}

type world struct {
	mu      sync.Mutex
	clock   time.Time
	devices []*fakeDevice
	calls   []string
	noBlueZ bool
	fail    string // a call that contains this fails

	others  Sources
	volume  int
	refuse  error
	onClaim func()
	stored  []Phone

	loops    []*fakeProcess
	agents   []*fakeProcess
	linked   bool
	nodeGone bool
	nodes    int // a node is made for every stream of a phone
}

type fakeProcess struct {
	done chan struct{}
	once sync.Once
}

func newProcess() *fakeProcess               { return &fakeProcess{done: make(chan struct{})} }
func (p *fakeProcess) Stop()                 { p.once.Do(func() { close(p.done) }) }
func (p *fakeProcess) Done() <-chan struct{} { return p.done }
func (p *fakeProcess) ended() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (w *world) Claim(ctx context.Context) error {
	w.mu.Lock()
	w.calls = append(w.calls, "claim")
	hook, refuse := w.onClaim, w.refuse
	if refuse == nil {
		w.others = 0
	}
	w.mu.Unlock()
	if hook != nil {
		hook()
	}
	return refuse
}
func (w *world) Others() Sources { w.mu.Lock(); defer w.mu.Unlock(); return w.others }
func (w *world) Volume() int     { w.mu.Lock(); defer w.mu.Unlock(); return w.volume }
func (w *world) Paired(p Phone) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stored = append(w.stored, p)
	return nil
}

func (w *world) set(f func()) { w.mu.Lock(); defer w.mu.Unlock(); f() }

func (w *world) count(part string) (n int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range w.calls {
		if strings.Contains(c, part) {
			n++
		}
	}
	return n
}

func (w *world) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	line := name + " " + strings.Join(args, " ")
	w.calls = append(w.calls, line)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if w.fail != "" && strings.Contains(line, w.fail) {
		return nil, errors.New("failed")
	}
	switch {
	case name == "pw-dump":
		return w.graphJSON(), nil
	case name == "pw-link":
		w.linked = true
		return nil, nil
	case strings.Contains(line, "GetManagedObjects"):
		if w.noBlueZ {
			return nil, errors.New("no service")
		}
		return w.objectsJSON(), nil
	}
	return nil, nil
}

func (w *world) graphJSON() []byte {
	var out []any
	node := func(id int, name string) {
		out = append(out, map[string]any{"id": id, "type": "PipeWire:Interface:Node", "info": map[string]any{"props": map[string]any{"node.name": name}}})
	}
	port := func(id, node int, direction, channel string, monitor bool) {
		out = append(out, map[string]any{"id": id, "type": "PipeWire:Interface:Port", "info": map[string]any{"direction": direction,
			"props": map[string]any{"node.id": node, "audio.channel": channel, "port.monitor": monitor}}})
	}
	if !w.nodeGone {
		for i, d := range w.devices {
			// As PipeWire does it: no stream, no node.
			if d.transport == "" || d.transport == "idle" {
				d.node = 0
				continue
			}
			if d.node == 0 {
				d.node = 100 + 10*i + 1000*w.nodes
				w.nodes++
			}
			if n := d.node; d.connected {
				node(n, "bluez_input."+strings.ReplaceAll(d.address, ":", "_")+".2")
				port(n+1, n, "output", "FL", false)
				port(n+2, n, "output", "FR", false)
			}
		}
	}
	if len(w.loops) > 0 && !w.loops[len(w.loops)-1].ended() {
		node(50, gateInNode)
		port(51, 50, "input", "FL", false)
		port(52, 50, "input", "FR", false)
		port(53, 50, "output", "FL", true)
		node(60, gateOutNode)
	}
	raw, _ := json.Marshal(out)
	return raw
}

func v(value any) map[string]any { return map[string]any{"data": value} }

func (w *world) objectsJSON() []byte {
	objects := map[string]any{"/org/bluez/hci0": map[string]any{"org.bluez.Adapter1": map[string]any{"Powered": v(true), "Discoverable": v(false)}}}
	for _, d := range w.devices {
		path := "/org/bluez/hci0/dev_" + strings.ReplaceAll(d.address, ":", "_")
		objects[path] = map[string]any{"org.bluez.Device1": map[string]any{"Address": v(d.address), "Alias": v("Phone\x07 " + d.address[15:]),
			"Paired": v(d.paired), "Connected": v(d.connected), "ServicesResolved": v(d.resolved), "UUIDs": v(d.uuids)}}
		if d.transport != "" {
			objects[path+"/fd0"] = map[string]any{"org.bluez.MediaTransport1": map[string]any{"UUID": v("0000110b-0000-1000-8000-00805f9b34fb"), "State": v(d.transport)}}
		}
		if d.connected && !d.noPlayer {
			objects[path+"/player0"] = map[string]any{"org.bluez.MediaPlayer1": map[string]any{"Status": v(d.status), "Position": v(5000), "Shuffle": v("off"),
				"Track": v(map[string]any{"Title": v("Song"), "Artist": v("Singer"), "Duration": v(200000)})}}
		}
	}
	raw, _ := json.Marshal(map[string]any{"data": []any{objects}})
	return raw
}

var audioSource = []string{"0000110a-0000-1000-8000-00805f9b34fb"}

func newWorld(t *testing.T, devices ...*fakeDevice) (*world, *Manager) {
	t.Helper()
	w := &world{clock: time.Unix(1_800_000_000, 0), volume: 40, devices: devices}
	m := New(w)
	m.now = func() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.clock }
	m.bluez = bluez{w.run}
	m.gate = &gate{run: w.run, start: func() (process, error) {
		p := newProcess()
		w.set(func() { w.loops = append(w.loops, p) })
		return p, nil
	}}
	m.agent = func() (process, <-chan struct{}, error) {
		p, ready := newProcess(), make(chan struct{})
		close(ready)
		w.set(func() { w.agents = append(w.agents, p) })
		return p, ready, nil
	}
	m.enabled = true
	for _, d := range devices {
		if d.paired {
			m.phones = append(m.phones, Phone{Address: d.address})
		}
	}
	return w, m
}

func phone(address string) *fakeDevice {
	return &fakeDevice{address: address, paired: true, connected: true, resolved: true, uuids: audioSource, transport: "idle", status: "paused"}
}

// after lets time pass and looks once, as the loop does.
func (w *world) after(m *Manager, d time.Duration, change func()) {
	w.set(func() {
		w.clock = w.clock.Add(d)
		if change != nil {
			change()
		}
	})
	m.markDirty()
	m.step(context.Background())
}

func heard(m *Manager) bool { return m.gate.Alive() }

func mustHear(t *testing.T, m *Manager, want bool, when string) {
	t.Helper()
	if heard(m) != want {
		t.Fatalf("%s: heard = %v, want %v", when, heard(m), want)
	}
}

func start(d *fakeDevice) func() { return func() { d.transport, d.status = "pending", "playing" } }
func stop(d *fakeDevice) func() {
	return func() { d.transport, d.status, d.node = "idle", "paused", 0 }
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal(what)
}

// ---- tests ----

func TestPhonePlaysWithTheVolumeOfTheBox(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.others = 1
	w.after(m, time.Second, nil)
	mustHear(t, m, false, "connected only")
	if w.count("claim") != 0 || w.count("pw-") != 0 {
		t.Fatal("a silent phone costs something")
	}
	w.after(m, time.Second, start(d))
	mustHear(t, m, true, "playing")
	volume, link := -1, -1
	for i, c := range w.calls {
		if strings.HasPrefix(c, "wpctl set-volume 60 0.40") {
			volume = i
		}
		if strings.HasPrefix(c, "pw-link") && link < 0 {
			link = i
		}
	}
	if volume < 0 || link < volume {
		t.Fatalf("the volume must be set before the phone is connected: %q", w.calls)
	}
	if !slices.Contains(w.calls, "pw-link 101 51") || !slices.Contains(w.calls, "pw-link 102 52") {
		t.Fatalf("wrong links: %q", w.calls)
	}
	w.after(m, readPause, func() { w.volume = 15 })
	if w.count("wpctl set-volume 60 0.15") != 1 {
		t.Fatal("the volume does not follow the box")
	}
	w.after(m, readPause, nil)
	if w.count("wpctl") != 2 {
		t.Fatal("an unchanged volume is set again")
	}
	s := m.Status()
	if s.State != "playing" || s.Title != "Song" || s.Artist != "Singer" || s.DurationMS != 200000 || s.PositionMS < 5000 || s.Name != "Phone 01" {
		t.Fatalf("status %+v", s)
	}
}

func TestRefusedPhoneStaysSilentUntilItStartsAgain(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.refuse = errors.New("quiet time")
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	mustHear(t, m, false, "refused")
	if w.count("pw-") != 0 || len(w.loops) != 0 {
		t.Fatal("a refused phone reached the audio graph")
	}
	eventually(t, "the phone was not paused", func() bool { return w.count("MediaPlayer1 Pause") == 1 })
	if s := m.Status(); !s.Refused || s.State != "idle" {
		t.Fatalf("status %+v", s)
	}
	w.set(func() { w.refuse = nil })
	for range 100 { // a phone that ignores the pause
		w.after(m, time.Second, nil)
	}
	mustHear(t, m, false, "without a new start")
	if w.count("claim") != 1 {
		t.Fatalf("asked %d times", w.count("claim"))
	}
	w.after(m, time.Second, stop(d))
	w.after(m, time.Second, start(d))
	mustHear(t, m, true, "started again")
}

func TestBoxTakesOverAndThereIsNoPingPong(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	mustHear(t, m, true, "playing")
	w.after(m, readPause, func() { w.others = 2 })
	mustHear(t, m, false, "the box began")
	eventually(t, "the phone was not paused", func() bool { return w.count("MediaPlayer1 Pause") == 1 })
	// Its stream comes back at once; that is no new start.
	w.after(m, 300*time.Millisecond, stop(d))
	w.after(m, 500*time.Millisecond, func() { d.transport = "pending" })
	for range 20 {
		w.after(m, time.Second, nil)
	}
	mustHear(t, m, false, "the phone came back by itself")
	if w.count("claim") != 1 || w.Others() != 2 {
		t.Fatal("the phone took the box over again")
	}
	if s := m.Status(); s.State != "idle" {
		t.Fatalf("a phone that lost is shown as %q", s.State)
	}
	w.after(m, time.Second, func() { d.status = "playing" })
	mustHear(t, m, true, "play on the phone")
	if w.Others() != 0 {
		t.Fatal("the box still plays")
	}
}

func TestSourceThatDoesNotStopWins(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.others = 4
	w.onClaim = func() { w.set(func() { w.others = 4 }) } // does not listen
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	mustHear(t, m, true, "at first")
	w.after(m, othersGrace, nil)
	mustHear(t, m, false, "both at once")
}

func TestBoxStartsWhileThePhoneIsLetIn(t *testing.T) {
	for name, hook := range map[string]func(w *world, m *Manager){
		"seen":  func(w *world, m *Manager) { w.set(func() { w.others = 8 }) },
		"yield": func(w *world, m *Manager) { m.Yield() },
	} {
		d := phone(phoneA)
		w, m := newWorld(t, d)
		w.onClaim = func() { hook(w, m) }
		w.after(m, time.Second, nil)
		w.after(m, time.Second, start(d))
		mustHear(t, m, false, name)
		w.after(m, time.Second, nil)
		mustHear(t, m, false, name+" later")
	}
}

func TestYieldInterruptsOpening(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.nodeGone = true // the graph is slow
	w.after(m, time.Second, nil)
	done := make(chan struct{})
	go func() { w.after(m, time.Second, start(d)); close(done) }()
	eventually(t, "not opening", func() bool { return w.count("pw-dump") > 0 })
	begin := time.Now()
	m.Yield()
	if time.Since(begin) > time.Second {
		t.Fatal("the box had to wait for the phone")
	}
	<-done
	mustHear(t, m, false, "after yield")
	if w.linked {
		t.Fatal("connected after the box took over")
	}
}

func TestYieldAtTheLastMoment(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	yielded := make(chan struct{})
	m.gate.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		out, err := w.run(ctx, name, args...)
		if name == "pw-link" && args[0] == "102" { // connected, but not finished
			go func() { m.Yield(); close(yielded) }()
			eventually(t, "no yield", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.generation > 0 })
		}
		return out, err
	}
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	<-yielded
	w.after(m, reopenPause, nil)
	mustHear(t, m, false, "yielded")
	if len(w.loops) != 1 {
		t.Fatal("opened again")
	}
}

func TestPauseBetweenTitles(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	w.after(m, readPause, stop(d))
	mustHear(t, m, true, "just paused")
	if s := m.Status(); s.State != "paused" {
		t.Fatalf("state %q", s.State)
	}
	w.after(m, time.Second, start(d))
	mustHear(t, m, true, "next title")
	if w.count("claim") != 2 || !w.hears(d) {
		t.Fatalf("%d questions, links %q", w.count("claim"), w.calls)
	}
	w.after(m, readPause, stop(d))
	w.after(m, time.Second, func() { w.refuse = errors.New("limit"); start(d)() })
	mustHear(t, m, false, "a limit between two titles")
	w.set(func() { w.refuse = nil })
	w.after(m, time.Second, stop(d))
	w.after(m, time.Second, start(d))
	w.after(m, readPause, stop(d))
	w.after(m, pauseGrace, nil)
	mustHear(t, m, false, "paused for longer")
}

// hears tells whether the gate is connected to the node the phone has now.
func (w *world) hears(d *fakeDevice) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	last := ""
	for _, c := range w.calls {
		if strings.HasPrefix(c, "pw-link") {
			last = c
		}
	}
	return d.node != 0 && last == fmt.Sprintf("pw-link %d 52", d.node+2)
}

func TestNodeMadeAnewUnseen(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	w.after(m, time.Second, func() { d.transport = "active" })
	loops := len(w.loops)
	w.after(m, time.Second, func() { d.node, d.transport = 0, "pending" })
	w.after(m, waitingGrace, nil)
	if !heard(m) || !w.hears(d) || len(w.loops) != loops+1 {
		t.Fatal("silent although it plays")
	}
	// A phone that always waits must not make the way flicker for ever.
	for range 60 {
		w.after(m, time.Second, nil)
	}
	mustHear(t, m, true, "always waiting")
	if len(w.loops) != loops+maxRelink {
		t.Fatalf("opened %d times", len(w.loops))
	}
}

func TestKeysOfTheBox(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	ctx := context.Background()
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	if err := m.Command(ctx, "toggle"); err != nil {
		t.Fatal(err)
	}
	mustHear(t, m, false, "paused by the box")
	eventually(t, "the phone was not paused", func() bool { return w.count("MediaPlayer1 Pause") == 1 })
	w.after(m, time.Second, stop(d))
	if s := m.Status(); s.State != "paused" {
		t.Fatalf("state %q", s.State)
	}
	if err := m.Command(ctx, "toggle"); err != nil || w.count("MediaPlayer1 Play") != 1 {
		t.Fatal("play was not passed on", err)
	}
	w.after(m, time.Second, start(d))
	mustHear(t, m, true, "played by the box")
	_ = m.Command(ctx, "next")
	_ = m.Command(ctx, "shuffle")
	if w.count("MediaPlayer1 Next") != 1 || w.count("Shuffle s alltracks") != 1 {
		t.Fatalf("%q", w.calls)
	}
	if err := m.Command(ctx, "repeat"); !errors.Is(err, ErrNoControl) {
		t.Fatal(err)
	}
	// The box plays something: its play key is its own again.
	_ = m.Command(ctx, "pause")
	w.after(m, pausedLook, func() { stop(d)(); w.others = 1 })
	w.after(m, pausedLook, func() { w.others = 0 })
	if s := m.Status(); s.State != "idle" {
		t.Fatalf("state %q", s.State)
	}
}

func TestPhoneWithoutPlayer(t *testing.T) {
	d := phone(phoneA)
	d.noPlayer = true
	w, m := newWorld(t, d)
	w.after(m, time.Second, nil)
	w.after(m, time.Second, func() { d.transport = "active" })
	mustHear(t, m, true, "audio decides")
	if err := m.Command(context.Background(), "next"); !errors.Is(err, ErrNoControl) {
		t.Fatal(err)
	}
	if err := m.Command(context.Background(), "pause"); err != nil {
		t.Fatal(err)
	}
	mustHear(t, m, false, "paused")
}

func TestAnotherAppOfThePhone(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	// The music app says paused, but the phone goes on sending.
	w.after(m, time.Second, func() { d.status = "paused" })
	w.after(m, pauseGrace, nil)
	mustHear(t, m, false, "silence after a pause")
	w.after(m, stillSending-pauseGrace, nil)
	mustHear(t, m, true, "a game or a video")
}

func TestOnlyPairedPhones(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	m.phones = nil
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	mustHear(t, m, false, "a device nobody allowed")
	if m.Status().Connected || m.Playing() {
		t.Fatal("it is shown")
	}
}

func TestSecondPhoneTakesOver(t *testing.T) {
	a, b := phone(phoneA), phone(phoneB)
	w, m := newWorld(t, a, b)
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(a))
	w.after(m, time.Second, start(b))
	mustHear(t, m, true, "second phone")
	if s := m.Status(); s.Name != "Phone 02" || s.State != "playing" {
		t.Fatalf("status %+v", s)
	}
	if !w.loops[0].ended() || !slices.Contains(w.calls, "pw-link 1111 51") {
		t.Fatal("the first phone is still heard")
	}
	eventually(t, "the first phone was not paused", func() bool { return w.count("00_01/player0 org.bluez.MediaPlayer1 Pause") == 1 })
}

func TestDisconnectAndVolumeFailureSilence(t *testing.T) {
	d := phone(phoneA)
	w, m := newWorld(t, d)
	w.after(m, time.Second, nil)
	w.after(m, time.Second, start(d))
	w.after(m, readPause, func() { w.volume, w.fail = 10, "wpctl" })
	mustHear(t, m, false, "a volume that cannot be lowered")
	w.after(m, reopenPause, func() { w.fail = "" })
	mustHear(t, m, true, "opened again")
	w.after(m, readPause, func() { w.loops[len(w.loops)-1].Stop() })
	w.after(m, reopenPause, nil)
	mustHear(t, m, true, "after a restart of the audio service")
	w.after(m, readPause, func() { d.connected, d.transport = false, "" })
	mustHear(t, m, false, "disconnected")
	w.after(m, time.Second, func() { w.noBlueZ = true })
	if s := m.Status(); s.Available || s.Connected {
		t.Fatalf("status %+v", s)
	}
}

func TestPairing(t *testing.T) {
	old := &fakeDevice{address: "02:00:00:00:00:09", paired: true, connected: true, resolved: true, uuids: audioSource}
	w, m := newWorld(t, old)
	m.phones = nil
	ctx := context.Background()
	if err := m.OpenPairing(ctx, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	if w.count("DiscoverableTimeout u 120") != 1 || w.count("Discoverable b true") != 1 || w.count("Pairable b true") != 1 {
		t.Fatalf("%q", w.calls)
	}
	if s := m.Status(); s.PairingSeconds != 120 {
		t.Fatalf("%d seconds", s.PairingSeconds)
	}
	keyboard := &fakeDevice{address: phoneB, paired: true, connected: true, resolved: true, uuids: []string{"00001124-0000-1000-8000-00805f9b34fb"}}
	headset := &fakeDevice{address: "02:00:00:00:00:03", paired: true, connected: true, resolved: true, uuids: []string{"0000110b-0000-1000-8000-00805f9b34fb"}}
	stranger := &fakeDevice{address: "02:00:00:00:00:04", connected: true, uuids: audioSource}
	w.after(m, time.Second, func() { w.devices = append(w.devices, keyboard, headset, stranger) })
	if len(w.stored) != 0 || w.count("Trusted") != 0 {
		t.Fatal("something that did not pair as a phone was accepted")
	}
	if w.count("RemoveDevice") != 1 || w.count("RemoveDevice o /org/bluez/hci0/dev_02_00_00_00_00_02") != 1 {
		t.Fatalf("%q", w.calls)
	}
	mine := phone(phoneA)
	w.after(m, time.Second, func() { w.devices = []*fakeDevice{old, mine} })
	if len(w.stored) != 1 || w.stored[0] != (Phone{phoneA, "Phone 01"}) || w.count("dev_02_00_00_00_00_01 org.bluez.Device1 Trusted b true") != 1 {
		t.Fatalf("%v %q", w.stored, w.calls)
	}
	if w.agents[0].ended() || m.Status().PairingSeconds > 4 {
		t.Fatal("the window must close shortly after")
	}
	w.after(m, pairedGrace, start(mine))
	if !w.agents[0].ended() || w.count("Discoverable b false") != 1 || w.count("Pairable b false") != 1 || m.Status().PairingSeconds != 0 {
		t.Fatalf("still open: %q", w.calls)
	}
	mustHear(t, m, true, "right after pairing")
	if len(w.stored) != 1 {
		t.Fatal("stored twice")
	}
}

func TestPairingEnds(t *testing.T) {
	ctx := context.Background()
	w, m := newWorld(t)
	if err := m.OpenPairing(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	w.after(m, 59*time.Second, nil)
	if w.agents[0].ended() {
		t.Fatal("too early")
	}
	w.after(m, time.Second, nil)
	if !w.agents[0].ended() || w.count("Discoverable b false") != 1 {
		t.Fatal("still open")
	}
	_ = m.OpenPairing(ctx, time.Minute)
	w.set(func() { w.agents[1].Stop() })
	w.after(m, time.Second, nil)
	if w.count("Discoverable b false") != 2 {
		t.Fatal("open without anybody to answer")
	}
	w.set(func() { w.fail = "Pairable b true" })
	if err := m.OpenPairing(ctx, time.Minute); err == nil || !w.agents[2].ended() || m.Status().PairingSeconds != 0 {
		t.Fatal("a failed start leaves something open")
	}
	w.set(func() { w.fail, w.noBlueZ = "", true })
	if err := m.OpenPairing(ctx, time.Minute); !errors.Is(err, ErrNoBluetooth) || len(w.agents) != 3 {
		t.Fatal(err)
	}
}

func TestOffMeansNothingRuns(t *testing.T) {
	d := phone(phoneA)
	start(d)()
	w, m := newWorld(t, d)
	m.enabled = false
	watching := make(chan struct{}, 9)
	ended := make(chan struct{}, 9)
	m.watch = func(ctx context.Context, _ func()) error {
		watching <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
		return ctx.Err()
	}
	m.now = time.Now
	m.Configure(false, []Phone{{Address: phoneA}})
	if len(w.calls) != 0 || m.stop != nil {
		t.Fatal("off, but something runs")
	}
	if err := m.OpenPairing(context.Background(), time.Minute); !errors.Is(err, ErrOff) {
		t.Fatal(err)
	}
	m.Configure(true, []Phone{{Address: phoneA}})
	<-watching
	eventually(t, "the phone is not heard", func() bool { return heard(m) })
	if err := m.OpenPairing(context.Background(), time.Minute); err != nil {
		t.Fatal(err)
	}
	m.Configure(true, nil)
	mustHear(t, m, false, "removed phone")
	m.Stop()
	<-ended
	if m.stop != nil || !w.agents[0].ended() || heard(m) || m.Status().Enabled {
		t.Fatal("something is left")
	}
}

func TestAnswers(t *testing.T) {
	// As recorded from bluetoothctl 5.82.
	const line, prompt = "\r                    \r", "\x1b[0;94m[Phone]> \x1b[0m"
	ask := func(heading, question string) string {
		return line + heading + "\n" + prompt + "\r\x1b[1;39m\x1b[1;39m[agent] " + question + " (yes/no): \x1b[0m\x1b[0m"
	}
	for _, c := range []struct{ out, want string }{
		{ask("Request authorization", "Accept pairing"), "yes"},
		{ask("Request confirmation", "Confirm passkey 123456"), "yes"},
		{ask("Authorize service", "Authorize service 0000110a-0000-1000-8000-00805f9b34fb"), "yes"},
		{ask("Authorize service", "Authorize service 0000110d-0000-1000-8000-00805f9b34fb"), "yes"},
		{ask("Authorize service", "Authorize service 00001124-0000-1000-8000-00805f9b34fb"), "no"},
		{ask("Authorize service", "Authorize service 00001108-0000-1000-8000-00805f9b34fb"), "no"},
		{ask("Authorize service", "Authorize something new"), "no"},
		// The question again, after another message: answered once.
		{ask("Request authorization", "Accept pairing") + line + "[CHG] Device\n\r[agent] Accept pairing (yes/no): ", "yes"},
		{line + "[CHG] Device 02:00:00:00:00:01 Name: [agent] Accept pairing (yes/no): \n", ""},
	} {
		for _, size := range []int{1, 7, 4096} {
			var a answers
			var got []string
			for part := range slices.Chunk([]byte(c.out), size) {
				got = append(got, a.read(part)...)
			}
			if strings.Join(got, ",") != c.want {
				t.Errorf("%q in pieces of %d: %q, want %q", c.out, size, got, c.want)
			}
		}
	}
	var both answers
	if got := both.read([]byte(ask("Request authorization", "Accept pairing") + ask("Authorize service", "Authorize service 00001124-0000"))); !slices.Equal(got, []string{"yes", "no"}) {
		t.Errorf("two questions at once: %q", got)
	}
	var a answers
	a.read([]byte(prompt + "Default agent request success"))
	a.read([]byte("ful\n"))
	if !a.ready {
		t.Error("not ready")
	}
}

func TestStrangeAnswersOfBlueZ(t *testing.T) {
	for _, raw := range []string{"", "{}", `{"data":[]}`, `{"data":[{"/x":{"org.bluez.Device1":{"Address":{"data":"../../etc"}}}}]}`,
		`{"data":[{"/x":{"org.bluez.Device1":{"Address":{"data":7},"UUIDs":{"data":"x"}}}}]}`} {
		if s, _ := parseObjects([]byte(raw)); len(s.devices) != 0 {
			t.Errorf("%q: %+v", raw, s)
		}
	}
	long := fmt.Sprintf(`{"data":[{"/x":{"org.bluez.Device1":{"Address":{"data":%q},"Alias":{"data":%q}}}}]}`, phoneA, strings.Repeat("ü", 900))
	if s, err := parseObjects([]byte(long)); err != nil || len([]rune(s.devices[0].name)) != 200 {
		t.Error("the name is not bounded")
	}
}
