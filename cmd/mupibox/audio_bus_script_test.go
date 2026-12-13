package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Missing Bluetooth must not take down the virtual bus when the local ALSA
// output is present. The bus keeps the intended physical target when connected.
func TestAudioBusFallsBackToLocalWhenSelectedBluetoothIsAbsent(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real bus script with fake PipeWire tools")
	}
	for _, tool := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available: %v", tool, err)
		}
	}
	for _, tc := range []struct {
		name       string
		sinks      string
		wantTarget string
		fallback   bool
	}{
		{
			name:       "disconnected",
			sinks:      `{"id":40,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-max98357a.stereo-fallback","alsa.card_name":"MAX98357A"}}}`,
			wantTarget: "alsa_output.platform-max98357a.stereo-fallback",
			fallback:   true,
		},
		{
			name:       "connected",
			sinks:      `{"id":40,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-max98357a.stereo-fallback"}}},{"id":41,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"bluez_output.AA_BB_CC_DD_EE_FF.a2dp-sink"}}}`,
			wantTarget: "bluez_output.AA_BB_CC_DD_EE_FF.a2dp-sink",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0o700); err != nil {
				t.Fatal(err)
			}
			calls := filepath.Join(dir, "pw-dump.calls")
			played := filepath.Join(dir, "loopback.args")
			fakes := map[string]string{
				"pw-cli": "#!/bin/sh\nexit 0\n",
				"wpctl":  "#!/bin/sh\nexit 0\n",
				"pw-dump": "#!/bin/sh\necho x >>" + calls + "\n" +
					"echo '[" + tc.sinks + `,{"id":60,"type":"PipeWire:Interface:Node","info":{"props":{"media.class":"Audio/Sink","node.name":"mupibox_audio_bus"}}}]` + "'\n",
				"pw-loopback": "#!/bin/sh\nprintf '%s\\n' \"$*\" >" + played + "\nexit 0\n",
			}
			for name, body := range fakes {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			db := filepath.Join(dir, "box.db")
			createDB := exec.Command("python3", "-c", `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT)")
c.execute("INSERT INTO settings VALUES('box.settings', ?)", ('{"output":{"target_id":"bluetooth:AA:BB:CC:DD:EE:FF"},"audio":{"device":"alsa/dmix:CARD=MAX98357A,DEV=0"}}',))
c.commit()`, db)
			if out, err := createDB.CombinedOutput(); err != nil {
				t.Fatalf("create settings db: %v\n%s", err, out)
			}
			script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "run-audio-bus.sh"))
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", script)
			cmd.Env = append(os.Environ(),
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"MUPIBOX_DB="+db,
				"MUPIBOX_EQ_GENERATOR=/nonexistent",
				"XDG_RUNTIME_DIR="+dir,
				"PIPEWIRE_RUNTIME_DIR="+dir,
			)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("audio bus failed: %v; stderr:\n%s", err, stderr.String())
			}
			args, err := os.ReadFile(played)
			if err != nil || !strings.Contains(string(args), "-P "+tc.wantTarget) {
				t.Fatalf("wrong output: args=%q, err=%v", args, err)
			}
			if seen := strings.Contains(stderr.String(), "falling back to local ALSA"); seen != tc.fallback {
				t.Fatalf("fallback log=%v, want %v; stderr=%s", seen, tc.fallback, stderr.String())
			}
			counts, _ := os.ReadFile(calls)
			if n := strings.Count(string(counts), "\n"); n > 35 {
				t.Fatalf("too many PipeWire probes: %d", n)
			}
		})
	}
}

func TestAudioBusServiceBacksOffRepeatedFailures(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-audio-bus.service"))
	if err != nil {
		t.Fatal(err)
	}
	unit := string(data)
	for _, required := range []string{"Restart=on-failure", "RestartSteps=", "RestartMaxDelaySec="} {
		if !strings.Contains(unit, required) {
			t.Fatalf("mupibox-audio-bus.service must back off repeated exit-75 restarts (missing %q)", required)
		}
	}
}

func TestAudioBusRetargetUsesPersistentStreamMetadata(t *testing.T) {
	script, err := os.ReadFile("../../scripts/run-audio-bus.sh")
	if err != nil {
		t.Fatal(err)
	}
	source := string(script)
	for _, required := range []string{"pw-metadata -n default", "target.object", "mupibox_audio_bus_output", "while :; do", "select_target 1"} {
		if !strings.Contains(source, required) {
			t.Errorf("audio bus has no seamless handoff hook %q", required)
		}
	}
}
