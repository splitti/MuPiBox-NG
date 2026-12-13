import QtQuick 2.15
import QtTest 1.2
import ".." as Ui

TestCase {
    id: screen
    name: "SnowEffect"
    width: 800
    height: 480
    visible: true
    when: windowShown
    property int taps: 0

    MouseArea {
        anchors.fill: parent
        onClicked: screen.taps++
    }
    Ui.SnowEffect {
        id: snow
        anchors.fill: parent
        z: 5
    }
    function init() {
        snow.mode = "off"
        snow.allowed = false
        snow.december = false
    }
    function test_lifecycleAndTouch() {
        snow.allowed = true
        verify(!snow.flakesLoaded)
        snow.mode = "december"
        verify(!snow.flakesLoaded)
        snow.december = true
        tryCompare(snow, "flakesLoaded", true)
        let before = taps
        mouseClick(screen, 400, 240)
        compare(taps, before + 1)
        snow.allowed = false
        tryCompare(snow, "flakesLoaded", false)
        snow.mode = "always"
        snow.december = false
        snow.allowed = true
        tryCompare(snow, "flakesLoaded", true)
        snow.mode = "off"
        tryCompare(snow, "flakesLoaded", false)
    }
    function test_continuousRandomMotion() {
        snow.mode = "always"
        snow.allowed = true
        tryCompare(snow, "flakesLoaded", true)
        const first = findChild(snow, "snow-flake-0")
        const last = findChild(snow, "snow-flake-23")
        verify(first && last)
        verify(last.progress > first.progress)
        const initialProgress = first.progress
        const originalX = last.seedX
        // The last flake begins at the bottom and respawns within 1.25s.
        tryVerify(() => last.seedX !== originalX, 3000)
        verify(first.progress > initialProgress)
        verify(snow.flakesLoaded)
        verify(first.fullDuration >= 15000 && first.fullDuration < 30000)
        verify(last.diameter >= 2 && last.diameter < 7)
        compare(findChild(snow, "snow-flake-24"), null)
        snow.allowed = false
        tryCompare(snow, "flakesLoaded", false)
        compare(findChild(snow, "snow-flake-0"), null)
    }
}
