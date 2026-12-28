package classicmigration

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func testWAV() []byte {
	// 4 seconds mono PCM at 8 kHz, silent.
	var b bytes.Buffer
	n := uint32(4 * 8000 * 2)
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, n+36)
	b.WriteString("WAVEfmt ")
	for _, x := range []any{uint32(16), uint16(1), uint16(1), uint32(8000), uint32(16000), uint16(2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, x)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, n)
	b.Write(make([]byte, n))
	return b.Bytes()
}

const (
	spotifyShared = "4aawyAB9vmqN3uQ7FjRGTy"
	spotifyMain   = "1111111111111111111111"
	spotifyKid    = "2222222222222222222222"
)

func classicArchive(t *testing.T, files map[string]string) Plan {
	t.Helper()
	p, err := readArchive(t, files)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func readArchive(t *testing.T, files map[string]string) (Plan, error) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, data := range files {
		f, e := w.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(data)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	return Read(z)
}

// sharedBox: "kid" is active and has no play time on Mondays, "main" is
// stored away with other media and other rules.
func sharedBox() map[string]string {
	return map[string]string{
		configEntry: `{"mupibox":{"maxVolume":"50","startVolume":"40","resume":"0"},"playtimeLimit":{"enabled":true,"limitsMinutes":{"mon":0,"tue":30}},
 "quietHours":{"enabled":true,"schedule":{"mon":[{"from":"20:00","to":"07:00","label":"Nacht"}],"tue":[{"from":"20:00","to":"07:00","label":"Nacht"}]}}}`,
		newLibrary: `[{"type":"library","category":"music","libraryPath":"music/Test","title":"Test"},
 {"type":"spotify","category":"music","id":"` + spotifyShared + `","title":"Shared"},{"type":"spotify","category":"music","id":"` + spotifyKid + `","title":"Kid only"},
 {"type":"radio","category":"other","id":"https://radio.example/kid","title":"Kid radio"},{"type":"rss","category":"other","id":"https://pod.example/shared","title":"Shared podcast","offline":1}]`,
		usersRoot + "users.json": `{"version":1,"enabled":true,"current":"kid","switchMode":"hold","users":[{"id":"main","name":"Box"},{"id":"kid","name":"Kid","color":"#00FFFF"}]}`,
		usersRoot + "main/library/data.json": `[{"type":"spotify","category":"music","id":"` + spotifyShared + `","title":"Shared"},{"type":"spotify","category":"music","id":"` + spotifyMain + `","title":"Main only"},
 {"type":"radio","category":"other","id":"https://radio.example/private","title":"Private radio"},{"type":"rss","category":"other","id":"https://pod.example/shared","title":"Shared podcast","offline":7}]`,
		usersRoot + "main/config.json":                  `{"mupibox":{"maxVolume":"35","resume":"9"},"sections":{"playtimeLimit":{"enabled":true,"limitsMinutes":{"mon":90,"tue":90,"wed":90,"thu":90,"fri":90,"sat":90,"sun":90}}},"photos":{}}`,
		usersRoot + "main/library/resume.json":          `[{"type":"library","libraryPath":"music/Test","resumelocalcurrentTracknr":1,"resumelocalprogressTime":25}]`,
		"home/dietpi/.mupibox/data/library/resume.json": `[{"type":"library","libraryPath":"music/Test","resumelocalcurrentTracknr":1,"resumelocalprogressTime":75},{"type":"spotify","id":"` + spotifyKid + `","resumespotifytrack_number":2,"resumespotifyprogress_ms":12345}]`,
		"home/dietpi/MuPiBox/media/music/Test/01.wav":   string(testWAV()),
	}
}

func TestOfflineFamilyMigration(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe unavailable")
	}
	p := classicArchive(t, sharedBox())
	dir, media := t.TempDir(), t.TempDir()
	db := filepath.Join(dir, "target.db")
	// The installer has already created the database at this point.
	s, e := store.Open(db)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if e = p.ApplyOffline(t.TempDir(), db, media); e != nil {
		t.Fatal(e)
	}
	if s, e = store.Open(db); e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	runtime, e := s.LoadParentalRuntime()
	if e != nil || len(runtime.Profiles) != 2 || runtime.ActiveProfile != "kid" || runtime.TouchProfileSwitch != "hold" {
		t.Fatalf("runtime: %+v %v", runtime, e)
	}
	kid, main := runtime.Profiles["kid"], runtime.Profiles["main"]
	libs, e := s.LoadChildLibraries()
	if e != nil || !libs.Children["kid"].Own || libs.Children["kid"].Color != "#00FFFF" || len(libs.Children["kid"].Podcasts) != 1 {
		t.Errorf("libraries %+v %v", libs, e)
	}
	for row, mode := range libs.Children["kid"].Podcasts { // one podcast, two wishes
		if mode != "1" || libs.Children["main"].Podcasts[row] != "10" {
			t.Errorf("offline episodes %q %q", mode, libs.Children["main"].Podcasts[row])
		}
	}
	if kid.Name != "Kid" || main.Name != "Box 2" { // "Box" is reserved
		t.Errorf("names %q %q", kid.Name, main.Name)
	}
	// 0 minutes block the day in Classic but would mean "no limit" in NG.
	if kid.ListeningLimits["mon"] != 1 || kid.ListeningLimits["tue"] != 30 || kid.ListeningLimits["wed"] != 60 || main.ListeningLimits["mon"] != 90 {
		t.Errorf("limits %v %v", kid.ListeningLimits, main.ListeningLimits)
	}
	if len(kid.QuietWindows) != 1 || len(kid.QuietWindows[0].Weekdays) != 2 || len(main.QuietWindows) != 0 {
		t.Errorf("quiet %+v %+v", kid.QuietWindows, main.QuietWindows)
	}
	settings, _, e := s.LoadBoxSettings()
	if e != nil || !settings.ParentalControl.Enabled || settings.ParentalControl.DailyLimitsEnabled || len(settings.ParentalControl.QuietWindows) != 0 {
		t.Errorf("rules of one child apply to all: %+v %v", settings.ParentalControl, e)
	}
	if settings.Audio.MaxVolume != 35 || settings.Audio.StartupVolume != 35 || settings.Player.ResumePositions == "off" {
		t.Errorf("settings %+v %+v", settings.Audio, settings.Player)
	}

	// Each profile sees exactly its own library.
	if want := []string{"spotify-album-" + spotifyShared, "spotify-album-" + spotifyKid}; !kid.SpotifyRestricted || !slices.Equal(kid.SpotifyItems, want) {
		t.Errorf("kid Spotify %v", kid.SpotifyItems)
	}
	if want := []string{"spotify-album-" + spotifyShared, "spotify-album-" + spotifyMain}; !main.SpotifyRestricted || !slices.Equal(main.SpotifyItems, want) {
		t.Errorf("main Spotify %v", main.SpotifyItems)
	}
	nav, e := s.LoadNavigation()
	if e != nil {
		t.Fatal(e)
	}
	stations, e := s.ListAllRadioStations()
	if e != nil || len(stations) != 2 {
		t.Fatalf("stations %+v %v", stations, e)
	}
	rows := map[string]store.Row{}
	for _, c := range nav.Categories {
		for _, r := range c.Rows {
			rows[r.ID] = r
		}
	}
	visible := func(profile store.ParentalProfile) string {
		var out []string
		for _, id := range profile.LibraryRows {
			r, ok := rows[id]
			if !ok {
				t.Errorf("row %s does not exist", id)
			}
			out = append(out, strings.TrimSpace(r.Provider+" "+r.SourceRef))
			for _, station := range stations {
				if station.RowID == id {
					out = append(out, station.StreamURL)
				}
			}
		}
		slices.Sort(out)
		return strings.Join(out, "|")
	}
	if got := visible(kid); !kid.LibraryRestricted || got != "https://radio.example/kid|local-library music|podcast https://pod.example/shared|radio|spotify" {
		t.Errorf("kid sees %s", got)
	}
	if got := visible(main); !main.LibraryRestricted || got != "https://radio.example/private|local-library music|podcast https://pod.example/shared|radio|spotify" {
		t.Errorf("main sees %s", got)
	}

	// Positions fit the IDs today's library scan gives the copied files.
	lib, e := library.Scan(media)
	if e != nil || len(lib.Folders) != 1 {
		t.Fatalf("scan %+v %v", lib, e)
	}
	folder := lib.Folders[0]
	for id, want := range map[string]int64{"main": 1000, "kid": 3000} {
		got, found, e := s.LoadProgress("local", store.ProfileProgressAccount(id, "local", ""), folder.Tracks[0].ID)
		if e != nil || !found || got.PositionMS != want || got.ContextID != folder.ID {
			t.Errorf("progress for %s: %+v %v %v", id, got, found, e)
		}
	}
	if _, found, _ := s.LoadProgress("local", "", folder.Tracks[0].ID); found {
		t.Error("a child's position is visible without a profile")
	}

	report, e := os.ReadFile(filepath.Join(dir, "classic-profile-migration.json"))
	if e != nil {
		t.Fatal(e)
	}
	var reports []profileExport
	if e = json.Unmarshal(report, &reports); e != nil || len(reports) != 2 || len(reports[1].Pending) != 1 || reports[0].Imported != 1 {
		t.Fatalf("reports %+v %v", reports, e)
	}
	export := t.TempDir()
	if e = os.Chmod(export, 0700); e != nil {
		t.Fatal(e)
	}
	if e = p.ExportProfiles(db, export); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"main", "kid"} {
		if _, e = os.Stat(filepath.Join(export, id, "classic-library.json")); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = os.Stat(filepath.Join(export, "main", "classic-config.json")); e != nil {
		t.Fatal(e)
	}

	// The import in the administration knows no profiles: active user only.
	snapshot := filepath.Join(dir, "portable.db")
	if e = p.WriteDatabase(filepath.Join(dir, "work.db"), snapshot); e != nil {
		t.Fatal(e)
	}
	portable, e := store.Open(snapshot)
	if e != nil {
		t.Fatal(e)
	}
	defer portable.Close()
	if stations, e = portable.ListAllRadioStations(); e != nil || len(stations) != 1 || stations[0].Name != "Kid radio" {
		t.Errorf("portable import shows another child's media: %+v %v", stations, e)
	}
}

// Without "several users" Classic uses the current user only, for the box.
func TestOfflineUsersSwitchedOff(t *testing.T) {
	files := sharedBox()
	files[usersRoot+"users.json"] = strings.Replace(files[usersRoot+"users.json"], `"enabled":true`, `"enabled":false`, 1)
	p := classicArchive(t, files)
	db := filepath.Join(t.TempDir(), "target.db")
	if e := p.ApplyOffline(t.TempDir(), db, t.TempDir()); e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	runtime, e := s.LoadParentalRuntime()
	if e != nil || len(runtime.Profiles) != 0 || runtime.ActiveProfile != "" || p.Report.Profiles != 1 {
		t.Fatalf("runtime %+v %v", runtime, e)
	}
	settings, _, e := s.LoadBoxSettings()
	control := settings.ParentalControl
	if e != nil || !control.Enabled || !control.DailyLimitsEnabled || control.DailyLimitsMinutes["mon"] != 1 || control.DailyLimitsMinutes["wed"] != 60 || len(control.QuietWindows) != 1 {
		t.Errorf("box rules %+v %v", control, e)
	}
	if settings.Audio.MaxVolume != 50 || settings.Player.ResumePositions != "off" {
		t.Errorf("settings %+v %+v", settings.Audio, settings.Player)
	}
	stations, e := s.ListAllRadioStations()
	if e != nil || len(stations) != 1 || stations[0].Name != "Kid radio" {
		t.Errorf("stations %+v %v", stations, e)
	}
}

// What cannot be applied is refused before the installer changes the system.
func TestOfflineCheckRefusesUnsupportedUsers(t *testing.T) {
	users := func(n int) string {
		var list []string
		for i := range n {
			list = append(list, fmt.Sprintf(`{"id":"u%d","name":"Child"}`, i))
		}
		return `{"version":1,"enabled":true,"current":"u0","users":[` + strings.Join(list, ",") + `]}`
	}
	window := func(n int) string {
		var list []string
		for i := range n {
			list = append(list, fmt.Sprintf(`{"from":"%02d:00","to":"%02d:30"}`, i, i))
		}
		return `{"sections":{"quietHours":{"enabled":true,"schedule":{"mon":[` + strings.Join(list, ",") + `]}}}}`
	}
	for _, test := range []struct {
		name, users, config string
		ok                  bool
	}{
		{"eight users with the same name", users(8), window(14), true},
		{"nine users", users(9), `{}`, true},
		{"too many quiet windows", users(2), window(15), false},
		{"unreadable limit", users(2), `{"sections":{"playtimeLimit":{"enabled":true,"limitsMinutes":{"mon":"many"}}}}`, false},
	} {
		p := classicArchive(t, map[string]string{configEntry: `{"mupibox":{}}`, newLibrary: `[]`, usersRoot + "users.json": test.users, usersRoot + "u1/config.json": test.config})
		if err := p.ValidateOfflineSettings(filepath.Join(t.TempDir(), "check.db")); (err == nil) != test.ok {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}

// A PIN cannot be converted: nobody may switch on the display without one.
func TestOfflineUserPINKeepsSwitchingOff(t *testing.T) {
	files := sharedBox()
	files[usersRoot+"users.json"] = strings.Replace(files[usersRoot+"users.json"], `"name":"Box"`, `"name":"Box","pin":"scrypt$secret"`, 1)
	p := classicArchive(t, files)
	if p.touchSwitch != "off" {
		t.Errorf("switching %q", p.touchSwitch)
	}
	report, err := json.Marshal(p.Report)
	if err != nil || strings.Contains(string(report), "secret") {
		t.Errorf("report %s %v", report, err)
	}
}

func TestOfflineProviderReferences(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	files := map[string]string{configEntry: `{"mupibox":{}}`, newLibrary: `[
 {"type":"audible","audibleKind":"book","id":"B012345678","title":"Book"},
 {"type":"tidal","tidalKind":"album","id":"1234","title":"Album"},
 {"type":"jellyfin","jellyfinKind":"album","id":"0123456789abcdef0123456789abcdef","title":"JF"}
 ]`}
	for name, data := range files {
		f, e := w.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(data)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	p, e := Read(z)
	if e != nil || p.Report.Converted != 3 {
		t.Fatalf("plan: %+v %v", p.Report, e)
	}
	db := filepath.Join(t.TempDir(), "target.db")
	if e = p.ApplyOffline(t.TempDir(), db, t.TempDir()); e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	nav, e := s.LoadNavigation()
	if e != nil || len(nav.Categories) != 1 || len(nav.Categories[0].Rows) != 3 {
		t.Fatalf("navigation: %+v %v", nav, e)
	}
	ext, e := s.ListAllExternalContentItems()
	if e != nil || len(ext) != 1 || ext[0].Provider != "jellyfin" {
		t.Fatalf("external: %+v %v", ext, e)
	}
	settings, _, e := s.LoadBoxSettings()
	if e != nil || settings.Providers.TIDAL.Enabled || settings.Providers.Jellyfin.Enabled || settings.Providers.Audible.Enabled {
		t.Fatal("provider must require explicit login/configuration")
	}
}
