package server

import (
	"testing"

	"mupibox/internal/library"
)

func TestLocalLyricsQueryReadsTagsInsteadOfDisplayingFolder(t *testing.T) {
	track := library.Track{
		ID: "song1", Title: "Displayed name",
		Provider: "nas", Path: "/srv/mupibox/Music/Track.mp3",
		Metadata: library.MediaMetadata{
			Title: "Tagged title", Artist: "Tagged artist",
			Album: "Tagged album",
		},
	}
	q, ok := localLyricsQuery(track, "Wrong folder", 180, "auto", true)
	if !ok || q.Title != "Tagged title" || q.Artist != "Tagged artist" || q.Album != "Tagged album" ||
		q.DurationSeconds != 180 || q.LocalPath != track.Path {
		t.Fatalf("unexpected tagged metadata: %+v, ok=%v", q, ok)
	}
}

func TestLocalLyricsQueryFilenameFallback(t *testing.T) {
	track := library.Track{
		Title: "Band - Song", Provider: "local", Path: "/srv/mupibox/Music/song.mp3",
	}
	q, ok := localLyricsQuery(track, "Album folder", 120, "auto", true)
	if !ok || q.Title != "Song" || q.Artist != "Band" || q.Album != "Album folder" {
		t.Fatalf("fallback: %+v, ok=%v", q, ok)
	}
}

func TestLocalLyricsQueryRejectsAudiobooksAndRemoteProviders(t *testing.T) {
	cases := []struct {
		name  string
		track library.Track
	}{
		{"audible stream", library.Track{Provider: "audible", Title: "Chapter 1", Path: "https://cdn.example/audio"}},
		{"ard sounds", library.Track{Provider: "ard-sounds", Title: "Kapitel 1", Path: "https://example/audio"}},
		{"jellyfin", library.Track{Provider: "jellyfin", Title: "Chapter 1", Path: "https://example/audio"}},
		{"podcast", library.Track{Provider: "podcast", Title: "Episode", Path: "https://example/audio"}},
		{"audiobook directory", library.Track{Provider: "local", Title: "Kapitel 1", Path: "/srv/mupibox/Audiobooks/Rupert Rau/Kapitel 1.mp3"}},
		{"german audiobook directory", library.Track{Provider: "nas", Title: "Kapitel 1", Path: "/mnt/Hörbücher/Miles & Niles/1.mp3"}},
		{"audiobook metadata", library.Track{Provider: "local", Title: "Kapitel 1", Path: "/Music/1.mp3", Metadata: library.MediaMetadata{Genre: "Audiobook"}}},
		{"hoerspiel metadata", library.Track{Provider: "nas", Title: "Kapitel 1", Path: "/Music/1.mp3", Metadata: library.MediaMetadata{Genre: "Kinder-Hörspiel"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := localLyricsQuery(tc.track, "Chapter", 90, "auto", true)
			if ok {
				t.Fatalf("lyrics query allowed for %+v", tc.track)
			}
		})
	}
}
