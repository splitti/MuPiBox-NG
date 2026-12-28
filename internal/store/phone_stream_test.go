package store

import (
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestPhoneStreamSettings(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "box.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, err := s.LoadPhoneStream(); err != nil || v.Enabled || v.PairMinutes != 2 || v.Phones == nil {
		t.Fatalf("%+v %v", v, err)
	}
	addresses := []string{"02:00:00:00:00:01", "02:00:00:00:00:02", "02:00:00:00:00:03", "02:00:00:00:00:04"}
	var wg sync.WaitGroup
	for _, address := range append(addresses, addresses...) {
		wg.Go(func() {
			if err := s.AddPhone(PhoneDevice{Address: address}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	v, err := s.LoadPhoneStream()
	if err != nil || len(v.Phones) != 4 {
		t.Fatalf("%+v %v", v, err)
	}
	for name, change := range map[string]func(*PhoneStreamSettings){
		"time":    func(v *PhoneStreamSettings) { v.PairMinutes = 60 },
		"address": func(v *PhoneStreamSettings) { v.Phones[0].Address = "/dev/../etc/passwd" },
		"many":    func(v *PhoneStreamSettings) { v.Phones = slices.Repeat(v.Phones, 3) },
	} {
		if _, err := s.ChangePhoneStream(change); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if v, _ := s.LoadPhoneStream(); len(v.Phones) != 4 || v.PairMinutes != 2 {
		t.Fatalf("a refused change was stored: %+v", v)
	}
}

// An older version must still be able to save its settings.
func TestBlockedPhoneIsHiddenFromOlderVersions(t *testing.T) {
	v := ParentalControlSettings{BlockedProviders: []string{"radio", "phone"}}
	splitBlockedProviders(&v)
	if !slices.Equal(v.BlockedProviders, []string{"radio"}) || !slices.Equal(v.BlockedProvidersExtra, []string{"phone"}) {
		t.Fatalf("%+v", v)
	}
	mergeBlockedProviders(&v)
	if !slices.Equal(v.BlockedProviders, []string{"radio", "phone"}) {
		t.Fatalf("%+v", v)
	}
}
