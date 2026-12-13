import QtQuick
import QtQuick.Window
import ".." as Ui

// Verifies the audio output overlay shows only the (cover-scaled) wallpaper,
// regardless of screen aspect ratio. The optional blur may fail to load on
// older boxes; the unblurred theme wallpaper must remain the fallback.
Window {
    id: screen
    visible: true
    width: 800
    height: 480
    Ui.App {
        id: app
        anchors.fill: parent
        Component.onCompleted: {
            outputTargets = [
                { name: "Diese MuPiBox", kind: "local", active: true, available: true },
                { name: "Kopfhörer", kind: "bluetooth", active: false, available: true }
            ]
            outputPanelVisible = true
        }
    }

    property var resolutions: [[800, 480], [1280, 720], [480, 272]]
    property int caseIndex: 0
    property int checks: 0

    function expect(ok, description) {
        checks++
        if (!ok) throw Error(description)
    }
    function near(actual, expected, description) {
        expect(Math.abs(actual - expected) < 1.5,
               description + " (" + actual + " != " + expected + ")")
    }
    function findNamed(node, name) {
        if (!node) return null
        if (node.objectName === name) return node
        var children = node.children || []
        for (var i = 0; i < children.length; i++) {
            var result = findNamed(children[i], name)
            if (result) return result
        }
        return null
    }
    function check() {
        var panel = findNamed(app, "mupibox-output-panel")
        var backdrop = findNamed(app, "mupibox-output-backdrop")
        var wallpaper = findNamed(app, "mupibox-output-wallpaper-surface")
        var fallback = findNamed(app, "mupibox-output-wallpaper-fallback")
        var blur = findNamed(app, "mupibox-output-wallpaper-blur")
        var bg = findNamed(app, "mupibox-background-canvas")
        expect(panel !== null && panel.visible, "output panel open")
        expect(backdrop !== null && backdrop.clip, "wallpaper clipped inside overlay")
        expect(wallpaper !== null && bg !== null, "theme wallpaper available")
        expect(fallback !== null && fallback.sourceItem === bg, "fallback samples theme")
        expect(blur !== null && blur.active, "optional blur loader is active")
        expect(blur.status === Loader.Ready || blur.status === Loader.Error,
               "optional blur reached a completed state")
        expect(fallback.visible === (blur.status !== Loader.Ready), "fallback state matches blur")
        if (blur.status === Loader.Ready)
            expect(blur.item !== null && blur.item.backdropSource === bg,
                   "blur samples only the theme background")

        // Pixel positions must match the original background canvas even
        // when backgroundScale and uiScale differ on non-5:3 displays.
        var start = wallpaper.mapToItem(app, 0, 0)
        var bgStart = bg.mapToItem(app, 0, 0)
        var end = wallpaper.mapToItem(app, wallpaper.width, wallpaper.height)
        var bgEnd = bg.mapToItem(app, bg.width, bg.height)
        near(start.x, bgStart.x, "wallpaper left " + screen.width)
        near(start.y, bgStart.y, "wallpaper top " + screen.height)
        near(end.x, bgEnd.x, "wallpaper right " + screen.width)
        near(end.y, bgEnd.y, "wallpaper bottom " + screen.height)
    }

    Timer {
        interval: 500
        running: true
        repeat: true
        onTriggered: {
            screen.check()
            screen.caseIndex++
            if (screen.caseIndex >= screen.resolutions.length) {
                console.log("OUTPUT_WALLPAPER_SMOKE_OK", screen.checks)
                stop()
                Qt.quit()
            } else {
                var next = screen.resolutions[screen.caseIndex]
                screen.width = next[0]
                screen.height = next[1]
            }
        }
    }
}
