package phone

import "time"

// phase is where the phone stands towards the box.
type phase int

const (
	idle    phase = iota // sends nothing
	playing              // it is this phone that is heard
	paused               // paused on the phone or by its keys, but still the last to play
	yielded              // the box took over or the rules say no: a new start is needed
)

const (
	// A phone goes on sending silence for about three seconds after a pause.
	// Longer means that another of its apps plays than the one it tells about.
	stillSending = 10 * time.Second
	// A phone that ignores the pause starts its stream anew at once. That is
	// nobody pressing play.
	yieldGuard = 2 * time.Second
)

// tracker finds out when a phone starts and stops. Whether it sends audio
// decides; what it tells about its player only refines that, because phones
// tell nothing or something about another app.
type tracker struct {
	phase     phase
	streaming bool
	status    string
	since     time.Time // of the phase
}

func quiet(status string) bool { return status == "paused" || status == "stopped" }

func (t *tracker) enter(p phase, now time.Time) { t.phase, t.since = p, now }

// observe takes the present state. started is true when the phone begins to
// play and now asks for the speakers.
func (t *tracker) observe(streaming bool, status string, now time.Time) (started bool) {
	rose := streaming && !t.streaming
	resumed := streaming && status == "playing" && quiet(t.status)
	silenced := streaming && quiet(status) && t.status != "" && !quiet(t.status)
	t.streaming, t.status = streaming, status
	switch t.phase {
	case playing:
		if !streaming || silenced {
			t.enter(paused, now)
		}
	case idle, paused:
		if rose || resumed || t.phase == paused && streaming && now.Sub(t.since) >= stillSending {
			t.enter(playing, now)
			return true
		}
	case yielded:
		if resumed || rose && now.Sub(t.since) >= yieldGuard {
			t.enter(playing, now)
			return true
		}
	}
	return false
}

// yield takes the speakers away from the phone.
func (t *tracker) yield(now time.Time) {
	if t.phase != idle || t.streaming {
		t.enter(yielded, now)
	}
}

// expect is the play key of the box: what the phone sends from now on is
// wanted again, also when it never stopped sending.
func (t *tracker) expect(now time.Time) {
	if t.phase != playing {
		t.enter(paused, now.Add(-stillSending))
	}
}
