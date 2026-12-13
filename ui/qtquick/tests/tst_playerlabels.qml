import QtQuick 2.15
import QtTest 1.2

// Regression tests for the Player context/collection/title hierarchy and
// Radio ICY-metadata parsing (Phase 11 hardware-acceptance FINAL PLAYER UX
// POLISH round, §1/§2). Mirrors Main.qml's currentContextLabel()/
// radioNowPlayingParts()/currentCollectionLabel()/currentTrackLabel()
// exactly -- keep these bodies in sync.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "PlayerLabels"

    QtObject {
        id: subject
        property string activeSource: "none"
        property bool showSpotifyBar: activeSource === "spotify"
        property var playerState: ({"folder": "", "queue": [], "index": 0, "now_playing": ""})
        property var spotifyState: ({"connected": false, "track": null})

        function currentTrack() {
            var queue = playerState.queue || []
            var index = Number(playerState.index || 0)
            return index >= 0 && index < queue.length ? queue[index] : null
        }
        function isRadioActive() {
            if (showSpotifyBar) return false
            var track = currentTrack()
            return !!(track && track.provider === "radio")
        }
        function currentDisplayTitle() {
            if (showSpotifyBar) return (spotifyState.track && spotifyState.track.name) || "Spotify Connect"
            if (isRadioActive()) {
                var parts = radioNowPlayingParts()
                if (parts && parts.title) return parts.title
            }
            var track = currentTrack()
            return track ? track.title : "Such dir etwas aus"
        }
        function currentDisplaySubtitle() {
            if (showSpotifyBar) {
                var artists = spotifyState.track && spotifyState.track.artists
                return (artists && artists.length ? artists.join(", ") : "Spotify Connect")
            }
            if (isRadioActive()) {
                var parts = radioNowPlayingParts()
                if (parts && parts.artist) return parts.artist
                var radioTrack = currentTrack()
                return radioTrack ? radioTrack.title : "Radio"
            }
            return playerState.folder || "Deine Medien warten auf dich."
        }
        function currentContextLabel() {
            if (showSpotifyBar) {
                var artists = spotifyState.track && spotifyState.track.artists
                return (artists && artists.length) ? artists.join(", ") : "Spotify Connect"
            }
            if (isRadioActive()) {
                var track = currentTrack()
                return track ? track.title : "Radio"
            }
            return playerState.folder || "Deine Medien warten auf dich."
        }
        function radioNowPlayingParts() {
            var raw = String(playerState.now_playing || "").trim()
            if (!raw) return null
            var idx = raw.indexOf(" - ")
            if (idx > 0 && idx < raw.length - 3) {
                return {artist: raw.substring(0, idx).trim(), title: raw.substring(idx + 3).trim()}
            }
            return {artist: "", title: raw}
        }
        function currentCollectionLabel() {
            if (showSpotifyBar) return (spotifyState.track && spotifyState.track.album) || ""
            if (isRadioActive()) {
                var parts = radioNowPlayingParts()
                return (parts && parts.artist) ? parts.artist : ""
            }
            return ""
        }
        function currentTrackLabel() {
            if (showSpotifyBar) return (spotifyState.track && spotifyState.track.name) || "Spotify Connect"
            if (isRadioActive()) {
                var parts = radioNowPlayingParts()
                return (parts && parts.title) ? parts.title : "Live"
            }
            var track = currentTrack()
            return track ? track.title : "Such dir etwas aus"
        }

        function reset() {
            activeSource = "none"
            playerState = {"folder": "", "queue": [], "index": 0, "now_playing": ""}
            spotifyState = {"connected": false, "track": null}
        }
    }

    function init() {
        subject.reset()
    }

    // §1: local context = folder name (never the track title), collection
    // line stays empty (no invented album tier for local media).
    function test_local_context_is_folder_name_not_title() {
        subject.activeSource = "local"
        subject.playerState = {"folder": "Die drei ???", "queue": [{"title": "Meister des Lichts", "provider": "local"}], "index": 0, "now_playing": ""}
        compare(subject.currentContextLabel(), "Die drei ???")
        compare(subject.currentTrackLabel(), "Meister des Lichts")
        compare(subject.currentCollectionLabel(), "")
    }
    function test_local_no_track_yet_uses_honest_fallback() {
        subject.activeSource = "local"
        compare(subject.currentTrackLabel(), "Such dir etwas aus")
    }

    // §1: Spotify context = artist(s), collection = album, title = track name.
    function test_spotify_context_is_artists() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "track": {"name": "Danger Zone", "album": "Top Gun Original Motion Picture Soundtrack", "artists": ["Kenny Loggins"]}}
        compare(subject.currentContextLabel(), "Kenny Loggins")
        compare(subject.currentCollectionLabel(), "Top Gun Original Motion Picture Soundtrack")
        compare(subject.currentTrackLabel(), "Danger Zone")
    }
    function test_spotify_no_track_uses_honest_fallback() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "track": null}
        compare(subject.currentContextLabel(), "Spotify Connect")
        compare(subject.currentTrackLabel(), "Spotify Connect")
        compare(subject.currentCollectionLabel(), "")
    }

    // §2/§12: Radio context = station name (Track.Title), never the track
    // title used as context elsewhere -- and title/collection derive from
    // best-effort ICY metadata, with an honest "Live" fallback when absent.
    function test_radio_context_is_station_name() {
        subject.activeSource = "local"
        subject.playerState = {"folder": "", "queue": [{"title": "WDR 2", "provider": "radio"}], "index": 0, "now_playing": ""}
        compare(subject.currentContextLabel(), "WDR 2")
    }
    function test_radio_without_metadata_falls_back_to_live() {
        subject.activeSource = "local"
        subject.playerState = {"folder": "", "queue": [{"title": "WDR 2", "provider": "radio"}], "index": 0, "now_playing": ""}
        compare(subject.currentTrackLabel(), "Live")
        compare(subject.currentCollectionLabel(), "")
    }
    function test_radio_with_artist_title_metadata_splits_correctly() {
        subject.activeSource = "local"
        subject.playerState = {"folder": "", "queue": [{"title": "WDR 2", "provider": "radio"}], "index": 0, "now_playing": "Roxette - The Look"}
        compare(subject.currentCollectionLabel(), "Roxette")
        compare(subject.currentTrackLabel(), "The Look")
        compare(subject.currentDisplayTitle(), "The Look")
        compare(subject.currentDisplaySubtitle(), "Roxette")
    }
    function test_radio_with_title_only_metadata_has_no_fake_artist() {
        subject.activeSource = "local"
        subject.playerState = {"folder": "", "queue": [{"title": "WDR 2", "provider": "radio"}], "index": 0, "now_playing": "SomeShowName"}
        compare(subject.currentCollectionLabel(), "")
        compare(subject.currentTrackLabel(), "SomeShowName")
        compare(subject.currentDisplayTitle(), "SomeShowName")
        compare(subject.currentDisplaySubtitle(), "WDR 2")
    }
}
