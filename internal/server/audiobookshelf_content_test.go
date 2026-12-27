package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func absContentAPI(t *testing.T) (*API, *fakeABS, func(method, path, body string) *httptest.ResponseRecorder) {
	t.Helper()
	a, fake, _ := absTestAPI(t, false)
	if err := a.Store.SaveAdminPasswordHash("hash"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerAudiobookshelf(mux)
	return a, fake, func(method, path, body string) *httptest.ResponseRecorder {
		return callJSON(mux, method, path, body)
	}
}

func callJSON(mux *http.ServeMux, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func setABSEnabled(t *testing.T, enabled bool) {
	t.Helper()
	if err := pluginAppManager().SetEnabled("community.audiobookshelf", enabled); err != nil {
		t.Fatal(err)
	}
}

func setParental(t *testing.T, a *API, blocked ...string) {
	t.Helper()
	box, _, err := a.Store.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	box.ParentalControl.Enabled = len(blocked) > 0
	box.ParentalControl.BlockedProviders = blocked
	if err := a.Store.SaveBoxSettings(box); err != nil {
		t.Fatal(err)
	}
}

func TestAudiobookshelfTiles(t *testing.T) {
	a, _, call := absContentAPI(t)
	row := HomeRowConfig{ID: "buecher", Provider: absProvider}
	const add = `{"row_id":"buecher","book_id":"b1"}`
	w := call(http.MethodPost, "/api/admin/audiobookshelf/content", add)
	var item store.AudiobookshelfContentItem
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &item) != nil || item.Title == "" || item.LibraryID != "lib" {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(http.MethodPost, "/api/admin/audiobookshelf/content", add); w.Code != 409 {
		t.Fatal("added twice:", w.Code)
	}
	if w := call(http.MethodPost, "/api/admin/audiobookshelf/content", `{"row_id":"buecher","book_id":"other"}`); w.Code == 200 {
		t.Fatal("book of an unapproved library added")
	}
	if w := call(http.MethodGet, "/api/admin/audiobookshelf/search?q=b", ""); w.Code != 200 || strings.Contains(w.Body.String(), `"other"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	tiles := func() []HomeItem { return a.homeItemsForRow(row) }
	got := tiles()
	if len(got) != 1 || got[0].PlaybackTarget == nil || got[0].PlaybackTarget.ID != "b1" || !got[0].Capabilities.CanBindRFID || got[0].Requires != requiresNetwork {
		t.Fatalf("tiles %+v", got)
	}
	if err := a.ExecutePlaybackTarget(context.Background(), *got[0].PlaybackTarget); err != nil {
		t.Fatal(err)
	}
	if p := a.currentLocalProvider(); p != absProvider {
		t.Fatal("playing provider is", p)
	}
	// Without an active app: no tile, no request to the server.
	setABSEnabled(t, false)
	if len(tiles()) != 0 {
		t.Fatal("tile without an active app")
	}
	for _, c := range [][3]string{{http.MethodPost, "/api/admin/audiobookshelf/content", add}, {http.MethodGet, "/api/admin/audiobookshelf/search?q=b", ""}} {
		if w := call(c[0], c[1], c[2]); w.Code != 403 {
			t.Fatal(c[1], w.Code)
		}
	}
	setABSEnabled(t, true)
	// A withdrawn library hides its books and brings them back.
	cfg, _ := a.Store.LoadAudiobookshelf()
	cfg.Libraries = []string{"elsewhere"}
	if err := a.Store.SaveAudiobookshelf(cfg); err != nil {
		t.Fatal(err)
	}
	if len(tiles()) != 0 {
		t.Fatal("tile of a withdrawn library")
	}
	cfg.Libraries = []string{"lib"}
	if err := a.Store.SaveAudiobookshelf(cfg); err != nil {
		t.Fatal(err)
	}
	if len(tiles()) != 1 {
		t.Fatal("tile did not come back")
	}
	if w := call(http.MethodDelete, "/api/admin/audiobookshelf/content/"+item.ID, ""); w.Code != 200 || len(tiles()) != 0 {
		t.Fatal("delete", w.Code)
	}
	if w := call(http.MethodDelete, "/api/admin/audiobookshelf/content/"+item.ID, ""); w.Code != 404 {
		t.Fatal("second delete", w.Code)
	}
}

func TestAudiobookshelfBlockCoversEveryWay(t *testing.T) {
	a, _, call := absContentAPI(t)
	if w := call(http.MethodPost, "/api/admin/audiobookshelf/content", `{"row_id":"buecher","book_id":"b1"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	target := PlaybackTarget{Type: audiobookshelfTargetType, ID: "b1"}
	bridge := func() int {
		w := httptest.NewRecorder()
		a.audiobookshelfBridge(w, httptest.NewRequest(http.MethodPost, "/", nil), "audiobookshelf.play", json.RawMessage(`{"id":"b1"}`))
		return w.Code
	}
	setParental(t, a, "local-library")
	if err := a.ExecutePlaybackTarget(context.Background(), target); err != nil {
		t.Fatal("blocking local media must not block Audiobookshelf:", err)
	}
	a.enforceParentalControl(context.Background())
	if s := a.Player.Status().State; s != "playing" {
		t.Fatal("paused as local media:", s)
	}
	setParental(t, a, absProvider)
	a.enforceParentalControl(context.Background())
	if s := a.Player.Status().State; s == "playing" {
		t.Fatal("a running book went on after the block")
	}
	if err := a.ExecutePlaybackTarget(context.Background(), target); err == nil {
		t.Fatal("card or tile started a blocked book")
	}
	if code := bridge(); code != 403 {
		t.Fatal("app started a blocked book:", code)
	}
	if err := a.ExecuteTransport(context.Background(), CommandPlayPause); err == nil {
		t.Fatal("button resumed a blocked book")
	}
	if items := a.collectionChildrenForTest(t); len(items) != 0 {
		t.Fatal("blocked tile shown")
	}
	setParental(t, a)
	if code := bridge(); code != 200 {
		t.Fatal("unblocked book does not play:", code)
	}
}

func (a *API) collectionChildrenForTest(t *testing.T) []HomeItem {
	t.Helper()
	return parentalFilterItems(a.parentalSettings(), a.homeItemsForRow(HomeRowConfig{ID: "buecher", Provider: absProvider}))
}

func TestAudiobookshelfCard(t *testing.T) {
	a, _, call := absContentAPI(t)
	nav := store.Navigation{Categories: []store.Category{{ID: "hoeren", Labels: map[string]string{"de": "Hören", "en": "Listen"}, Rows: []store.Row{{ID: "buecher", Provider: absProvider}}}}}
	if err := a.Store.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	direct := store.RFIDBinding{TargetType: audiobookshelfTargetType, TargetID: "b1"}
	row := store.RFIDBinding{TargetType: "navigation-row", TargetID: "buecher"}
	if _, err := a.resolveRFIDTarget(row); err == nil {
		t.Fatal("an empty row resolved")
	}
	if label, ok := a.resolveRFIDBindingLabel(direct); ok || label != "Audiobookshelf · b1" {
		t.Fatal(label, ok)
	}
	w := call(http.MethodPost, "/api/admin/audiobookshelf/content", `{"row_id":"buecher","book_id":"b1"}`)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	for _, b := range []store.RFIDBinding{direct, row} {
		target, err := a.resolveRFIDTarget(b)
		if err != nil || target.Type != audiobookshelfTargetType || target.ID != "b1" {
			t.Fatalf("%+v %v", target, err)
		}
		if err := a.ExecutePlaybackTarget(context.Background(), target); err != nil {
			t.Fatal(err)
		}
	}
	if label, ok := a.resolveRFIDBindingLabel(direct); !ok || label == "Audiobookshelf · b1" {
		t.Fatal(label, ok)
	}
}

func TestAudiobookshelfFavoriteWaitsForItsApp(t *testing.T) {
	a, _, call := absContentAPI(t)
	if w := call(http.MethodPost, "/api/admin/audiobookshelf/content", `{"row_id":"buecher","book_id":"b1"}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	raw, err := json.Marshal(a.homeItemsForRow(HomeRowConfig{ID: "buecher", Provider: absProvider})[0])
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerFavoriteRoutes(mux)
	w := callJSON(mux, http.MethodPost, "/api/favorites/toggle", `{"item":`+string(raw)+`}`)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	count := func() int {
		items, _, err := a.favoriteItems()
		if err != nil {
			t.Fatal(err)
		}
		return len(items)
	}
	if count() != 1 {
		t.Fatal("favorite not stored")
	}
	setABSEnabled(t, false)
	if count() != 0 {
		t.Fatal("favorite shown without an active app")
	}
	setABSEnabled(t, true)
	if count() != 1 {
		t.Fatal("favorite lost")
	}
	clean, ok := a.archiveFavorite(HomeItem{Title: "Buch", PlaybackTarget: &PlaybackTarget{Provider: absProvider, Type: audiobookshelfTargetType, ID: "b1"}}, true)
	if !ok || clean.PlaybackTarget.ID != "b1" {
		t.Fatalf("profile archive drops the favorite: %+v", clean)
	}
}
