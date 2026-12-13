package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/library"
)

func localBrowseFixture(t *testing.T) (*API, string) {
	t.Helper()
	root := t.TempDir()
	series := filepath.Join(root, "Das Dorf")
	if err := os.MkdirAll(series, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(series, "CoverDasDorf.jpg"), []byte("series-cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		dir   string
		cover string
		files []string
	}{
		{"Staffel 1 - Folge 1 - Der Fremde", "S1F1.jpg", []string{"Teil 1.mp3", "Teil 2.mp3"}},
		{"Staffel 1 - Folge 2 - Kolle in Not", "S1F2.png", []string{"Teil 1.mp3"}},
	} {
		dir := filepath.Join(series, fixture.dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fixture.cover), []byte("episode-cover"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, name := range fixture.files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("audio"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	return &API{Library: lib, MusicDir: root}, root
}

func TestSelectedLocalPathWithChildrenBecomesSeriesCard(t *testing.T) {
	api, _ := localBrowseFixture(t)
	item, ok := api.selectedLocalPathItem("Das Dorf")
	if !ok {
		t.Fatal("selected path did not produce a home item")
	}
	if item.Title != "Das Dorf" || item.Kind != "local-directory" || item.LocalBrowse == nil || item.LocalBrowse.Path != "Das Dorf" {
		t.Fatalf("unexpected series item: %#v", item)
	}
	if item.Subtitle != "2 Medien" {
		t.Fatalf("subtitle=%q", item.Subtitle)
	}
	if !strings.HasPrefix(item.Cover, "/api/local/directory-cover?path=") {
		t.Fatalf("series cover=%q", item.Cover)
	}
	if !item.Capabilities.CanBrowse || !item.OfflineAvailable {
		t.Fatalf("series capabilities=%#v offline=%v", item.Capabilities, item.OfflineAvailable)
	}
}

func TestLocalBrowseListsEpisodesWithArbitraryImageCovers(t *testing.T) {
	api, _ := localBrowseFixture(t)
	resp, err := api.localBrowseChildren("Das Dorf")
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("items=%#v", resp.Items)
	}
	for _, item := range resp.Items {
		if item.ProviderType != "local-folder" || item.Command == nil || item.Command.Action != "folder" {
			t.Fatalf("episode is not directly playable: %#v", item)
		}
		if item.Cover == "" || item.Cover == library.DefaultCover {
			t.Fatalf("episode image was not used as cover: %#v", item)
		}
	}
}

func TestLocalDirectoryCoverEndpointServesSeriesImage(t *testing.T) {
	api, _ := localBrowseFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/local/directory-cover?path=Das+Dorf", nil)
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "series-cover" {
		t.Fatalf("unexpected cover body %q", rec.Body.String())
	}
}

func TestPhase28EntireLibraryRendersOneHierarchicalRootCard(t *testing.T) {
	api, _ := localBrowseFixture(t)
	row := HomeRowConfig{
		ID: "all-local", Labels: map[string]string{"de": "Lokale Hörspiele", "en": "Local audio"},
		Provider: "local-library", SourceType: "library",
	}
	items := api.homeItemsForRow(row)
	if len(items) != 1 {
		t.Fatalf("entire library must render one root card, got %d: %#v", len(items), items)
	}
	root := items[0]
	if root.Kind != "local-directory" || root.Title != "Lokale Hörspiele" || root.LocalBrowse == nil || root.LocalBrowse.Path != "" {
		t.Fatalf("unexpected local root card: %#v", root)
	}
	if root.BrowseTarget == nil || root.BrowseTarget.Provider != "local-library" || root.BrowseTarget.Type != "folder" || root.BrowseTarget.ID != "" || root.BrowseTarget.Path != "" {
		t.Fatalf("root card lost provider-neutral browse target: %#v", root.BrowseTarget)
	}
	if !root.Capabilities.CanBrowse || !root.OfflineAvailable {
		t.Fatalf("root card capabilities=%#v offline=%v", root.Capabilities, root.OfflineAvailable)
	}
}

func TestPhase28RootBrowsePreservesArbitraryHierarchy(t *testing.T) {
	root := t.TempDir()
	fixtures := []string{
		"Music/Artist A/Album 01/01 Intro.mp3",
		"Music/Artist A/Album 01/02 Song.mp3",
		"Audio Plays/Die drei ???/Episode 001/Teil 1.mp3",
		"Audio Plays/Die drei ???/Episode 002/Teil 1.mp3",
		"Audio Plays/TKKG/Episode 001/Teil 1.mp3",
	}
	for _, relative := range fixtures {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib, MusicDir: root}

	level0, err := api.localBrowseChildren("")
	if err != nil {
		t.Fatal(err)
	}
	if len(level0.Items) != 2 || level0.Items[0].Name != "Audio Plays" || level0.Items[1].Name != "Music" {
		t.Fatalf("root hierarchy=%#v", level0.Items)
	}
	for _, item := range level0.Items {
		if item.ProviderType != "local-directory" || !item.Capabilities.CanBrowse {
			t.Fatalf("root child is not browseable: %#v", item)
		}
	}

	series, err := api.localBrowseChildren("Audio Plays/Die drei ???")
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Items) != 2 || series.Items[0].Name != "Episode 001" || series.Items[1].Name != "Episode 002" {
		t.Fatalf("series episodes=%#v", series.Items)
	}
	for _, episode := range series.Items {
		if episode.ProviderType != "local-folder" || episode.Command == nil || episode.Command.Action != "folder" {
			t.Fatalf("episode is not directly playable: %#v", episode)
		}
	}

	artist, err := api.localBrowseChildren("Music/Artist A")
	if err != nil {
		t.Fatal(err)
	}
	if len(artist.Items) != 1 || artist.Items[0].Name != "Album 01" || artist.Items[0].ProviderType != "local-folder" {
		t.Fatalf("artist albums=%#v", artist.Items)
	}
}

func TestPhase28RootAudioAndChildDirectoriesBothRemainVisible(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Root Track.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	album := filepath.Join(root, "Music", "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "01.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib, MusicDir: root}
	resp, err := api.localBrowseChildren("")
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("root mixed-depth items=%#v", resp.Items)
	}
	if resp.Items[0].ProviderType != "local-folder" || resp.Items[0].Command == nil {
		t.Fatalf("root audio entry missing: %#v", resp.Items[0])
	}
	if resp.Items[1].ProviderType != "local-directory" || resp.Items[1].Name != "Music" {
		t.Fatalf("root directory missing: %#v", resp.Items[1])
	}
}

func TestPhase28CollectionUsesRootChildrenWithoutRedundantRootCard(t *testing.T) {
	api, _ := localBrowseFixture(t)
	row := HomeRowConfig{
		ID: "all-local-collection", Labels: map[string]string{"de": "Meine Bibliothek"},
		Provider: "local-library", SourceType: "library", Collection: true,
	}
	items := api.homeItemsForRow(row)
	if len(items) != 1 || items[0].Title != "Das Dorf" || items[0].Kind != "local-directory" {
		t.Fatalf("collection should contain root children directly, got %#v", items)
	}
	if items[0].ID == "local-root:"+row.ID {
		t.Fatalf("collection contains redundant local root card: %#v", items[0])
	}
}

func TestPhase28LocalPlaylistAppearsInRecursiveBrowser(t *testing.T) {
	root := t.TempDir()
	for _, relative := range []string{"A/01.mp3", "B/02.mp3"} {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("audio"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "Mix.m3u"), []byte("B/02.mp3\nA/01.mp3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Lists", "Only Playlist.m3u8"), []byte("../A/01.mp3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib, MusicDir: root}

	resp, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "local-library", Type: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	var playlist, lists *ProviderContentItem
	for i := range resp.Items {
		item := &resp.Items[i]
		if item.Type == "local-playlist" && item.DisplayName == "Mix" {
			playlist = item
		}
		if item.Type == "local-directory" && item.DisplayName == "Lists" {
			lists = item
		}
	}
	if playlist == nil || playlist.PlaybackTarget == nil || playlist.PlaybackTarget.Type != "local-playlist" || !playlist.Capabilities.CanBindRFID {
		t.Fatalf("playlist browse item=%#v", playlist)
	}
	if lists == nil || lists.BrowseTarget == nil {
		t.Fatalf("playlist-only directory missing from root browse: %#v", resp.Items)
	}
	selected, ok := api.selectedLocalPathItem("Lists")
	if !ok || selected.LocalBrowse == nil || !selected.Capabilities.CanBrowse {
		t.Fatalf("playlist-only selected path is not browsable: ok=%v item=%#v", ok, selected)
	}
}

func TestPhase28MetadataViewsExposeArtistAlbumSeriesAndPlayableEpisodes(t *testing.T) {
	albumFolder := library.Folder{ID: "meta-album-folder", Name: "The Album", Kind: "metadata-album", Tracks: []library.Track{{ID: "t1", Title: "Track"}}, Cover: library.DefaultCover}
	episodeFolder := library.Folder{ID: "meta-episode-folder", Name: "Episode Seven", Kind: "metadata-episode", Tracks: []library.Track{{ID: "e1", Title: "Part 1"}}, Cover: library.DefaultCover}
	lib := &library.Library{
		Root:    t.TempDir(),
		Folders: []library.Folder{{ID: "physical", Name: "Loose files", Relative: "Loose files", Tracks: []library.Track{{ID: "x", Title: "x"}}}},
		Metadata: library.MetadataIndex{
			Artists:  []library.MetadataArtist{{ID: "artist-1", Name: "The Artist", Albums: []library.MetadataAlbum{{ID: "album-1", Name: "The Album", Artist: "The Artist", FolderID: albumFolder.ID, Cover: library.DefaultCover, TrackCount: 1}}}},
			Albums:   []library.MetadataAlbum{{ID: "album-1", Name: "The Album", Artist: "The Artist", FolderID: albumFolder.ID, Cover: library.DefaultCover, TrackCount: 1}},
			Series:   []library.MetadataSeries{{ID: "series-1", Name: "Radio Play", Episodes: []library.MetadataEpisode{{ID: "episode-1", Name: "Episode Seven", Number: 7, FolderID: episodeFolder.ID, Cover: library.DefaultCover, Tracks: 1}}}},
			Playable: map[string]library.Folder{albumFolder.ID: albumFolder, episodeFolder.ID: episodeFolder},
		},
	}
	api := &API{Library: lib}

	rootBrowse, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "local-library", Type: "folder"})
	if err != nil {
		t.Fatal(err)
	}
	foundMetadata := false
	for _, item := range rootBrowse.Items {
		if item.Type == "local-metadata-root" && item.BrowseTarget != nil && item.BrowseTarget.Type == "metadata-root" {
			foundMetadata = true
		}
	}
	if !foundMetadata {
		t.Fatalf("metadata root missing from local root browse: %#v", rootBrowse.Items)
	}

	metaRoot, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "local-library", Type: "metadata-root", ID: "metadata"})
	if err != nil {
		t.Fatal(err)
	}
	if len(metaRoot.Items) != 3 || metaRoot.Items[0].BrowseTarget == nil || metaRoot.Items[1].BrowseTarget == nil || metaRoot.Items[2].BrowseTarget == nil {
		t.Fatalf("metadata categories=%#v", metaRoot.Items)
	}
	artistAlbums, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "local-library", Type: "metadata-artist", ID: "artist-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(artistAlbums.Items) != 1 || artistAlbums.Items[0].PlaybackTarget == nil || artistAlbums.Items[0].PlaybackTarget.ID != albumFolder.ID || !artistAlbums.Items[0].Capabilities.CanBindRFID {
		t.Fatalf("artist album playback=%#v", artistAlbums.Items)
	}
	series, err := api.browseProviderContent(context.Background(), ContentBrowseTarget{Provider: "local-library", Type: "metadata-series-item", ID: "series-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Items) != 1 || series.Items[0].DisplayName != "Episode Seven" || series.Items[0].PlaybackTarget == nil || series.Items[0].PlaybackTarget.ID != episodeFolder.ID {
		t.Fatalf("series episode playback=%#v", series.Items)
	}
	if _, ok := lib.Folder(albumFolder.ID); !ok {
		t.Fatal("metadata album playback context is not resolvable by the local player")
	}
}

func TestPhase28AdminLibraryInventoryIncludesMetadataRFIDTargets(t *testing.T) {
	physical := library.Folder{ID: "physical-1", Name: "Physical", Relative: "Physical", Tracks: []library.Track{{ID: "p1", Title: "Track"}}}
	playlist := library.Folder{ID: "playlist-1", Name: "Mix", Relative: "Mix.m3u", Kind: "playlist", Tracks: []library.Track{{ID: "p1", Title: "Track"}}}
	album := library.Folder{ID: "meta-album-1", Name: "Album from tags", Relative: "@metadata/metadata-album/a", Kind: "metadata-album", Tracks: []library.Track{{ID: "p1", Title: "Track"}}}
	episode := library.Folder{ID: "meta-episode-1", Name: "Episode from tags", Relative: "@metadata/metadata-episode/e", Kind: "metadata-episode", Tracks: []library.Track{{ID: "p1", Title: "Track"}}}
	api := &API{Library: &library.Library{
		Root:    t.TempDir(),
		Folders: []library.Folder{physical, playlist},
		Metadata: library.MetadataIndex{Playable: map[string]library.Folder{
			album.ID:   album,
			episode.ID: episode,
		}},
	}}
	req := httptest.NewRequest(http.MethodGet, "/api/library", nil)
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var folders []library.Folder
	if err := json.Unmarshal(rec.Body.Bytes(), &folders); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, folder := range folders {
		ids[folder.ID] = folder.Kind
	}
	for id, kind := range map[string]string{
		physical.ID: "", playlist.ID: "playlist", album.ID: "metadata-album", episode.ID: "metadata-episode",
	} {
		if got, ok := ids[id]; !ok || got != kind {
			t.Fatalf("Admin RFID inventory missing %s kind=%q: %#v", id, kind, folders)
		}
	}
}
