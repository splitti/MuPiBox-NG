import QtQuick 2.15
import Qt5Compat.GraphicalEffects

// Rounds a media cover with an alpha mask (Storybook themes). This is the only
// QML file that imports Qt5Compat: App.qml loads it through a Loader, so a box
// without the qml6-module-qt5compat-graphicaleffects package shows square
// covers instead of failing to load App.qml and hanging on the boot splash
// (0.1.0-test.8 on updated boxes).
OpacityMask {
    id: coverMask

    // The cover Image to mask; it is hidden while this mask draws it.
    property Item coverItem: null
    // An invisible Item whose opaque pixels define the visible cover area.
    property Item alphaMask: null

    source: ShaderEffectSource {
        sourceItem: coverMask.coverItem
        hideSource: true
    }
    maskSource: coverMask.alphaMask
    cached: true
}
