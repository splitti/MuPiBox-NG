package blereader

import (
	"context"
	"errors"
	"sync"
	"time"

	"mupibox/internal/rfid"
)

// Type names this reader; it is not one of the wired types a box settings
// file may hold, so older versions never see it.
const Type rfid.ReaderType = "ble"

const (
	bluez       = "org.bluez"
	adapterPath = "/org/bluez/hci0"
	retryEvery  = 5 * time.Second
)

// State is what the admin page shows.
type State struct {
	Listening bool       `json:"listening"`
	Problem   string     `json:"problem,omitempty"` // "", "bluetooth", "bus"
	Battery   int        `json:"battery,omitempty"`
	LastHeard *time.Time `json:"last_heard,omitempty"`
}

// Reader listens for the wireless card reader.
type Reader struct {
	key     []byte
	address string
	events  chan rfid.TagEvent
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once

	mu       sync.Mutex
	state    State
	presence bool
	lastUID  string
	seenAt   time.Time
	wanted   func() bool
}

// Start listens until Close. A missing adapter or bus is not an error: it is
// shown and tried again.
func Start(key string) *Reader { return start(key, systemBusAddress()) }

func start(key, address string) *Reader {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Reader{key: []byte(key), address: address, events: make(chan rfid.TagEvent, 8), cancel: cancel, done: make(chan struct{})}
	go r.run(ctx)
	return r
}

// Events delivers the cards.
func (r *Reader) Events() <-chan rfid.TagEvent { return r.events }

// Close stops listening; the search ends with the connection.
func (r *Reader) Close() error {
	r.once.Do(func() { r.cancel(); <-r.done })
	return nil
}

// ReportRemovals implements rfid.RemovalReporter.
func (r *Reader) ReportRemovals(wanted func() bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wanted = wanted
}

// Info implements rfid.Reader.
func (r *Reader) Info() rfid.ReaderInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	status := rfid.ReaderStatusDisconnected
	if r.state.Listening {
		status = rfid.ReaderStatusConnected
	}
	return rfid.ReaderInfo{ReaderID: "ble", Type: Type, Name: "MuPi BLE NFC", Status: status,
		LastTagUID: r.lastUID, LastSeenAt: r.seenAt, ReportsRemoval: r.presence && r.wanted != nil && r.wanted()}
}

// State tells how listening goes.
func (r *Reader) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

func (r *Reader) note(listening bool, problem string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state.Listening, r.state.Problem = listening, problem
}

func (r *Reader) run(ctx context.Context) {
	defer close(r.done)
	defer close(r.events)
	t := &tracker{}
	for {
		err := r.listen(ctx, t)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			r.note(false, "bus")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryEvery):
		}
	}
}

// listen serves one bus connection until it breaks.
func (r *Reader) listen(ctx context.Context, t *tracker) error {
	b, err := dialBus(r.address)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	incoming := make(chan message, 32)
	broken := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			m, err := b.next()
			if err != nil {
				broken <- err
				return
			}
			select {
			case incoming <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); b.close(); wg.Wait() }()

	for _, rule := range []string{
		"type='signal',sender='org.bluez',interface='org.freedesktop.DBus.ObjectManager'",
		"type='signal',sender='org.bluez',interface='org.freedesktop.DBus.Properties',member='PropertiesChanged'",
		"type='signal',sender='org.freedesktop.DBus',member='NameOwnerChanged',arg0='org.bluez'",
	} {
		var body encoder
		body.string(rule)
		if _, err := b.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", body.b); err != nil {
			return err
		}
	}

	var pending uint32 // serial of the StartDiscovery that is waiting
	search := func() error {
		// Filtered by nothing but transport, with repeats: BlueZ then also
		// reports the reader, which says it is neither connectable nor
		// discoverable.
		if _, err := b.call(bluez, adapterPath, "org.bluez.Adapter1", "SetDiscoveryFilter", "a{sv}", discoveryFilter()); err != nil {
			return err
		}
		pending, err = b.call(bluez, adapterPath, "org.bluez.Adapter1", "StartDiscovery", "", nil)
		return err
	}
	if err := search(); err != nil {
		return err
	}
	listening := false
	lost := func() { listening = false; r.note(false, "bluetooth") }
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastTry := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-broken:
			return err
		case now := <-ticker.C:
			switch {
			case listening:
				if !r.deliver(ctx, t.tick(now)) {
					return nil
				}
			case now.Sub(lastTry) >= retryEvery:
				lastTry = now
				if err := search(); err != nil {
					return err
				}
			}
		case m := <-incoming:
			switch {
			case m.replySerial != 0 && m.replySerial == pending:
				pending = 0
				if m.kind == typeError && m.errorName != "org.bluez.Error.InProgress" {
					lost()
					continue
				}
				listening = true
				t.resume(time.Now())
				r.note(true, "")
			case m.kind != typeSignal:
			case m.member == "NameOwnerChanged":
				lost()
			case m.member == "InterfacesRemoved" && len(m.body) > 0 && m.body[0] == adapterPath:
				lost()
			default:
				if powered, ok := adapterPowered(m); ok && !powered {
					lost()
					continue
				}
				if !r.deliver(ctx, r.heard(t, m, time.Now())) {
					return nil
				}
			}
		}
	}
}

// heard reads the manufacturer data of a found or changed device.
func (r *Reader) heard(t *tracker, m message, now time.Time) []event {
	a, ok := Parse(manufacturerData(m), r.key)
	if !ok {
		return nil
	}
	events := t.feed(a, now)
	r.mu.Lock()
	r.presence = t.presence
	r.state.Battery, r.state.LastHeard = min(a.Battery, 100), &now
	r.mu.Unlock()
	return events
}

// deliver hands the events on; false when the reader is closing.
func (r *Reader) deliver(ctx context.Context, events []event) bool {
	for _, e := range events {
		now := time.Now()
		r.mu.Lock()
		wanted := r.wanted
		if !e.removed {
			r.lastUID, r.seenAt = e.uid, now
		}
		r.mu.Unlock()
		if e.removed && (wanted == nil || !wanted()) {
			continue
		}
		select {
		case r.events <- rfid.TagEvent{ReaderID: "ble", TagUID: e.uid, At: now, Removed: e.removed}:
		case <-ctx.Done():
			return false
		}
	}
	return true
}

func properties(m message) map[any]any {
	switch {
	case m.member == "PropertiesChanged" && len(m.body) >= 2 && m.body[0] == "org.bluez.Device1":
		p, _ := m.body[1].(map[any]any)
		return p
	case m.member == "InterfacesAdded" && len(m.body) >= 2:
		ifaces, _ := m.body[1].(map[any]any)
		p, _ := ifaces["org.bluez.Device1"].(map[any]any)
		return p
	}
	return nil
}

func manufacturerData(m message) []byte {
	data, _ := properties(m)["ManufacturerData"].(map[any]any)
	payload, _ := data[uint16(CompanyID)].([]byte)
	return payload
}

func adapterPowered(m message) (powered, ok bool) {
	if m.member != "PropertiesChanged" || m.path != adapterPath || len(m.body) < 2 || m.body[0] != "org.bluez.Adapter1" {
		return false, false
	}
	p, _ := m.body[1].(map[any]any)
	powered, ok = p["Powered"].(bool)
	return powered, ok
}

// discoveryFilter is {"Transport": "le", "DuplicateData": true}.
func discoveryFilter() []byte {
	var entries encoder
	entries.string("Transport")
	entries.signature("s")
	entries.string("le")
	entries.align(8)
	entries.string("DuplicateData")
	entries.signature("b")
	entries.uint32(1)
	var out encoder
	out.uint32(uint32(len(entries.b)))
	out.align(8) // the entries start here, so their alignment holds
	out.b = append(out.b, entries.b...)
	return out.b
}

// ErrNoKey: listening needs the shared key.
var ErrNoKey = errors.New("set the key of the reader first")
