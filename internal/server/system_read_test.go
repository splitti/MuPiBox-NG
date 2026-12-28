package server

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestSlowStatusReadDoesNotPileUp(t *testing.T) {
	var r boundedRead[SystemStatus]
	var reads atomic.Int32
	release := make(chan struct{})
	slow := func() SystemStatus {
		if reads.Add(1) > 1 {
			<-release
		}
		return SystemStatus{Online: true}
	}
	if !r.read(slow, time.Second).Online {
		t.Fatal("a quick read is returned at once")
	}
	for range 5 {
		start := time.Now()
		if !r.read(slow, 20*time.Millisecond).Online || time.Since(start) > 500*time.Millisecond {
			t.Fatal("a hanging read must give the last known state quickly")
		}
	}
	if reads.Load() != 2 {
		t.Fatal("more than one read in flight:", reads.Load())
	}
	close(release)
}

func TestSlowStatusReadIsNotRepeatedAtOnce(t *testing.T) {
	var r boundedRead[int]
	var reads atomic.Int32
	slow := func() int { reads.Add(1); time.Sleep(statusReadSlow); return 7 }
	if got := r.read(slow, 2*statusReadSlow); got != 7 {
		t.Fatal(got)
	}
	if got := r.read(slow, time.Second); got != 7 || reads.Load() != 1 {
		t.Fatal("the slow source is asked again at once:", got, reads.Load())
	}
}
