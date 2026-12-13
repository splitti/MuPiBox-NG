package server

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestQtGuestEffectWAVParityWithOriginalGame(t *testing.T) {
	// Build-only helper emits no audio, does not modify the running game.
	dir := t.TempDir()
	program := filepath.Join("..", "..", "tools", "mupi-notes-qt-community", "effect_gen.go")
	cmd := exec.Command("go", "run", program, "-out", dir)
	if text, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("effect generator: %v: %s", err, text)
	}
	for _, effect := range []string{"jump", "hit", "shield", "powerup", "note", "clef", "block"} {
		got, err := os.ReadFile(filepath.Join(dir, "fx-"+effect+".wav"))
		if err != nil {
			t.Fatal(err)
		}
		reference, err := synthGameEffect(effect, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 44+len(reference)*2 || string(got[:4]) != "RIFF" ||
			string(got[8:16]) != "WAVEfmt " || string(got[36:40]) != "data" ||
			binary.LittleEndian.Uint16(got[22:24]) != 1 ||
			binary.LittleEndian.Uint32(got[24:28]) != 48000 {
			t.Fatalf("%s invalid mono 48k WAV header/size", effect)
		}
		for i, expected := range reference {
			actual := int16(binary.LittleEndian.Uint16(got[44+i*2 : 46+i*2]))
			if actual != expected {
				t.Fatalf("%s sample %d: got %d, original %d", effect, i, actual, expected)
			}
		}
	}
}
