import QtQuick
import QtQuick.Window
import ".." as Ui

// Documentation screenshots of the REAL touch UI (App.qml) against the
// isolated demo backend started by scripts/capture-doc-touch-screenshots.sh.
// Writes to /tmp/mupibox-doc-touch (qmlscene treats extra arguments as files).
Window {
    id: harness
    visible: true; width: 800; height: 480
    property string outDir: "/tmp/mupibox-doc-touch"
    property int stage: 0
    Ui.App { id: app; anchors.fill: parent }

    function shot(name) {
        app.grabToImage(function(r) { r.saveToFile(outDir + "/" + name + ".png"); console.log("DOC_SHOT", name) })
    }
    function findItem(title) {
        var cats = app.categories || []
        for (var c = 0; c < cats.length; c++)
            for (var r = 0; r < (cats[c].rows || []).length; r++) {
                var items = cats[c].rows[r].items || []
                for (var i = 0; i < items.length; i++)
                    if (items[i].title === title) return items[i]
            }
        return null
    }
    Timer {
        interval: 2500; repeat: true; running: true
        onTriggered: {
            harness.stage++
            switch (harness.stage) {
            case 2: harness.shot("touch-home"); break
            case 3: app.activateHomeItem(harness.findItem("MuPi im Weltall"), null); break
            case 5: harness.shot("touch-player"); break
            case 6: app.playerView = false; break
            case 7: harness.shot("touch-miniplayer"); break
            case 8: app.openCategory("music"); break
            case 9: harness.shot("touch-coverflow"); break
            case 10: app.navBack(); app.openGames(); break
            case 11: harness.shot("touch-games"); break
            case 12: Qt.quit()
            }
        }
    }
}
