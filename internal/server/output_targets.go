package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

// bluetoothPairTargetID selects the two configured headphones at once. It only
// exists in the API; store.OutputSettings keeps the pair in its own fields.
const bluetoothPairTargetID = "bluetooth-pair"

type outputTarget struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Subtitle       string `json:"subtitle,omitempty"`
	Available      bool   `json:"available"`
	Active         bool   `json:"active"`
	Preferred      bool   `json:"preferred,omitempty"`
	Selectable     bool   `json:"selectable"`
	Connected      bool   `json:"connected,omitempty"`
	Paired         bool   `json:"paired,omitempty"`
	BatteryPercent *int   `json:"battery_percent,omitempty"`
}

func bluetoothTargetKind(device connectivity.BluetoothDevice) string {
	name := strings.ToLower(strings.TrimSpace(device.Name))
	if strings.Contains(name, "echo") || strings.Contains(name, "alexa") {
		return "alexa"
	}
	return "bluetooth"
}

func musicAssistantTargetKind(item map[string]any) string {
	provider, _ := item["provider"].(string)
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "sonos" {
		return "sonos"
	}
	return "music-assistant"
}

func outputTargetSubtitle(kind string) string {
	switch kind {
	case "local":
		return "MuPiBox"
	case "bluetooth":
		return "Bluetooth"
	case "alexa":
		return "Alexa · Bluetooth"
	case "sonos":
		return "Sonos · Music Assistant"
	case "music-assistant":
		return "Music Assistant"
	default:
		return kind
	}
}

func (a *API) outputTargets(ctx context.Context) ([]outputTarget, error) {
	settings, err := a.currentSettings()
	if err != nil {
		return nil, err
	}
	selected := strings.TrimSpace(settings.Output.TargetID)
	if selected == "" {
		selected = "local"
	}

	targets := []outputTarget{{
		ID: "local", Name: "Diese MuPiBox", Kind: "local", Subtitle: outputTargetSubtitle("local"),
		Available: true, Selectable: true, Active: selected == "local",
	}}

	// Headphones are a second LOCAL route, never a permanent extra entry.
	// A user whose only audio device is a headphone jack sees just this box.
	if settings.Output.HeadphonesEnabled {
		physical := parsePipeWireSinks(commandText(ctx, "pw-dump"))
		if activeHeadphoneSink(settings, physical) {
			targets = append(targets, outputTarget{
				ID: "local-headphones", Name: "Kopfhörer", Kind: "headphones",
				Subtitle: "Klinke / USB", Available: true, Selectable: true,
				Active: selected == "local-headphones",
			})
		} else if selected == "local-headphones" && settings.Output.HeadphonesMaxVolume <= 50 {
			// Legacy limit: the bus routes to the primary local sink.
			targets[0].Active = true
		}
	}

	selectedBTConnected := false
	partner := settings.Output.BluetoothPartner()
	var pair [2]*outputTarget
	var actualOutput audioOutputStatus
	if strings.HasPrefix(selected, "bluetooth:") {
		actualOutput = a.currentAudioOutput(ctx)
	}
	selectedBTKnown := !settings.Bluetooth.Enabled
	if settings.Bluetooth.Enabled && a.Connectivity != nil {
		known, knownErr := a.Connectivity.KnownBluetooth(ctx)
		if knownErr == nil {
			selectedBTKnown = true
			for _, device := range known {
				if !device.AudioSink || !device.Paired {
					continue
				}
				name := strings.TrimSpace(device.Name)
				if custom := strings.TrimSpace(settings.Bluetooth.DeviceNames[strings.ToUpper(device.Address)]); custom != "" {
					name = custom
				}
				if name == "" || strings.EqualFold(name, "unknown") {
					name = device.Address
				}
				kind := bluetoothTargetKind(connectivity.BluetoothDevice{Name: name})
				id := "bluetooth:" + strings.ToUpper(device.Address)
				// While a pair is selected, its own entry stands for both.
				preferred := strings.EqualFold(selected, id) && partner == ""
				if device.Connected && (preferred || partner != "" && (strings.EqualFold(selected, id) || strings.EqualFold(partner, device.Address))) {
					selectedBTConnected = true
				}
				if configured := settings.Output.BluetoothPair; len(configured) == 2 {
					for i := range pair {
						if strings.EqualFold(configured[i], device.Address) {
							pair[i] = &outputTarget{Name: name, Connected: device.Connected,
								Active: device.Connected && partner != "" && bluetoothOutputMatches(actualOutput, device.Address)}
						}
					}
				}
				targets = append(targets, outputTarget{
					ID: id, Name: name, Kind: kind, Subtitle: outputTargetSubtitle(kind),
					Available: true, Selectable: true, Active: preferred && device.Connected && bluetoothOutputMatches(actualOutput, device.Address), Preferred: preferred,
					Connected: device.Connected, Paired: device.Paired, BatteryPercent: device.BatteryPercent,
				})
			}
			// Not active while only one of them plays: choosing the pair again
			// is then the way to fetch the missing headphone.
			if pair[0] != nil && pair[1] != nil {
				targets = append(targets, outputTarget{
					ID: bluetoothPairTargetID, Name: pair[0].Name + " + " + pair[1].Name, Kind: "bluetooth", Subtitle: outputTargetSubtitle("bluetooth"),
					Available: true, Selectable: true, Active: pair[0].Active && pair[1].Active, Preferred: partner != "",
					Connected: pair[0].Connected && pair[1].Connected, Paired: true,
				})
			}
		}
	}

	// The persisted Bluetooth target is a preference, not necessarily the
	// currently audible route. A disconnected preference uses the local
	// PipeWire fallback until the selected speaker reconnects.
	if strings.HasPrefix(selected, "bluetooth:") && selectedBTKnown && (!selectedBTConnected || (actualOutput.Available && actualOutput.Kind != "bluetooth")) {
		targets[0].Active = true
	}

	ma := settings.Providers.MusicAssistant
	if ma.Enabled && strings.TrimSpace(ma.ServerURL) != "" {
		players, playerErr := a.musicAssistantPlayers(ctx)
		if playerErr == nil {
			for _, item := range players {
				if local, _ := item["local"].(bool); local {
					continue // represented by the canonical local target
				}
				id, _ := item["id"].(string)
				name, _ := item["name"].(string)
				if strings.TrimSpace(id) == "" {
					continue
				}
				kind := musicAssistantTargetKind(item)
				available, ok := item["available"].(bool)
				if !ok {
					available = true
				}
				fullID := "ma:" + id
				targets = append(targets, outputTarget{
					ID: fullID, Name: strings.TrimSpace(name), Kind: kind, Subtitle: outputTargetSubtitle(kind),
					Available: available, Selectable: available, Active: selected == fullID,
				})
			}
		}
	}

	// Active means the route is actually usable now, not merely that a
	// Bluetooth device happens to be connected. The persisted output target is
	// authoritative; a paired/connected headset must never steal the green
	// active marker while "local" is selected.
	if selected == "local" && ma.PlayerID != "" && ma.PlayerID != musicAssistantLocalPlayerID {
		for i := range targets {
			if targets[i].ID == "ma:"+ma.PlayerID {
				targets[0].Active = false
				targets[i].Active = true
				break
			}
		}
	}

	// Keep local first. The child-facing remainder is deterministic and easy
	// to scan regardless of discovery order.
	if len(targets) > 1 {
		tail := targets[1:]
		sort.SliceStable(tail, func(i, j int) bool {
			return strings.ToLower(tail[i].Name) < strings.ToLower(tail[j].Name)
		})
	}
	return targets, nil
}

// A BlueZ connection alone is not proof of an audible route.
func bluetoothOutputMatches(actual audioOutputStatus, address string) bool {
	token := strings.ToLower(strings.ReplaceAll(address, ":", "_"))
	prefix := "bluez_output." + token
	return actual.Available && actual.Kind == "bluetooth" && slices.ContainsFunc(actual.NodeNames, func(name string) bool {
		return name == prefix || strings.HasPrefix(name, prefix+".")
	})
}

func (a *API) waitBluetoothAudioReady(ctx context.Context, address string) (bool, error) {
	if a.Connectivity == nil {
		return false, nil
	}
	address = strings.ToUpper(strings.TrimSpace(address))
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	// A device without audio (a remote control) always runs into the end of
	// the wait, which may also cut off the last query. Neither is a failure.
	var failed error
	for {
		known, err := a.Connectivity.KnownBluetooth(ctx)
		if err == nil {
			failed = nil
			for _, device := range known {
				if strings.EqualFold(device.Address, address) && device.Paired && device.Connected && device.AudioSink {
					return true, nil
				}
			}
		} else if ctx.Err() == nil {
			failed = err
		}
		select {
		case <-ctx.Done():
			return false, failed
		case <-ticker.C:
		}
	}
}

func (a *API) disconnectBluetoothAudioExcept(ctx context.Context, keep ...string) error {
	if a.Connectivity == nil {
		return nil
	}
	known, err := a.Connectivity.KnownBluetooth(ctx)
	if err != nil {
		return err
	}
	for _, device := range known {
		if !device.AudioSink || !device.Connected || slices.ContainsFunc(keep, func(address string) bool { return strings.EqualFold(device.Address, address) }) {
			continue
		}
		if err := a.Connectivity.BluetoothCommand(ctx, "disconnect", device.Address); err != nil {
			return err
		}
	}
	return nil
}

func (a *API) selectOutputTarget(ctx context.Context, targetID string) (store.BoxSettings, error) {
	a.cppPolicyMu.Lock()
	defer a.cppPolicyMu.Unlock()
	return a.selectOutputTargetLocked(ctx, targetID, false)
}

// TryBluetoothHandoff is called only after confirmed loss of the preferred
// device. Serialize with explicit selection and never steal a local route.
func (a *API) TryBluetoothHandoff(ctx context.Context, previous string) bool {
	a.cppPolicyMu.Lock()
	defer a.cppPolicyMu.Unlock()
	settings, err := a.currentSettings()
	if err != nil || a.StandbyActive() || a.Connectivity == nil || !settings.Bluetooth.Enabled ||
		!strings.EqualFold(settings.Output.TargetID, "bluetooth:"+previous) || settings.Output.BluetoothPartner() != "" {
		return false
	}
	active, err := a.Connectivity.SelectedBluetoothAudioConnected(ctx, previous)
	if err != nil || active {
		return false
	}
	known, err := a.Connectivity.KnownBluetooth(ctx)
	if err != nil {
		return false
	}
	candidate := alternateBluetoothTarget(known, previous)
	if candidate == "" {
		return false
	}
	ready, err := a.Connectivity.BluetoothAudioSinkReady(ctx, candidate)
	if err != nil || !ready {
		return false
	}
	_, err = a.selectOutputTargetLocked(ctx, "bluetooth:"+candidate, true)
	if err != nil {
		log.Printf("Bluetooth automatic handoff deferred: %v", err)
	}
	return err == nil
}

// Do not arbitrarily choose between multiple connected alternatives. Names
// are deliberately ignored: two identical headphones have distinct addresses.
func alternateBluetoothTarget(known []connectivity.BluetoothDevice, previous string) string {
	candidate := ""
	for _, device := range known {
		if !device.Paired || !device.Trusted || !device.AudioSink || !device.Connected ||
			strings.EqualFold(device.Address, previous) {
			continue
		}
		address := strings.ToUpper(strings.TrimSpace(device.Address))
		if candidate != "" && candidate != address {
			return ""
		}
		candidate = address
	}
	return candidate
}

func (a *API) selectOutputTargetLocked(ctx context.Context, targetID string, automatic bool) (store.BoxSettings, error) {
	settings, err := a.currentSettings()
	if err != nil {
		return settings, err
	}
	previousSettings := settings
	targetID = strings.TrimSpace(targetID)
	if cppLabSettingsSelected(settings) && targetID != "local" {
		return settings, fmt.Errorf("Switch Sendspin to Go before selecting another output")
	}
	previousOutput := strings.TrimSpace(settings.Output.TargetID)
	if previousOutput == "" {
		previousOutput = "local"
	}
	previousPartner := settings.Output.BluetoothPartner()
	partner := ""
	if targetID == bluetoothPairTargetID {
		if len(settings.Output.BluetoothPair) != 2 {
			return settings, fmt.Errorf("no pair of Bluetooth headphones is configured")
		}
		targetID = "bluetooth:" + settings.Output.BluetoothPair[0]
		partner = settings.Output.BluetoothPair[1]
	}
	// A second headphone that joins is a new output at an unknown level.
	outputChanged := previousOutput != targetID || partner != "" && partner != previousPartner
	currentVolume := a.currentBoxVolume()
	if targetID == "" {
		return settings, fmt.Errorf("output target is required")
	}

	switch {
	case targetID == "local" || targetID == "local-headphones":
		if targetID == "local-headphones" {
			if !activeHeadphoneSink(settings, parsePipeWireSinks(commandText(ctx, "pw-dump"))) {
				return settings, fmt.Errorf("optional headphone output is unavailable or disabled")
			}
		}
		// Local routes are selected by PipeWire, not BlueZ. In particular,
		// a missing/disabled Bluetooth controller must not block a wired
		// headphone switch. Clean up an outgoing Bluetooth route only
		// after persisting the new target (see below).
		if settings.Providers.MusicAssistant.Enabled && settings.Services.Sendspin.Enabled {
			settings.Providers.MusicAssistant.PlayerID = musicAssistantLocalPlayerID
		}
	case strings.HasPrefix(targetID, "bluetooth:"):
		if !settings.Bluetooth.Enabled || a.Connectivity == nil {
			return settings, fmt.Errorf("Bluetooth is disabled")
		}
		address := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(targetID, "bluetooth:")))
		if err := a.Connectivity.EnsureBluetoothReady(ctx); err != nil {
			return settings, err
		}
		known, err := a.Connectivity.KnownBluetooth(ctx)
		if err != nil {
			return settings, err
		}
		members := []string{address}
		if partner != "" {
			members = append(members, partner)
		}
		alreadyConnected := false
		for _, member := range members {
			i := slices.IndexFunc(known, func(device connectivity.BluetoothDevice) bool {
				return strings.EqualFold(device.Address, member) && device.AudioSink && device.Paired
			})
			if i < 0 {
				return settings, fmt.Errorf("Bluetooth audio device is not paired")
			}
			alreadyConnected = alreadyConnected || known[i].Connected
		}
		if previousOutput != targetID {
			if err := a.prepareCppPolicy(ctx, previousSettings, settings, true); err != nil {
				return settings, err
			}
		}
		if automatic {
			// A stale observation must not initiate a connection or disconnect
			// a different headset. BlueZ may change while this request runs.
			connected, checkErr := a.Connectivity.SelectedBluetoothAudioConnected(ctx, address)
			if checkErr != nil || !connected {
				return settings, fmt.Errorf("Bluetooth handoff target disconnected")
			}
			oldAddress := strings.TrimPrefix(previousOutput, "bluetooth:")
			oldConnected, checkErr := a.Connectivity.SelectedBluetoothAudioConnected(ctx, oldAddress)
			if checkErr != nil || oldConnected || a.StandbyActive() {
				return settings, fmt.Errorf("Bluetooth handoff is no longer needed")
			}
		} else if err := a.disconnectBluetoothAudioExcept(ctx, members...); err != nil {
			return settings, err
		}
		if !automatic && !alreadyConnected {
			if err := a.connectFirstBluetooth(ctx, members); err != nil {
				return settings, err
			}
		}
		if settings.Providers.MusicAssistant.Enabled && settings.Services.Sendspin.Enabled {
			settings.Providers.MusicAssistant.PlayerID = musicAssistantLocalPlayerID
		}
	case strings.HasPrefix(targetID, "ma:"):
		playerID := strings.TrimSpace(strings.TrimPrefix(targetID, "ma:"))
		if playerID == "" || !settings.Providers.MusicAssistant.Enabled {
			return settings, fmt.Errorf("Music Assistant output is not available")
		}
		players, err := a.musicAssistantPlayers(ctx)
		if err != nil {
			return settings, err
		}
		valid := false
		for _, item := range players {
			id, _ := item["id"].(string)
			available, ok := item["available"].(bool)
			if id == playerID && (!ok || available) {
				valid = true
				break
			}
		}
		if !valid {
			return settings, fmt.Errorf("Music Assistant output is not available")
		}
		if previousOutput != targetID {
			if err := a.prepareCppPolicy(ctx, previousSettings, settings, true); err != nil {
				return settings, err
			}
		}
		if err := a.disconnectBluetoothAudioExcept(ctx); err != nil {
			return settings, err
		}
		settings.Providers.MusicAssistant.PlayerID = playerID
	default:
		return settings, fmt.Errorf("unsupported output target")
	}

	if outputChanged && a.Player != nil && !automatic {
		if settings.Output.VolumeByTarget == nil {
			settings.Output.VolumeByTarget = map[string]int{}
		}
		// Preserve the volume on the outgoing device even when the new device
		// has never been used. Store a real observed level, not an assumed 100%.
		settings.Output.VolumeByTarget[previousOutput] = currentVolume
	}
	newVolume := outputTransitionVolume(settings, currentVolume, targetID)
	if automatic && newVolume > currentVolume {
		newVolume = currentVolume
	}
	// The bus moves its existing stream asynchronously (normally next 1s
	// observation tick). Never increase volume while the OLD output may
	// still be audible; children can raise the speaker volume after handoff.
	if (previousOutput == "local" || previousOutput == "local-headphones") &&
		(targetID == "local" || targetID == "local-headphones") &&
		newVolume > currentVolume {
		newVolume = currentVolume
	}
	settings.Output.TargetID = targetID
	settings.Output.BluetoothPairActive = partner != ""
	settings = store.NormalizeBoxSettings(settings)
	if err := store.ValidateBoxSettings(settings); err != nil {
		return settings, err
	}
	if a.Store == nil {
		return settings, fmt.Errorf("persistent store unavailable")
	}
	if outputChanged {
		if err := a.prepareCppPolicy(ctx, previousSettings, settings, true); err != nil {
			return settings, err
		}
		// PipeWire polls settings and may move the stream immediately after
		// persistence. Clamp the currently audible stream BEFORE saving the
		// new route, otherwise a loud speaker level could reach headphones.
		if a.Player != nil {
			if err := a.Player.SetMaxVolume(store.EffectiveOutputMaxVolume(settings)); err != nil {
				return settings, fmt.Errorf("apply output volume safety limit: %w", err)
			}
		}
		if err := a.switchOutputPlaybackLevel(targetID, newVolume); err != nil {
			return settings, err
		}
	}
	if err := a.Store.SaveBoxSettings(settings); err != nil {
		return settings, err
	}
	// A failed BlueZ cleanup must not undo a valid local route. The
	// persisted target also stops the Bluetooth reconnect monitor.
	if (targetID == "local" || targetID == "local-headphones") &&
		settings.Bluetooth.Enabled && strings.HasPrefix(previousOutput, "bluetooth:") {
		cleanupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		cleanupErr := a.disconnectBluetoothAudioExcept(cleanupCtx)
		cancel()
		if cleanupErr != nil {
			log.Printf("Bluetooth cleanup after local output selection: %v", cleanupErr)
		}
	}
	// Local/Bluetooth outputs are PipeWire bus targets. Re-resolve the sink
	// immediately after persistence; providers keep playing into the stable
	// virtual bus and do not need their own restart/reconfiguration.
	if a.Connectivity != nil && ((targetID == "local" || targetID == "local-headphones") || strings.HasPrefix(targetID, "bluetooth:")) {
		restartCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		restartErr := a.Connectivity.RetargetAudioBus(restartCtx)
		cancel()
		if restartErr != nil {
			// Persistence is still authoritative; a later service restart/boot
			// will apply it. Do not make the child-facing selection fail solely
			// because the privileged helper is temporarily restarting.
			log.Printf("audio bus retarget deferred: %v", restartErr)
		} else if previousOutput != targetID && cppLabSettingsSelected(settings) {
			if err := a.finishCppPolicy(ctx, settings); err != nil {
				return settings, err
			}
		}
	}
	if partner != "" {
		go a.ConnectMissingHeadphone()
	}
	return settings, nil
}

func (a *API) registerOutputTargetRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/output-targets", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		targets, err := a.outputTargets(ctx)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"targets": targets})
	})
	mux.HandleFunc("POST /api/output-targets/select", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			TargetID string `json:"target_id"`
		}
		if err := decode(w, r, &request); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		_, err := a.selectOutputTarget(ctx, request.TargetID)
		cancel()
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		ctx, cancel = context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		targets, err := a.outputTargets(ctx)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"targets": targets})
	})
}
