package pluginapps

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type fakeRoundTripper func(*http.Request) (*http.Response, error)

func (f fakeRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func makeCatalogFixture(t *testing.T) (Catalog, []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		"manifest.json": `{"apiVersion":"1","id":"community.tictactoe","name":"Tic Tac Toe","version":"0.1.0","runtime":"web","entry":"index.html","permissions":["storage","controller"]}`,
		"index.html":    "<!doctype html><html><head></head><body>Test</body></html>",
	} {
		f, e := zw.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(content)); e != nil {
			t.Fatal(e)
		}
	}
	if e := zw.Close(); e != nil {
		t.Fatal(e)
	}
	data := buf.Bytes()
	hash := sha256.Sum256(data)
	entry := CatalogEntry{ID: "community.tictactoe", Name: "Tic Tac Toe", Description: "Offline game", Category: "games", Author: "MuPiBox Community", Version: "0.1.0", ReleaseTag: "v0.1.0-preview.3", Asset: "tic-tac-toe.mupiapp", SHA256: hex.EncodeToString(hash[:]), Permissions: []string{"storage", "controller"}}
	return Catalog{Schema: 1, Apps: []CatalogEntry{entry}}, data
}
func fakeResponse(status int, body []byte) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header), ContentLength: int64(len(body))}
}
func TestCuratedCatalogFetchAndVerifiedInstall(t *testing.T) {
	catalog, zipbytes := makeCatalogFixture(t)
	js, _ := json.Marshal(catalog)
	count := 0
	client := NewCatalogService().Client
	client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
		count++
		switch {
		case r.URL.String() == CatalogURL:
			return fakeResponse(200, js), nil
		case r.URL.String() == CatalogDatesURL:
			return fakeResponse(200, []byte(`{"schema":1,"apps":{"community.tictactoe":{"publishedAt":"2026-11-03T17:04:10Z","updatedAt":"2026-11-16T14:02:17Z"}}}`)), nil
		case strings.HasPrefix(r.URL.String(), officialReleaseRoot):
			response := fakeResponse(http.StatusFound, nil)
			response.Header.Set("Location", "https://release-assets.githubusercontent.com/downloads/example?token=opaque")
			return response, nil
		case r.URL.Host == "release-assets.githubusercontent.com":
			return fakeResponse(200, zipbytes), nil
		default:
			return nil, errors.New("unexpected outbound host " + r.URL.String())
		}
	})
	service := &CatalogService{Client: client}
	got, e := service.Fetch(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(got.Apps) != 1 || got.Apps[0].ID != catalog.Apps[0].ID {
		t.Fatal(got)
	}
	if got.Apps[0].PublishedAt != "2026-11-03T17:04:10Z" || got.Apps[0].UpdatedAt != "2026-11-16T14:02:17Z" {
		t.Fatalf("missing catalog dates: %+v", got.Apps[0])
	}
	packageBytes, e := service.Download(context.Background(), got.Apps[0])
	if e != nil {
		t.Fatal(e)
	}
	manager := &Manager{Root: t.TempDir()}
	installed, e := manager.Install(packageBytes, got.Apps[0].Permissions)
	if e != nil || installed.ID != got.Apps[0].ID {
		t.Fatalf("install failed: %v, %+v", e, installed)
	}
	if count != 4 {
		t.Fatalf("unexpected remote calls %d", count)
	}
}
func TestCatalogRejectsEvilRedirectAndCorruptDownload(t *testing.T) {
	catalog, archive := makeCatalogFixture(t)
	for _, test := range []struct {
		name, target string
		tamper       bool
	}{
		{"blocked-host", "https://evil.example/rogue.mupiapp", false},
		{"blocked-loopback", "http://127.0.0.1/latest", false},
		{"wrong-hash", "https://release-assets.githubusercontent.com/downloads/x", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := NewCatalogService().Client
			calls := 0
			client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host == "github.com" {
					response := fakeResponse(http.StatusFound, nil)
					response.Header.Set("Location", test.target)
					return response, nil
				}
				if r.URL.Host == "release-assets.githubusercontent.com" {
					body := append([]byte(nil), archive...)
					if test.tamper {
						body[len(body)-1] ^= 1
					}
					return fakeResponse(200, body), nil
				}
				t.Fatalf("requested unapproved origin: %s", r.URL.String())
				return nil, errors.New("forbidden")
			})
			_, err := (&CatalogService{Client: client}).Download(context.Background(), catalog.Apps[0])
			if err == nil {
				t.Fatal("download unexpectedly accepted")
			}
			if !test.tamper && calls != 1 {
				t.Fatalf("followed unapproved redirect: %d", calls)
			}
		})
	}
}
func TestCatalogRejectsManifestMismatchAndUntrustedFields(t *testing.T) {
	catalog, zipbytes := makeCatalogFixture(t)
	for _, kind := range []string{"id", "name", "version", "permissions"} {
		t.Run(kind, func(t *testing.T) {
			e := catalog.Apps[0]
			switch kind {
			case "id":
				e.ID = "community.other"
			case "name":
				e.Name = "Different"
			case "version":
				e.Version = "0.2.0"
			case "permissions":
				e.Permissions = []string{"storage"}
			}
			client := NewCatalogService().Client
			client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) { return fakeResponse(200, zipbytes), nil })
			_, err := (&CatalogService{Client: client}).Download(context.Background(), e)
			if err == nil {
				t.Fatal("mismatch accepted")
			}
		})
	}
	for _, kind := range []string{"id", "tag", "sha", "asset", "permission", "duplicate", "category"} {
		t.Run(kind, func(t *testing.T) {
			c := catalog
			c.Apps = append([]CatalogEntry{}, c.Apps...)
			e := c.Apps[0]
			switch kind {
			case "id":
				e.ID = "../path"
			case "tag":
				e.ReleaseTag = "../evil"
			case "sha":
				e.SHA256 = "deadbeef"
			case "asset":
				e.Asset = "https://evil.example/exe.mupiapp"
			case "permission":
				e.Permissions = []string{"native"}
			case "duplicate":
				c.Apps = append(c.Apps, e)
			case "category":
				e.Category = "admin"
			}
			c.Apps[0] = e
			if err := ValidateCatalog(c); err == nil {
				t.Fatal("malformed catalog accepted")
			}
		})
	}
}
func TestCatalogAllowsAllOfficialCategories(t *testing.T) {
	catalog, _ := makeCatalogFixture(t)
	for _, category := range []string{"games", "learning", "creative", "tools", "other"} {
		t.Run(category, func(t *testing.T) {
			item := catalog
			item.Apps = append([]CatalogEntry(nil), catalog.Apps...)
			item.Apps[0].Category = category
			if err := ValidateCatalog(item); err != nil {
				t.Fatalf("official category %q was rejected: %v", category, err)
			}
			// Check both the validator and the actual JSON fetch path:
			// a newly published app must not break the entire catalog.
			raw, err := json.Marshal(item)
			if err != nil {
				t.Fatal(err)
			}
			client := NewCatalogService().Client
			client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == CatalogURL {
					return fakeResponse(http.StatusOK, raw), nil
				}
				return fakeResponse(http.StatusNotFound, nil), nil // metadata is optional
			})
			got, err := (&CatalogService{Client: client}).Fetch(context.Background())
			if err != nil || len(got.Apps) != 1 || got.Apps[0].Category != category {
				t.Fatalf("fetch rejects %q: apps=%+v err=%v", category, got.Apps, err)
			}
		})
	}
}

func TestCatalogIconPathsCannotInjectRemoteContent(t *testing.T) {
	catalog, _ := makeCatalogFixture(t)
	valid := catalog
	valid.Apps = append([]CatalogEntry{}, catalog.Apps...)
	valid.Apps[0].Icon = "examples/chess/web/cover-clean-v2.jpg"
	if err := ValidateCatalog(valid); err != nil {
		t.Fatalf("valid curated icon rejected: %v", err)
	}
	for _, path := range []string{"https://evil.example/x.png", "../secrets.png", "examples/x/../evil.png", "examples/x/icon.svg", "examples/x/evil.png?query=1", "/admin/secret.png"} {
		invalid := valid
		invalid.Apps = append([]CatalogEntry{}, valid.Apps...)
		invalid.Apps[0].Icon = path
		if err := ValidateCatalog(invalid); err == nil {
			t.Errorf("unsafe icon path accepted: %q", path)
		}
	}
}

func TestVersionComparisonsAndSafeURLs(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.2.0", -1}, {"1.5.0", "1.5.0", 0}, {"1.0.1", "1.0.0", 1},
		{"2.0.0", "10.0.0", -1}, {"1.0.0", "1.0.0-beta", 1},
		{"1.0.0-beta.10", "1.0.0-beta.2", 1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
	} {
		got := CompareVersions(tc.a, tc.b)
		if got != tc.want {
			t.Errorf("CompareVersions(%s,%s)=%d want %d", tc.a, tc.b, got, tc.want)
		}
	}
	for _, raw := range []string{"https://github.com/", "https://release-assets.githubusercontent.com/a", "https://raw.githubusercontent.com/a"} {
		u, _ := url.Parse(raw)
		if !allowedCatalogOrigin(u) {
			t.Error(raw)
		}
	}
	for _, raw := range []string{"http://github.com/a", "https://evil.github.com/a", "https://127.0.0.1/a", "https://github.com:8443/"} {
		u, _ := url.Parse(raw)
		if allowedCatalogOrigin(u) {
			t.Error(raw)
		}
	}
}

// Optional online acceptance test. CI runs offline by default; on a trusted
// development host set MUPIBOX_TEST_CATALOG_LIVE=1 to verify real GitHub assets.
func TestCatalogLiveReleaseDownloads(t *testing.T) {
	if os.Getenv("MUPIBOX_TEST_CATALOG_LIVE") != "1" {
		t.Skip("set MUPIBOX_TEST_CATALOG_LIVE=1 for GitHub acceptance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	client := NewCatalogService()
	catalog, err := client.Fetch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Apps) < 2 {
		t.Fatalf("expected >=2 published catalog apps: %+v", catalog)
	}
	for _, entry := range catalog.Apps {
		blob, err := client.Download(ctx, entry)
		if err != nil {
			t.Fatalf("%s: %v", entry.ID, err)
		}
		t.Logf("verified official release %s %s (%d bytes)", entry.ID, entry.Version, len(blob))
	}
}

func TestCatalogUsesSamePermissionAllowlistAsDeveloperUpload(t *testing.T) {
	catalog, _ := makeCatalogFixture(t)
	catalog.Apps[0].Permissions = []string{"camera", "photos"}
	if err := ValidateCatalog(catalog); err == nil || !strings.Contains(err.Error(), "photos") {
		t.Fatalf("unknown permission entered curated catalog: %v", err)
	}
	catalog.Apps[0].Permissions = []string{"camera", "photo-save"}
	if err := ValidateCatalog(catalog); err != nil {
		t.Fatalf("valid photo-save rejected by curated catalog: %v", err)
	}
}

// Regression: a package response can take longer to read than the entire
// metadata request budget. A caller cancellation must still stop downloads.
func TestCatalogPackageDownloadSeparateDeadline(t *testing.T) {
	catalog, archive := makeCatalogFixture(t)
	service := NewCatalogService()
	if service.Client.Timeout != catalogRequestTimeout {
		t.Fatal("catalog deadline changed")
	}
	if service.downloadClient().Timeout != packageDownloadTimeout {
		t.Fatal("package deadline is not independent")
	}
	service.Client.Timeout = time.Millisecond
	service.Client.Transport = fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
		reader, writer := io.Pipe()
		go func() {
			defer writer.Close()
			select {
			case <-r.Context().Done():
				_ = writer.CloseWithError(r.Context().Err())
			case <-time.After(20 * time.Millisecond):
				_, _ = writer.Write(archive)
			}
		}()
		response := fakeResponse(http.StatusOK, archive)
		_ = response.Body.Close()
		response.Body = reader
		return response, nil
	})
	if _, err := service.Download(context.Background(), catalog.Apps[0]); err != nil {
		t.Fatalf("package download used the short catalog timeout: %v", err)
	}
	if service.Client.Timeout != time.Millisecond {
		t.Fatal("shared catalog client was mutated")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Download(ctx, catalog.Apps[0]); !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation not preserved: %v", err)
	}
}

func TestStoreCategoryIndependentOfPresentation(t *testing.T) {
	catalog, _ := makeCatalogFixture(t)
	for _, category := range []string{"", "games", "music", "information", "learning", "creative", "tools", "other"} {
		catalog.Apps[0].StoreCategory = category
		if err := ValidateCatalog(catalog); err != nil {
			t.Fatalf("store category %q: %v", category, err)
		}
	}
	catalog.Apps[0].StoreCategory = "unknown"
	if ValidateCatalog(catalog) == nil {
		t.Fatal("unknown store category accepted")
	}
	if ValidCategory("music") || ValidCategory("information") {
		t.Fatal("store-only categories changed the touchscreen menu")
	}
}

func TestUpdateCatalogOnlyUpdatesExistingOlderApp(t *testing.T) {
	catalog, blob := makeCatalogFixture(t)
	entry := catalog.Apps[0]
	manager := &Manager{Root: t.TempDir()}
	if _, err := manager.UpdateCatalog(blob, entry.Permissions, entry); err == nil {
		t.Fatal("update installed a missing app")
	}
	if _, err := manager.Lookup(entry.ID); !os.IsNotExist(err) {
		t.Fatalf("missing app was created: %v", err)
	}
	if _, err := manager.InstallCatalog(blob, entry.Permissions, entry); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetEnabled(entry.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.UpdateCatalog(blob, entry.Permissions, entry); err == nil {
		t.Fatal("equal version accepted as update")
	}
	// Build a new synthetic archive, keeping its identity and permissions.
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for name, content := range map[string]string{
		"manifest.json": `{"apiVersion":"1","id":"community.tictactoe","name":"Tic Tac Toe","version":"0.2.0","runtime":"web","entry":"index.html","category":"games","storeCategory":"music","permissions":["storage","controller"]}`,
		"index.html":    "<html><body>New version</body></html>",
	} {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(f, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	newEntry := entry
	newEntry.Version = "0.2.0"
	if _, err := manager.UpdateCatalog(out.Bytes(), []string{"storage"}, newEntry); err == nil {
		t.Fatal("update without complete permission approval")
	}
	got, err := manager.UpdateCatalog(out.Bytes(), newEntry.Permissions, newEntry)
	if err != nil || got.Version != newEntry.Version || got.Enabled || got.StoreCategory != "music" || got.Settings.Category != "games" {
		t.Fatalf("update did not preserve disabled/menu state: %+v %v", got, err)
	}
	if _, err := manager.UpdateCatalog(blob, entry.Permissions, entry); err == nil {
		t.Fatal("downgrade accepted as update")
	}
	if err := manager.Remove(entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.UpdateCatalog(out.Bytes(), newEntry.Permissions, newEntry); err == nil {
		t.Fatal("removed app reinstalled")
	}
}

// Issue MuPiBox-NG-Plugins#149: the store group comes from the metadata file,
// because releases before 1.1.2 reject an unknown field in apps.json.
func TestStoreCategoryComesFromTolerantMetadata(t *testing.T) {
	for _, tc := range []struct{ name, catalog, metadata, want string }{
		{"metadata only", "", `"storeCategory":"information"`, "information"},
		{"catalog wins", "music", `"storeCategory":"information"`, "music"},
		{"unknown value is ignored", "", `"storeCategory":"surprise"`, ""},
		{"older metadata", "", `"publishedAt":"2026-11-03T17:04:10Z"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog, _ := makeCatalogFixture(t)
			catalog.Apps[0].StoreCategory = tc.catalog
			js, _ := json.Marshal(catalog)
			service := &CatalogService{Client: &http.Client{Transport: fakeRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == CatalogURL {
					return fakeResponse(200, js), nil
				}
				return fakeResponse(200, []byte(`{"schema":1,"apps":{"community.tictactoe":{`+tc.metadata+`}}}`)), nil
			})}}
			got, err := service.Fetch(context.Background())
			if err != nil || len(got.Apps) != 1 {
				t.Fatalf("fetch failed: %v, %+v", err, got)
			}
			if got.Apps[0].StoreCategory != tc.want {
				t.Errorf("store category %q, want %q", got.Apps[0].StoreCategory, tc.want)
			}
			if got.Apps[0].Category != "games" {
				t.Errorf("the touchscreen menu changed to %q", got.Apps[0].Category)
			}
		})
	}
}

func TestCapabilityCatalogKeepsStoreCategory(t *testing.T) {
	catalog, _ := makeCatalogFixture(t)
	catalog.Apps[0].ID, catalog.Apps[0].StoreCategory = "community.five-buttons", "music"
	update := catalog.Apps[0]
	update.Version, update.StoreCategory = "0.2.0", ""
	update.Permissions = []string{"storage", "playback-control"}
	mergeCapabilityCatalog(&catalog, Catalog{Schema: 1, Apps: []CatalogEntry{update}})
	if got := catalog.Apps[0]; got.Version != "0.2.0" || got.StoreCategory != "music" {
		t.Fatalf("updated entry is %q with store category %q", got.Version, got.StoreCategory)
	}
}
