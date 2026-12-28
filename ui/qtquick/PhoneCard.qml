import QtQuick
import QtQuick.Controls

// What a phone plays on the box, the pairing window and why nothing is heard.
// "phone" is the object of the display state; null hides the card.
Item {
    id: card
    property var phone: null
    property string headingText: ""
    property string pairingText: ""
    property string refusedText: ""
    property string fontFamily: ""
    property color backgroundColor: "#111827"
    property color textColor: "#ffffff"
    property color mutedColor: "#cbd5e1"
    property color buttonColor: "#2b3648"
    property color accentColor: "#58a9ff"
    signal keyRequested(string action)
    signal volumeRequested(int direction)

    readonly property string playState: phone ? String(phone.state || "idle") : "idle"
    readonly property bool pairing: !!phone && Number(phone.pairing_seconds || 0) > 0
    readonly property bool refused: !!phone && !!phone.refused
    readonly property bool sounding: !!phone && !!phone.connected && (playState === "playing" || playState === "paused")
    // What the box itself plays is never covered by a phone that waits.
    property bool boxPlaying: false
    onBoxPlayingChanged: if (boxPlaying && playState !== "playing") dismissed = true
    // Put away until the phone starts again.
    property bool dismissed: false
    onPlayStateChanged: if (playState === "playing") dismissed = false
    onRefusedChanged: if (refused) dismissed = false
    onPairingChanged: if (pairing) dismissed = false
    visible: pairing && !dismissed || !dismissed && (refused || sounding) && !(boxPlaying && playState !== "playing")
    readonly property real unit: Math.min(width / 800, height / 480)

    component CardButton: Button {
        id: control
        width: Math.max(56, 100 * card.unit); height: Math.max(48, 72 * card.unit)
        font.pixelSize: Math.max(18, 30 * card.unit)
        // Transport symbols are drawn: the fonts of the box lack them.
        property string symbol: ""
        onSymbolChanged: drawing.requestPaint()
        contentItem: Item {
            Text {
                anchors.centerIn: parent
                text: control.text
                font: control.font
                color: card.textColor
            }
            Canvas {
                id: drawing
                anchors.centerIn: parent
                width: control.height * 0.45; height: width
                visible: control.symbol !== ""
                property color ink: card.textColor
                onInkChanged: requestPaint()
                onPaint: {
                    var c = getContext("2d"), w = width, h = height
                    c.reset()
                    c.fillStyle = ink
                    function triangle(from, to) {
                        c.beginPath(); c.moveTo(from * w, 0); c.lineTo(to * w, h / 2); c.lineTo(from * w, h); c.fill()
                    }
                    if (control.symbol === "play") triangle(0.15, 0.95)
                    if (control.symbol === "pause") { c.fillRect(w * 0.18, 0, w * 0.22, h); c.fillRect(w * 0.6, 0, w * 0.22, h) }
                    if (control.symbol === "next") { triangle(0.05, 0.75); c.fillRect(w * 0.78, 0, w * 0.17, h) }
                    if (control.symbol === "previous") { triangle(0.95, 0.25); c.fillRect(w * 0.05, 0, w * 0.17, h) }
                }
            }
        }
        background: Rectangle { radius: height / 3; color: card.buttonColor; opacity: control.down ? 0.7 : 1 }
    }

    Rectangle { anchors.fill: parent; color: card.backgroundColor; MouseArea { anchors.fill: parent } }
    CardButton {
        objectName: "phone-close"
        anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 10
        width: 48; height: 48
        text: "×"
        onClicked: card.dismissed = true
    }
    Column {
        anchors.centerIn: parent
        width: parent.width - 40
        spacing: Math.max(6, 16 * card.unit)
        Text {
            objectName: "phone-heading"
            width: parent.width
            horizontalAlignment: Text.AlignHCenter
            elide: Text.ElideRight
            text: card.pairing ? card.pairingText.replace("{s}", card.phone.pairing_seconds) : card.headingText.replace("{name}", card.phone ? card.phone.name || "" : "")
            wrapMode: card.pairing ? Text.WordWrap : Text.NoWrap
            color: card.mutedColor
            font.pixelSize: Math.max(13, 20 * card.unit)
            font.family: card.fontFamily
        }
        Text {
            objectName: "phone-title"
            width: parent.width
            visible: !card.pairing
            horizontalAlignment: Text.AlignHCenter
            elide: Text.ElideRight
            text: card.phone ? card.phone.title || "" : ""
            color: card.textColor
            font.pixelSize: Math.max(18, 34 * card.unit)
            font.bold: true
            font.family: card.fontFamily
        }
        Text {
            width: parent.width
            visible: !card.pairing && text !== ""
            horizontalAlignment: Text.AlignHCenter
            elide: Text.ElideRight
            text: card.phone ? card.phone.artist || "" : ""
            color: card.textColor
            font.pixelSize: Math.max(13, 22 * card.unit)
            font.family: card.fontFamily
        }
        Text {
            objectName: "phone-refused"
            width: parent.width
            visible: !card.pairing && card.refused
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            text: card.refusedText
            color: card.accentColor
            font.pixelSize: Math.max(13, 20 * card.unit)
            font.family: card.fontFamily
        }
        Rectangle {
            visible: !card.pairing && !!card.phone && Number(card.phone.duration_ms || 0) > 0
            anchors.horizontalCenter: parent.horizontalCenter
            width: parent.width * 0.8; height: 8; radius: 4
            color: card.buttonColor
            Rectangle {
                height: parent.height; radius: 4; color: card.accentColor
                width: parent.width * Math.max(0, Math.min(1, Number(card.phone ? card.phone.position_ms : 0) / Math.max(1, Number(card.phone ? card.phone.duration_ms : 1))))
            }
        }
        Row {
            visible: !card.pairing && card.sounding
            anchors.horizontalCenter: parent.horizontalCenter
            spacing: Math.max(6, 16 * card.unit)
            CardButton { objectName: "phone-quieter"; text: "−"; onClicked: card.volumeRequested(-1) }
            CardButton { objectName: "phone-previous"; symbol: "previous"; visible: !!card.phone && !!card.phone.controls; onClicked: card.keyRequested("previous") }
            CardButton { objectName: "phone-toggle"; symbol: card.playState === "playing" ? "pause" : "play"; visible: !!card.phone && !!card.phone.controls; onClicked: card.keyRequested("play_pause") }
            CardButton { objectName: "phone-next"; symbol: "next"; visible: !!card.phone && !!card.phone.controls; onClicked: card.keyRequested("next") }
            CardButton { objectName: "phone-louder"; text: "+"; onClicked: card.volumeRequested(1) }
        }
    }
}
