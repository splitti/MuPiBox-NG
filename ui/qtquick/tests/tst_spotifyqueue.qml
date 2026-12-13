import QtQuick 2.15
import QtTest 1.2

// Regression tests for the Spotify "known active content track list"
// feature (Phase 11 hardware-acceptance FINAL CORRECTNESS round, §4):
// ACTIVE CONTENT LIST (MuPiBox-started album/playlist/show) vs.
// SPOTIFY'S ARBITRARY PROVIDER QUEUE (never fabricated). Mirrors the
// exact logic from Main.qml's parseSpotifyContainerURI, the
// spotifyActiveContentType/Id capture in spotifyCommand()'s "play"
// handler, and the queue delegate's isCurrent-by-URI comparison -- keep
// these bodies in sync with Main.qml.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "SpotifyQueue"

    QtObject {
        id: subject
        property string spotifyActiveContentType: ""
        property string spotifyActiveContentId: ""
        property var spotifyQueueItems: []
        property var spotifyState: ({"connected": false, "playing": false, "track": null})
        property bool playerQueueViewOpen: false
        property bool showSpotifyBar: true
        property bool radioActive: false
        property int navPushCount: 0
        property int ensureQueueCount: 0

        function parseSpotifyContainerURI(uri) {
            if (!uri) return null
            var match = /^spotify:(album|playlist|show):([^:]+)$/.exec(uri)
            return match ? {type: match[1], id: match[2]} : null
        }
        function clearSpotifyActiveContent() {
            spotifyActiveContentType = ""
            spotifyActiveContentId = ""
            spotifyQueueItems = []
        }
        // Mirrors spotifyCommand()'s "play" success handler.
        function onPlaySucceeded(uri) {
            var container = parseSpotifyContainerURI(uri)
            if (container) {
                if (spotifyActiveContentType !== container.type || spotifyActiveContentId !== container.id)
                    spotifyQueueItems = []
                spotifyActiveContentType = container.type
                spotifyActiveContentId = container.id
            } else {
                clearSpotifyActiveContent()
            }
        }
        // Mirrors the queue delegate's isCurrent computation for Spotify.
        function isRowCurrent(itemProviderURI) {
            return !!(itemProviderURI && spotifyState.track && itemProviderURI === spotifyState.track.uri)
        }
        function navPush() { navPushCount += 1 }
        function ensureSpotifyQueueItems(contentType, contentId) { ensureQueueCount += 1 }
        function isRadioActive() { return radioActive }
        // Mirrors App.qml's openPlayerQueueFromCover().
        function openPlayerQueueFromCover() {
            if (playerQueueViewOpen || isRadioActive()) return
            navPush()
            playerQueueViewOpen = true
            if (showSpotifyBar && spotifyActiveContentType !== "")
                ensureSpotifyQueueItems(spotifyActiveContentType, spotifyActiveContentId)
        }
    }

    function init() {
        subject.spotifyActiveContentType = ""
        subject.spotifyActiveContentId = ""
        subject.spotifyQueueItems = []
        subject.spotifyState = {"connected": false, "playing": false, "track": null}
        subject.playerQueueViewOpen = false
        subject.showSpotifyBar = true
        subject.radioActive = false
        subject.navPushCount = 0
        subject.ensureQueueCount = 0
    }

    function test_parses_album_uri() {
        var r = subject.parseSpotifyContainerURI("spotify:album:1VQqxna6HR1QUrJsoQF0pT")
        compare(r.type, "album")
        compare(r.id, "1VQqxna6HR1QUrJsoQF0pT")
    }
    function test_parses_playlist_uri() {
        var r = subject.parseSpotifyContainerURI("spotify:playlist:abc123")
        compare(r.type, "playlist")
        compare(r.id, "abc123")
    }
    function test_parses_show_uri() {
        var r = subject.parseSpotifyContainerURI("spotify:show:show123")
        compare(r.type, "show")
        compare(r.id, "show123")
    }
    function test_episode_uri_does_not_parse_as_container() {
        verify(subject.parseSpotifyContainerURI("spotify:episode:e1") === null)
    }
    function test_track_uri_does_not_parse_as_container() {
        verify(subject.parseSpotifyContainerURI("spotify:track:xyz") === null)
    }
    function test_empty_uri_does_not_parse() {
        verify(subject.parseSpotifyContainerURI("") === null)
        verify(subject.parseSpotifyContainerURI(undefined) === null)
    }

    // Starting a known album play captures the context.
    function test_album_play_captures_context() {
        subject.onPlaySucceeded("spotify:album:AAA111")
        compare(subject.spotifyActiveContentType, "album")
        compare(subject.spotifyActiveContentId, "AAA111")
    }

    // Playing a bare track (no known container) clears any previous
    // context rather than leaving it stale -- e.g. tapping a single
    // top-level track after previously having an album context open.
    function test_bare_track_play_clears_previous_context() {
        subject.onPlaySucceeded("spotify:album:AAA111")
        compare(subject.spotifyActiveContentType, "album")
        subject.onPlaySucceeded("spotify:track:BBB222")
        compare(subject.spotifyActiveContentType, "")
        compare(subject.spotifyActiveContentId, "")
    }

    // Externally-originated playback (refreshSpotify's
    // data.externally_originated) must clear any known context.
    function test_external_origination_clears_context() {
        subject.onPlaySucceeded("spotify:album:AAA111")
        compare(subject.spotifyActiveContentType, "album")
        subject.clearSpotifyActiveContent()
        compare(subject.spotifyActiveContentType, "")
        compare(subject.spotifyQueueItems.length, 0)
    }

    function test_external_spotify_long_press_still_opens_overview_without_fabricated_queue() {
        subject.spotifyState = {"connected": true, "playing": false, "track": {"name": "External", "uri": "spotify:track:X"}}
        subject.spotifyActiveContentType = ""
        subject.openPlayerQueueFromCover()
        verify(subject.playerQueueViewOpen)
        compare(subject.navPushCount, 1)
        compare(subject.ensureQueueCount, 0)
    }

    function test_known_spotify_context_long_press_opens_and_fetches_real_title_list() {
        subject.spotifyActiveContentType = "album"
        subject.spotifyActiveContentId = "AAA111"
        subject.openPlayerQueueFromCover()
        verify(subject.playerQueueViewOpen)
        compare(subject.navPushCount, 1)
        compare(subject.ensureQueueCount, 1)
    }

    function test_known_show_context_long_press_fetches_episode_list() {
        subject.spotifyActiveContentType = "show"
        subject.spotifyActiveContentId = "SHOW111"
        subject.openPlayerQueueFromCover()
        verify(subject.playerQueueViewOpen)
        compare(subject.navPushCount, 1)
        compare(subject.ensureQueueCount, 1)
    }

    function test_radio_long_press_remains_no_op() {
        subject.radioActive = true
        subject.showSpotifyBar = false
        subject.openPlayerQueueFromCover()
        verify(!subject.playerQueueViewOpen)
        compare(subject.navPushCount, 0)
        compare(subject.ensureQueueCount, 0)
    }

    // Current-track highlight resolves by URI, not by position/index.
    function test_current_track_highlight_by_uri() {
        subject.spotifyState = {"connected": true, "playing": true, "track": {"name": "Song B", "uri": "spotify:track:B"}}
        verify(subject.isRowCurrent("spotify:track:B"))
        verify(!subject.isRowCurrent("spotify:track:A"))
        verify(!subject.isRowCurrent(""))
    }

    // A fresh album play replaces a previous album's context entirely
    // (e.g. Album A -> Album B) -- old items must not linger.
    function test_new_album_replaces_previous_album_context() {
        subject.onPlaySucceeded("spotify:album:ALBUM_A")
        subject.spotifyQueueItems = [{"name": "A Track", "provider_uri": "spotify:track:a1"}]
        subject.onPlaySucceeded("spotify:album:ALBUM_B")
        compare(subject.spotifyActiveContentId, "ALBUM_B")
        verify(subject.spotifyActiveContentId !== "ALBUM_A")
        // Stale Album A track list must not linger for an already-open
        // queue view once Album B starts.
        compare(subject.spotifyQueueItems.length, 0)
    }
}
