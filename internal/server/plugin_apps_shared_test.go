package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestPluginSharedSMBReadOnlyAndScoped(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	sharedRoot := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", sharedRoot)
	manager := pluginAppManager()
	const books = "community.buecherkiste"
	const photos = "community.fotospass"
	const noPermission = "community.noassets"
	const declared = "community.declared"
	for _, spec := range []struct {
		id          string
		permissions []string
	}{
		{books, []string{"shared-assets"}},
		{photos, []string{"shared-assets", "photo-save"}},
		{noPermission, []string{"storage"}},
		{declared, []string{"shared-assets"}},
	} {
		if _, err := manager.Install(photoFixturePackage(t, spec.id, spec.permissions), spec.permissions); err != nil {
			t.Fatal(err)
		}
	}
	booksDir := filepath.Join(sharedRoot, books, "books", "Ole", "images")
	if err := os.MkdirAll(booksDir, 0755); err != nil {
		t.Fatal(err)
	}
	book := []byte(`{"title":"Ole"}`)
	if err := os.WriteFile(filepath.Join(sharedRoot, books, "books", "Ole", "book.json"), book, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(booksDir, "cover.png"), []byte("picture"), 0644); err != nil {
		t.Fatal(err)
	}
	accessories := filepath.Join(sharedRoot, photos, "accessoires", "baerte")
	if err := os.MkdirAll(accessories, 0755); err != nil {
		t.Fatal(err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	if err := os.WriteFile(filepath.Join(accessories, "bart.svg"), svg, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(sharedRoot, books), filepath.Join(sharedRoot, photos, "private-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(sharedRoot, books, "books", "Ole", "book.json"), filepath.Join(accessories, "evil.json")); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:    store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:  store.DisplaySettings{Brightness: 80},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}},
	})
	if _, err := db.EnsureBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db}).Handler()
	const local = "127.0.0.1:3212"
	const remote = "192.168.249.20:3212"
	const host = "127.0.0.1:8090"
	call := func(method, url, body, token, addr string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, url, strings.NewReader(body))
		request.RemoteAddr = addr
		request.Host = host
		if token != "" {
			request.Header.Set("X-MuPiBox-Touch-Session", token)
		}
		record := httptest.NewRecorder()
		handler.ServeHTTP(record, request)
		return record
	}
	session := func(id string) string {
		r := call("GET", "/plugin-apps/touch?id="+id, "", "", local)
		if r.Code != 200 {
			t.Fatalf("session: %d %s", r.Code, r.Body.String())
		}
		m := regexp.MustCompile(`data-token="([0-9a-f]{64})"`).FindStringSubmatch(r.Body.String())
		if len(m) != 2 {
			t.Fatal("missing touch token")
		}
		return m[1]
	}
	bookToken := session(books)
	photoToken := session(photos)
	noPermissionToken := session(noPermission)
	declaredToken := session(declared)
	listURL := "/api/plugin-apps/touch/" + books + "/bridge"
	listBody := `{"method":"shared.list","payload":{"path":"books"}}`
	check := func(method, url, body, token, addr string, want int) *httptest.ResponseRecorder {
		record := call(method, url, body, token, addr)
		if record.Code != want {
			t.Fatalf("%s %s: expected %d, got %d %s", method, url, want, record.Code, record.Body.String())
		}
		return record
	}
	check("POST", listURL, listBody, "", local, 403)
	check("POST", listURL, listBody, bookToken, remote, 403)
	check("POST", listURL, listBody, photoToken, local, 403)
	r := check("POST", listURL, listBody, bookToken, local, 200)
	var first struct {
		Entries  []pluginSharedEntry `json:"entries"`
		Revision string              `json:"revision"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &first); err != nil || len(first.Entries) != 1 ||
		first.Entries[0].Name != "Ole" || !first.Entries[0].IsDir || first.Revision == "" {
		t.Fatalf("bad book directory listing: %v %+v", err, first)
	}
	r = check("POST", listURL, `{"method":"shared.list","payload":{"path":"books/Ole"}}`, bookToken, local, 200)
	if !strings.Contains(r.Body.String(), "book.json") {
		t.Fatal("book metadata missing")
	}
	readURL := "/api/plugin-apps/touch/" + books + "/shared/books/Ole/book.json"
	if got := check("GET", readURL, "", bookToken, local, 200); !bytes.Equal(got.Body.Bytes(), book) {
		t.Fatal("book.json not read correctly")
	}
	check("GET", readURL, "", "", local, 403)
	check("GET", readURL, "", bookToken, remote, 403)
	check("GET", readURL, "", photoToken, local, 403)
	check("GET", "/api/plugin-apps/touch/"+noPermission+"/shared/books/Ole/book.json", "", noPermissionToken, local, 403)
	check("POST", "/api/plugin-apps/touch/"+noPermission+"/bridge", listBody, noPermissionToken, local, 403)

	// An undeclared third-party namespace gets no implicit filesystem access.
	declaredURL := "/api/plugin-apps/touch/" + declared + "/bridge"
	check("POST", declaredURL, `{"method":"shared.list","payload":{"path":""}}`, declaredToken, local, 403)
	manifestFile := filepath.Join(manager.Root, "installed", declared, "manifest.json")
	contents, err := os.ReadFile(manifestFile)
	if err != nil {
		t.Fatal(err)
	}
	var declaredManifest map[string]any
	if err := json.Unmarshal(contents, &declaredManifest); err != nil {
		t.Fatal(err)
	}
	declaredManifest["sharedDirectories"] = []string{"import"}
	contents, err = json.Marshal(declaredManifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestFile, contents, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sharedRoot, declared, "import"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRoot, declared, "import", "data.json"), []byte(`{"ok":true}`), 0644); err != nil {
		t.Fatal(err)
	}
	check("POST", declaredURL, `{"method":"shared.list","payload":{"path":"import"}}`, declaredToken, local, 200)
	check("GET", "/api/plugin-apps/touch/"+declared+"/shared/import/data.json", "", declaredToken, local, 200)
	check("POST", declaredURL, `{"method":"shared.list","payload":{"path":"books"}}`, declaredToken, local, 400)
	check("GET", "/api/plugin-apps/touch/"+declared+"/shared/books/Ole/book.json", "", declaredToken, local, 404)
	photoURL := "/api/plugin-apps/touch/" + photos + "/shared/accessoires/baerte/bart.svg"
	r = check("GET", photoURL, "", photoToken, local, 200)
	if !bytes.Equal(r.Body.Bytes(), svg) || !strings.Contains(r.Header().Get("Content-Type"), "svg") ||
		r.Header().Get("Content-Disposition") != "attachment" {
		t.Fatal("svg transfer invalid")
	}
	check("GET", "/api/plugin-apps/touch/"+photos+"/shared/accessoires/baerte/evil.json", "", photoToken, local, 404)
	check("GET", "/api/plugin-apps/touch/"+photos+"/shared/private-link/books/Ole/book.json", "", photoToken, local, 404)
	for _, p := range []string{"../", "/etc", "books//Ole", "books/../Ole", "books/.hidden"} {
		if _, err := cleanPluginSharedPath(p, true); err == nil {
			t.Errorf("path traversal allowed: %q", p)
		}
	}
	check("POST", listURL, `{"method":"shared.list","payload":{"path":"../"}}`, bookToken, local, 400)

	// A new SMB directory is reflected in the next bounded listing.
	if err := os.Mkdir(filepath.Join(sharedRoot, books, "books", "NewBook"), 0755); err != nil {
		t.Fatal(err)
	}
	r = check("POST", listURL, listBody, bookToken, local, 200)
	var second struct {
		Entries  []pluginSharedEntry `json:"entries"`
		Revision string              `json:"revision"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &second); err != nil || len(second.Entries) != 2 ||
		second.Revision == first.Revision {
		t.Fatalf("new book not detected: %v %+v", err, second)
	}
	if err := os.Symlink(filepath.Join(sharedRoot, books), filepath.Join(sharedRoot, "community.symlink")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := pluginSharedList("community.symlink", "books", []string{"books"}); err == nil {
		t.Fatal("app ID symlink was followed")
	}
	// Root listing only reveals explicitly allowed top-level folders.
	if err := os.MkdirAll(filepath.Join(sharedRoot, books, "unrelated"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRoot, books, "private.txt"), []byte("private"), 0644); err != nil {
		t.Fatal(err)
	}
	r = check("POST", listURL, `{"method":"shared.list","payload":{"path":""}}`, bookToken, local, 200)
	if strings.Contains(r.Body.String(), "unrelated") || strings.Contains(r.Body.String(), "private.txt") ||
		!strings.Contains(r.Body.String(), `"name":"books"`) {
		t.Fatalf("root listing leaked non-declared content: %s", r.Body.String())
	}
	check("POST", listURL, `{"method":"shared.list","payload":{"path":"unrelated"}}`, bookToken, local, 400)
	check("GET", "/api/plugin-apps/touch/"+books+"/shared/private.txt", "", bookToken, local, 404)
	// Two user books occupy separate directories; no path collision.
	if err := os.MkdirAll(filepath.Join(sharedRoot, books, "books", "buch-2"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRoot, books, "books", "buch-2", "book.json"), []byte(`{"title":"Second"}`), 0644); err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/plugin-apps/touch/"+books+"/shared/books/buch-2/book.json", "", bookToken, local, 200)
	check("GET", readURL, "", bookToken, local, 200)
	if err := manager.SetEnabled(books, false); err != nil {
		t.Fatal(err)
	}
	check("POST", listURL, listBody, bookToken, local, 403)
	check("GET", readURL, "", bookToken, local, 403)
	// Remote Admin preview is NOT given the shared SMB capability.
	check("POST", "/api/admin/plugin-apps/"+photos+"/bridge", listBody, "", local, 409)
}

func TestPluginSharedDeclaredPathPolicy(t *testing.T) {
	for _, tc := range []struct {
		relative string
		listing  bool
		allowed  bool
	}{
		{".", true, true},
		{"books", true, true},
		{"books/book-1", true, true},
		{"books/book-1/book.json", false, true},
		{"extras", true, false},
		{"secret.txt", false, false},
		{"images", true, false},
		{"accessoires", true, false},
	} {
		if got := pluginSharedPathAllowed(tc.relative, []string{"books"}, tc.listing); got != tc.allowed {
			t.Errorf("%s (listing=%t) allowed=%t, want %t", tc.relative, tc.listing, got, tc.allowed)
		}
	}
	for _, tc := range []struct {
		relative string
		listing  bool
		allowed  bool
	}{
		{".", true, true},
		{"accessoires", true, true},
		{"accessoires/baerte", true, true},
		{"accessoires/baerte/bart.svg", false, true},
		{"accessoires/brillen", true, false},
		{"accessoires/brillen/test.svg", false, false},
	} {
		if got := pluginSharedPathAllowed(tc.relative, []string{"accessoires/baerte"}, tc.listing); got != tc.allowed {
			t.Errorf("nested %s (listing=%t) allowed=%t, want %t", tc.relative, tc.listing, got, tc.allowed)
		}
	}
	if pluginSharedPathAllowed(".", nil, true) || pluginSharedPathAllowed("anything", nil, false) {
		t.Fatal("undeclared paths must not be accessible")
	}
}

func TestPluginSharedDirectoryProvisioningNoFollow(t *testing.T) {
	sharedRoot := t.TempDir()
	t.Setenv("MUPIBOX_PLUGIN_SHARED_ROOT", sharedRoot)
	const id = "community.buecherkiste"
	if err := createPluginSharedDirectories(id, []string{"books", "accessoires/baerte"}); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"books", "accessoires/baerte"} {
		path := filepath.Join(sharedRoot, id, directory)
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			t.Fatalf("directory not prepared: %s (%v)", path, err)
		}
	}
	// Re-running the installer must leave existing user books untouched.
	existing := filepath.Join(sharedRoot, id, "books", "custom-book.json")
	if err := os.WriteFile(existing, []byte("owner data"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := createPluginSharedDirectories(id, []string{"books"}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "owner data" {
		t.Fatal("directory provisioning modified owner content")
	}
	if err := createPluginSharedDirectories("../outside", []string{"books"}); err == nil {
		t.Fatal("accepted invalid app ID")
	}
	if err := createPluginSharedDirectories(id, []string{"../outside"}); err == nil {
		t.Fatal("accepted invalid shared folder")
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(sharedRoot, "community.symlink")); err != nil {
		t.Fatal(err)
	}
	if err := createPluginSharedDirectories("community.symlink", []string{"books"}); err == nil {
		t.Fatal("followed a malicious app-ID symlink")
	}
	if _, err := os.Stat(filepath.Join(outside, "books")); !os.IsNotExist(err) {
		t.Fatal("created directory through a symlink")
	}
	if err := os.Symlink(outside, filepath.Join(sharedRoot, id, "books", "redirect")); err != nil {
		t.Fatal(err)
	}
	if err := createPluginSharedDirectories(id, []string{"books/redirect/private"}); err == nil {
		t.Fatal("followed a malicious nested symlink")
	}
	if _, err := os.Stat(filepath.Join(outside, "private")); !os.IsNotExist(err) {
		t.Fatal("created a nested directory outside SMB namespace")
	}
}
