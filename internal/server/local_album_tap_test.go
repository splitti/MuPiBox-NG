package server

import (
	"context"
	"encoding/json"
	"fmt"
	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalAlbumTrackListAndResume(t *testing.T) {
	api, _ := localBrowseFixture(t)
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api.Store = db
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	cfg.Player.LocalAlbumTapMode = "list"
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	folder := api.Library.Folders[0]
	if len(folder.Tracks) < 2 {
		folder = api.Library.Folders[1]
	}
	if len(folder.Tracks) < 2 {
		t.Fatal("fixture missing album")
	}
	p, err := core.New(api.Library, &audio.Simulated{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	api.Player = p
	p.SetProgressRepository(db)
	if err := db.PutProgress("local", "", folder.Tracks[1].ID, 16000, 60000, folder.ID, 1, false); err != nil {
		t.Fatal(err)
	}
	home := api.homeItemsForRow(HomeRowConfig{Provider: "local-library", SourceType: "path", SourceRef: folder.Relative})
	if len(home) != 1 || home[0].BrowseTarget == nil || home[0].BrowseTarget.Type != "album-tracks" || home[0].PlaybackTarget == nil {
		t.Fatalf("home target: %+v", home)
	}
	resp, err := api.browseProviderContent(context.Background(), *home[0].BrowseTarget)
	if err != nil || len(resp.Items) != 2 || resp.Items[0].ResumeHere || !resp.Items[1].ResumeHere {
		t.Fatalf("response %+v, %v", resp, err)
	}
	if resp.Items[0].PlaybackTarget.TrackID != folder.Tracks[0].ID {
		t.Fatal("order changed")
	}
	if err := api.ExecutePlaybackTarget(context.Background(), *resp.Items[1].PlaybackTarget); err != nil {
		t.Fatal(err)
	}
	status := p.Status()
	if status.Index != 1 || len(status.Queue) != 2 || status.Position < 15 {
		t.Fatalf("resume did not restore queue/index/position: %+v", status)
	}
	if err := api.ExecutePlaybackTarget(context.Background(), *resp.Items[0].PlaybackTarget); err != nil {
		t.Fatal(err)
	}
	status = p.Status()
	if status.Index != 0 || len(status.Queue) != 2 || status.Position > 1 {
		t.Fatalf("selected track did not start at beginning: %+v", status)
	}
	bad := *resp.Items[0].PlaybackTarget
	bad.TrackID = "unknown"
	if api.ExecutePlaybackTarget(context.Background(), bad) == nil {
		t.Fatal("unknown track accepted")
	}
	bad = *resp.Items[0].PlaybackTarget
	bad.Provider = "nas-library"
	if api.ExecutePlaybackTarget(context.Background(), bad) == nil {
		t.Fatal("wrong provider accepted")
	}
	cfg.Player.LocalAlbumTapOverrides = map[string]string{folder.ID: "direct"}
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	home = api.homeItemsForRow(HomeRowConfig{Provider: "local-library", SourceType: "path", SourceRef: folder.Relative})
	if home[0].BrowseTarget != nil {
		t.Fatal("per-album direct override ignored")
	}
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/library/album-rules", nil))
	if rec.Code != 200 || strings.Contains(rec.Body.String(), api.Library.Root) || strings.Contains(rec.Body.String(), "\"tracks\"") {
		t.Fatalf("unsafe or excessive inventory: %d %s", rec.Code, rec.Body.String())
	}
	if !json.Valid(rec.Body.Bytes()) {
		t.Fatal("invalid inventory JSON")
	}
}

func TestLocalAlbumNAS136Tracks(t *testing.T) {
	local, nas := t.TempDir(), t.TempDir()
	for i := 1; i <= 136; i++ {
		if err := os.WriteFile(filepath.Join(nas, fmt.Sprintf("%03d.mp3", i)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ref, err := store.NASSourceRef("home", "Hörspiele")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.ScanWithSources(local, []library.SourceRoot{{ID: ref, Root: nas, Provider: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveNASMounts([]store.NASMount{{ID: "home", Name: "NAS", Server: "nas.home", Share: "Music", AuthMode: "guest", Enabled: true, MediaPaths: []string{"Hörspiele"}}}); err != nil {
		t.Fatal(err)
	}
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
	cfg.Player.LocalAlbumTapMode = "list"
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	p, err := core.New(lib, &audio.Simulated{}, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetProgressRepository(db)
	api := &API{Store: db, Library: lib, Player: p}
	home := api.homeItemsForRow(HomeRowConfig{Provider: "nas-library", SourceType: "path", SourceRef: ref})
	if len(home) != 1 || home[0].BrowseTarget == nil || home[0].BrowseTarget.Type != "album-tracks" {
		t.Fatalf("NAS tile: %+v", home)
	}
	folder, ok := lib.Folder(home[0].BrowseTarget.ID)
	if !ok || len(folder.Tracks) != 136 {
		t.Fatal("NAS fixture missing tracks")
	}
	const index = 109
	track := folder.Tracks[index]
	if err := db.PutProgress("nas", track.AccountID, track.ID, 16000, 60000, folder.ID, index, false); err != nil {
		t.Fatal(err)
	}
	resp, err := api.browseProviderContent(context.Background(), *home[0].BrowseTarget)
	if err != nil || len(resp.Items) != 136 || !resp.Items[index].ResumeHere {
		t.Fatalf("NAS list: count=%d err=%v", len(resp.Items), err)
	}
	for i, item := range resp.Items {
		if item.PlaybackTarget.TrackID != folder.Tracks[i].ID || item.ResumeHere != (i == index) {
			t.Fatalf("wrong track %d", i)
		}
	}
	if err := api.ExecutePlaybackTarget(context.Background(), *resp.Items[index].PlaybackTarget); err != nil {
		t.Fatal(err)
	}
	status := p.Status()
	if status.Index != index || len(status.Queue) != 136 || status.Position < 15 {
		t.Fatalf("NAS resume: index=%d queue=%d position=%v", status.Index, len(status.Queue), status.Position)
	}
	cfg.Player.ResumePositions = "off"
	if err := db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	resp, err = api.browseProviderContent(context.Background(), *home[0].BrowseTarget)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range resp.Items {
		if item.ResumeHere {
			t.Fatal("resume disabled but marker shown")
		}
	}
}

func TestLocalAlbumRuleSourceLabels(t *testing.T) {
	refA, _ := store.NASSourceRef("home", "Hörspiele/Die drei Fragezeichen")
	refB, _ := store.NASSourceRef("home", "Hörspiele/TKKG")
	refC, _ := store.NASSourceRef("other", "")
	tracks := []library.Track{{Metadata: library.MediaMetadata{Album: "Albumtitel"}}, {Metadata: library.MediaMetadata{Album: "Albumtitel"}}}
	folders := []library.Folder{{ID: "a", Name: "private-mount-name", Relative: ".", Source: refA, Tracks: tracks}, {ID: "b", Name: "private-mount-name", Relative: ".", Source: refB, Tracks: tracks}, {ID: "c", Name: "private-mount-name", Relative: ".", Source: refC, Tracks: tracks}, {ID: "d", Name: "001", Relative: "Serie/001", Source: refA, Tracks: tracks}, {ID: "e", Name: "private-local-path", Relative: ".", Tracks: tracks}, {ID: "skip", Kind: "playlist", Tracks: tracks}}
	rows := localAlbumRuleRows(folders, []store.NASMount{{ID: "home", Name: "Familien-NAS", Share: "Music", Server: "secret-server", Username: "secret-user"}, {ID: "other", Share: "Kinder"}})
	if len(rows) != 5 {
		t.Fatalf("rows=%+v", rows)
	}
	byID := map[string]localAlbumRuleRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if byID["a"].Name != "Die drei Fragezeichen" || byID["b"].Name != "TKKG" || byID["c"].Name != "Kinder" || byID["a"].SourceName != "Familien-NAS" || byID["d"].Relative != "Serie/001" || byID["e"].Name != "Albumtitel" || len(byID["a"].Albums) != 1 || byID["a"].Count != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	encoded, _ := json.Marshal(rows)
	for _, secret := range []string{"private-mount-name", "private-local-path", "secret-server", "secret-user"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
}
