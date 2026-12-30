package server

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The onboard Wi-Fi chip of the Pi can stop answering its driver; only a
// restart brings it back (NG#156). The chip itself is asked, not the network:
// on the road no known network is in reach and nothing is wrong. Off unless
// parents switch it on.

const (
	wifiWatchInterval = time.Minute
	wifiWatchTimeout  = 10 * time.Second
	wifiWatchFailures = 5
	wifiWatchPause    = time.Hour
	wifiWatchPerDay   = 3
)

type wifiProbe int

const (
	wifiUnknown wifiProbe = iota // no such chip, switched off, or the question failed
	wifiAnswers
	wifiSilent
)

// wifiWatch decides; everything it needs is handed in.
type wifiWatch struct {
	answered bool // since the start: a chip that never did is not brought back by a restart
	failures int
}

func (w *wifiWatch) dead(p wifiProbe) bool {
	switch p {
	case wifiAnswers:
		w.answered, w.failures = true, 0
	case wifiSilent:
		if w.answered {
			w.failures++
		}
	default:
		w.failures = 0
	}
	return w.failures >= wifiWatchFailures
}

// wifiRestartAllowed drops restarts older than a day and limits the rest. A
// time in the future comes from a wrong clock and counts as just now.
func wifiRestartAllowed(restarts []time.Time, now time.Time) ([]time.Time, bool) {
	recent := slices.DeleteFunc(slices.Clone(restarts), func(t time.Time) bool { return now.Sub(t) >= 24*time.Hour })
	for _, t := range recent {
		if now.Sub(t) < wifiWatchPause {
			return recent, false
		}
	}
	return recent, len(recent) < wifiWatchPerDay
}

// brcmWiFi finds the onboard chip. up is false while it is switched off, and
// wired is true when the box also has a working network cable.
func brcmWiFi(sys string) (iface string, up, wired bool) {
	entries, _ := os.ReadDir(sys)
	for _, e := range entries {
		base := filepath.Join(sys, e.Name())
		driver, err := filepath.EvalSymlinks(filepath.Join(base, "device", "driver"))
		if err != nil {
			continue // bridges, tunnels
		}
		if filepath.Base(driver) == "brcmfmac" {
			raw, _ := os.ReadFile(filepath.Join(base, "flags"))
			flags, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 0, 32)
			iface, up = e.Name(), err == nil && flags&1 != 0
			continue
		}
		state, _ := os.ReadFile(filepath.Join(base, "operstate"))
		wired = wired || strings.TrimSpace(string(state)) == "up"
	}
	return iface, up, wired
}

// readWiFiInfo: the kernel asks the chip for its transmit power here, with and
// without a connection. The line is missing when the chip does not answer.
func readWiFiInfo(iface string) wifiProbe {
	ctx, cancel := context.WithTimeout(context.Background(), wifiWatchTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "iw", "dev", iface, "info").Output()
	return wifiInfoResult(string(out), err, ctx.Err() != nil)
}

func wifiInfoResult(out string, err error, timedOut bool) wifiProbe {
	switch {
	case timedOut:
		return wifiSilent
	case err != nil:
		return wifiUnknown
	case strings.Contains(out, "txpower"):
		return wifiAnswers
	case strings.Contains(out, "Interface"):
		return wifiSilent
	}
	return wifiUnknown
}

// StartWiFiWatchdog runs until ctx ends.
func (a *API) StartWiFiWatchdog(ctx context.Context) {
	if a.Store == nil || a.Connectivity == nil {
		return
	}
	go a.watchWiFi(ctx, wifiWatchInterval, "/sys/class/net", readWiFiInfo, func(ctx context.Context) error {
		return a.schedulePowerWithReason(ctx, "reboot", "wifi")
	})
}

func (a *API) watchWiFi(ctx context.Context, every time.Duration, sys string, ask func(string) wifiProbe, restart func(context.Context) error) {
	var watch wifiWatch
	var answer chan wifiProbe // a question that hangs in the kernel stays the only one
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		settings, err := a.Store.WiFiWatchdog()
		if err != nil || !settings.Restart {
			watch.failures = 0
			continue
		}
		iface, up, wired := brcmWiFi(sys)
		if iface == "" || !up {
			watch.dead(wifiUnknown)
			continue
		}
		if answer == nil {
			answer = make(chan wifiProbe, 1)
			go func(answer chan<- wifiProbe) { answer <- ask(iface) }(answer)
		}
		result := wifiSilent
		timer := time.NewTimer(min(every, wifiWatchTimeout+2*time.Second))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case result = <-answer:
			answer = nil
		case <-timer.C:
		}
		timer.Stop()
		if !watch.dead(result) {
			continue
		}
		if watch.failures == wifiWatchFailures {
			log.Printf("wifi watchdog: %s does not answer", iface)
		}
		now := time.Now()
		restarts, allowed := wifiRestartAllowed(settings.Restarts, now)
		// Nothing is lost by waiting: the next minute asks again.
		if !allowed || wired || a.inStandby() || a.alarmWithin(now, 15*time.Minute) || systemUpdateRunning() != nil || a.idleAudioActive(true) {
			continue
		}
		// Written first: a restart that is not on record could repeat for ever.
		settings.Restarts = append(restarts, now)
		if err := a.Store.SaveWiFiWatchdog(settings); err != nil {
			log.Printf("wifi watchdog: %v", err)
			continue
		}
		log.Printf("wifi watchdog: restarting the box")
		call, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := restart(call); err != nil {
			log.Printf("wifi watchdog: restart: %v", err)
		}
		cancel()
	}
}
