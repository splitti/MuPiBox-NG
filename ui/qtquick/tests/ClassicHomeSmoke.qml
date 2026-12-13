import QtQuick
import QtQuick.Window
import ".." as Ui

// The fixture is a dummy credential for the request double below.
// Every power request terminates in this test double.
Window {
    id: screen
    visible: true; width: 800; height: 480
    property int step: 0
    property double centerDeadline: 0
    property int cancelled: 0
    property bool rejectPower: false
    property var sent: []
    property string feedback: ""
    property var categoryData: [
        {id:"music",rows:[{items:[{title:"Album"},{title:"Second"},{title:"Third"},{title:"Fourth"}]}]},
        {id:"stories",rows:[{items:[{title:"Story"}]}]}
    ]
    QtObject {
        id: host
        property bool backendOnline: true
        property bool pending: false
        property color cardColor: "#28384c"
        property color accentColor: "gold"
        property color statusTextColor: "white"
        property color textColor: "white"
        property string coverPlaceholderSource: ""
        property real uiScale: 1
        function localized(labels, fallback) { return fallback }
        function trUi(key) { return key }
        function categoryItems(category) { return category.rows[0].items }
        function coverUrl(url) { return url }
        function providerLocked(media) { return false }
        function itemAvailable(media) { return true }
        function activateHomeItem(media, cover) { screen.feedback = media.title }
        function requestJson(method, path, body, done, failed, timeout, headers) {
            if (method !== "POST" || path !== "/api/admin/system/power" ||
                headers["X-MuPiBox-Display-Power"] !== "69a102ce-71bf-4bed-a744-7e2027eafb40")
                throw Error("wrong native power request")
            screen.sent.push(body.action)
            if (screen.rejectPower) failed(503); else done()
        }
    }
    Ui.ClassicHome { id: home; anchors.fill: parent; host: host; categories: screen.categoryData; symbols: ({}) }
    Ui.DisplayPowerMenu {
        id: power
        anchors.fill: parent; visible: false; host: host
        onClosed: screen.cancelled++
        capabilityFile: Qt.resolvedUrl("classic-power-test.txt")
    }
    function named(parent, name) {
        if (parent.objectName === name) return parent
        for (const child of (parent.children || [])) {
            const found = named(child, name)
            if (found) return found
        }
        return null
    }
    function button(parent, key) {
        if (parent.text === "power." + key && parent.clicked) return parent
        for (const child of (parent.children || [])) {
            const found = button(child, key)
            if (found) return found
        }
        return null
    }
    function check(ok, label) { if (!ok) throw Error(label) }
    Timer {
        interval: 150; repeat: true; running: true
        onTriggered: {
            try {
                switch (screen.step++) {
                case 0:
                    screen.check(home.tabs.length === 2 && home.items[0].title === "Album", "initial categories")
                    home.selectedId = "stories"
                    break
                case 1:
                    screen.check(home.items[0].title === "Story", "category switch")
                    home.symbols = {"music":"moon"}
                    break
                case 2:
                    screen.check(home.tabs.length === 1 && home.currentCategory.id === "music", "filtered selection")
                    home.symbols = {"missing":"book"}
                    break
                case 3:
                    screen.check(!home.tabs.length && !home.items.length, "deleted category must not expose other media")
                    power.submit()
                    screen.check(!screen.sent.length, "opening menu cannot schedule power")
                    screen.button(power, "poweroff").clicked()
                    screen.check(!screen.sent.length, "selecting shutdown still awaits confirmation")
                    screen.button(power, "cancel").clicked()
                    screen.check(screen.cancelled === 1 && !screen.sent.length, "cancel must not send")
                    power.action = ""
                    screen.rejectPower = true
                    screen.button(power, "poweroff").clicked()
                    screen.button(power, "confirm").clicked()
                    screen.check(!power.sending && power.feedback === "power.failed" && screen.sent.join() === "poweroff", "poweroff failure must be recoverable")
                    screen.rejectPower = false
                    screen.button(power, "reboot").clicked()
                    screen.button(power, "confirm").clicked()
                    power.submit()
                    screen.check(screen.sent.join() === "poweroff,reboot" && power.sending, "confirmed reboot dispatched once")
                    home.symbols = {music:"star"}
                    break
                case 4: {
                    const strip = screen.named(home, "classic-cover-strip")
                    screen.check(strip.count === 4 && strip.currentIndex === 0, "initial stage")
                    const side = strip.itemAtIndex(1)
                    screen.check(!!side, "next cover visible")
                    screen.feedback = ""
                    screen.centerDeadline = Date.now() + 2500
                    side.activate()
                    screen.check(strip.currentIndex === 1 && !screen.feedback, "first tap must only center")
                    break
                }
                case 5: {
                    const strip = screen.named(home, "classic-cover-strip")
                    const center = strip.itemAtIndex(1)
                    const centered = Math.abs(center.x + center.width / 2 - strip.contentX - strip.width / 2) < 3
                    if (!centered && Date.now() < screen.centerDeadline) {
                        screen.step = 5
                        break
                    }
                    screen.check(centered, "cover centered")
                    center.activate()
                    screen.check(screen.feedback === "Second", "second tap opens centered cover")
                    home.layout = "three"
                    break
                }
                case 6: {
                    const strip = screen.named(home, "classic-cover-strip")
                    screen.check(Math.abs(strip.itemAtIndex(2).width * 3 - strip.width) < 1, "three covers across")
                    strip.itemAtIndex(2).activate()
                    screen.check(screen.feedback === "Third", "one tap opens row cover")
                    home.layout = "grid"
                    break
                }
                case 7:
                    screen.check(screen.named(home, "classic-covers").count === 4 && !screen.named(home, "classic-cover-strip").count, "only grid delegates are active")
                    console.log("CLASSIC_HOME_SMOKE_OK")
                    Qt.exit(0)
                }
            } catch (e) { console.error(e); Qt.exit(1) }
        }
    }
}
