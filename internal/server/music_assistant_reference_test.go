package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/store"
)

// referenceMA imitates a Music Assistant server that knows only some titles.
type referenceMA struct {
	mu        sync.Mutex
	titles    []string
	providers []maProviderInstance
	legacy    bool // before 2.11 every failure was a bare HTTP 500
	playError int  // playback fails for a reason unrelated to the title
	played    []string
	started   []string
	calls     []string
}

func (m *referenceMA) refuse(w http.ResponseWriter, status int) {
	if m.legacy {
		status = http.StatusInternalServerError
	}
	http.Error(w, "Internal server error", status)
}

func newReferenceAPI(t *testing.T, m *referenceMA) (*API, *store.Store) {
	t.Helper()
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.calls = append(m.calls, request.Command)
		w.Header().Set("Content-Type", "application/json")
		switch request.Command {
		case "player_queues/play_media":
			media, _ := request.Args["media"].(string)
			start, _ := request.Args["start_item"].(string)
			if !slices.Contains(m.titles, media) {
				m.refuse(w, http.StatusNotFound)
				return
			}
			if m.playError != 0 {
				http.Error(w, "player", m.playError)
				return
			}
			m.played, m.started = append(m.played, media), append(m.started, start)
			_, _ = w.Write([]byte("null"))
		case "providers":
			_ = json.NewEncoder(w).Encode(m.providers)
		case "music/item_by_uri":
			if uri, _ := request.Args["uri"].(string); !slices.Contains(m.titles, uri) {
				m.refuse(w, http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"name":"Title"}`))
		case "music/albums/album_tracks":
			source, _ := request.Args["provider_instance_id_or_domain"].(string)
			if !slices.ContainsFunc(m.providers, func(p maProviderInstance) bool { return p.InstanceID == source }) {
				m.refuse(w, http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`[{"item_id":"t1","uri":"` + source + `://track/t1","name":"One","media_type":"track","provider":"` + source + `"}]`))
		default:
			_, _ = w.Write([]byte("null"))
		}
	}))
	t.Cleanup(ma.Close)
	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", ma.URL, "test-token")
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Providers.MusicAssistant.PlayerID = "remote"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	return api, db
}

func maInstance(domain, id string, streaming, available bool) maProviderInstance {
	return maProviderInstance{Type: "music", Domain: domain, InstanceID: id, Streaming: streaming, Available: available}
}

// A service that was set up again has a new instance ID, but its titles keep
// their IDs. Everything else must not be guessed.
func TestStoredMusicAssistantTitleAfterAProviderChange(t *testing.T) {
	spotify, files := maInstance("spotify", "spotify--new", true, true), maInstance("filesystem_smb", "filesystem_smb--new", false, true)
	for _, tc := range []struct {
		name, uri string
		ma        *referenceMA
		want      string // played address
		outdated  bool
	}{
		{"unchanged", "spotify--new://album/1", &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{spotify}}, "spotify--new://album/1", false},
		{"streaming service set up again", "spotify--old://album/1", &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{files, spotify}}, "spotify--new://album/1", false},
		{"title gone from the new instance", "spotify--old://album/2", &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{spotify}}, "", true},
		{"service removed", "spotify--old://album/1", &referenceMA{providers: []maProviderInstance{files}}, "", true},
		{"other service with the same ID", "tidal--old://album/1", &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{spotify}}, "", true},
		{"files set up again", "filesystem_smb--old://album/1", &referenceMA{titles: []string{"filesystem_smb--new://album/1"}, providers: []maProviderInstance{files}}, "", true},
		{"replacement not available", "spotify--old://album/1", &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{maInstance("spotify", "spotify--new", true, false)}}, "", true},
		{"stored service temporarily unavailable", "spotify--old://album/1", &referenceMA{providers: []maProviderInstance{maInstance("spotify", "spotify--old", true, false), spotify}}, "", false},
		{"library rebuilt", "library://album/7", &referenceMA{titles: []string{"library://album/8"}, providers: []maProviderInstance{spotify}}, "", true},
		{"playback fails for another reason", "spotify--new://album/1", &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{spotify}, playError: http.StatusInternalServerError}, "", false},
	} {
		for _, legacy := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{false: "", true: " (before 2.11)"}[legacy], func(t *testing.T) {
				m := &referenceMA{titles: tc.ma.titles, providers: tc.ma.providers, playError: tc.ma.playError, legacy: legacy}
				api, _ := newReferenceAPI(t, m)
				err := api.musicAssistantPlay(context.Background(), tc.uri)
				if tc.want != "" {
					if err != nil || !slices.Equal(m.played, []string{tc.want}) {
						t.Fatalf("played %v, err %v", m.played, err)
					}
					return
				}
				if err == nil || len(m.played) != 0 {
					t.Fatalf("played %v", m.played)
				}
				if errors.Is(err, errMAReferenceOutdated) != tc.outdated {
					t.Fatalf("outdated=%v wanted %v: %v", !tc.outdated, tc.outdated, err)
				}
			})
		}
	}
}

func TestReplacedMusicAssistantAlbumStartsAtTheChosenTrack(t *testing.T) {
	m := &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{maInstance("spotify", "spotify--new", true, true)}}
	api, _ := newReferenceAPI(t, m)
	if err := api.musicAssistantPlayFrom(context.Background(), "spotify--old://album/1", "spotify--old://track/9"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.started, []string{"spotify--new://track/9"}) {
		t.Fatalf("started at %v", m.started)
	}
}

func TestReplacedMusicAssistantAlbumCanBeOpened(t *testing.T) {
	m := &referenceMA{providers: []maProviderInstance{maInstance("spotify", "spotify--new", true, true)}, legacy: true}
	api, _ := newReferenceAPI(t, m)
	children, err := api.musicAssistantChildren(context.Background(), "album", "1", "spotify--old://album/1", "spotify--old", "")
	if err != nil || len(children.Items) != 1 || children.Items[0].ProviderURI != "spotify--new://track/t1" {
		t.Fatalf("children %+v, err %v", children.Items, err)
	}
}

// Playback under another ID would not count towards a time limit that was
// set for the stored one, and a limit of the new one must hold as well.
func TestReplacedMusicAssistantTitleKeepsParentalLimits(t *testing.T) {
	for _, limited := range []string{"spotify--old://album/1", "spotify--new://album/1"} {
		m := &referenceMA{titles: []string{"spotify--new://album/1"}, providers: []maProviderInstance{maInstance("spotify", "spotify--new", true, true)}}
		api, db := newReferenceAPI(t, m)
		settings, _, _ := db.LoadBoxSettings()
		settings.ParentalControl.Enabled = true
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		used := int64(0)
		if strings.HasPrefix(limited, "spotify--new") {
			used = 60
		}
		api.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
			r.Tiles[tileQuotaKey("ma-context", limited)] = store.TileBudget{Kind: "ma-context", Ref: limited, Title: "Album", Minutes: 1, Day: parentalDayKey(time.Now()), Used: used}
		})
		if err := api.musicAssistantPlay(context.Background(), "spotify--old://album/1"); err == nil || len(m.played) != 0 {
			t.Errorf("limit for %s ignored: played %v", limited, m.played)
		}
	}
}

// Neither an unreachable server nor a missing permission says anything about
// the title, so nobody may be told to assign it again.
func TestMusicAssistantFailuresThatDoNotConcernTheTitle(t *testing.T) {
	for name, refused := range map[string]error{
		"connection": errors.New("connection refused"),
		"busy":       &maStatusError{status: http.StatusConflict},
		"rate limit": &maStatusError{status: http.StatusTooManyRequests},
	} {
		m := &referenceMA{}
		api, _ := newReferenceAPI(t, m)
		if _, err := api.currentMAReference(context.Background(), "spotify--old://album/1", refused); !errors.Is(err, refused) || len(m.calls) != 0 {
			t.Errorf("%s: err %v, calls %v", name, err, m.calls)
		}
	}
}

func TestOutdatedMusicAssistantTitleHasItsOwnErrorCode(t *testing.T) {
	m := &referenceMA{providers: []maProviderInstance{maInstance("spotify", "spotify--new", true, true)}, legacy: true}
	api, _ := newReferenceAPI(t, m)
	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/content/play", `{"provider":"music-assistant","type":"album","uri":"library://album/7"}`)
	if w.Code == http.StatusOK || !strings.Contains(w.Body.String(), `"code":"music_reference_outdated"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestReassigningAMusicAssistantTile(t *testing.T) {
	api, db := newReferenceAPI(t, &referenceMA{})
	insert := func(uri, name string) store.ExternalContentItem {
		t.Helper()
		item, err := db.InsertExternalContentItem(store.ExternalContentItem{RowID: "row", Provider: "music-assistant", MediaType: "album", ProviderID: uri, ProviderURI: uri, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	first, second := insert("library://album/1", "One"), insert("library://album/2", "Two")
	put := func(id, body string) int {
		return ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/external/music-assistant/content/"+id, body).Code
	}
	body := func(uri string) string {
		return `{"media_type":"album","provider_id":"9","provider_uri":"` + uri + `","source":"library","name":"One (new)"}`
	}
	if code := put(first.ID, body("library://album/9")); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	items, err := db.ListExternalContentItems("row", "music-assistant")
	if err != nil || len(items) != 2 {
		t.Fatalf("items %+v, err %v", items, err)
	}
	if got := items[0]; got.ID != first.ID || got.SortOrder != first.SortOrder || got.ProviderURI != "library://album/9" || got.Name != "One (new)" {
		t.Fatalf("reassigned tile %+v", got)
	}
	if items[1] != second {
		t.Fatalf("another tile changed: %+v", items[1])
	}
	if code := put(first.ID, body("library://album/2")); code != http.StatusConflict {
		t.Fatalf("duplicate: status %d", code)
	}
	if code := put("external-missing", body("library://album/3")); code != http.StatusNotFound {
		t.Fatalf("missing tile: status %d", code)
	}
	if code := put(first.ID, `{"media_type":"album","name":"x"}`); code != http.StatusBadRequest {
		t.Fatalf("incomplete title: status %d", code)
	}
	if again, _, _ := db.GetExternalContentItem(first.ID); again.ProviderURI != "library://album/9" {
		t.Fatalf("a refused request changed the tile: %+v", again)
	}
}
