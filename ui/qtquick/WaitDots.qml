import QtQuick 2.15

// Three hopping dots: the box is working, also while a percentage stands still.
Row {
    id: dots
    property bool running: true
    property color color: "#ff5cb7"
    property real size: 10
    spacing: size * 0.6
    height: size * 2
    Repeater {
        model: 3
        Item {
            width: dots.size; height: dots.height
            Rectangle {
                id: dot
                width: dots.size; height: dots.size
                radius: dots.size / 2
                color: dots.color
                y: dots.size
                SequentialAnimation on y {
                    running: dots.running && dots.visible
                    loops: Animation.Infinite
                    PauseAnimation { duration: index * 160 }
                    NumberAnimation { from: dots.size; to: 0; duration: 280; easing.type: Easing.OutQuad }
                    NumberAnimation { from: 0; to: dots.size; duration: 280; easing.type: Easing.InQuad }
                    PauseAnimation { duration: 700 - index * 160 }
                }
            }
        }
    }
}
