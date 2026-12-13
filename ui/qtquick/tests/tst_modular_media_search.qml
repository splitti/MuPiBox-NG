import QtQuick 2.15
import QtTest 1.0
import ".." as UI

TestCase {
    name: "ModularMediaSearch"
    when: windowShown
    visible: true
    width: 800
    height: 480

    QtObject {
        id: fakeKeyboard
        property var target: null
        readonly property bool active: target !== null
    }

    UI.MediaSearchOverlay {
        id: search
        anchors.fill: parent
        keyboard: fakeKeyboard
        enabledByAdmin: false
        labels: ({placeholder:"Search media",hint:"Enter 2 characters",all:"All"})
    }

    function test_search_disabled_by_default() {
        search.enabledByAdmin = false
        search.closeSearch()
        search.openSearch()
        compare(search.opened, false)
        compare(search.visible, false)
        compare(fakeKeyboard.target, null)
    }

    function test_open_close_and_keyboard() {
        search.enabledByAdmin = true
        search.openSearch()
        verify(search.opened)
        verify(search.visible)
        verify(fakeKeyboard.active)
        search.closeSearch()
        compare(search.opened, false)
        compare(fakeKeyboard.target, null)
        compare(search.visible, false)
    }

    function test_disabling_closes_the_overlay() {
        search.enabledByAdmin = true
        search.openSearch()
        verify(search.opened)
        search.enabledByAdmin = false
        compare(search.opened, false)
        compare(search.visible, false)
        compare(fakeKeyboard.target, null)
    }
}
