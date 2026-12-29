import QtQuick

// Interactive status indicator on playable media only. The parent hides it on
// browse-only series/artist tiles, where there is no album status to edit.
// Normal cover taps remain independent from this small action target.
Item {
    id: badge
    property bool enabledBySettings: false
    property string listeningState: "unheard"
    property int percent: 0
    property int badgeSize: 24
    property bool editMode: false
    // A podcast or episode that is new and not started: a plain blue dot.
    property bool fresh: false
    readonly property bool showsFresh: fresh && listeningState !== "completed" && listeningState !== "started"
    signal activated()
    width: badgeSize
    height: badgeSize
    visible: enabledBySettings && (listeningState === "completed" || listeningState === "started" || listeningState === "unknown" || editMode) || showsFresh

    Rectangle {
        anchors.fill: parent
        radius: width / 2
        color: badge.showsFresh ? "#2f80ed" : badge.listeningState === "completed" ? "#168b47" : (badge.listeningState === "started" ? "#7b491d" : "#344556")
        border.color: "#f7fafc"
        border.width: Math.max(1, width * 0.065)
    }
    Canvas {
        anchors.fill: parent
        visible: badge.listeningState === "started"
        property int progressValue: badge.percent
        onProgressValueChanged: requestPaint()
        onWidthChanged: requestPaint()
        onHeightChanged: requestPaint()
        onPaint: {
            var ctx = getContext("2d")
            ctx.clearRect(0, 0, width, height)
            var radius = Math.max(2, width * 0.35)
            ctx.lineWidth = Math.max(2, width * 0.14)
            ctx.lineCap = "round"
            ctx.strokeStyle = "#ffc45c"
            ctx.beginPath()
            ctx.arc(width / 2, height / 2, radius,
                    -Math.PI / 2,
                    -Math.PI / 2 + 2 * Math.PI * Math.max(0.03, Math.min(0.99, progressValue / 100)),
                    false)
            ctx.stroke()
        }
    }
    Text {
        anchors.centerIn: parent
        visible: !badge.showsFresh && badge.editMode && badge.listeningState === "unheard"
        text: "···"
        color: "white"
        font.bold: true
        font.pixelSize: Math.max(9, badgeSize * 0.6)
    }
    Text {
        anchors.centerIn: parent
        visible: !badge.showsFresh && badge.listeningState === "unknown"
        text: "?"
        color: "white"
        font.bold: true
        font.pixelSize: Math.max(10, badgeSize * 0.62)
    }
    Text {
        anchors.centerIn: parent
        visible: badge.listeningState === "completed"
        text: "✓"
        color: "white"
        font.bold: true
        font.pixelSize: Math.max(10, badgeSize * 0.68)
    }
    MouseArea {
        anchors.fill: parent
        enabled: badge.enabledBySettings
        onClicked: badge.activated()
    }
}
