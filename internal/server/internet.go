package server

import (
	"context"
	"log"
	"net"
	"strings"
	"time"

	"mupibox/internal/artwork"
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
	//   - a longer outage: every 15 s, in standby every minute;
	//   - online: every 2 minutes, in standby every 5 minutes, as a fallback;
	//   - the network changed (address gained, lost or replaced);
	//   - a stream stalled or failed, or standby ended
	//     (RequestInternetCheck), at most every 3 s.
	// A connection the box opened to a public address for other reasons
	// (covers, podcasts, ARD Sounds) proves the same and replaces a check.
	// Without any network address nothing is sent at all.
	internetCheckWake           = 3 * time.Second
	internetCheckFastFor        = 2 * time.Minute
	internetCheckSlowEvery      = 15 * time.Second
	internetCheckStandbyOffline = time.Minute
	internetCheckOnlineEvery    = 2 * time.Minute
	internetCheckStandbyOnline  = 5 * time.Minute
	internetCheckTimeout        = 3 * time.Second
)

// internetCheckTargets returns the hosts tried in order until one accepts a
// TCP connection; while online that is a single handshake per check. All need
// DNS, which every internet provider needs as well. Spotify is contacted only
// while it is enabled and its terms are confirmed. Otherwise the box's own
// release host is the fallback for networks that block the first target.
func internetCheckTargets(spotifyAllowed bool) []string {
	if spotifyAllowed {
		return []string{"apresolve.spotify.com:443", "one.one.one.one:443"}
	}
	return []string{"one.one.one.one:443", "releases.mupibox.de:443"}
}

// networkState is the free local precondition of a check: whether any
// interface is up with an address, and a fingerprint of those addresses
// (tests replace it).
var networkState = localNetworkState

// lastPublicConnection is when the box last connected to a public address for
// another reason (tests replace it).
var lastPublicConnection = artwork.LastPublicConnection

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
		probe = func(ctx context.Context) bool {
			// Read the permission for every check: it can change at runtime.
			return probeInternet(ctx, internetCheckTargets(a.spotifyUseAllowed()), dialInternetTarget)
		}
	}
	readNetwork, readPublic := networkState, lastPublicConnection
	trigger := make(chan struct{}, 1)
	a.internetTrigger.Store(&trigger)
	a.internet.Store(internetUnknown)
	go func() {
		ticker := time.NewTicker(internetCheckWake)
		defer ticker.Stop()
		last := internetUnknown
		offlineSince := time.Now()
		var lastProbe time.Time // also moved on by readPublic
		lastNetwork := "unknown"
		requested := false
		for {
			now := time.Now()
			up, network := readNetwork()
			changed := network != lastNetwork
			lastNetwork = network
			state := last
			public := readPublic()
			switch {
			case !up:
				// No address: nothing to dial, and an outage starts (again)
				// once one appears.
				state, offlineSince, requested = internetOffline, now, false
			case !changed && !requested && public.After(lastProbe):
				state, lastProbe = internetOnline, public
			case changed || (requested && now.Sub(lastProbe) >= internetCheckWake) ||
				now.Sub(lastProbe) >= internetCheckDelay(last, now.Sub(offlineSince), a.internetStandby.Load()):
				requested = false
				state = internetOffline
				if probe(ctx) {
					state = internetOnline
				}
				// A failed check can take several seconds. Only a
				// connection made after it is newer evidence.
				lastProbe = time.Now()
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

func internetCheckDelay(state int32, offlineFor time.Duration, standby bool) time.Duration {
	switch {
	case state == internetOnline && standby:
		return internetCheckStandbyOnline
	case state == internetOnline:
		return internetCheckOnlineEvery
	case offlineFor < internetCheckFastFor:
		return internetCheckWake
	case standby:
		return internetCheckStandbyOffline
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

func dialInternetTarget(ctx context.Context, target string) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "tcp", target)
}

func probeInternet(ctx context.Context, targets []string, dial func(context.Context, string) (net.Conn, error)) bool {
	for _, target := range targets {
		dialCtx, cancel := context.WithTimeout(ctx, internetCheckTimeout)
		conn, err := dial(dialCtx, target)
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
