package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/artwork"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestSortRenderedCategoryRowsUsesVisibleTitlesAndStableManualOrder(t *testing.T) {
	rows := []HomeRow{
		{ID: "001", Labels: map[string]string{"de": "Ignored"}, Items: []HomeItem{{Title: "Zebra"}, {Title: "second"}}},
		{ID: "002", Items: []HomeItem{{Title: "apfel", Provider: "music-assistant"}}},
		{ID: "003", Items: []HomeItem{{Title: "Mango"}}},
	}
	for _, tc := range []struct{ mode, want string }{
		{"", "002,003,001"}, {"alpha_asc", "002,003,001"}, {"alpha_desc", "001,003,002"}, {"manual", "001,002,003"},
	} {
		got := append([]HomeRow(nil), rows...)
		sortRenderedCategoryRows(got, tc.mode, "de")
		if strings.Join([]string{got[0].ID, got[1].ID, got[2].ID}, ",") != tc.want {
			t.Fatalf("%s: wrong order: %#v", tc.mode, got)
		}
		for _, row := range got {
			if row.ID == "001" && row.Items[1].Title != "second" {
				t.Fatal("category ordering changed row ordering")
			}
		}
	}
}

func TestHomeAppliesCategorySortModeToMediaRows(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	})); err != nil {
		t.Fatal(err)
	}
	nav := store.Navigation{Categories: []store.Category{{
		ID: "mixed", Labels: map[string]string{"de": "Gemischt"}, SortMode: "alpha_asc",
		Rows: []store.Row{
			{ID: "z-row", Labels: map[string]string{"de": "Zebra"}, Provider: "local-library", SourceType: "path", SourceRef: "z"},
			{ID: "a-row", Labels: map[string]string{"de": "Apfel"}, Provider: "local-library", SourceType: "path", SourceRef: "a"},
		},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: &library.Library{Root: "/media"}}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 2 {
		t.Fatalf("unexpected home: %#v", home)
	}
	if home.Categories[0].Rows[0].ID != "a-row" || home.Categories[0].Rows[1].ID != "z-row" {
		t.Fatalf("category rows not sorted A-Z: %#v", home.Categories[0].Rows)
	}
}

func TestSortHomeItemsAlphaAscAndDesc(t *testing.T) {
	items := []HomeItem{{Title: "Banane"}, {Title: "apfel"}, {Title: "Clementine"}}
	sortHomeItems(items, "alpha_asc")
	if got := []string{items[0].Title, items[1].Title, items[2].Title}; got[0] != "apfel" || got[1] != "Banane" || got[2] != "Clementine" {
		t.Fatalf("alpha_asc: unexpected order %#v (must be case-insensitive)", got)
	}
	sortHomeItems(items, "alpha_desc")
	if got := []string{items[0].Title, items[1].Title, items[2].Title}; got[0] != "Clementine" || got[1] != "Banane" || got[2] != "apfel" {
		t.Fatalf("alpha_desc: unexpected order %#v", got)
	}
}

func TestSortHomeItemsNaturalAndEpisodeNumbers(t *testing.T) {
	original := []HomeItem{
		{Title: "LEGO Ninjago – Folge 10"},
		{Title: "LEGO Ninjago – Folge 2"},
		{Title: "LEGO Ninjago – Folge 1"},
		{Title: "Thema ohne Nummer"},
		{Title: "LEGO Ninjago – Folge 20"},
	}
	tests := []struct {
		mode     string
		expected []string
	}{
		{"natural_asc", []string{"Folge 1", "Folge 2", "Folge 10", "Folge 20", "Thema"}},
		{"numeric_asc", []string{"Folge 1", "Folge 2", "Folge 10", "Folge 20", "Thema"}},
		{"numeric_desc", []string{"Folge 20", "Folge 10", "Folge 2", "Folge 1", "Thema"}},
		{"natural_desc", []string{"Thema", "Folge 20", "Folge 10", "Folge 2", "Folge 1"}},
	}
	for _, tc := range tests {
		items := append([]HomeItem(nil), original...)
		sortHomeItems(items, tc.mode)
		for i, fragment := range tc.expected {
			if !strings.Contains(items[i].Title, fragment) {
				t.Fatalf("%s: position %d got %q, expected %q", tc.mode, i, items[i].Title, fragment)
			}
		}
	}
	if compareNaturalTitle("Folge 000000000000002", "Folge 10") >= 0 {
		t.Fatal("numeric compare must work without overflow")
	}
}

func TestSortHomeItemsDateAscAndDescWithUnknownDatesTrailing(t *testing.T) {
	items := []HomeItem{
		{Title: "no-date-1"},
		{Title: "newer", CreatedAt: "2026-02-01T00:00:00Z"},
		{Title: "older", CreatedAt: "2026-01-01T00:00:00Z"},
		{Title: "no-date-2"},
	}
	sortHomeItems(items, "date_asc")
	got := []string{items[0].Title, items[1].Title, items[2].Title, items[3].Title}
	if got[0] != "older" || got[1] != "newer" {
		t.Fatalf("date_asc: expected older before newer, got %#v", got)
	}
	if got[2] != "no-date-1" || got[3] != "no-date-2" {
		t.Fatalf("date_asc: expected unknown-date items to trail in their original relative order, got %#v", got)
	}

	items = []HomeItem{
		{Title: "no-date-1"},
		{Title: "newer", CreatedAt: "2026-02-01T00:00:00Z"},
		{Title: "older", CreatedAt: "2026-01-01T00:00:00Z"},
		{Title: "no-date-2"},
	}
	sortHomeItems(items, "date_desc")
	got = []string{items[0].Title, items[1].Title, items[2].Title, items[3].Title}
	if got[0] != "newer" || got[1] != "older" {
		t.Fatalf("date_desc: expected newer before older, got %#v", got)
	}
	if got[2] != "no-date-1" || got[3] != "no-date-2" {
		t.Fatalf("date_desc: expected unknown-date items to trail (not jump to the front), got %#v", got)
	}
}

func TestSortHomeItemsManualAndUnknownModeIsANoOp(t *testing.T) {
	original := []HomeItem{{Title: "Zebra"}, {Title: "Apfel"}, {Title: "Mango"}}
	for _, mode := range []string{"manual", "", "not-a-real-mode"} {
		items := append([]HomeItem{}, original...)
		sortHomeItems(items, mode)
		for i := range items {
			if items[i].Title != original[i].Title {
				t.Fatalf("mode %q: expected no reordering, got %#v", mode, items)
			}
		}
	}
}

// TestHomeAppliesRowSortMode is the end-to-end check that a row's
// persisted sort_mode (store.Row.SortMode, see the migration-9 comment in
// store.go) actually reaches sortHomeItems through Home(), not just that
// the pure function itself works.
func TestHomeAppliesRowSortMode(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "music", Labels: map[string]string{"de": "Musik"},
		Rows: []store.Row{{ID: "local-row", Labels: map[string]string{"de": "Lokal"}, Provider: "local-library", SourceType: "library", SortMode: "alpha_asc", Collection: true}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	lib := &library.Library{Root: "/media", Folders: []library.Folder{
		{ID: "f1", Name: "Zebra", Relative: "f1"},
		{ID: "f2", Name: "Apfel", Relative: "f2"},
	}}
	api := &API{Store: db, Library: lib}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	if items := home.Categories[0].Rows[0].Items; len(items) != 1 || items[0].Kind != "media-collection" {
		t.Fatalf("expected one collection card for the full local library, got %#v", items)
	}
	children := ttsRequest(t, api.Handler(), http.MethodGet, "/api/collection/local-row/children", "")
	if children.Code != 200 {
		t.Fatalf("children status=%d body=%s", children.Code, children.Body.String())
	}
	var browse collectionBrowseResponse
	if err := json.Unmarshal(children.Body.Bytes(), &browse); err != nil {
		t.Fatal(err)
	}
	if len(browse.Items) != 2 || browse.Items[0].Title != "Apfel" || browse.Items[1].Title != "Zebra" {
		t.Fatalf("expected alpha_asc order [Apfel, Zebra] from the row's persisted sort_mode, got %#v", browse.Items)
	}
}

// TestHomeAppliesIndependentSortModePerRow proves sortHomeItems' per-row
// application inside Home()'s loop never leaks state between rows: two
// rows rendering the exact same underlying folders with different
// sort_mode values must each come out correctly and independently
// ordered, not both ending up with the same (e.g. last-applied) order.
func TestHomeAppliesIndependentSortModePerRow(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "music", Labels: map[string]string{"de": "Musik"},
		Rows: []store.Row{
			{ID: "row-asc", Labels: map[string]string{"de": "Aufsteigend"}, Provider: "local-library", SourceType: "library", SortMode: "alpha_asc", Collection: true},
			{ID: "row-desc", Labels: map[string]string{"de": "Absteigend"}, Provider: "local-library", SourceType: "library", SortMode: "alpha_desc", Collection: true},
			{ID: "row-manual", Labels: map[string]string{"de": "Manuell"}, Provider: "local-library", SourceType: "library", SortMode: "manual", Collection: true},
		},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	lib := &library.Library{Root: "/media", Folders: []library.Folder{
		{ID: "f1", Name: "Zebra", Relative: "f1"},
		{ID: "f2", Name: "Apfel", Relative: "f2"},
	}}
	api := &API{Store: db, Library: lib}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	rows := map[string][]string{}
	for _, row := range home.Categories[0].Rows {
		if len(row.Items) != 1 || row.Items[0].Kind != "media-collection" {
			t.Fatalf("row %s did not render as one collection card: %#v", row.ID, row.Items)
		}
		w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/collection/"+row.ID+"/children", "")
		if w.Code != 200 {
			t.Fatalf("row %s children status=%d body=%s", row.ID, w.Code, w.Body.String())
		}
		var browse collectionBrowseResponse
		if err := json.Unmarshal(w.Body.Bytes(), &browse); err != nil {
			t.Fatal(err)
		}
		titles := make([]string, len(browse.Items))
		for i, item := range browse.Items {
			titles[i] = item.Title
		}
		rows[row.ID] = titles
	}
	if got := rows["row-asc"]; len(got) != 2 || got[0] != "Apfel" || got[1] != "Zebra" {
		t.Fatalf("row-asc: expected [Apfel, Zebra], got %#v", got)
	}
	if got := rows["row-desc"]; len(got) != 2 || got[0] != "Zebra" || got[1] != "Apfel" {
		t.Fatalf("row-desc: expected [Zebra, Apfel], got %#v (must not leak row-asc's order)", got)
	}
	if got := rows["row-manual"]; len(got) != 2 || got[0] != "Zebra" || got[1] != "Apfel" {
		t.Fatalf("row-manual: expected the library's own scan order [Zebra, Apfel] untouched, got %#v", got)
	}
}

func TestSaveAndLoadNavigationRoundTripsSortMode(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "cat1", Labels: map[string]string{"de": "Kategorie"},
		Rows: []store.Row{{ID: "row1", Labels: map[string]string{"de": "Reihe"}, Provider: "local-library", SortMode: "date_desc"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	loaded, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Categories) != 1 || len(loaded.Categories[0].Rows) != 1 {
		t.Fatalf("unexpected shape: %#v", loaded)
	}
	if got := loaded.Categories[0].Rows[0].SortMode; got != "date_desc" {
		t.Fatalf("expected sort_mode=date_desc to round-trip, got %q", got)
	}
}

func TestSaveNavigationDefaultsEmptySortModeToManual(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A caller that never sets SortMode at all (e.g. existing callers/tests
	// written before this field existed) must keep working exactly as
	// before -- see the migration-9 comment in store.go.
	nav := store.Navigation{Categories: []store.Category{{
		ID: "cat1", Labels: map[string]string{"de": "Kategorie"},
		Rows: []store.Row{{ID: "row1", Labels: map[string]string{"de": "Reihe"}, Provider: "local-library"}},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	loaded, err := db.LoadNavigation()
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Categories[0].Rows[0].SortMode; got != "manual" {
		t.Fatalf("expected an omitted sort_mode to default to manual, got %q", got)
	}
}

func TestValidateNavigationRejectsUnknownSortMode(t *testing.T) {
	nav := store.Navigation{Categories: []store.Category{{
		ID: "cat1", Labels: map[string]string{"de": "Kategorie"},
		Rows: []store.Row{{ID: "row1", Labels: map[string]string{"de": "Reihe"}, Provider: "local-library", SortMode: "shuffle-randomly"}},
	}}}
	if err := store.ValidateNavigation(nav); err == nil {
		t.Fatal("expected an unknown sort_mode to be rejected")
	}
}

// TestHomeCategoryCarriesSpeechSource covers the category-overview screen's
// tap-to-speak: the label must reuse the exact "category"/<id> key
// registerNavigationSpeech (tts_content.go) already pre-renders under, so
// QML's tap-to-speak on a category card is a cache hit, not a second TTS
// registration path.
func TestHomeCategoryCarriesSpeechSource(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{
		{ID: "books", Labels: map[string]string{"de": "Hörbücher"}},
	}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	if len(home.Categories) != 1 {
		t.Fatalf("expected 1 category, got %d", len(home.Categories))
	}
	cat := home.Categories[0]
	if cat.SpeechSourceType != "category" || cat.SpeechSourceRef != "books" {
		t.Fatalf("expected speech_source_type=category, speech_source_ref=books, got %#v", cat)
	}
}

// TestHomeCategoryRendersMixedContentTypesCorrectly covers ROADMAP.md
// "Mixed Content / Medienhierarchie": one category, backed by three rows
// of different providers (local-library, spotify, radio), must render all
// of them together with each item's own correct dispatch -- an artist
// still browses, an album/playlist/radio station/local folder all play
// directly. This is the automated substitute for the manual "Mixed
// Content" acceptance test that had no test content available on the
// device yet (see BACKLOG.md/TESTPLAN.md); it does not replace that real
// hardware/UI check.
func TestHomeCategoryRendersMixedContentTypesCorrectly(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	nav := store.Navigation{Categories: []store.Category{{
		ID: "mixed", Labels: map[string]string{"de": "Gemischt"},
		Rows: []store.Row{
			{ID: "local-row", Labels: map[string]string{"de": "Lokal"}, Provider: "local-library", SourceType: "path", SourceRef: "f1"},
			{ID: "spotify-row", Labels: map[string]string{"de": "Spotify"}, Provider: "spotify"},
			{ID: "radio-row", Labels: map[string]string{"de": "Radio"}, Provider: "radio"},
		},
	}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "artist", ProviderID: "art1", ProviderName: "Die Beatles",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "album", ProviderID: "alb1", ProviderName: "Abbey Road", DisplayName: "Abbey Road",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "spotify-row", ProviderType: "playlist", ProviderID: "pl1", ProviderName: "Lieblingslieder", DisplayName: "Lieblingslieder",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertRadioStation("radio-row", store.RadioStation{Name: "wdr2", DisplayName: "WDR 2", StreamURL: "http://stream.example/live"}); err != nil {
		t.Fatal(err)
	}
	lib := &library.Library{Root: "/media", Folders: []library.Folder{{ID: "f1", Name: "Hörspiel", Relative: "f1"}}}
	api := &API{Store: db, Library: lib}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	if len(home.Categories) != 1 {
		t.Fatalf("expected 1 category, got %d", len(home.Categories))
	}
	byTitle := map[string]HomeItem{}
	total := 0
	for _, row := range home.Categories[0].Rows {
		for _, item := range row.Items {
			byTitle[item.Title] = item
			total++
		}
	}
	if total != 5 {
		t.Fatalf("expected 5 items across all rows of the mixed category, got %d: %#v", total, byTitle)
	}
	tests := []struct {
		title            string
		wantBrowse       bool
		wantPlayURIOrCmd bool
	}{
		{"Die Beatles", true, false},
		{"Abbey Road", false, true},
		{"Lieblingslieder", false, true},
		{"WDR 2", false, true},
		{"Hörspiel", false, true},
	}
	for _, tt := range tests {
		item, ok := byTitle[tt.title]
		if !ok {
			t.Fatalf("expected item %q in the mixed category", tt.title)
		}
		hasBrowse := item.SpotifyBrowse != nil
		hasPlay := item.SpotifyPlayURI != "" || (item.Command.Action != "")
		if hasBrowse != tt.wantBrowse {
			t.Errorf("%s: expected browse=%v, got SpotifyBrowse=%#v", tt.title, tt.wantBrowse, item.SpotifyBrowse)
		}
		if hasPlay != tt.wantPlayURIOrCmd {
			t.Errorf("%s: expected direct-play=%v, got spotify_play_uri=%q command=%#v", tt.title, tt.wantPlayURIOrCmd, item.SpotifyPlayURI, item.Command)
		}
	}
}

// TestStaticAdminAssetsAreNeverCached guards against exactly the Phase 10
// acceptance finding where a stale browser-cached admin.js/index.html made
// already-deployed features (the sort-mode dropdown, RFID assignment)
// look missing even though the server was serving the current version:
// the embedded static webui assets must carry Cache-Control: no-store so a
// browser never has a reason to reuse an old copy across a redeploy.
func TestStaticAdminAssetsAreNeverCached(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	for _, path := range []string{"/admin/admin.js", "/admin/index.html", "/app.js"} {
		w := ttsRequest(t, api.Handler(), http.MethodGet, path, "")
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: expected Cache-Control: no-store, got %q (status=%d)", path, got, w.Code)
		}
	}
}

func TestAdminSettingsHaveNoGlobalSaveFallback(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}

	index := ttsRequest(t, api.Handler(), http.MethodGet, "/admin/", "")
	if index.Code != http.StatusOK {
		t.Fatalf("admin index status=%d", index.Code)
	}
	html := index.Body.String()
	start := strings.Index(html, `<form id="settings-form">`)
	if start < 0 {
		t.Fatal("settings form start not found in admin index")
	}
	end := strings.Index(html[start:], "</form>")
	if end < 0 {
		t.Fatal("settings form end not found in admin index")
	}
	settingsForm := html[start : start+end]
	if strings.Contains(settingsForm, `class="primary settings-save"`) {
		t.Fatal("legacy page-bottom settings save button must not return")
	}
	if strings.Contains(settingsForm, `type="submit"`) {
		t.Fatal("settings form must not contain submit buttons; persistent blocks need explicit local actions")
	}
	for _, marker := range []string{
		`data-settings-scope="audio"`,
		`data-settings-scope="display-power"`,
		`data-settings-scope="spotify"`,
		`data-settings-scope="mupihat"`,
		`data-settings-scope="rfid"`,
		`data-settings-scope="buttons"`,
		`data-settings-scope="system"`,
	} {
		if !strings.Contains(settingsForm, marker) {
			t.Errorf("missing local settings action %s", marker)
		}
	}

	script := ttsRequest(t, api.Handler(), http.MethodGet, "/admin/admin.js", "")
	if script.Code != http.StatusOK {
		t.Fatalf("admin.js status=%d", script.Code)
	}
	js := script.Body.String()
	if strings.Contains(js, "requestSubmit()") {
		t.Fatal("immediate controls must not submit the entire settings form")
	}
	for _, scope := range []string{"ui-size", "content-display", "theme", "splash-mode", "rfid-enabled", "bluetooth"} {
		if !strings.Contains(js, "persistSettingsScope('"+scope+"'") {
			t.Errorf("missing scoped immediate persistence for %s", scope)
		}
	}
	for _, marker := range []string{
		`id="update-installed-version"`,
		`id="update-channel-display"`,
	} {
		if !strings.Contains(html, marker) {
			t.Errorf("missing update status marker %s", marker)
		}
	}
	for _, marker := range []string{
		"function installReleaseVersion(version)",
		"release-switch-version",
		"entry.channel===currentChannel",
	} {
		if !strings.Contains(js, marker) {
			t.Errorf("missing historical version switch marker %q", marker)
		}
	}
}

// TestArtworkResponsesAreNotForcedNoStore is the flip side of the test
// above -- a Local AI review of the no-store change correctly flagged that
// applying it blanket to every response would defeat GET
// /api/artwork/{file}'s existing, legitimate long-lived caching (its
// filenames are content-hash-addressed, see validArtworkFile in
// capabilities.go: a changed cover gets a new hash/filename, so caching
// the old one forever is always safe, and http.ServeFile already handles
// this correctly via Last-Modified/ETag). no-store must stay scoped to
// webui.Handler() only.
func TestArtworkResponsesAreNotForcedNoStore(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "0123456789abcdef0123456789abcdef.jpg"), []byte("fake-jpeg"), 0644); err != nil {
		t.Fatal(err)
	}
	api := &API{ArtworkCache: &artwork.Cache{Dir: dir}}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/artwork/0123456789abcdef0123456789abcdef.jpg", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got == "no-store" {
		t.Fatalf("expected content-hash-addressed artwork to remain cacheable, got Cache-Control: %q", got)
	}
}
