import QtQuick 2.15
import QtTest 1.2

// Regression tests for the activeSource tracking logic (Phase 11
// hardware-acceptance FINAL POLISH round, §4: "Radio playing -> Pause ->
// UI suddenly switches to the previously played Spotify album" bug).
//
// This deliberately does NOT load the real Main.qml (a ~3700-line
// top-level Window whose Component.onCompleted fires real network
// requests against a live backend, which would make this test
// environment-dependent and slow). Instead it re-declares the exact
// state/functions under test as a standalone QtObject. These bodies must
// be kept byte-identical to Main.qml's own activeSource/
// reconcileActiveSourceFromLocal/reconcileActiveSourceFromSpotify/
// reconcileInitialActiveSource -- run against a diff of Main.qml before
// trusting this file after any change to that logic.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "ActiveSource"

    QtObject {
        id: subject
        property var playerState: ({"state": "stopped", "queue": []})
        property var spotifyState: ({"connected": false, "playing": false, "paused": false})
        property bool spotifyActive: spotifyState.connected && (spotifyState.playing || spotifyState.paused)
        property string activeSource: "none"
        property bool _prevLocalPlaying: false
        property bool _prevSpotifyPlaying: false
        function reconcileActiveSourceFromLocal() {
            var playingNow = playerState.state === "playing"
            if (playingNow && !_prevLocalPlaying) activeSource = "local"
            _prevLocalPlaying = playingNow
        }
        function reconcileActiveSourceFromSpotify() {
            var playingNow = !!spotifyState.playing
            if (playingNow && !_prevSpotifyPlaying) activeSource = "spotify"
            _prevSpotifyPlaying = playingNow
        }
        function reconcileInitialActiveSource() {
            if (activeSource !== "none") return
            if ((playerState.state === "playing" || playerState.state === "paused") && (playerState.queue || []).length > 0) {
                activeSource = "local"
                return
            }
            if (spotifyActive) activeSource = "spotify"
        }
        function reset() {
            playerState = {"state": "stopped", "queue": []}
            spotifyState = {"connected": false, "playing": false, "paused": false}
            activeSource = "none"
            _prevLocalPlaying = false
            _prevSpotifyPlaying = false
        }
    }

    function init() {
        subject.reset()
    }

    // Radio playing -> pause -> active source remains Radio (local).
    function test_radio_playing_then_pause_stays_local() {
        subject.playerState = {"state": "playing", "queue": [{"provider": "radio"}]}
        subject.reconcileActiveSourceFromLocal()
        compare(subject.activeSource, "local")
        subject.playerState = {"state": "paused", "queue": [{"provider": "radio"}]}
        subject.reconcileActiveSourceFromLocal()
        compare(subject.activeSource, "local")
    }

    // Reproduces the exact reported bug: a stale, previously-played
    // Spotify session (still connected+paused) must NOT resurface when
    // Radio (local) is paused.
    function test_radio_pause_does_not_resurface_stale_spotify() {
        // Earlier in the session: Spotify was played, then paused.
        subject.spotifyState = {"connected": true, "playing": true, "paused": false}
        subject.reconcileActiveSourceFromSpotify()
        compare(subject.activeSource, "spotify")
        subject.spotifyState = {"connected": true, "playing": false, "paused": true}
        subject.reconcileActiveSourceFromSpotify()
        // Then Radio starts locally (explicit forward action, as
        // command()'s folder/radio branch sets in Main.qml).
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"provider": "radio"}]}
        subject.reconcileActiveSourceFromLocal()
        compare(subject.activeSource, "local")
        // Radio is paused -- stale spotifyState (still connected+paused)
        // must not make activeSource flip back to "spotify".
        subject.playerState = {"state": "paused", "queue": [{"provider": "radio"}]}
        subject.reconcileActiveSourceFromLocal()
        subject.reconcileActiveSourceFromSpotify()
        compare(subject.activeSource, "local")
    }

    // Spotify playing -> pause -> active source remains Spotify.
    function test_spotify_playing_then_pause_stays_spotify() {
        subject.spotifyState = {"connected": true, "playing": true, "paused": false}
        subject.reconcileActiveSourceFromSpotify()
        compare(subject.activeSource, "spotify")
        subject.spotifyState = {"connected": true, "playing": false, "paused": true}
        subject.reconcileActiveSourceFromSpotify()
        compare(subject.activeSource, "spotify")
    }

    // Local playing -> pause -> active source remains Local.
    function test_local_playing_then_pause_stays_local() {
        subject.playerState = {"state": "playing", "queue": [{"provider": "local-library"}]}
        subject.reconcileActiveSourceFromLocal()
        compare(subject.activeSource, "local")
        subject.playerState = {"state": "paused", "queue": [{"provider": "local-library"}]}
        subject.reconcileActiveSourceFromLocal()
        compare(subject.activeSource, "local")
    }

    // Radio paused -> resume -> resumes Radio, not previous Spotify/local
    // media (asserted via activeSource staying "local" throughout, which
    // is what Main.qml's onToggleTapped()/showSpotifyBar branch on to
    // decide whether a toggle command targets local or Spotify).
    function test_radio_paused_then_resume_stays_local() {
        subject.activeSource = "local"
        subject.playerState = {"state": "paused", "queue": [{"provider": "radio"}]}
        subject.reconcileActiveSourceFromLocal()
        compare(subject.activeSource, "local")
        subject.playerState = {"state": "playing", "queue": [{"provider": "radio"}]}
        subject.reconcileActiveSourceFromLocal()
        compare(subject.activeSource, "local")
    }

    // Bootstrap: app (re)loads while something is already paused (never
    // observed a playing->paused edge this session) -- must still adopt
    // the right source instead of staying stuck at "none".
    function test_initial_bootstrap_adopts_paused_local() {
        subject.playerState = {"state": "paused", "queue": [{"provider": "local-library"}]}
        subject.reconcileInitialActiveSource()
        compare(subject.activeSource, "local")
    }
    function test_initial_bootstrap_adopts_paused_spotify() {
        subject.spotifyState = {"connected": true, "playing": false, "paused": true}
        subject.reconcileInitialActiveSource()
        compare(subject.activeSource, "spotify")
    }
}
