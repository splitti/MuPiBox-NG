package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func footballStub(t *testing.T, matches, table string, calls *int) *http.Client {
	t.Helper()
	return &http.Client{Transport: weatherTestTransport(func(r *http.Request) (*http.Response, error) {
		*calls++
		body := matches
		if r.URL.Host != "api.openligadb.de" || r.URL.Scheme != "https" || r.URL.RawQuery != "" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		if strings.HasPrefix(r.URL.Path, "/getbltable/bl2/2026") {
			body = table
		} else if r.URL.Path != "/getmatchdata/bl2" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if body == "" {
			return nil, errors.New("down")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
}

func TestFootballResults(t *testing.T) {
	now := time.Date(2026, 9, 5, 14, 0, 0, 0, time.UTC)
	matches := `[
	 {"leagueSeason":2026,"matchDateTimeUTC":"2026-09-06T13:30:00Z","group":{"groupName":"4. Spieltag"},"team1":{"teamName":"Later"},"team2":{"teamName":"B"}},
	 {"leagueSeason":2026,"matchDateTimeUTC":"2026-09-04T16:30:00Z","matchIsFinished":true,"team1":{"teamName":"Done"},"team2":{"teamName":"B"},
	  "matchResults":[{"resultTypeID":2,"resultOrderID":2,"pointsTeam1":3,"pointsTeam2":1},{"resultTypeID":1,"resultOrderID":1,"pointsTeam1":1,"pointsTeam2":1},
	                  {"resultTypeID":5,"resultOrderID":3,"resultName":"Elfmeterschießen","pointsTeam1":7,"pointsTeam2":6}]},
	 {"leagueSeason":2026,"matchDateTimeUTC":"2026-09-05T13:30:00Z","team1":{"teamName":"Now"},"team2":{"teamName":"B"},
	  "goals":[{"scoreTeam1":0,"scoreTeam2":1}]}]`
	calls := 0
	v, err := footballFetch(context.Background(), footballStub(t, matches, `[{"teamName":"Done","matches":3,"goals":5,"opponentGoals":2,"points":9}]`, &calls), "bl2", now)
	if err != nil {
		t.Fatal(err)
	}
	if v.Matches[0].Home != "Done" || *v.Matches[0].HomeGoals != 3 || *v.Matches[0].AwayGoals != 1 {
		t.Fatalf("finished: %+v", v.Matches[0])
	}
	if v.Matches[1].State != "live" || *v.Matches[1].AwayGoals != 1 {
		t.Fatalf("live: %+v", v.Matches[1])
	}
	if v.Matches[2].State != "scheduled" || v.Matches[2].HomeGoals != nil || v.Matchday != "4. Spieltag" {
		t.Fatalf("scheduled: %+v %q", v.Matches[2], v.Matchday)
	}
	if len(v.Table) != 1 || v.Table[0].Diff != 3 || v.Table[0].Place != 1 {
		t.Fatalf("table: %+v", v.Table)
	}
	if _, err := footballFetch(context.Background(), footballStub(t, matches, "", &calls), "../x", now); err == nil {
		t.Fatal("unknown league accepted")
	}
}

func TestFootballCacheAndOutage(t *testing.T) {
	footballCache.values, footballCache.attempt = nil, nil
	now := time.Date(2026, 9, 5, 14, 0, 0, 0, time.UTC)
	calls := 0
	up := footballStub(t, `[{"leagueSeason":2026,"team1":{"teamName":"A"},"team2":{"teamName":"B"}}]`, "", &calls)
	down := footballStub(t, "", "", &calls)
	first, err := getFootball(context.Background(), up, "bl2", now)
	if err != nil || len(first.Table) != 0 {
		t.Fatal(err)
	}
	if _, err := getFootball(context.Background(), up, "bl2", now.Add(time.Minute)); err != nil || calls != 2 {
		t.Fatalf("not cached: %d %v", calls, err)
	}
	old, err := getFootball(context.Background(), down, "bl2", now.Add(time.Hour))
	if err != nil || !old.Stale {
		t.Fatal("no old result during an outage")
	}
	if _, err := getFootball(context.Background(), down, "bl2", now.Add(7*time.Hour)); err == nil {
		t.Fatal("a result older than six hours was served")
	}
}
