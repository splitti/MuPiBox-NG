package classicmigration

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

type DeferredResult struct {
	Imported   int `json:"imported"`
	Unresolved int `json:"unresolved"`
	Conflicts  int `json:"existing_progress"`
}

// ResolveSpotifyReport runs only on a stopped NG database, after the operator
// confirms the Classic user and its Spotify account and loads album metadata.
// The positions belong to the account and, on a shared box, to the profile.
// Never overwrite existing playback history or fabricate a track URI.
func ResolveSpotifyReport(s *store.Store, r io.Reader, user, account string) (DeferredResult, error) {
	var result DeferredResult
	if !userID.MatchString(user) || strings.TrimSpace(account) != account || account == "" || len(account) > 256 {
		return result, fmt.Errorf("explicit Classic user and Spotify account required")
	}
	raw, err := io.ReadAll(io.LimitReader(r, 64<<20+1))
	if err != nil {
		return result, err
	}
	if len(raw) > 64<<20 {
		return result, fmt.Errorf("profile report too large")
	}
	var profiles []profileExport
	if err = json.Unmarshal(raw, &profiles); err != nil {
		return result, err
	}
	var selected *profileExport
	for i := range profiles {
		if profiles[i].ClassicID == user {
			if selected != nil {
				return result, fmt.Errorf("duplicate user")
			}
			selected = &profiles[i]
		}
	}
	if selected == nil {
		return result, fmt.Errorf("unknown Classic user")
	}
	if selected.Stored {
		return result, fmt.Errorf("this Classic user was not migrated")
	}
	runtime, err := s.LoadParentalRuntime()
	if err != nil {
		return result, err
	}
	if _, known := runtime.Profiles[selected.NGID]; !known && selected.NGID != "" {
		return result, fmt.Errorf("report does not match this NG database")
	}
	scoped := func(account string) string {
		return store.ProfileProgressAccount(selected.NGID, "spotify", account)
	}
	settings, ok, err := s.LoadBoxSettings()
	if err != nil {
		return result, err
	}
	if ok && settings.Player.ResumePositions == "off" {
		return result, fmt.Errorf("resume positions disabled")
	}
	history, err := s.ListListeningHistoryForProfile(selected.NGID)
	if err != nil {
		return result, err
	}
	seenMedia, seenContext := map[string]bool{}, map[string]bool{}
	for _, h := range history {
		if h.Provider == "spotify" && (h.AccountID == account || h.AccountID == "") {
			seenMedia[h.MediaID] = true
			seenContext[h.ContextID] = true
		}
	}
	records := append([]map[string]any(nil), selected.Pending...)
	sortResume(records)
	// Newest checkpoint wins for a context within this one source profile.
	for i := len(records) - 1; i >= 0; i-- {
		m := records[i]
		album := val(m, "id")
		if val(m, "type") != "spotify" || !spotifyID.MatchString(album) || val(m, "playlistid") != "" || val(m, "showid") != "" || val(m, "audiobookid") != "" {
			result.Unresolved++
			continue
		}
		contextID := "spotify:album:" + album
		if seenContext[contextID] {
			result.Conflicts++
			continue
		}
		n, nok := bounded(m, "resumespotifytrack_number", 1, 1000)
		position, pok := bounded(m, "resumespotifyprogress_ms", 0, 2147483647)
		duration, dok := bounded(m, "resumespotifyduration_ms", 1, 2147483647)
		if !nok || !pok || !dok || position >= duration {
			result.Unresolved++
			continue
		}
		data, found, stale, err := s.GetSpotifyCache("album-tracks", album)
		if err != nil {
			return result, err
		}
		if !found || stale {
			result.Unresolved++
			continue
		}
		var tracks []spotify.CatalogTrack
		if json.Unmarshal([]byte(data), &tracks) != nil {
			result.Unresolved++
			continue
		}
		index, matches := -1, 0
		for i, t := range tracks {
			diff := t.DurationMS - int64(duration)
			if diff < 0 {
				diff = -diff
			}
			if t.TrackNumber == n && diff <= 1500 && t.DurationMS > int64(position) && spotifyID.MatchString(t.ID) {
				matches++
				index = i
			}
		}
		if matches != 1 {
			result.Unresolved++
			continue
		}
		t := tracks[index]
		uri := "spotify:track:" + t.ID
		if seenMedia[uri] {
			result.Conflicts++
			continue
		}
		if _, found, err = s.LoadProgress("spotify", scoped(account), uri); err != nil {
			return result, err
		} else if found {
			result.Conflicts++
			continue
		}
		if _, found, err = s.LoadProgress("spotify", scoped(""), uri); err != nil {
			return result, err
		} else if found {
			result.Conflicts++
			continue
		}
		if err = s.SaveProgress(store.Progress{Provider: "spotify", AccountID: scoped(account), MediaID: uri, ContextID: contextID, ItemIndex: index, PositionMS: int64(position), DurationMS: t.DurationMS, Title: t.Name, ContextTitle: val(m, "title"), UpdatedAt: resumeTime(m)}); err != nil {
			return result, err
		}
		seenMedia[uri] = true
		seenContext[contextID] = true
		result.Imported++
	}
	return result, nil
}

func ResolveSpotifyFile(database, report, user, account string) (DeferredResult, error) {
	var result DeferredResult
	info, err := os.Lstat(database)
	if err != nil || !info.Mode().IsRegular() {
		return result, fmt.Errorf("existing NG database required")
	}
	f, err := os.Open(report)
	if err != nil {
		return result, err
	}
	defer f.Close()
	s, err := store.Open(database)
	if err != nil {
		return result, err
	}
	defer s.Close()
	return ResolveSpotifyReport(s, f, user, account)
}
