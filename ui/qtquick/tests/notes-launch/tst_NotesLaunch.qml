import QtQuick
import QtTest

Item {
    width: 800
    height: 480
    NotesGuestPage { id: page; anchors.fill: parent }
    SignalSpy { id: exitSpy; target: page; signalName: "exitRequested" }
    TestCase {
        name: "NotesLaunch"
        when: windowShown
        function init() {
            page.requested = false
            exitSpy.clear()
        }
        function cleanup() { page.requested = false }
        function test_failure_retry_and_back() {
            page.requested = true
            var oldSocket = page.socketID
            verify(page.displayEnabled)
            compare(oldSocket.length, 32)
            page.fail("qt_approval_required")
            compare(page.failureCode, "qt_approval_required")
            verify(!page.displayEnabled)
            compare(exitSpy.count, 0)
            var retry = findChild(page, "notesRetryButton")
            verify(retry && retry.visible)
            mouseClick(retry)
            verify(page.socketID !== oldSocket)
            compare(page.failureCode, "")
            verify(page.displayEnabled)
            page.fail("startup_timeout")
            compare(page.failureCode, "startup_timeout")
            page.back()
            compare(exitSpy.count, 1)
        }
        function test_cancel_aborts_request() {
            page.requested = true
            var calls = 0
            page.guestRequest = {abort: function() { calls++ }}
            page.fail("early_exit")
            compare(calls, 1)
            compare(page.guestRequest, null)
            verify(!page.receivedImage)
            verify(!page.displayEnabled)
            page.requested = false
            compare(page.failureCode, "")
            compare(calls, 1)
        }
        // Removing the compositor below a connected window crashes the interface.
        function test_display_outlives_the_game() {
            page.requested = true
            verify(page.displayEnabled)
            var fake = findChild(page, "guestDisplayStub")
            verify(fake !== null)
            page.guestRequest = {abort: function() {}}
            fake.guestToplevel = {}
            page.receivedImage = true
            page.fail("early_exit")
            compare(page.failureCode, "early_exit")
            wait(600)
            verify(page.displayEnabled)
            // Trying again waits for the old window.
            var oldSocket = page.socketID
            page.begin()
            compare(page.failureCode, "")
            compare(page.socketID, oldSocket)
            fake.guestToplevel = null
            fake.disconnected()
            verify(page.displayEnabled)
            tryVerify(function() { return page.socketID !== oldSocket && !page.removing && page.displayEnabled })
            page.requested = false
            verify(!page.displayEnabled)
        }
        function test_hidden_back_does_not_remove_failure_escape() {
            page.showBackButton = false
            page.requested = true
            page.fail("runtime_unavailable")
            var backButton = findChild(page, "notesErrorBackButton")
            verify(backButton && backButton.visible)
            mouseClick(backButton)
            compare(exitSpy.count, 1)
            page.showBackButton = true
        }
    }
}
