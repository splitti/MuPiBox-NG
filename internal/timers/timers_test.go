package timers

import (
	"fmt"
	"testing"
)

func TestOrder(t *testing.T) {
	list := []Timer{
		{Kind: App, AppID: "b", Slot: 1, RemainingSeconds: 5},
		{Kind: Sleep, RemainingSeconds: 10},
		{Kind: App, AppID: "a", Slot: 2, RemainingSeconds: 5},
		{Kind: PowerOff, RemainingSeconds: 900},
		{Kind: MediaTime, RemainingSeconds: 3600},
		{Kind: QuietTime, RemainingSeconds: 7200},
		{Kind: ParentalLock},
	}
	Order(list)
	got := ""
	for _, t := range list {
		got += fmt.Sprintf("%s%s ", t.Kind, t.AppID)
	}
	want := "parental_lock quiet_time media_time poweroff sleep appa appb "
	if got != want {
		t.Fatalf("order %q, want %q", got, want)
	}
}
