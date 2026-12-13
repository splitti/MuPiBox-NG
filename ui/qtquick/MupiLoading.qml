import QtQuick 2.15

// One consistent branded activity overlay for the Touch UI and update UI.
// Do not show for tasks shorter than 700 ms, to avoid flicker.
// Static transparent PNGs are shared with the Admin brand. No sweep effects.
Item {
    id: loading
    property string message: qsTr("Wird geladen …")
    property string detail: ""
    property real progress: -1
    property bool running: true
    property real scrimOpacity: 0.45
    property bool delayElapsed: false
    readonly property bool hasProgress: progress >= 0 && progress <= 100

    onVisibleChanged: if (!visible) delayElapsed = false
    Timer {
        interval: 700
        repeat: false
        running: loading.visible && !loading.delayElapsed
        onTriggered: loading.delayElapsed = true
    }

    Item {
        anchors.fill: parent
        visible: loading.delayElapsed

        Rectangle {
            anchors.fill: parent
            color: "#070a12"
            opacity: loading.scrimOpacity
        }

        Column {
            anchors.centerIn: parent
            width: Math.min(loading.width - 26, 760)
            spacing: Math.max(10, Math.min(17, loading.height / 35))

            Row {
                id: brand
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: 4
                width: parent.width
                height: Math.min(loading.height * 0.39, 185)

                Image {
                    id: mascot
                    width: (brand.width - brand.spacing) * 0.27
                    height: brand.height
                    source: "assets/mupi-loading-mascot.png"
                    fillMode: Image.PreserveAspectFit
                    smooth: true
                    asynchronous: false
                    SequentialAnimation on scale {
                        running: loading.visible && loading.delayElapsed && loading.running
                        loops: Animation.Infinite
                        NumberAnimation { to: 1.02; duration: 1700; easing.type: Easing.InOutSine }
                        NumberAnimation { to: 1; duration: 1700; easing.type: Easing.InOutSine }
                    }
                }

                Image {
                    width: (brand.width - brand.spacing) * 0.73
                    height: brand.height
                    source: "assets/mupi-loading-wordmark.png"
                    fillMode: Image.PreserveAspectFit
                    smooth: true
                    asynchronous: false
                    SequentialAnimation on opacity {
                        running: loading.visible && loading.delayElapsed && loading.running
                        loops: Animation.Infinite
                        NumberAnimation { to: 0.90; duration: 1700; easing.type: Easing.InOutSine }
                        NumberAnimation { to: 1; duration: 1700; easing.type: Easing.InOutSine }
                    }
                }
            }

            Text {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                text: loading.message
                color: "#F2F6FB"
                font.pixelSize: Math.max(14, Math.min(23, loading.width / 34))
                font.family: "sans-serif"
                font.bold: true
                wrapMode: Text.WordWrap
                style: Text.Raised
                styleColor: "#080c17"
            }

            Text {
                visible: loading.detail !== ""
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                text: loading.detail
                color: "#E0E7F0"
                font.pixelSize: Math.max(11, Math.min(15, loading.width / 55))
                font.family: "sans-serif"
                elide: Text.ElideRight
            }

            Rectangle {
                id: track
                width: Math.min(parent.width, 340)
                height: 5
                anchors.horizontalCenter: parent.horizontalCenter
                radius: 3
                color: "#4f5d72"
                clip: true

                Rectangle {
                    id: fill
                    width: loading.hasProgress ? track.width * loading.progress / 100 : track.width * 0.27
                    height: track.height
                    radius: 3
                    gradient: Gradient {
                        GradientStop { position: 0; color: "#f05abf" }
                        GradientStop { position: 1; color: "#f9cc67" }
                    }
                    x: loading.hasProgress ? 0 : (indeterminate.value * (track.width + width) - width)
                    Behavior on width { NumberAnimation { duration: 200 } }
                }

                NumberAnimation {
                    id: indeterminate
                    target: indeterminate
                    property: "value"
                    property real value: 0
                    from: 0
                    to: 1
                    duration: 1150
                    loops: Animation.Infinite
                    running: loading.running && loading.visible && loading.delayElapsed && !loading.hasProgress
                }
            }

            Text {
                visible: loading.hasProgress
                width: parent.width
                text: Math.round(loading.progress) + " %"
                horizontalAlignment: Text.AlignHCenter
                color: "#E2E8F0"
                font.pixelSize: 13
            }
        }
    }
}
