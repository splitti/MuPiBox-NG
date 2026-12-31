import QtQuick
import QtTest
import ".."

TestCase {
    id: test
    name: "UpdateWait"
    width: 800; height: 480
    when: windowShown
    visible: true
    property int touched: 0

    Item {
        id: box
        width: 800; height: 480
        MouseArea { anchors.fill: parent; onPressed: test.touched++ }
        Loader {
            id: loader
            anchors.fill: parent
            active: false
            sourceComponent: UpdateWait { message: "Updating"; hint: "Please wait and do not switch off" }
        }
    }

    function test_covers_everything_and_goes_away() {
        mouseClick(box, 400, 100); compare(test.touched, 1)
        loader.active = true
        mouseClick(box, 400, 100); compare(test.touched, 1, "nothing behind it can be touched")
        var dots = findChild(loader, "update-wait-dots")
        verify(dots.running && dots.visible)
        loader.active = false
        mouseClick(box, 400, 100); compare(test.touched, 2)
    }
    function test_fits_data() { return [{w: 800, h: 480}, {w: 480, h: 800}, {w: 320, h: 240}, {w: 1920, h: 1080}] }
    function test_fits(size) {
        box.width = size.w; box.height = size.h; loader.active = true
        var card = findChild(loader, "update-wait-card"), text = findChild(loader, "update-wait-message")
        verify(card.x >= 0 && card.y >= 0 && card.x + card.width <= size.w && card.y + card.height <= size.h)
        verify(text.width > 100 && text.height < card.height)
        loader.active = false; box.width = 800; box.height = 480
    }
}
