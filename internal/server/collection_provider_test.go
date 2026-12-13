package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func saveCollectionTestRow(t *testing.T, db *store.Store, row store.Row) {
	t.Helper()
	row.Collection = true
	if row.Labels == nil {
		row.Labels = map[string]string{"de": "Meine Sammlung"}
	}
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "collection-test", Labels: map[string]string{"de": "Test"}, SortMode: "manual",
		Rows: []store.Row{row},
	}}}); err != nil {
		t.Fatal(err)
	}
}

func collectionTestCard(t *testing.T, api *API, rowID, wantTitle string) (HomeItem, collectionBrowseResponse) {
	t.Helper()
	if api.Player == nil {
		api.Player = testPlayer(t)
	}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 {
		t.Fatalf("unexpected Home shape: %#v", home)
	}
	row := home.Categories[0].Rows[0]
	if row.ID != rowID || len(row.Items) != 1 {
		t.Fatalf("row %q did not collapse to one collection card: %#v", rowID, row)
	}
	card := row.Items[0]
	if card.Kind != "media-collection" || card.Title != wantTitle || card.CollectionBrowse == nil || card.CollectionBrowse.RowID != rowID {
		t.Fatalf("unexpected collection card: %#v", card)
	}
	if !card.Capabilities.CanBrowse {
		t.Fatalf("collection card must browse: %#v", card.Capabilities)
	}
	children := api.collectionChildren(rowID)
	if children.Total != len(children.Items) {
		t.Fatalf("collection total=%d items=%d", children.Total, len(children.Items))
	}
	return card, children
}

func TestCollectionProviderMatrix(t *testing.T) {
	t.Run("local-library", func(t *testing.T) {
		api, _ := localBrowseFixture(t)
		row := HomeRowConfig{
			ID: "local-row", Labels: map[string]string{"de": "Meine lokalen Hörspiele"},
			Provider: "local-library", SourceType: "path", SourceRef: "Das Dorf",
			SortMode: "manual", Collection: true,
		}
		direct := api.localLibraryItems(row)
		if len(direct) != 1 || direct[0].Title != "Das Dorf" || direct[0].LocalBrowse == nil {
			t.Fatalf("local provider target before wrapping: %#v", direct)
		}
		api.HomeConfig = HomeConfig{Categories: []HomeCategoryConfig{{
			ID: "local", Labels: map[string]string{"de": "Lokal"}, SortMode: "manual", Rows: []HomeRowConfig{row},
		}}}
		_, children := collectionTestCard(t, api, row.ID, "Meine lokalen Hörspiele")
		if len(children.Items) != 1 || children.Items[0].Title != "Das Dorf" || children.Items[0].LocalBrowse == nil {
			t.Fatalf("local collection lost browse target: %#v", children.Items)
		}
	})

	t.Run("nas-library", func(t *testing.T) {
		localRoot := t.TempDir()
		nasRoot := t.TempDir()
		for _, name := range []string{"Folge 1", "Folge 2"} {
			dir := filepath.Join(nasRoot, name)
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "01.mp3"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		ref, err := store.NASSourceRef("home", "Das Dorf")
		if err != nil {
			t.Fatal(err)
		}
		lib, err := library.ScanWithSources(localRoot, []library.SourceRoot{{ID: ref, Root: nasRoot, Provider: "nas"}})
		if err != nil {
			t.Fatal(err)
		}
		row := HomeRowConfig{
			ID: "nas-row", Labels: map[string]string{"de": "Meine NAS-Hörspiele"},
			Provider: "nas-library", SourceType: "path", SourceRef: ref,
			SortMode: "manual", Collection: true,
		}
		api := &API{Library: lib, HomeConfig: HomeConfig{Categories: []HomeCategoryConfig{{
			ID: "nas", Labels: map[string]string{"de": "NAS"}, SortMode: "manual", Rows: []HomeRowConfig{row},
		}}}}
		_, children := collectionTestCard(t, api, row.ID, "Meine NAS-Hörspiele")
		if len(children.Items) != 1 || children.Items[0].NASBrowse == nil {
			t.Fatalf("NAS collection lost nested browse target: %#v", children.Items)
		}
	})

	t.Run("spotify", func(t *testing.T) {
		api, db := spotifyContentTestAPI(t, http.NewServeMux())
		saveCollectionTestRow(t, db, store.Row{
			ID: "spotify-row", Labels: map[string]string{"de": "Meine Spotify-Sachen"},
			Provider: "spotify", SortMode: "manual",
		})
		if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
			RowID: "spotify-row", ProviderType: "artist", ProviderID: "artist1",
			ProviderURI: "spotify:artist:artist1", ProviderName: "Künstler Eins",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
			RowID: "spotify-row", ProviderType: "playlist", ProviderID: "playlist1",
			ProviderURI: "spotify:playlist:playlist1", ProviderName: "Playlist Eins",
		}); err != nil {
			t.Fatal(err)
		}
		_, children := collectionTestCard(t, api, "spotify-row", "Meine Spotify-Sachen")
		if len(children.Items) != 2 ||
			children.Items[0].SpotifyBrowse == nil ||
			children.Items[0].SpotifyBrowse.ProviderID != "artist1" ||
			children.Items[1].SpotifyPlayURI != "spotify:playlist:playlist1" {
			t.Fatalf("Spotify collection lost browse/play targets: %#v", children.Items)
		}
	})

	t.Run("podcast", func(t *testing.T) {
		row := HomeRowConfig{
			ID: "podcast-row", Labels: map[string]string{"de": "Meine Podcasts"},
			Provider: "podcast", SourceType: "feed", SourceRef: "https://example.com/feed.xml",
			SortMode: "manual", Collection: true,
		}
		api := &API{HomeConfig: HomeConfig{Categories: []HomeCategoryConfig{{
			ID: "podcasts", Labels: map[string]string{"de": "Podcasts"}, SortMode: "manual", Rows: []HomeRowConfig{row},
		}}}}
		direct := api.podcastItemsForRow(row)
		if len(direct) != 1 || direct[0].Title == "Meine Podcasts" || direct[0].PodcastBrowse == nil {
			t.Fatalf("podcast row name affected direct provider item: %#v", direct)
		}
		_, children := collectionTestCard(t, api, row.ID, "Meine Podcasts")
		if len(children.Items) != 1 || children.Items[0].PodcastBrowse == nil {
			t.Fatalf("Podcast collection lost feed browse target: %#v", children.Items)
		}
	})

	t.Run("ard-sounds", func(t *testing.T) {
		row := HomeRowConfig{
			ID: "ard-row", Labels: map[string]string{"de": "Meine ARD-Sammlung"},
			Provider: "ard-sounds", SourceType: "show", SourceRef: ardTestShow,
			SortMode: "manual", Collection: true,
		}
		api := &API{HomeConfig: HomeConfig{Categories: []HomeCategoryConfig{{
			ID: "ard", Labels: map[string]string{"de": "ARD"}, SortMode: "manual", Rows: []HomeRowConfig{row},
		}}}}
		direct := api.ardSoundsItemsForRow(row)
		if len(direct) != 1 || direct[0].Title == "Meine ARD-Sammlung" || direct[0].ARDSoundsBrowse == nil {
			t.Fatalf("ARD row name affected direct provider item: %#v", direct)
		}
		_, children := collectionTestCard(t, api, row.ID, "Meine ARD-Sammlung")
		if len(children.Items) != 1 || children.Items[0].ARDSoundsBrowse == nil {
			t.Fatalf("ARD collection lost show browse target: %#v", children.Items)
		}
	})

	t.Run("radio", func(t *testing.T) {
		api, db := radioTestAPI(t)
		saveCollectionTestRow(t, db, store.Row{
			ID: "radio-row", Labels: map[string]string{"de": "Meine Radios"},
			Provider: "radio", SortMode: "manual",
		})
		if _, err := db.InsertRadioStation("radio-row", store.RadioStation{
			Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/wdr2",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.InsertRadioStation("radio-row", store.RadioStation{
			Name: "einslive", DisplayName: "1LIVE", StreamURL: "http://stream.example/1live",
		}); err != nil {
			t.Fatal(err)
		}
		_, children := collectionTestCard(t, api, "radio-row", "Meine Radios")
		if len(children.Items) != 2 {
			t.Fatalf("radio children=%#v", children.Items)
		}
		for _, child := range children.Items {
			if child.Command.Action != "radio" || child.Command.StreamURL == "" {
				t.Fatalf("Radio collection lost direct-play command: %#v", child)
			}
		}
	})

	t.Run("music-assistant", func(t *testing.T) {
		api, db := externalMediaTestAPI(t)
		settings, ok, err := db.LoadBoxSettings()
		if err != nil || !ok {
			t.Fatalf("settings: ok=%v err=%v", ok, err)
		}
		settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: "http://music-assistant.invalid:8095"}
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		saveCollectionTestRow(t, db, store.Row{
			ID: "ma-row", Labels: map[string]string{"de": "Meine Music-Assistant-Sammlung"},
			Provider: "music-assistant", SortMode: "manual",
		})
		if _, err := db.InsertExternalContentItem(store.ExternalContentItem{
			RowID: "ma-row", Provider: "music-assistant", MediaType: "album",
			ProviderID: "album1", ProviderURI: "library://album/album1", Name: "MA Album",
		}); err != nil {
			t.Fatal(err)
		}
		_, children := collectionTestCard(t, api, "ma-row", "Meine Music-Assistant-Sammlung")
		if len(children.Items) != 1 || children.Items[0].ExternalBrowse == nil || children.Items[0].ExternalBrowse.Provider != "music-assistant" {
			t.Fatalf("Music Assistant collection lost browse target: %#v", children.Items)
		}
	})

	t.Run("jellyfin", func(t *testing.T) {
		api, db := externalMediaTestAPI(t)
		settings, ok, err := db.LoadBoxSettings()
		if err != nil || !ok {
			t.Fatalf("settings: ok=%v err=%v", ok, err)
		}
		settings.Providers.Jellyfin = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: "http://jellyfin.invalid:8096"}
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		saveCollectionTestRow(t, db, store.Row{
			ID: "jf-row", Labels: map[string]string{"de": "Meine Jellyfin-Sammlung"},
			Provider: "jellyfin", SortMode: "manual",
		})
		if _, err := db.InsertExternalContentItem(store.ExternalContentItem{
			RowID: "jf-row", Provider: "jellyfin", MediaType: "track",
			ProviderID: "track1", ProviderURI: "jellyfin://track/track1", Name: "JF Track",
		}); err != nil {
			t.Fatal(err)
		}
		_, children := collectionTestCard(t, api, "jf-row", "Meine Jellyfin-Sammlung")
		if len(children.Items) != 1 || children.Items[0].ExternalPlay == nil || children.Items[0].ExternalPlay.Provider != "jellyfin" {
			t.Fatalf("Jellyfin collection lost direct-play target: %#v", children.Items)
		}
	})

	t.Run("resume", func(t *testing.T) {
		db, err := store.Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		saveCollectionTestRow(t, db, store.Row{
			ID: "resume-row", Labels: map[string]string{"de": "Weitermachen"},
			Provider: "resume-list", SourceType: "limit", SourceRef: "10", SortMode: "manual",
		})
		if err := db.SaveProgress(store.Progress{
			Provider: "podcast", MediaID: "episode-1",
			ContextID: "https://example.com/feed.xml", PositionMS: 90000, DurationMS: 300000,
			Title: "Folge 1", ContextTitle: "Mein Podcast",
		}); err != nil {
			t.Fatal(err)
		}
		api := &API{Store: db}
		_, children := collectionTestCard(t, api, "resume-row", "Weitermachen")
		if len(children.Items) != 1 || children.Items[0].ResumeTarget == nil || children.Items[0].ResumeTarget.MediaID != "episode-1" || children.Items[0].ResumeTarget.Provider != "podcast" {
			t.Fatalf("Resume collection lost resume target: %#v", children.Items)
		}
	})
}

func TestCollectionResumeHonorsUnderlyingParentalProviderBlocks(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{
		Enabled:          true,
		AllowedStart:     "00:00",
		AllowedEnd:       "23:59",
		BlockedProviders: []string{"podcast"},
	})
	saveCollectionTestRow(t, db, store.Row{
		ID: "resume-row", Labels: map[string]string{"de": "Weitermachen"},
		Provider: "resume-list", SourceType: "limit", SourceRef: "10", SortMode: "manual",
	})
	if err := db.SaveProgress(store.Progress{
		Provider: "podcast", MediaID: "episode-1",
		ContextID: "https://example.com/feed.xml", PositionMS: 90000, DurationMS: 300000,
		Title: "Folge 1", ContextTitle: "Mein Podcast",
	}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	children := api.collectionChildren("resume-row")
	if len(children.Items) != 0 {
		t.Fatalf("blocked Podcast resume leaked through collection: %#v", children.Items)
	}
}

func TestMediaRowNameHasNoEffectUntilCollectionIsEnabled(t *testing.T) {
	api, db := radioTestAPI(t)
	api.Player = testPlayer(t)
	nav := store.Navigation{Categories: []store.Category{{
		ID: "audio", Labels: map[string]string{"de": "Audio"}, SortMode: "manual",
		Rows: []store.Row{{
			ID: "radio-row", Labels: map[string]string{"de": "DIESER NAME DARF NICHT ERSCHEINEN"},
			Provider: "radio", SortMode: "manual",
		}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	station, err := db.InsertRadioStation("radio-row", store.RadioStation{
		Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/wdr2",
	})
	if err != nil {
		t.Fatal(err)
	}

	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 || len(home.Categories[0].Rows[0].Items) != 1 {
		t.Fatalf("unexpected direct Home shape: %#v", home)
	}
	item := home.Categories[0].Rows[0].Items[0]
	if item.Title != "WDR 2" || item.CollectionBrowse != nil {
		t.Fatalf("row name affected direct presentation: %#v", item)
	}
	label, ok := api.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "navigation-row", TargetID: "radio-row"})
	if !ok || label == "Regal · DIESER NAME DARF NICHT ERSCHEINEN" || label == "Sammlung · DIESER NAME DARF NICHT ERSCHEINEN" {
		t.Fatalf("row name affected non-collection RFID label: %q ok=%v", label, ok)
	}

	nav.Categories[0].Rows[0].Collection = true
	nav.Categories[0].Rows[0].Labels["de"] = "Meine Lieblingssender"
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	home = api.Home()
	card := home.Categories[0].Rows[0].Items[0]
	if card.Title != "Meine Lieblingssender" || card.CollectionBrowse == nil {
		t.Fatalf("collection name was not activated by the collection flag: %#v", card)
	}
	children := api.collectionChildren("radio-row")
	if len(children.Items) != 1 || children.Items[0].ID != station.ID || children.Items[0].Title != "WDR 2" {
		t.Fatalf("real station identity/name was not preserved under collection: %#v", children.Items)
	}
	label, ok = api.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "navigation-row", TargetID: "radio-row"})
	if !ok || label != "Sammlung · Meine Lieblingssender" {
		t.Fatalf("collection RFID label=%q ok=%v", label, ok)
	}
}

func TestMediaCountLabelFollowsBoxLanguage(t *testing.T) {
	for _, tc := range []struct {
		lang string
		n    int
		want string
	}{
		{"de", 2, "2 Medien"}, {"de", 1, "1 Medium"}, {"en", 3, "3 items"}, {"en-US", 1, "1 item"},
		{"fr", 2, "2 médias"}, {"xx", 2, "2 items"}, {"", 2, "2 items"},
	} {
		if got := mediaCountLabel(tc.lang, tc.n); got != tc.want {
			t.Errorf("mediaCountLabel(%q,%d)=%q want %q", tc.lang, tc.n, got, tc.want)
		}
	}
}

func TestBuiltInAppsAreNeverCollections(t *testing.T) {
	for _, provider := range []string{"piano", "games", "coloring-book"} {
		if rowIsCollection(HomeRowConfig{Provider: provider, Collection: true}) {
			t.Errorf("%s must not be grouped into a collection", provider)
		}
	}
	if !rowIsCollection(HomeRowConfig{Provider: "spotify", Collection: true}) {
		t.Error("spotify collection row lost")
	}
}
