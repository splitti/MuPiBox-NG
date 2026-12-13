import QtQuick
import Qt5Compat.GraphicalEffects

// Optional wallpaper-only blur for the audio output chooser.
// Loaded on demand so boxes without Qt5Compat still start the main UI;
// App.qml then renders the same wallpaper without the blur effect.
FastBlur {
    id: backdropBlur
    property Item backdropSource: null

    source: ShaderEffectSource {
        sourceItem: backdropBlur.backdropSource
        hideSource: false
        live: false
    }
    radius: 24
    cached: true
    transparentBorder: false
}
