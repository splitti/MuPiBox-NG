package connectivity

import "testing"

func TestPhoneIsNoOutput(t *testing.T) {
	m := &Manager{}
	const notebook, info = "02:00:00:00:00:01", "UUID: Audio Sink"
	if !m.audioOutput(notebook, info) {
		t.Fatal("a loudspeaker must stay one")
	}
	m.SetNoOutputs(map[string]bool{notebook: true})
	if m.audioOutput(notebook, info) || !m.audioOutput("02:00:00:00:00:02", info) {
		t.Fatal("only the paired phone is no output")
	}
}
