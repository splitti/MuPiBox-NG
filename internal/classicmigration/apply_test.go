package classicmigration

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

func offlinePlan(t *testing.T) Plan {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, v := range map[string]string{
		configEntry: `{"mupibox":{"maxVolume":"100"}}`,
		newLibrary:  `[{"type":"radio","category":"other","id":"https://radio.example/stream","title":"Test"}]`,
		"home/dietpi/MuPiBox/media/music/Album/01.mp3": "sample",
	} {
		f, e := w.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(v)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	p, e := Read(z)
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestOfflineApply(t *testing.T) {
	p := offlinePlan(t)
	dir := t.TempDir()
	media := filepath.Join(dir, "music")
	if err := os.Mkdir(media, 0700); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(dir, "target.db")
	s, err := store.Open(database)
	if err != nil {
		t.Fatal(err)
	}
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, UISize: "normal"}, Theme: "modern-dark"}
	if err = s.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err = p.ApplyOffline(t.TempDir(), database, media); err != nil {
		t.Fatal(err)
	}
	s, err = store.Open(database)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nav, err := s.LoadNavigation()
	if err != nil || len(nav.Categories) != 2 {
		t.Fatalf("nav: %+v %v", nav, err)
	}
	got, _, err := s.LoadBoxSettings()
	if err != nil || got.Audio.MaxVolume != 100 || got.Display.Brightness != 80 {
		t.Fatalf("settings: %+v %v", got, err)
	}
	content, err := os.ReadFile(filepath.Join(media, "music", "Album", "01.mp3"))
	if err != nil || string(content) != "sample" {
		t.Fatalf("media: %s %v", content, err)
	}
	if err = p.ApplyOffline(t.TempDir(), database, media); err == nil {
		t.Fatal("existing media must not be overwritten")
	}
}

func TestOfflineApplyRejectsSymlinkEscape(t *testing.T) {
	p := offlinePlan(t)
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "music")); err != nil {
		t.Fatal(err)
	}
	if err := p.ApplyOffline(t.TempDir(), filepath.Join(t.TempDir(), "target.db"), dir); err == nil {
		t.Fatal("expected escape rejection")
	}
	if _, err := os.Stat(filepath.Join(outside, "Album", "01.mp3")); !os.IsNotExist(err) {
		t.Fatal("outside path modified")
	}
}

func TestOfflineEmptyLibraryAndParentalSettings(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, v := range map[string]string{
		configEntry: `{"mupibox":{"maxVolume":"45","startVolume":"70","ttsLanguage":"de"},"timeout":{"idlePiShutdown":"20","idleDisplayOff":"5"},"playtimeLimit":{"enabled":true,"resetHour":4,"graceMode":"album","graceMaxMinutes":40,"limitsMinutes":{"mon":30,"tue":30,"wed":30,"thu":30,"fri":30,"sat":60,"sun":60}},"quietHours":{"enabled":true,"schedule":{"mon":[{"from":"20:00","to":"07:00","label":"Nacht"}]}}}`,
		newLibrary:  `[]`,
	} {
		f, e := w.Create(n)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte(v)); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if e != nil {
		t.Fatal(e)
	}
	p, e := Read(z)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	media := t.TempDir()
	db := filepath.Join(dir, "target.db")
	if e = p.ApplyOffline(t.TempDir(), db, media); e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	got, _, e := s.LoadBoxSettings()
	if e != nil {
		t.Fatal(e)
	}
	if c := got.ParentalControl; c.DayStartHour != 4 || c.LimitEnd != "queue" || c.LimitEndMaxMinutes != 40 || c.QuietEnd != "track" || c.QuietEndMaxMinutes != 15 {
		t.Fatalf("end of the limits: %+v", c)
	}
	if got.Audio.MaxVolume != 45 || got.Audio.StartupVolume != 45 || !got.ParentalControl.DailyLimitsEnabled || got.ParentalControl.DailyLimitsMinutes["mon"] != 30 || len(got.ParentalControl.QuietWindows) != 1 || len(got.Display.IdleStopped) != 2 || got.Display.IdleStopped[1].AfterSeconds != 900 {
		t.Fatalf("incorrect settings conversion")
	}
	if e = p.WriteDatabase(filepath.Join(dir, "work.db"), filepath.Join(dir, "snapshot.db")); e == nil {
		t.Fatal("empty archive must not replace existing NG content in portable mode")
	}
}

func TestOfflineNFC(t *testing.T) {
	p := offlinePlan(t)
	p.tags = []classicTag{{UID: "04A1B2C3", Media: map[string]any{"type": "library", "libraryPath": "music/Album"}}}
	db := filepath.Join(t.TempDir(), "target.db")
	if e := p.ApplyOffline(t.TempDir(), db, t.TempDir()); e != nil {
		t.Fatal(e)
	}
	s, e := store.Open(db)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	bindings, e := s.ListRFIDBindings()
	if e != nil || len(bindings) != 1 || bindings[0].TargetID != localID("music/Album") {
		t.Fatalf("incorrect binding: %+v %v", bindings, e)
	}
}

func TestLimitEndTakesTheStrictestUser(t *testing.T) {
	user := func(hour float64, mode string, minutes float64) userPlan {
		return userPlan{rules: map[string]any{"playtimeLimit": map[string]any{"enabled": true, "resetHour": hour, "graceMode": mode, "graceMaxMinutes": minutes}}}
	}
	var c store.ParentalControlSettings
	Plan{users: []userPlan{user(5, "album", 20), user(5, "track", 60)}}.applyLimitEnd(&c)
	if c.LimitEnd != "track" || c.LimitEndMaxMinutes != 20 || c.DayStartHour != 5 || c.QuietEnd != "" {
		t.Fatalf("%+v", c)
	}
	c = store.ParentalControlSettings{}
	Plan{users: []userPlan{user(5, "stop", 20), user(3, "album", 60)}}.applyLimitEnd(&c)
	if c.LimitEnd != "" || c.DayStartHour != 0 {
		t.Fatalf("%+v", c)
	}
}
