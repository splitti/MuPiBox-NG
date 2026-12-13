package server

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

type smartListeningReport struct {
	mu     sync.Mutex
	days   map[string]map[string]int64
	loaded bool
	dirty  bool
}

func reportTitle(v nowPlayingResponse) string {
	name := firstText(v.Album, v.Title)
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
	if name == "" || v.Provider == "" {
		return ""
	}
	if runes := []rune(name); len(runes) > 100 {
		name = string(runes[:100])
	}
	provider := v.Provider
	if len(provider) > 40 {
		return ""
	}
	return provider + " · " + name
}
func (s *smartListeningReport) load(a *API) {
	if s.loaded {
		return
	}
	s.loaded = true
	s.days = map[string]map[string]int64{}
	if a.Store == nil {
		return
	}
	raw, ok, e := a.Store.LoadSmartListeningReport()
	if e == nil && ok && len(raw) <= 1024*1024 {
		var days map[string]map[string]int64
		if json.Unmarshal([]byte(raw), &days) == nil && days != nil {
			s.days = days
		}
	}
}
func (s *smartListeningReport) trim(now time.Time) {
	cutoff := parentalDayKey(now.AddDate(0, 0, -8))
	today := parentalDayKey(now)
	for day := range s.days {
		if day < cutoff || day > today {
			delete(s.days, day)
			s.dirty = true
		}
	}
}
func (a *API) recordSmartListening(now time.Time, elapsed int64) {
	c, e := a.telegramConfig()
	if e != nil || !c.DetailedReport || elapsed < 1 || elapsed > 10 {
		return
	}
	v := a.nowPlaying()
	if v.State != "playing" {
		return
	}
	title := reportTitle(v)
	if title == "" {
		return
	}
	s := &a.smartListening
	s.mu.Lock()
	defer s.mu.Unlock()
	// Re-read opt-in under lock so disabling cannot race a late recorder.
	c, e = a.telegramConfig()
	if e != nil || !c.DetailedReport {
		return
	}
	s.load(a)
	s.trim(now)
	day := parentalDayKey(now)
	if s.days[day] == nil {
		s.days[day] = map[string]int64{}
	}
	entries := s.days[day]
	if _, exists := entries[title]; !exists && len(entries) >= 49 {
		title = "__other__"
	}
	entries[title] += elapsed
	s.dirty = true
}
func (a *API) flushSmartListening(now time.Time) {
	if a.Store == nil {
		return
	}
	s := &a.smartListening
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := a.telegramConfig()
	if e != nil {
		return
	}
	if !c.DetailedReport {
		if s.loaded && len(s.days) > 0 {
			s.days = map[string]map[string]int64{}
			s.dirty = true
		}
	} else {
		s.load(a)
		s.trim(now)
	}
	if s.dirty {
		if raw, e := json.Marshal(s.days); e == nil && a.Store.SaveSmartListeningReport(string(raw)) == nil {
			s.dirty = false
		}
	}
}
func (a *API) clearSmartListening() error {
	if a.Store == nil {
		return nil
	}
	s := &a.smartListening
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := a.Store.SaveSmartListeningReport("{}"); e != nil {
		return e
	}
	s.days = map[string]map[string]int64{}
	s.loaded = true
	s.dirty = false
	return nil
}
func (a *API) smartListeningSummary(now time.Time, de bool) string {
	c, e := a.telegramConfig()
	if e != nil || !c.DetailedReport {
		return ""
	}
	s := &a.smartListening
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load(a)
	s.trim(now)
	totals := map[string]int64{}
	cutoff := parentalDayKey(now.AddDate(0, 0, -6))
	for day, entries := range s.days {
		if day < cutoff {
			continue
		}
		for title, seconds := range entries {
			if seconds > 0 {
				totals[title] += seconds
			}
		}
	}
	type entry struct {
		title   string
		seconds int64
	}
	rows := []entry{}
	for title, seconds := range totals {
		rows = append(rows, entry{title, seconds})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].seconds == rows[j].seconds {
			return rows[i].title < rows[j].title
		}
		return rows[i].seconds > rows[j].seconds
	})
	if len(rows) == 0 {
		return smartLocalized(de, "No detailed listening data recorded yet.", "Noch keine detaillierten Hörinhalte erfasst.")
	}
	lines := []string{smartLocalized(de, "Most listened to (recorded since opt-in, last 7 days):", "Meistgehörte Inhalte (seit Freigabe erfasst, letzte 7 Tage):")}
	for _, row := range rows[:min(12, len(rows))] {
		label := row.title
		if label == "__other__" {
			label = smartLocalized(de, "Other content", "Weitere Inhalte")
		}
		lines = append(lines, fmt.Sprintf("%s: %d min %02d s", label, row.seconds/60, row.seconds%60))
	}
	return strings.Join(lines, "\n")
}
func (a *API) smartWeeklyReport(now time.Time, de bool) string {
	text := formatSmartParent(a.parentalParentStatusAt(now), de, true)
	if detail := a.smartListeningSummary(now, de); detail != "" {
		if a.parentalHasActiveProfile() {
			text += "\n\n" + smartLocalized(de, "Detailed content (whole box):", "Detaillierte Hörinhalte (gesamte Box):")
		}
		text += "\n\n" + detail
	}
	return text
}
