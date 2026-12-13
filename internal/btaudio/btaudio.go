// Package btaudio monitors the preferred Bluetooth audio output and keeps
// attempting reconnection while the central PipeWire bus can temporarily play
// locally. An explicit local selection disables automatic reconnection.
package btaudio

import (
	"context"
	"time"
)

// Source is the Bluetooth stack the monitor observes.
type Source interface {
	ConnectedBluetoothAudio(ctx context.Context) (string, error)
	ConnectBluetoothAudio(ctx context.Context, address string) error
}

// selectedDeviceSource optionally reports the status of the exact selected
// Bluetooth sink when other Bluetooth devices are connected at the same time.
type selectedDeviceSource interface {
	SelectedBluetoothAudioConnected(ctx context.Context, address string) (bool, error)
}

// readyDeviceSource distinguishes BlueZ Connected from a usable A2DP sink.
// If supported, the bus is retargeted only after WirePlumber publishes it.
type readyDeviceSource interface {
	BluetoothAudioSinkReady(ctx context.Context, address string) (bool, error)
}

// Monitor observes the preferred audio device, requests local fallback on
// disconnect and continues reconnection attempts with rate limiting.
type Monitor struct {
	Source         Source
	Enabled        func() bool
	DesiredAddress func() string
	// Suspended inhibits missing-output detection while the box intentionally
	// powers Bluetooth down (standby). Resume starts with a fresh observation.
	Suspended func() bool

	// OnConnect is called when the selected Bluetooth device becomes connected.
	OnConnect func(ctx context.Context, address string)
	// TryHandoff adopts an already connected, ready paired alternative only
	// when the preferred Bluetooth device has disappeared. Explicit local
	// selection remains authoritative. True suppresses reconnect this tick.
	TryHandoff func(ctx context.Context, previous string) bool
	// OnDisconnect runs once when a previously connected, selected headset
	// disappears. Used to remember its last live volume before local fallback.
	OnDisconnect func(ctx context.Context, address string)
	// OnUnavailable switches the bus to local after two missed observations.
	// Return true once the route is applied, so the monitor doesn't repeatedly
	// restart the audio bus while the preferred speaker stays unavailable.
	// Failure is retried at most once per 30 seconds.
	OnUnavailable func(ctx context.Context, address string) bool

	Interval       time.Duration // poll interval, default 3 s
	ReconnectEvery time.Duration // minimum time between connect attempts, default 30 s

	lastAttempt     time.Time
	lastFallback    time.Time
	lastDesired     string
	lastAddress     string
	missingCount    int
	fallbackApplied bool
}

func (m *Monitor) Run(ctx context.Context) {
	interval := m.Interval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		m.Tick(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Tick performs one observation step (exported for tests).
func (m *Monitor) Tick(ctx context.Context, now time.Time) {
	if m.Suspended != nil && m.Suspended() {
		m.missingCount = 0
		m.lastAddress = ""
		m.lastFallback = time.Time{}
		m.fallbackApplied = false
		return
	}
	enabled := m.Enabled == nil || m.Enabled()
	if !enabled && m.OnUnavailable == nil {
		return
	}
	desired := ""
	if m.DesiredAddress != nil {
		desired = m.DesiredAddress()
	}
	if desired != m.lastDesired {
		m.lastDesired = desired
		m.lastAddress = ""
		m.missingCount = 0
		m.lastAttempt = time.Time{}
		m.lastFallback = time.Time{}
		m.fallbackApplied = false
	}
	if desired == "" {
		return // User explicitly selected local: no reconnect attempts.
	}
	connected := ""
	if enabled {
		var err error
		if selectedSource, ok := m.Source.(selectedDeviceSource); ok {
			var active bool
			active, err = selectedSource.SelectedBluetoothAudioConnected(ctx, desired)
			if active {
				connected = desired
			}
		} else {
			connected, err = m.Source.ConnectedBluetoothAudio(ctx)
		}
		if err != nil {
			return // Failed Bluetooth query is not evidence of disconnection.
		}
	}
	if connected == desired {
		m.missingCount = 0
		m.lastFallback = time.Time{}
		m.fallbackApplied = false
		if connected != m.lastAddress {
			if readySource, ok := m.Source.(readyDeviceSource); ok {
				ready, err := readySource.BluetoothAudioSinkReady(ctx, desired)
				if err != nil || !ready {
					// BlueZ connected is not enough: retry on the next tick.
					// Do not restart the bus until the actual sink exists.
					return
				}
			}
			m.lastAddress = connected
			if m.OnConnect != nil {
				m.OnConnect(ctx, connected)
			}
		}
		return
	}
	if m.lastAddress == desired && m.OnDisconnect != nil {
		m.OnDisconnect(ctx, desired)
	}
	m.lastAddress = ""
	m.missingCount++
	if enabled && m.TryHandoff != nil {
		// Give the other headset time to publish its A2DP sink before
		// a potentially slow attempt to reconnect the powered-off device.
		if m.missingCount < 2 || m.TryHandoff(ctx, desired) {
			return
		}
	}
	if m.OnUnavailable != nil && m.missingCount >= 2 && !m.fallbackApplied &&
		(m.lastFallback.IsZero() || now.Sub(m.lastFallback) >= 30*time.Second) {
		m.lastFallback = now
		m.fallbackApplied = m.OnUnavailable(ctx, desired)
	}
	if !enabled {
		return // Bluetooth intentionally disabled; keep local fallback.
	}
	every := m.ReconnectEvery
	if every <= 0 {
		every = 30 * time.Second
	}
	if !m.lastAttempt.IsZero() && now.Sub(m.lastAttempt) < every {
		return
	}
	m.lastAttempt = now
	reconnectCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	_ = m.Source.ConnectBluetoothAudio(reconnectCtx, desired)
}
