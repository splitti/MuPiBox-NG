package gpio

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// keyTest plays edges in virtual time.
type keyTest struct {
	mu    sync.Mutex
	got   []string
	lines []*SimulatedLine
}

func (k *keyTest) set(i int, pressed bool) { k.lines[i].Inject(Edge{Pressed: pressed, At: time.Now()}) }
func (k *keyTest) take() []string {
	synctest.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	out := k.got
	k.got = nil
	return out
}

func runKey(t *testing.T, contacts int, repeat bool, long map[Press]bool, play func(k *keyTest)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		b, test := &SimulatedBackend{}, &keyTest{}
		cfg := KeyConfig{Hold: time.Second, Repeat: repeat, HasLong: long, Lines: make([]KeyLine, contacts)}
		key, err := NewKey(b, cfg, func(p Press, long bool) {
			name := map[Press]string{PressA: "A", PressB: "B", PressAB: "AB"}[p]
			if long {
				name += " long"
			}
			test.mu.Lock()
			test.got = append(test.got, name)
			test.mu.Unlock()
		})
		if err != nil {
			t.Fatal(err)
		}
		defer key.Close()
		test.lines = b.Lines()
		play(test)
	})
}

func want(t *testing.T, k *keyTest, names ...string) {
	t.Helper()
	if got := k.take(); !slices.Equal(got, names) {
		t.Fatalf("got %v, want %v", got, names)
	}
}

const tap = 50 * time.Millisecond

func TestKeyWithoutLongActsAtOnce(t *testing.T) {
	runKey(t, 1, false, nil, func(k *keyTest) {
		k.set(0, true)
		time.Sleep(tap)
		want(t, k, "A")
		time.Sleep(3 * time.Second)
		k.set(0, false)
		time.Sleep(tap)
		want(t, k)
	})
}

func TestKeyShortAndLong(t *testing.T) {
	runKey(t, 1, false, map[Press]bool{PressA: true}, func(k *keyTest) {
		k.set(0, true)
		time.Sleep(tap)
		want(t, k)
		k.set(0, false)
		time.Sleep(tap)
		want(t, k, "A")
		k.set(0, true)
		time.Sleep(1100 * time.Millisecond)
		want(t, k, "A long") // while still held
		time.Sleep(2 * time.Second)
		k.set(0, false)
		time.Sleep(tap)
		want(t, k)
	})
}

func TestKeyRepeats(t *testing.T) {
	runKey(t, 1, true, nil, func(k *keyTest) {
		k.set(0, true)
		time.Sleep(1600 * time.Millisecond) // at once, at 1.02 s, 1.27 s, 1.52 s
		want(t, k, "A", "A", "A", "A")
		k.set(0, false)
		time.Sleep(2 * time.Second)
		want(t, k)
	})
	runKey(t, 1, true, map[Press]bool{PressA: true}, func(k *keyTest) {
		k.set(0, true)
		time.Sleep(1300 * time.Millisecond)
		want(t, k, "A long", "A long")
	})
}

func TestKeyBounce(t *testing.T) {
	runKey(t, 1, false, nil, func(k *keyTest) {
		for i := range 5 {
			k.set(0, i%2 == 0)
			time.Sleep(3 * time.Millisecond)
		}
		time.Sleep(tap)
		want(t, k, "A")
		for i := range 5 {
			k.set(0, i%2 == 1)
			time.Sleep(3 * time.Millisecond)
		}
		time.Sleep(tap)
		want(t, k)
	})
}

func TestDoubleKey(t *testing.T) {
	all := map[Press]bool{PressA: true, PressB: true, PressAB: true}
	both := func(k *keyTest, held time.Duration) {
		k.set(0, true)
		time.Sleep(tap)
		k.set(1, true)
		time.Sleep(held)
		k.set(0, false)
		time.Sleep(tap)
		k.set(1, false)
		time.Sleep(tap)
	}
	runKey(t, 2, true, all, func(k *keyTest) {
		k.set(1, true)
		time.Sleep(tap)
		k.set(1, false)
		time.Sleep(tap)
		want(t, k, "B")
		both(k, tap)
		want(t, k, "AB")
		both(k, 2*time.Second) // never repeats
		want(t, k, "AB long")
		// The second contact during a long press changes nothing.
		k.set(0, true)
		time.Sleep(1100 * time.Millisecond)
		want(t, k, "A long")
		k.set(1, true)
		time.Sleep(2 * time.Second)
		k.set(0, false)
		k.set(1, false)
		time.Sleep(tap)
		want(t, k)
		k.set(0, true)
		time.Sleep(tap)
		k.set(0, false)
		time.Sleep(tap)
		want(t, k, "A")
	})
}

// A contact that reports its real state stops a repeat even without a release edge.
type statefulBackend struct {
	SimulatedBackend
	mu      sync.Mutex
	pressed bool
	err     error
}
type statefulLine struct {
	*SimulatedLine
	b *statefulBackend
}

func (l statefulLine) Pressed() (bool, error) {
	l.b.mu.Lock()
	defer l.b.mu.Unlock()
	return l.b.pressed, l.b.err
}
func (b *statefulBackend) OpenInputLine(chip string, offset int, pull PullMode, low bool) (Line, error) {
	line, err := b.SimulatedBackend.OpenInputLine(chip, offset, pull, low)
	return statefulLine{line.(*SimulatedLine), b}, err
}
func (b *statefulBackend) set(pressed bool, err error) {
	b.mu.Lock()
	b.pressed, b.err = pressed, err
	b.mu.Unlock()
}

func TestKeyLostRelease(t *testing.T) {
	for _, broken := range []error{nil, errors.New("line gone")} {
		synctest.Test(t, func(t *testing.T) {
			b, count := &statefulBackend{}, 0
			key, err := NewKey(b, KeyConfig{Hold: time.Second, Repeat: true, Lines: []KeyLine{{Offset: 5}}}, func(Press, bool) { count++ })
			if err != nil {
				t.Fatal(err)
			}
			defer key.Close()
			b.set(true, nil)
			b.Lines()[0].Inject(Edge{Pressed: true, At: time.Now()})
			time.Sleep(1100 * time.Millisecond)
			b.set(false, broken)
			time.Sleep(5 * time.Second)
			synctest.Wait()
			if count != 2 {
				t.Fatalf("%d actions after a lost release", count)
			}
		})
	}
}
