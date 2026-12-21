import QtQuick
import QtTest
import ".." as Ui

TestCase {
    id: test
    name: "WifiSavedTouch"
    width: 800
    height: 480
    visible: true
    when: windowShown
    Ui.App { id: app; anchors.fill: parent }
    Component {
        id: underlying
        MouseArea {
            anchors.fill: parent
            z: 84
            property int clicks: 0
            onClicked: clicks++
        }
    }
    function init() {
        app.wifiPanelVisible = true
        app.wifiBusy = false
        app.wifiSelectedSSID = ""
        app.wifiSelectedSaved = false
        app.wifiChangePassword = false
        app.wifiPassword = ""
        app.wifiSavedSSIDs = ["Demo1 net Wörter"]
        app.wifiNetworks = [
            {"ssid":"Demo1 net Wörter","security":"WPA2","interface":"wlan0","signal_percent":80},
            {"ssid":"Other","security":"WPA2","interface":"wlan0","signal_percent":70}
        ]
        wait(30)
    }
    function cleanup() {
        var kb = findChild(app, "wifi-keyboard")
        kb.target = null
        app.wifiPanelVisible = false
        wait(180)
    }
    function test_saved_and_password_change() {
        var panel = findChild(app, "wifi-panel")
        var kb = findChild(app, "wifi-keyboard")
        mouseClick(panel, 55, 90)
        compare(app.wifiSelectedSSID, "Demo1 net Wörter")
        verify(app.wifiUseSaved)
        verify(!kb.active)
        mouseClick(panel, 420, 140)
        verify(kb.active)
        verify(!app.wifiUseSaved)
        // Touch another network while typing: neither selection nor password mode changes.
        wait(180)
        mouseClick(panel, 55, 150)
        compare(app.wifiSelectedSSID, "Demo1 net Wörter")
        verify(kb.active)
        kb.cancelled()
        verify(app.wifiUseSaved)
        compare(app.wifiPassword, "")
    }
    function test_panel_consumes_taps_and_touch() {
        var panel = findChild(app, "wifi-panel")
        var probe = createTemporaryObject(underlying, panel.parent)
        mouseClick(panel, 355, 250)
        var touch = touchEvent(panel)
        touch.press(0,panel,355,250).commit()
        touch.release(0,panel,355,250).commit()
        compare(probe.clicks, 0)
        app.wifiPanelVisible = false
        mouseClick(probe, 355, 300)
        compare(probe.clicks, 1)
    }

    function networks(count, first) {
        var out = []
        for (var i = 0; i < count; i++) out.push({"ssid": (i === 0 && first) || "Net " + i, "security": "WPA2", "interface": "wlan0", "signal_percent": 60})
        return out
    }
    function test_refreshed_list_keeps_its_position() {
        var list = findChild(app, "wifi-network-list")
        app.wifiNetworks = networks(14, "")
        wait(30)
        list.contentY = 150
        app.replaceWifiNetworks(list, networks(15, "New phone"))
        compare(app.wifiNetworks[0].ssid, "New phone")
        compare(list.count, 15)
        compare(list.contentY, 150)
        wait(60)
        compare(list.contentY, 150)
        app.replaceWifiNetworks(list, networks(2, ""))
        wait(60)
        compare(list.contentY, 0)
    }
}
