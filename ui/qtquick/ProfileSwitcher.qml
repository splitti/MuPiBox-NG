import QtQuick
import QtQuick.Controls 2.15
import "UiStrings.js" as UiStrings

Item {
    id: dialog
    anchors.fill: parent
    property bool opened: false
    property bool busy: false
    property string language: "en"
    function trUi(key) { return UiStrings.text(language,key) }
    property var profiles: []
    property string activeId: ""
    property string selectedId: ""
    property string pin: ""
    // Only the keypad, for actions that ask for a PIN without a profile.
    property bool pinOnly: false
    property string errorText: ""
    property color backgroundColor: "#111827"
    property color cardColor: "#253244"
    property color textColor: "#ffffff"
    property color accentColor: "#268db3"
    signal submitRequested(string profileId, string code)
    visible: opened
    // A child's own button asked for its PIN: the keypad alone, for that child.
    property bool asked: false
    function open() { asked=false; selectedId=""; pin=""; errorText=""; busy=false; opened=true }
    function ask(profileId) { open(); asked=true; selectedId=profileId }
    function close() { asked=false; opened=false; selectedId=""; pin=""; errorText=""; busy=false }
    function fail(text) { busy=false; pin=""; errorText=text }
    function choose(profile) {
        if (busy) return
        if (profile.id === activeId) { close(); return }
        errorText=""
        if (profile.pin_required) { selectedId=profile.id; pin="" }
        else { busy=true; submitRequested(profile.id,"") }
    }
    function enterDigit(digit) {
        if (busy || pin.length >= 4) return
        pin += digit
        if (pin.length===4) {
            var code=pin
            pin=""
            busy=true
            submitRequested(selectedId,code)
        }
    }
    onOpenedChanged: if (!opened) {pin=""; selectedId=""}
    Rectangle { anchors.fill: parent; color: "#b0000000"; MouseArea { anchors.fill: parent } }
    Rectangle {
        width: Math.min(parent.width-24, 480)
        height: Math.min(parent.height-24, 410)
        anchors.centerIn: parent
        color: dialog.backgroundColor
        radius: 16
        border.color: dialog.accentColor
        border.width: 2
        Column {
            anchors.fill: parent; anchors.margins: 12; spacing: 8
            Row {
                width: parent.width; height: 36; spacing: 6
                Text {
                    width: parent.width-76; height: parent.height
                    text: dialog.selectedId ? dialog.trUi("profile.enter_pin") : dialog.trUi("profile.who")
                    color: dialog.textColor; font.bold: true; font.pixelSize: 20; verticalAlignment: Text.AlignVCenter
                }
                Button { width:70; height:36; text:dialog.trUi("common.back"); enabled:!dialog.busy; onClicked: { if(dialog.selectedId && !dialog.pinOnly && !dialog.asked){dialog.selectedId="";dialog.pin="";dialog.errorText=""}else dialog.close() } }
            }
            Text {
                width: parent.width; height: dialog.errorText ? 30 : 0; visible: height>0
                text: dialog.errorText; color: "#fca5a5"; wrapMode: Text.WordWrap
                font.pixelSize: 13
            }
            Flickable {
                width: parent.width
                height: parent.height-44-(dialog.errorText?38:0)
                visible: !dialog.selectedId
                contentHeight: profileColumn.height
                clip: true
                Column {
                    id: profileColumn; width:parent.width; spacing:6
                    Repeater {
                        model: dialog.profiles
                        delegate: Button {
                            required property var modelData
                            width: profileColumn.width
                            height: 43
                            text: modelData.name + (modelData.id===dialog.activeId ? "  ✓" : modelData.pin_required ? "  • PIN" : "")
                            enabled: !dialog.busy
                            onClicked: dialog.choose(modelData)
                        }
                    }
                }
            }
            Column {
                width: parent.width
                height: parent.height-44-(dialog.errorText?38:0)
                visible: !!dialog.selectedId
                spacing: 4
                Text {
                    width:parent.width; height:24
                    text: dialog.busy ? dialog.trUi("common.please_wait") : "●".repeat(dialog.pin.length)+"○".repeat(4-dialog.pin.length)
                    color:dialog.textColor; font.pixelSize:20; horizontalAlignment:Text.AlignHCenter
                }
                Grid {
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: Math.min(parent.width,280)
                    columns:3; spacing:4
                    property real keyHeight: Math.max(24,Math.min(56,(parent.height-44)/4))
                    Repeater {
                        model: ["1","2","3","4","5","6","7","8","9","←","0","×"]
                        delegate: Button {
                            required property string modelData
                            width:(parent.width-8)/3; height:parent.keyHeight
                            text:modelData; enabled:!dialog.busy
                            onClicked: { if(modelData==="←")dialog.pin=dialog.pin.slice(0,-1);else if(modelData==="×")dialog.pin="";else dialog.enterDigit(modelData) }
                        }
                    }
                }
            }
        }
    }
}
