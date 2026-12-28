import QtQuick

// Shuffle or repeat: the glyph says which, the filled circle that it is on.
Rectangle {
    id: button
    property string glyph: ""
    property bool active: false
    property color textColor: "#ffffff"
    property color activeColor: "#58a9ff"
    property color activeTextColor: "#0b1020"
    property color idleColor: "#202a38"
    signal tapped()
    height: width
    radius: width / 2
    color: active ? activeColor : idleColor
    opacity: enabled ? (touch.pressed ? 0.7 : 1) : 0.4
    Text {
        anchors.centerIn: parent
        text: button.glyph
        color: button.active ? button.activeTextColor : button.textColor
        font.pixelSize: button.width * 0.46
        font.bold: true
    }
    MouseArea { id: touch; anchors.fill: parent; onClicked: button.tapped() }
}
