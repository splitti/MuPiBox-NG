package phone

import (
	"context"
	"errors"
	"log"
	"os/exec"
	"slices"
	"sync"
	"time"
)

const (
	tick         = 250 * time.Millisecond // while a phone is heard
	readPause    = 300 * time.Millisecond // between two looks at BlueZ
	pauseGrace   = 3 * time.Second        // phones stop their stream between two titles
	othersGrace  = 8 * time.Second        // for a source of the box to really stop
	reopenPause  = 2 * time.Second
	pairedGrace  = 4 * time.Second // the phone finishes before the box hides again
	claimTimeout = 8 * time.Second
	watchPause   = 5 * time.Second
	pausedLook   = 2 * time.Second
	maxReopen    = 5
	waitingGrace = 1500 * time.Millisecond
	maxRelink    = 3
	maxWatch     = time.Minute
)

var (
	ErrOff         = errors.New("the phone stream is switched off")
	ErrNoPhone     = errors.New("no phone is connected")
	ErrNoControl   = errors.New("the phone does not offer this")
	ErrNoBluetooth = errors.New("Bluetooth is not available")
)

// Phone is a device that was paired to play to the box.
type Phone struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

// Sources are the players of the box itself, one bit each.
type Sources uint

// Host is the rest of the box.
type Host interface {
	// Claim asks for the speakers. It checks the rules of the parents and
	// pauses what else plays; an error means that the phone stays silent.
	Claim(ctx context.Context) error
	// Others tells which players of the box play now. It must not block.
	Others() Sources
	// Volume is the volume of the box, 0 to 100. It must not block.
	Volume() int
	// Paired stores a phone.
	Paired(Phone) error
}

// Status is what the display and the administration show.
type Status struct {
	Enabled        bool   `json:"enabled"`
	Available      bool   `json:"available"` // Bluetooth is there and on
	PairingSeconds int    `json:"pairing_seconds"`
	Connected      bool   `json:"connected"`
	Name           string `json:"name,omitempty"`
	State          string `json:"state"` // playing, paused, idle
	Refused        bool   `json:"refused,omitempty"`
	Controls       bool   `json:"controls"` // the phone takes the keys of the box
	Title          string `json:"title,omitempty"`
	Artist         string `json:"artist,omitempty"`
	Album          string `json:"album,omitempty"`
	PositionMS     int64  `json:"position_ms"`
	DurationMS     int64  `json:"duration_ms"`
	Shuffle        string `json:"shuffle,omitempty"`
	Repeat         string `json:"repeat,omitempty"`
}

type window struct {
	until   time.Time
	agent   process
	adapter string
	before  map[string]bool // devices that were paired and connected already
	paired  map[string]bool // devices that were paired already
}

// Manager runs the phone stream. Off means no process and no goroutine.
type Manager struct {
	host   Host
	bluez  bluez
	gate   *gate
	watch  func(ctx context.Context, changed func()) error
	agent  func() (process, <-chan struct{}, error)
	now    func() time.Time
	wakeup chan struct{}

	control sync.Mutex // serialises Configure
	pairing sync.Mutex // serialises opening and closing the window
	stop    context.CancelFunc
	done    chan struct{}

	mu         sync.Mutex
	enabled    bool
	phones     []Phone
	state      bluezState
	stateAt    time.Time
	dirty      bool
	trackers   map[string]*tracker
	last       string // the phone that played last
	held       string // the phone that the box paused; the display still shows it
	open       string // the phone that is heard
	transport  string // its stream
	openedAt   time.Time
	others     Sources
	tidied     bool // nothing is left over from an earlier run
	refused    bool
	generation uint64 // counts what takes the speakers away
	cancelOpen context.CancelFunc
	window     *window

	// Only the loop uses these.
	retryAt   time.Time
	failed    int
	waitingAt time.Time
	relinked  int
}

func New(host Host) *Manager {
	return &Manager{host: host, bluez: bluez{runTool}, gate: &gate{run: runTool, start: startLoopback},
		watch: watchBluez, agent: startAgent, now: time.Now, wakeup: make(chan struct{}, 1), trackers: map[string]*tracker{}}
}

// watchBluez calls changed for everything BlueZ reports.
func watchBluez(ctx context.Context, changed func()) error {
	cmd := exec.Command("dbus-monitor", "--system", "type='signal',sender='org.bluez'",
		"type='signal',sender='org.freedesktop.DBus',member='NameOwnerChanged',arg0='org.bluez'")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	c, err := startChild(cmd)
	if err != nil {
		return err
	}
	defer c.Stop()
	defer context.AfterFunc(ctx, c.Stop)()
	readSignals(out, changed)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("the Bluetooth watcher ended")
}

// Configure starts, stops or changes the phone stream.
func (m *Manager) Configure(enabled bool, phones []Phone) {
	m.control.Lock()
	defer m.control.Unlock()
	m.mu.Lock()
	m.phones = slices.Clone(phones)
	for address := range m.trackers {
		if !m.knownLocked(address) {
			delete(m.trackers, address)
		}
	}
	gone := m.open != "" && !m.knownLocked(m.open)
	m.enabled = enabled
	m.mu.Unlock()
	if gone {
		m.Yield()
	}
	if enabled && m.stop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.stop, m.done = cancel, make(chan struct{})
		go m.loop(ctx, m.done)
	}
	if !enabled && m.stop != nil {
		m.ClosePairing()
		m.Yield()
		m.stop()
		<-m.done
		m.gate.Close()
		m.stop, m.done = nil, nil
		m.mu.Lock()
		m.state, m.trackers, m.last, m.held, m.refused, m.tidied = bluezState{}, map[string]*tracker{}, "", "", false, false
		m.mu.Unlock()
	}
	m.wake()
}

// Stop ends everything; the box shuts down.
func (m *Manager) Stop() { m.Configure(false, nil) }

func (m *Manager) wake() {
	select {
	case m.wakeup <- struct{}{}:
	default:
	}
}

func (m *Manager) knownLocked(address string) bool {
	return slices.ContainsFunc(m.phones, func(p Phone) bool { return p.Address == address })
}

func (m *Manager) loop(ctx context.Context, done chan struct{}) {
	defer close(done)
	var watcher sync.WaitGroup
	watcher.Add(1)
	go func() {
		defer watcher.Done()
		pause := watchPause
		for ctx.Err() == nil {
			started := m.now()
			m.markDirty()
			err := m.watch(ctx, m.markDirty)
			if ctx.Err() != nil {
				return
			}
			if m.now().Sub(started) > maxWatch {
				pause = watchPause
			}
			log.Printf("phone stream: %v; trying again", err)
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
			pause = min(2*pause, maxWatch)
		}
	}()
	defer watcher.Wait()
	for {
		wait := m.step(ctx)
		var timer <-chan time.Time
		if wait > 0 {
			timer = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wakeup:
		case <-timer:
		}
	}
}

func (m *Manager) markDirty() {
	m.mu.Lock()
	m.dirty = true
	m.mu.Unlock()
	m.wake()
}

// step looks at everything once and returns when to look again; 0 means only
// when something changes.
func (m *Manager) step(ctx context.Context) time.Duration {
	now := m.now()
	m.mu.Lock()
	read := m.dirty && now.Sub(m.stateAt) >= readPause
	later := m.dirty && !read
	if read {
		m.dirty, m.stateAt = false, now
	}
	m.mu.Unlock()
	if read {
		state, err := m.bluez.state(ctx)
		if err != nil {
			state = bluezState{} // no Bluetooth: nobody is connected
		}
		m.mu.Lock()
		m.state = state
		tidy := !m.tidied && state.adapter != ""
		m.tidied = m.tidied || tidy
		m.mu.Unlock()
		if tidy {
			m.tidy(ctx, state)
		}
		m.checkWindow(ctx)
	}
	m.expireWindow(now)
	if start := m.observe(now); start != "" {
		m.begin(ctx, start)
	}
	m.supervise(ctx)
	m.giveUpPaused()

	m.mu.Lock()
	defer m.mu.Unlock()
	wait := time.Duration(0)
	soon := func(d time.Duration) {
		if d = max(d, 10*time.Millisecond); wait == 0 || d < wait {
			wait = d
		}
	}
	if later {
		soon(readPause - now.Sub(m.stateAt))
	}
	if m.open != "" {
		soon(tick)
	}
	for _, t := range m.trackers {
		if t.phase == paused && t.streaming {
			soon(time.Second)
		} else if t.phase == paused {
			soon(pausedLook)
		}
	}
	if m.held != "" {
		soon(pausedLook)
	}
	if m.window != nil {
		soon(m.window.until.Sub(now))
	}
	return wait
}

// observe updates the trackers and returns the phone that begins to play.
func (m *Manager) observe(now time.Time) (start string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.phones {
		d, _ := m.state.find(p.Address)
		t := m.trackers[p.Address]
		if t == nil {
			t = &tracker{}
			m.trackers[p.Address] = t
		}
		if !d.connected || !d.paired {
			*t = tracker{}
			if m.held == p.Address {
				m.held = ""
			}
			continue
		}
		if t.observe(d.streaming, d.status, now) {
			start = p.Address
		}
	}
	return start
}

// begin gives the speakers to a phone if the box allows it.
func (m *Manager) begin(ctx context.Context, address string) {
	m.mu.Lock()
	previous := m.open
	m.mu.Unlock()
	if previous != "" && previous != address {
		m.silence(address, false)
	}
	m.mu.Lock()
	generation := m.generation
	ctx, cancel := context.WithTimeout(ctx, claimTimeout)
	m.cancelOpen = cancel
	m.mu.Unlock()
	defer cancel()

	before := m.host.Others()
	err := m.host.Claim(ctx)
	after := m.host.Others()
	if err == nil && after&^before != 0 {
		err = errors.New("the box began to play")
	}
	// Also between two titles: the phone's node is a new one after each stop
	// of its stream, and the old links went with the old node.
	if err == nil {
		err = m.gate.Open(ctx, address, m.host.Volume())
	}
	m.mu.Lock()
	taken := generation != m.generation
	if err == nil && !taken {
		m.open, m.last, m.held, m.others, m.refused = address, address, "", after, false
		d, _ := m.state.find(address)
		m.transport, m.openedAt = d.transport, m.now()
		m.mu.Unlock()
		m.failed, m.relinked, m.waitingAt = 0, 0, time.Time{}
		return
	}
	m.mu.Unlock()
	if taken {
		m.gate.Close()
		return // Yield did the rest
	}
	log.Printf("phone stream: a phone stays silent: %v", err)
	m.Yield()
	m.mu.Lock()
	m.refused = true
	m.mu.Unlock()
}

// supervise keeps the open way right: the volume of the box, and no second
// player.
func (m *Manager) supervise(ctx context.Context) {
	others := m.host.Others() // never under the lock: the host may ask back
	m.mu.Lock()
	address, now := m.open, m.now()
	if address == "" {
		m.mu.Unlock()
		return
	}
	generation := m.generation
	began := others&^m.others != 0 || others != 0 && now.Sub(m.openedAt) >= othersGrace
	m.others = others
	t := m.trackers[address]
	plays := t != nil && t.phase == playing
	over := !plays && (t == nil || t.phase != paused || now.Sub(t.since) >= pauseGrace)
	if !began && over {
		m.open = ""
	}
	d, _ := m.state.find(address)
	moved := d.transport != "" && d.transport != m.transport
	m.transport = d.transport
	// Connected to the gate, a phone does not wait. If it does, its node was
	// made anew without a stop that we saw.
	if !d.waiting {
		m.waitingAt = time.Time{}
	} else if m.waitingAt.IsZero() {
		m.waitingAt = now
	} else if now.Sub(m.waitingAt) >= waitingGrace && m.relinked < maxRelink {
		m.waitingAt = time.Time{}
		m.relinked++
		moved = true
	}
	m.mu.Unlock()
	if began {
		m.Yield()
		return
	}
	if over || moved {
		m.gate.Close()
		m.retryAt = time.Time{}
	}
	if over {
		return
	}
	volume := m.host.Volume()
	if m.gate.Alive() {
		if err := m.gate.SetVolume(ctx, volume); err != nil {
			log.Printf("phone stream: volume: %v", err)
		}
	}
	if !plays || m.gate.Alive() || now.Before(m.retryAt) {
		return
	}
	// The audio service was restarted, for example.
	if m.failed >= maxReopen {
		log.Printf("phone stream: giving up")
		m.Yield()
		return
	}
	m.retryAt = now.Add(reopenPause)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.mu.Lock()
	taken := generation != m.generation
	m.cancelOpen = cancel
	m.mu.Unlock()
	if taken {
		return
	}
	err := m.gate.Open(ctx, address, volume)
	m.mu.Lock()
	taken = generation != m.generation
	m.mu.Unlock()
	switch {
	case taken:
		m.gate.Close()
	case err != nil:
		m.failed++
		log.Printf("phone stream: %v", err)
	default:
		m.failed = 0
	}
}

// giveUpPaused forgets a paused phone once the box plays something else: the
// play key then belongs to the box again.
func (m *Manager) giveUpPaused() {
	m.mu.Lock()
	waiting := m.held != ""
	for address, t := range m.trackers {
		waiting = waiting || t.phase == paused && address != m.open
	}
	m.mu.Unlock()
	if !waiting || m.host.Others() == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.held = ""
	for address, t := range m.trackers {
		if t.phase == paused && address != m.open {
			t.yield(m.now())
		}
	}
}

// Yield silences the phone at once and then asks it to pause. It needs a new
// start on the phone, or Command, to be heard again.
func (m *Manager) Yield() { m.silence("", false) }

// silence spares the phone keep. hold is for the pause key of the box: the
// phone stays on the display and the play key goes to it.
func (m *Manager) silence(keep string, hold bool) {
	m.mu.Lock()
	m.generation++
	if m.cancelOpen != nil {
		m.cancelOpen()
	}
	m.held = ""
	now := m.now()
	var players []string
	for address, t := range m.trackers {
		if address == keep || t.phase != playing && address != m.open {
			continue
		}
		if d, ok := m.state.find(address); ok && d.player != "" && !quiet(d.status) {
			players = append(players, d.player)
		}
		t.yield(now)
		if hold {
			m.held = address
		}
	}
	m.open = ""
	m.mu.Unlock()
	m.gate.Close()
	for _, player := range players {
		go func() { _ = m.bluez.player(context.Background(), player, "Pause") }()
	}
	m.wake()
}

// current is the phone that the display shows.
func (m *Manager) currentLocked() (device, *tracker, bool) {
	if d, ok := m.state.find(m.last); ok && d.connected && m.knownLocked(m.last) {
		return d, m.trackers[m.last], true
	}
	for _, p := range m.phones {
		if d, ok := m.state.find(p.Address); ok && d.connected && d.paired {
			return d, m.trackers[p.Address], true
		}
	}
	return device{}, nil, false
}

// Status never waits for Bluetooth.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	s := Status{Enabled: m.enabled, Available: m.enabled && m.state.adapter != "" && m.state.powered, State: "idle"}
	if m.window != nil {
		s.PairingSeconds = max(0, int((m.window.until.Sub(now)+time.Second-1)/time.Second))
	}
	d, t, ok := m.currentLocked()
	if !ok || !m.enabled {
		return s
	}
	s.Connected, s.Name, s.Refused, s.Controls = true, d.name, m.refused, d.player != ""
	s.Title, s.Artist, s.Album, s.DurationMS = d.title, d.artist, d.album, d.duration
	s.Shuffle, s.Repeat = d.shuffle, d.repeat
	s.PositionMS = max(0, d.position)
	if t != nil {
		switch t.phase {
		case playing:
			s.State = "playing"
			if d.position >= 0 && d.status == "playing" {
				s.PositionMS += now.Sub(m.stateAt).Milliseconds()
			}
		case paused:
			s.State = "paused"
		case yielded:
			if m.held == d.address {
				s.State = "paused"
			}
		}
	}
	if s.DurationMS > 0 {
		s.PositionMS = min(s.PositionMS, s.DurationMS)
	}
	return s
}

// Playing tells whether a phone is heard or about to be.
func (m *Manager) Playing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.trackers {
		if t.phase == playing {
			return true
		}
	}
	return false
}

// Command passes a key of the box on to the phone.
func (m *Manager) Command(ctx context.Context, command string) error {
	m.mu.Lock()
	if !m.enabled {
		m.mu.Unlock()
		return ErrOff
	}
	d, t, ok := m.currentLocked()
	m.mu.Unlock()
	if !ok {
		return ErrNoPhone
	}
	if command == "toggle" {
		command = "play"
		if t != nil && t.phase == playing {
			command = "pause"
		}
	}
	if command == "pause" || command == "stop" {
		// The box is silent even if the phone does not listen.
		m.silence("", true)
		return nil
	}
	if d.player == "" {
		return ErrNoControl
	}
	switch command {
	case "play":
		m.mu.Lock()
		if t := m.trackers[d.address]; t != nil {
			t.expect(m.now())
		}
		m.mu.Unlock()
		err := m.bluez.player(ctx, d.player, "Play")
		m.markDirty()
		return err
	case "next":
		return m.bluez.player(ctx, d.player, "Next")
	case "previous":
		return m.bluez.player(ctx, d.player, "Previous")
	case "shuffle":
		if d.shuffle == "" {
			return ErrNoControl
		}
		value := "alltracks"
		if d.shuffle != "off" {
			value = "off"
		}
		return m.bluez.set(ctx, d.player, "MediaPlayer1", "Shuffle", "s", value)
	case "repeat":
		next, ok := map[string]string{"off": "alltracks", "alltracks": "singletrack", "group": "singletrack", "singletrack": "off"}[d.repeat]
		if !ok {
			return ErrNoControl
		}
		return m.bluez.set(ctx, d.player, "MediaPlayer1", "Repeat", "s", next)
	}
	return ErrNoControl
}

// OpenPairing makes the box visible for a limited time. Asking again starts
// the time anew.
func (m *Manager) OpenPairing(ctx context.Context, d time.Duration) error {
	m.pairing.Lock()
	defer m.pairing.Unlock()
	m.mu.Lock()
	enabled := m.enabled
	m.mu.Unlock()
	if !enabled {
		return ErrOff
	}
	m.closeWindow()
	state, err := m.bluez.state(ctx)
	if err != nil || state.adapter == "" || !state.powered {
		return ErrNoBluetooth
	}
	proc, ready, err := m.agent()
	if err != nil {
		return err
	}
	select {
	case <-ready:
	case <-proc.Done():
		return errors.New("bluetoothctl ended")
	case <-time.After(toolTimeout):
		proc.Stop()
		return errors.New("bluetoothctl does not answer")
	case <-ctx.Done():
		proc.Stop()
		return ctx.Err()
	}
	w := &window{until: m.now().Add(d), agent: proc, adapter: state.adapter, before: map[string]bool{}, paired: map[string]bool{}}
	for _, known := range state.devices {
		w.paired[known.address] = known.paired
		w.before[known.address] = known.paired && known.connected
	}
	if err := m.bluez.visible(ctx, state.adapter, true, d); err != nil {
		m.finishWindow(w)
		return err
	}
	m.mu.Lock()
	enabled = m.enabled
	if enabled {
		m.window = w
	}
	m.mu.Unlock()
	if !enabled { // switched off meanwhile
		m.finishWindow(w)
		return ErrOff
	}
	m.markDirty()
	return nil
}

func (m *Manager) ClosePairing() {
	m.pairing.Lock()
	defer m.pairing.Unlock()
	m.closeWindow()
}

// closeWindow needs pairing.
func (m *Manager) closeWindow() {
	m.mu.Lock()
	w := m.window
	m.window = nil
	m.mu.Unlock()
	if w != nil {
		m.finishWindow(w)
	}
}

func (m *Manager) expireWindow(now time.Time) {
	m.mu.Lock()
	w := m.window
	over := w != nil && !now.Before(w.until)
	m.mu.Unlock()
	if w == nil {
		return
	}
	select {
	case <-w.agent.Done(): // nobody answers BlueZ any more
		over = true
	default:
	}
	// Somebody who opens or closes the window right now does it all.
	if over && m.pairing.TryLock() {
		defer m.pairing.Unlock()
		m.closeWindow()
	}
}

// tidy hides the box if an earlier run ended while it was visible.
func (m *Manager) tidy(ctx context.Context, state bluezState) {
	if !state.discoverable || !m.pairing.TryLock() {
		return
	}
	defer m.pairing.Unlock()
	m.mu.Lock()
	open := m.window != nil
	m.mu.Unlock()
	if !open {
		_ = m.bluez.visible(ctx, state.adapter, false, 0)
	}
}

func (m *Manager) finishWindow(w *window) {
	if err := m.bluez.visible(context.Background(), w.adapter, false, 0); err != nil {
		log.Printf("phone stream: hiding the box again: %v", err)
	}
	w.agent.Stop()
}

// checkWindow accepts a phone that has just paired, removes everything else
// that is no audio device, and ends the window in time.
func (m *Manager) checkWindow(ctx context.Context) {
	m.mu.Lock()
	w, state := m.window, m.state
	m.mu.Unlock()
	if w == nil {
		return
	}
	for _, d := range state.devices {
		if !d.paired || w.before[d.address] && d.connected {
			continue
		}
		m.mu.Lock()
		known := m.knownLocked(d.address)
		m.mu.Unlock()
		switch {
		case d.source && d.connected && !known:
			if err := m.bluez.set(ctx, d.path, "Device1", "Trusted", "b", "true"); err != nil {
				log.Printf("phone stream: pairing: %v", err)
				continue
			}
			if err := m.host.Paired(Phone{Address: d.address, Name: d.name}); err != nil {
				log.Printf("phone stream: pairing: %v", err)
				continue
			}
			log.Printf("phone stream: a phone was paired")
			m.mu.Lock()
			if !m.knownLocked(d.address) {
				m.phones = append(m.phones, Phone{Address: d.address, Name: d.name})
			}
			w.before[d.address] = true
			w.until = earlier(w.until, m.now().Add(pairedGrace))
			m.mu.Unlock()
		case d.resolved && !d.source && !d.sink && !w.paired[d.address]:
			log.Printf("phone stream: removed a device that is no phone")
			_ = m.bluez.remove(ctx, state.adapter, d.path)
		}
	}
}

func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// Forget unpairs a phone. The caller has removed it from its list.
func (m *Manager) Forget(ctx context.Context, address string) error {
	state, err := m.bluez.state(ctx)
	if err != nil {
		return nil // no Bluetooth; without the list it is not heard anyway
	}
	d, ok := state.find(address)
	if !ok {
		return nil
	}
	return m.bluez.remove(ctx, state.adapter, d.path)
}
