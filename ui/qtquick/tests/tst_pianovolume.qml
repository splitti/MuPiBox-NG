import QtQuick 2.15
import QtTest 1.2

// Regression: piano volume shares the status bar's normalized box volume.
TestCase {
    name: "PianoVolume"

    QtObject {
        id: subject
        property real localVolume: 26
        property real spotifyVolume: 30
        property real maxVolume: 60
        property bool showSpotifyBar: false

        function currentVolumePercent() {
            var actual = showSpotifyBar ? spotifyVolume : localVolume
            return Math.max(0, Math.min(100, Math.round(actual / Math.max(1, maxVolume) * 100)))
        }
        function pianoVolumePercent() { return currentVolumePercent() }
    }

    function test_local_volume_tracks_shared_setting() {
        subject.showSpotifyBar = false
        subject.maxVolume = 60
        subject.localVolume = 26
        compare(subject.pianoVolumePercent(), 43)
        compare(subject.pianoVolumePercent(), subject.currentVolumePercent())
        subject.localVolume = 36
        compare(subject.pianoVolumePercent(), 60)
    }

    function test_spotify_volume_tracks_shared_setting() {
        subject.showSpotifyBar = true
        subject.maxVolume = 60
        subject.spotifyVolume = 30
        compare(subject.pianoVolumePercent(), 50)
        subject.spotifyVolume = 45
        compare(subject.pianoVolumePercent(), 75)
    }

    function test_muted_and_safety_cap() {
        subject.showSpotifyBar = false
        subject.localVolume = 0
        compare(subject.pianoVolumePercent(), 0)
        subject.localVolume = 80
        subject.maxVolume = 60
        compare(subject.pianoVolumePercent(), 100)
    }
}
