package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mupibox/internal/connectivity"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestNASAdminConfigAndSourcesNeverExposePassword(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	connectivityManager := connectivity.New()
	connectivityManager.NetworkPath = t.TempDir()
	api := &API{Store: db, Library: lib, Connectivity: connectivityManager}
	h := api.Handler()
	session := adminSessionForTest(t, h)

	create := ttsRequest(t, h, http.MethodPost, "/api/admin/nas", `{
		"name":"Home NAS","server":"192.168.249.20","share":"Music",
		"auth_mode":"password","username":"mupi","password":"super-secret",
		"enabled":false,"media_paths":["Phil Collins"]
	}`, session)
	if create.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created store.NASMount
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" {
		t.Fatal("missing NAS id")
	}

	get := ttsRequest(t, h, http.MethodGet, "/api/admin/nas", "", session)
	if get.Code != http.StatusOK {
		t.Fatalf("get: %d %s", get.Code, get.Body.String())
	}
	if strings.Contains(get.Body.String(), "secret") {
		t.Fatalf("password leaked: %s", get.Body.String())
	}

	sources := ttsRequest(t, h, http.MethodGet, "/api/admin/nas/sources", "", session)
	if sources.Code != http.StatusOK || !strings.Contains(sources.Body.String(), "Phil Collins") || !strings.Contains(sources.Body.String(), `"available":false`) {
		t.Fatalf("sources: %d %s", sources.Code, sources.Body.String())
	}
}

func TestNASNavigationSourceWithSubdirectoriesOpensAlbumView(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	local := t.TempDir()
	nas := t.TempDir()
	for _, name := range []string{"Folge 1", "Folge 2"} {
		album := filepath.Join(nas, name)
		if err := os.Mkdir(album, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(album, "01 - Kapitel.mp3"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ref, err := store.NASSourceRef("home", "Das Dorf")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveNASMounts([]store.NASMount{{
		ID: "home", Name: "NAS", Server: "nas.home", Share: "Music",
		AuthMode: "guest", Enabled: true, MediaPaths: []string{"Das Dorf"},
	}}); err != nil {
		t.Fatal(err)
	}
	lib, err := library.ScanWithSources(local, []library.SourceRoot{{ID: ref, Root: nas, Provider: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: lib}
	items := api.nasLibraryItems(HomeRowConfig{Provider: "nas-library", SourceType: "path", SourceRef: ref})
	if len(items) != 1 || items[0].Title != "Das Dorf" || items[0].NASBrowse == nil || items[0].Command.Action != "" {
		t.Fatalf("home items=%#v", items)
	}
	children, err := api.nasBrowseChildren(ref, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(children.Items) != 2 || children.Items[0].Name != "Folge 1" || children.Items[1].Name != "Folge 2" {
		t.Fatalf("children=%#v", children.Items)
	}
	for _, child := range children.Items {
		if child.Command == nil || child.Command.Action != "folder" || child.Command.FolderID == "" {
			t.Fatalf("child is not directly playable: %#v", child)
		}
	}

	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/nas/content/"+ref+"/children", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"Folge 1"`) || !strings.Contains(w.Body.String(), `"action":"folder"`) {
		t.Fatalf("browse route: %d %s", w.Code, w.Body.String())
	}
}

func TestNASNavigationSourceWithDirectTracksStillPlaysDirectly(t *testing.T) {
	local := t.TempDir()
	nas := filepath.Join(t.TempDir(), "No Jacket Required")
	if err := os.Mkdir(nas, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nas, "01 - Sussudio.mp3"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	ref, err := store.NASSourceRef("home", "No Jacket Required")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.ScanWithSources(local, []library.SourceRoot{{ID: ref, Root: nas, Provider: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Library: lib}
	items := api.nasLibraryItems(HomeRowConfig{Provider: "nas-library", SourceType: "path", SourceRef: ref})
	if len(items) != 1 || items[0].Title != "No Jacket Required" || items[0].Command.FolderID == "" || items[0].NASBrowse != nil {
		t.Fatalf("items=%#v", items)
	}
}

func TestNASGallerySelectionEndpointRejectsUnsafeFolders(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveNASMounts([]store.NASMount{{
		ID: "gallerytest", Name: "NAS Galerie", Server: "nas.home", Share: "Photos",
		AuthMode: "guest", Enabled: true, MediaPaths: []string{"Music"},
	}}); err != nil {
		t.Fatal(err)
	}
	cm := connectivity.New()
	cm.NetworkPath = t.TempDir()
	api := &API{Store: db, Connectivity: cm}
	handler := api.Handler()
	session := adminSessionForTest(t, handler)
	uri := "/api/admin/nas/gallerytest/gallery-paths"
	for _, raw := range []string{
		"{\"paths\":[\"../private\"]}",
		"{\"paths\":[\"Fotos/../private\"]}",
		"{\"paths\":[\"/etc/passwd\"]}",
		"{\"paths\":[\"Fotos/.secret\"]}",
	} {
		response := ttsRequest(t, handler, http.MethodPut, uri, raw, session)
		if response.Code != http.StatusBadRequest {
			t.Errorf("unsafe path %s accepted: status %d, body %s", raw, response.Code, response.Body.String())
		}
	}
	response := ttsRequest(t, handler, http.MethodPut, uri,
		"{\"paths\":[\"Bilder/Urlaub\"]}", session)
	if response.Code != http.StatusConflict {
		t.Fatalf("unmounted NAS selection status %d, expected conflict", response.Code)
	}
	mounts, err := db.LoadNASMounts()
	if err != nil {
		t.Fatal(err)
	}
	if mounts[0].GalleryPathsConfigured || len(mounts[0].GalleryPaths) > 0 ||
		len(mounts[0].MediaPaths) != 1 || mounts[0].MediaPaths[0] != "Music" {
		t.Fatalf("unsafe or unavailable gallery selection persisted: %#v", mounts[0])
	}
}

func TestNASMusicExclusionsEndpointRejectsInvalidAndUnmounted(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mount := store.NASMount{ID: "nas-exclude", Name: "Media", Server: "nas.home", Share: "Media",
		AuthMode: "guest", Enabled: true, MediaPaths: []string{""}, GalleryPaths: []string{"Fotos"}, GalleryPathsConfigured: true}
	if err := db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	cm := connectivity.New()
	cm.NetworkPath = t.TempDir()
	api := &API{Store: db, Connectivity: cm}
	h := api.Handler()
	session := adminSessionForTest(t, h)
	for _, payload := range []string{
		"{\"paths\":[\"\"]}", "{\"paths\":[\"../etc\"]}",
		"{\"paths\":[\"/etc\"]}", "{\"paths\":[\"Fotos/../Musik\"]}",
	} {
		resp := ttsRequest(t, h, http.MethodPut, "/api/admin/nas/nas-exclude/music-exclusions", payload, session)
		if resp.Code != 400 {
			t.Errorf("invalid payload %q accepted with status %d: %s", payload, resp.Code, resp.Body.String())
		}
	}
	resp := ttsRequest(t, h, http.MethodPut, "/api/admin/nas/nas-exclude/music-exclusions",
		"{\"paths\":[\"00_Bilder\"]}", session)
	if resp.Code != 409 {
		t.Fatalf("unmounted NAS accepted exclusion: %d %s", resp.Code, resp.Body.String())
	}
	got, err := db.LoadNASMounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(got[0].MusicExcludePaths) != 0 || len(got[0].MediaPaths) != 1 || len(got[0].GalleryPaths) != 1 {
		t.Fatalf("rejected exclusions changed mount: %#v", got[0])
	}
}

func TestNASMusicScanExcludedDirsWithNestedRoots(t *testing.T) {
	cases := []struct {
		root     string
		excludes []string
		want     []string
	}{
		{"", []string{"00_Bilder"}, []string{"00_Bilder"}},
		{"Musik", []string{"00_Bilder"}, nil},
		{"Musik", []string{"Musik/Bilder"}, []string{"Bilder"}},
		{"00_Bilder/Unterordner", []string{"00_Bilder"}, []string{""}},
		{"00_Bilder", []string{"00_Bilder"}, []string{""}},
	}
	for _, tt := range cases {
		got := nasMusicScanExcludedDirs(tt.root, tt.excludes)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("root %q excludes %v -> %v, want %v", tt.root, tt.excludes, got, tt.want)
		}
	}
}

func TestNASParentSourceStreamsOnlyExplicitlySelectedChildren(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	selected := []string{"Audio Books/Adventures in Odyssey", "Audio Books/Ember Books"}
	mount := store.NASMount{
		ID: "home", Name: "Synology", Server: "nas.home", Share: "Music",
		AuthMode: "guest", Enabled: true, MediaPaths: selected,
		LocalCopies: []store.NASLocalCopy{{Path: "Audio Books/Old Copy", Mode: "once", Target: "Old Copy"}},
	}
	if err := db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	var sources []library.SourceRoot
	for _, name := range []string{"Adventures in Odyssey", "Boxcar Children", "Ember Books"} {
		root := filepath.Join(t.TempDir(), name)
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "Track.mp3"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		ref, err := store.NASSourceRef("home", "Audio Books/"+name)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, library.SourceRoot{ID: ref, Root: root, Provider: "nas"})
	}
	lib, err := library.ScanWithSources(t.TempDir(), sources)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: lib}
	parentRef, _ := store.NASSourceRef("home", "Audio Books")
	parentItems := api.nasLibraryItems(HomeRowConfig{Provider: "nas-library", SourceType: "path", SourceRef: parentRef})
	if len(parentItems) != 1 || parentItems[0].NASBrowse == nil || parentItems[0].Title != "Audio Books" {
		t.Fatalf("parent source should open filtered folder browser: %#v", parentItems)
	}
	children, err := api.nasBrowseChildren(parentRef, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(children.Items) != 2 {
		t.Fatalf("unchecked Boxcar Children leaked into parent: %#v", children.Items)
	}
	found := map[string]bool{}
	for _, item := range children.Items {
		found[item.Name] = true
		if item.ProviderType != "local-folder" || item.Command == nil || item.Command.Action != "folder" {
			t.Fatalf("selected child must be directly playable from NAS: %#v", item)
		}
	}
	if !found["Adventures in Odyssey"] || !found["Ember Books"] || found["Boxcar Children"] {
		t.Fatalf("unexpected parent children: %#v", children.Items)
	}
	rootRef, _ := store.NASSourceRef("home", "")
	rootChildren, err := api.nasBrowseChildren(rootRef, "")
	if err != nil || len(rootChildren.Items) != 1 || rootChildren.Items[0].Name != "Audio Books" {
		t.Fatalf("share root must show filtered parent only: %#v, %v", rootChildren, err)
	}

	cm := connectivity.New()
	cm.NetworkPath = t.TempDir()
	api.Connectivity = cm
	h := api.Handler()
	session := adminSessionForTest(t, h)
	response := ttsRequest(t, h, http.MethodGet, "/api/admin/nas/sources", "", session)
	if response.Code != http.StatusOK {
		t.Fatalf("sources status %d: %s", response.Code, response.Body.String())
	}
	var data struct {
		Sources []struct {
			Ref            string `json:"ref"`
			Path           string `json:"path"`
			FilteredParent bool   `json:"filtered_parent"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	parentFound, rootFound, checkedFound, uncheckedFound := false, false, false, false
	for _, item := range data.Sources {
		switch item.Path {
		case "Audio Books":
			parentFound = item.Ref == parentRef && item.FilteredParent
		case "":
			rootFound = item.Ref == rootRef && item.FilteredParent
		case "Audio Books/Adventures in Odyssey":
			checkedFound = !item.FilteredParent
		case "Audio Books/Boxcar Children":
			uncheckedFound = true
		}
	}
	if !parentFound || !rootFound || !checkedFound || uncheckedFound {
		t.Fatalf("bad source entries: %#v", data.Sources)
	}

	// A stale index must NOT reintroduce a child removed from MediaPaths.
	mount.MediaPaths = []string{"Audio Books/Ember Books"}
	if err := db.SaveNASMounts([]store.NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	children, err = api.nasBrowseChildren(parentRef, "")
	if err != nil || len(children.Items) != 1 || children.Items[0].Name != "Ember Books" {
		t.Fatalf("stale index bypasses configured selection: %#v, %v", children, err)
	}
	loaded, err := db.LoadNASMounts()
	if err != nil || len(loaded[0].LocalCopies) != 1 {
		t.Fatalf("existing local-copy rules were modified: %#v, %v", loaded, err)
	}
}
