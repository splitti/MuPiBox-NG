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

    SignalSpy {
        id: chosenSpy
        target: search
        signalName: "chosen"
    }

    function test_click_result_emits_selection_and_closes_search() {
        search.enabledByAdmin = true
        search.openSearch()
        var result = {display_name: "Test album", provider: "local-library"}
        search.results = [result]
        search.total = 1
        chosenSpy.clear()

        var list = findChild(search, "mediaSearchResults")
        verify(list)
        tryCompare(list, "count", 1)
        list.forceLayout()
        var row = list.itemAtIndex(0)
        verify(row)
        mouseClick(row)

        compare(chosenSpy.count, 1)
        compare(chosenSpy.signalArguments[0][0].display_name, result.display_name)
        compare(chosenSpy.signalArguments[0][0].provider, result.provider)
        compare(search.opened, false)
        compare(search.results.length, 0)
        compare(fakeKeyboard.target, null)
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
