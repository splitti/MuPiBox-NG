import QtQuick 2.15
import QtTest 1.2

// Mirrors the box-volume selection and normalized game-level binding in
// App.qml; game audio and both status readouts share the same percentage.
TestCase {
    name: "GameVolume"

    QtObject {
        id: subject
        property int localVolume: 26
        property int spotifyVolume: 35
        property int maxVolume: 60
        property bool showSpotifyBar: false

        function currentVolumePercent() {
            var volume = showSpotifyBar ? spotifyVolume : localVolume
            return Math.max(0, Math.min(100, Math.round(volume / Math.max(1, maxVolume) * 100)))
        }
        function gamesVolumePercent() { return currentVolumePercent() }
    }

    function test_local_game_follows_box_volume() {
        subject.showSpotifyBar = false
        subject.localVolume = 26
        subject.maxVolume = 60
        compare(subject.gamesVolumePercent(), 43)
        subject.localVolume = 3
        compare(subject.gamesVolumePercent(), 5)
        subject.localVolume = 0
        compare(subject.gamesVolumePercent(), 0)
    }

    function test_spotify_game_follows_active_box_volume() {
        subject.showSpotifyBar = true
        subject.spotifyVolume = 26
        subject.maxVolume = 60
        compare(subject.gamesVolumePercent(), 43)
        subject.spotifyVolume = 36
        compare(subject.gamesVolumePercent(), 60)
    }

    function test_global_safety_ceiling_applies_to_game_display() {
        subject.showSpotifyBar = false
        subject.localVolume = 60
        subject.maxVolume = 60
        compare(subject.gamesVolumePercent(), 100)
        subject.maxVolume = 80
        compare(subject.gamesVolumePercent(), 75)
    }
}
