package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func externalMediaTestAPI(t *testing.T) (*API, *store.Store) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	defaults := store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100},
		Theme:   "modern-dark",
	}
	if _, err := db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	return &API{Store: db}, db
}

func setExternalSettings(t *testing.T, db *store.Store, provider, serverURL, token string) {
	t.Helper()
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	switch provider {
	case "music-assistant":
		settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: serverURL, PlayerID: "player-1"}
	case "jellyfin":
		settings.Providers.Jellyfin = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: serverURL}
	default:
		t.Fatalf("unsupported provider %q", provider)
	}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveExternalProviderToken(provider, token); err != nil {
		t.Fatal(err)
	}
}

func TestMusicAssistantSearchAndPlayers(t *testing.T) {
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api" {
			t.Fatalf("unexpected MA path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer ma-token" {
			t.Fatalf("unexpected auth %q", got)
		}
		var req struct {
			Command string
			Args    map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Command {
		case "music/search":
			if req.Args["search_query"] != "Die drei ???" {
				t.Fatalf("unexpected search query %#v", req.Args)
			}
			_, _ = w.Write([]byte("{\"artists\":[{\"item_id\":\"artist-1\",\"provider\":\"spotify--1\",\"name\":\"Die drei ???\",\"uri\":\"spotify://artist/artist-1\",\"media_type\":\"artist\",\"metadata\":{\"images\":[{\"proxy_id\":\"img-1\",\"path\":\"x\",\"provider\":\"spotify--1\",\"remotely_accessible\":false}]}}],\"albums\":[{\"item_id\":\"album-1\",\"provider\":\"spotify--1\",\"name\":\"Folge 1\",\"uri\":\"spotify://album/album-1\",\"media_type\":\"album\",\"artists\":[{\"name\":\"Die drei ???\"}],\"metadata\":{\"images\":[]}}],\"tracks\":[],\"playlists\":[],\"radio\":[],\"audiobooks\":[],\"podcasts\":[]}"))
		case "players/all":
			_, _ = w.Write([]byte("[{\"player_id\":\"player-1\",\"name\":\"MuPiBox\",\"available\":true}]"))
		default:
			t.Fatalf("unexpected MA command %s", req.Command)
		}
	}))
	defer ma.Close()

	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")

	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/external/music-assistant/search?q=Die+drei+%3F%3F%3F", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", w.Code, w.Body.String())
	}
	var search struct{ Items []externalSearchItem }
	if err := json.Unmarshal(w.Body.Bytes(), &search); err != nil {
		t.Fatal(err)
	}
	if len(search.Items) != 2 || search.Items[0].MediaType != "artist" || search.Items[0].Cover != "/api/external/music-assistant/image/img-1" {
		t.Fatalf("unexpected search: %#v", search.Items)
	}
	if search.Items[1].Subtitle != "Die drei ???" {
		t.Fatalf("unexpected album subtitle %#v", search.Items[1])
	}

	wp := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/external/music-assistant/players", "")
	if wp.Code != http.StatusOK || !strings.Contains(wp.Body.String(), "\"id\":\"player-1\"") {
		t.Fatalf("players status=%d body=%s", wp.Code, wp.Body.String())
	}
}

func TestMusicAssistantLegacyEnvelopeResponseStillWorks(t *testing.T) {
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message_id":"legacy-1","partial":false,"result":[{"player_id":"player-legacy","name":"Legacy Player","available":true}]}`))
	}))
	defer ma.Close()
	var players []map[string]any
	if err := maCall(context.Background(), ma.URL, "", "players/all", nil, &players); err != nil {
		t.Fatal(err)
	}
	if len(players) != 1 || players[0]["player_id"] != "player-legacy" {
		t.Fatalf("unexpected legacy result %#v", players)
	}
}

func TestMusicAssistantChildrenAndPlay(t *testing.T) {
	var played bool
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Command string
			Args    map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Command {
		case "music/artists/artist_albums":
			_, _ = w.Write([]byte("{\"message_id\":\"1\",\"partial\":false,\"result\":[{\"item_id\":\"alb1\",\"provider\":\"library\",\"name\":\"Album\",\"uri\":\"library://album/alb1\",\"media_type\":\"album\",\"artists\":[{\"name\":\"Artist\"}],\"metadata\":{\"images\":[]}}]}"))
		case "player_queues/play_media":
			if req.Args["queue_id"] != "player-1" || req.Args["media"] != "library://album/alb1" {
				t.Fatalf("unexpected play args %#v", req.Args)
			}
			played = true
			_, _ = w.Write([]byte("{\"message_id\":\"2\",\"partial\":false,\"result\":null}"))
		default:
			t.Fatalf("unexpected command %s", req.Command)
		}
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")

	children := ttsRequest(t, api.Handler(), http.MethodGet, "/api/external/music-assistant/content/artist/a1/children?uri=library%3A%2F%2Fartist%2Fa1", "")
	if children.Code != http.StatusOK || !strings.Contains(children.Body.String(), "\"external_provider\":\"music-assistant\"") {
		t.Fatalf("children status=%d body=%s", children.Code, children.Body.String())
	}
	play := ttsRequest(t, api.Handler(), http.MethodPost, "/api/external/music-assistant/play",
		"{\"media_type\":\"album\",\"provider_id\":\"alb1\",\"provider_uri\":\"library://album/alb1\",\"name\":\"Album\"}")
	if play.Code != http.StatusOK || !played {
		t.Fatalf("play status=%d played=%v body=%s", play.Code, played, play.Body.String())
	}
}

func TestJellyfinSearchAndChildren(t *testing.T) {
	jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "jf-token" {
			t.Fatalf("missing Jellyfin token for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Users/Me":
			_, _ = w.Write([]byte("{\"Id\":\"user-1\",\"Name\":\"Sample\"}"))
		case "/Users/user-1/Views":
			_, _ = w.Write([]byte("{\"Items\":[{\"Id\":\"music-lib\",\"Name\":\"Musik\",\"CollectionType\":\"music\"},{\"Id\":\"movie-lib\",\"Name\":\"Filme\",\"CollectionType\":\"movies\"}],\"TotalRecordCount\":2}"))
		case "/Items":
			if r.URL.Query().Get("SearchTerm") != "" {
				_, _ = w.Write([]byte("{\"Items\":[{\"Id\":\"artist1\",\"Name\":\"Ninjago\",\"Type\":\"MusicArtist\",\"PrimaryImageTag\":\"tag1\"},{\"Id\":\"album1\",\"Name\":\"Ninjago Album\",\"Type\":\"MusicAlbum\",\"AlbumArtist\":\"Ninjago\",\"ProductionYear\":2025,\"PrimaryImageTag\":\"tag2\"},{\"Id\":\"track1\",\"Name\":\"Song 1\",\"Type\":\"Audio\",\"MediaType\":\"Audio\",\"Album\":\"Ninjago Album\",\"Artists\":[\"Ninjago\"],\"RunTimeTicks\":1230000000}],\"TotalRecordCount\":3}"))
				return
			}
			if r.URL.Query().Get("AlbumArtistIds") == "artist1" {
				_, _ = w.Write([]byte("{\"Items\":[{\"Id\":\"album1\",\"Name\":\"Ninjago Album\",\"Type\":\"MusicAlbum\",\"AlbumArtist\":\"Ninjago\",\"PrimaryImageTag\":\"tag2\"}],\"TotalRecordCount\":1}"))
				return
			}
			t.Fatalf("unexpected /Items query %s", r.URL.RawQuery)
		default:
			t.Fatalf("unexpected Jellyfin path %s", r.URL.Path)
		}
	}))
	defer jelly.Close()

	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "jellyfin", jelly.URL, "jf-token")
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/external/jellyfin/search?q=Ninjago", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", w.Code, w.Body.String())
	}
	var search struct{ Items []externalSearchItem }
	if err := json.Unmarshal(w.Body.Bytes(), &search); err != nil {
		t.Fatal(err)
	}
	if len(search.Items) != 3 || search.Items[1].MediaType != "album" || !strings.Contains(search.Items[1].Cover, "/api/external/jellyfin/image/album1") {
		t.Fatalf("unexpected Jellyfin search %#v", search.Items)
	}
	children := ttsRequest(t, api.Handler(), http.MethodGet, "/api/external/jellyfin/content/artist/artist1/children", "")
	if children.Code != http.StatusOK || !strings.Contains(children.Body.String(), "\"external_provider\":\"jellyfin\"") {
		t.Fatalf("children status=%d body=%s", children.Code, children.Body.String())
	}
	libraries := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/external/jellyfin/libraries", "")
	if libraries.Code != http.StatusOK || !strings.Contains(libraries.Body.String(), "\"id\":\"music-lib\"") || strings.Contains(libraries.Body.String(), "movie-lib") {
		t.Fatalf("libraries status=%d body=%s", libraries.Code, libraries.Body.String())
	}
}

func TestJellyfinAPIKeyFallsBackToUsersAndConnects(t *testing.T) {
	jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "jf-api-key" {
			t.Fatalf("missing Jellyfin token for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Users/Me":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"title":"Bad Request","status":400}`))
		case "/Users":
			_, _ = w.Write([]byte(`[{"Id":"user-1","Name":"Sample"}]`))
		case "/Users/user-1/Views":
			_, _ = w.Write([]byte(`{"Items":[{"Id":"music-lib","Name":"Musik","CollectionType":"music"}],"TotalRecordCount":1}`))
		default:
			t.Fatalf("unexpected Jellyfin path %s", r.URL.Path)
		}
	}))
	defer jelly.Close()

	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "jellyfin", jelly.URL, "jf-api-key")

	status := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/external/jellyfin/test", `{}`)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"connected":true`) || !strings.Contains(status.Body.String(), `"user":"Sample"`) {
		t.Fatalf("status=%d body=%s", status.Code, status.Body.String())
	}

	users := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/external/jellyfin/users", "")
	if users.Code != http.StatusOK || !strings.Contains(users.Body.String(), `"auth_mode":"api-key"`) || !strings.Contains(users.Body.String(), `"id":"user-1"`) {
		t.Fatalf("users status=%d body=%s", users.Code, users.Body.String())
	}

	libraries := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/external/jellyfin/libraries", "")
	if libraries.Code != http.StatusOK || !strings.Contains(libraries.Body.String(), `"id":"music-lib"`) {
		t.Fatalf("libraries status=%d body=%s", libraries.Code, libraries.Body.String())
	}
}

func TestJellyfinAPIKeyUsesConfiguredUser(t *testing.T) {
	jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/Users/Me":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"title":"Bad Request","status":400}`))
		case "/Users":
			_, _ = w.Write([]byte(`[{"Id":"user-1","Name":"Sample"},{"Id":"user-2","Name":"Demo"}]`))
		default:
			t.Fatalf("unexpected Jellyfin path %s", r.URL.Path)
		}
	}))
	defer jelly.Close()

	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "jellyfin", jelly.URL, "jf-api-key")
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	settings.Providers.Jellyfin.UserID = "user-2"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	status := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/external/jellyfin/test", `{}`)
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"connected":true`) || !strings.Contains(status.Body.String(), `"user":"Demo"`) {
		t.Fatalf("status=%d body=%s", status.Code, status.Body.String())
	}
}

func TestExternalContentAppearsOnlyInItsConfiguredRow(t *testing.T) {
	api, db := externalMediaTestAPI(t)
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: "http://music-assistant.invalid:8095"}
	settings.Providers.Jellyfin = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: "http://jellyfin.invalid:8096"}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	nav := store.Navigation{Categories: []store.Category{{ID: "music", Labels: map[string]string{"de": "Musik"}, Rows: []store.Row{
		{ID: "ma-row", Labels: map[string]string{"de": "MA"}, Provider: "music-assistant"},
		{ID: "jf-row", Labels: map[string]string{"de": "JF"}, Provider: "jellyfin"},
	}}}}
	if err := db.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertExternalContentItem(store.ExternalContentItem{RowID: "ma-row", Provider: "music-assistant", MediaType: "album", ProviderID: "ma1", ProviderURI: "library://album/ma1", Name: "MA Album"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertExternalContentItem(store.ExternalContentItem{RowID: "jf-row", Provider: "jellyfin", MediaType: "album", ProviderID: "jf1", ProviderURI: "jellyfin://album/jf1", Name: "JF Album"}); err != nil {
		t.Fatal(err)
	}
	home := api.Home()
	if len(home.Categories) != 1 || len(home.Categories[0].Rows) != 2 {
		t.Fatalf("unexpected home %#v", home)
	}
	rows := map[string]HomeRow{}
	for _, row := range home.Categories[0].Rows {
		rows[row.ID] = row
	}
	if len(rows["ma-row"].Items) != 1 || rows["ma-row"].Items[0].Title != "MA Album" {
		t.Fatalf("unexpected MA row %#v", rows["ma-row"].Items)
	}
	if len(rows["jf-row"].Items) != 1 || rows["jf-row"].Items[0].Title != "JF Album" {
		t.Fatalf("unexpected JF row %#v", rows["jf-row"].Items)
	}
}

func TestMusicAssistantLocalSendspinTargetResolvesRealPlayer(t *testing.T) {
	var playedQueue string
	var startVolume int
	autoplayEnabled := true
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Command {
		case "players/all":
			_, _ = w.Write([]byte(`[{"player_id":"sendspin-1","name":"MuPiBox Runtime Name","available":true,"device_info":{"manufacturer":"MuPiBox","model":"MuPiBox NG","mac_address":"02:99:00:00:00:06"}},{"player_id":"tv-1","name":"TV","available":true}]`))
		case "players/cmd/volume_set":
			if playedQueue != "" || req.Args["player_id"] != "sendspin-1" {
				t.Errorf("must set the local volume before play: %#v", req.Args)
			}
			startVolume = int(req.Args["volume_level"].(float64))
			_, _ = w.Write([]byte(`null`))
		case "player_queues/dont_stop_the_music":
			if playedQueue != "" || req.Args["queue_id"] != "sendspin-1" || req.Args["dont_stop_the_music_enabled"] != false {
				t.Errorf("must disable autoplay for the local queue before play: %#v", req.Args)
			}
			autoplayEnabled = false
			_, _ = w.Write([]byte(`null`))
		case "player_queues/play_media":
			if autoplayEnabled {
				t.Error("played media with autoplay enabled")
			}
			playedQueue, _ = req.Args["queue_id"].(string)
			_, _ = w.Write([]byte(`null`))
		default:
			t.Fatalf("unexpected Music Assistant command %q", req.Command)
		}
	}))
	defer ma.Close()

	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings: ok=%v err=%v", ok, err)
	}
	settings.Providers.MusicAssistant.PlayerID = musicAssistantLocalPlayerID
	settings.Services.Sendspin = store.SendspinServiceSettings{Enabled: true, PlayerName: "Different configured name", PreferredCodec: "pcm", BufferMS: 150}
	settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := api.musicAssistantPlay(context.Background(), "library://album/one"); err != nil {
		t.Fatal(err)
	}
	if playedQueue != "sendspin-1" || startVolume != 30 {
		t.Fatalf("resolved queue=%q, start volume=%d, want box volume 30", playedQueue, startVolume)
	}
}

func TestMusicAssistantNowPlayingResponse(t *testing.T) {
	for _, tc := range []struct {
		name, player, endpoint               string
		keepBrowse, fail, want, autoplayFail bool
	}{
		{"local-default", musicAssistantLocalPlayerID, "/api/content/play", false, false, true, false},
		{"local-opt-out", musicAssistantLocalPlayerID, "/api/content/play", true, false, false, false},
		{"explicit-local-id", "sendspin-1", "/api/content/play", false, false, true, false},
		{"remote", "tv-1", "/api/content/play", false, false, false, false},
		{"failed", musicAssistantLocalPlayerID, "/api/content/play", false, true, false, false},
		{"autoplay-failed", musicAssistantLocalPlayerID, "/api/content/play", false, false, false, true},
		{"legacy-local", musicAssistantLocalPlayerID, "/api/external/music-assistant/play", false, false, true, false},
		{"legacy-opt-out", musicAssistantLocalPlayerID, "/api/external/music-assistant/play", true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Command string         `json:"command"`
					Args    map[string]any `json:"args"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					http.Error(w, "bad request", 400)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch req.Command {
				case "players/all":
					_, _ = w.Write([]byte(`[{"player_id":"sendspin-1","name":"MuPiBox","available":true,"volume_level":30,"device_info":{"manufacturer":"MuPiBox","model":"MuPiBox NG","mac_address":"02:99:00:00:00:06"}},{"player_id":"tv-1","name":"TV","available":true}]`))
				case "players/cmd/volume_set", "player_queues/shuffle", "player_queues/repeat":
					_, _ = w.Write([]byte(`null`))
				case "player_queues/dont_stop_the_music":
					if tc.player == "tv-1" || req.Args["queue_id"] != "sendspin-1" || req.Args["dont_stop_the_music_enabled"] != false {
						t.Errorf("unexpected autoplay change: %#v", req.Args)
					}
					if tc.autoplayFail {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					_, _ = w.Write([]byte(`null`))
				case "player_queues/play_media":
					if tc.autoplayFail {
						t.Error("must not start playback after disabling autoplay failed")
					}
					if tc.fail {
						http.Error(w, "unavailable", 503)
						return
					}
					_, _ = w.Write([]byte(`null`))
				default:
					t.Errorf("unexpected command %q", req.Command)
					http.Error(w, "unexpected", 400)
				}
			}))
			defer ma.Close()
			api, db := externalMediaTestAPI(t)
			setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")
			settings, _, err := db.LoadBoxSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.Providers.MusicAssistant.PlayerID = tc.player
			settings.Providers.MusicAssistant.AlbumTapMode = "direct"
			settings.Providers.MusicAssistant.KeepBrowseAfterPlay = tc.keepBrowse
			settings.Services.Sendspin.Enabled = true
			settings.WiFi.PrimaryMAC = "02:99:00:00:00:06"
			if err := db.SaveBoxSettings(settings); err != nil {
				t.Fatal(err)
			}
			body := `{"provider":"music-assistant","type":"album","uri":"library://album/1"}`
			if strings.Contains(tc.endpoint, "/external/") {
				body = `{"media_type":"album","provider_uri":"library://album/1"}`
			}
			play := ttsRequest(t, api.Handler(), http.MethodPost, tc.endpoint, body)
			if tc.fail || tc.autoplayFail {
				if play.Code == http.StatusOK || strings.Contains(play.Body.String(), "open_now_playing") {
					t.Fatalf("unexpected successful response: %d %s", play.Code, play.Body.String())
				}
				return
			}
			if play.Code != http.StatusOK {
				t.Fatalf("play: %d %s", play.Code, play.Body.String())
			}
			var response map[string]any
			if err := json.Unmarshal(play.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response["open_now_playing"] != tc.want {
				t.Fatalf("response=%v, want open=%v", response, tc.want)
			}
		})
	}
}

func TestJellyfinPlaybackUsesLocalProxyAndStartsPlayer(t *testing.T) {
	var sawRange string
	jelly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "jf-token" {
			t.Fatalf("missing Jellyfin token for %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/Users/Me":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Id":"user-1","Name":"Sample"}`))
		case "/Audio/track1/stream":
			if r.URL.Query().Get("static") != "true" {
				t.Fatalf("static stream not requested: %s", r.URL.RawQuery)
			}
			sawRange = r.Header.Get("Range")
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Range", "bytes 0-3/8")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("ABCD"))
		default:
			t.Fatalf("unexpected Jellyfin path %s", r.URL.Path)
		}
	}))
	defer jelly.Close()

	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "jellyfin", jelly.URL, "jf-token")
	api.Player = testPlayer(t)
	handler := api.Handler()

	play := ttsRequest(t, handler, http.MethodPost, "/api/external/jellyfin/play",
		`{"media_type":"track","provider_id":"track1","provider_uri":"jellyfin://track/track1","name":"Song 1","cover":"/api/external/jellyfin/image/track1"}`)
	if play.Code != http.StatusOK {
		t.Fatalf("play status=%d body=%s", play.Code, play.Body.String())
	}
	status := api.Player.Status()
	if status.State != "playing" || len(status.Queue) != 1 || status.Queue[0].Provider != "jellyfin" {
		t.Fatalf("unexpected Jellyfin player status %#v", status)
	}
	wantStream := api.jellyfinStreamURL("track1")
	if status.Queue[0].Path != wantStream {
		t.Fatalf("stream path=%q want %q", status.Queue[0].Path, wantStream)
	}

	req := httptest.NewRequest(http.MethodGet, strings.TrimPrefix(wantStream, "http://127.0.0.1:8090"), nil)
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set("Range", "bytes=0-3")
	proxy := httptest.NewRecorder()
	handler.ServeHTTP(proxy, req)
	if proxy.Code != http.StatusPartialContent || proxy.Body.String() != "ABCD" {
		t.Fatalf("proxy status=%d body=%q", proxy.Code, proxy.Body.String())
	}
	if sawRange != "bytes=0-3" {
		t.Fatalf("Jellyfin proxy did not forward Range header, got %q", sawRange)
	}
	if proxy.Header().Get("Content-Type") != "audio/mpeg" || proxy.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("proxy headers missing: %#v", proxy.Header())
	}
}

func TestMusicAssistantAlbumTrackStartsAlbumAtSelectedTrack(t *testing.T) {
	played := make(chan map[string]any, 4)
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Command {
		case "music/albums/album_tracks":
			if req.Args["item_id"] != "album-28" {
				t.Errorf("unexpected album lookup: %#v", req.Args)
			}
			_, _ = w.Write([]byte(`[
				{"item_id":"t1","provider":"library","name":"Teil 01","uri":"library://track/t1","media_type":"track"},
				{"item_id":"t2","provider":"library","name":"Teil 02","uri":"library://track/t2","media_type":"track"},
				{"item_id":"t3","provider":"library","name":"Teil 03","uri":"library://track/t3","media_type":"track"},
				{"item_id":"t4","provider":"library","name":"Teil 04","uri":"library://track/t4","media_type":"track"}
			]`))
		case "player_queues/play_media":
			played <- req.Args
			_, _ = w.Write([]byte(`null`))
		default:
			t.Errorf("unexpected Music Assistant command %q", req.Command)
			http.Error(w, "unexpected command", http.StatusBadRequest)
		}
	}))
	defer ma.Close()

	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")
	handler := api.Handler()
	browse := ttsRequest(t, handler, http.MethodGet,
		"/api/content/browse?provider=music-assistant&type=album&id=album-28&uri=library%3A%2F%2Falbum%2Falbum-28&source=library", "")
	if browse.Code != http.StatusOK {
		t.Fatalf("album browse status=%d body=%s", browse.Code, browse.Body.String())
	}
	var response ProviderContentResponse
	if err := json.Unmarshal(browse.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Items) != 4 {
		t.Fatalf("album track count=%d want 4", len(response.Items))
	}
	for _, tc := range []struct {
		index int
		uri   string
	}{{0, "library://track/t1"}, {3, "library://track/t4"}} {
		target := response.Items[tc.index].PlaybackTarget
		if target == nil || target.URI != tc.uri || target.ContextURI != "library://album/album-28" {
			t.Fatalf("track %d lost album context: %#v", tc.index+1, target)
		}
		body, err := json.Marshal(target)
		if err != nil {
			t.Fatal(err)
		}
		play := ttsRequest(t, handler, http.MethodPost, "/api/content/play", string(body))
		if play.Code != http.StatusOK {
			t.Fatalf("track %d play status=%d body=%s", tc.index+1, play.Code, play.Body.String())
		}
		select {
		case args := <-played:
			if args["queue_id"] != "player-1" || args["media"] != "library://album/album-28" || args["start_item"] != tc.uri {
				t.Fatalf("track %d sent incorrect album start: %#v", tc.index+1, args)
			}
		default:
			t.Fatalf("track %d did not send play_media", tc.index+1)
		}
	}

	// Directly selected tracks, outside an opened album, remain single-track plays.
	direct, err := json.Marshal(PlaybackTarget{Provider: "music-assistant", Type: "track", URI: "library://track/t2"})
	if err != nil {
		t.Fatal(err)
	}
	play := ttsRequest(t, handler, http.MethodPost, "/api/content/play", string(direct))
	if play.Code != http.StatusOK {
		t.Fatalf("single track play status=%d body=%s", play.Code, play.Body.String())
	}
	select {
	case args := <-played:
		if args["media"] != "library://track/t2" {
			t.Fatalf("direct track should stay single-track: %#v", args)
		}
		if _, hasStart := args["start_item"]; hasStart {
			t.Fatalf("direct track unexpectedly gained album start: %#v", args)
		}
	default:
		t.Fatal("direct track did not send play_media")
	}
}

func TestMusicAssistantAlbumTileOpensTrackList(t *testing.T) {
	parent := ContentBrowseTarget{Provider: "music-assistant", Type: "artist", ID: "artist-1", URI: "library://artist/artist-1"}
	album := spotifyChild{
		ProviderType: "album", ProviderID: "album-1", ProviderURI: "library://album/album-1",
		Name: "Conni und der Nikolaus", ExternalProvider: "music-assistant", ExternalSource: "library",
		Capabilities: MediaCapabilities{CanBrowse: true, CanPlay: true},
	}
	item := contentFromSpotifyChild(parent, album)
	if item.BrowseTarget == nil || item.BrowseTarget.Type != "album" || item.PlaybackTarget != nil {
		t.Fatalf("album tile should browse, not autoplay: %#v", item)
	}

	// Playlist children must not accidentally inherit the album-only behavior.
	playlist := ContentBrowseTarget{Provider: "music-assistant", Type: "playlist", ID: "list-1", URI: "library://playlist/list-1"}
	track := spotifyChild{
		ProviderType: "track", ProviderID: "t1", ProviderURI: "library://track/t1",
		ExternalProvider: "music-assistant", Capabilities: MediaCapabilities{CanPlay: true},
	}
	playlistChild := contentFromSpotifyChild(playlist, track)
	if playlistChild.PlaybackTarget == nil || playlistChild.PlaybackTarget.ContextURI != "" {
		t.Fatalf("playlist track must not inherit album context: %#v", playlistChild)
	}
}
