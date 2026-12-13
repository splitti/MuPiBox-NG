import QtQuick
import QtQuick.Window
import ".." as Ui

Window {
    visible: true
    width: 800
    height: 480
    Ui.App { id: app; anchors.fill: parent }
    Timer {
        interval: 750
        running: true
        onTriggered: {
            app.touchPlugins = [
                {id:"official.klang-memory", name:"Klang-Memory", category:"games"},
                {id:"official.cover-memory", name:"Cover-Memory", category:"games"},
                {id:"official.mupi-lost-notes", name:"MuPi und die verlorenen Noten", category:"games"},
                {id:"community.mupi-klavier", name:"MuPi Klavier", category:"learning"},
                {id:"official.mupi-malbuch", name:"MuPi Malbuch", category:"creative"}
            ]
            if (app.pluginHomeItems("games").length !== 3 ||
                app.pluginHomeItems("learning").length !== 1 ||
                app.pluginHomeItems("creative").length !== 1)
                throw Error("Community categories missing migrated apps")
            console.log("GAMES_CARDS_SMOKE_OK")
            Qt.quit()
        }
    }
}
