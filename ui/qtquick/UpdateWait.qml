import QtQuick 2.15

// Covers the touch interface while the community apps or the system are being
// updated. It looks like the separate display of the MuPiBox updates
// (Update.qml), which takes over in between. Music, buttons and cards go on.
Item {
    id: wait
    property string message: ""
    property string hint: ""
    property string fontFamily: "sans-serif"
    readonly property real unit: Math.max(0.5, Math.min(width / 560, height / 480))

    // All fingers, not only the first: a MouseArea lets a second one through.
    MultiPointTouchArea {
        objectName: "update-wait-shield"
        anchors.fill: parent
        mouseEnabled: true
    }
    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.RightButton | Qt.MiddleButton
        onWheel: function(wheel) { wheel.accepted = true }
    }
    Rectangle { anchors.fill: parent; color: "#160a24" }
    Image {
        anchors.fill: parent
        // The parents' own picture, if there is one.
        property bool fallback: false
        source: fallback ? "assets/mupi-install.jpg" : "file:///var/lib/mupibox-ng/own-update.jpg"
        cache: false
        onStatusChanged: if (status === Image.Error && !fallback) fallback = true
        fillMode: Image.PreserveAspectCrop
    }
    Rectangle {
        objectName: "update-wait-card"
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: 32 * wait.unit
        width: Math.min(parent.width - 24, 716 * wait.unit)
        height: texts.height + 28 * wait.unit
        radius: 16 * wait.unit
        color: "#d0101a24"
        border.width: 2
        border.color: "#66ffffff"
        Column {
            id: texts
            anchors.left: parent.left; anchors.leftMargin: 18 * wait.unit
            anchors.right: dots.left; anchors.rightMargin: 14 * wait.unit
            anchors.verticalCenter: parent.verticalCenter
            spacing: 3 * wait.unit
            Text {
                objectName: "update-wait-message"
                width: parent.width
                text: wait.message
                color: "white"
                font.pixelSize: 21 * wait.unit; font.family: wait.fontFamily; font.bold: true
                wrapMode: Text.WordWrap
            }
            Text {
                width: parent.width
                text: wait.hint
                color: "#ddffffff"
                font.pixelSize: 16 * wait.unit; font.family: wait.fontFamily
                wrapMode: Text.WordWrap
            }
        }
        WaitDots {
            id: dots
            objectName: "update-wait-dots"
            anchors.right: parent.right; anchors.rightMargin: 22 * wait.unit
            anchors.verticalCenter: parent.verticalCenter
            size: 13 * wait.unit
        }
    }
}
