package store

import "testing"

func TestStatusPowerSymbolIsOffByDefaultAndKept(t *testing.T) {
	if NormalizeBoxSettings(BoxSettings{}).Display.StatusPower {
		t.Fatal("must be off by default")
	}
	settings := BoxSettings{}
	settings.Display.StatusPower = true
	if !NormalizeBoxSettings(settings).Display.StatusPower {
		t.Fatal("lost by normalisation")
	}
}
