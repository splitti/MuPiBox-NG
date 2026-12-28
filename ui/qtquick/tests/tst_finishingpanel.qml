import QtQuick
import QtTest
import ".."

TestCase {
    id: test
    name: "FinishingPanel"
    width: 480; height: 320
    when: windowShown
    visible: true

    FinishingPanel {
        id: panel
        anchors.fill: parent
        color: "#111827"
        heading: "This album may still finish"
        title: "A very long title that does not fit on a small display at all, not even nearly"
        pauseText: "Stop now"
    }
    SignalSpy { id: paused; target: panel; signalName: "pauseRequested" }
    SignalSpy { id: volume; target: panel; signalName: "volumeRequested" }

    function button(name) {
        var found = findChild(panel, name)
        verify(found !== null, name)
        var place = found.mapToItem(panel, 0, 0)
        verify(place.x >= 0 && place.y >= 0 && place.x + found.width <= panel.width && place.y + found.height <= panel.height, name + " is on the display")
        return found
    }
    function test_stop_and_volume_stay_reachable() {
        waitForRendering(panel)
        mouseClick(button("finishing-pause"))
        compare(paused.count, 1)
        mouseClick(button("finishing-quieter"))
        compare(volume.signalArguments[0][0], -1)
        mouseClick(button("finishing-louder"))
        compare(volume.signalArguments[1][0], 1)
    }
}
