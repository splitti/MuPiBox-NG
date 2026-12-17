package server

import (
	"context"
	"log"
	"net"
	"strings"
	"time"
)

// internetState is what StartInternetMonitor last saw.
const (
	internetNotMonitored int32 = iota // tests and tools: fall back to Online
	internetUnknown                   // monitor started, first check pending
	internetOffline
	internetOnline
)

const (
	// The monitor wakes every 3 s without sending anything; it only looks
	// at the local interfaces. It dials out (one TCP connection, no data)
	// when one of these is true:
	//   - an outage is younger than 2 minutes (a boot, Wi-Fi reconnecting):
	//     every 3 s, so internet content appears within seconds;
	//   - a longer outage: every 15 s;
	//   - online: every 30 s, as a fallback;
	//   - the network changed (address gained, lost or replaced);
	//   - a stream stalled or failed (RequestInternetCheck), at most every 3 s.
	// Without any network address nothing is sent at all.
	internetCheckWake        = 3 * time.Second
	internetCheckFastFor     = 2 * time.Minute
	internetCheckSlowEvery   = 15 * time.Second
	internetCheckOnlineEvery = 30 * time.Second
	internetCheckTimeout     = 3 * time.Second
)

// internetCheckTargets are tried in order until one accepts a TCP
// connection; while online that is a single handshake per check. Both need
// DNS, which every internet provider needs as well.
var internetCheckTargets = []string{"apresolve.spotify.com:443", "one.one.one.one:443"}

// networkState is the free local precondition of a check: whether any
// interface is up with an address, and a fingerprint of those addresses
// (tests replace it).
var networkState = localNetworkState

// RequestInternetCheck asks for a check now, e.g. because a stream stalled.
// It never blocks; requests coalesce and run at most every 3 s.
func (a *API) RequestInternetCheck() {
	if ch := a.internetTrigger.Load(); ch != nil {
		select {
		case *ch <- struct{}{}:
		default:
		}
	}
}

// StartInternetMonitor keeps internetAvailable current for as long as ctx
// lives. Wi-Fi with an address is not the same as internet: after a boot
// DietPi reports the network online a minute before Wi-Fi reaches the
// internet, and a router may have no uplink.
func (a *API) StartInternetMonitor(ctx context.Context) {
	probe := a.InternetProbe
	if probe == nil {
		probe = probeInternet
	}
	readNetwork := networkState
	trigger := make(chan struct{}, 1)
	a.internetTrigger.Store(&trigger)
	a.internet.Store(internetUnknown)
	go func() {
		ticker := time.NewTicker(internetCheckWake)
		defer ticker.Stop()
		last := internetUnknown
		offlineSince := time.Now()
		var lastProbe time.Time
		lastNetwork := "unknown"
		requested := false
		for {
			now := time.Now()
			up, network := readNetwork()
			changed := network != lastNetwork
			lastNetwork = network
			state := last
			switch {
			case !up:
				// No address: nothing to dial, and an outage starts (again)
				// once one appears.
				state, offlineSince, requested = internetOffline, now, false
			case changed || (requested && now.Sub(lastProbe) >= internetCheckWake) ||
				now.Sub(lastProbe) >= internetCheckDelay(last, now.Sub(offlineSince)):
				requested = false
				lastProbe = now
				state = internetOffline
				if probe(ctx) {
					state = internetOnline
				}
				// Count the next cadence from this check, not from an
				// unrelated tick.
				ticker.Reset(internetCheckWake)
			}
			if ctx.Err() != nil {
				return
			}
			a.internet.Store(state)
			if state != last {
				log.Printf("internet: reachable=%t", state == internetOnline)
				if state == internetOffline && last == internetOnline {
					offlineSince = now
				}
				last = state
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-trigger:
				requested = true
			}
		}
	}()
}

func internetCheckDelay(state int32, offlineFor time.Duration) time.Duration {
	switch {
	case state == internetOnline:
		return internetCheckOnlineEvery
	case offlineFor < internetCheckFastFor:
		return internetCheckWake
	default:
		return internetCheckSlowEvery
	}
}

// internetAvailable combines the last internet check with the live interface
// state, so pulling the network hides internet content at once.
func (a *API) internetAvailable(online bool) bool {
	switch a.internet.Load() {
	case internetNotMonitored:
		return online
	case internetOnline:
		return online
	default:
		return false
	}
}

func probeInternet(ctx context.Context) bool {
	for _, target := range internetCheckTargets {
		dialCtx, cancel := context.WithTimeout(ctx, internetCheckTimeout)
		var dialer net.Dialer
		conn, err := dialer.DialContext(dialCtx, "tcp", target)
		cancel()
		if err == nil {
			_ = conn.Close()
			return true
		}
		if ctx.Err() != nil {
			return false
		}
	}
	return false
}

// localNetworkState mirrors networkAvailable and also returns the addresses
// of the usable interfaces, so a Wi-Fi reconnect or a new DHCP lease
// triggers a check.
func localNetworkState() (bool, string) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return false, ""
	}
	var parts []string
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil || len(addresses) == 0 {
			continue
		}
		for _, address := range addresses {
			parts = append(parts, iface.Name+"="+address.String())
		}
	}
	return len(parts) > 0, strings.Join(parts, ",")
}

// spotifySession is implemented by playback managers that know whether
// their player has a Spotify session (Soloist); others count as ready.
type spotifySession interface {
	SessionReady() bool
}

func (a *API) spotifyPlayerReady() bool {
	if a.Spotify == nil || !a.spotifyUseAllowed() {
		return false
	}
	if session, ok := a.Spotify.(spotifySession); ok {
		return session.SessionReady()
	}
	return true
}
