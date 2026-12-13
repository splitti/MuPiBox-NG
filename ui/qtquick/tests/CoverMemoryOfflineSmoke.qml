import QtQuick
import QtQuick.Window
import "../game" as Game

// A clean NG without network, media or cache must still provide a playable
// classic board, even when the Covers mode was the initial selection.
Window {
    visible:true
    width:800;height:480
    Game.CoverMemory {
        id:memory
        anchors.fill:parent
        apiBase:"http://127.0.0.1:19991"
    }
    Timer {
        interval:200;running:true;repeat:false
        onTriggered:memory.loadCovers()
    }
    Timer {
        interval:1600;running:true;repeat:false
        onTriggered:{
            if(memory.mode!=="classic" || memory.phase!=="playing" ||
                memory.game.cards.length!==12 || !memory.fallbackNotice)
                throw Error("cover-less box did not auto-fallback to a playable classic memory")
            console.log("COVER_MEMORY_OFFLINE_SMOKE_OK")
            Qt.quit()
        }
    }
}
