package server

import (
	"path/filepath"
	"strings"

	"mupibox/internal/library"
)

// mediaSearchScope limits the library search to what the active child profile
// can reach from Home. The library index and the Spotify album cache are
// box-wide; without this filter the search showed media whose rows a parent
// had not assigned to the profile. A nil scope means no profile restriction.
type mediaSearchScope struct {
	libraryRestricted bool
	localAll          bool
	localPaths        []string
	nasSources        map[string]bool
	spotifyArtists    map[string]bool
	hiddenArtists     map[string]bool // set instead where everything else is shown
}

func (a *API) mediaSearchScope() *mediaSearchScope {
	runtime := a.parentalRuntimeSnapshot()
	view := a.childView(runtime, runtime.ActiveProfile)
	if view == nil {
		return nil
	}
	profile, _ := runtime.CurrentProfile()
	if !profile.LibraryRestricted && !profile.SpotifyRestricted {
		scope := &mediaSearchScope{hiddenArtists: map[string]bool{}}
		for id := range view.hiddenItems {
			if artist, ok := strings.CutPrefix(id, "spotify-artist-"); ok {
				scope.hiddenArtists[artist] = true
			}
		}
		return scope
	}
	scope := &mediaSearchScope{
		libraryRestricted: profile.LibraryRestricted,
		nasSources:        map[string]bool{},
		spotifyArtists:    map[string]bool{},
	}
	for _, category := range profileHomeConfig(a.currentHomeConfig(), view).Categories {
		for _, row := range category.Rows {
			switch row.Provider {
			case "local-library":
				path := ""
				if row.SourceType == "path" {
					path = cleanLocalRowPath(row.SourceRef)
				}
				if path == "" {
					scope.localAll = true
				} else {
					scope.localPaths = append(scope.localPaths, path)
				}
			case "nas-library":
				for _, folder := range a.nasSourceFolders(row.SourceRef) {
					scope.nasSources[folder.Source] = true
				}
			case "spotify":
				if a.Store == nil {
					continue
				}
				items, err := a.Store.ListSpotifyContentItems(row.ID)
				if err != nil {
					continue
				}
				for _, item := range items {
					if item.ProviderType == "artist" && profileSpotifyItemAllowed(row, item.ID) {
						scope.spotifyArtists[item.ProviderID] = true
					}
				}
			}
		}
	}
	return scope
}

func (s *mediaSearchScope) allowsLocalPath(relative string) bool {
	if s == nil || !s.libraryRestricted || s.localAll {
		return true
	}
	relative = filepath.ToSlash(relative)
	for _, path := range s.localPaths {
		if relative == path || strings.HasPrefix(relative, path+"/") {
			return true
		}
	}
	return false
}

func (s *mediaSearchScope) allowsNASSource(source string) bool {
	return s == nil || !s.libraryRestricted || s.nasSources[source]
}

func (s *mediaSearchScope) allowsSpotifyArtist(id string) bool {
	if s == nil {
		return true
	}
	if s.hiddenArtists != nil {
		return !s.hiddenArtists[id]
	}
	return s.spotifyArtists[id]
}

// allowsLocalItem judges one hit of localLibrarySearch. Artists and series are
// box-wide virtual collections, so they need the whole local library. An album
// may combine tracks of several folders; every track has to be allowed.
func (s *mediaSearchScope) allowsLocalItem(lib *library.Library, item ProviderContentItem) bool {
	if s == nil || !s.libraryRestricted || s.localAll {
		return true
	}
	if item.PlaybackTarget == nil {
		return false
	}
	folder, ok := lib.Folder(item.PlaybackTarget.ID)
	if !ok {
		return false
	}
	if folder.Kind == "" && folder.Source == "" && folder.Relative != "" {
		return s.allowsLocalPath(folder.Relative)
	}
	for _, track := range folder.Tracks {
		relative, err := filepath.Rel(lib.Root, track.Path)
		if err != nil || !s.allowsLocalPath(relative) {
			return false
		}
	}
	return len(folder.Tracks) > 0
}
