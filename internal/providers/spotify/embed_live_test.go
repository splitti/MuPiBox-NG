//go:build live

package spotify

import (
	"context"
	"testing"
)

// Smoke test against the real open.spotify.com (not part of normal runs):
//
//	go test -tags live -run TestLiveEmbed ./internal/providers/spotify/
//
// Run it after Spotify changes the embed pages to see whether parsing still
// works; the box itself falls back to the Web API when it does not.
func TestLiveEmbed(t *testing.T) {
	c := NewEmbedClient()
	ctx := context.Background()
	album, tracks, err := c.Album(ctx, "2ODvWsOgouMbaA5xf0RkJe")
	if err != nil || album.Name == "" || len(tracks) < 5 || PreferredImage(album.Images, 300) == "" {
		t.Fatalf("album: %v %+v (%d tracks)", err, album, len(tracks))
	}
	t.Logf("album %q: %d tracks, first %q by %v, cover %s", album.Name, len(tracks), tracks[0].Name, tracks[0].Artists, PreferredImage(album.Images, 300))
	pl, pt, err := c.Playlist(ctx, "37i9dQZF1DXcBWIGoYBM5M")
	if err != nil || pl.Name == "" || len(pt) == 0 {
		t.Fatalf("playlist: %v %+v (%d tracks)", err, pl, len(pt))
	}
	t.Logf("playlist %q: %d tracks", pl.Name, len(pt))
	info, err := c.OEmbed(ctx, ResourceArtist, "3WrFJ7ztbogyGnTHbHJFl2")
	if err != nil || info.Title == "" || info.ThumbnailURL == "" {
		t.Fatalf("oembed: %v %+v", err, info)
	}
	t.Logf("artist %q thumbnail %s (%d px)", info.Title, info.ThumbnailURL, info.ThumbnailWidth)
	t.Logf("embed stats: %+v", c.Stats())
}
