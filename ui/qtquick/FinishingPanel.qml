import QtQuick
import QtQuick.Controls

// Shown on the lock screen while the running title or album may still end.
// Stopping and the volume are all that is left to do then.
Rectangle {
    id: panel
    property string heading: ""
    property string title: ""
    property string subtitle: ""
    property string pauseText: ""
    property string fontFamily: ""
    property color textColor: "#ffffff"
    property color mutedColor: "#cbd5e1"
    property color buttonColor: "#2b3648"
    property color buttonTextColor: "#ffffff"
    signal pauseRequested()
    signal volumeRequested(int direction)
    readonly property real unit: Math.min(width / 800, height / 480)

    component PanelButton: Button {
        id: control
        contentItem: Text {
            text: control.text
            font: control.font
            color: panel.buttonTextColor
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
        }
        background: Rectangle { radius: height / 3; color: panel.buttonColor; opacity: control.down ? 0.7 : 1 }
    }

    // Nothing behind the panel may be reached.
    MouseArea { anchors.fill: parent }

    Column {
        anchors.centerIn: parent
        width: parent.width - 40
        spacing: Math.max(6, 18 * panel.unit)
        Text {
            objectName: "finishing-heading"
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            text: panel.heading
            color: panel.textColor
            font.pixelSize: Math.max(16, 30 * panel.unit)
            font.bold: true
            font.family: panel.fontFamily
        }
        Text {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            elide: Text.ElideRight
            text: panel.title
            color: panel.textColor
            font.pixelSize: Math.max(14, 24 * panel.unit)
            font.family: panel.fontFamily
        }
        Text {
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            elide: Text.ElideRight
            visible: text !== ""
            text: panel.subtitle
            color: panel.mutedColor
            font.pixelSize: Math.max(12, 18 * panel.unit)
            font.family: panel.fontFamily
        }
        Row {
            anchors.horizontalCenter: parent.horizontalCenter
            spacing: Math.max(8, 24 * panel.unit)
            PanelButton {
                objectName: "finishing-quieter"
                width: Math.max(56, 90 * panel.unit); height: Math.max(48, 70 * panel.unit)
                text: "−"
                font.pixelSize: Math.max(22, 34 * panel.unit)
                onClicked: panel.volumeRequested(-1)
            }
            PanelButton {
                objectName: "finishing-pause"
                width: Math.max(150, 280 * panel.unit); height: Math.max(48, 70 * panel.unit)
                text: panel.pauseText
                font.pixelSize: Math.max(14, 22 * panel.unit)
                font.family: panel.fontFamily
                onClicked: panel.pauseRequested()
            }
            PanelButton {
                objectName: "finishing-louder"
                width: Math.max(56, 90 * panel.unit); height: Math.max(48, 70 * panel.unit)
                text: "+"
                font.pixelSize: Math.max(22, 34 * panel.unit)
                onClicked: panel.volumeRequested(1)
            }
        }
    }
}
