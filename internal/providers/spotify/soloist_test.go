package spotify

import (
	"testing"
	"time"
)

func TestStatusFromSoloistPlaybackMapsTrackAndVolume(t *testing.T) {
	ev := soloistEvent{Type: "playback_state", Status: "playing", IsActive: true, Volume: 42}
	ev.Position = &soloistPosition{PositionMS: 12345, TimestampMS: time.Now().UnixMilli(), Speed: 1}
	ev.Item = &soloistEntity{URI: "spotify:track:1"}
	ev.Item.Decorations.Identity.Name = "Song"
	ev.Item.Decorations.Playback.DurationMS = 210000
	ev.Item.Decorations.VisualIdentity.Cover = []soloistCover{{URL: "small.jpg", Size: "small"}, {URL: "large.jpg", Size: "large"}}
	ev.Item.Decorations.Parent.Entity = &soloistEntity{URI: "spotify:album:1"}
	ev.Item.Decorations.Parent.Entity.Decorations.Identity.Name = "Album"
	artist := &soloistEntity{URI: "spotify:artist:1"}
	artist.Decorations.Identity.Name = "Artist"
	ev.Item.Decorations.Creators = []soloistEntityRef{{Entity: artist}}

	status := statusFromSoloistPlayback(ev, "connect")
	if !status.Playing() || status.Volume != 42 || status.VolumeSteps != 100 {
		t.Fatalf("unexpected playback status: %#v", status)
	}
	if status.Track == nil {
		t.Fatal("expected current track")
	}
	if status.Track.Name != "Song" || status.Track.AlbumName != "Album" || status.Track.AlbumURI != "spotify:album:1" {
		t.Fatalf("unexpected track metadata: %#v", status.Track)
	}
	if len(status.Track.ArtistNames) != 1 || status.Track.ArtistNames[0] != "Artist" {
		t.Fatalf("unexpected artists: %#v", status.Track.ArtistNames)
	}
	if status.Track.AlbumCoverURL != "large.jpg" {
		t.Fatalf("expected preferred large cover, got %q", status.Track.AlbumCoverURL)
	}
	if status.Track.PositionMS != 12345 || status.Track.DurationMS != 210000 {
		t.Fatalf("unexpected position/duration: %#v", status.Track)
	}
}

func TestSoloistManagerInterpolatesPositionWithoutPolling(t *testing.T) {
	m := NewSoloistManager("ws://127.0.0.1:1")
	now := time.Now()
	m.applyEvent(soloistEvent{
		Type:     "auth_state",
		LoggedIn: true,
		IsActive: true,
	})
	m.applyEvent(soloistEvent{
		Type:     "playback_state",
		Status:   "playing",
		IsActive: true,
		Volume:   30,
		Item: func() *soloistEntity {
			item := &soloistEntity{URI: "spotify:track:1"}
			item.Decorations.Identity.Name = "Song"
			item.Decorations.Playback.DurationMS = 60000
			return item
		}(),
		Position: &soloistPosition{
			PositionMS:  10000,
			TimestampMS: now.Add(-1500 * time.Millisecond).UnixMilli(),
			Speed:       1,
		},
	})

	status := m.Status()
	if status.Track == nil {
		t.Fatal("expected current track")
	}
	if status.Track.PositionMS < 11200 || status.Track.PositionMS > 12000 {
		t.Fatalf("expected interpolated position around 11.5s, got %dms", status.Track.PositionMS)
	}
}
func TestSoloistManagerTracksVolumeAndExternalOrigin(t *testing.T) {
	m := NewSoloistManager("ws://127.0.0.1:1")
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: true, IsActive: true})
	m.applyEvent(soloistEvent{Type: "playback_changed", Status: "playing"})

	status := m.Status()
	if !status.ExternallyOriginated() {
		t.Fatalf("expected Connect-started playback to be external, got origin %q", status.PlayOrigin)
	}

	m.applyEvent(soloistEvent{Type: "volume_changed", Volume: 77})
	status = m.Status()
	if status.Volume != 77 || status.VolumeSteps != 100 {
		t.Fatalf("unexpected volume status: %#v", status)
	}

	m.markLocalStart()
	m.applyEvent(soloistEvent{Type: "playback_changed", Status: "paused"})
	m.applyEvent(soloistEvent{Type: "playback_changed", Status: "playing"})
	status = m.Status()
	if status.ExternallyOriginated() || status.PlayOrigin != "mupibox" {
		t.Fatalf("expected MuPiBox-originated playback, got %q", status.PlayOrigin)
	}
}

func TestSoloistManagerMarkDisconnectedClearsPlaybackAndFreezesPosition(t *testing.T) {
	m := NewSoloistManager("ws://127.0.0.1:1")
	var events []string
	m.OnEvent(func(eventType string, _ Status) { events = append(events, eventType) })
	m.applyEvent(soloistEvent{Type: "auth_state", LoggedIn: true, IsActive: true})
	m.applyEvent(soloistEvent{
		Type:     "playback_state",
		Status:   "playing",
		IsActive: true,
		Item: func() *soloistEntity {
			item := &soloistEntity{URI: "spotify:track:1"}
			item.Decorations.Playback.DurationMS = 60000
			return item
		}(),
		Position: &soloistPosition{PositionMS: 10000, TimestampMS: time.Now().UnixMilli(), Speed: 1},
	})
	if !m.Status().Playing() {
		t.Fatalf("expected playing status, got %#v", m.Status())
	}

	m.markDisconnected()
	status := m.Status()
	if status.Playing() || status.Connected {
		t.Fatalf("expected disconnected status, got %#v", status)
	}
	if status.Track == nil || status.Track.PositionMS < 10000 || status.Track.PositionMS > 11000 {
		t.Fatalf("expected frozen last position around 10s, got %#v", status.Track)
	}
	time.Sleep(50 * time.Millisecond)
	if again := m.Status(); again.Track.PositionMS != status.Track.PositionMS {
		t.Fatalf("position must not keep advancing after disconnect: %d -> %d", status.Track.PositionMS, again.Track.PositionMS)
	}
	if len(events) == 0 || events[len(events)-1] != "disconnected" {
		t.Fatalf("expected disconnected event, got %v", events)
	}
	m.markDisconnected()
	if events[len(events)-1] != "disconnected" || len(events) != 3 {
		t.Fatalf("second markDisconnected must be a no-op, got %v", events)
	}
}
