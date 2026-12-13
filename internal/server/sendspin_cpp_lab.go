package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/store"
)

const cppReleaseVersion = "/opt/mupibox-release/current/bin/sendspin-cpp-version"
const cppVersion = "v1.0.1-mupibox.2"
const cppLabBinary = "/opt/mupibox-release/current/bin/sendspin-cpp-player"
const cppLabSocket = "/run/mupibox-sendspin/control.sock"

func rootControlledFile(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}

func cppLabMode() string {
	if !rootControlledFile(cppReleaseVersion) || !rootControlledFile(cppLabBinary) {
		return ""
	}
	b, err := os.ReadFile(cppReleaseVersion)
	if err != nil || strings.TrimSpace(string(b)) != cppVersion {
		return ""
	}
	return "pipewire"
}

func cppLabAvailable() bool { return cppLabMode() != "" }

type cppLabStatus struct {
	ClientID                 string
	Output                   string
	Connected, Paired, Muted bool
	Volume                   int
	Cap                      int // -1 when the older laboratory binary lacks live policy support
}

func parseCppLabStatus(data string) (cppLabStatus, error) {
	// Only retain the non-secret fields required for routing and volume.
	// Never log, return or persist the original status output.
	fields := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "version", "client_id", "connected", "trust", "player_volume", "player_muted", "player_cap", "output":
			if _, exists := fields[k]; exists {
				return cppLabStatus{}, errors.New("duplicate C++ status field")
			}
			fields[k] = v
		}
	}
	if fields["version"] != "1" || (fields["output"] != "null" && fields["output"] != "pipewire:mupibox_audio_bus") {
		return cppLabStatus{}, errors.New("unexpected C++ lab status")
	}
	id := fields["client_id"]
	if len(id) == 0 || len(id) > 256 || strings.IndexFunc(id, func(r rune) bool { return r <= 32 || r >= 127 }) >= 0 {
		return cppLabStatus{}, errors.New("invalid C++ receiver ID")
	}
	vol, err := strconv.Atoi(fields["player_volume"])
	if err != nil || vol < 0 || vol > 100 {
		return cppLabStatus{}, errors.New("invalid C++ volume")
	}
	cap := -1
	if raw, present := fields["player_cap"]; present {
		cap, err = strconv.Atoi(raw)
		if err != nil || cap < 0 || cap > 100 || vol > cap {
			return cppLabStatus{}, errors.New("invalid C++ volume ceiling")
		}
	}
	if fields["connected"] != "0" && fields["connected"] != "1" || fields["player_muted"] != "0" && fields["player_muted"] != "1" {
		return cppLabStatus{}, errors.New("invalid C++ state")
	}
	return cppLabStatus{ClientID: id, Output: fields["output"], Connected: fields["connected"] == "1", Paired: fields["trust"] == "paired", Muted: fields["player_muted"] == "1", Volume: vol, Cap: cap}, nil
}

type cppBoundedOutput struct{ buf bytes.Buffer }

func (b *cppBoundedOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 65536 {
		return 0, errors.New("C++ status too large")
	}
	return b.buf.Write(p)
}

func cppLabCommand(ctx context.Context, args ...string) (string, error) {
	if !cppLabAvailable() {
		return "", errors.New("C++ receiver unavailable")
	}
	fi, err := os.Lstat(cppLabSocket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm()&0077 != 0 {
		return "", errors.New("private C++ socket unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	args = append(args, "--config", "/run/mupibox-sendspin/cpp.conf", "--control-socket", cppLabSocket)
	cmd := exec.CommandContext(ctx, cppLabBinary, args...)
	var b cppBoundedOutput
	cmd.Stdout = &b
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return "", errors.New("C++ local control failed")
	}
	return b.buf.String(), nil
}

// Display only the receiver's current short-lived PIN to an authenticated
// administrator on request. Do not retain it in the general status model.
func cppPairingCode(data string) (string, error) {
	status, err := parseCppLabStatus(data)
	if err != nil || !status.Connected || status.Paired {
		return "", errors.New("C++ receiver is not awaiting pairing")
	}
	fields := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || (k != "pairing_code" && k != "pairing_window") {
			continue
		}
		if _, exists := fields[k]; exists {
			return "", errors.New("ambiguous pairing status")
		}
		fields[k] = v
	}
	code := fields["pairing_code"]
	if fields["pairing_window"] != "1" || len(code) != 6 || strings.IndexFunc(code, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return "", errors.New("Open the pairing dialog in Music Assistant first")
	}
	return code, nil
}

func readCppLabStatus(ctx context.Context) (cppLabStatus, error) {
	out, err := cppLabCommand(ctx, "status-kv")
	if err != nil {
		return cppLabStatus{}, err
	}
	status, err := parseCppLabStatus(out)
	if err != nil {
		return cppLabStatus{}, err
	}
	mode := cppLabMode()
	if mode != "pipewire" || status.Output != "pipewire:mupibox_audio_bus" || status.Cap < 0 {
		return cppLabStatus{}, errors.New("C++ receiver output or volume policy not confirmed")
	}
	return status, nil
}

// A paired local receiver is necessary but not sufficient: an MA wrapper
// must exclusively reference that receiver, with no alternate route or group.
// The lab never treats a different player or an unpaired device as local.
func selectPairedCppPlayer(players []map[string]any, s cppLabStatus) int {
	if !s.Connected || !s.Paired || s.ClientID == "" {
		return -1
	}
	idx := -1
	for i, p := range players {
		id, _ := p["player_id"].(string)
		provider, _ := p["provider"].(string)
		if id == "" || p["available"] != true || p["type"] == "group" {
			continue
		}
		if group, _ := p["active_group"].(string); group != "" {
			continue
		}
		if synced, _ := p["synced_to"].(string); synced != "" {
			continue
		}
		if members, ok := p["group_members"].([]any); ok && len(members) > 0 {
			continue
		}
		if members, ok := p["group_childs"].([]any); ok && len(members) > 0 {
			continue
		}
		matched := id == s.ClientID && (provider == "sendspin" || strings.HasPrefix(provider, "sendspin--"))
		if provider == "universal_player" {
			links, ok := p["output_protocols"].([]any)
			if !ok || len(links) != 1 {
				continue
			}
			link, ok := links[0].(map[string]any)
			matched = ok && link["protocol_domain"] == "sendspin" && link["output_protocol_id"] == s.ClientID && link["available"] == true
			if active, _ := p["active_output_protocol"].(string); active != "" && active != s.ClientID {
				matched = false
			}
		}
		if matched {
			if idx >= 0 {
				return -1
			}
			idx = i
		}
	}
	return idx
}

func (a *API) cppLabSelected() bool {
	if a == nil || a.Store == nil {
		return false
	}
	s, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && cppLabSettingsSelected(s)
}

func cppEffectiveVolume(s cppLabStatus) int {
	if s.Muted {
		return 0
	}
	return s.Volume
}

// A ceiling is local receiver policy, not an MA group command. Older binaries
// cannot acknowledge it; never pretend the policy was applied in that case.
type cppPolicyCommand func(context.Context, ...string) (string, error)

func cppSetCeiling(ctx context.Context, requested int, command cppPolicyCommand) (cppLabStatus, error) {
	if requested < 0 || requested > 100 {
		return cppLabStatus{}, errors.New("invalid C++ policy ceiling")
	}
	if _, err := command(ctx, "player-cap", strconv.Itoa(requested)); err != nil {
		return cppLabStatus{}, err
	}
	out, err := command(ctx, "status-kv")
	if err != nil {
		return cppLabStatus{}, err
	}
	status, err := parseCppLabStatus(out)
	if err != nil || status.Cap < 0 || status.Cap > requested || status.Volume > status.Cap {
		return cppLabStatus{}, errors.New("C++ ceiling readback not confirmed")
	}
	return status, nil
}

func cppLabSettingsSelected(s store.BoxSettings) bool {
	return s.Services.Sendspin.Enabled && s.Services.Sendspin.Engine == "cpp"
}

func cppPolicyLimit(s store.BoxSettings, mode string) int {
	if mode != "pipewire" || !store.CppSendspinLocalOutput(s) {
		return 0
	}
	return store.EffectiveOutputMaxVolume(s)
}

// Apply decreases before persistence or a route change. A successful response
// confirms the decoder policy, not that downstream physical buffers drained.
func (a *API) prepareCppPolicy(ctx context.Context, old, next store.BoxSettings, routeChange bool) error {
	if !cppLabSettingsSelected(old) || !cppLabSettingsSelected(next) {
		return nil
	}
	mode := cppLabMode()
	oldCap, newCap := cppPolicyLimit(old, mode), cppPolicyLimit(next, mode)
	if !routeChange && oldCap == newCap {
		return nil
	}
	desired := min(oldCap, newCap)
	if routeChange {
		desired = 0
	}
	_, err := cppSetCeiling(ctx, desired, cppLabCommand)
	return err
}

func (a *API) finishCppPolicy(ctx context.Context, settings store.BoxSettings) error {
	if !cppLabSettingsSelected(settings) {
		return nil
	}
	_, err := cppSetCeiling(ctx, cppPolicyLimit(settings, cppLabMode()), cppLabCommand)
	return err
}
