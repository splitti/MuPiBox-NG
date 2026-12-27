import QtQuick

// Small chooser for the plugged-in USB media. Used when there is more than one
// stick or while one is still being read.
Item {
    id: menu
    property var items: []
    property bool reading: false
    property var colors: ({})
    property string readingText: ""
    property bool opened: false
    signal chosen(var item)
    visible: opened
    function closeIfEmpty() { if (!reading && (!items || items.length === 0)) opened = false }
    onItemsChanged: closeIfEmpty()
    onReadingChanged: closeIfEmpty()

    MouseArea { anchors.fill: parent; onClicked: menu.opened = false }
    Rectangle {
        anchors.right: parent.right
        anchors.rightMargin: 16
        anchors.top: parent.top
        anchors.topMargin: 64
        width: Math.min(parent.width - 32, 320)
        height: column.implicitHeight + 16
        radius: 14
        color: menu.colors.card || "#202a38"
        border.color: menu.colors.line || "#334154"
        Column {
            id: column
            x: 8; y: 8
            width: parent.width - 16
            spacing: 6
            Repeater {
                model: menu.items
                delegate: Rectangle {
                    required property var modelData
                    objectName: "usb-media-item"
                    width: column.width
                    height: 52
                    radius: 10
                    color: touch.pressed ? (menu.colors.panel || "#151b25") : "transparent"
                    border.color: menu.colors.line || "#334154"
                    Accessible.role: Accessible.Button
                    Accessible.name: modelData.title || "USB"
                    Text {
                        anchors.fill: parent
                        anchors.margins: 10
                        text: modelData.title || "USB"
                        color: menu.colors.text || "#f7f9fc"
                        font.pixelSize: 18
                        elide: Text.ElideRight
                        verticalAlignment: Text.AlignVCenter
                    }
                    MouseArea {
                        id: touch
                        anchors.fill: parent
                        onClicked: { menu.opened = false; menu.chosen(parent.modelData) }
                    }
                }
            }
            Text {
                objectName: "usb-media-reading"
                visible: menu.reading
                width: column.width
                padding: 6
                wrapMode: Text.WordWrap
                text: menu.readingText
                color: menu.colors.text || "#f7f9fc"
                font.pixelSize: 16
            }
        }
    }
}
