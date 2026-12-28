package classicmigration

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"mupibox/internal/store"
)

const usersRoot = "home/dietpi/.mupibox/data/users/"

// The administration assigns at most this many media rows to a profile.
const maxAssignedRows = store.MaxProfileRows

var userID = regexp.MustCompile("^[a-z0-9]{2,12}$")

type classicUser struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	PIN   string `json:"pin"`
	Color string `json:"color"`
	GPIO  any    `json:"gpio"`
}
type userPlan struct {
	classicUser
	current bool
	// stored marks a user who is switched off in Classic: exported only.
	stored  bool
	allow   allowlist
	rules   map[string]any // the user's settings in the shape of the box configuration
	resume  []map[string]any
	library *zip.File
	config  *zip.File
}

// profileID is the NG profile of the user, "" for the box itself.
func (p Plan) profileID(u userPlan) string {
	switch {
	case p.family == nil:
		return ""
	case u.ID == "box": // reserved in NG
		return "classic-box"
	}
	return u.ID
}

func (p *Plan) readUsers(entries map[string]*zip.File, lib *zip.File, active []map[string]any, local []string) error {
	resumeFile := entries[path.Join(path.Dir(lib.Name), "resume.json")]
	if resumeFile == nil {
		resumeFile = entries[path.Join(path.Dir(newLibrary), "resume.json")]
	}
	readResume := func(f *zip.File) []map[string]any {
		if f == nil {
			return nil
		}
		var data []map[string]any
		if readJSON(f, &data) != nil {
			p.Report.Skipped["resume_invalid_file"]++
			return nil
		}
		if len(data) > 1000 {
			p.Report.Skipped["resume_over_limit"] += len(data) - 1000
			data = data[:1000]
		}
		return data
	}
	delete(p.Report.Skipped, "resume_files") // counted as resume entries instead
	p.Report.Profiles = 1
	f := entries[usersRoot+"users.json"]
	if f == nil {
		p.users = []userPlan{{classicUser: classicUser{ID: "main", Name: "Standard"}, current: true, rules: p.config, resume: readResume(resumeFile), library: lib}}
		p.Report.ResumeEntries = len(p.users[0].resume)
		p.noteRules(p.users[0])
		return nil
	}
	var raw struct {
		Version    int           `json:"version"`
		Enabled    bool          `json:"enabled"`
		Current    string        `json:"current"`
		SwitchMode string        `json:"switchMode"`
		Users      []classicUser `json:"users"`
		Switching  any           `json:"switching"`
	}
	if err := readJSON(f, &raw); err != nil {
		return err
	}
	if raw.Version != 1 || len(raw.Users) == 0 || len(raw.Users) > 9 || raw.Switching != nil {
		return fmt.Errorf("invalid or interrupted Classic user switch; finish it on Classic first")
	}
	// Classic ignores the other users unless "several users" is switched on.
	shared := raw.Enabled && len(raw.Users) > 1
	seen := map[string]bool{}
	found, pins := false, false
	var libraries [][]map[string]any
	for _, u := range raw.Users {
		if !userID.MatchString(u.ID) || strings.TrimSpace(u.Name) == "" || utf8.RuneCountInString(u.Name) > 64 || strings.ContainsRune(u.Name, 0) || seen[u.ID] {
			return fmt.Errorf("invalid Classic user identity")
		}
		seen[u.ID] = true
		pins = pins || u.PIN != ""
		up := userPlan{classicUser: u, current: u.ID == raw.Current, rules: p.config}
		data := active
		if up.current {
			found = true
			up.library = lib
			up.resume = readResume(resumeFile)
		} else {
			data = nil
			up.stored = !shared
			up.library = entries[usersRoot+u.ID+"/library/data.json"]
			up.resume = readResume(entries[usersRoot+u.ID+"/library/resume.json"])
			up.config = entries[usersRoot+u.ID+"/config.json"]
			if up.library != nil {
				if err := readJSON(up.library, &data); err != nil || data == nil {
					return fmt.Errorf("invalid inactive Classic library")
				}
			}
			// Without a kept part Classic goes on with the settings in place.
			if up.config != nil {
				var part map[string]any
				if err := readJSON(up.config, &part); err != nil || part == nil {
					return fmt.Errorf("invalid inactive Classic user settings")
				}
				up.rules = map[string]any{"mupibox": object(part, "mupibox"), "photos": object(part, "photos")}
				for k, v := range object(part, "sections") {
					up.rules[k] = v
				}
			}
		}
		if !up.stored {
			p.Report.ResumeEntries += len(up.resume)
			p.noteRules(up)
		}
		p.users = append(p.users, up)
		libraries = append(libraries, data)
	}
	if !found {
		return fmt.Errorf("Classic current user missing")
	}
	if !shared {
		if len(p.users) > 1 {
			p.note("Several users are switched off in Classic: only the current one is migrated, the others are kept in the private export")
		}
		return nil
	}

	p.Report.Profiles = len(p.users)
	p.Report.OtherUsers = map[string]int{}
	p.family = &content{}
	for _, current := range []bool{true, false} { // the current user's order comes first
		for i := range p.users {
			u := &p.users[i]
			if u.current != current {
				continue
			}
			if current {
				u.allow, _ = p.family.add(libraries[i], "", "", local, map[string]int{}) // already reported
			} else {
				var n int
				u.allow, n = p.family.add(libraries[i], u.ID, u.Name, local, p.Report.OtherUsers)
				p.Report.OtherUsers["converted"] += n
			}
		}
	}
	// Every child keeps its own number of offline episodes.
	for _, c := range p.family.Navigation.Categories {
		for i := range c.Rows {
			c.Rows[i].OfflineCacheMode = ""
		}
	}
	for _, top := range local { // the same files for every Classic user
		p.family.addLocalRow(top)
		for i := range p.users {
			p.users[i].allow.row(localRow(top))
		}
	}
	for _, u := range p.users {
		if len(u.allow.rows) > maxAssignedRows {
			p.note("User %s has %d media rows; the NG administration can only save up to %d per profile, group them before editing this profile", u.ID, len(u.allow.rows), maxAssignedRows)
		}
	}
	p.touchSwitch = "tap"
	switch {
	case pins:
		p.touchSwitch = "off"
		p.note("Profile PINs cannot be read back: set new ones, then allow changing the profile on the display. Until then it is only possible in the administration")
	case raw.SwitchMode == "hold":
		p.touchSwitch = "hold"
	case raw.SwitchMode == "app":
		p.touchSwitch = "off"
	}
	p.note("Every Classic user becomes an NG profile that sees only their own library; USB media stay hidden from such profiles unless allowed in the administration")
	p.note("NG has one maximum volume for the whole box: the lowest of all Classic users is used")
	return nil
}

func (p *Plan) note(format string, args ...any) {
	p.Report.Manual = append(p.Report.Manual, fmt.Sprintf(format, args...))
}

// noteRules reports settings of one user that NG cannot take over as they are.
func (p *Plan) noteRules(u userPlan) {
	if n := dayStart(u.rules); n > 0 && len(p.users) > 1 {
		p.note("User %s: the play time starts anew at %d:00; NG has one hour for the whole box and takes it over only if all users have the same", u.ID, n)
	}
	limit := object(u.rules, "playtimeLimit")
	if limits, blocked, err := dailyLimits(u.rules); err == nil && limits != nil {
		if blocked > 0 {
			p.note("User %s: weekdays without any play time (%d) get 1 minute, the lowest limit in NG", u.ID, blocked)
		}
	}
	if tiles, _ := limit["tileLimits"].([]any); len(tiles) > 0 {
		p.note("User %s: %d time limits for single tiles must be set again", u.ID, len(tiles))
	}
	if enabled(object(u.rules, "photos"), "limitEnabled") {
		p.note("User %s: the photo time limit must be set again", u.ID)
	}
	if len(object(u.rules, "spotify_sync")) > 0 {
		p.note("User %s: Spotify subscriptions must be set up again", u.ID)
	}
	if u.GPIO != nil {
		p.note("User %s: the button for this user is not migrated", u.ID)
	}
}

// profileName fits a Classic name into NG's rules: one line, at most 40
// characters, unique without regard to case, and not the reserved "box".
func profileName(name string, used map[string]bool) string {
	runes := []rune(strings.Join(strings.Fields(name), " "))
	base := strings.TrimSpace(string(runes[:min(len(runes), 36)]))
	if len(runes) <= 40 {
		base = string(runes)
	}
	name = base
	for n := 2; used[strings.ToLower(name)] || strings.EqualFold(name, "box"); n++ {
		short := []rune(base)
		name = fmt.Sprintf("%s %d", strings.TrimSpace(string(short[:min(len(short), 36)])), n)
	}
	used[strings.ToLower(name)] = true
	return name
}

// profiles converts the users of a shared Classic box. It changes nothing, so
// the check before the installation refuses what could not be applied later.
func (p Plan) profiles() (map[string]store.ParentalProfile, error) {
	if p.family == nil {
		return nil, nil
	}
	if len(p.users) > store.MaxParentalProfiles {
		return nil, fmt.Errorf("NG supports %d profiles, Classic has %d users: remove a user on Classic first", store.MaxParentalProfiles, len(p.users))
	}
	if err := store.ValidateNavigation(p.family.Navigation); err != nil {
		return nil, err
	}
	result, used := map[string]store.ParentalProfile{}, map[string]bool{}
	for _, u := range p.users {
		limits, _, err := dailyLimits(u.rules)
		if err != nil {
			return nil, fmt.Errorf("user %s: %w", u.ID, err)
		}
		quiet, err := quietWindows(u.rules)
		if err != nil {
			return nil, fmt.Errorf("user %s: %w", u.ID, err)
		}
		profile := store.NormalizeParentalProfile(store.ParentalProfile{
			Name:              profileName(u.Name, used),
			LibraryRestricted: true, LibraryRows: u.allow.rows,
			SpotifyRestricted: true, SpotifyItems: u.allow.spotify,
			QuietWindows: quiet,
		})
		if limits != nil {
			profile.ListeningLimits = limits
		}
		if err := profile.Validate(); err != nil {
			return nil, fmt.Errorf("user %s: %w", u.ID, err)
		}
		result[p.profileID(u)] = profile
	}
	return result, nil
}

// A private recovery export preserves each user's library, settings and the
// resume entries NG could not take over.
type profileExport struct {
	ClassicID string           `json:"classic_id"`
	NGID      string           `json:"ng_id"` // empty: the box without a profile
	Name      string           `json:"name"`
	Current   bool             `json:"current"`
	Stored    bool             `json:"not_migrated,omitempty"`
	Pending   []map[string]any `json:"pending_resume,omitempty"`
	Imported  int              `json:"imported_local_resume"`
}

func (p Plan) applyProfiles(s *store.Store, mediaRoot string) ([]profileExport, error) {
	profiles, err := p.profiles()
	if err != nil {
		return nil, err
	}
	if len(profiles) > 0 {
		runtime, err := s.LoadParentalRuntime()
		if err != nil {
			return nil, err
		}
		if len(runtime.Profiles) > 0 {
			return nil, errors.New("the NG database already has profiles")
		}
		runtime.Profiles, runtime.TouchProfileSwitch = profiles, p.touchSwitch
		for _, u := range p.users {
			if u.current {
				runtime.ActiveProfile = p.profileID(u)
			}
		}
		libs := store.ChildLibraries{Children: map[string]store.ChildLibrary{}}
		for _, u := range p.users {
			lib := store.ChildLibrary{Own: true, Podcasts: u.allow.podcasts}
			if slices.Contains(store.ProfileColors, u.Color) {
				lib.Color = u.Color
			}
			libs.Children[p.profileID(u)] = lib
		}
		if err = s.SaveProfilesAndLibraries(runtime, libs); err != nil {
			return nil, err
		}
	}
	settings, _, err := s.LoadBoxSettings()
	if err != nil {
		return nil, err
	}
	var result []profileExport
	durations := map[string]int64{}
	trackLists := p.resumeTrackLists()
	for _, u := range p.users {
		id := p.profileID(u)
		r := profileExport{ClassicID: u.ID, NGID: id, Name: u.Name, Current: u.current, Stored: u.stored}
		// Preserve chronological ordering so history limits retain the most recent records.
		records := append([]map[string]any(nil), u.resume...)
		sortResume(records)
		for _, record := range records {
			progress, ok := store.Progress{}, false
			if !u.stored && settings.Player.ResumePositions != "off" { // else the store drops the position
				progress, ok = p.localResume(record, mediaRoot, trackLists, durations)
			}
			if !ok {
				r.Pending = append(r.Pending, record)
				continue
			}
			progress.AccountID = store.ProfileProgressAccount(id, progress.Provider, "")
			if err := s.SaveProgress(progress); err != nil {
				return nil, err
			}
			r.Imported++
		}
		result = append(result, r)
	}
	return result, nil
}

func resumeTime(m map[string]any) time.Time {
	if n, ok := m["lastPlayedAt"].(float64); ok && n > 0 && n < 4102444800000 {
		return time.UnixMilli(int64(n))
	}
	return time.Time{}
}

// ExportProfiles keeps every user's original library and settings and the
// mapping to the NG profiles in the root-only external recovery directory.
func (p Plan) ExportProfiles(database, destination string) error {
	info, err := os.Lstat(destination)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("profile export requires a private directory")
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(database), "classic-profile-migration.json"))
	if err != nil {
		return err
	}
	var reports []profileExport
	if err = json.Unmarshal(raw, &reports); err != nil {
		return err
	}
	for i, u := range p.users {
		if i >= len(reports) || reports[i].ClassicID != u.ID {
			return fmt.Errorf("profile export identity mismatch")
		}
		dir := filepath.Join(destination, u.ID)
		if err = os.Mkdir(dir, 0700); err != nil {
			return err
		}
		for name, entry := range map[string]*zip.File{"classic-library.json": u.library, "classic-config.json": u.config} {
			if entry == nil {
				continue
			}
			var v any
			if err = readJSON(entry, &v); err != nil {
				return err
			}
			data, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				return err
			}
			if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				return err
			}
		}
	}
	return os.WriteFile(filepath.Join(destination, "profile-mapping.json"), raw, 0600)
}
