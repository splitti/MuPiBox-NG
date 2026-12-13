package server

// Tonstudio provides a single box-local microphone session shared by every
// control surface. RFID, touch and physical controls must never own separate
// recording processes. The API refuses network requests: microphones and
// children's private recordings are only operated on the box itself.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const tonstudioMaxRecording = 5 * time.Minute

type studioDevice struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Bluetooth bool   `json:"bluetooth"`
}
type studioDevices struct {
	Inputs  []studioDevice `json:"inputs"`
	Outputs []studioDevice `json:"outputs"`
}
type studioSession struct {
	mode    string
	cmd     *exec.Cmd
	done    chan struct{}
	started time.Time
	id      string
}
type studioRuntime struct {
	mu      sync.Mutex
	current *studioSession
}

func (a *API) studioEnabled() bool {
	if a == nil || a.Store == nil {
		return false
	}
	cfg, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && cfg.Services.Tonstudio.Enabled
}
func (a *API) studioLiveEnabled() bool {
	if a == nil || a.Store == nil {
		return false
	}
	cfg, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && cfg.Services.Tonstudio.Enabled && cfg.Services.Tonstudio.LiveEnabled
}

func (a *API) tonstudioDir() (string, error) {
	if a == nil || strings.TrimSpace(a.MusicDir) == "" {
		return "", errors.New("no music directory configured")
	}
	return filepath.Join(a.MusicDir, "Aufnahmen"), nil
}
func parseStudioDevices(raw []byte) (studioDevices, error) {
	var nodes []struct {
		ID   int    `json:"id"`
		Type string `json:"type"`
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal(raw, &nodes); err != nil {
		return studioDevices{}, err
	}
	devices := studioDevices{Inputs: []studioDevice{}, Outputs: []studioDevice{}}
	for _, node := range nodes {
		if node.Type != "PipeWire:Interface:Node" {
			continue
		}
		props := node.Info.Props
		get := func(key string) string { v, _ := props[key].(string); return v }
		class := get("media.class")
		name := get("node.name")
		if name == "" || strings.Contains(name, ".monitor") {
			continue
		}
		label := get("node.description")
		if label == "" {
			label = get("node.nick")
		}
		if label == "" {
			label = name
		}
		d := studioDevice{ID: name, Name: label, Bluetooth: strings.HasPrefix(name, "bluez_") || strings.Contains(strings.ToLower(get("device.api")), "bluez")}
		switch class {
		case "Audio/Source":
			devices.Inputs = append(devices.Inputs, d)
		case "Audio/Sink":
			devices.Outputs = append(devices.Outputs, d)
		}
	}
	sort.Slice(devices.Inputs, func(i, j int) bool { return devices.Inputs[i].Name < devices.Inputs[j].Name })
	sort.Slice(devices.Outputs, func(i, j int) bool { return devices.Outputs[i].Name < devices.Outputs[j].Name })
	return devices, nil
}
func discoverStudioDevices() (studioDevices, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "pw-dump").Output()
	if err != nil {
		return studioDevices{}, fmt.Errorf("PipeWire unavailable: %w", err)
	}
	return parseStudioDevices(data)
}
func studioHasDevice(devices []studioDevice, id string) bool {
	for _, d := range devices {
		if id == d.ID {
			return true
		}
	}
	return false
}
func (a *API) studioRecordings() ([]map[string]any, error) {
	dir, err := a.tonstudioDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for _, entry := range entries {
		if entry.IsDir() || !validStudioRecording(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() < 44 {
			continue
		}
		result = append(result, map[string]any{"id": entry.Name(), "size": info.Size(), "created_at": info.ModTime().UTC().Format(time.RFC3339)})
	}
	sort.Slice(result, func(i, j int) bool { return result[i]["id"].(string) > result[j]["id"].(string) })
	return result, nil
}
func validStudioRecording(id string) bool {
	if !strings.HasPrefix(id, "aufnahme-") || !strings.HasSuffix(id, ".wav") || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}
func (a *API) studioStart(mode, input, output string) error {
	if mode != "record" && mode != "stage" && mode != "karaoke" {
		return errors.New("invalid studio mode")
	}
	if err := a.parentalPlaybackAllowed("tonstudio"); err != nil {
		return err
	}
	if mode != "record" && !a.studioLiveEnabled() {
		return errors.New("live microphone mode must be enabled by an administrator")
	}
	// Mixing Spotify Connect with a microphone is not an allowed karaoke
	// workflow. Do not start an unlicensed overlay on an active Spotify stream.
	if mode != "record" && a.Spotify != nil && a.Spotify.Status().Playing() {
		return errors.New("Spotify playback cannot be mixed with a microphone; use local music")
	}
	devices, err := discoverStudioDevices()
	if err != nil {
		return err
	}
	if !studioHasDevice(devices.Inputs, input) {
		return errors.New("select a connected microphone")
	}
	if mode != "record" && !studioHasDevice(devices.Outputs, output) {
		return errors.New("select a connected speaker")
	}
	rt := &a.studio
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.current != nil {
		return errors.New("another studio session is active")
	}
	var cmd *exec.Cmd
	session := &studioSession{mode: mode, started: time.Now(), done: make(chan struct{})}
	if mode == "record" {
		dir, err := a.tonstudioDir()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		list, err := a.studioRecordings()
		if err != nil {
			return err
		}
		if len(list) >= 100 {
			return errors.New("recording limit reached (100)")
		}
		var used int64
		for _, item := range list {
			if n, ok := item["size"].(int64); ok {
				used += n
			}
		}
		// Five minutes of 48 kHz mono PCM occupy at most ~29 MB.
		// Reserve enough space for one more file and the running system.
		if used+30<<20 > 512<<20 {
			return errors.New("recording storage limit reached (512 MiB)")
		}
		var fs syscall.Statfs_t
		if err := syscall.Statfs(dir, &fs); err != nil {
			return err
		}
		if uint64(fs.Bavail)*uint64(fs.Bsize) < 96<<20 {
			return errors.New("insufficient free space for a voice recording")
		}
		session.id = fmt.Sprintf("aufnahme-%s.wav", time.Now().Format("20060102-150405.000000000"))
		cmd = exec.Command("pw-record", "--target="+input, "--rate=48000", "--channels=1", "--format=s16", "--latency=50ms", filepath.Join(dir, session.id))
	} else {
		// Both endpoints are explicit, never use the automatic Bluetooth sink.
		cmd = exec.Command("pw-loopback", "--name=mupibox-tonstudio", "--channels=1", "--latency=25", "--capture="+input, "--playback="+output)
	}
	cmd.Stdout = nil
	cmd.Stderr = nil // never expose children's audio or private paths in logs
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("audio session could not start: %w", err)
	}
	session.cmd = cmd
	rt.current = session
	go func() {
		_ = cmd.Wait()
		rt.mu.Lock()
		if rt.current == session {
			rt.current = nil
		}
		rt.mu.Unlock()
		close(session.done)
	}()
	if mode == "record" {
		go func() {
			timer := time.NewTimer(tonstudioMaxRecording)
			defer timer.Stop()
			select {
			case <-timer.C:
				a.studioStopIfCurrent(session)
			case <-session.done:
			}
		}()
	}
	return nil
}
func (a *API) studioStopIfCurrent(s *studioSession) {
	rt := &a.studio
	rt.mu.Lock()
	if rt.current != s {
		rt.mu.Unlock()
		return
	}
	rt.mu.Unlock()
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Signal(os.Interrupt)
		select {
		case <-s.done:
		case <-time.After(2 * time.Second):
			_ = s.cmd.Process.Kill()
			<-s.done
		}
	}
}
func (a *API) studioStop() {
	a.studio.mu.Lock()
	s := a.studio.current
	a.studio.mu.Unlock()
	if s != nil {
		a.studioStopIfCurrent(s)
	}
}
func (a *API) studioStatus() map[string]any {
	a.studio.mu.Lock()
	defer a.studio.mu.Unlock()
	s := a.studio.current
	if s == nil {
		return map[string]any{"active": false, "live_enabled": a.studioLiveEnabled()}
	}
	return map[string]any{"active": true, "mode": s.mode, "id": s.id, "started_at": s.started.UTC().Format(time.RFC3339), "live_enabled": a.studioLiveEnabled()}
}
func (a *API) registerTonstudioRoutes(mux *http.ServeMux) {
	ensureLocal := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("studio is box-local"))
			return false
		}
		if !a.studioEnabled() {
			problem(w, http.StatusConflict, errors.New("tonstudio is disabled"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/tonstudio/devices", func(w http.ResponseWriter, r *http.Request) {
		if !ensureLocal(w, r) {
			return
		}
		d, err := discoverStudioDevices()
		if err != nil {
			problem(w, 503, err)
			return
		}
		jsonResponse(w, 200, d)
	})
	mux.HandleFunc("GET /api/tonstudio/status", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("studio is box-local"))
			return
		}
		if !a.studioEnabled() || a.parentalPlaybackAllowed("tonstudio") != nil {
			a.studioStop()
		}
		a.studio.mu.Lock()
		running := a.studio.current
		needsSpotifyStop := running != nil && (running.mode == "stage" || running.mode == "karaoke")
		a.studio.mu.Unlock()
		if needsSpotifyStop && (!a.studioLiveEnabled() || (a.Spotify != nil && a.Spotify.Status().Playing())) {
			a.studioStop()
		}
		jsonResponse(w, 200, a.studioStatus())
	})
	mux.HandleFunc("POST /api/tonstudio/start", func(w http.ResponseWriter, r *http.Request) {
		if !ensureLocal(w, r) {
			return
		}
		var in struct {
			Mode   string `json:"mode"`
			Input  string `json:"input"`
			Output string `json:"output"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, 400, err)
			return
		}
		if err := a.studioStart(in.Mode, in.Input, in.Output); err != nil {
			problem(w, 409, err)
			return
		}
		jsonResponse(w, 200, a.studioStatus())
	})
	mux.HandleFunc("POST /api/tonstudio/stop", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("studio is box-local"))
			return
		}
		a.studioStop()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/tonstudio/recordings", func(w http.ResponseWriter, r *http.Request) {
		if !ensureLocal(w, r) {
			return
		}
		list, err := a.studioRecordings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		jsonResponse(w, 200, list)
	})
	mux.HandleFunc("POST /api/tonstudio/play", func(w http.ResponseWriter, r *http.Request) {
		if !ensureLocal(w, r) {
			return
		}
		var in struct {
			ID string `json:"id"`
		}
		if err := decode(w, r, &in); err != nil {
			problem(w, 400, err)
			return
		}
		if !validStudioRecording(in.ID) {
			problem(w, 400, errors.New("invalid recording"))
			return
		}
		if err := a.parentalPlaybackAllowed("tonstudio"); err != nil {
			problem(w, 403, err)
			return
		}
		dir, err := a.tonstudioDir()
		if err != nil {
			problem(w, 500, err)
			return
		}
		path := filepath.Join(dir, in.ID)
		if info, err := os.Stat(path); err != nil || info.Size() < 44 {
			problem(w, 404, errors.New("recording not found"))
			return
		}
		rt := &a.studio
		rt.mu.Lock()
		if rt.current != nil {
			rt.mu.Unlock()
			problem(w, 409, errors.New("studio audio already active"))
			return
		}
		cmd := exec.Command("pw-play", path)
		if err := cmd.Start(); err != nil {
			rt.mu.Unlock()
			problem(w, 503, err)
			return
		}
		session := &studioSession{mode: "playback", cmd: cmd, id: in.ID, done: make(chan struct{}), started: time.Now()}
		rt.current = session
		rt.mu.Unlock()
		go func() {
			_ = cmd.Wait()
			rt.mu.Lock()
			if rt.current == session {
				rt.current = nil
			}
			rt.mu.Unlock()
			close(session.done)
		}()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /api/tonstudio/recordings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !ensureLocal(w, r) {
			return
		}
		id := r.PathValue("id")
		if !validStudioRecording(id) {
			problem(w, 400, errors.New("invalid recording"))
			return
		}
		a.studio.mu.Lock()
		s := a.studio.current
		busy := s != nil && s.id == id
		a.studio.mu.Unlock()
		if busy {
			problem(w, 409, errors.New("cannot delete active recording"))
			return
		}
		dir, err := a.tonstudioDir()
		if err != nil {
			problem(w, 500, err)
			return
		}
		if err := os.Remove(filepath.Join(dir, id)); err != nil {
			problem(w, 404, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
func (a *API) tonstudioItemsForRow(row HomeRowConfig) []HomeItem {
	if !a.studioEnabled() {
		return []HomeItem{}
	}
	title, subtitle := "Tonstudio", "Aufnehmen · Bühne · Karaoke"
	if a.boxLanguage() != "de" {
		title, subtitle = "Recording studio", "Record · Stage · Karaoke"
	}
	return []HomeItem{{ID: "tonstudio-" + row.ID, Kind: "tonstudio-app", Title: title, Subtitle: subtitle, Cover: "/admin/icons/providers/tonstudio.svg", Provider: "tonstudio", Capabilities: CapabilitiesForKind("tonstudio-app")}}
}
