pragma ComponentBehavior: Bound
import QtQuick 2.15

// Pure decoration: no input handlers, network, audio or wake-ups of a sleeping screen.
Item {
    id: effect
    property string mode: "off"
    property bool december: false
    property bool allowed: false
    property int flakeCount: 24
    readonly property bool eligible: allowed && (mode === "always" || (mode === "december" && december))
    readonly property bool flakesLoaded: particles.status === Loader.Ready
    visible: eligible
    clip: true

    Loader {
        id: particles
        anchors.fill: parent
        active: effect.eligible
        sourceComponent: Item {
            Repeater {
                model: effect.flakeCount
                delegate: Rectangle {
                    id: flake
                    required property int index
                    objectName: "snow-flake-" + index
                    property real seedX: 0.5
                    property real sway: 10
                    property real phase: 0
                    property real diameter: 4
                    property real progress: 0
                    property int fullDuration: 22000
                    readonly property real scaleFactor: Math.max(0.7, Math.min(1.6, Math.min(parent.width, parent.height) / 480))
                    width: diameter * scaleFactor
                    height: width
                    radius: width / 2
                    color: "#FFFFFF"
                    border.color: "#607B8DA3"
                    border.width: width > 4 ? 1 : 0
                    opacity: 0.5
                    x: seedX * Math.max(0, parent.width - width) + sway * Math.sin(progress * 7 + phase)
                    y: -height + progress * (parent.height + 2 * height)

                    // Each falling flake gets fresh random properties at the
                    // bottom, out of sight. Start distributed across the
                    // screen so there is no initial gap or synchronized wave.
                    function newFall(initial) {
                        seedX = Math.random()
                        sway = 4 + Math.random() * 14
                        phase = Math.random() * 6.283185
                        diameter = 2 + Math.random() * 5
                        opacity = 0.32 + Math.random() * 0.43
                        fullDuration = 15000 + Math.floor(Math.random() * 15000)
                        progress = initial ? (index + Math.random()) / effect.flakeCount : 0
                        fall.from = progress
                        fall.duration = Math.max(1, Math.round(fullDuration * (1 - progress)))
                        fall.start()
                    }

                    NumberAnimation {
                        id: fall
                        target: flake
                        property: "progress"
                        to: 1
                        easing.type: Easing.Linear
                        onFinished: flake.newFall(false)
                    }
                    Component.onCompleted: newFall(true)
                }
            }
        }
    }
}
