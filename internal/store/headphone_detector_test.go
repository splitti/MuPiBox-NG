package store

import "testing"

func TestHeadphoneDetectorGPIOValidation(t *testing.T) {
	for _, pin := range []int{1, 28, 53} {
		v := defaultBoxSettingsForTest()
		v.Buttons.HeadphoneDetect = GPIOButtonPin{Pin: pin, PullMode: "up", DebounceMS: 50}
		if ValidateBoxSettings(v) == nil {
			t.Fatalf("invalid pin %d accepted", pin)
		}
	}
	v := defaultBoxSettingsForTest()
	v.Buttons.HeadphoneDetect = GPIOButtonPin{Pin: 22, PullMode: "up", DebounceMS: 50}
	if err := ValidateBoxSettings(v); err != nil {
		t.Fatal(err)
	}
	v.Buttons.Enabled = true
	v.Buttons.OutputSwitch = GPIOButtonPin{Pin: 22, PullMode: "up", DebounceMS: 50}
	if ValidateBoxSettings(v) == nil {
		t.Fatal("duplicate pin accepted")
	}
	v.Buttons.HeadphoneDetect.Disabled = true
	if err := ValidateBoxSettings(v); err != nil {
		t.Fatal(err)
	}
}
