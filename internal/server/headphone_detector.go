package server

import (
	"context"
	"fmt"
	"log"
	"time"

	"mupibox/internal/gpio"
	"mupibox/internal/store"
)

func (a *API) StopHeadphoneDetector() {
	a.jackMu.Lock()
	defer a.jackMu.Unlock()
	a.stopHeadphoneDetectorLocked()
}

func (a *API) stopHeadphoneDetectorLocked() {
	if a.jackDetector != nil {
		a.jackDetector.Close()
		a.jackDetector = nil
	}
	a.jackError = ""
}

func (a *API) StartHeadphoneDetector(settings store.BoxSettings) error {
	a.jackMu.Lock()
	defer a.jackMu.Unlock()
	a.stopHeadphoneDetectorLocked()
	p := settings.Buttons.HeadphoneDetect
	if p.Disabled || p.Pin == 0 {
		return nil
	}
	// Only saving refuses a line that something else is set up to use. A
	// contact that works must not go dead with an update.
	if err := a.checkHeadphoneContact(settings); err != nil {
		log.Printf("headphone detector: %v", err)
	}
	pull := gpio.PullMode(p.PullMode)
	if pull == "" {
		pull = gpio.PullUp
	}
	d, err := gpio.NewStateDetector(a.gpioBackend(), gpio.ButtonConfig{ChipPath: gpioChipPath, Offset: p.Pin, Pull: pull, ActiveLow: p.ActiveLow, DebounceMS: p.DebounceMS}, func(ctx context.Context, inserted bool) error {
		err := a.applyHeadphoneContact(ctx, p, inserted)
		if err != nil && ctx.Err() == nil {
			log.Printf("headphone detector: %v", err)
		}
		return err
	})
	if err != nil {
		a.jackError = err.Error()
		return err
	}
	a.jackDetector = d
	return nil
}

func (a *API) checkHeadphoneContact(settings store.BoxSettings) error {
	p := settings.Buttons.HeadphoneDetect
	if p.Disabled || p.Pin == 0 {
		return nil
	}
	users, err := a.gpioUsers()
	if err != nil {
		return err
	}
	inventory := bootGPIOInventory(settings, users)
	for _, pin := range inventory.Pins {
		if pin.BCM == p.Pin && (len(pin.Assignments) > 1 || inventory.SPIEnabled && p.Pin >= 7 && p.Pin <= 11) {
			return fmt.Errorf("GPIO %d conflicts with configured hardware or boot overlays", p.Pin)
		}
	}
	return nil
}

func (a *API) headphoneDetectorStatus() gpio.DetectorStatus {
	a.jackMu.Lock()
	defer a.jackMu.Unlock()
	if a.jackDetector != nil {
		return a.jackDetector.Status()
	}
	return gpio.DetectorStatus{Error: a.jackError}
}

func (a *API) applyHeadphoneContact(ctx context.Context, p store.GPIOButtonPin, inserted bool) error {
	// The settings handler holds cppPolicyMu while restarting GPIO managers.
	// A cancellable lock wait avoids deadlock on stop/reconfigure.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for !a.cppPolicyMu.TryLock() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	defer a.cppPolicyMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	settings, err := a.currentSettings()
	if err != nil {
		return err
	}
	if settings.Buttons.HeadphoneDetect != p || p.Disabled || p.Pin == 0 || !settings.Output.HeadphonesEnabled {
		return nil
	}
	parental := a.parentalSettings()
	if parental.Enabled && parental.BlockOutputSelection {
		return fmt.Errorf("parental control: output switching is blocked")
	}
	current := settings.Output.TargetID
	if current != "local" && current != "local-headphones" {
		return nil
	}
	next := "local"
	if inserted {
		next = "local-headphones"
	}
	if next == current {
		return nil
	}
	_, err = a.selectOutputTargetLocked(ctx, next, true)
	return err
}
