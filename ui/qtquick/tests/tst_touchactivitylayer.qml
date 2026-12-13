import QtQuick 2.15
import QtTest 1.2

// The idle sequences rely on a passive PointHandler in a full-screen layer
// above every control (touchActivityLayer in App.qml). This test pins the Qt
// delivery behaviour that design depends on: the layer sees taps and drags on
// MouseAreas (including preventStealing ones such as piano keys and the
// coloring canvas) while those controls keep receiving their own events.
// A handler inside the root item would only see touches on empty areas.
//
// Run with: qmltestrunner -input ui/qtquick/tests
Item {
    id: root
    width: 600; height: 200
    property int activity: 0
    property int rootTaps: 0
    property int areaPresses: 0
    property int areaClicks: 0

    TapHandler { onTapped: root.rootTaps++ }

    MouseArea {
        id: plain
        x: 0; y: 0; width: 200; height: 200
        onPressed: root.areaPresses++
        onClicked: root.areaClicks++
    }
    MouseArea {
        id: canvas
        x: 200; y: 0; width: 200; height: 200
        preventStealing: true
        onPressed: root.areaPresses++
    }
    Item {
        anchors.fill: parent
        z: 100000
        PointHandler { onActiveChanged: if (active) root.activity++ }
    }

    TestCase {
        name: "TouchActivityLayer"
        when: windowShown

        function init() {
            root.activity = 0; root.rootTaps = 0; root.areaPresses = 0; root.areaClicks = 0
        }

        function test_touch_tap_on_control_is_seen_and_still_works() {
            var t = touchEvent(plain)
            t.press(0, plain, 50, 50).commit()
            t.release(0, plain, 50, 50).commit()
            compare(root.activity, 1)
            compare(root.areaPresses, 1)
            compare(root.areaClicks, 1)
            compare(root.rootTaps, 0, "a root handler does not see touches on controls")
        }

        function test_touch_drag_on_prevent_stealing_canvas() {
            var t = touchEvent(canvas)
            t.press(0, canvas, 20, 20).commit()
            t.move(0, canvas, 80, 80).commit()
            t.release(0, canvas, 80, 80).commit()
            compare(root.activity, 1)
            compare(root.areaPresses, 1)
        }

        function test_mouse_click_on_control() {
            mouseClick(plain, 50, 50)
            compare(root.activity, 1)
            compare(root.areaClicks, 1)
        }

        function test_empty_area() {
            mouseClick(root, 550, 50)
            compare(root.activity, 1)
            compare(root.rootTaps, 1)
        }
    }
}
