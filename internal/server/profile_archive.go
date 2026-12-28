package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"mupibox/internal/store"
)

const profileArchiveMaxBytes = 16 << 20

var portableMediaID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,256}$`)
var portableSpotifyURI = regexp.MustCompile(`^spotify:(album|artist|playlist|show|track|episode):[A-Za-z0-9]{1,64}$`)
var portableLocalID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type profileArchive struct {
	Schema      int                      `json:"schema"`
	Profile     store.ParentalProfile    `json:"profile"`
	PINRequired bool                     `json:"pin_required"`
	Data        store.ProfileArchiveData `json:"data"`
	Excluded    int                      `json:"excluded_references"`
	// Library is left out without one of its own: older releases refuse
	// archives with fields they do not know.
	Library *store.ChildLibrary `json:"library,omitempty"`
}
type profileArchiveRestore struct {
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	PIN        string         `json:"pin"`
	MapSpotify bool           `json:"map_spotify"`
	Archive    profileArchive `json:"archive"`
}

func portableFeed(ref string) bool {
	u, err := url.Parse(ref)
	return err == nil && len(ref) <= 2048 && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(ref, "\x00\r\n")
}

// A podcast feed can contain a private path or token. The archive contains
// only its deterministic hash and the destination must already configure
// the same feed. No external URL is supplied by the imported file.
func archiveFeedHash(ref string) string {
	sum := sha256.Sum256([]byte(ref))
	return "feed:" + hex.EncodeToString(sum[:])
}
func (a *API) archiveFeedRef(ref string, export bool) (string, bool) {
	nav, err := a.Store.LoadNavigation()
	if err != nil {
		return "", false
	}
	for _, cat := range nav.Categories {
		for _, row := range cat.Rows {
			if row.Provider != "podcast" || !portableFeed(row.SourceRef) {
				continue
			}
			hash := archiveFeedHash(row.SourceRef)
			if export && row.SourceRef == ref {
				return hash, true
			}
			if !export && hash == ref {
				return row.SourceRef, true
			}
		}
	}
	return "", false
}
func (a *API) archiveSpotifyAccount() string {
	if a.Spotify == nil {
		return ""
	}
	return strings.TrimSpace(a.Spotify.Status().Username)
}
func (a *API) archiveProgressRef(provider string, account, media string, context *string, export, mapSpotify bool) (string, bool) {
	switch provider {
	case "local", "nas":
		if !portableLocalID.MatchString(media) || !portableLocalID.MatchString(*context) {
			return "", false
		}
		lib := a.librarySnapshot()
		if lib == nil {
			return "", false
		}
		folder, ok := lib.Folder(*context)
		if !ok {
			return "", false
		}
		for _, track := range folder.Tracks {
			if track.ID == media && track.Provider == provider && track.AccountID == account {
				return account, true
			}
		}
	case "audible", "ard-sounds":
		if account == "" && portableMediaID.MatchString(media) && (*context == "" || portableMediaID.MatchString(*context)) {
			return "", true
		}
	case "spotify":
		if !portableSpotifyURI.MatchString(media) || !portableSpotifyURI.MatchString(*context) {
			return "", false
		}
		current := a.archiveSpotifyAccount()
		if export && current != "" && account == current {
			return "current", true
		}
		if !export && mapSpotify && current != "" && account == "current" {
			return current, true
		}
	case "podcast":
		if account == "" && portableMediaID.MatchString(media) {
			if mapped, ok := a.archiveFeedRef(*context, export); ok {
				*context = mapped
				return "", true
			}
		}
	}
	return "", false
}

// Reconstruct bookmarks from an allowlist of stable targets, never copy a
// serialized command, cover URL, credential, provider cache or stream URL.
func (a *API) archiveFavorite(item HomeItem, export bool) (HomeItem, bool) {
	normalizeHomeItemTargets(&item)
	out := HomeItem{Title: item.Title, Subtitle: item.Subtitle, Provider: item.Provider, Kind: item.Kind}
	if t := item.PlaybackTarget; t != nil {
		next := PlaybackTarget{Provider: t.Provider, Type: t.Type, ID: t.ID}
		switch t.Type {
		case "local-folder", "local-playlist", "local-track":
			if (t.Provider != "local-library" && t.Provider != "nas-library") || !portableLocalID.MatchString(t.ID) {
				return HomeItem{}, false
			}
			lib := a.librarySnapshot()
			if lib == nil {
				return HomeItem{}, false
			}
			f, ok := lib.Folder(t.ID)
			if !ok {
				return HomeItem{}, false
			}
			if t.Type == "local-track" {
				next.TrackID = t.TrackID
				next.FolderQueue = t.FolderQueue
				found := false
				for i, track := range f.Tracks {
					if track.ID == t.TrackID {
						next.ItemIndex = i
						found = true
						break
					}
				}
				if !found {
					return HomeItem{}, false
				}
			} else {
				next.TrackID = ""
				next.ItemIndex = 0
				next.FolderQueue = false
			}
		case "audible-book", "ard-sounds-episode", audiobookshelfTargetType:
			if !portableMediaID.MatchString(t.ID) || !strings.HasPrefix(t.Type, t.Provider+"-") {
				return HomeItem{}, false
			}
			if t.Provider != "audible" && t.Provider != "ard-sounds" && t.Provider != absProvider {
				return HomeItem{}, false
			}
			if t.ContextURI != "" {
				if !portableMediaID.MatchString(t.ContextURI) {
					return HomeItem{}, false
				}
				next.ContextURI = t.ContextURI
			}
		case "spotify-album", "spotify-artist", "spotify-show", "spotify-playlist", "spotify-track", "spotify-episode":
			uri, ok := spotifyURIForTarget(*t)
			if t.Provider != "spotify" || !ok || !portableSpotifyURI.MatchString(uri) || !strings.HasPrefix(uri, "spotify:"+strings.TrimPrefix(t.Type, "spotify-")+":") {
				return HomeItem{}, false
			}
			next.ID = ""
			next.URI = uri
			if t.ContextURI != "" {
				if !portableSpotifyURI.MatchString(t.ContextURI) {
					return HomeItem{}, false
				}
				next.ContextURI = t.ContextURI
			}
		case "podcast-episode", "podcast-feed":
			if t.Provider != "podcast" {
				return HomeItem{}, false
			}
			if t.Type == "podcast-feed" {
				mapped, ok := a.archiveFeedRef(t.ID, export)
				if !ok {
					return HomeItem{}, false
				}
				next.ID = mapped
			} else {
				if !portableMediaID.MatchString(t.ID) {
					return HomeItem{}, false
				}
				mapped, ok := a.archiveFeedRef(t.ContextURI, export)
				if !ok {
					return HomeItem{}, false
				}
				next.ContextURI = mapped
			}
		default:
			return HomeItem{}, false
		}
		out.Provider = next.Provider
		out.Kind = next.Type
		out.PlaybackTarget = &next
	} else if t := item.BrowseTarget; t != nil {
		next := ContentBrowseTarget{Provider: t.Provider, Type: t.Type, ID: t.ID}
		switch t.Provider {
		case "spotify":
			if !portableMediaID.MatchString(t.ID) {
				return HomeItem{}, false
			}
			switch t.Type {
			case "album", "artist", "playlist", "show":
			default:
				return HomeItem{}, false
			}
			if t.URI != "" {
				if !portableSpotifyURI.MatchString(t.URI) {
					return HomeItem{}, false
				}
				next.URI = t.URI
			}
		case "podcast":
			if t.Type != "feed" {
				return HomeItem{}, false
			}
			mapped, ok := a.archiveFeedRef(t.ID, export)
			if !ok {
				return HomeItem{}, false
			}
			next.ID = mapped
		case "ard-sounds":
			if t.Type != "show" || !portableMediaID.MatchString(t.ID) {
				return HomeItem{}, false
			}
		default:
			return HomeItem{}, false
		}
		out.Provider = next.Provider
		out.Kind = next.Provider + "-" + next.Type
		out.BrowseTarget = &next
	} else {
		return HomeItem{}, false
	}
	out.ID = favoriteKey(out)
	out.Capabilities = CapabilitiesForKind(out.Kind)
	cleaned, err := cleanFavorite(out)
	return cleaned, err == nil && favoriteKey(cleaned) != ""
}
func archiveMarkSafe(key string) bool {
	parts := strings.SplitN(key, "|", 3)
	if len(parts) != 3 {
		return false
	}
	return portableMediaID.MatchString(parts[0]) && portableMediaID.MatchString(parts[1]) && (portableMediaID.MatchString(parts[2]) || portableSpotifyURI.MatchString(parts[2]))
}
func (a *API) sanitizeArchiveData(d store.ProfileArchiveData, export, mapSpotify bool) (store.ProfileArchiveData, int, error) {
	out := store.ProfileArchiveData{Overrides: map[string]string{}, Completions: map[string]string{}, Audiobooks: d.Audiobooks}
	excluded := 0
	for _, f := range d.Favorites {
		var item HomeItem
		if json.Unmarshal([]byte(f.ItemJSON), &item) != nil {
			excluded++
			continue
		}
		clean, ok := a.archiveFavorite(item, export)
		if !ok {
			excluded++
			continue
		}
		raw, err := json.Marshal(clean)
		if err != nil {
			return out, 0, err
		}
		out.Favorites = append(out.Favorites, store.ArchiveFavorite{Key: favoriteKey(clean), ItemJSON: string(raw), AddedAt: f.AddedAt})
	}
	for _, v := range d.Progress {
		account, ok := a.archiveProgressRef(v.Provider, v.AccountID, v.MediaID, &v.ContextID, export, mapSpotify)
		if !ok {
			excluded++
			continue
		}
		v.AccountID = account
		v.Cover = ""
		out.Progress = append(out.Progress, v)
	}
	for _, v := range d.History {
		account, ok := a.archiveProgressRef(v.Provider, v.AccountID, v.MediaID, &v.ContextID, export, mapSpotify)
		if !ok {
			excluded++
			continue
		}
		v.AccountID = account
		out.History = append(out.History, v)
	}
	for k, v := range d.Overrides {
		if archiveMarkSafe(k) {
			out.Overrides[k] = v
		} else {
			excluded++
		}
	}
	for k, v := range d.Completions {
		if archiveMarkSafe(k) {
			out.Completions[k] = v
		} else {
			excluded++
		}
	}
	return out, excluded, out.Validate()
}
func validateArchiveProfile(p store.ParentalProfile) error {
	if p.PINHash != "" {
		return errors.New("archive must not contain PIN hash")
	}
	if err := p.Validate(); err != nil {
		return err
	}
	if len(p.LibraryRows) > 100 || len(p.Tiles) > 64 || len(p.QuietWindows) > 64 {
		return errors.New("profile rules exceed limits")
	}
	for _, m := range []map[string]int{p.ListeningExtensions, p.GameExtensions, p.Photos.Extensions} {
		if len(m) > 400 {
			return errors.New("too many budget days")
		}
		for day, n := range m {
			if _, e := time.Parse("2006-01-02", day); e != nil || n < 0 || n > 1440 {
				return errors.New("invalid budget extension")
			}
		}
	}
	for _, m := range []map[string]int64{p.ListeningSeconds, p.GameSeconds, p.Photos.Seconds} {
		if len(m) > 400 {
			return errors.New("too many usage days")
		}
		for day, n := range m {
			if _, e := time.Parse("2006-01-02", day); e != nil || n < 0 || n > 86400 {
				return errors.New("invalid usage data")
			}
		}
	}
	for day, n := range p.Photos.Limits {
		if !store.ValidParentalWeekdays[day] || n < 0 || n > 1440 {
			return errors.New("invalid photo limit")
		}
	}
	if len(p.Photos.Free) > 400 {
		return errors.New("too many photo budget days")
	}
	for day := range p.Photos.Free {
		if _, e := time.Parse("2006-01-02", day); e != nil {
			return errors.New("invalid photo budget day")
		}
	}
	for k, v := range p.Tiles {
		if strings.Contains(v.Ref, "://") {
			return errors.New("profile contains a nonportable URL-based tile rule")
		}
		if k != tileQuotaKey(v.Kind, v.Ref) || v.Minutes < 0 || v.Minutes > 1440 || v.Extension < 0 || v.Extension > 1440 || v.Used < 0 || v.Used > 86400 || len(v.Ref) > 1024 || len(v.Title) > 300 || strings.ContainsAny(v.Ref, "\x00\r\n?#@") {
			return errors.New("non-portable or invalid tile restriction")
		}
		if v.Day != "" {
			if _, e := time.Parse("2006-01-02", v.Day); e != nil {
				return errors.New("invalid tile day")
			}
		}
	}
	return nil
}
func (a *API) exportProfileArchive(id string) (profileArchive, error) {
	a.profileSwitchMu.Lock()
	defer a.profileSwitchMu.Unlock()
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	runtime := a.loadParentalRuntimeLocked()
	p, ok := runtime.Profiles[id]
	if !ok || id == runtime.ActiveProfile {
		return profileArchive{}, errors.New("select an inactive named profile")
	}
	p = store.CloneParentalProfile(p)
	pin := p.PINHash != ""
	p.PINHash = ""
	libs, err := a.childLibraries()
	if err != nil {
		return profileArchive{}, err
	}
	// Entries removed from the box since would keep the archive from being
	// restored.
	stock, err := a.libraryStock()
	if err != nil {
		return profileArchive{}, err
	}
	copied := libs.Clone()
	state := store.ParentalRuntimeState{Profiles: map[string]store.ParentalProfile{id: p}}
	stock.prune(&state, &copied, id)
	p = state.Profiles[id]
	var library *store.ChildLibrary
	if lib := copied.Children[id]; ownLibrary(p, lib) || len(lib.Podcasts) > 0 {
		library = &lib
	}
	if err := validateArchiveProfile(p); err != nil {
		return profileArchive{}, err
	}
	data, err := a.Store.ExportProfileData(id)
	if err != nil {
		return profileArchive{}, err
	}
	safe, excluded, err := a.sanitizeArchiveData(data, true, false)
	return profileArchive{Schema: 1, Profile: p, PINRequired: pin, Data: safe, Excluded: excluded, Library: library}, err
}
func (a *API) restoreProfileArchive(in profileArchiveRestore) (int, error) {
	if in.Archive.Schema != 1 || in.ID == "box" || !store.ValidParentalProfileID(in.ID) || !store.ValidParentalProfileName(in.Name) {
		return 0, errors.New("invalid profile archive or destination")
	}
	if err := in.Archive.Data.Validate(); err != nil {
		return 0, err
	}
	p := store.CloneParentalProfile(in.Archive.Profile)
	if err := validateArchiveProfile(p); err != nil {
		return 0, err
	}
	if in.Archive.PINRequired || in.PIN != "" {
		if !validProfilePIN(in.PIN) {
			return 0, errors.New("set a new four-digit profile PIN")
		}
		hash, err := hashAdminPassword("profile-pin:" + in.PIN)
		if err != nil {
			return 0, err
		}
		p.PINHash = hash
	}
	p.Name = in.Name
	// A portable backup does not authorize provider-wide writes on another box.
	p.AudibleSharedProgress = false
	a.profileSwitchMu.Lock()
	defer a.profileSwitchMu.Unlock()
	a.photoActivityMu.Lock()
	defer a.photoActivityMu.Unlock()
	a.gameActivityMu.Lock()
	defer a.gameActivityMu.Unlock()
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	runtime := parentalRuntimeClone(a.loadParentalRuntimeLocked())
	if _, exists := runtime.Profiles[in.ID]; exists || len(runtime.Profiles) >= store.MaxParentalProfiles {
		return 0, errors.New("destination exists or profile limit reached")
	}
	for _, v := range runtime.Profiles {
		if strings.EqualFold(v.Name, p.Name) {
			return 0, errors.New("duplicate profile name")
		}
	}
	// Do not silently drop allowlist entries or weaken restrictions on a target.
	if p.LibraryRestricted {
		nav, err := a.Store.LoadNavigation()
		if err != nil {
			return 0, err
		}
		if _, err = validateProfileLibraryRows(nav, p.LibraryRows, nil); err != nil {
			return 0, errors.New("destination library assignments do not match; configure media rows first")
		}
	}
	if p.SpotifyRestricted {
		if _, err := a.validateProfileSpotifyItems(p.SpotifyItems, nil); err != nil {
			return 0, errors.New("destination Spotify assignments do not match; configure catalog first")
		}
	}
	saved, err := a.childLibraries()
	if err != nil {
		return 0, err
	}
	libs := saved.Clone()
	if _, binned := libs.Bin[in.ID]; binned {
		return 0, errors.New("a removed profile with this ID is still in the bin")
	}
	delete(libs.Children, in.ID)
	if in.Archive.Library != nil {
		lib := in.Archive.Library.Clone()
		if err := lib.Validate(); err != nil {
			return 0, err
		}
		stock, err := a.libraryStock()
		if err != nil {
			return 0, err
		}
		for _, key := range lib.Subscriptions {
			if !stock.has("sub:" + key) {
				return 0, errors.New("destination Spotify subscriptions do not match; set them up first")
			}
		}
		for row := range lib.Podcasts {
			if !stock.has("row:" + row) {
				return 0, errors.New("destination podcasts do not match; configure media rows first")
			}
		}
		libs.Children[in.ID] = lib
	}
	safe, excluded, err := a.sanitizeArchiveData(in.Archive.Data, false, in.MapSpotify)
	if err != nil {
		return 0, err
	}
	// Refuse ambiguous partial imports. The archive is unchanged and the
	// administrator can recreate the missing references before retrying.
	if excluded > 0 {
		return excluded, fmt.Errorf("%d media references could not be mapped; no profile restored", excluded)
	}
	runtime.Profiles[in.ID] = p
	if err = a.Store.RestoreProfileData(runtime, in.ID, safe, libs); err != nil {
		return 0, err
	}
	a.childLibs.forget()
	a.parentalRuntime = runtime
	return 0, nil
}
func (a *API) registerProfileArchiveRoutes(mux *http.ServeMux) {
	authorize := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if a.Store == nil || !a.adminAuthenticated(r) {
			problem(w, 401, errors.New("Admin authentication required"))
			return false
		}
		if r.Method == http.MethodPost && !sameOriginBrowserTerminal(r) {
			problem(w, 403, errors.New("same-origin administrator request required"))
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/admin/parental/profiles/{id}/archive", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		v, err := a.exportProfileArchive(r.PathValue("id"))
		if err != nil {
			problem(w, 400, err)
			return
		}
		data, err := json.Marshal(v)
		if err != nil || len(data) > profileArchiveMaxBytes {
			problem(w, 400, errors.New("profile archive exceeds size limit"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", "attachment; filename=mupibox-profile.json")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/admin/parental/profiles/restore", func(w http.ResponseWriter, r *http.Request) {
		if !authorize(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, profileArchiveMaxBytes+4096)
		var in profileArchiveRestore
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
			problem(w, 400, errors.New("invalid profile archive"))
			return
		}
		if _, err := a.restoreProfileArchive(in); err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 201, map[string]any{"id": in.ID, "excluded_references": in.Archive.Excluded})
	})
}
