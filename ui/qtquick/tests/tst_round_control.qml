import QtQuick
import QtTest
import ".." as Ui

// The round control must call what the normal buttons call, and must never
// leave the box winding.
TestCase {
    id: testCase
    name: "RoundControl"
    width: 320
    height: 346
    visible: true
    when: windowShown

    QtObject {
        id: stub
        property var calls: []
        property bool standbyBlack: false
        property bool screensaverActive: false
        property bool music: true
        property color textColor: "#ffffff"
        property string uiFont: "DejaVu Sans"
        property int seekStepSeconds: 10
        function note(value) { calls = calls.concat([value]) }
        function themeIconURL(name) { return "" }
        function paintPlayerIcon(ctx, w, h, kind, color) {}
        function isCurrentlyPlaying() { return true }
        function currentDurationSeconds() { return 200 }
        function interpolatedPositionSeconds() { return 50 }
        function playModeState() { return {"shuffle": false, "repeat": "off"} }
        function playModesSupported() { return music }
        function previousNextSupported() { return true }
        function transportEnabled() { return true }
        function seekEnabled() { return true }
        function onPreviousTapped() { note("previous") }
        function onNextTapped() { note("next") }
        function onToggleTapped() { note("toggle") }
        function onVolumeStepTapped(d) { note("volume " + d) }
        function onSeekStepTapped(d) { note("step " + d) }
        function onSeekTapped(x, w) { note("seek " + Math.round(x / w * 100)) }
        function holdFast(on) { note("fast " + on) }
        function playModeCommand(p) { note(p.action) }
    }

    Ui.RoundControl {
        id: dial
        anchors.fill: parent
        app: stub
        holdMs: 150
    }

    // Points in the dial's square of 320.
    function init() { dial.visible = true; dial.second = false; stub.standbyBlack = false; stub.music = true; stub.calls = [] }
    function at(x, y) { return Qt.point((dial.width - dial.size) / 2 + x, y) }
    function tap(x, y) { var p = at(x, y); mouseClick(dial, p.x, p.y) }

    function test_wedges_and_centre() {
        tap(160, 60); tap(160, 260); tap(60, 160); tap(260, 160); tap(160, 160)
        compare(stub.calls, ["volume 1", "volume -1", "previous", "next", "toggle"])
    }
    function test_volume_repeats_while_held() {
        var p = at(160, 60)
        mousePress(dial, p.x, p.y); wait(850); mouseRelease(dial, p.x, p.y)
        verify(stub.calls.length >= 2)
        var n = stub.calls.length
        wait(400)
        compare(stub.calls.length, n)
    }
    function test_pull_right_winds_until_released() {
        var p = at(250, 160), out = at(318, 160)
        mousePress(dial, p.x, p.y); mouseMove(dial, out.x, out.y)
        compare(stub.calls, ["fast true"])
        mouseRelease(dial, out.x, out.y)
        compare(stub.calls, ["fast true", "fast false"])
    }
    function test_winding_ends_when_hidden_or_in_standby() {
        var p = at(250, 160), out = at(318, 160)
        mousePress(dial, p.x, p.y); mouseMove(dial, out.x, out.y)
        stub.standbyBlack = true
        compare(stub.calls, ["fast true", "fast false"])
        mouseRelease(dial, out.x, out.y)
        compare(stub.calls.length, 2)
        stub.standbyBlack = false; stub.calls = []
        mousePress(dial, p.x, p.y); mouseMove(dial, out.x, out.y)
        dial.visible = false
        compare(stub.calls, ["fast true", "fast false"])
        mouseRelease(dial, out.x, out.y)
    }
    function test_pull_left_steps_back_once() {
        var p = at(70, 160), out = at(2, 160)
        mousePress(dial, p.x, p.y); mouseMove(dial, out.x, out.y); mouseMove(dial, out.x + 1, out.y); mouseRelease(dial, out.x, out.y)
        compare(stub.calls, ["step -10"])
    }
    function test_ring_seeks_on_release_and_stops_at_the_top() {
        var p = at(299, 160)
        mousePress(dial, p.x, p.y); compare(stub.calls, [])
        var low = at(160, 299)
        mouseMove(dial, low.x, low.y); mouseRelease(dial, low.x, low.y)
        compare(stub.calls, ["seek 50"])
        stub.calls = []
        var left = at(140, 22), right = at(180, 22)
        mousePress(dial, left.x, left.y); mouseMove(dial, right.x, right.y); mouseRelease(dial, right.x, right.y)
        compare(stub.calls, ["seek 100"])
    }
    function test_centre_held_shows_shuffle_and_repeat() {
        var c = at(160, 160)
        mousePress(dial, c.x, c.y); wait(300); mouseRelease(dial, c.x, c.y)
        verify(dial.second)
        compare(stub.calls, [])
        tap(160, 60); tap(160, 260)
        compare(stub.calls, ["shuffle", "repeat"])
        // The centre shows play or pause, so that is what it does.
        tap(160, 160)
        verify(dial.second)
        compare(stub.calls, ["shuffle", "repeat", "toggle"])
        tap(60, 160)
        verify(!dial.second)
        compare(stub.calls.length, 3)
    }
    // Lifted outside the dial, the opening press must not swallow the next tap.
    function test_second_set_opened_and_left_sideways() {
        var c = at(160, 160), out = at(2, 2)
        mousePress(dial, c.x, c.y); wait(300); mouseMove(dial, out.x, out.y); mouseRelease(dial, out.x, out.y)
        verify(dial.second)
        tap(160, 160)
        compare(stub.calls, ["toggle"])
    }
    function test_without_play_modes_the_centre_just_toggles() {
        stub.music = false
        var c = at(160, 160)
        mousePress(dial, c.x, c.y); wait(300); mouseRelease(dial, c.x, c.y)
        verify(!dial.second)
        compare(stub.calls, ["toggle"])
    }
}
