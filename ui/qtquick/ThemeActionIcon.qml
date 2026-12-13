import QtQuick 2.15

// Host-owned action glyph. A community image is displayed only after Qt has
// successfully decoded it; otherwise the existing Canvas vector is used.
// Non-interactive: the parent button retains its original touch hitbox.
Item {
    id: iconRoot
    property string iconKind: ""
    property string customSource: ""
    property color ink: "#FFFFFF"
    signal fallbackRequested(var context, real canvasWidth, real canvasHeight, string kind, color inkColor)
    readonly property bool packagedIconReady: packagedImage.status === Image.Ready
    enabled: false

    Image {
        id: packagedImage
        anchors.fill: parent
        source: iconRoot.customSource
        fillMode: Image.PreserveAspectFit
        asynchronous: true
        smooth: true
        cache: true
        visible: status === Image.Ready
    }

    Canvas {
        id: fallback
        anchors.fill: parent
        visible: !packagedImage.visible
        onVisibleChanged: if (visible) requestPaint()
        onPaint: {
            var ctx = getContext("2d")
            ctx.clearRect(0, 0, width, height)
            iconRoot.fallbackRequested(ctx, width, height, iconRoot.iconKind, iconRoot.ink)
        }
    }

    onIconKindChanged: fallback.requestPaint()
    onInkChanged: fallback.requestPaint()
}
