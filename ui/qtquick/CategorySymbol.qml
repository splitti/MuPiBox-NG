import QtQuick
import QtQuick.Shapes

Item {
    id: icon
    required property string symbol
    property color ink: "white"
    // Draw packaged shapes directly. Minimal Pi images need no emoji font or SVG image plugin.
    readonly property var paths: ({
        "globe": "M12 3 A9 9 0 1 0 12.1 3 Z M3 12 H21 M12 3 Q5 12 12 21 M12 3 Q19 12 12 21",
        "book": "M3 5 Q8 3 12 6 Q16 3 21 5 V19 Q16 17 12 20 Q8 17 3 19 Z M12 6 V20",
        "music": "M9 17 V6 L20 3 V14 M9 17 A3 2 0 1 1 8.9 16.9 M20 14 A3 2 0 1 1 19.9 13.9",
        "radio": "M4 8 L18 2 M3 9 H21 V20 H3 Z M6 13 H18 M7 16 H9 M13 16 H18",
        "star": "M12 2 L15 8.5 22 9.5 17 14.5 18.3 22 12 18.5 5.7 22 7 14.5 2 9.5 9 8.5 Z",
        "heart": "M12 21 L4 13 C-2 6 6 0 12 7 C18 0 26 6 20 13 Z",
        "game": "M7 6 H17 Q20 6 21 11 L22 17 Q22 22 18 18 L15 15 H9 L6 18 Q2 22 2 17 L3 11 Q4 6 7 6 Z M5 10.5 H10 M7.5 8 V13 M16 10 H16.2 M18.5 12 H18.7",
        "usb": "M12 4 V17 M9 7 L12 4 15 7 M12 14 L7 11 V8 M12 12 L17 9 V7 M12 17 A2 2 0 1 0 12.1 17 Z",
        "moon": "M20 15 A9 9 0 0 1 9 3 A9.5 9.5 0 1 0 20 15 Z",
        "stop": "M6 6 H18 V18 H6 Z",
        "standby": "M3 5 H11 L3 14 H11 M14 11 H21 L14 19 H21",
        "poweroff": "M12 3 V12 M7 6 A8.5 8.5 0 1 0 17 6",
        "lock": "M5 11 H19 V20 H5 Z M8 11 V8 A4 4 0 0 1 16 8 V11 M12 14.5 V16.5",
        "bell": "M6 17 V11 A6 6 0 0 1 18 11 V17 L20 19 H4 Z M10 21 H14 M12 3 V5",
        "info": "M12 3 A9 9 0 1 0 12.1 3 Z M12 11 V17 M12 7 H12.2",
        "light": "M9 17 H15 M10 20 H14 M9 17 C9 14 6 13 6 9 A6 6 0 0 1 18 9 C18 13 15 14 15 17 Z",
        "animal": "M4 12 L3 3 9 7 Q12 6 15 7 L21 3 20 12 Q22 21 12 21 Q2 21 4 12 Z M8 13 H8.3 M16 13 H16.3 M11 16 L12 17 13 16"
    })
    Shape {
        width: 24
        height: 24
        anchors.centerIn: parent
        scale: Math.min(parent.width, parent.height) / 24
        ShapePath {
            strokeColor: icon.ink
            strokeWidth: 1.8
            capStyle: ShapePath.RoundCap
            joinStyle: ShapePath.RoundJoin
            fillColor: "transparent"
            PathSvg { path: icon.paths[icon.symbol] || icon.paths.book }
        }
    }
}
