import QtQuick
import QtTest
import "../game"
import "../UiStrings.js" as UiStrings

Item {
    width: 800
    height: 480
    LinksPage {
        id: page
        anchors.fill: parent
        title: "Links"
        tr: function(key) { return UiStrings.text("de", key) }
    }
    SignalSpy { id: exitSpy; target: page; signalName: "exitRequested" }
    TestCase {
        name: "LinksPage"
        when: windowShown
        function init() {
            // Nothing answers here; every test sets what the box would say.
            page.apiBase = "http://127.0.0.1:1"
            page.requested = true
            tryVerify(function() { return page.failure !== "" })
            page.failure = ""
            page.loaded = true
            exitSpy.clear()
        }
        function cleanup() { page.requested = false }
        function message() { return findChild(page, "linksMessage").text }
        function test_empty_list_points_to_the_parents() {
            compare(message(), UiStrings.text("de", "links.empty"))
        }
        function test_tiles_and_back() {
            page.entries = [{id: "1", title: "KiKA <b>x</b>", symbol: "star"}, {id: "2", title: "Lexikon", symbol: ""}]
            compare(message(), "")
            compare(findChild(page, "linksGrid").count, 2)
            mouseClick(findChild(page, "linksBackButton"))
            compare(exitSpy.count, 1)
        }
        function test_every_answer_has_a_text() {
            var codes = ["blocked", "memory", "page_memory", "app_unavailable", "permission_required", "not_approved",
                         "runtime_unavailable", "launcher_unavailable", "launcher_rejected", "busy", "settings", "failed", "anything"]
            for (var i = 0; i < codes.length; i++) {
                page.failure = codes[i]
                verify(message() !== "" && message().indexOf("links.") !== 0, codes[i])
            }
            // Back first returns to the list, then leaves the app.
            page.back()
            compare(page.failure, "")
            compare(exitSpy.count, 0)
            page.back()
            compare(exitSpy.count, 1)
        }
        function test_back_and_leaving_always_end_the_page() {
            for (var leave = 0; leave < 2; leave++) {
                var ended = 0
                page.requested = true
                page.socketID = "0123456789abcdef0123456789abcdef"
                page.session = {abort: function() { ended++ }}
                page.pageVisible = true
                compare(page.pageOpen, false)
                if (leave) page.requested = false
                else page.closePage()
                compare(ended, 1)
                compare(page.session, null)
                compare(page.pageVisible, false)
            }
        }
        // Removing the compositor below a connected window crashes the interface.
        function test_display_outlives_the_browser() {
            page.displaySource = Qt.resolvedUrl("FakeGuestDisplay.qml")
            page.openPage("1")
            verify(page.pageOpen)
            var display = findChild(page, "linksDisplay")
            var fake = display.item
            verify(fake !== null)
            var ended = 0
            page.session = {abort: function() { ended++ }}
            fake.guestToplevel = {}
            fake.firstBuffer()
            verify(page.pageVisible)
            page.back()
            compare(ended, 1)
            compare(page.pageOpen, false)
            wait(600)
            compare(display.item, fake)
            // A tap meanwhile is kept, Back forgets it again.
            page.openPage("2")
            compare(message(), UiStrings.text("de", "links.opening"))
            page.back()
            compare(page.pendingLink, "")
            compare(exitSpy.count, 0)
            page.openPage("2")
            var before = page.socketID
            fake.guestToplevel = null
            fake.disconnected()
            compare(display.item, fake)
            tryVerify(function() { return page.socketID !== before && display.item && !page.closing })
            page.closePage()
            tryCompare(display, "item", null)
            compare(page.pageOpen, false)
            page.displaySource = "guest/GuestDisplay.qml"
        }
        function test_missing_compositor_is_explained() {
            // Where the module exists the page waits for the browser instead.
            page.openPage("1")
            if (!page.pageOpen) compare(message(), UiStrings.text("de", "links.unavailable"))
            else compare(message(), UiStrings.text("de", "links.opening"))
        }
        function test_unreadable_answer() {
            compare(page.responseCode("<html>"), "failed")
            compare(page.responseCode("{\"code\":\"blocked\"}"), "blocked")
        }
    }
}
