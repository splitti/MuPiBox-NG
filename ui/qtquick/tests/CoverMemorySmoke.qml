import QtQuick
import QtQuick.Window
import "../game" as Game

Window {
    id: screen;visible:true;width:800;height:480
    property int checks:0
    function check(ok,msg){checks++;if(!ok)throw Error(msg)}
    Game.CoverMemory {id:memory;anchors.fill:parent}
    Timer {
        interval:250;running:true;repeat:false
        onTriggered:{
            memory.covers=[
                {id:"a",cover:"/api/cover/a"},{id:"b",cover:"/api/cover/b"},
                {id:"c",cover:"/api/cover/c"},{id:"d",cover:"/api/cover/d"},
                {id:"e",cover:"/api/cover/e"},{id:"f",cover:"/api/cover/f"},
                {id:"g",cover:"/api/cover/g"},{id:"h",cover:"/api/cover/h"}
            ]
            memory.startRound()
            check(memory.phase==="playing","game begins with local cover list")
            check(memory.game.cards.length===12,"normal difficulty uses six pairs")
            memory.choosePairs(4)
            check(memory.game.cards.length===8,"easy difficulty uses four pairs")
            memory.choosePairs(8)
            check(memory.game.cards.length===16,"hard difficulty uses eight pairs")
            memory.turn(0)
            check(memory.game.first===0,"first card opens on touch")
            memory.turn(0)
            check(memory.game.attempts===0,"tapping same card twice is ignored")
            var partner=-1
            for(var i=1;i<memory.game.cards.length;i++){
                if(memory.game.cards[i].id===memory.game.cards[0].id){partner=i;break}
            }
            check(partner>0,"matching partner exists")
            memory.turn(partner)
            check(memory.game.matched===1,"matching pair stays visible")
            check(memory.game.attempts===1,"attempt counted correctly")
            memory.startRound()
            check(memory.seconds===0&&memory.game.attempts===0,"new game resets counters")
            // Two landscape rows keep 4/6/8-pair boards within 800x480.
            var board=null
            function findBoard(item) {
                if (!item) return null
                if (item.objectName==="cover-memory-board") return item
                var children=item.children||[]
                for(var n=0;n<children.length;n++){
                    var result=findBoard(children[n])
                    if(result)return result
                }
                return null
            }
            board=findBoard(memory)
            check(board!==null,"playing board exists")
            memory.choosePairs(8)
            check(board.columns===8,"8 pairs use two rows")
            check(board.width<=800 && board.y+board.height<=480,"8 pairs fit the touchscreen")
            memory.choosePairs(6)
            check(board.columns===6,"6 pairs use two rows")
            memory.choosePairs(4)
            check(board.columns===4,"4 pairs use two rows")
            memory.choosePairs(8)
            memory.chooseMode("classic")
            check(memory.phase==="playing" && memory.mode==="classic","classic starts without API")
            check(memory.game.cards.length===16,"classic respects 8-pair difficulty")
            check(memory.game.cards.every(function(c){return c.group!=="" && c.cover===""}),"classic uses vector motifs only")
            memory.chooseTheme("animals")
            check(memory.game.cards.every(function(c){return c.group==="animals"}),"animals category")
            memory.chooseTheme("numbers")
            check(memory.game.cards.every(function(c){return c.group==="numbers"}),"numbers category")
            memory.chooseTheme("shapes")
            check(memory.game.cards.every(function(c){return c.group==="shapes"}),"shapes category")
            memory.chooseTheme("mixed")
            check(memory.game.cards.length===16,"mixed 8 pairs")
            memory.covers=[]
            memory.useClassicFallback()
            check(memory.mode==="classic"&&memory.fallbackNotice,"automatic offline fallback")
            check(memory.phase==="playing","fallback has playable board")
            console.log("COVER_MEMORY_SMOKE_OK",checks)
            Qt.quit()
        }
    }
}
