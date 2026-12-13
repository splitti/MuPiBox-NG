package ardsounds

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseShowReference(t *testing.T) {
	cases := []string{
		"urn:ard:show:f9729e4506b88ae3",
		"https://www.ardsounds.de/sendung/too-many-tabs/urn%3Aard%3Ashow%3Af9729e4506b88ae3/",
		"https://www.ardaudiothek.de/sendung/too-many-tabs/urn:ard:show:f9729e4506b88ae3/",
	}
	for _, input := range cases {
		got, err := ParseShowReference(input)
		if err != nil {
			t.Fatalf("ParseShowReference(%q): %v", input, err)
		}
		if got != "urn:ard:show:f9729e4506b88ae3" {
			t.Fatalf("ParseShowReference(%q)=%q", input, got)
		}
	}
	if _, err := ParseShowReference("https://example.com/urn:ard:show:f9729e4506b88ae3"); err == nil {
		t.Fatal("expected foreign host to be rejected")
	}
}

func TestSearchShows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "programSets(") ||
			!strings.Contains(string(body), "\"q\":\"Maus\"") ||
			!strings.Contains(string(body), "\"count\":5") {
			t.Fatalf("unexpected search request: %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"programSets":{"nodes":[{"coreId":"urn:ard:show:b4a27641ebfcb11b","title":"Die Maus zum Hören","synopsis":"Lach- und Sachgeschichten","numberOfElements":31,"image":{"url1X1":"https://img.example/maus?w={width}"},"publicationService":{"title":"Die Maus","organizationName":"WDR"}}]}}}`))
	}))
	defer server.Close()

	client := NewClientWithHTTP(server.Client())
	client.Endpoint = server.URL
	items, err := client.SearchShows(context.Background(), " Maus ", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items=%#v", items)
	}
	item := items[0]
	if item.ID != "urn:ard:show:b4a27641ebfcb11b" || item.Title != "Die Maus zum Hören" ||
		item.Publisher != "WDR" || item.EpisodeCount != 31 ||
		item.Cover != "https://img.example/maus?w=320" {
		t.Fatalf("unexpected search result: %#v", item)
	}
	if _, err = client.SearchShows(context.Background(), "ab", 5); err == nil {
		t.Fatal("expected short search query to fail")
	}
}

func TestFetchShowAndResolveEpisode(t *testing.T) {
	const episode = "urn:ard:episode:06ac57c24341a1b7"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer r.Body.Close()
		data, _ := io.ReadAll(r.Body)
		body := string(data)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(body, "show(id:") {
			if strings.Contains(body, "\"offset\":1") {
				_, _ = w.Write([]byte("{\"data\":{\"show\":{\"title\":\"too many tabs\",\"description\":\"desc\",\"image\":{\"url1X1\":\"https://img.example/show?w={width}\"},\"items\":{\"pageInfo\":{\"hasNextPage\":false},\"nodes\":[{\"id\":\"11262324\",\"url\":\"https://www.ardsounds.de/episode/urn:ard:episode:1111111111111111/\",\"title\":\"Folge 2\",\"description\":\"episode 2\",\"duration\":1200,\"startDate\":\"2026-09-15T22:01:00Z\",\"image\":{\"url1X1\":\"https://img.example/ep2?w={width}\"},\"programSet\":{\"publicationService\":{\"organizationName\":\"NDR\"}},\"audioList\":[{\"href\":\"//cdn.example/episode2.mp3\",\"distributionType\":\"onDemand\",\"audioBitrate\":128,\"audioCodec\":\"MP3\"}]}]}}}}"))
			} else {
				_, _ = w.Write([]byte("{\"data\":{\"show\":{\"title\":\"too many tabs\",\"description\":\"desc\",\"image\":{\"url1X1\":\"https://img.example/show?w={width}\"},\"items\":{\"pageInfo\":{\"hasNextPage\":true},\"nodes\":[{\"id\":\"11262323\",\"url\":\"https://www.ardsounds.de/episode/urn:ard:episode:06ac57c24341a1b7/\",\"title\":\"Folge 1\",\"description\":\"episode\",\"duration\":3484,\"startDate\":\"2026-09-22T22:01:00Z\",\"image\":{\"url1X1\":\"https://img.example/ep?w={width}\"},\"programSet\":{\"publicationService\":{\"organizationName\":\"NDR\"}},\"audioList\":[{\"href\":\"//cdn.example/episode.mp3\",\"distributionType\":\"onDemand\",\"audioBitrate\":128,\"audioCodec\":\"MP3\"}]}]}}}}"))
			}
			return
		}
		_, _ = w.Write([]byte("{\"data\":{\"item\":{\"title\":\"Folge 1\",\"description\":\"episode\",\"duration\":3484,\"image\":{\"url1X1\":\"https://img.example/ep?w={width}\"},\"show\":{\"coreId\":\"urn:ard:show:f9729e4506b88ae3\",\"title\":\"too many tabs\"},\"programSet\":{\"publicationService\":{\"organizationName\":\"NDR\"}},\"audioList\":[{\"href\":\"https://cdn.example/low.mp3\",\"distributionType\":\"download\",\"audioBitrate\":64,\"audioCodec\":\"MP3\"},{\"href\":\"//cdn.example/best.mp3\",\"distributionType\":\"onDemand\",\"audioBitrate\":128,\"audioCodec\":\"MP3\"}]}}}"))
	}))
	defer server.Close()

	client := NewClientWithHTTP(server.Client())
	client.Endpoint = server.URL
	show, err := client.FetchShow(context.Background(), "urn:ard:show:f9729e4506b88ae3")
	if err != nil {
		t.Fatal(err)
	}
	if show.Title != "too many tabs" || len(show.Episodes) != 2 || show.Episodes[0].ID != episode || !show.Complete {
		t.Fatalf("unexpected show: %#v", show)
	}
	if cached, ok := client.PeekShow(show.ID); !ok || cached.Title != show.Title {
		t.Fatalf("show not cached: %#v %v", cached, ok)
	}
	if cachedEpisode, cachedShow, ok := client.PeekEpisode(episode); !ok || cachedEpisode.Title != "Folge 1" || cachedShow.ID != show.ID {
		t.Fatalf("episode not cached: episode=%#v show=%#v ok=%v", cachedEpisode, cachedShow, ok)
	}

	playback, err := client.ResolveEpisode(context.Background(), episode)
	if err != nil {
		t.Fatal(err)
	}
	if playback.StreamURL != "https://cdn.example/best.mp3" || playback.ShowTitle != "too many tabs" ||
		playback.ShowRef != "urn:ard:show:f9729e4506b88ae3" {
		t.Fatalf("unexpected playback: %#v", playback)
	}
}

func TestResolveEpisodeRequiresExplicitDownloadPermission(t *testing.T) {
	const episode = "urn:ard:episode:06ac57c24341a1b7"
	run := func(name, audios string, wantAllowed bool, wantURL string) {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"item":{"title":"Folge 1","duration":60,"show":{"coreId":"urn:ard:show:f9729e4506b88ae3","title":"Show"},"programSet":{"publicationService":{"organizationName":"NDR"}},"audioList":[{"href":"https://cdn.example/stream.mp3","distributionType":"onDemand","audioBitrate":128,"audioCodec":"MP3"}],"audios":` + audios + `}}}`))
			}))
			defer server.Close()
			client := NewClientWithHTTP(server.Client())
			client.Endpoint = server.URL

			playback, err := client.ResolveEpisode(context.Background(), episode)
			if err != nil {
				t.Fatal(err)
			}
			if playback.DownloadAllowed != wantAllowed || playback.DownloadURL != wantURL {
				t.Fatalf("download permission mismatch: %#v", playback)
			}
		})
	}

	run("allowed", `[{"url":"https://cdn.example/stream.mp3","mimeType":"audio/mp3","downloadUrl":"https://cdn.example/download.mp3","allowDownload":true}]`, true, "https://cdn.example/download.mp3")
	run("denied even with URL", `[{"url":"https://cdn.example/stream.mp3","mimeType":"audio/mp3","downloadUrl":"https://cdn.example/download.mp3","allowDownload":false}]`, false, "")
	run("allowed flag without URL", `[{"url":"https://cdn.example/stream.mp3","mimeType":"audio/mp3","downloadUrl":null,"allowDownload":true}]`, false, "")
}

// Reproduces ARD's intermittent cold-start behaviour: a temporarily
// unavailable first page should not require a second tap in the QML UI.
func TestFetchShowRetriesTransientFirstFailure(t *testing.T) {
	for _, firstResponse := range []struct {
		name   string
		status int
		body   string
	}{
		{"HTTP503", 503, "busy"},
		{"empty first page", 200, `{"data":{"show":{"title":"Test","items":{"pageInfo":{"hasNextPage":false},"nodes":[]}}}}`},
		{"null show", 200, `{"data":{"show":null}}`},
	} {
		t.Run(firstResponse.name, func(t *testing.T) {
			requests := 0
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if requests == 1 {
					w.WriteHeader(firstResponse.status)
					_, _ = w.Write([]byte(firstResponse.body))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"show":{"title":"Recovered","image":{"url1X1":"https://cdn.example/img.png"},"items":{"pageInfo":{"hasNextPage":false},"nodes":[{"url":"https://www.ardsounds.de/episode/urn:ard:episode:06ac57c24341a1b7/","title":"Folge 1","audioList":[{"href":"https://cdn.example/episode.mp3"}]}]}}}}`))
			}))
			defer upstream.Close()
			client := NewClientWithHTTP(upstream.Client())
			client.Endpoint = upstream.URL
			show, err := client.FetchShow(context.Background(), "urn:ard:show:f9729e4506b88ae3")
			if err != nil || requests != 2 || len(show.Episodes) != 1 {
				t.Fatalf("first-load retry: requests=%d episodes=%d err=%v", requests, len(show.Episodes), err)
			}
		})
	}
}

func TestFetchShowDoesNotRetryPermanentClientError(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, "invalid request", http.StatusBadRequest)
	}))
	defer upstream.Close()
	client := NewClientWithHTTP(upstream.Client())
	client.Endpoint = upstream.URL
	if _, err := client.FetchShow(context.Background(), "urn:ard:show:f9729e4506b88ae3"); err == nil || calls != 1 {
		t.Fatalf("permanent 400 should not retry: calls=%d err=%v", calls, err)
	}
}
