package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestParseAudibleTime(t *testing.T) {
	got := parseAudibleTime("2024-08-14 16:55:53.03")
	if got.IsZero() || got.UTC().Format(time.RFC3339Nano) != "2024-08-14T16:55:53.03Z" {
		t.Fatalf("unexpected time: %v", got)
	}
}

func TestImportAudibleProgressUsesCrossClientPosition(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}

	result := map[string]any{
		"items": []any{
			map[string]any{
				"asin": "BOOK1", "title": "Das Dorf", "authors": []any{"Autor"},
				"cover": "https://example.invalid/cover.jpg", "runtime_minutes": float64(600),
				"percent_complete": float64(50), "is_finished": false,
				"position_ms": float64(18_000_000), "last_updated": "2026-09-28 10:00:00.123",
			},
		},
	}
	imported, err := api.importAudibleProgress(result)
	if err != nil || imported != 1 {
		t.Fatalf("imported=%d err=%v", imported, err)
	}
	progress, ok, err := db.LoadProgress("audible", "", "BOOK1")
	if err != nil || !ok {
		t.Fatalf("progress missing: ok=%v err=%v", ok, err)
	}
	if progress.PositionMS != 18_000_000 || progress.DurationMS != 36_000_000 || progress.Completed {
		t.Fatalf("unexpected progress: %#v", progress)
	}
	if progress.Title != "Das Dorf" || progress.Subtitle != "Autor" || progress.ContextID != "BOOK1" {
		t.Fatalf("metadata not imported: %#v", progress)
	}
	if progress.UpdatedAt.UTC().Format(time.RFC3339Nano) != "2026-09-28T10:00:00.123Z" {
		t.Fatalf("remote timestamp not preserved: %v", progress.UpdatedAt)
	}
	imported, err = api.importAudibleProgress(result)
	if err != nil || imported != 0 {
		t.Fatalf("unchanged remote progress should not rewrite SQLite: imported=%d err=%v", imported, err)
	}
}

func TestImportAudibleProgressNeverRegressesNewerLocalPosition(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	newer := time.Date(2026, 9, 28, 11, 0, 0, 0, time.UTC)
	if err = db.SaveProgress(store.Progress{
		Provider: "audible", MediaID: "BOOK1", ContextID: "BOOK1",
		PositionMS: 20_000, DurationMS: 100_000, Title: "Book", UpdatedAt: newer,
	}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	result := map[string]any{
		"items": []any{map[string]any{
			"asin": "BOOK1", "title": "Book", "runtime_minutes": float64(2),
			"position_ms": float64(10_000), "last_updated": "2026-09-28 10:00:00",
		}},
	}
	imported, err := api.importAudibleProgress(result)
	if err != nil || imported != 0 {
		t.Fatalf("imported=%d err=%v", imported, err)
	}
	progress, ok, err := db.LoadProgress("audible", "", "BOOK1")
	if err != nil || !ok || progress.PositionMS != 20_000 {
		t.Fatalf("newer progress regressed: %#v ok=%v err=%v", progress, ok, err)
	}
}

func TestImportAudibleProgressDoesNotGuessCompletionNearEnd(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	result := map[string]any{
		"items": []any{map[string]any{
			"asin": "NEAREND", "title": "Near end", "runtime_minutes": float64(60),
			"is_finished": false, "position_ms": float64(3_599_000),
			"last_updated": "2026-09-28 10:00:00",
		}},
	}
	if _, err = api.importAudibleProgress(result); err != nil {
		t.Fatal(err)
	}
	progress, ok, err := db.LoadProgress("audible", "", "NEAREND")
	if err != nil || !ok || progress.Completed {
		t.Fatalf("Audible unfinished state must remain resumable: %#v ok=%v err=%v", progress, ok, err)
	}
}

func TestImportAudibleProgressMarksFinishedBookCompleted(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := &API{Store: db}
	result := map[string]any{
		"items": []any{map[string]any{
			"asin": "DONE", "title": "Done", "runtime_minutes": float64(60),
			"is_finished": true, "position_ms": float64(3_500_000),
			"last_updated": "2026-09-28 10:00:00",
			"finished_at":  "2026-09-28T10:01:00Z",
		}},
	}
	if _, err = api.importAudibleProgress(result); err != nil {
		t.Fatal(err)
	}
	progress, ok, err := db.LoadProgress("audible", "", "DONE")
	if err != nil || !ok || !progress.Completed {
		t.Fatalf("finished progress not completed: %#v ok=%v err=%v", progress, ok, err)
	}
	if progress.UpdatedAt.UTC().Format(time.RFC3339) != "2026-09-28T10:01:00Z" {
		t.Fatalf("finished timestamp not preferred: %v", progress.UpdatedAt)
	}
}

func TestAudibleLibraryAndResumeItems(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100},
		Theme:   "modern-dark",
		Providers: store.ProviderSettings{
			Audible: store.ProviderAccountSettings{Enabled: true, Country: "DE"},
		},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	api.audibleLibrary = []audibleSyncItem{{
		ASIN: "BOOK1", Title: "Das Dorf", Authors: []string{"Autor"},
		Cover: "https://example.invalid/cover.jpg", PurchaseDate: "2026-01-02T03:04:05Z",
	}}
	items := api.audibleLibraryItems(HomeRowConfig{Provider: "audible", SourceType: "book", SourceRef: "BOOK1"})
	if len(items) != 1 {
		t.Fatalf("items=%#v", items)
	}
	item := items[0]
	if item.Kind != "audible-book" || item.Provider != "audible" || item.AudiblePlayASIN != "BOOK1" || item.Title != "Das Dorf" {
		t.Fatalf("unexpected Audible item: %#v", item)
	}
	if !item.Capabilities.CanPlay || item.ResumePolicy != "position" {
		t.Fatalf("missing Audible capabilities: %#v", item)
	}

	progress := store.Progress{
		Provider: "audible", MediaID: "BOOK1", ContextID: "BOOK1",
		PositionMS: 123_000, DurationMS: 600_000,
		Title: "Das Dorf", Subtitle: "Autor", Cover: item.Cover,
		UpdatedAt: time.Date(2026, 9, 28, 10, 0, 0, 0, time.UTC),
	}
	resume, ok := api.audibleResumeItem(progress)
	if !ok || resume.ResumeTarget == nil || resume.ResumeTarget.Provider != "audible" || resume.ResumeTarget.PositionMS != 123_000 {
		t.Fatalf("unexpected Audible resume item: %#v", resume)
	}
}

func TestAudibleMultipleSelectionUsesGenericCollectionMode(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100},
		Theme:   "modern-dark",
		Providers: store.ProviderSettings{
			Audible: store.ProviderAccountSettings{Enabled: true, Country: "DE"},
		},
	})
	if _, err = db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	selection := `["BOOK2","BOOK1"]`
	nav := store.Navigation{Categories: []store.Category{{
		ID: "books", Labels: map[string]string{"de": "Hörbücher"},
		Rows: []store.Row{{
			ID: "seiten-welt", Labels: map[string]string{"de": "Die Seiten der Welt Saga"},
			Provider: "audible", SourceType: "collection", SourceRef: selection, SortMode: "manual", Collection: true,
		}},
	}}}
	if err = db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	api.audibleLibrary = []audibleSyncItem{
		{ASIN: "BOOK1", Title: "Die Seiten der Welt", Authors: []string{"Kai Meyer"}, Cover: "cover1"},
		{ASIN: "BOOK2", Title: "Nachtland", Authors: []string{"Kai Meyer"}, Cover: "cover2"},
	}
	row := HomeRowConfig{
		ID: "seiten-welt", Labels: map[string]string{"de": "Die Seiten der Welt Saga"},
		Provider: "audible", SourceType: "collection", SourceRef: selection,
	}
	items := api.audibleLibraryItems(row)
	if len(items) != 2 || items[0].Title != "Nachtland" || items[1].Title != "Die Seiten der Welt" {
		t.Fatalf("multiple Audible books must stay direct without generic wrapping: %#v", items)
	}

	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 1 || len(home.Categories[0].Rows[0].Items) != 1 {
		t.Fatalf("unexpected collection home shape: %#v", home)
	}
	group := home.Categories[0].Rows[0].Items[0]
	if group.Kind != "media-collection" || group.Title != "Die Seiten der Welt Saga" || group.CollectionBrowse == nil || group.CollectionBrowse.RowID != "seiten-welt" {
		t.Fatalf("unexpected generic collection card: %#v", group)
	}
	if !group.Capabilities.CanBrowse || group.AudiblePlayASIN != "" {
		t.Fatalf("collection must browse instead of direct-play: %#v", group)
	}

	children := api.collectionChildren("seiten-welt")
	if children.Total != 2 || len(children.Items) != 2 {
		t.Fatalf("children=%#v", children)
	}
	if children.Items[0].ProviderType != "audible-book" || children.Items[0].Name != "Nachtland" ||
		children.Items[1].ProviderType != "audible-book" || children.Items[1].Name != "Die Seiten der Welt" {
		t.Fatalf("manual collection order not preserved: %#v", children.Items)
	}
	for _, child := range children.Items {
		if !child.CollectionItem || !child.Capabilities.CanPlay || child.AudiblePlayASIN == "" {
			t.Fatalf("collection child lost Audible playback target: %#v", child)
		}
	}

	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/collection/seiten-welt/children", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"provider_type":"audible-book"`) || !strings.Contains(w.Body.String(), `"name":"Nachtland"`) {
		t.Fatalf("generic collection route: %d %s", w.Code, w.Body.String())
	}
}

func TestAudiblePushBackoffSpacesOutFailedPushes(t *testing.T) {
	var b audiblePushBackoff
	now := time.Unix(1_000_000, 0)
	if !b.allow("A", now) {
		t.Fatal("first push must be allowed")
	}
	b.failed("A", now)
	if b.allow("A", now.Add(5*time.Second)) {
		t.Fatal("a failing book must not be pushed again on the next 5 s poll")
	}
	if !b.allow("B", now.Add(5*time.Second)) {
		t.Fatal("a different book must be tried at once")
	}
	if !b.allow("A", now.Add(audiblePushRetryMin)) {
		t.Fatal("retry must be allowed after the minimum delay")
	}
	// Repeated failures double the delay up to the maximum.
	at := now
	for i := 0; i < 20; i++ {
		at = at.Add(b.delay)
		b.failed("A", at)
	}
	if b.delay != audiblePushRetryMax {
		t.Fatalf("delay = %s, want capped at %s", b.delay, audiblePushRetryMax)
	}
	b.succeeded()
	if !b.allow("A", at) || b.delay != 0 {
		t.Fatalf("success must reset the backoff, got %#v", b)
	}
	// A failure for another book restarts at the minimum delay.
	b.failed("A", at)
	b.failed("A", at)
	b.failed("B", at)
	if b.delay != audiblePushRetryMin || b.asin != "B" {
		t.Fatalf("new book must restart at the minimum delay, got %#v", b)
	}
}
