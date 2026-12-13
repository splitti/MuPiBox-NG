package store

import (
	"strings"
	"testing"
)

func TestLocalAlbumTapPolicy(t *testing.T) {
	id := strings.Repeat("a", 32)
	v := PlayerSettings{}
	if v.LocalAlbumList(id) {
		t.Fatal("existing configurations must play directly")
	}
	v.LocalAlbumTapMode = "list"
	v.LocalAlbumTapOverrides = map[string]string{id: "direct"}
	if v.LocalAlbumList(id) || !v.LocalAlbumList(strings.Repeat("b", 32)) {
		t.Fatal("per-folder override must take precedence")
	}
	if err := validateLocalAlbumTap(v); err != nil {
		t.Fatal(err)
	}
	v.LocalAlbumTapOverrides[id] = "invalid"
	if validateLocalAlbumTap(v) == nil {
		t.Fatal("accepted invalid rule")
	}
	v.LocalAlbumTapOverrides = map[string]string{"../../etc/passwd": "list"}
	if validateLocalAlbumTap(v) == nil {
		t.Fatal("accepted path instead of indexed id")
	}
}
