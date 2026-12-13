import QtQuick 2.15

// Keep artwork visible but muted while a provider is not ready. The card's
// own MouseArea is disabled meanwhile; a tap here reports lockedTapped so
// the page can say why (a drag still scrolls the surrounding list).
Item {
    property bool locked: false
    property int remainingSeconds: -1
    signal lockedTapped()
    visible: locked || remainingSeconds >= 0
    z: 35

    Rectangle {
        anchors.fill: parent
        color: "#b0afb1b5"
        visible: parent.locked
    }
    MouseArea {
        anchors.fill: parent
        enabled: parent.locked
        onClicked: parent.lockedTapped()
    }
    Rectangle {
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.margins: 6
        visible: parent.remainingSeconds >= 0
        radius: 5
        color: "#cc15191e"
        width: timerLabel.implicitWidth + 12
        height: timerLabel.implicitHeight + 8
        Text {
            id: timerLabel
            anchors.centerIn: parent
            color: "white"
            font.bold: true
            font.pixelSize: 12
            text: Math.floor(Math.max(0, parent.parent.remainingSeconds)/60) + ":" + String(Math.max(0,parent.parent.remainingSeconds)%60).padStart(2,"0")
        }
    }
}
