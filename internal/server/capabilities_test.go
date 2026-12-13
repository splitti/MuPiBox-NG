package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mupibox/internal/artwork"
)

func TestCapabilitiesForKindArtistCannotBindRFID(t *testing.T) {
	caps := CapabilitiesForKind("spotify-artist")
	if caps.CanBindRFID {
		t.Fatal("expected an artist to never be RFID-bindable")
	}
	if !caps.CanBrowse || !caps.HasArtwork || !caps.CanTTS {
		t.Fatalf("expected artist to browse/have artwork/support tts, got %#v", caps)
	}
	if caps.CanPlay {
		t.Fatalf("expected artist to not be directly playable, got %#v", caps)
	}
}

func TestCapabilitiesForKindAlbumAndPlaylistCanBindRFID(t *testing.T) {
	for _, kind := range []string{"spotify-album", "spotify-playlist"} {
		caps := CapabilitiesForKind(kind)
		if !caps.CanBindRFID || !caps.CanPlay || !caps.HasArtwork || !caps.CanTTS {
			t.Fatalf("%s: expected playable/bindable/artwork/tts, got %#v", kind, caps)
		}
	}
}

func TestCapabilitiesForKindLocalFolderIsBindableWithoutArtwork(t *testing.T) {
	caps := CapabilitiesForKind("local-folder")
	if !caps.CanBindRFID || !caps.CanPlay || !caps.CanTTS {
		t.Fatalf("expected local-folder to be playable/bindable/tts, got %#v", caps)
	}
	if caps.HasArtwork {
		t.Fatalf("expected local-folder to report no real artwork yet, got %#v", caps)
	}
}

func TestCapabilitiesForKindTrackCannotBindRFID(t *testing.T) {
	caps := CapabilitiesForKind("spotify-track")
	if caps.CanBindRFID {
		t.Fatal("expected a bare track to not be RFID-bindable (not addable as standalone media yet)")
	}
}

func TestCapabilitiesForKindRadioStationIsPlayableBindableNeverBrowsable(t *testing.T) {
	caps := CapabilitiesForKind("radio-station")
	if !caps.CanPlay || !caps.CanBindRFID || !caps.HasArtwork || !caps.CanTTS {
		t.Fatalf("expected a radio station to be playable/bindable/artwork/tts, got %#v", caps)
	}
	if caps.CanBrowse {
		t.Fatalf("expected a radio station to never be a browse container, got %#v", caps)
	}
}

func TestCapabilitiesForKindUnknownIsAllFalse(t *testing.T) {
	if caps := CapabilitiesForKind("something-else"); caps != (MediaCapabilities{}) {
		t.Fatalf("expected the zero value for an unknown kind, got %#v", caps)
	}
}

func TestAdminArtworkPreviewCachesRemoteCover(t *testing.T) {
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xdb, 0x00, 0x43, 0x00})
	}))
	defer imageServer.Close()

	cache := artwork.New(t.TempDir())
	cache.Client = imageServer.Client()
	api := &API{ArtworkCache: cache, AllowInsecureArtworkURLs: true}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/artwork/preview?key=spotify:artist:123&url="+url.QueryEscape(imageServer.URL+"/cover.jpg"), nil)
	api.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if location := rec.Header().Get("Location"); !strings.HasPrefix(location, "/api/artwork/") {
		t.Fatalf("unexpected redirect %q", location)
	}
	if cached := cache.CachedPath("admin-preview:spotify:artist:123"); cached == "" {
		t.Fatal("preview cover was not cached")
	}
}

func TestCapabilitiesForSpotifyShowAndEpisode(t *testing.T) {
	show := CapabilitiesForKind("spotify-show")
	if !show.CanBrowse || show.CanPlay || show.CanBindRFID || !show.HasArtwork || !show.CanTTS {
		t.Fatalf("unexpected Spotify Show capabilities: %#v", show)
	}
	episode := CapabilitiesForKind("spotify-episode")
	if episode.CanBrowse || !episode.CanPlay || episode.CanBindRFID || !episode.HasArtwork || !episode.CanTTS {
		t.Fatalf("unexpected Spotify episode capabilities: %#v", episode)
	}
}

func TestPhase28LocalPlaylistAndMetadataCapabilities(t *testing.T) {
	for _, kind := range []string{"local-playlist", "local-metadata-album", "local-metadata-episode"} {
		caps := CapabilitiesForKind(kind)
		if caps.CanBrowse || !caps.CanPlay || !caps.CanBindRFID || !caps.HasArtwork || !caps.CanTTS {
			t.Fatalf("%s capabilities=%#v", kind, caps)
		}
	}
	for _, kind := range []string{"local-metadata-root", "local-metadata-category", "local-metadata-artist", "local-metadata-series"} {
		caps := CapabilitiesForKind(kind)
		if !caps.CanBrowse || caps.CanPlay || caps.CanBindRFID {
			t.Fatalf("%s capabilities=%#v", kind, caps)
		}
	}
}

func TestCapabilitiesForKindAudibleBookCanBindButCollectionCannot(t *testing.T) {
	book := CapabilitiesForKind("audible-book")
	if !book.CanPlay || !book.CanBindRFID || !book.HasArtwork {
		t.Fatalf("Audible book must be a playable RFID target: %#v", book)
	}
	collection := CapabilitiesForKind("audible-collection")
	if !collection.CanBrowse || collection.CanBindRFID || collection.CanPlay {
		t.Fatalf("Audible collection must be browse-only and not RFID-bindable: %#v", collection)
	}
}
