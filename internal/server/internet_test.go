package server

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"

	"mupibox/internal/store"
)

// A box that does not use Spotify must not contact it, not even to find out
// whether the internet is reachable (issue #92).
func TestInternetCheckContactsSpotifyOnlyWhenAllowed(t *testing.T) {
	for _, tc := range []struct {
		name           string
		enabled, terms bool
		spotify        bool
	}{
		{"disabled", false, false, false},
		{"disabled with stored consent", false, true, false},
		{"enabled without consent, as after an upgrade", true, false, false},
		{"enabled with consent", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var settings store.ProviderSettings
			settings.Spotify.Enabled, settings.Spotify.TermsAccepted = tc.enabled, tc.terms
			var dialed []string
			offline := func(_ context.Context, target string) (net.Conn, error) {
				dialed = append(dialed, target)
				return nil, errors.New("unreachable")
			}
			if probeInternet(context.Background(), internetCheckTargets(settings.SpotifyAllowed()), offline) {
				t.Fatal("no target accepted a connection, but the internet is reported as reachable")
			}
			if len(dialed) < 2 {
				t.Fatalf("dialed %v: a single blocked target must not look like an outage", dialed)
			}
			if got := slices.ContainsFunc(dialed, func(target string) bool { return strings.Contains(target, "spotify") }); got != tc.spotify {
				t.Errorf("dialed %v, contacts Spotify = %t, want %t", dialed, got, tc.spotify)
			}
		})
	}
}

func TestInternetCheckStopsAtFirstReachableTarget(t *testing.T) {
	var dialed []string
	secondOnly := func(_ context.Context, target string) (net.Conn, error) {
		dialed = append(dialed, target)
		if len(dialed) < 2 {
			return nil, errors.New("blocked")
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	if !probeInternet(context.Background(), []string{"a:443", "b:443", "c:443"}, secondOnly) || !slices.Equal(dialed, []string{"a:443", "b:443"}) {
		t.Fatalf("dialed %v, want the second target to be the last", dialed)
	}
}
