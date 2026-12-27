package server

import (
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"

	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func (a *API) localAlbumTapSettings() store.PlayerSettings {
	cfg, _ := a.currentSettings()
	return cfg.Player
}

// Keep the playback target for RFID/favorites/other explicit play actions;
// the primary UI action is browse when the rule is enabled.
func localAlbumBrowseTarget(cfg store.PlayerSettings, t *PlaybackTarget) *ContentBrowseTarget {
	if t == nil || t.Type != "local-folder" || (t.Provider != "local-library" && t.Provider != "nas-library" && t.Provider != usbProvider) || !cfg.LocalAlbumList(t.ID) {
		return nil
	}
	return &ContentBrowseTarget{Provider: t.Provider, Type: "album-tracks", ID: t.ID}
}

func applyLocalAlbumHome(cfg store.PlayerSettings, item *HomeItem) {
	if item.PlaybackTarget == nil || item.PlaybackTarget.Type != "local-folder" || item.ResumeTarget != nil {
		return
	}
	if item.BrowseTarget != nil && item.BrowseTarget.Type == "album-tracks" {
		item.BrowseTarget = nil
		item.Capabilities.CanBrowse = false
	}
	if item.Kind != "local-folder" && item.Kind != "" {
		return
	}
	if t := localAlbumBrowseTarget(cfg, item.PlaybackTarget); t != nil {
		item.BrowseTarget = t
		item.Capabilities.CanBrowse = true
	}
}

func applyLocalAlbumChild(cfg store.PlayerSettings, item *ProviderContentItem) {
	if item.Type != "local-folder" {
		return
	}
	if t := localAlbumBrowseTarget(cfg, item.PlaybackTarget); t != nil {
		item.BrowseTarget = t
		item.Capabilities.CanBrowse = true
	}
}

func (a *API) folderForTrackList(provider, id string) (library.Folder, error) {
	lib := a.librarySnapshot()
	if lib == nil {
		return library.Folder{}, fmt.Errorf("library unavailable")
	}
	folder, ok := lib.Folder(id)
	if !ok || len(folder.Tracks) == 0 || folder.Kind != "" {
		return library.Folder{}, fmt.Errorf("album not found")
	}
	actual := "local-library"
	if folder.Tracks[0].Provider == "nas" {
		actual = "nas-library"
	} else if isUSBSource(folder.Source) {
		actual = usbProvider
	}
	if provider != actual {
		return library.Folder{}, fmt.Errorf("album provider mismatch")
	}
	return folder, nil
}

func (a *API) localAlbumTracks(target ContentBrowseTarget) (ProviderContentResponse, error) {
	resp := ProviderContentResponse{ParentProvider: target.Provider, ParentType: target.Type, ParentID: target.ID, Complete: true, Items: []ProviderContentItem{}}
	folder, err := a.folderForTrackList(target.Provider, target.ID)
	if err != nil {
		return resp, err
	}
	resp.Title, resp.Artwork = folder.Name, folder.Cover
	resumeID := ""
	if a.Store != nil {
		first := folder.Tracks[0]
		provider := first.Provider
		if provider == "" {
			provider = "local"
		}
		if id, found, err := a.Store.LatestFolderProgressMediaID(provider, store.ProfileProgressAccount(a.activeProgressProfile(), provider, first.AccountID), folder.ID); err == nil && found {
			resumeID = id
		}
	}
	for i, track := range folder.Tracks {
		item := providerContentBase(target.Provider, "local-track", track.ID, folder.ID, track.Title, fmt.Sprintf("%d / %d", i+1, len(folder.Tracks)), folder.Cover, "", 0, MediaCapabilities{CanPlay: true, HasArtwork: true}, "", "")
		item.ResumeHere = track.ID == resumeID
		item.OfflineAvailable = target.Provider == "local-library"
		item.PlaybackTarget = &PlaybackTarget{Provider: target.Provider, Type: "local-track", ID: folder.ID, TrackID: track.ID, Name: track.Title, Cover: folder.Cover, FolderQueue: true}
		resp.Items = append(resp.Items, item)
	}
	resp.Total = len(resp.Items)
	return resp, nil
}

func (a *API) playFolderTrack(t PlaybackTarget) error {
	folder, err := a.folderForTrackList(t.Provider, t.ID)
	if err != nil {
		return err
	}
	if t.TrackID == "" {
		return fmt.Errorf("missing track identity")
	}
	for i, track := range folder.Tracks {
		if track.ID != t.TrackID {
			continue
		}
		restart := true
		if !t.Restart && a.Store != nil {
			provider := track.Provider
			if provider == "" {
				provider = "local"
			}
			id, found, err := a.Store.LatestFolderProgressMediaID(provider, store.ProfileProgressAccount(a.activeProgressProfile(), provider, track.AccountID), folder.ID)
			if err != nil {
				return fmt.Errorf("lookup folder checkpoint: %w", err)
			}
			if found && id == track.ID {
				restart = false
			}
		}
		if err := a.pauseSpotifyIfPlaying("folder track"); err != nil {
			return err
		}
		return a.Player.Execute(core.Command{Action: "resume", FolderID: folder.ID, ItemIndex: i, ExpectedTrackID: track.ID, ExpectedTrackRevision: track.IndexedRevision, Restart: restart, Cover: folder.Cover})
	}
	return core.ErrLibrarySelectionChanged
}

// Only indexed folder metadata is needed; never expose physical mount paths,
// connection URLs or credentials, and never trigger a NAS scan here.
type localAlbumRuleRow struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Relative   string   `json:"relative"`
	Source     string   `json:"source,omitempty"`
	SourceName string   `json:"source_name,omitempty"`
	SourcePath string   `json:"source_path,omitempty"`
	Albums     []string `json:"albums,omitempty"`
	Count      int      `json:"count"`
}

func localAlbumRuleRows(folders []library.Folder, mounts []store.NASMount) []localAlbumRuleRow {
	byID := make(map[string]store.NASMount, len(mounts))
	for _, m := range mounts {
		byID[m.ID] = m
	}
	out := []localAlbumRuleRow{}
	for _, f := range folders {
		if f.Kind != "" || len(f.Tracks) == 0 {
			continue
		}
		row := localAlbumRuleRow{ID: f.ID, Name: f.Name, Relative: f.Relative, Source: f.Source, Count: len(f.Tracks)}
		root := f.Relative == "." || f.Relative == ""
		if root {
			row.Relative = ""
			row.Name = ""
		}
		if f.Source != "" {
			row.SourceName = "NAS"
			if id, rel, err := store.ParseNASSourceRef(f.Source); err == nil {
				m := byID[id]
				row.SourceName = strings.TrimSpace(m.Name)
				if row.SourceName == "" {
					row.SourceName = strings.TrimSpace(m.Share)
				}
				if row.SourceName == "" {
					row.SourceName = id
				}
				row.SourcePath = rel
				if root {
					row.Name = row.SourceName
					if rel != "" {
						row.Name = path.Base(rel)
					}
				}
			}
		}
		seen := map[string]bool{}
		for _, tr := range f.Tracks {
			album := strings.TrimSpace(tr.Metadata.Album)
			if album != "" && !seen[album] {
				seen[album] = true
				row.Albums = append(row.Albums, album)
			}
		}
		sort.Strings(row.Albums)
		if root && row.Name == "" && len(row.Albums) == 1 {
			row.Name = row.Albums[0]
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Name != b.Name {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		return a.ID < b.ID
	})
	return out
}

func (a *API) serveLocalAlbumRules(w http.ResponseWriter, r *http.Request) {
	lib := a.librarySnapshot()
	if lib == nil {
		problem(w, http.StatusServiceUnavailable, fmt.Errorf("library unavailable"))
		return
	}
	var mounts []store.NASMount
	if a.Store != nil {
		var err error
		mounts, err = a.Store.LoadNASMounts()
		if err != nil {
			problem(w, http.StatusInternalServerError, fmt.Errorf("NAS configuration unavailable"))
			return
		}
	}
	jsonResponse(w, http.StatusOK, localAlbumRuleRows(lib.Folders, mounts))
}
