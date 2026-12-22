package main

import "testing"

func TestRecoveryServicesBringTheSendspinWatchdogBack(t *testing.T) {
	got := recoveryServices(defaultUnits, defaultOptionalUnits).BootTimers
	if len(got) != 1 || got[0] != "mupibox-sendspin-watchdog.timer" {
		t.Fatalf("BootTimers = %v", got)
	}
}
