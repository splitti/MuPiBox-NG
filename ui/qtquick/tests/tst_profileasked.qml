import QtQuick
import QtTest
import ".."

TestCase {
    id: test
    name: "ProfileAsked"
    width: 480; height: 320
    when: windowShown
    visible: true

    ProfileSwitcher { id: dialog }
    SignalSpy { id: submitted; target: dialog; signalName: "submitRequested" }

    // A child's own button asks for that child's PIN, also with no list.
    function test_asked_child_enters_its_pin() {
        dialog.ask("mia")
        verify(dialog.opened && dialog.asked)
        compare(dialog.selectedId, "mia")
        for (var digit of ["1", "2", "3", "4"]) dialog.enterDigit(digit)
        compare(submitted.count, 1)
        compare(submitted.signalArguments[0][0] + " " + submitted.signalArguments[0][1], "mia 1234")
        dialog.close()
        verify(!dialog.asked)
        dialog.open()
        verify(!dialog.asked, "the list, not the last child")
        compare(dialog.selectedId, "")
    }
}
