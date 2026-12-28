import QtQuick

// The address of the administration with its QR code, shown when a button,
// a remote key or a card asks for it. A tap closes it.
Item {
    id: card
    property string address: ""
    property string qrSource: ""
    property string fontFamily: ""
    property bool shown: false
    readonly property real unit: Math.min(width / 800, height / 480)
    visible: shown

    function show(url, qr, milliseconds) {
        address = url
        qrSource = qr
        shown = true
        hide.interval = Math.max(2000, Math.min(30000, Number(milliseconds) || 10000))
        hide.restart()
    }
    Timer { id: hide; onTriggered: card.shown = false }

    Rectangle { anchors.fill: parent; color: "#d0000000"; MouseArea { anchors.fill: parent; onClicked: card.shown = false } }
    Rectangle {
        anchors.centerIn: parent
        width: column.width + 40
        height: column.height + 32
        radius: 16
        color: "#ffffff"
        Column {
            id: column
            anchors.centerIn: parent
            spacing: 12
            Image {
                objectName: "address-qr"
                anchors.horizontalCenter: parent.horizontalCenter
                width: Math.max(140, 300 * card.unit); height: width
                visible: card.qrSource !== ""
                source: card.shown ? card.qrSource : ""
                smooth: false
                cache: false
            }
            Text {
                objectName: "address-text"
                anchors.horizontalCenter: parent.horizontalCenter
                width: Math.min(implicitWidth, card.width - 80)
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.WrapAnywhere
                text: card.address
                color: "#0b1020"
                font.pixelSize: Math.max(16, 28 * card.unit)
                font.bold: true
                font.family: card.fontFamily
            }
        }
    }
}
