import QtQuick

// Keeps small hands from interrupting the music: takes every touch until the
// padlock is held for three seconds. Playback, buttons and cards go on.
Item {
    id: lock
    property bool locked: false
    property int holdMs: 3000
    property string hintText: ""
    property string fontFamily: ""
    property color cardColor: "#253244"
    property color textColor: "#ffffff"
    property color accentColor: "#268db3"
    signal held()
    anchors.fill: parent
    visible: locked
    onLockedChanged: hint.opacity = 0

    function nudge() { hint.opacity = 1; hintTimer.restart() }

    // All fingers, not only the first: a MouseArea lets a second one through.
    MultiPointTouchArea {
        objectName: "key-lock-shield"
        anchors.fill: parent
        mouseEnabled: true
        onPressed: lock.nudge()
    }
    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.RightButton | Qt.MiddleButton
        onWheel: function(wheel) { wheel.accepted = true }
    }

    Rectangle {
        id: hint
        objectName: "key-lock-hint"
        opacity: 0
        Behavior on opacity { NumberAnimation { duration: 150 } }
        anchors.right: button.left; anchors.rightMargin: 10
        anchors.verticalCenter: button.verticalCenter
        width: Math.min(hintLabel.implicitWidth + 28, lock.width - button.width - 34)
        height: hintLabel.height + 18
        radius: 12
        color: lock.cardColor
        Text {
            id: hintLabel
            anchors.centerIn: parent
            width: Math.min(implicitWidth, lock.width - button.width - 62)
            text: lock.hintText
            textFormat: Text.PlainText
            wrapMode: Text.WordWrap
            color: lock.textColor
            font.pixelSize: 17; font.family: lock.fontFamily
        }
        Timer { id: hintTimer; interval: 2500; onTriggered: hint.opacity = 0 }
    }

    Rectangle {
        id: button
        objectName: "key-lock-release"
        width: 60; height: 60; radius: 30
        anchors.right: parent.right; anchors.bottom: parent.bottom; anchors.margins: 12
        color: lock.cardColor
        border.width: 2; border.color: lock.accentColor
        clip: true
        Accessible.role: Accessible.Button
        Accessible.name: lock.hintText
        Accessible.onPressAction: lock.held()
        Rectangle { // fills from below while the padlock is held
            id: fill
            anchors.horizontalCenter: parent.horizontalCenter
            anchors.bottom: parent.bottom; anchors.bottomMargin: 6
            width: 6
            height: 0
            radius: 3
            color: lock.accentColor
            NumberAnimation on height { id: filling; running: false; from: 0; to: 48; duration: lock.holdMs }
        }
        CategorySymbol { width: 28; height: 28; anchors.centerIn: parent; ink: lock.textColor; symbol: "lock" }
        MouseArea {
            anchors.fill: parent
            pressAndHoldInterval: lock.holdMs
            onPressed: { lock.nudge(); filling.restart() }
            onReleased: { filling.stop(); fill.height = 0 }
            onCanceled: { filling.stop(); fill.height = 0 }
            onPressAndHold: lock.held()
        }
    }
}
