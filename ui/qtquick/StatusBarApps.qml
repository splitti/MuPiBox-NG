import QtQuick
import QtQuick.Controls 2.15

// Symbols of approved apps in the status bar. The box decides what is shown and
// what a press does; app text is always shown as plain text.
Row {
    id: bar
    property var host
    property int revision: 0
    property var items: []
    property var notice: null
    readonly property int shown: host && host.width >= 800 ? 3 : 1
    // Popups sit above everything, so they close as soon as something must
    // cover the status bar.
    readonly property bool covered: !!(host && (host.parentalLocked || host.standbyBlack || host.screensaverActive || host.ringingAlarm))
    onCoveredChanged: if (covered) dismiss()
    function dismiss() { more.close(); notice = null }
    spacing: 8
    visible: items.length > 0

    onRevisionChanged: reload()
    function reload() {
        if (revision <= 0) return
        host.requestJson("GET", "/api/statusbar", null, function(data) {
            items = data && data.items ? data.items : []
        })
    }
    function press(item, kind) {
        more.close()
        if (covered) return
        if (kind === "tap" ? !item.tap : !item.long) return
        host.requestJson("POST", "/api/statusbar/" + item.id, {press: kind}, function(data) {
            if (data && data.do === "open") host.openStatusBarApp(data.id)
            else if (data && data.do === "info" && !covered) notice = {label: String(data.label || ""), text: String(data.text || "")}
        }, function() { notice = {label: item.label, text: host.trUi("power.failed")} })
    }

    component Chip: Rectangle {
        id: chip
        property var item
        property bool named: false
        Accessible.role: Accessible.Button
        Accessible.name: item ? item.label : ""
        width: Math.max(44, content.implicitWidth + 14)
        height: 44
        radius: 12
        color: bar.host.cardColor
        border.color: bar.host.lineColor
        Row {
            id: content
            anchors.centerIn: parent
            spacing: 5
            CategorySymbol { width: 20; height: 20; anchors.verticalCenter: parent.verticalCenter; ink: bar.host.statusTextColor; symbol: chip.item ? chip.item.symbol : "info" }
            Text {
                anchors.verticalCenter: parent.verticalCenter
                visible: text !== ""
                textFormat: Text.PlainText
                color: bar.host.statusTextColor
                font.pixelSize: 15
                text: !chip.item ? "" : chip.named ? chip.item.label + (chip.item.text ? "  " + chip.item.text : "") : chip.item.text || ""
            }
        }
        MouseArea {
            anchors.fill: parent
            // A handled press-and-hold does not also click.
            onClicked: bar.press(chip.item, "tap")
            onPressAndHold: bar.press(chip.item, "long")
        }
    }

    Repeater {
        model: bar.items.slice(0, bar.shown)
        delegate: Chip { required property var modelData; item: modelData }
    }
    Rectangle {
        objectName: "statusbar-more"
        visible: bar.items.length > bar.shown
        width: visible ? 44 : 0; height: 44; radius: 12
        color: bar.host ? bar.host.cardColor : "transparent"
        border.color: bar.host ? bar.host.lineColor : "transparent"
        Text { anchors.centerIn: parent; text: "…"; color: bar.host ? bar.host.statusTextColor : "white"; font.pixelSize: 20 }
        MouseArea { anchors.fill: parent; onClicked: more.open() }
    }

    Popup {
        id: more
        parent: Overlay.overlay
        anchors.centerIn: parent
        modal: true
        padding: 12
        Timer { interval: 15000; running: more.visible; onTriggered: more.close() }
        background: Rectangle { color: bar.host ? bar.host.panelColor : "black"; radius: 14 }
        contentItem: Column {
            spacing: 8
            Repeater {
                model: bar.items.slice(bar.shown)
                delegate: Chip { required property var modelData; item: modelData; named: true }
            }
        }
    }
    Popup {
        objectName: "statusbar-notice"
        parent: Overlay.overlay
        anchors.centerIn: parent
        visible: bar.notice !== null
        onClosed: bar.notice = null
        padding: 16
        background: Rectangle { color: bar.host ? bar.host.panelColor : "black"; radius: 14 }
        contentItem: Column {
            spacing: 8
            Text { textFormat: Text.PlainText; font.bold: true; font.pixelSize: 18; color: bar.host ? bar.host.statusTextColor : "white"; text: bar.notice ? bar.notice.label : "" }
            Text { textFormat: Text.PlainText; visible: text !== ""; font.pixelSize: 16; color: bar.host ? bar.host.statusTextColor : "white"; text: bar.notice ? bar.notice.text : "" }
        }
    }
    Timer { interval: 8000; running: bar.notice !== null; onTriggered: bar.notice = null }
}
