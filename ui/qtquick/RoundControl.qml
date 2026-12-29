import QtQuick
import QtQuick.Shapes

// One round control in place of the player's buttons and seek bar, after the
// media control of the Classic MuPiBox (MIT, Copyright MuPiBox.de). It only
// calls the functions the normal buttons call.
//
// Tap: up/down volume (repeats while held), left/right title, centre play or
// pause. Pull right: double speed while held. Pull left: a step back. Ring:
// lift the finger where playing should go on. Centre held: shuffle, repeat.
Item {
    id: dial
    property var app: null
    property string design: "classic"
    property int holdMs: 2000

    property bool second: false
    property string pressed: ""   // up, down, left, right, centre, ring
    property real ringTarget: -1  // 0..1 while the finger is on the ring
    property bool winding: false
    property bool pulled: false

    readonly property real size: Math.max(0, Math.min(width, height - 26))
    readonly property real duration: app.currentDurationSeconds()
    readonly property bool quiet: app.standbyBlack || app.screensaverActive
    readonly property real fraction: ringTarget >= 0 ? ringTarget
        : (quiet || duration <= 0 ? 0
           : Math.max(0, Math.min(1, app.interpolatedPositionSeconds() / duration)))
    // Half degrees: the clock ticks far more often than the ring moves.
    readonly property real sweep: Math.round(fraction * 720) / 2
    readonly property color accent: design === "neon" ? "#22c7ff" : (design === "kids" ? "#ff8a1f" : "#2878ff")

    function release() {
        repeatTimer.stop()
        secondTimer.stop()
        if (winding) { winding = false; app.holdFast(false) }
        pressed = ""
        ringTarget = -1
    }
    onVisibleChanged: if (!visible) { release(); second = false }
    onQuietChanged: if (quiet) { release(); second = false }
    Component.onDestruction: if (winding) app.holdFast(false)

    // Which part of the dial is at x/y (in the dial's own square).
    function partAt(x, y) {
        var dx = x - size / 2, dy = y - size / 2
        var r = Math.sqrt(dx * dx + dy * dy) / size
        if (r <= 0.19) return "centre"
        if (r > 0.53) return ""
        if (r >= 0.39) return "ring"
        if (Math.abs(dx) > Math.abs(dy)) return dx > 0 ? "right" : "left"
        return dy > 0 ? "down" : "up"
    }
    function fractionAt(x, y) {
        var turn = Math.atan2(x - size / 2, size / 2 - y) / (2 * Math.PI)
        return turn < 0 ? turn + 1 : turn
    }
    function volume(part) { app.onVolumeStepTapped(part === "up" ? 1 : -1) }

    function press(x, y) {
        var part = partAt(x, y)
        pulled = false
        justOpened = false
        if (part === "ring") {
            if (!app.seekEnabled()) return
            ringTarget = fractionAt(x, y)
        } else if ((part === "up" || part === "down") && !second) {
            volume(part)
            repeatTimer.interval = 450
            repeatTimer.restart()
        } else if (part === "centre" && !second && app.playModesSupported()) {
            secondTimer.restart()
        }
        pressed = part
    }
    function move(x, y) {
        if (pressed === "ring") {
            var next = fractionAt(x, y)
            // Dragging over twelve o'clock stops at the end it came from.
            if (Math.abs(next - ringTarget) > 0.5) next = ringTarget > 0.5 ? 1 : 0
            ringTarget = next
        } else if ((pressed === "left" || pressed === "right") && !second) {
            var out = pressed === "right" ? x - size * 0.79 : size * 0.21 - x
            if (out < size * 0.14 || pulled || !app.transportEnabled()) return
            pulled = true
            if (pressed === "right") { winding = true; app.holdFast(true) }
            else if (app.seekEnabled()) app.onSeekStepTapped(-app.seekStepSeconds)
        }
    }
    function lift(x, y) {
        var part = pressed, tapped = !pulled && partAt(x, y) === part
        var target = ringTarget
        var held = secondTimer.running
        release()
        if (part === "ring") {
            if (target >= 0 && app.seekEnabled()) app.onSeekTapped(Math.min(target, 0.995) * 1000, 1000)
        } else if (second) {
            if (!tapped) return
            idleTimer.restart()
            if (part === "up" && app.playModesSupported())
                app.playModeCommand({"action": "shuffle", "value": app.playModeState().shuffle ? 0 : 1})
            else if (part === "down" && app.playModesSupported()) {
                var mode = app.playModeState().repeat || "off"
                app.playModeCommand({"action": "repeat", "mode": mode === "off" ? "all" : (mode === "all" ? "one" : "off")})
            } else if (part === "left" || part === "right") second = false
            else if (part === "centre" && !justOpened && app.transportEnabled()) app.onToggleTapped()
        } else if (tapped && app.transportEnabled()) {
            if (part === "left" && app.previousNextSupported()) app.onPreviousTapped()
            else if (part === "right" && app.previousNextSupported()) app.onNextTapped()
            // A centre press that is let go before the second set counts.
            else if (part === "centre" && (held || !app.playModesSupported())) app.onToggleTapped()
        }
    }
    // The finger that opened the second set must not pause on lifting.
    property bool justOpened: false
    onSecondChanged: if (second) idleTimer.restart(); else idleTimer.stop()

    Timer { id: repeatTimer; repeat: true; onTriggered: { interval = 250; dial.volume(dial.pressed) } }
    Timer { id: secondTimer; interval: dial.holdMs; onTriggered: { dial.second = true; dial.justOpened = true } }
    Timer { id: idleTimer; interval: 12000; onTriggered: dial.second = false }

    component Wedge: Shape {
        id: wedge
        property string part: ""
        property real angle: 0
        property color fill: "#111722"
        anchors.fill: parent
        ShapePath {
            fillColor: dial.pressed === wedge.part ? Qt.lighter(wedge.fill, 1.7) : wedge.fill
            strokeColor: dial.design === "neon" ? "#22c7ff" : "transparent"
            strokeWidth: dial.design === "neon" ? 2 : 0
            PathAngleArc {
                centerX: dial.size / 2; centerY: dial.size / 2
                radiusX: dial.size * 0.375; radiusY: radiusX
                startAngle: wedge.angle - 43; sweepAngle: 86
            }
            PathAngleArc {
                moveToStart: false
                centerX: dial.size / 2; centerY: dial.size / 2
                radiusX: dial.size * 0.205; radiusY: radiusX
                startAngle: wedge.angle + 40; sweepAngle: -80
            }
        }
    }
    component Mark: Item {
        property real angle: 0
        property real away: 0.29
        width: dial.size * 0.15; height: width
        x: dial.size / 2 + Math.cos(angle * Math.PI / 180) * dial.size * away - width / 2
        y: dial.size / 2 + Math.sin(angle * Math.PI / 180) * dial.size * away - height / 2
    }
    component Label: Text {
        anchors.centerIn: parent
        color: "#ffffff"
        font.pixelSize: dial.size * 0.09
        font.bold: true
        font.family: dial.app.uiFont
    }
    component Icon: ThemeActionIcon {
        anchors.fill: parent
        ink: "#ffffff"
        customSource: dial.app.themeIconURL("player." + iconKind)
        onFallbackRequested: function(ctx, w, h, k, c) { dial.app.paintPlayerIcon(ctx, w, h, k, c) }
    }

    Item {
        id: face
        objectName: "round-control-face"
        width: dial.size; height: dial.size
        anchors.horizontalCenter: parent.horizontalCenter

        Rectangle {
            anchors.fill: parent; radius: width / 2
            color: dial.design === "neon" ? "#05070d" : "#2b313c"
            border.width: Math.max(2, width * 0.012)
            border.color: dial.design === "kids" ? "#ffd21f" : (dial.design === "neon" ? "#ff5fb0" : "#c9d1dc")
        }
        // The ring: empty groove and what has played.
        Shape {
            anchors.fill: parent
            opacity: dial.app.seekEnabled() ? 1 : 0.35
            ShapePath {
                fillColor: "transparent"; strokeColor: "#10141c"; strokeWidth: dial.size * 0.07
                PathAngleArc { centerX: dial.size / 2; centerY: dial.size / 2; radiusX: dial.size * 0.435; radiusY: radiusX; startAngle: -90; sweepAngle: 360 }
            }
            ShapePath {
                fillColor: "transparent"; strokeColor: dial.sweep > 0 ? dial.accent : "transparent"; strokeWidth: dial.size * 0.07
                capStyle: ShapePath.RoundCap
                PathAngleArc { centerX: dial.size / 2; centerY: dial.size / 2; radiusX: dial.size * 0.435; radiusY: radiusX; startAngle: -90; sweepAngle: dial.sweep }
            }
        }
        Wedge { part: "up"; angle: -90; fill: dial.design === "kids" ? "#1f9d55" : "#111722" }
        Wedge { part: "right"; angle: 0; fill: dial.design === "kids" ? "#2878ff" : "#111722"; opacity: dial.second || dial.app.previousNextSupported() ? 1 : 0.4 }
        Wedge { part: "down"; angle: 90; fill: dial.design === "kids" ? "#d63b8f" : "#111722" }
        Wedge { part: "left"; angle: 180; fill: dial.design === "kids" ? "#8b46e0" : "#111722"; opacity: dial.second || dial.app.previousNextSupported() ? 1 : 0.4 }

        Mark { angle: -90; Label { text: dial.second ? "\u21c4" : "+"; color: dial.second && dial.app.playModeState().shuffle ? dial.accent : "#ffffff" } }
        Mark { angle: 90; Label {
                text: !dial.second ? "\u2212" : (dial.app.playModeState().repeat === "one" ? "\u21bb1" : "\u21bb")
                color: dial.second && (dial.app.playModeState().repeat || "off") !== "off" ? dial.accent : "#ffffff"
            } }
        Mark { angle: 180; Icon { iconKind: "previous"; visible: !dial.second } Label { text: "\u2715"; visible: dial.second } }
        Mark { angle: 0; Icon { iconKind: "next"; visible: !dial.second } Label { text: "\u2715"; visible: dial.second } }

        Rectangle {
            objectName: "round-control-centre"
            anchors.centerIn: parent
            width: parent.width * 0.36; height: width; radius: width / 2
            color: dial.pressed === "centre" ? Qt.lighter(dial.accent, 1.3) : dial.accent
            opacity: dial.app.transportEnabled() ? 1 : 0.4
            Icon {
                anchors.fill: undefined
                anchors.centerIn: parent
                width: parent.width * 0.9; height: width
                iconKind: dial.app.isCurrentlyPlaying() ? "pause" : "play"
            }
        }

        MouseArea {
            anchors.fill: parent
            preventStealing: true
            onPressed: function(mouse) { dial.press(mouse.x, mouse.y) }
            onPositionChanged: function(mouse) { dial.move(mouse.x, mouse.y) }
            onReleased: function(mouse) { dial.lift(mouse.x, mouse.y) }
            onCanceled: dial.release()
        }
    }
    function clock(seconds) {
        var s = Math.max(0, Math.floor(seconds))
        return Math.floor(s / 60) + ":" + (s % 60 < 10 ? "0" : "") + (s % 60)
    }
    Text {
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: face.bottom
        anchors.topMargin: 4
        visible: dial.duration > 0
        text: dial.clock(dial.fraction * dial.duration) + " / " + dial.clock(dial.duration)
        color: dial.app.textColor !== undefined ? dial.app.textColor : "#ffffff"
        font.pixelSize: 15
        font.family: dial.app.uiFont
    }
}
