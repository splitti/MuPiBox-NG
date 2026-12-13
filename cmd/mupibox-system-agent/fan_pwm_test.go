package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFanPWMOverlayIdempotentAndPreservesBootConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.txt")
	original := "dtparam=audio=on\n" +
		"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1\n" +
		"[all]\n" +
		"dtoverlay=vc4-kms-v3d\n"
	if err := os.WriteFile(path, []byte(original), 0640); err != nil {
		t.Fatal(err)
	}
	changed, err := configureFanPWMBlock(path)
	if err != nil || !changed {
		t.Fatalf("initial change: %v %t", err, changed)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	actual := string(raw)
	if !strings.HasPrefix(actual, original) || strings.Count(actual, fanPWMOverlay) != 1 ||
		strings.Count(actual, fanPWMBegin) != 1 || strings.Count(actual, fanPWMEnd) != 1 {
		t.Fatalf("overlay not staged safely: %q", actual)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("config mode changed: %v %v", info, err)
	}
	changed, err = configureFanPWMBlock(path)
	if err != nil || changed {
		t.Fatalf("repeated setup must not change file: %v %t", err, changed)
	}
	raw2, _ := os.ReadFile(path)
	if string(raw2) != actual {
		t.Fatal("idempotent setup rewrote content")
	}
}

func TestFanPWMOverlayExternalAndConflicts(t *testing.T) {
	for name, tt := range map[string]struct {
		existing   string
		wantError  bool
		wantChange bool
	}{
		"external correct":          {"dtoverlay=pwm-2chan,pin=12,func=4,pin2=13,func2=4\n", false, false},
		"other channel assignments": {"dtoverlay=pwm-2chan,pin=18,func=2,pin2=19,func2=2\n", true, false},
		"other PWM overlay":         {"dtoverlay=pwm,pin=18,func=2\n", true, false},
		"incomplete own block":      {fanPWMBegin + "\n", true, false},
		"missing own end marker":    {fanPWMBegin + "\n" + fanPWMOverlay + "\n", true, false},
		"empty":                     {"dtparam=audio=on\n", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.txt")
			if err := os.WriteFile(path, []byte(tt.existing), 0644); err != nil {
				t.Fatal(err)
			}
			changed, err := configureFanPWMBlock(path)
			if (err != nil) != tt.wantError || changed != tt.wantChange {
				t.Fatalf("changed=%t err=%v", changed, err)
			}
			if tt.wantError || !tt.wantChange {
				actual, _ := os.ReadFile(path)
				if string(actual) != tt.existing {
					t.Fatal("unsafe case modified existing config")
				}
			}
		})
	}
}
func TestFanPWMRejectsUnsupportedPinBeforeHostIO(t *testing.T) {
	if _, _, err := applyFanPWMOverlay(17); err == nil {
		t.Fatal("GPIO17 must not install hardware PWM overlay")
	}
}

func TestFanPWMDisableRoundTripNoExternalChanges(t *testing.T) {
	cases := []struct {
		name    string
		source  string
		changed bool
		fail    bool
	}{
		{"managed", "dtparam=audio=on\n" + fanPWMBegin + "\n" + fanPWMOverlay + "\n" + fanPWMEnd + "\ndtoverlay=vc4-kms-v3d\n", true, false},
		{"external", "dtparam=audio=on\n" + fanPWMOverlay + "\n", false, false},
		{"absent", "dtparam=audio=on\n", false, false},
		{"modified", fanPWMBegin + "\ndtoverlay=pwm-2chan,pin=18\n" + fanPWMEnd + "\n", false, true},
		{"extra in block", fanPWMBegin + "\n" + fanPWMOverlay + "\ndtparam=audio=on\n" + fanPWMEnd + "\n", false, true},
		{"duplicate marker", fanPWMBegin + "\n" + fanPWMOverlay + "\n" + fanPWMEnd + "\n" + fanPWMBegin + "\n" + fanPWMOverlay + "\n" + fanPWMEnd + "\n", false, true},
		{"incomplete", fanPWMBegin + "\n" + fanPWMOverlay + "\n", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.txt")
			if err := os.WriteFile(p, []byte(c.source), 0640); err != nil {
				t.Fatal(err)
			}
			changed, err := removeFanPWMBlock(p)
			if (err != nil) != c.fail || changed != c.changed {
				t.Fatalf("unexpected removal status changed=%v err=%v", changed, err)
			}
			raw, readErr := os.ReadFile(p)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if c.fail || !c.changed {
				if string(raw) != c.source {
					t.Fatal("unsafe removal touched an external or malformed overlay")
				}
			} else {
				if string(raw) != "dtparam=audio=on\ndtoverlay=vc4-kms-v3d\n" {
					t.Fatalf("other lines changed: %q", raw)
				}
				changed, err = removeFanPWMBlock(p)
				if err != nil || changed {
					t.Fatalf("repeat removal must be no-op: %v %v", changed, err)
				}
			}
			info, _ := os.Stat(p)
			if info.Mode().Perm() != 0640 {
				t.Fatal("config file permissions changed")
			}
		})
	}
}
