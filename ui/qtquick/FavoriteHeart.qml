import QtQuick

// Independent 40px touch target above media-card tap handlers. Tapping the
// heart never opens/plays the media, including in coverflow and browse lists.
Item {
    id: heart
    property bool saved: false
    property bool busy: false
    signal toggleRequested()
    width: 40
    height: 40
    z: 110

    Rectangle {
        anchors.centerIn: parent
        width: 35; height: 35; radius: width / 2
        color: "#CC16202B"
        border.width: 1
        border.color: saved ? "#FF7093" : "#99FFFFFF"
    }
    Text {
        anchors.centerIn: parent
        text: saved ? "\u2665" : "\u2661"
        color: saved ? "#FF527B" : "#FFFFFF"
        font.pixelSize: 26
        font.bold: saved
    }
    MouseArea {
        anchors.fill: parent
        enabled: !heart.busy
        onClicked: heart.toggleRequested()
    }
}
