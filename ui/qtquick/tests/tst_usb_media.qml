import QtQuick 2.15
import QtTest 1.0
import ".." as UI

TestCase {
    name: "UsbMedia"
    when: windowShown
    visible: true
    width: 800
    height: 480

    UI.UsbMediaOverlay {
        id: menu
        anchors.fill: parent
        readingText: "Reading"
    }
    SignalSpy { id: picked; target: menu; signalName: "chosen" }

    function test_lists_each_stick_and_chooses_one() {
        menu.items = [{title: "Kids"}, {title: "Songs"}]
        menu.reading = false
        menu.opened = true
        var rows = []
        function walk(item) {
            if (item.objectName === "usb-media-item") rows.push(item)
            for (var i = 0; i < item.children.length; i++) walk(item.children[i])
        }
        walk(menu)
        compare(rows.length, 2)
        verify(rows[0].height >= 48)
        mouseClick(rows[1])
        compare(picked.count, 1)
        compare(picked.signalArguments[0][0].title, "Songs")
        compare(menu.opened, false)
    }

    function test_tap_outside_closes() {
        menu.opened = true
        mouseClick(menu, 20, 400)
        compare(menu.opened, false)
    }
}
