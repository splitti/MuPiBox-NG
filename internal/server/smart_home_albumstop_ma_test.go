package server

import (
	"encoding/json"
	"testing"
	"time"
)

func TestMAAlbumStopRequiresVerifiedNaturalEnd(t *testing.T) {
	raw := `{"queue_id":"local","active":true,"ended":false,"items":2,"current_index":0,"state":"playing","shuffle_enabled":false,"autoplay_enabled":false,"repeat_mode":"off","current_item":{"queue_item_id":"one","duration":100,"media_item":{"uri":"library://track/1","media_type":"track","album":{"uri":"library://album/1"}}}}`
	var q maQueueIdentity
	if e := json.Unmarshal([]byte(raw), &q); e != nil {
		t.Fatal(e)
	}
	one := *q.Current
	two := one
	two.ID = "two"
	two.Duration = 60
	items := []maQueueItemIdentity{one, two}
	arm, e := makeMAAlbumArm(q, items)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now()
	i := 1
	q.Index = &i
	q.Current = &two
	q.Elapsed = 57
	if got := stepMAAlbumArm(&arm, q, now); got != "wait" {
		t.Fatal(got)
	}
	ended := true
	q.Ended = &ended
	q.State = "idle"
	if got := stepMAAlbumArm(&arm, q, now.Add(time.Second)); got != "complete" {
		t.Fatal(got)
	}
	// Old MA versions lacking the flag never qualify.
	q.Ended = nil
	if got := stepMAAlbumArm(&arm, q, now); got != "cancel" {
		t.Fatal(got)
	}
	q.Ended = &ended
	arm.NearEndAt = time.Time{}
	if got := stepMAAlbumArm(&arm, q, now); got != "cancel" {
		t.Fatal("unobserved completion", got)
	}
	ended = false
	if got := stepMAAlbumArm(&arm, q, now); got != "cancel" {
		t.Fatal("manual stop", got)
	}
	q.State = "playing"
	q.Elapsed = 57
	if got := stepMAAlbumArm(&arm, q, now); got != "wait" {
		t.Fatal(got)
	}
	q.State = "paused"
	if got := stepMAAlbumArm(&arm, q, now); got != "wait" {
		t.Fatal(got)
	}
	ended = true
	q.State = "idle"
	if got := stepMAAlbumArm(&arm, q, now); got != "cancel" {
		t.Fatal("paused then ended", got)
	}
	items[0].ID = "replaced"
	if sameMAAlbumItems(arm, items) {
		t.Fatal("changed queue accepted")
	}
}
