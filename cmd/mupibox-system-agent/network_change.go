package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"mupibox/internal/netguard"
)

const networkStateDir = "/var/lib/mupibox-network"

// slot admits one network operation at a time.
type slot chan struct{}

var networkSlot = make(slot, 1)

func (s slot) take(ctx context.Context) (func(), error) {
	select {
	case s <- struct{}{}:
		return func() { <-s }, nil
	case <-ctx.Done():
		return nil, netguard.ErrBusy
	}
}

var networkGuard = &netguard.Guard{
	Dir: networkStateDir, Limit: 4 * time.Minute, Confirm: 3 * time.Minute, RetryGap: 5 * time.Second,
	Snapshot: func(dir string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return defaultNetworkHost().snapshot(ctx, dir)
	},
	Restore: restoreNetwork,
	Uptime: func() time.Duration {
		var ts unix.Timespec
		_ = unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts)
		return time.Duration(ts.Nano())
	},
	BootID: func() string {
		raw, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
		return strings.TrimSpace(string(raw))
	},
}

// networkOperation runs one operation on the network. With a change id it
// belongs to that change; without one it must not run while a change is open:
// it would alter what may have to be put back.
func networkOperation(guard *netguard.Guard, id string, limit time.Duration, run func(context.Context) error) error {
	parent := context.Background()
	if id != "" {
		var err error
		if parent, err = guard.Context(id); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	release, err := networkSlot.take(ctx)
	if err != nil {
		return err
	}
	defer release()
	if id == "" && guard.Busy() {
		return netguard.ErrBusy
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return run(ctx)
}

// beginNetworkChange never waits: something else is changing the network.
func beginNetworkChange(guard *netguard.Guard, kind, iface string) (string, error) {
	select {
	case networkSlot <- struct{}{}:
		defer func() { <-networkSlot }()
	default:
		return "", netguard.ErrBusy
	}
	return guard.Begin(kind, iface)
}

var networkChangeKinds = map[string]bool{"enable": true, "disable": true, "main": true, "address": true, "wifi": true}

type networkChangeReply struct {
	ID        string           `json:"id,omitempty"`
	Open      bool             `json:"open"`
	Change    *netguard.Change `json:"change,omitempty"`
	Connected bool             `json:"connected,omitempty"`
}

func handleNetworkChange(input request) (string, error) {
	e, reply := defaultWiFiEnv(), networkChangeReply{}
	var err error
	switch input.Action {
	case "network-change-begin":
		if !networkChangeKinds[input.Target] || defaultWiFiEnv().knownAdapter(input.Interface) != nil {
			return "", errors.New("invalid network change")
		}
		reply.ID, err = beginNetworkChange(networkGuard, input.Target, input.Interface)
		reply.Open = err == nil
	case "network-change-step":
		networkGuard.Step(input.ChangeID, input.Target)
	case "network-change-applied":
		// The last word is here: a box without a way in is never kept.
		err = networkOperation(networkGuard, input.ChangeID, 60*time.Second, func(ctx context.Context) error {
			return appliedPathWorks(ctx, e, networkStateDir)
		})
		if err != nil {
			_ = networkGuard.TakeBack(input.ChangeID, "no_path")
			break
		}
		err = networkGuard.Applied(input.ChangeID, input.Enabled)
	case "network-change-keep":
		err = networkGuard.Keep(input.ChangeID)
	case "network-change-revert":
		if input.Target == "failed" {
			err = networkGuard.TakeBack(input.ChangeID, "failed")
		} else {
			err = networkGuard.Cancel(input.ChangeID)
		}
	case "network-change-status":
		reply.Change, reply.Open = networkGuard.Status()
	case "network-path":
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		defer cancel()
		if err = e.knownAdapter(input.Interface); err == nil && !e.usable(ctx, input.Interface) {
			err = errNoPath
		}
	case "network-add", "network-remove", "network-main":
		if input.ChangeID == "" {
			return "", netguard.ErrUnknown
		}
		err = networkOperation(networkGuard, input.ChangeID, 150*time.Second, func(ctx context.Context) error {
			switch input.Action {
			case "network-remove":
				return e.removeAdapter(ctx, input.Interface)
			case "network-main":
				return e.makeMain(ctx, input.Interface, input.WiFiPowerSave, input.Enabled)
			}
			ip := adapterIPv4{Address: input.IPv4Address, Gateway: input.IPv4Gateway}
			switch input.IPv4Mode {
			case "":
				ip = e.storedIPv4(input.Interface)
			case "dhcp":
				ip = adapterIPv4{}
			case "static":
				if ip.Address == "" {
					return errors.New("invalid static IPv4 address")
				}
			default:
				return errors.New("invalid IPv4 mode")
			}
			var addErr error
			reply.Connected, addErr = e.addAdapter(ctx, input.Interface, input.WiFiPowerSave, ip)
			return addErr
		})
	default:
		err = errors.New("unsupported action")
	}
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(reply)
	return string(raw), err
}

// appliedPathWorks accepts a change only if the box can still be reached, or
// could not be reached before either.
func appliedPathWorks(ctx context.Context, e wifiEnv, dir string) error {
	saved, err := readNetworkCopy(dir + "/snapshot")
	if err != nil {
		return err
	}
	had := false
	for _, s := range saved.Interfaces {
		had = had || s.Usable
	}
	if !had {
		return nil
	}
	for {
		if len(e.workingAdapters(ctx, "")) > 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return errNoPath
		case <-time.After(e.pollEvery):
		}
	}
}

// changeOpen refuses work that must not meet an open network change: an older
// release would not know how to finish it.
func changeOpen() error {
	if networkGuard.Busy() {
		return errors.New("a network change is still open; confirm or cancel it first")
	}
	return nil
}
