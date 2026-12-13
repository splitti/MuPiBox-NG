pragma ComponentBehavior: Bound
import QtQuick 2.15

// Low-cost, non-interactive decoration layer for data-only community themes.
// The host validates geometry, raster asset names and item counts. No shaders,
// script injection, animation loops or arbitrary QML are accepted here.
Item {
    id: root
    property var decorations: []
    property string assetPrefix: ""
    enabled: false
    clip: true

    Repeater {
        model: root.decorations
        delegate: Item {
            id: layer
            required property var modelData
            readonly property var spec: modelData
            x: Number(spec.x)
            y: Number(spec.y)
            width: Number(spec.width)
            height: Number(spec.height)
            opacity: spec.opacity === undefined ? 0.25 : Number(spec.opacity)
            rotation: Number(spec.rotation || 0)
            Rectangle {
                anchors.fill: parent
                visible: layer.spec.type !== "image"
                color: {
                    var c = layer.spec.color || ""
                    var a = layer.spec.colorOpacity === undefined ? 1 : layer.spec.colorOpacity
                    if (!/^#[0-9a-fA-F]{6}$/.test(c)) return "transparent"
                    return Qt.rgba(parseInt(c.slice(1,3),16)/255,
                                   parseInt(c.slice(3,5),16)/255,
                                   parseInt(c.slice(5,7),16)/255, a)
                }
                radius: layer.spec.type === "ellipse" ? Math.min(width, height) / 2 : 0
                antialiasing: true
            }
            Image {
                anchors.fill: parent
                visible: layer.spec.type === "image"
                source: visible ? root.assetPrefix + layer.spec.asset : ""
                fillMode: Image.PreserveAspectFit
                asynchronous: true
                cache: true
                smooth: true
            }
        }
    }
}
