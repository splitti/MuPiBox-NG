package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func ethernetInterfaceIn(sysClassNet, name string) error {
	if !interfaceName.MatchString(name) || !strings.HasPrefix(name, "eth") {
		return errors.New("invalid Ethernet interface")
	}
	base := filepath.Join(sysClassNet, name)
	if _, err := os.Stat(filepath.Join(base, "device")); err != nil {
		return fmt.Errorf("unknown Ethernet adapter %s", name)
	}
	if _, err := os.Stat(filepath.Join(base, "wireless")); err == nil {
		return fmt.Errorf("%s is a Wi-Fi adapter", name)
	}
	raw, err := os.ReadFile(filepath.Join(base, "type"))
	if err != nil || strings.TrimSpace(string(raw)) != "1" {
		return fmt.Errorf("%s is not an Ethernet adapter", name)
	}
	return nil
}

func (e wifiEnv) networkInterfaces() []string {
	entries, err := os.ReadDir(e.sysClassNet)
	if err != nil {
		return nil
	}
	names := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if wifiInterfaceIn(e.sysClassNet, name) == nil || ethernetInterfaceIn(e.sysClassNet, name) == nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func (e wifiEnv) enableEthernet(ctx context.Context, name string) error {
	if err := ethernetInterfaceIn(e.sysClassNet, name); err != nil {
		return err
	}
	if e.dietpiEnabled(name) {
		return nil
	}
	args := []string{"apply", name, "--enable", "--force"}
	if !e.hasConfig(name) {
		args = append(args, "--dhcp")
	}
	if err := e.runTool(ctx, args...); err != nil {
		return err
	}
	if e.startIface != nil {
		return e.startIface(ctx, name)
	}
	return nil
}

func (e wifiEnv) disableNetworkAdapter(ctx context.Context, name string) error {
	if wifiInterfaceIn(e.sysClassNet, name) == nil {
		return e.disableAdapter(ctx, name)
	}
	if err := ethernetInterfaceIn(e.sysClassNet, name); err != nil {
		return err
	}
	if !e.dietpiEnabled(name) {
		return nil
	}
	return e.runTool(ctx, "apply", name, "--disable")
}

func (e wifiEnv) waitForNetworkPath(ctx context.Context, name string, wifi bool) error {
	if wifi {
		return e.waitForPath(ctx, name)
	}
	waitCtx, cancel := context.WithTimeout(ctx, e.connectWait)
	defer cancel()
	ticker := time.NewTicker(e.pollEvery)
	defer ticker.Stop()
	var last error
	for {
		if last = e.networkPathUsable(waitCtx, name); last == nil {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("network adapter %s is not a working path: %w", name, last)
		case <-ticker.C:
		}
	}
}

func (e wifiEnv) selectNetworkAdapter(ctx context.Context, name string, powerSave bool) error {
	wifi := wifiInterfaceIn(e.sysClassNet, name) == nil
	if e.isAdditional(name) {
		return e.makeMain(ctx, name, powerSave, true)
	}
	targetWasEnabled := e.dietpiEnabled(name)
	if wifi {
		e.unblockRF(ctx)
		if err := e.enableAdapter(ctx, name, powerSave); err != nil {
			return fmt.Errorf("enable Wi-Fi adapter %s: %w", name, err)
		}
	} else if err := e.enableEthernet(ctx, name); err != nil {
		return err
	}
	others := []string{}
	for _, other := range e.networkInterfaces() {
		if other != name && !e.isAdditional(other) &&
			(e.dietpiEnabled(other) || e.hasIPv4 != nil && e.hasIPv4(other)) {
			others = append(others, other)
		}
	}
	if len(others) == 0 {
		return nil
	}
	if err := e.waitForNetworkPath(ctx, name, wifi); err != nil {
		if !targetWasEnabled {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = e.disableNetworkAdapter(cleanupCtx, name)
			cancel()
		}
		return fmt.Errorf("%w; previous adapter was kept active", err)
	}
	for _, other := range others {
		if err := e.disableNetworkAdapter(ctx, other); err != nil {
			return fmt.Errorf("disable network adapter %s: %w", other, err)
		}
	}
	if e.ensureRoute != nil {
		if err := e.ensureRoute(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

func selectActiveNetworkAdapter(ctx context.Context, name string, powerSave bool) error {
	return defaultWiFiEnv().selectNetworkAdapter(ctx, name, powerSave)
}
