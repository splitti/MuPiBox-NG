package main

import "testing"

func TestSplitCommaList(t *testing.T) {
	got := splitCommaList("mupibox-ng.service,mupibox-system-agent.service")
	want := []string{"mupibox-ng.service", "mupibox-system-agent.service"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestSplitCommaListEmpty(t *testing.T) {
	if got := splitCommaList(""); len(got) != 0 {
		t.Fatalf("expected an empty list, got %v", got)
	}
}
