package pluginapps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func storeEntry(id, extra string) string {
	return `{"id":"` + id + `","name":"Example","description":"","category":"tools","author":"A","version":"0.1.0",` +
		`"releaseTag":"v0.1.0-preview.1","asset":"example.mupiapp","sha256":"` + strings.Repeat("a", 64) + `"` + extra + `}`
}

func TestStoreFeedEntriesStandForThemselves(t *testing.T) {
	body := `{"schema":2,"future":true,"apps":[` + strings.Join([]string{
		storeEntry("community.wled", `,"permissions":["wled"],"minNg":"1.2.0","storeCategories":["tools"],"future":1`),
		storeEntry("community.audiobookshelf", `,"permissions":["audiobookshelf","playback-control"],"publishedAt":"yesterday"`),
		storeEntry("community.later", `,"permissions":["teleport"],"minNg":"1.3.0"`),
		storeEntry("community.unknown-permission", `,"permissions":["teleport"]`),
		storeEntry("community.bad-minimum", `,"permissions":[],"minNg":"soon"`),
		storeEntry("community.claims", `,"permissions":[],"incompatible":true`),
		storeEntry("community.wled", `,"permissions":["camera"]`),
		storeEntry(NotesID, `,"permissions":["audio","controller","storage"]`),
		`"text"`,
	}, ",") + `]}`
	catalog, err := parseStoreFeed([]byte(body), "1.2.0-test.8")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]CatalogEntry{}
	for _, e := range catalog.Apps {
		got[e.ID] = e
	}
	if len(got) != 4 {
		t.Fatalf("entries: %+v", catalog.Apps)
	}
	if e := got["community.wled"]; e.Incompatible || !SamePermissions(e.Permissions, []string{"wled"}) || len(e.StoreCategories) != 1 {
		t.Fatalf("%+v", e)
	}
	if got["community.audiobookshelf"].PublishedAt != "" {
		t.Fatal("invalid date kept")
	}
	if e := got["community.later"]; !e.Incompatible || len(e.Permissions) != 0 {
		t.Fatalf("%+v", e)
	}
	if got["community.claims"].Incompatible {
		t.Fatal("the feed decided about compatibility")
	}
	if _, err := NewCatalogService().Download(context.Background(), got["community.later"]); !errors.Is(err, ErrIncompatible) {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"schema":1,"apps":[]}`, `{"schema":2,"apps":[]}`, `{"schema":2,"apps":["x"]}`, `no`} {
		if _, err := parseStoreFeed([]byte(bad), ""); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestHostSupports(t *testing.T) {
	for _, c := range []struct {
		host, minimum string
		want          bool
	}{
		{"1.2.0-test.8", "1.2.0", true}, {"1.2.0", "1.2.0", true}, {"1.3.1", "1.2.0", true},
		{"1.1.3-test.2", "1.2.0", false}, {"1.2.0", "1.10.0", false}, {"1.2.0", "", true}, {"dev", "9.0.0", true}, {"", "9.0.0", true},
	} {
		if got := HostSupports(c.host, c.minimum); got != c.want {
			t.Errorf("HostSupports(%q, %q) = %v", c.host, c.minimum, got)
		}
	}
}

func TestStoreFeedReplacesTheOlderFeeds(t *testing.T) {
	old, _ := makeCatalogFixture(t)
	oldJSON, _ := json.Marshal(old)
	for _, c := range []struct {
		feed, want string
		requests   int
	}{
		{`{"schema":2,"apps":[` + storeEntry("community.wled", `,"permissions":["wled"]`) + `]}`, "community.wled", 1},
		{"", "community.tictactoe", 3}, // not published yet: feed, apps.json, metadata
	} {
		requests := 0
		client := NewCatalogService().Client
		client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
			requests++
			switch {
			case r.URL.String() == StoreFeedURL && c.feed != "":
				return fakeResponse(200, []byte(c.feed)), nil
			case r.URL.String() == CatalogURL:
				return fakeResponse(200, oldJSON), nil
			}
			return fakeResponse(404, nil), nil
		})
		got, err := (&CatalogService{Client: client, AllowStoreFeed: true}).Fetch(context.Background())
		if err != nil || len(got.Apps) != 1 || got.Apps[0].ID != c.want || requests != c.requests {
			t.Errorf("%s: %+v, %d requests, %v", c.want, got.Apps, requests, err)
		}
	}
}

func TestCatalogIsKeptForAMoment(t *testing.T) {
	requests, status := 0, 200
	service := NewCatalogService()
	service.Client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != StoreFeedURL || status != 200 {
			return fakeResponse(500, nil), nil
		}
		requests++
		return fakeResponse(200, []byte(`{"schema":2,"apps":[`+storeEntry("community.wled", `,"permissions":["wled"]`)+`]}`)), nil
	})
	load := func(maxAge time.Duration, want int) {
		t.Helper()
		catalog, err := service.Cached(context.Background(), maxAge)
		if err != nil || len(catalog.Apps) != 1 || requests != want {
			t.Fatalf("%+v, %d requests, want %d, %v", catalog, requests, want, err)
		}
		catalog.Apps[0].ID = "changed by the caller"
	}
	load(time.Hour, 1)
	load(time.Hour, 1)
	load(0, 2)
	service.Forget()
	load(time.Hour, 3)
	if catalog, _ := service.Cached(context.Background(), time.Hour); catalog.Apps[0].ID != "community.wled" {
		t.Fatal("a caller changed the kept catalog")
	}
	status = 500
	if _, err := service.Cached(context.Background(), 0); err == nil {
		t.Fatal("an old catalog passed as fresh")
	}
}
