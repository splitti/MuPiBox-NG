package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	ardsoundsprovider "mupibox/internal/providers/ardsounds"
	"mupibox/internal/store"
)

const ardTestShow = "urn:ard:show:f9729e4506b88ae3"
const ardTestEpisode = "urn:ard:episode:06ac57c24341a1b7"

func ardSoundsTestUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body := string(data)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "show(id:") {
			_, _ = w.Write([]byte("{\"data\":{\"show\":{\"title\":\"too many tabs\",\"description\":\"desc\",\"image\":{\"url1X1\":\"https://img.example/show?w={width}\"},\"items\":{\"pageInfo\":{\"hasNextPage\":false},\"nodes\":[{\"id\":\"11262323\",\"url\":\"https://www.ardsounds.de/episode/urn:ard:episode:06ac57c24341a1b7/\",\"title\":\"Folge 1\",\"description\":\"episode\",\"duration\":3484,\"startDate\":\"2026-09-22T22:01:00Z\",\"image\":{\"url1X1\":\"https://img.example/ep?w={width}\"},\"programSet\":{\"publicationService\":{\"organizationName\":\"NDR\"}},\"audioList\":[{\"href\":\"//cdn.example/episode.mp3\",\"distributionType\":\"onDemand\",\"audioBitrate\":128,\"audioCodec\":\"MP3\"}]}]}}}}"))
			return
		}
		_, _ = w.Write([]byte("{\"data\":{\"item\":{\"title\":\"Folge 1\",\"description\":\"episode\",\"duration\":3484,\"image\":{\"url1X1\":\"https://img.example/ep?w={width}\"},\"show\":{\"coreId\":\"urn:ard:show:f9729e4506b88ae3\",\"title\":\"too many tabs\"},\"programSet\":{\"publicationService\":{\"organizationName\":\"NDR\"}},\"audioList\":[{\"href\":\"https://cdn.example/episode.mp3\",\"distributionType\":\"onDemand\",\"audioBitrate\":128,\"audioCodec\":\"MP3\"}]}}}"))
	}))
}

func ardSoundsTestClient(upstream *httptest.Server) *ardsoundsprovider.Client {
	client := ardsoundsprovider.NewClientWithHTTP(upstream.Client())
	client.Endpoint = upstream.URL
	return client
}

func TestHomeARDSoundsRowIsLazyBrowseContainer(t *testing.T) {
	hits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "audio", Labels: map[string]string{"de": "Audio"},
		Rows: []store.Row{{ID: "tabs", Labels: map[string]string{"de": "too many tabs"}, Provider: "ard-sounds", SourceType: "show", SourceRef: ardTestShow}},
	}}}); err != nil {
		t.Fatal(err)
	}

	api := &API{Store: db, Player: testPlayer(t), ARDSounds: ardSoundsTestClient(upstream)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/home", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if hits != 0 {
		t.Fatalf("Home must not fetch ARD Sounds eagerly, hits=%d", hits)
	}

	var home Home
	if err := json.Unmarshal(w.Body.Bytes(), &home); err != nil {
		t.Fatal(err)
	}
	item := home.Categories[0].Rows[0].Items[0]
	if item.Provider != "ard-sounds" || item.ARDSoundsBrowse == nil || item.ARDSoundsBrowse.ShowRef != ardTestShow {
		t.Fatalf("unexpected home item: %#v", item)
	}
	if !item.Capabilities.CanBrowse || item.Capabilities.CanPlay {
		t.Fatalf("unexpected capabilities: %#v", item.Capabilities)
	}
}

func TestARDSoundsSearchRoute(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(data), "programSets(") {
			t.Fatalf("unexpected upstream request: %s", data)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"programSets":{"nodes":[{"coreId":"urn:ard:show:b4a27641ebfcb11b","title":"Die Maus zum Hören","synopsis":"Lach- und Sachgeschichten","numberOfElements":31,"image":{"url1X1":"https://img.example/maus?w={width}"},"publicationService":{"title":"Die Maus","organizationName":"WDR"}}]}}}`))
	}))
	defer upstream.Close()

	api := &API{ARDSounds: ardSoundsTestClient(upstream)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/ard-sounds/search?q=Maus", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", w.Code, w.Body.String())
	}
	var result struct {
		Items []ardsoundsprovider.SearchResult `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != "urn:ard:show:b4a27641ebfcb11b" {
		t.Fatalf("unexpected search response: %#v", result.Items)
	}

	w = ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/ard-sounds/search?q=ab", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("short search status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestARDSoundsNetworkFailurePreservesProgress(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	}))
	defer upstream.Close()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	original := store.Progress{
		Provider: "ard-sounds", MediaID: ardTestEpisode, ContextID: ardTestShow,
		PositionMS: 26152, DurationMS: 3484000, Title: "Folge 1", ContextTitle: "too many tabs",
	}
	if err = db.SaveProgress(original); err != nil {
		t.Fatal(err)
	}

	player := testPlayer(t)
	api := &API{Store: db, Player: player, ARDSounds: ardSoundsTestClient(upstream)}
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/ard-sounds/show?ref="+url.QueryEscape(ardTestShow), "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("show failure status=%d body=%s", w.Code, w.Body.String())
	}
	body := "{\"episode_id\":\"" + ardTestEpisode + "\",\"show_ref\":\"" + ardTestShow + "\"}"
	w = ttsRequest(t, api.Handler(), http.MethodPost, "/api/ard-sounds/play", body)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("play failure status=%d body=%s", w.Code, w.Body.String())
	}
	if player.Status().State == "playing" {
		t.Fatalf("failed ARD request unexpectedly started playback: %#v", player.Status())
	}
	saved, found, err := db.LoadProgress("ard-sounds", "", ardTestEpisode)
	if err != nil || !found {
		t.Fatalf("saved progress missing after failure: found=%v err=%v", found, err)
	}
	if saved.PositionMS != original.PositionMS || saved.DurationMS != original.DurationMS ||
		saved.ContextID != original.ContextID || saved.Title != original.Title ||
		saved.ContextTitle != original.ContextTitle {
		t.Fatalf("failed ARD request changed progress: %#v", saved)
	}
}

func TestARDSoundsShowAndPlaybackRoutes(t *testing.T) {
	upstream := ardSoundsTestUpstream(t)
	defer upstream.Close()
	player := testPlayer(t)
	api := &API{Player: player, ARDSounds: ardSoundsTestClient(upstream)}

	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/ard-sounds/show?ref="+url.QueryEscape(ardTestShow), "")
	if w.Code != http.StatusOK {
		t.Fatalf("show status=%d body=%s", w.Code, w.Body.String())
	}
	var show ardSoundsShowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &show); err != nil {
		t.Fatal(err)
	}
	if show.Title != "too many tabs" || len(show.Items) != 1 || show.Items[0].ProviderID != ardTestEpisode {
		t.Fatalf("unexpected show: %#v", show)
	}

	w = ttsRequest(t, api.Handler(), http.MethodPost, "/api/ard-sounds/play", "{\"episode_id\":\""+ardTestEpisode+"\",\"show_ref\":\""+ardTestShow+"\"}")
	if w.Code != http.StatusOK {
		t.Fatalf("play status=%d body=%s", w.Code, w.Body.String())
	}
	status := player.Status()
	if status.State != "playing" || status.Folder != "too many tabs" || len(status.Queue) != 1 {
		t.Fatalf("unexpected playback: %#v", status)
	}
	if status.Queue[0].Provider != "ard-sounds" || status.Queue[0].ID != ardTestEpisode || status.Queue[0].ResumePolicy != "position" {
		t.Fatalf("unexpected queue item: %#v", status.Queue[0])
	}
}

func TestARDSoundsRFIDTargetsUseNormalPlaybackPath(t *testing.T) {
	upstream := ardSoundsTestUpstream(t)
	defer upstream.Close()

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "audio", Labels: map[string]string{"de": "Audio"},
		Rows: []store.Row{{
			ID: "tabs", Labels: map[string]string{"de": "too many tabs"},
			Provider: "ard-sounds", SourceType: "show", SourceRef: ardTestShow,
		}},
	}}}); err != nil {
		t.Fatal(err)
	}

	player := testPlayer(t)
	api := &API{Store: db, Player: player, ARDSounds: ardSoundsTestClient(upstream)}

	target, err := api.resolveNavigationRowTarget("tabs")
	if err != nil {
		t.Fatal(err)
	}
	if target.Type != "ard-sounds-show" || target.ID != ardTestShow {
		t.Fatalf("unexpected show RFID target: %#v", target)
	}

	if err = api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "ard-sounds-episode", ID: ardTestEpisode}); err != nil {
		t.Fatal(err)
	}
	status := player.Status()
	if status.State != "playing" || status.FolderID != ardTestShow || status.Queue[0].ID != ardTestEpisode {
		t.Fatalf("unexpected exact-episode RFID playback: %#v", status)
	}

	if _, err = api.ardSoundsClient().FetchShow(context.Background(), ardTestShow); err != nil {
		t.Fatal(err)
	}
	label, ok := api.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "ard-sounds-episode", TargetID: ardTestEpisode})
	if !ok || !strings.Contains(label, "too many tabs") || !strings.Contains(label, "Folge 1") {
		t.Fatalf("unexpected ARD RFID label: %q ok=%v", label, ok)
	}
}

func TestARDSoundsManualOfflineDownloadPlaybackDeleteAndFallback(t *testing.T) {
	audio := []byte("ID3-ard-offline")
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/audio.mp3" {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(audio)
			return
		}
		data, _ := io.ReadAll(r.Body)
		body := string(data)
		w.Header().Set("Content-Type", "application/json")
		downloadURL := upstream.URL + "/audio.mp3"
		if strings.Contains(body, "show(id:") {
			_, _ = w.Write([]byte(`{"data":{"show":{"title":"Offline ARD","description":"desc","image":{"url1X1":"https://img.example/show?w={width}"},"items":{"pageInfo":{"hasNextPage":false},"nodes":[{"id":"1","url":"https://www.ardsounds.de/episode/urn:ard:episode:06ac57c24341a1b7/","title":"Ladbare Folge","description":"episode","duration":120,"startDate":"2026-09-30T10:00:00Z","image":{"url1X1":"https://img.example/ep?w={width}"},"programSet":{"publicationService":{"organizationName":"NDR"}},"audioList":[{"href":"` + downloadURL + `","distributionType":"onDemand","audioBitrate":128,"audioCodec":"MP3"}],"audios":[{"url":"` + downloadURL + `","mimeType":"audio/mpeg","downloadUrl":"` + downloadURL + `","allowDownload":true}] }]}}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"item":{"title":"Ladbare Folge","description":"episode","duration":120,"image":{"url1X1":"https://img.example/ep?w={width}"},"show":{"coreId":"urn:ard:show:f9729e4506b88ae3","title":"Offline ARD"},"programSet":{"publicationService":{"organizationName":"NDR"}},"audioList":[{"href":"` + downloadURL + `","distributionType":"onDemand","audioBitrate":128,"audioCodec":"MP3"}],"audios":[{"url":"` + downloadURL + `","mimeType":"audio/mpeg","downloadUrl":"` + downloadURL + `","allowDownload":true}]}}}`))
	}))

	player := testPlayer(t)
	api := &API{
		Player:              player,
		ARDSounds:           ardSoundsTestClient(upstream),
		PodcastDownloadHTTP: upstream.Client(),
		PodcastOfflineDir:   t.TempDir(),
	}
	defer api.Shutdown()
	handler := api.Handler()

	w := ttsRequest(t, handler, http.MethodGet, "/api/ard-sounds/show?ref="+url.QueryEscape(ardTestShow), "")
	if w.Code != http.StatusOK {
		t.Fatalf("show status=%d body=%s", w.Code, w.Body.String())
	}
	var show ardSoundsShowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &show); err != nil {
		t.Fatal(err)
	}
	if len(show.Items) != 1 || !show.Items[0].DownloadAllowed || !show.Items[0].OfflineChildManage || show.Items[0].OfflineState != "online" {
		t.Fatalf("downloadable ARD item not exposed correctly: %#v", show.Items)
	}

	body := `{"episode_id":"` + ardTestEpisode + `","show_ref":"` + ardTestShow + `"}`
	w = ttsRequest(t, handler, http.MethodPost, "/api/ard-sounds/offline/download", body)
	if w.Code != http.StatusAccepted {
		t.Fatalf("download status=%d body=%s", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		meta, ok := api.readPodcastOfflineMeta(ardTestEpisode)
		if ok {
			if meta.Provider != "ard-sounds" || meta.ContextID != ardTestShow || meta.SizeBytes != int64(len(audio)) || !meta.Pinned {
				t.Fatalf("unexpected ARD offline metadata: %#v", meta)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ARD offline download did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}

	w = ttsRequest(t, handler, http.MethodPost, "/api/ard-sounds/play", body)
	if w.Code != http.StatusOK {
		t.Fatalf("offline play status=%d body=%s", w.Code, w.Body.String())
	}
	status := player.Status()
	if status.State != "playing" || len(status.Queue) != 1 || !strings.Contains(status.Queue[0].Path, "/api/podcast/offline/file/") {
		t.Fatalf("ARD offline file was not selected for playback: %#v", status)
	}

	upstream.Close()
	w = ttsRequest(t, handler, http.MethodGet, "/api/ard-sounds/show?ref="+url.QueryEscape(ardTestShow), "")
	if w.Code != http.StatusOK {
		t.Fatalf("offline show fallback status=%d body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &show); err != nil {
		t.Fatal(err)
	}
	if len(show.Items) != 1 || show.Items[0].OfflineState != "offline" || !show.Items[0].OfflineChildManage {
		t.Fatalf("unexpected offline fallback: %#v", show.Items)
	}

	w = ttsRequest(t, handler, http.MethodPost, "/api/ard-sounds/offline/delete", body)
	if w.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", w.Code, w.Body.String())
	}
	if _, ok := api.readPodcastOfflineMeta(ardTestEpisode); ok {
		t.Fatal("ARD offline episode still exists after delete")
	}
}

func TestARDSoundsOfflineDownloadRequiresAllowDownloadAndDownloadURL(t *testing.T) {
	run := func(name string, allowDownload bool, downloadURL any) {
		t.Run(name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				allow := "false"
				if allowDownload {
					allow = "true"
				}
				rawURL := "null"
				if value, ok := downloadURL.(string); ok {
					rawURL = `"` + value + `"`
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"item":{"title":"Nicht ladbar","duration":60,"show":{"coreId":"urn:ard:show:f9729e4506b88ae3","title":"Show"},"programSet":{"publicationService":{"organizationName":"NDR"}},"audioList":[{"href":"https://cdn.example/stream.mp3","distributionType":"onDemand","audioBitrate":128,"audioCodec":"MP3"}],"audios":[{"url":"https://cdn.example/stream.mp3","mimeType":"audio/mpeg","downloadUrl":` + rawURL + `,"allowDownload":` + allow + `}]}}}`))
			}))
			defer upstream.Close()

			api := &API{ARDSounds: ardSoundsTestClient(upstream), PodcastOfflineDir: t.TempDir()}
			defer api.Shutdown()
			body := `{"episode_id":"` + ardTestEpisode + `","show_ref":"` + ardTestShow + `"}`
			w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/ard-sounds/offline/download", body)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if _, ok := api.readPodcastOfflineMeta(ardTestEpisode); ok {
				t.Fatal("denied ARD episode was cached")
			}
		})
	}
	run("allowDownload false", false, "https://cdn.example/download.mp3")
	run("downloadUrl missing", true, nil)
}

// Regression: the Admin resolves an existing ARD row's display title without
// loading an entire episode list or exposing the raw URN as a human label.
func TestARDSoundsAdminShowMetadataRouteIsLightweight(t *testing.T) {
	hits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		raw, _ := io.ReadAll(r.Body)
		query := string(raw)
		if !strings.Contains(query, "show(id:") || strings.Contains(query, "items(") || strings.Contains(query, "offset") {
			t.Errorf("metadata lookup loaded episodes or used wrong query: %s", query)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"show":{"title":"Die Sendung mit der Maus","image":{"url1X1":"https://img.example/maus?w={width}"}}}}`))
	}))
	defer upstream.Close()
	api := &API{ARDSounds: ardSoundsTestClient(upstream)}
	uri := "/api/admin/ard-sounds/show-metadata?ref=" + url.QueryEscape(ardTestShow)
	w := ttsRequest(t, api.Handler(), http.MethodGet, uri, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var result struct {
		Title string `json:"title"`
		Cover string `json:"cover"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Title != "Die Sendung mit der Maus" || result.Cover != "https://img.example/maus?w=640" {
		t.Fatalf("invalid metadata: %+v", result)
	}
	invalid := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/ard-sounds/show-metadata?ref=invalid", "")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid ref: HTTP %d", invalid.Code)
	}
	if hits != 1 {
		t.Fatalf("invalid input must not hit upstream; hits=%d", hits)
	}
}
