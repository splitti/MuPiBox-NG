package spotify

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net"
	"os"
	"time"
)

// SoloistLoginRecovery restarts Soloist when it has no Spotify session
// although Spotify is reachable. Soloist reads its stored session once at
// start and does not retry a failed login, and its WebSocket API has no login
// command. On DietPi network-online.target is reached before Wi-Fi has
// internet (ifupdown-wait-online is off), so after a reboot Soloist often
// tried its only login a minute too early and Spotify stayed unavailable
// until someone restarted it.
type SoloistLoginRecovery struct {
	// MarkerPath is created once Soloist reported a session on this box. A
	// box that was never paired is left alone while it waits for the app.
	MarkerPath string
	// Reachable reports whether this box can reach Spotify right now.
	Reachable func(context.Context) bool
	// Restart restarts the Soloist process.
	Restart func(context.Context) error
}

const (
	// soloistLoginGrace is how long Soloist may report no session before it
	// counts as stuck: a fresh process reports logged_in=false on connect and
	// usually logs in a second later.
	soloistLoginGrace     = 15 * time.Second
	soloistRecoveryTick   = 3 * time.Second
	soloistRestartBackoff = 30 * time.Second
	soloistMaxRestarts    = 5
	// soloistMaxReconnectDelay bounds how long the event stream waits for a
	// restarted Soloist; dialing the local socket costs nothing.
	soloistMaxReconnectDelay = 8 * time.Second
)

// soloistLoginState is what the event stream knows about the running Soloist.
type soloistLoginState struct {
	known          bool // an auth_state arrived on the current connection
	loggedIn       bool
	loggedOutSince time.Time
}

// soloistRecoveryState lives in the recovery goroutine only.
type soloistRecoveryState struct {
	restarts    int
	nextRestart time.Time
	markerSaved bool
}

// SetLoginRecovery enables SoloistLoginRecovery; call it before Run.
func (m *SoloistManager) SetLoginRecovery(recovery SoloistLoginRecovery) {
	m.mu.Lock()
	m.recovery = &recovery
	m.mu.Unlock()
}

func (m *SoloistManager) loginRecovery() *SoloistLoginRecovery {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.recovery
}

func (m *SoloistManager) loginState() soloistLoginState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.login
}

// resetLoginState forgets the login whenever the event connection opens or
// closes: a new connection may belong to a new Soloist process.
func (m *SoloistManager) resetLoginState() {
	m.mu.Lock()
	m.login = soloistLoginState{}
	m.mu.Unlock()
}

func (m *SoloistManager) recoverLogin(ctx context.Context, recovery SoloistLoginRecovery, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var state soloistRecoveryState
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		m.recoverLoginOnce(ctx, recovery, &state, time.Now())
	}
}

func (m *SoloistManager) recoverLoginOnce(ctx context.Context, recovery SoloistLoginRecovery, state *soloistRecoveryState, now time.Time) {
	login := m.loginState()
	if !login.known {
		return
	}
	if login.loggedIn {
		state.restarts, state.nextRestart = 0, time.Time{}
		if !state.markerSaved {
			state.markerSaved = saveSoloistMarker(recovery.MarkerPath) == nil
		}
		return
	}
	if now.Sub(login.loggedOutSince) < soloistLoginGrace || now.Before(state.nextRestart) || state.restarts >= soloistMaxRestarts {
		return
	}
	if _, err := os.Stat(recovery.MarkerPath); err != nil {
		return
	}
	if !recovery.Reachable(ctx) {
		return
	}
	state.restarts++
	state.nextRestart = now.Add(soloistRestartBackoff << (state.restarts - 1))
	log.Printf("spotify: Soloist has no Spotify session although Spotify is reachable; restarting it (%d/%d)", state.restarts, soloistMaxRestarts)
	if err := recovery.Restart(ctx); err != nil {
		log.Printf("spotify: Soloist restart failed: %v", err)
	}
}

func saveSoloistMarker(path string) error {
	if path == "" {
		return errors.New("no marker path")
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.WriteFile(path, []byte("1\n"), 0o600)
}

// SpotifyReachable reports whether Spotify's access point resolver accepts a
// TCP connection, which needs working DNS and a route to the internet.
func SpotifyReachable(ctx context.Context) bool {
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", "apresolve.spotify.com:443")
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// SessionReady reports whether the running Soloist has a Spotify session.
func (m *SoloistManager) SessionReady() bool {
	login := m.loginState()
	return login.known && login.loggedIn
}
