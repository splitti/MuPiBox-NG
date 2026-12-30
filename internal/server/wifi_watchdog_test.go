package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/store"
)

func fakeNet(t *testing.T, flags, cable string) string {
	t.Helper()
	root := t.TempDir()
	for name, driver := range map[string]string{"wlan0": "brcmfmac", "eth0": "bcmgenet"} {
		base := filepath.Join(root, "net", name)
		if err := os.MkdirAll(filepath.Join(base, "device"), 0755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, "drivers", driver)
		if err := os.MkdirAll(target, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(base, "device", "driver")); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(base, "flags"), []byte(flags+"\n"), 0644)
		_ = os.WriteFile(filepath.Join(base, "operstate"), []byte(cable+"\n"), 0644)
	}
	_ = os.MkdirAll(filepath.Join(root, "net", "lo"), 0755)
	return filepath.Join(root, "net")
}

func TestWiFiWatchTellsADeadChipFromNoNetwork(t *testing.T) {
	const away = "Interface wlan0\n\ttype managed\n\ttxpower 31.00 dBm\n"
	for _, c := range []struct {
		out     string
		err     error
		timeout bool
		want    wifiProbe
	}{
		{away, nil, false, wifiAnswers}, // no network in reach
		{"Interface wlan0\n\ttype managed\n", nil, false, wifiSilent},
		{"", errors.New("killed"), true, wifiSilent},
		{"", errors.New("not found"), false, wifiUnknown},
		{"", nil, false, wifiUnknown},
	} {
		if got := wifiInfoResult(c.out, c.err, c.timeout); got != c.want {
			t.Errorf("%q %v: %v", c.out, c.err, got)
		}
	}
	var w wifiWatch
	for range 20 {
		if w.dead(wifiSilent) {
			t.Fatal("a chip that never answered must not restart the box")
		}
	}
	w.dead(wifiAnswers)
	for i := 1; i <= wifiWatchFailures; i++ {
		if w.dead(wifiSilent) != (i == wifiWatchFailures) {
			t.Fatal(i)
		}
	}
	if w.dead(wifiAnswers) || w.dead(wifiSilent) {
		t.Fatal("an answer starts the count again")
	}
}

func TestWiFiRestartsAreLimited(t *testing.T) {
	now := time.Now()
	ago := func(h ...float64) (out []time.Time) {
		for _, v := range h {
			out = append(out, now.Add(-time.Duration(v*float64(time.Hour))))
		}
		return
	}
	for _, c := range []struct {
		in   []time.Time
		keep int
		ok   bool
	}{{nil, 0, true}, {ago(0.5), 1, false}, {ago(2), 1, true}, {ago(20, 10, 2), 3, false}, {ago(25, 10, 2), 2, true}, {ago(-5), 1, false}} {
		if kept, ok := wifiRestartAllowed(c.in, now); ok != c.ok || len(kept) != c.keep {
			t.Errorf("%v: %v %v", c.in, kept, ok)
		}
	}
}

func TestWiFiWatchdogRestartsOnce(t *testing.T) {
	run := func(sys string, on bool) int {
		db := parentalTestSettings(t, store.ParentalControlSettings{})
		if err := db.SaveWiFiWatchdog(store.WiFiWatchdog{Restart: on}); err != nil {
			t.Fatal(err)
		}
		a := &API{Store: db}
		asked, restarts := 0, 0
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		a.watchWiFi(ctx, 5*time.Millisecond, sys, func(string) wifiProbe {
			if asked++; asked == 1 {
				return wifiAnswers
			}
			return wifiSilent
		}, func(context.Context) error { restarts++; return nil })
		if v, err := db.WiFiWatchdog(); err != nil || len(v.Restarts) != restarts || v.Restart != on {
			t.Fatal(v, err)
		}
		return restarts
	}
	if n := run(fakeNet(t, "0x1003", "down"), true); n != 1 {
		t.Error("dead chip:", n)
	}
	if n := run(fakeNet(t, "0x1003", "down"), false); n != 0 {
		t.Error("switched off:", n)
	}
	if n := run(fakeNet(t, "0x1003", "up"), true); n != 0 {
		t.Error("with a network cable:", n)
	}
	if n := run(fakeNet(t, "0x1002", "down"), true); n != 0 {
		t.Error("Wi-Fi switched off:", n)
	}
}
