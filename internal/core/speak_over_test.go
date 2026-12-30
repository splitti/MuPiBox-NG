package core

import (
	"testing"
	"time"
)

// The music gets quieter under a spoken name; the volume people see does not.
func TestSpeakOverLowersOnlyWhatIsHeard(t *testing.T) {
	c, b, id := setup(t)
	if err := c.Execute(Command{Action: "folder", FolderID: id}); err != nil {
		t.Fatal(err)
	}
	if err := c.Execute(Command{Action: "volume", Value: 40}); err != nil {
		t.Fatal(err)
	}
	expect := func(step string, heard int) {
		t.Helper()
		got := -1
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			c.backendMu.Lock()
			got = b.volume
			c.backendMu.Unlock()
			if got == heard {
				return
			}
		}
		t.Fatalf("%s: heard %d, want %d", step, got, heard)
	}
	c.SpeakOver(true)
	expect("speaking", 24)
	if err := c.Execute(Command{Action: "next"}); err != nil {
		t.Fatal(err)
	}
	expect("next title meanwhile", 24)
	if err := c.Execute(Command{Action: "volume", Value: 20}); err != nil {
		t.Fatal(err)
	}
	expect("volume changed meanwhile", 12)
	if seen := c.Status().Volume; seen != 20 {
		t.Fatalf("shown volume %d", seen)
	}
	c.SpeakOver(true) // the next name follows at once
	c.SpeakOver(false)
	expect("done", 20)
	if err := c.Execute(Command{Action: "volume", Value: 0}); err != nil {
		t.Fatal(err)
	}
	c.SpeakOver(true)
	c.SpeakOver(false)
	expect("silent stays silent", 0)
}
