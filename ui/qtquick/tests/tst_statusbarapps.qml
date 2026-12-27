import QtQuick
import QtTest
import ".."

Item {
    width: 800; height: 480

    Item {
        id: host
        width: 800
        property color panelColor: "black"
        property color cardColor: "black"
        property color lineColor: "gray"
        property color statusTextColor: "white"
        property bool parentalLocked: false
        property bool standbyBlack: false
        property bool screensaverActive: false
        property var ringingAlarm: null
        property var calls: []
        property string opened: ""
        function trUi(key) { return key }
        function openStatusBarApp(id) { opened = id }
        function requestJson(method, path, body, ok, fail) {
            calls.push({method: method, path: path, body: body})
            if (method === "GET") {
                var items = []
                for (var i = 0; i < 5; ++i) items.push({id: "community.a" + i, symbol: "star", label: "A" + i, text: "<b>1</b>", tap: true, long: i === 0})
                ok({items: items})
            } else ok(body.press === "tap" ? {do: "open", id: "community.a0"} : {do: "info", label: "A0", text: "<i>x</i>"})
        }
    }

    StatusBarApps { id: bar; host: host }

    TestCase {
        name: "StatusBarApps"
        when: windowShown

        function test_loadsOnRevisionAndKeepsThreeVisible() {
            bar.revision = 1
            compare(bar.items.length, 5)
            compare(bar.shown, 3)
            verify(findChild(bar, "statusbar-more").visible)
            host.width = 480
            compare(bar.shown, 1)
            host.width = 800
        }

        function test_coveredDisplayClosesPopups() {
            bar.revision = 3
            bar.press(bar.items[0], "long")
            verify(bar.notice !== null)
            host.standbyBlack = true
            compare(bar.notice, null)
            bar.press(bar.items[0], "long")
            compare(bar.notice, null)
            host.standbyBlack = false
        }

        function test_pressActions() {
            bar.revision = 2
            bar.press(bar.items[0], "tap")
            compare(host.opened, "community.a0")
            bar.press(bar.items[0], "long")
            compare(bar.notice.text, "<i>x</i>")
            var count = host.calls.length
            bar.press(bar.items[1], "long") // none declared
            compare(host.calls.length, count)
        }
    }
}
