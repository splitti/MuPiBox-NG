import QtQuick 2.15
import QtTest 1.2

// Regression tests for ±X seek-step capability gating and boundary
// clamping (Phase 11 hardware-acceptance FINAL PLAYER POLISH round, §1).
// Mirrors Main.qml's seekStepSupported()/onSeekStepTapped()/isRadioActive
// exactly -- keep these bodies in sync.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "SeekStep"

    QtObject {
        id: subject
        property string activeSource: "none"
        property bool showSpotifyBar: activeSource === "spotify"
        property bool seekStepButtonsVisible: true
        property var playerState: ({"state": "stopped", "queue": [], "position": 0, "duration": 0})
        property var spotifyState: ({"connected": false, "playing": false, "track": null})
        property var lastCommand: null
        property var lastSpotifyCommand: null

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
        function seekStepSupported() {
            if (isRadioActive()) return false
            if (showSpotifyBar) return currentDurationSeconds() > 0
            return true
        }
        function seekStepButtonsShown() {
            return seekStepButtonsVisible && seekStepSupported()
        }
        function currentPositionSeconds() {
            if (showSpotifyBar) return (spotifyState.track ? Number(spotifyState.track.position_ms || 0) : 0) / 1000
            return Number(playerState.position || 0)
        }
        function currentDurationSeconds() {
            if (showSpotifyBar) return (spotifyState.track ? Number(spotifyState.track.duration_ms || 0) : 0) / 1000
            return Number(playerState.duration || 0)
        }
        function command(payload) { lastCommand = payload }
        function spotifyCommand(payload) { lastSpotifyCommand = payload }
        function onSeekStepTapped(deltaSeconds) {
            var duration = currentDurationSeconds()
            var target = Math.max(0, currentPositionSeconds() + deltaSeconds)
            if (duration > 0) target = Math.min(target, duration)
            if (showSpotifyBar) spotifyCommand({"action": "seek", "value": Math.round(target * 1000)})
            else command({"action": "seek", "value": Math.round(target)})
        }

        function reset() {
            activeSource = "none"
            seekStepButtonsVisible = true
            playerState = {"state": "stopped", "queue": [], "position": 0, "duration": 0}
            spotifyState = {"connected": false, "playing": false, "track": null}
            lastCommand = null
            lastSpotifyCommand = null
        }
    }

    function init() {
        subject.reset()
    }

    // Capability gating.
    function test_local_finite_track_supports_seek_step() {
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"title": "A", "provider": "local"}], "position": 10, "duration": 100}
        verify(subject.seekStepSupported())
    }
    function test_radio_never_supports_seek_step() {
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"title": "Radio", "provider": "radio"}], "position": 0, "duration": 0}
        verify(!subject.seekStepSupported())
    }
    function test_spotify_with_known_duration_supports_seek_step() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "playing": true, "track": {"position_ms": 5000, "duration_ms": 72400}}
        verify(subject.seekStepSupported())
    }
    function test_spotify_without_track_does_not_support_seek_step() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "playing": false, "track": null}
        verify(!subject.seekStepSupported())
    }
    function test_setting_hides_seek_buttons_without_removing_seek_capability() {
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"title": "A", "provider": "local"}], "position": 10, "duration": 100}
        verify(subject.seekStepSupported())
        verify(subject.seekStepButtonsShown())
        subject.seekStepButtonsVisible = false
        verify(subject.seekStepSupported())
        verify(!subject.seekStepButtonsShown())
    }

    // Boundary clamping: never below 0.
    function test_local_seek_back_clamps_at_zero() {
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"title": "A", "provider": "local"}], "position": 3, "duration": 100}
        subject.onSeekStepTapped(-10)
        compare(subject.lastCommand.action, "seek")
        compare(subject.lastCommand.value, 0)
    }
    function test_spotify_seek_back_clamps_at_zero() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "playing": true, "track": {"position_ms": 2000, "duration_ms": 72400}}
        subject.onSeekStepTapped(-10)
        compare(subject.lastSpotifyCommand.action, "seek")
        compare(subject.lastSpotifyCommand.value, 0)
    }

    // Boundary clamping: never beyond duration.
    function test_local_seek_forward_clamps_at_duration() {
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"title": "A", "provider": "local"}], "position": 95, "duration": 100}
        subject.onSeekStepTapped(10)
        compare(subject.lastCommand.value, 100)
    }
    function test_spotify_seek_forward_clamps_at_duration() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "playing": true, "track": {"position_ms": 70000, "duration_ms": 72400}}
        subject.onSeekStepTapped(10)
        // duration_ms=72400 -> 72.4s -> clamped target in ms = 72400
        compare(subject.lastSpotifyCommand.value, 72400)
    }

    // Normal, unclamped step in both directions.
    function test_local_seek_step_normal_case() {
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"title": "A", "provider": "local"}], "position": 50, "duration": 100}
        subject.onSeekStepTapped(10)
        compare(subject.lastCommand.value, 60)
        subject.onSeekStepTapped(-10)
        compare(subject.lastCommand.value, 40)
    }
    function test_spotify_seek_step_normal_case_uses_milliseconds() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "playing": true, "track": {"position_ms": 30000, "duration_ms": 72400}}
        subject.onSeekStepTapped(10)
        compare(subject.lastSpotifyCommand.value, 40000)
    }
}
