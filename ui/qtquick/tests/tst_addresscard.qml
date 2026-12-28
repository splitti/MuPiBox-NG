import QtQuick
import QtTest
import ".."

TestCase {
    id: test
    name: "AddressCard"
    width: 480; height: 320
    when: windowShown
    visible: true

    AddressCard { id: card; anchors.fill: parent }

    function test_shows_and_closes() {
        verify(!card.visible)
        card.show("http://192.0.2.5:8090/", "", 100)
        verify(card.visible)
        compare(findChild(card, "address-text").text, "http://192.0.2.5:8090/")
        verify(!findChild(card, "address-qr").visible, "no code without a source")
        mouseClick(card, 5, 5)
        verify(!card.visible)
    }
    function test_closes_by_itself() {
        card.show("x", "", 2000)
        tryCompare(card, "visible", false, 4000)
    }
}
