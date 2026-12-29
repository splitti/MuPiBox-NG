package server

// Bundesliga results for the reviewed football app. Data: OpenLigaDB (ODbL).
// The reading of the match results follows the football extension of the
// Classic MuPiBox (MIT, Copyright MuPiBox.de).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
)

const footballBase = "https://api.openligadb.de"
const footballMaxBody = 1 << 20

var footballLeagues = map[string]string{"bl1": "1. Bundesliga", "bl2": "2. Bundesliga", "bl3": "3. Liga"}
var footballHTTP = fixedHostClient(6*time.Second, "api.openligadb.de")

type footballSettings struct {
	Enabled bool   `json:"enabled"`
	League  string `json:"league"`
	Team    string `json:"team"`
}
type footballMatch struct {
	Home      string `json:"home"`
	Away      string `json:"away"`
	Kickoff   string `json:"kickoff"`
	State     string `json:"state"` // scheduled, live or finished
	HomeGoals *int   `json:"home_goals"`
	AwayGoals *int   `json:"away_goals"`
}
type footballRow struct {
	Place  int    `json:"place"`
	Team   string `json:"team"`
	Played int    `json:"played"`
	Won    int    `json:"won"`
	Draw   int    `json:"draw"`
	Lost   int    `json:"lost"`
	Diff   int    `json:"diff"`
	Points int    `json:"points"`
}
type footballResult struct {
	League   string          `json:"league"`
	Name     string          `json:"name"`
	Team     string          `json:"team"`
	Matchday string          `json:"matchday"`
	Updated  time.Time       `json:"updated"`
	Stale    bool            `json:"stale"`
	Matches  []footballMatch `json:"matches"`
	Table    []footballRow   `json:"table"`
}

func footballText(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 60 {
		return string(r[:60])
	}
	return s
}

func footballJSON(ctx context.Context, client *http.Client, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, footballBase+path, nil)
	if err != nil {
		return errors.New("football request unavailable")
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return errors.New("football connection unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("football provider unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, footballMaxBody+1))
	if err != nil || len(raw) > footballMaxBody || json.Unmarshal(raw, out) != nil {
		return errors.New("invalid football response")
	}
	return nil
}

type oldbScore struct {
	Home  *int   `json:"pointsTeam1"`
	Away  *int   `json:"pointsTeam2"`
	Type  int    `json:"resultTypeID"`
	Order int    `json:"resultOrderID"`
	Name  string `json:"resultName"`
}
type oldbMatch struct {
	Kickoff  string `json:"matchDateTimeUTC"`
	Finished bool   `json:"matchIsFinished"`
	Season   int    `json:"leagueSeason"`
	Group    struct {
		Name string `json:"groupName"`
	} `json:"group"`
	Team1 struct {
		Name string `json:"teamName"`
	} `json:"team1"`
	Team2 struct {
		Name string `json:"teamName"`
	} `json:"team2"`
	Results []oldbScore `json:"matchResults"`
	Goals   []struct {
		Home *int `json:"scoreTeam1"`
		Away *int `json:"scoreTeam2"`
	} `json:"goals"`
}

func footballMatchOf(m oldbMatch, now time.Time) footballMatch {
	out := footballMatch{Home: footballText(m.Team1.Name), Away: footballText(m.Team2.Name), State: "scheduled"}
	if at, err := time.Parse(time.RFC3339, m.Kickoff); err == nil {
		out.Kickoff = at.UTC().Format(time.RFC3339)
		if !now.Before(at) {
			out.State = "live"
			// Without word from the source a match is over after three hours.
			if now.Sub(at) > 3*time.Hour {
				out.State = "finished"
			}
		}
	}
	if m.Finished {
		out.State = "finished"
	}
	if out.State == "scheduled" {
		return out
	}
	// The result at the end is the last one that is neither half time nor a
	// penalty shoot-out; while the match runs the goals may be further.
	ends := []oldbScore{}
	for _, r := range m.Results {
		name := strings.ToLower(r.Name)
		if r.Type != 1 && r.Home != nil && r.Away != nil && !strings.Contains(name, "elfmeter") && !strings.Contains(name, "penalt") {
			ends = append(ends, r)
		}
	}
	sort.SliceStable(ends, func(i, j int) bool { return ends[i].Order < ends[j].Order })
	if len(ends) > 0 {
		out.HomeGoals, out.AwayGoals = ends[len(ends)-1].Home, ends[len(ends)-1].Away
	}
	if !m.Finished || out.HomeGoals == nil {
		for _, g := range m.Goals {
			if g.Home != nil && g.Away != nil && (out.HomeGoals == nil || *g.Home+*g.Away > *out.HomeGoals+*out.AwayGoals) {
				out.HomeGoals, out.AwayGoals = g.Home, g.Away
			}
		}
	}
	if out.HomeGoals == nil && out.State == "live" {
		zero := 0
		out.HomeGoals, out.AwayGoals = &zero, &zero
	}
	return out
}

// footballFetch reads the current matchday and the table of one league.
func footballFetch(ctx context.Context, client *http.Client, league string, now time.Time) (footballResult, error) {
	name, known := footballLeagues[league]
	if !known {
		return footballResult{}, errors.New("unknown league")
	}
	var matches []oldbMatch
	if err := footballJSON(ctx, client, "/getmatchdata/"+league, &matches); err != nil {
		return footballResult{}, err
	}
	if len(matches) == 0 || len(matches) > 40 || matches[0].Season < 2000 || matches[0].Season > 2200 {
		return footballResult{}, errors.New("invalid football response")
	}
	out := footballResult{League: league, Name: name, Matchday: footballText(matches[0].Group.Name), Updated: now,
		Matches: []footballMatch{}, Table: []footballRow{}}
	for _, m := range matches {
		out.Matches = append(out.Matches, footballMatchOf(m, now))
	}
	sort.SliceStable(out.Matches, func(i, j int) bool { return out.Matches[i].Kickoff < out.Matches[j].Kickoff })
	var rows []struct {
		Team          string `json:"teamName"`
		Played        int    `json:"matches"`
		Won           int    `json:"won"`
		Draw          int    `json:"draw"`
		Lost          int    `json:"lost"`
		Goals         int    `json:"goals"`
		OpponentGoals int    `json:"opponentGoals"`
		Points        int    `json:"points"`
	}
	// A missing table is no reason to lose the matchday.
	if err := footballJSON(ctx, client, "/getbltable/"+league+"/"+strconv.Itoa(matches[0].Season), &rows); err == nil && len(rows) <= 30 {
		for i, r := range rows {
			out.Table = append(out.Table, footballRow{Place: i + 1, Team: footballText(r.Team), Played: r.Played,
				Won: r.Won, Draw: r.Draw, Lost: r.Lost, Diff: r.Goals - r.OpponentGoals, Points: r.Points})
		}
	}
	return out, nil
}

var footballCache struct {
	sync.Mutex
	values  map[string]footballResult
	attempt map[string]time.Time
}

// getFootball asks the provider at most once a minute per league and keeps a
// result for five minutes; an old one stands in for six hours.
func getFootball(ctx context.Context, client *http.Client, league string, now time.Time) (footballResult, error) {
	footballCache.Lock()
	defer footballCache.Unlock()
	if footballCache.values == nil {
		footballCache.values, footballCache.attempt = map[string]footballResult{}, map[string]time.Time{}
	}
	cached, has := footballCache.values[league]
	age := now.Sub(cached.Updated)
	if has && age < 5*time.Minute {
		return cached, nil
	}
	fallback := func(err error) (footballResult, error) {
		if has && age < 6*time.Hour {
			cached.Stale = true
			return cached, nil
		}
		return footballResult{}, err
	}
	if now.Sub(footballCache.attempt[league]) < time.Minute {
		return fallback(errors.New("football retry later"))
	}
	footballCache.attempt[league] = now
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	v, err := footballFetch(ctx, client, league, now)
	if err != nil {
		return fallback(err)
	}
	footballCache.values[league] = v
	return v, nil
}

func (a *API) handlePluginFootball(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string, payload json.RawMessage) {
	if string(payload) != "{}" && string(payload) != "null" && len(payload) != 0 {
		problem(w, 400, errors.New("football accepts no parameters"))
		return
	}
	// League and club come from the settings the parents saved, never from
	// the app.
	raw, _, err := manager.AppAdminSettingsGet(id)
	var settings footballSettings
	if err != nil || json.Unmarshal(raw, &settings) != nil {
		problem(w, 403, errors.New("football settings unavailable"))
		return
	}
	if settings.League == "" {
		settings.League = "bl1"
	}
	if !settings.Enabled || footballLeagues[settings.League] == "" {
		problem(w, 400, errors.New("football disabled or league not configured"))
		return
	}
	result, err := getFootball(r.Context(), footballHTTP, settings.League, time.Now())
	if err != nil {
		problem(w, 502, err)
		return
	}
	result.Team = footballText(settings.Team)
	jsonResponse(w, 200, result)
}
