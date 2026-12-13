import QtQuick
import QtQuick.Window
import ".." as Ui
Window {
    id: screen
    visible: true
    width: 800
    height: 480
    property int checks: 0
    function check(ok, message) {
        checks++
        if (!ok) throw Error(message)
    }
    function find(item, name) {
        if (!item) return null
        if (item.objectName === name) return item
        for (var i=0; item.children && i<item.children.length; i++) {
            var found = find(item.children[i], name)
            if (found) return found
        }
        return null
    }
    Ui.App {id: app; anchors.fill: parent}
    Timer {
        interval: 800
        running: true
        repeat: false
        onTriggered: {
            app.gamesView = true
            app.gamesScreen = "menu"
            app.transientMessage = "Spotify-Befehl konnte nicht ausgefuehrt werden."
            var toast = find(app, "global-status-toast")
            var label = find(app, "global-status-toast-text")
            check(toast !== null && label !== null, "Global toast controls exist")
            check(toast.visible, "Toast visible on Games menu")
            check(label.color.r > 0.95 && label.color.g > 0.9 && label.color.b > 0.9,
                  "Toast text remains light on dark red background")
            check(label.font.pixelSize >= 14, "Toast message is legible on 800px panel")
            check(label.text.indexOf("Spotify-Befehl") >= 0, "Toast displays exact message")
            console.log("GAMES_TOAST_SMOKE_OK", checks)
            Qt.quit()
        }
    }
}
