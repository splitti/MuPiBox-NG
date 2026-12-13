package server

import (
	"testing"

	"mupibox/internal/store"
)

func TestMusicAssistantAlbumTapCapabilities(t *testing.T) {
	const album = "library://album/a1"
	const other = "library://album/a2"
	cfg := store.RemoteMediaProviderSettings{}
	if c := musicAssistantAlbumCapabilities(cfg, "album", album); !c.CanBrowse || !c.CanPlay {
		t.Fatalf("old installations must browse albums: %+v", c)
	}
	cfg.AlbumTapMode = "direct"
	cfg.AlbumTapOverrides = map[string]string{album: "list"}
	if c := musicAssistantAlbumCapabilities(cfg, "album", album); !c.CanBrowse {
		t.Fatal("list override ignored")
	}
	if c := musicAssistantAlbumCapabilities(cfg, "album", other); c.CanBrowse || !c.CanPlay {
		t.Fatal("direct album must publish playback rather than browse")
	}
	if c := musicAssistantAlbumCapabilities(cfg, "playlist", other); !c.CanBrowse {
		t.Fatal("playlist behaviour changed")
	}
	cfg.AlbumTapMode = "list"
	cfg.AlbumTapOverrides[album] = "direct"
	if c := musicAssistantAlbumCapabilities(cfg, "album", album); c.CanBrowse || !c.CanPlay {
		t.Fatal("direct override ignored")
	}
}
