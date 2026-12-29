import QtQuick
import QtTest
import ".."

TestCase {
    id: test
    name: "PlayModeButton"
    width: 200; height: 100
    when: windowShown
    visible: true

    PlayModeButton { id: button; width: 58; glyph: "\u21c4"; activeColor: "#ff0000"; idleColor: "#000000" }
    SignalSpy { id: tapped; target: button; signalName: "tapped" }

    function test_tap_and_state() {
        waitForRendering(button)
        compare(button.height, button.width)
        verify(Qt.colorEqual(button.color, "#000000"))
        mouseClick(button)
        compare(tapped.count, 1)
        button.active = true
        verify(Qt.colorEqual(button.color, "#ff0000"))
        button.enabled = false
        mouseClick(button)
        compare(tapped.count, 1)
    }
}
