package store

import "testing"

func TestVolumeStepBackwardCompatibilityAndValidation(t *testing.T) {
	old := NormalizeBoxSettings(BoxSettings{Audio: AudioSettings{VolumeStepPercent: 0}})
	if old.Audio.VolumeStepPercent != 5 {
		t.Fatalf("legacy step=%d want 5", old.Audio.VolumeStepPercent)
	}
	for _, step := range []int{1, 2, 5, 10} {
		v := NormalizeBoxSettings(BoxSettings{Audio: AudioSettings{VolumeStepPercent: step}})
		if v.Audio.VolumeStepPercent != step {
			t.Fatalf("normalized %d to %d", step, v.Audio.VolumeStepPercent)
		}
	}
}
