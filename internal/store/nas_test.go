package store

import "testing"

func TestNASMountsRoundTripWithoutPasswordLeak(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveNASMounts([]NASMount{{
		ID: "nas-kinder", Name: "Kinder Musik", Server: "192.168.249.20", Share: "Music",
		AuthMode: "password", Username: "mupi", Domain: "HOME", SSID: "Home", Enabled: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveNASPassword("nas-kinder", "secret,with=chars"); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadNASMounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].SSID != "Home" || got[0].Username != "mupi" || !got[0].Enabled {
		t.Fatalf("unexpected NAS mount: %#v", got)
	}
	password, ok, err := s.LoadNASPassword("nas-kinder")
	if err != nil || !ok || password != "secret,with=chars" {
		t.Fatalf("password=%q ok=%v err=%v", password, ok, err)
	}
}

func TestNASMountValidation(t *testing.T) {
	valid := NASMount{ID: "nas-1", Name: "NAS", Server: "nas.home", Share: "Music Share", AuthMode: "guest", Enabled: true}
	if err := ValidateNASMount(valid); err != nil {
		t.Fatalf("valid mount rejected: %v", err)
	}
	for name, v := range map[string]NASMount{
		"id":       {ID: "../bad", Name: "NAS", Server: "nas", Share: "Music", AuthMode: "guest"},
		"server":   {ID: "nas", Name: "NAS", Server: "nas/evil", Share: "Music", AuthMode: "guest"},
		"share":    {ID: "nas", Name: "NAS", Server: "nas", Share: "../Music", AuthMode: "guest"},
		"username": {ID: "nas", Name: "NAS", Server: "nas", Share: "Music", AuthMode: "password"},
		"auth":     {ID: "nas", Name: "NAS", Server: "nas", Share: "Music", AuthMode: "magic"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateNASMount(v); err == nil {
				t.Fatalf("invalid mount accepted: %#v", v)
			}
		})
	}
}

func TestNASPasswordRejectsLineBreaksAndDeletes(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveNASPassword("nas-1", "bad\nvalue"); err == nil {
		t.Fatal("password with newline accepted")
	}
	if err := s.SaveNASPassword("nas-1", "secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNASPassword("nas-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.LoadNASPassword("nas-1"); err != nil || ok {
		t.Fatalf("password still present: ok=%v err=%v", ok, err)
	}
}

func TestNASSourceRefRoundTrip(t *testing.T) {
	ref, err := NASSourceRef("home-nas", "Phil Collins/Face Value")
	if err != nil {
		t.Fatal(err)
	}
	id, path, err := ParseNASSourceRef(ref)
	if err != nil || id != "home-nas" || path != "Phil Collins/Face Value" {
		t.Fatalf("id=%q path=%q err=%v ref=%q", id, path, err, ref)
	}
}

func TestNASMediaPathsCollapseChildrenUnderParent(t *testing.T) {
	v := NASMount{ID: "nas", Name: "NAS", Server: "nas", Share: "Music", AuthMode: "guest", MediaPaths: []string{"Phil Collins/Face Value", "Phil Collins", "Genesis/Invisible Touch"}}
	normalizeNASMount(&v)
	if len(v.MediaPaths) != 2 || v.MediaPaths[0] != "Phil Collins" || v.MediaPaths[1] != "Genesis/Invisible Touch" {
		t.Fatalf("paths=%#v", v.MediaPaths)
	}
	v.MediaPaths = []string{"Phil Collins", ""}
	normalizeNASMount(&v)
	if len(v.MediaPaths) != 1 || v.MediaPaths[0] != "" {
		t.Fatalf("root selection should cover all: %#v", v.MediaPaths)
	}
}

func TestNASLocalCopiesRoundTrip(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	input := NASMount{
		ID: "nas-copy", Name: "Copy NAS", Server: "nas.home", Share: "Music",
		AuthMode: "guest", Enabled: true,
		MediaPaths: []string{"Music"},
		LocalCopies: []NASLocalCopy{
			{Path: "Music/Phil Collins", Mode: "sync", Target: "NAS/Copy NAS/Music/Phil Collins"},
			{Path: "Music/Genesis", Mode: "once", Target: "NAS/Copy NAS/Music/Genesis"},
		},
	}
	if err := s.SaveNASMounts([]NASMount{input}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadNASMounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].LocalCopies) != 2 {
		t.Fatalf("mounts=%#v", got)
	}
	if got[0].LocalCopies[0].Path != "Music/Genesis" || got[0].LocalCopies[0].Mode != "once" {
		t.Fatalf("copies=%#v", got[0].LocalCopies)
	}
	if got[0].LocalCopies[1].Path != "Music/Phil Collins" || got[0].LocalCopies[1].Mode != "sync" {
		t.Fatalf("copies=%#v", got[0].LocalCopies)
	}
}

func TestNASLocalCopyRejectsUnsafeTarget(t *testing.T) {
	v := NASMount{
		ID: "nas-copy", Name: "Copy NAS", Server: "nas.home", Share: "Music", AuthMode: "guest",
		LocalCopies: []NASLocalCopy{{Path: "Music", Mode: "once", Target: "../escape"}},
	}
	if err := ValidateNASMount(v); err == nil {
		t.Fatal("expected unsafe local-copy target to be rejected")
	}
}

// Releases before 1.1.2-test.1 stored copy targets that the current rules
// refuse. They must not hide the shares.
func TestNASLoadKeepsSharesWithUnsupportedStoredCopy(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	share := func(id string, copies ...NASLocalCopy) NASMount {
		return NASMount{ID: id, Name: "NAS " + id, Server: "nas.example", Share: "Music", AuthMode: "guest", Enabled: true, LocalCopies: copies}
	}
	good := NASLocalCopy{Path: "Music/Album", Mode: "sync", Target: "NAS/NAS one/Music/Album"}
	stored := []NASMount{
		share("one", good,
			NASLocalCopy{Path: "Music/...Baby", Mode: "once", Target: "NAS/NAS one/Music/...Baby"},
			NASLocalCopy{Path: "Music/Up", Mode: "once", Target: "NAS/../../outside"},
			NASLocalCopy{Path: "Music/All", Mode: "once", Target: "NAS"}),
		share("two"),
	}
	if err := s.saveStructSetting(nasMountsSettingsKey, stored); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := s.LoadNASMounts()
		if err != nil {
			t.Fatalf("one old copy hides every share: %v", err)
		}
		if len(got) != 2 || got[0].ID != "one" || got[1].ID != "two" || !got[0].Enabled {
			t.Fatalf("shares=%#v", got)
		}
		if len(got[0].LocalCopies) != 1 || got[0].LocalCopies[0] != good {
			t.Fatalf("only the supported copy may stay: %#v", got[0].LocalCopies)
		}
		if err := s.SaveNASMounts(got); err != nil {
			t.Fatalf("loaded shares cannot be saved: %v", err)
		}
	}
	if err := s.SaveNASMounts(stored); err == nil {
		t.Fatal("new input with an unsupported target must still be refused")
	}
	// Any other damage is still reported instead of being dropped silently.
	stored[0].LocalCopies = nil
	stored[0].Server = ""
	if err := s.saveStructSetting(nasMountsSettingsKey, stored); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadNASMounts(); err == nil {
		t.Fatal("an invalid share must not load")
	}
}

func TestWebDAVMountValidationAndDefaults(t *testing.T) {
	webdav := NASMount{ID: "nas-w", Name: "Cloud", Protocol: "WebDAV", URL: "https://cloud.example/remote.php/dav/files/kind/", AuthMode: "password", Username: "kind",
		Server: "ignored", Share: "ignored", Domain: "ignored"}
	if err := ValidateNASMount(webdav); err != nil {
		t.Fatalf("valid WebDAV share rejected: %v", err)
	}
	normalizeNASMount(&webdav)
	if webdav.Protocol != NASProtocolWebDAV || webdav.URL != "https://cloud.example/remote.php/dav/files/kind" || webdav.Server != "" || webdav.Share != "" || webdav.Domain != "" {
		t.Fatalf("normalized WebDAV share: %+v", webdav)
	}
	for name, raw := range map[string]string{
		"missing": "", "ftp": "ftp://nas/x", "credentials": "https://u:p@nas/x", "query": "https://nas/x?y=1", "no host": "https://", "space": "https://nas/a b",
	} {
		v := webdav
		v.URL = raw
		if err := ValidateNASMount(v); err == nil {
			t.Errorf("%s URL %q accepted", name, raw)
		}
	}
	legacy := NASMount{ID: "nas-s", Name: "Alt", Server: "nas", Share: "Music", AuthMode: "guest", URL: "https://stale", InsecureTLS: true}
	normalizeNASMount(&legacy)
	if legacy.Protocol != NASProtocolSMB || legacy.URL != "" || legacy.InsecureTLS {
		t.Fatalf("configs without protocol stay SMB: %+v", legacy)
	}
	if err := ValidateNASMount(NASMount{ID: "nas-x", Name: "X", Protocol: "nfs", AuthMode: "guest"}); err == nil {
		t.Fatal("unknown protocol accepted")
	}
}

func TestNASGallerySelectionsStaySeparateFromMusic(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mount := NASMount{ID: "nas-fotos", Name: "Fotos", Server: "nas.home", Share: "Fotos", AuthMode: "guest", Enabled: true,
		MediaPaths: []string{"Musik"}, GalleryPathsConfigured: true,
		GalleryPaths: []string{"Fotos/Kinder", "Fotos", "Fotos/Kinder", "Urlaub 2026"}}
	if err := db.SaveNASMounts([]NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	mounts, err := db.LoadNASMounts()
	if err != nil {
		t.Fatal(err)
	}
	got := mounts[0]
	if !got.GalleryPathsConfigured || len(got.GalleryPaths) != 3 || len(got.MediaPaths) != 1 ||
		got.MediaPaths[0] != "Musik" {
		t.Fatalf("gallery paths lost/collapsed music: %#v", got)
	}
	if got.GalleryPaths[0] != "Fotos" || got.GalleryPaths[1] != "Fotos/Kinder" {
		t.Fatalf("nested selected album paths not preserved: %#v", got.GalleryPaths)
	}
	for _, bad := range []string{"../secret", "Fotos/../private", "/etc", "Fotos//bad", "Fotos/.hidden", "Fotos/" + string(rune(0))} {
		invalid := got
		invalid.GalleryPaths = []string{bad}
		if err := ValidateNASMount(invalid); err == nil {
			t.Errorf("accepted unsafe NAS gallery path %q", bad)
		}
	}
}

func TestNASMusicScanExclusionsValidateAndSurviveEdit(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mount := NASMount{ID: "nas-opt", Name: "Optimiert", Server: "nas.home", Share: "Media",
		AuthMode: "guest", Enabled: true, MediaPaths: []string{""}, GalleryPathsConfigured: true,
		GalleryPaths: []string{"00_Bilder/2025"}, MusicExcludePaths: []string{"00_Bilder", "00_Bilder/2025"}}
	if err := db.SaveNASMounts([]NASMount{mount}); err != nil {
		t.Fatal(err)
	}
	read, err := db.LoadNASMounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 1 || len(read[0].MusicExcludePaths) != 1 || read[0].MusicExcludePaths[0] != "00_Bilder" ||
		len(read[0].MediaPaths) != 1 || len(read[0].GalleryPaths) != 1 {
		t.Fatalf("exclusions affected other paths: %#v", read)
	}
	for _, bad := range []string{"", ".", "../private", "/etc", ".hidden/dir", "foo/.private", "foo//bar"} {
		invalid := read[0]
		invalid.MusicExcludePaths = []string{bad}
		if err := ValidateNASMount(invalid); err == nil {
			t.Errorf("accepted invalid exclusion %q", bad)
		}
	}
}
