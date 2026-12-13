package server

import "testing"

func TestSpotifySearchRankingPrefersExactTitlesWithNoExtraRequests(t *testing.T) {
	items := []spotifySearchItem{
		{ProviderType: "artist", ProviderID: "1", ProviderName: "Die drei Dudes"},
		{ProviderType: "album", ProviderID: "2", ProviderName: "Die drei ??? Folge 100"},
		{ProviderType: "album", ProviderID: "3", ProviderName: "Die drei ???"},
		{ProviderType: "artist", ProviderID: "4", ProviderName: "Die drei ???"},
		{ProviderType: "playlist", ProviderID: "5", ProviderName: "Best Of Die drei ???"},
	}
	got := rankSpotifySearchItems("Die drei ???", "", items)
	if got[0].ProviderID != "3" || got[1].ProviderID != "4" {
		t.Fatalf("exact matches must precede fuzzy ones, stable across kinds: %+v", got)
	}
	if got[len(got)-1].ProviderID == "3" {
		t.Fatal("exact result sorted last")
	}
	albums := rankSpotifySearchItems("Die drei ???", "album", items)
	if len(albums) != 2 || albums[0].ProviderID != "3" {
		t.Fatalf("album filter broken: %+v", albums)
	}
	if len(items) != 5 {
		t.Fatal("input search results mutated")
	}
}

func TestSpotifySearchRankingNormalizesPunctuationAndCase(t *testing.T) {
	for _, tc := range []struct{ q, n string }{
		{"LEGO Ninjago: Folge 02", "Lego Ninjago Folge 02!"},
		{"die drei ???", "Die drei"},
		{"Mark Forster", "mark-forster"},
	} {
		if q, n := normalizeSpotifySearchText(tc.q), normalizeSpotifySearchText(tc.n); q != n {
			t.Errorf("%q vs %q -> %q != %q", tc.q, tc.n, q, n)
		}
	}
}
