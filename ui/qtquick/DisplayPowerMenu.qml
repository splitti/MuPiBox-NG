import QtQuick
import QtQuick.Controls

Rectangle {
    id: menu
    required property var host
    signal closed()
    property url capabilityFile: "file:///run/mupibox-ui/display-power.txt"
    property string action: ""
    property bool sending: false
    property string feedback: ""
    color: "#df111827"
    focus: true
    Component.onCompleted: forceActiveFocus()
    Keys.onEscapePressed: if (!sending) closed()

    // Loaded only while the menu is open. Qt reads a private, local plain-text
    // file without enabling general XMLHttpRequest access to file URLs.
    TextEdit {
        id: capability
        visible: false
        readOnly: true
        textFormat: TextEdit.PlainText
        textDocument.source: menu.capabilityFile
    }
    function submit() {
        if (sending || (action !== "reboot" && action !== "poweroff")) return
        const token = capability.text.trim()
        if (!/^[0-9a-f-]{36}$/.test(token)) {
            feedback = host.trUi("power.failed")
            return
        }
        sending = true
        feedback = host.trUi("power.wait")
        host.requestJson("POST", "/api/admin/system/power", {action: action},
            function() { menu.feedback = host.trUi("power.accepted"); closeAfter.start() },
            function() { menu.sending = false; menu.action = ""; menu.feedback = host.trUi("power.failed") },
            40000, {"X-MuPiBox-Display-Power": token})
    }
    Timer { id: closeAfter; interval: 4500; onTriggered: menu.closed() }
    Timer { interval: 60000; running: !menu.sending; onTriggered: menu.closed() }
    MouseArea { anchors.fill: parent }
    Column {
        width: Math.min(360, parent.width - 32)
        anchors.centerIn: parent
        spacing: 10
        Text {
            width: parent.width
            text: menu.feedback || menu.host.trUi(menu.action === "reboot" ? "power.confirm_reboot"
                : menu.action === "poweroff" ? "power.confirm_off" : "power.title")
                + (!menu.feedback && menu.action === "poweroff" && menu.host.alarmDue ? "\n" + menu.host.trUi("alarm.power_warning") : "")
            font.pixelSize: 24
            color: "white"
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
        }
        Repeater {
            model: menu.sending ? [] : (menu.action ? ["confirm","cancel"] : ["reboot","poweroff","cancel"])
            delegate: Button {
                required property string modelData
                width: parent.width; height: 55
                text: menu.host.trUi("power." + modelData)
                onClicked: {
                    if (modelData === "cancel") menu.closed()
                    else if (modelData === "confirm") menu.submit()
                    else { menu.feedback = ""; menu.action = modelData }
                }
            }
        }
    }
}
