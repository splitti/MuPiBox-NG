import QtQuick
import QtQuick.Shapes

// Font-independent Back icon shared by the context header and photo viewer.
// Rounded, bold strokes stay legible on small touch displays in every theme.
Item {
    id: arrow
    property color ink: "#FFFFFF"
    property real lineThickness: 3.2

    Shape {
        anchors.fill: parent
        antialiasing: true
        ShapePath {
            strokeColor: arrow.ink
            strokeWidth: arrow.lineThickness
            capStyle: ShapePath.RoundCap
            joinStyle: ShapePath.RoundJoin
            fillColor: "transparent"
            startX: arrow.width * 0.46
            startY: arrow.height * 0.20
            PathLine { x: arrow.width * 0.17; y: arrow.height * 0.50 }
            PathLine { x: arrow.width * 0.46; y: arrow.height * 0.80 }
            PathMove { x: arrow.width * 0.18; y: arrow.height * 0.50 }
            PathLine { x: arrow.width * 0.83; y: arrow.height * 0.50 }
        }
    }
}
