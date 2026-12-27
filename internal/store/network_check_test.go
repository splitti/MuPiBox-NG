package store

import (
	"slices"
	"testing"
)

func TestNormalizeCheckTargets(t *testing.T) {
	got, err := NormalizeCheckTargets([]string{" Example.org ", "router.example.lan:80", ""})
	if err != nil || !slices.Equal(got, []string{"example.org:443", "router.example.lan:80"}) {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"192.0.2.1", "192.0.2.1:53", "[2001:db8::1]:443", "http://example.org", "example.org/x", "example.org:0", "example.org:70000", "a b", "-a.example", "example.org:x", "user@example.org"} {
		if v, err := NormalizeCheckTargets([]string{bad}); err == nil {
			t.Errorf("%q accepted: %v", bad, v)
		}
	}
	if _, err := NormalizeCheckTargets([]string{"a.example", "b.example", "c.example", "d.example"}); err == nil {
		t.Error("four targets accepted")
	}
}
