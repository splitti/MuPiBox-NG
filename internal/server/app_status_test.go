package server

import (
	"testing"
	"time"
)

func TestCommunityAppRunning(t *testing.T) {
	a := &API{}
	now := time.Now()
	a.gameActivityID, a.gameActivityAt = "community.a", now
	if !a.communityAppRunning("community.a", now.Add(4*time.Second)) || a.communityAppRunning("community.b", now) ||
		a.communityAppRunning("community.a", now.Add(10*time.Second)) || a.communityAppRunning("", now) {
		t.Fatal("running state wrong")
	}
}
