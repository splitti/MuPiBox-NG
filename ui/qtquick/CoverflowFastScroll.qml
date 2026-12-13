import QtQuick
import QtQuick.Controls

// Index-based navigation is independent of overlapping card geometry and
// virtualized contentWidth estimates. No extra delegates or provider calls.
Slider {
    id: control
    required property ListView view
    property color accent: "#ffffff"
    property color trackColor: "#808080"
    readonly property int minimumCount: 10

    visible: view.visible && view.count >= minimumCount
    enabled: visible
    from: 0
    to: Math.max(0, view.count - 1)
    stepSize: 1
    snapMode: Slider.SnapAlways
    live: true
    padding: 4
    value: Math.max(0, Math.min(to, view.currentIndex))
    Accessible.name: qsTr("Coverflow position")

    onPressedChanged: if (pressed) view.cancelFlick()
    onMoved: {
        if (!enabled || view.count <= 0) return
        var target = Math.max(0, Math.min(view.count - 1, Math.round(value)))
        if (view.currentIndex === target) return
        // Jump directly to the chosen item, without animating through
        // hundreds of covers. Ordinary swipes retain their own animation.
        view.currentIndex = target
        view.positionViewAtIndex(target, ListView.Center)
    }

    background: Rectangle {
        x: control.leftPadding + control.handle.width / 2
        y: control.topPadding + (control.availableHeight - height) / 2
        width: Math.max(0, control.availableWidth - control.handle.width)
        height: 7
        radius: height / 2
        color: control.trackColor

        Rectangle {
            width: parent.width * control.position
            height: parent.height
            radius: parent.radius
            color: control.accent
            opacity: 0.75
        }
    }

    handle: Rectangle {
        implicitWidth: 22
        implicitHeight: 22
        x: control.leftPadding + control.visualPosition * (control.availableWidth - width)
        y: control.topPadding + (control.availableHeight - height) / 2
        radius: width / 2
        color: control.accent
        opacity: control.pressed ? 1 : 0.85
    }
}
