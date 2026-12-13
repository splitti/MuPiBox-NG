package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeSoloistRecovery struct {
	reachable atomic.Bool
	restarts  atomic.Int32
	probes    atomic.Int32
}

func (f *fakeSoloistRecovery) recovery(marker string) SoloistLoginRecovery {
	return SoloistLoginRecovery{
		MarkerPath: marker,
		Reachable: func(context.Context) bool {
			f.probes.Add(1)
			return f.reachable.Load()
		},
		Restart: func(context.Context) error {
			f.restarts.Add(1)
			return nil
		},
	}
}

func pairedMarker(t *testing.T) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "soloist-paired")
	if err := os.WriteFile(marker, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return marker
}

func TestSoloistRecoveryRestartsAStuckLoginOnceSpotifyIsReachable(t *testing.T) {
	m := NewSoloistManager("ws://unused")
	fake := &fakeSoloistRecovery{}
	recovery := fake.recovery(pairedMarker(t))
	var state soloistRecoveryState
	ctx := context.Background()

	// Boot: Soloist started before Wi-Fi had internet and reports no session.
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
	start := time.Now()

	m.recoverLoginOnce(ctx, recovery, &state, start.Add(5*time.Second))
	if fake.restarts.Load() != 0 || fake.probes.Load() != 0 {
		t.Fatalf("restarted or probed during the login grace: restarts=%d probes=%d", fake.restarts.Load(), fake.probes.Load())
	}
	m.recoverLoginOnce(ctx, recovery, &state, start.Add(20*time.Second))
	if fake.restarts.Load() != 0 {
		t.Fatal("restarted while Spotify was unreachable")
	}
	if state.restarts != 0 {
		t.Fatal("an unreachable probe used up a restart")
	}

	fake.reachable.Store(true)
	m.recoverLoginOnce(ctx, recovery, &state, start.Add(23*time.Second))
	if fake.restarts.Load() != 1 {
		t.Fatalf("restarts=%d, want 1 once Spotify became reachable", fake.restarts.Load())
	}
	m.recoverLoginOnce(ctx, recovery, &state, start.Add(26*time.Second))
	if fake.restarts.Load() != 1 {
		t.Fatal("restarted again before the backoff ran out")
	}
}

func TestSoloistRecoveryLeavesAnUnpairedBoxAlone(t *testing.T) {
	m := NewSoloistManager("ws://unused")
	fake := &fakeSoloistRecovery{}
	fake.reachable.Store(true)
	recovery := fake.recovery(filepath.Join(t.TempDir(), "soloist-paired"))
	var state soloistRecoveryState

	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
	m.recoverLoginOnce(context.Background(), recovery, &state, time.Now().Add(time.Hour))
	if fake.restarts.Load() != 0 {
		t.Fatal("restarted a Soloist that was never paired; pairing from the app would be interrupted")
	}
}

func TestSoloistRecoveryWaitsForAnAuthState(t *testing.T) {
	m := NewSoloistManager("ws://unused")
	fake := &fakeSoloistRecovery{}
	fake.reachable.Store(true)
	recovery := fake.recovery(pairedMarker(t))
	var state soloistRecoveryState

	// Not connected yet, and after a reconnect before the first auth_state.
	m.recoverLoginOnce(context.Background(), recovery, &state, time.Now().Add(time.Hour))
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
	m.resetLoginState()
	m.recoverLoginOnce(context.Background(), recovery, &state, time.Now().Add(time.Hour))
	if fake.restarts.Load() != 0 {
		t.Fatal("restarted without knowing the current login state")
	}
}

func TestSoloistRecoveryBacksOffAndGivesUp(t *testing.T) {
	m := NewSoloistManager("ws://unused")
	fake := &fakeSoloistRecovery{}
	fake.reachable.Store(true)
	recovery := fake.recovery(pairedMarker(t))
	var state soloistRecoveryState
	ctx := context.Background()

	// Every restarted process again reports no session (the session is
	// gone for good, e.g. revoked in the Spotify account).
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
	start := time.Now()
	var restartedAt []time.Duration
	for elapsed := soloistLoginGrace; elapsed < 2*time.Hour; elapsed += soloistRecoveryTick {
		before := fake.restarts.Load()
		m.recoverLoginOnce(ctx, recovery, &state, start.Add(elapsed))
		if fake.restarts.Load() != before {
			restartedAt = append(restartedAt, elapsed)
			m.resetLoginState()
			m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
		}
	}
	if len(restartedAt) != soloistMaxRestarts {
		t.Fatalf("restarted %d times, want %d: %v", len(restartedAt), soloistMaxRestarts, restartedAt)
	}
	for i := 1; i < len(restartedAt); i++ {
		if gap := restartedAt[i] - restartedAt[i-1]; gap < soloistRestartBackoff<<(i-1) {
			t.Fatalf("restart %d came %s after the previous one, want at least %s", i+1, gap, soloistRestartBackoff<<(i-1))
		}
	}
}

func TestSoloistRecoveryResetsAfterALoginAndRemembersThePairing(t *testing.T) {
	m := NewSoloistManager("ws://unused")
	fake := &fakeSoloistRecovery{}
	fake.reachable.Store(true)
	marker := filepath.Join(t.TempDir(), "soloist-paired")
	recovery := fake.recovery(marker)
	var state soloistRecoveryState
	ctx := context.Background()

	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: true})
	m.recoverLoginOnce(ctx, recovery, &state, time.Now())
	if raw, err := os.ReadFile(marker); err != nil || strings.TrimSpace(string(raw)) != "1" {
		t.Fatalf("pairing marker not written: %q, %v", raw, err)
	}
	if info, err := os.Stat(marker); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("marker mode: %v, %v", info, err)
	}

	state.restarts, state.nextRestart = soloistMaxRestarts, time.Now().Add(time.Hour)
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: true})
	m.recoverLoginOnce(ctx, recovery, &state, time.Now())
	if state.restarts != 0 || !state.nextRestart.IsZero() {
		t.Fatalf("a login did not reset the restart budget: %+v", state)
	}

	// Losing the session later (e.g. Wi-Fi dropped) starts a new grace.
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
	lost := time.Now()
	m.recoverLoginOnce(ctx, recovery, &state, lost.Add(soloistLoginGrace/2))
	if fake.restarts.Load() != 0 {
		t.Fatal("restarted within the grace after losing the session")
	}
	m.recoverLoginOnce(ctx, recovery, &state, lost.Add(soloistLoginGrace+time.Second))
	if fake.restarts.Load() != 1 {
		t.Fatalf("restarts=%d after the session stayed lost, want 1", fake.restarts.Load())
	}
}

func TestSoloistRecoveryKeepsTheStartOfALoggedOutPeriod(t *testing.T) {
	m := NewSoloistManager("ws://unused")
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
	first := m.loginState().loggedOutSince
	time.Sleep(2 * time.Millisecond)
	// get_auth_state answers and device changes repeat auth_state.
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: false})
	if got := m.loginState().loggedOutSince; !got.Equal(first) {
		t.Fatalf("a repeated logged-out auth_state moved the start from %v to %v", first, got)
	}
}

// TestSoloistManagerLearnsTheLoginOfARestartedSoloist covers the event
// stream: after the connection drops because Soloist restarted, the manager
// reconnects within about a second and reports the new process's login.
func TestSoloistManagerLearnsTheLoginOfARestartedSoloist(t *testing.T) {
	var connections atomic.Int32
	drop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		n := connections.Add(1)
		state := `{"type":"auth_state","logged_in":false,"is_active":false}`
		if n > 1 {
			state = `{"type":"auth_state","logged_in":true,"is_active":false}`
		}
		if err := conn.Write(r.Context(), websocket.MessageText, []byte(state)); err != nil {
			return
		}
		if n == 1 {
			<-drop
			return
		}
		_, _, _ = conn.Read(r.Context())
	}))
	defer server.Close()
	defer func() {
		select {
		case <-drop:
		default:
			close(drop)
		}
	}()

	m := NewSoloistManager("ws" + strings.TrimPrefix(server.URL, "http"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()

	waitUntil(t, 2*time.Second, func() bool { return m.loginState().known })
	if m.loginState().loggedIn {
		t.Fatal("first process should report no session")
	}
	close(drop)
	waitUntil(t, 2500*time.Millisecond, func() bool { s := m.loginState(); return s.known && s.loggedIn })
	cancel()
	<-done
}

func waitUntil(t *testing.T, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}
