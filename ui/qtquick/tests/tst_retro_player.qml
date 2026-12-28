import QtQuick
import QtTest
import ".." as Ui

// Every tap on the retro player must reach the same function the normal
// player uses; the stub records what was called.
TestCase {
    id: testCase
    name: "RetroPlayer"
    width: 825
    height: 480
    visible: true
    when: windowShown

    QtObject {
        id: stub
        property var calls: []
        property bool playing: true
        property var playerState: ({"index": 0, "folder_id": "f", "queue": [{"title": "one"}, {"title": "two"}]})
        property bool showSpotifyBar: false
        property bool sendspinDisplayed: false
        property bool standbyBlack: false
        property bool screensaverActive: false
        // Like the app: while one command runs, the next one is dropped.
        property bool pending: false
        property bool music: true
        function note(value) { if (!pending) calls = calls.concat([value]) }
        function isCurrentlyPlaying() { return playing }
        function currentDurationSeconds() { return 200 }
        function interpolatedPositionSeconds() { return 75 }
        function currentDisplayTitle() { return "Titel" }
        function currentDisplaySubtitle() { return "" }
        function currentVolumePercent() { return 50 }
        function playModeState() { return {"shuffle": false, "repeat": "off"} }
        function transportEnabled() { return true }
        function seekEnabled() { return true }
        function previousNextSupported() { return true }
        function playModesSupported() { return music }
        function onPreviousTapped() { note("previous") }
        function onToggleTapped() { note("toggle"); pending = true }
        function onNextTapped() { note("next") }
        function onSeekTapped(x, w) { note("seek " + Math.round(x / w * 100)) }
        function setStatusVolumePercent(p) { note("volume " + p) }
        function playModeCommand(c) { note(c.action) }
        function command(c) { note(c.action + " " + c.item_index) }
    }

    Ui.RetroPlayer {
        id: player
        anchors.fill: parent
        app: stub
        skin: ({"version": 1, "files": {"main.bmp": [275, 116], "cbuttons.bmp": [136, 36],
                "shufrep.bmp": [92, 85], "posbar.bmp": [307, 10], "volume.bmp": [68, 433]},
                "playlist": {"normal": "#00FF00", "current": "#FFFFFF", "background": "#000000", "selected": "#0000C6"}})
        base: ""
    }

    function init() { stub.pending = false; stub.music = true; stub.calls = []; stub.playing = true; player.rewindAfterPause = false }
    function answered() { stub.playing = false; stub.pending = false }

    // Positions are those of the 275 x 116 window, which is 3x here.
    function tap(x, y) { mouseClick(player, x * 3, y * 3) }

    function test_transport() {
        compare(player.zoom, 3)
        tap(27, 97); tap(73, 97); tap(119, 97)
        compare(stub.calls, ["previous", "toggle"])
        answered()
        tap(119, 97)
        compare(stub.calls, ["previous", "toggle", "next"])
    }
    function test_play_only_when_paused() {
        tap(50, 97)
        compare(stub.calls, [])
        stub.playing = false
        tap(50, 97)
        compare(stub.calls, ["toggle"])
    }
    function test_stop_pauses_then_rewinds_music() {
        tap(96, 97)
        compare(stub.calls, ["toggle"])
        answered()
        compare(stub.calls, ["toggle", "seek 0"])
    }
    function test_stop_keeps_the_place_in_audio_books() {
        stub.music = false
        tap(96, 97)
        answered()
        compare(stub.calls, ["toggle"])
    }
    function test_modes() {
        tap(187, 96); tap(224, 96)
        compare(stub.calls, ["shuffle", "repeat"])
    }
    function test_sliders() {
        tap(16 + 14 + 110, 77)
        tap(107 + 7 + 54, 63)
        compare(stub.calls, ["seek 50", "volume 100"])
    }
    function test_playlist() {
        var list = findChild(player, "retro-playlist")
        verify(list.visible)
        var row = list.itemAtIndex(1)
        mouseClick(row, row.width / 2, row.height / 2)
        compare(stub.calls, ["resume 1"])
    }
}
