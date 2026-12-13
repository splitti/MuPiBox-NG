package btaudio

import (
	"context"
	"testing"
	"time"
)

type fakeSource struct {
	connected   string
	err         error
	connects    int
	lastAddress string
}

func (f *fakeSource) ConnectedBluetoothAudio(context.Context) (string, error) {
	return f.connected, f.err
}
func (f *fakeSource) ConnectBluetoothAudio(_ context.Context, address string) error {
	f.connects++
	f.lastAddress = address
	return nil
}

func TestMonitorReconnectsWhenNothingIsConnectedRateLimited(t *testing.T) {
	src := &fakeSource{}
	mon := &Monitor{Source: src, DesiredAddress: func() string { return "02:99:00:00:00:04" }, ReconnectEvery: 30 * time.Second}
	now := time.Now()
	mon.Tick(context.Background(), now)
	mon.Tick(context.Background(), now.Add(10*time.Second))
	if src.connects != 1 {
		t.Fatalf("expected one attempt within 30 s, got %d", src.connects)
	}
	mon.Tick(context.Background(), now.Add(31*time.Second))
	if src.connects != 2 {
		t.Fatalf("expected a second attempt after 30 s, got %d", src.connects)
	}
}

func TestMonitorLeavesConnectedDeviceAndDisabledBluetoothAlone(t *testing.T) {
	src := &fakeSource{connected: "02:99:00:00:00:04"}
	mon := &Monitor{Source: src, DesiredAddress: func() string { return "02:99:00:00:00:04" }}
	mon.Tick(context.Background(), time.Now())
	if src.connects != 0 {
		t.Fatal("a connected device must not trigger a reconnect")
	}
	src.connected = ""
	mon.Enabled = func() bool { return false }
	mon.Tick(context.Background(), time.Now())
	if src.connects != 0 {
		t.Fatal("disabled Bluetooth must not trigger a reconnect")
	}
}

func TestMonitorCallsOnConnectOncePerConnection(t *testing.T) {
	src := &fakeSource{}
	var got []string
	mon := &Monitor{Source: src, DesiredAddress: func() string { return "02:99:00:00:00:04" }, OnConnect: func(_ context.Context, address string) { got = append(got, address) }}
	now := time.Now()
	mon.Tick(context.Background(), now)
	src.connected = "02:99:00:00:00:04"
	mon.Tick(context.Background(), now)
	mon.Tick(context.Background(), now)
	src.connected = ""
	mon.Tick(context.Background(), now)
	src.connected = "02:99:00:00:00:04"
	mon.Tick(context.Background(), now)
	if len(got) != 2 {
		t.Fatalf("expected one call per new connection, got %v", got)
	}
}

func TestMonitorReconnectsOnlyExplicitSelectedAddress(t *testing.T) {
	src := &fakeSource{}
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" },
	}
	mon.Tick(context.Background(), time.Now())
	if src.connects != 1 || src.lastAddress != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("connects=%d last=%q", src.connects, src.lastAddress)
	}
}

func TestMonitorDoesNotReconnectWhenOutputIsLocal(t *testing.T) {
	src := &fakeSource{}
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return "" },
	}
	mon.Tick(context.Background(), time.Now())
	if src.connects != 0 {
		t.Fatalf("local output must not auto-connect arbitrary Bluetooth audio, got %d attempts", src.connects)
	}
}

// A missing speaker triggers one local fallback but keeps its Bluetooth
// preference, allowing reconnection and automatic return without user action.
func TestMonitorFallsBackAndAutoReconnectsPreferredBluetooth(t *testing.T) {
	src := &fakeSource{connected: "AA:BB:CC:DD:EE:FF"}
	selected := "AA:BB:CC:DD:EE:FF"
	var fallbacks, connected []string
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return selected },
		OnConnect: func(_ context.Context, address string) {
			connected = append(connected, address)
		},
		OnUnavailable: func(_ context.Context, address string) bool {
			fallbacks = append(fallbacks, address)
			return true
		},
	}
	now := time.Now()
	mon.Tick(context.Background(), now)
	src.connected = ""
	mon.Tick(context.Background(), now.Add(3*time.Second))
	if len(fallbacks) != 0 {
		t.Fatal("one missing observation must not drop Bluetooth")
	}
	mon.Tick(context.Background(), now.Add(6*time.Second))
	mon.Tick(context.Background(), now.Add(40*time.Second))
	if len(fallbacks) != 1 || src.connects != 2 || selected != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("fallbacks=%v reconnects=%d preferred=%s", fallbacks, src.connects, selected)
	}
	src.connected = "AA:BB:CC:DD:EE:FF"
	mon.Tick(context.Background(), now.Add(43*time.Second))
	if len(connected) != 2 || len(fallbacks) != 1 {
		t.Fatalf("audio should return to preferred Bluetooth: connects=%v fallback=%v", connected, fallbacks)
	}
}

func TestMonitorManualLocalSelectionCancelsReconnect(t *testing.T) {
	src := &fakeSource{connected: "AA:BB:CC:DD:EE:FF"}
	selected := "AA:BB:CC:DD:EE:FF"
	back := 0
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return selected },
		OnConnect:      func(context.Context, string) { back++ },
		OnUnavailable:  func(context.Context, string) bool { return true },
	}
	now := time.Now()
	mon.Tick(context.Background(), now)
	src.connected = ""
	mon.Tick(context.Background(), now.Add(3*time.Second))
	mon.Tick(context.Background(), now.Add(6*time.Second))
	selected = "" // explicit user action, not an automatic fallback
	mon.Tick(context.Background(), now.Add(9*time.Second))
	previousAttempts := src.connects
	src.connected = "AA:BB:CC:DD:EE:FF"
	mon.Tick(context.Background(), now.Add(60*time.Second))
	if src.connects != previousAttempts || back != 1 {
		t.Fatalf("manual local selection was overridden: attempts=%d, callbacks=%d", src.connects, back)
	}
}

func TestMonitorRetriesFailedFallbackWithoutRestartLoop(t *testing.T) {
	src := &fakeSource{}
	attempts := 0
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" },
		OnUnavailable: func(context.Context, string) bool {
			attempts++
			return attempts == 2
		},
	}
	now := time.Now()
	mon.Tick(context.Background(), now)
	mon.Tick(context.Background(), now.Add(3*time.Second))
	mon.Tick(context.Background(), now.Add(10*time.Second))
	if attempts != 1 {
		t.Fatalf("failure retries too frequently: attempts=%d", attempts)
	}
	mon.Tick(context.Background(), now.Add(33*time.Second))
	mon.Tick(context.Background(), now.Add(100*time.Second))
	if attempts != 2 {
		t.Fatalf("successful local fallback must not restart bus in a loop: attempts=%d", attempts)
	}
}

func TestMonitorFallbackIgnoresTransientDisconnectionsAndErrors(t *testing.T) {
	src := &fakeSource{connected: "AA:BB:CC:DD:EE:FF"}
	calls := 0
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" },
		OnUnavailable:  func(context.Context, string) bool { calls++; return true },
	}
	now := time.Now()
	mon.Tick(context.Background(), now)
	src.connected = ""
	mon.Tick(context.Background(), now.Add(3*time.Second))
	src.err = context.DeadlineExceeded
	mon.Tick(context.Background(), now.Add(6*time.Second))
	src.err = nil
	src.connected = "AA:BB:CC:DD:EE:FF"
	mon.Tick(context.Background(), now.Add(9*time.Second))
	src.connected = ""
	mon.Tick(context.Background(), now.Add(12*time.Second))
	if calls != 0 {
		t.Fatalf("transient disconnect triggered fallback %d times", calls)
	}
	mon.Tick(context.Background(), now.Add(15*time.Second))
	if calls != 1 {
		t.Fatalf("sustained disconnect should trigger fallback, got %d", calls)
	}
}

func TestMonitorFallbackWhenBluetoothDisabled(t *testing.T) {
	src := &fakeSource{}
	fallback := 0
	mon := &Monitor{
		Source:         src,
		Enabled:        func() bool { return false },
		DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" },
		OnUnavailable:  func(context.Context, string) bool { fallback++; return true },
	}
	mon.Tick(context.Background(), time.Now())
	mon.Tick(context.Background(), time.Now().Add(3*time.Second))
	if fallback != 1 || src.connects != 0 {
		t.Fatalf("disabled Bluetooth fallback=%d, reconnects=%d", fallback, src.connects)
	}
}

func TestMonitorSuspendsFallbackDuringStandby(t *testing.T) {
	src := &fakeSource{connected: "AA:BB:CC:DD:EE:FF"}
	suspended := false
	calls := 0
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" },
		Suspended:      func() bool { return suspended },
		OnUnavailable:  func(context.Context, string) bool { calls++; return true },
	}
	now := time.Now()
	mon.Tick(context.Background(), now)
	src.connected = ""
	mon.Tick(context.Background(), now.Add(3*time.Second))
	suspended = true
	mon.Tick(context.Background(), now.Add(6*time.Second))
	mon.Tick(context.Background(), now.Add(9*time.Second))
	if calls != 0 {
		t.Fatal("intentional standby disconnect must not trigger fallback")
	}
	suspended = false
	mon.Tick(context.Background(), now.Add(12*time.Second))
	if calls != 0 {
		t.Fatal("waking must reset disconnection counter")
	}
	src.connected = "AA:BB:CC:DD:EE:FF"
	mon.Tick(context.Background(), now.Add(15*time.Second))
	if calls != 0 {
		t.Fatal("reconnected device after standby must preserve Bluetooth route")
	}
}

type selectedConnectionSource struct {
	fakeSource
	selectedActive bool
}

func (s *selectedConnectionSource) SelectedBluetoothAudioConnected(context.Context, string) (bool, error) {
	return s.selectedActive, s.err
}

func TestMonitorDoesNotFallbackWhenAnotherSpeakerIsAlsoConnected(t *testing.T) {
	src := &selectedConnectionSource{
		fakeSource:     fakeSource{connected: "11:22:33:44:55:66"},
		selectedActive: true,
	}
	fallbacks := 0
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" },
		OnUnavailable:  func(context.Context, string) bool { fallbacks++; return true },
	}
	mon.Tick(context.Background(), time.Now())
	mon.Tick(context.Background(), time.Now().Add(3*time.Second))
	if fallbacks != 0 {
		t.Fatalf("selected speaker is connected, fallback=%d", fallbacks)
	}
	src.selectedActive = false
	mon.Tick(context.Background(), time.Now().Add(6*time.Second))
	mon.Tick(context.Background(), time.Now().Add(9*time.Second))
	if fallbacks != 1 {
		t.Fatalf("selected speaker disconnected, fallback=%d", fallbacks)
	}
}

type readyFakeSource struct {
	fakeSource
	sinkReady  bool
	sinkChecks int
}

func (f *readyFakeSource) BluetoothAudioSinkReady(context.Context, string) (bool, error) {
	f.sinkChecks++
	return f.sinkReady, nil
}
func TestMonitorWaitsForActualA2DPSinkBeforeRouting(t *testing.T) {
	src := &readyFakeSource{fakeSource: fakeSource{connected: "AA:BB:CC:DD:EE:FF"}}
	calls := 0
	mon := &Monitor{Source: src, DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" }, OnConnect: func(context.Context, string) { calls++ }}
	now := time.Now()
	mon.Tick(context.Background(), now)
	mon.Tick(context.Background(), now.Add(3*time.Second))
	if calls != 0 || src.sinkChecks != 2 {
		t.Fatalf("premature or missing sink retries: calls=%d checks=%d", calls, src.sinkChecks)
	}
	src.sinkReady = true
	mon.Tick(context.Background(), now.Add(6*time.Second))
	mon.Tick(context.Background(), now.Add(9*time.Second))
	if calls != 1 {
		t.Fatalf("expected one routing action after A2DP, got %d", calls)
	}
}

func TestMonitorSavesOutputVolumeOnlyAfterRealDisconnect(t *testing.T) {
	src := &fakeSource{}
	calls := 0
	mon := &Monitor{Source: src, DesiredAddress: func() string { return "AA:BB:CC:DD:EE:FF" }, OnDisconnect: func(context.Context, string) { calls++ }}
	now := time.Now()
	mon.Tick(context.Background(), now)
	mon.Tick(context.Background(), now.Add(3*time.Second))
	if calls != 0 {
		t.Fatal("headset absent at boot must not overwrite remembered volume")
	}
	src.connected = "AA:BB:CC:DD:EE:FF"
	mon.Tick(context.Background(), now.Add(6*time.Second))
	src.connected = ""
	mon.Tick(context.Background(), now.Add(9*time.Second))
	mon.Tick(context.Background(), now.Add(12*time.Second))
	if calls != 1 {
		t.Fatalf("expected exactly one remembered disconnect, got %d", calls)
	}
}

func TestMonitorHandsOffToAlternativeAfterConfirmedLoss(t *testing.T) {
	src := &fakeSource{connected: "AA:BB:CC:DD:EE:FF"}
	selected := src.connected
	handoffs := 0
	mon := &Monitor{
		Source:         src,
		DesiredAddress: func() string { return selected },
		TryHandoff: func(_ context.Context, previous string) bool {
			handoffs++
			if previous != selected {
				t.Fatal("wrong previous address")
			}
			selected = "11:22:33:44:55:66"
			return true
		},
	}
	now := time.Now()
	mon.Tick(context.Background(), now)
	if handoffs != 0 {
		t.Fatal("active device must not be stolen")
	}
	src.connected = "11:22:33:44:55:66"
	mon.Tick(context.Background(), now.Add(3*time.Second))
	if handoffs != 0 {
		t.Fatal("one missed observation must not switch")
	}
	attempts := src.connects
	mon.Tick(context.Background(), now.Add(6*time.Second))
	if handoffs != 1 || selected != src.connected || src.connects != attempts {
		t.Fatalf("handoffs=%d selected=%s reconnects=%d", handoffs, selected, src.connects)
	}
	mon.Tick(context.Background(), now.Add(9*time.Second))
	selected = ""
	mon.Tick(context.Background(), now.Add(12*time.Second))
	if handoffs != 1 {
		t.Fatal("explicit local selection must remain authoritative")
	}
}
