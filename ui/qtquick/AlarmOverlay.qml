import QtQuick
import QtQuick.Controls

// Covers everything while an alarm rings, the parental lock and the
// screensaver included. Whoever stands at the box may silence it.
Rectangle {
    id: overlay
    required property var host
    // {id, label, time} from the box
    property var alarm: ({})
    property bool sending: false
    color: "#f20b1020"
    MouseArea { anchors.fill: parent }
    // Neither dimming nor the screensaver may cover a ringing alarm.
    Timer { interval: 3000; repeat: true; running: true; triggeredOnStart: true; onTriggered: overlay.host.wakeDisplay() }

    function send(what) {
        if (sending) return
        sending = true
        host.requestJson("POST", "/api/alarms/" + what, {},
            function() { overlay.sending = false; host.alarmEnded() },
            function() { overlay.sending = false })
    }

    Column {
        width: Math.min(440, parent.width - 32)
        anchors.centerIn: parent
        spacing: 16
        Text {
            width: parent.width
            text: String(overlay.alarm.time || "")
            color: "white"; font.pixelSize: 84; font.bold: true
            horizontalAlignment: Text.AlignHCenter
        }
        Text {
            width: parent.width
            text: String(overlay.alarm.label || overlay.host.trUi("alarm.title"))
            textFormat: Text.PlainText
            color: "white"; font.pixelSize: 26; elide: Text.ElideRight
            horizontalAlignment: Text.AlignHCenter
        }
        Button {
            objectName: "alarmSnooze"
            width: parent.width; height: 92; font.pixelSize: 26
            enabled: !overlay.sending
            text: overlay.host.trUi("alarm.snooze")
            onClicked: overlay.send("snooze")
        }
        Button {
            objectName: "alarmStop"
            width: parent.width; height: 92; font.pixelSize: 26
            enabled: !overlay.sending
            text: overlay.host.trUi("alarm.stop")
            onClicked: overlay.send("stop")
        }
    }
}
