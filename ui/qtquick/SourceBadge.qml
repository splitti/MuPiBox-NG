import QtQuick

// Passive overlay: does not intercept cover touch gestures.
Item {
    id: badge
    property string iconName: ""
    property string apiBase: ""
    property real badgeSize: 24
    // Keep provider artwork legible on 52px list thumbnails as well.
    width: Math.max(18, badgeSize)
    height: width
    visible: iconName !== ""

    Rectangle {
        anchors.fill: parent
        radius: Math.max(5, width * 0.25)
        color: "#D9121924"
        border.width: 1
        border.color: "#55FFFFFF"
    }
    Image {
        anchors.centerIn: parent
        width: parent.width * 0.74
        height: parent.height * 0.74
        // Use pre-rendered PNGs from the runtime instead of HTTP SVGs.
        // DietPi/Qt Quick commonly ships without the Qt SVG image plugin.
        source: badge.iconName !== "" ? Qt.resolvedUrl("assets/source-badges/" + badge.iconName + ".png") : ""
        sourceSize.width: 48
        sourceSize.height: 48
        fillMode: Image.PreserveAspectFit
        asynchronous: true
        cache: true
        smooth: true
    }
}