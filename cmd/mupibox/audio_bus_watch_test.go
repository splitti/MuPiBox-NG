package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	busTestHAT = "alsa_output.platform-max98357a.stereo-fallback"
	busTestBT  = "bluez_output.AA_BB_CC_DD_EE_FF.1"
	busTestMAC = "bluetooth:AA:BB:CC:DD:EE:FF"
)

type busObject map[string]any

func busNode(id int, class, name string) busObject {
	return busObject{"id": id, "type": "PipeWire:Interface:Node", "info": map[string]any{"state": "suspended",
		"props": map[string]any{"media.class": class, "node.name": name, "object.serial": id + 100}}}
}

func busLink(id, from, to int) busObject {
	return busObject{"id": id, "type": "PipeWire:Interface:Link", "info": map[string]any{"output-node-id": from, "input-node-id": to, "props": map[string]any{}}}
}

func busGone(id int) busObject { return busObject{"id": id, "info": nil} }

// audioBusRig runs the real run-audio-bus.sh with stand-ins for PipeWire.
// `pw-dump` prints graph.json, `pw-dump --monitor` follows events.json.
type audioBusRig struct {
	t   *testing.T
	dir string
}

func startAudioBus(t *testing.T, target string, monitor string, graph ...busObject) *audioBusRig {
	t.Helper()
	if testing.Short() {
		t.Skip("runs the real bus script with fake PipeWire tools")
	}
	for _, tool := range []string{"bash", "python3", "tail"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available: %v", tool, err)
		}
	}
	r := &audioBusRig{t: t, dir: t.TempDir()}
	for name, body := range map[string]string{
		"pw-cli":      "exit 0",
		"wpctl":       "exit 0",
		"pw-loopback": "exec sleep 60",
		"pw-metadata": `echo "$*" >>"$RIG/moves"`,
		"pw-dump":     `if [ "$1" = --monitor ]; then ` + monitor + `; fi; echo x >>"$RIG/checks"; exec cat "$RIG/graph.json"`,
	} {
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"moves", "checks", "events.json"} {
		r.write(name, nil)
	}
	r.settings(target)
	r.graph(graph...)
	r.event(graph...)
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "run-audio-bus.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(), "PATH="+r.dir+string(os.PathListSeparator)+os.Getenv("PATH"), "RIG="+r.dir,
		"MUPIBOX_DB="+filepath.Join(r.dir, "box.db"), "MUPIBOX_EQ_GENERATOR=/nonexistent",
		"XDG_RUNTIME_DIR="+r.dir, "PIPEWIRE_RUNTIME_DIR="+r.dir)
	log, err := os.Create(filepath.Join(r.dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("moves:\n%s\nlog:\n%s", r.read("moves"), r.read("log"))
		}
	})
	return r
}

func (r *audioBusRig) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(data)
}

func (r *audioBusRig) write(name string, data []byte) {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	if err := os.WriteFile(path+".new", data, 0o600); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		r.t.Fatal(err)
	}
}

func (r *audioBusRig) graph(objects ...busObject) {
	r.t.Helper()
	data, err := json.Marshal(objects)
	if err != nil {
		r.t.Fatal(err)
	}
	r.write("graph.json", data)
}

// event appends one list in the layout of `pw-dump --monitor`.
func (r *audioBusRig) event(objects ...busObject) {
	r.t.Helper()
	data, err := json.MarshalIndent(objects, "", "  ")
	if err != nil {
		r.t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(r.dir, "events.json"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		r.t.Fatal(err)
	}
}

func (r *audioBusRig) settings(target string) {
	r.t.Helper()
	out, err := exec.Command("python3", "-c", `import json,sqlite3,sys
c=sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value TEXT)")
c.execute("INSERT OR REPLACE INTO settings VALUES('box.settings', ?)", (json.dumps({"output":{"target_id":sys.argv[2]},"audio":{"device":"alsa/dmix:CARD=MAX98357A,DEV=0"}}),))
c.commit()`, filepath.Join(r.dir, "box.db"), target).CombinedOutput()
	if err != nil {
		r.t.Fatalf("settings: %v\n%s", err, out)
	}
}

func (r *audioBusRig) checks() int { return strings.Count(r.read("checks"), "\n") }

func (r *audioBusRig) waitFor(what string, limit time.Duration, ok func() bool) time.Duration {
	r.t.Helper()
	start := time.Now()
	for time.Since(start) < limit {
		if ok() {
			return time.Since(start)
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.t.Fatalf("%s did not happen within %s", what, limit)
	return 0
}

// settled waits until the start-up checks are over and returns their number.
func (r *audioBusRig) settled() int {
	r.t.Helper()
	r.waitFor("bus start", 10*time.Second, func() bool { return strings.Contains(r.read("log"), "MuPiBox audio bus ->") })
	last, since := r.checks(), time.Now()
	r.waitFor("a bus without repeated checks", 8*time.Second, func() bool {
		if n := r.checks(); n != last {
			last, since = n, time.Now()
		}
		return time.Since(since) > 1500*time.Millisecond
	})
	return last
}

const followEvents = `exec tail -n +1 -f "$RIG/events.json"`

func TestAudioBusStartsNoProgramsWhileNothingChanges(t *testing.T) {
	t.Parallel()
	r := startAudioBus(t, "local", followEvents, busNode(60, "Audio/Sink", "mupibox_audio_bus"), busNode(61, "Stream/Output/Audio", "mupibox_audio_bus_output"),
		busNode(40, "Audio/Sink", busTestHAT), busLink(70, 61, 40))
	before := r.settled()
	// A player starts a title, a probe connects: nothing the selection depends on.
	r.event(busObject{"id": 80, "type": "PipeWire:Interface:Client", "info": map[string]any{"props": map[string]any{"application.name": "pw-dump"}}})
	r.event(busNode(81, "Stream/Output/Audio", "mpv"), busLink(82, 81, 60))
	running := busNode(40, "Audio/Sink", busTestHAT)
	running["info"].(map[string]any)["state"] = "running"
	r.event(running)
	r.event(busGone(80), busGone(81), busGone(82))
	r.settings("local")
	time.Sleep(3 * time.Second)
	if n := r.checks(); n != before {
		t.Fatalf("%d checks without a relevant change", n-before)
	}
	if moves := r.read("moves"); moves != "" {
		t.Fatalf("unexpected move: %s", moves)
	}
}

func TestAudioBusFollowsOutputThatLeavesAndReturns(t *testing.T) {
	t.Parallel()
	base := []busObject{busNode(60, "Audio/Sink", "mupibox_audio_bus"), busNode(61, "Stream/Output/Audio", "mupibox_audio_bus_output"), busNode(40, "Audio/Sink", busTestHAT)}
	r := startAudioBus(t, busTestMAC, followEvents, append(base, busNode(41, "Audio/Sink", busTestBT), busLink(70, 61, 41))...)
	r.settled()

	// The output disappears; nothing links the bus elsewhere by itself.
	r.graph(base...)
	r.event(busGone(41))
	r.event(busGone(70))
	took := r.waitFor("fallback to the local output", 2*time.Second, func() bool { return strings.Contains(r.read("moves"), "61 target.object 140 ") })
	t.Logf("fallback requested after %s", took)
	r.graph(append(base, busLink(71, 61, 40))...)
	r.event(busLink(71, 61, 40))
	r.settled()

	// Same name, new object: only its new serial identifies it.
	r.graph(append(base, busNode(51, "Audio/Sink", busTestBT), busLink(71, 61, 40))...)
	r.event(busNode(51, "Audio/Sink", busTestBT))
	took = r.waitFor("move back to the returned output", 2*time.Second, func() bool { return strings.Contains(r.read("moves"), "61 target.object 151 ") })
	t.Logf("return requested after %s", took)
}

func TestAudioBusRepeatsMoveUntilLinked(t *testing.T) {
	t.Parallel()
	base := []busObject{busNode(60, "Audio/Sink", "mupibox_audio_bus"), busNode(61, "Stream/Output/Audio", "mupibox_audio_bus_output"), busNode(40, "Audio/Sink", busTestHAT)}
	r := startAudioBus(t, "local", followEvents, base...)
	r.waitFor("three move requests", 8*time.Second, func() bool { return strings.Count(r.read("moves"), "\n") >= 3 })
	linked := append(base, busLink(70, 61, 40))
	r.graph(linked...)
	r.event(busLink(70, 61, 40))
	r.settled()
	done := r.read("moves")
	time.Sleep(2 * time.Second)
	if r.read("moves") != done {
		t.Fatal("still moving a linked bus")
	}
}

func TestAudioBusFollowsChangedSettings(t *testing.T) {
	t.Parallel()
	r := startAudioBus(t, "local", followEvents, busNode(60, "Audio/Sink", "mupibox_audio_bus"), busNode(61, "Stream/Output/Audio", "mupibox_audio_bus_output"),
		busNode(40, "Audio/Sink", busTestHAT), busNode(41, "Audio/Sink", busTestBT), busLink(70, 61, 40))
	r.settled()
	r.settings(busTestMAC)
	took := r.waitFor("move to the newly selected output", 3*time.Second, func() bool { return strings.Contains(r.read("moves"), "61 target.object 141 ") })
	t.Logf("move requested after %s", took)
}

func TestAudioBusPollsWithoutWatcher(t *testing.T) {
	t.Parallel()
	base := []busObject{busNode(60, "Audio/Sink", "mupibox_audio_bus"), busNode(61, "Stream/Output/Audio", "mupibox_audio_bus_output"), busNode(40, "Audio/Sink", busTestHAT)}
	r := startAudioBus(t, busTestMAC, `echo m >>"$RIG/monitors"; exit 1`, append(base, busNode(41, "Audio/Sink", busTestBT), busLink(70, 61, 41))...)
	r.waitFor("notice about the missing watcher", 10*time.Second, func() bool { return strings.Contains(r.read("log"), "watcher ended") })
	r.graph(append(base, busLink(71, 61, 40))...)
	r.waitFor("fallback to the local output", 4*time.Second, func() bool { return strings.Contains(r.read("moves"), "61 target.object 140 ") })
	if n := strings.Count(r.read("monitors"), "\n"); n != 1 {
		t.Fatalf("watcher started %d times in a few seconds", n)
	}
}

func TestAudioBusBoundsEventBursts(t *testing.T) {
	t.Parallel()
	r := startAudioBus(t, "local", followEvents, busNode(60, "Audio/Sink", "mupibox_audio_bus"), busNode(61, "Stream/Output/Audio", "mupibox_audio_bus_output"),
		busNode(40, "Audio/Sink", busTestHAT), busLink(70, 61, 40))
	before, start := r.settled(), time.Now()
	for i := range 150 {
		r.event(busNode(200+i, "Audio/Sink", fmt.Sprintf("bluez_output.burst-%d", i)))
		r.event(busGone(200 + i - 1))
		time.Sleep(20 * time.Millisecond)
	}
	// One check per second at most, like the polling it replaced.
	if n, limit := r.checks()-before, int(time.Since(start).Seconds())+2; n < 1 || n > limit {
		t.Fatalf("%d checks during a burst of %s, want 1 to %d", n, time.Since(start), limit)
	}
}
