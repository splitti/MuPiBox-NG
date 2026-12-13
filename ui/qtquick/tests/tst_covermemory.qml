import QtQuick 2.15
import QtTest 1.2
import "../game" as Game

TestCase {
    id: checks
    name: "CoverMemoryNG"
    width: 800
    height: 480
    when: windowShown

    Game.CoverMemory {
        id: memory
        anchors.fill: parent
        apiBase: "http://127.0.0.1:19991"
    }

    function test_classic_offline() {
        memory.choosePairs(4)
        memory.chooseMode("classic")
        compare(memory.mode, "classic")
        compare(memory.phase, "playing")
        compare(memory.game.cards.length, 8)
        memory.chooseTheme("animals")
        verify(memory.game.cards.every(function(card) { return card.group === "animals" }))
        memory.chooseTheme("numbers")
        verify(memory.game.cards.every(function(card) { return card.group === "numbers" }))
        memory.chooseTheme("shapes")
        verify(memory.game.cards.every(function(card) { return card.group === "shapes" }))
    }

    function test_cover_round_and_fallback() {
        memory.covers = [
            {id:"a", cover:"/api/cover/a"}, {id:"b", cover:"/api/cover/b"},
            {id:"c", cover:"/api/cover/c"}, {id:"d", cover:"/api/cover/d"},
            {id:"e", cover:"/api/cover/e"}, {id:"f", cover:"/api/cover/f"},
            {id:"g", cover:"/api/cover/g"}, {id:"h", cover:"/api/cover/h"}
        ]
        memory.chooseMode("covers")
        memory.choosePairs(6)
        memory.startRound()
        compare(memory.game.cards.length, 12)
        compare(memory.phase, "playing")
        memory.turn(0)
        compare(memory.game.first, 0)
        memory.turn(0)
        compare(memory.game.attempts, 0)
        var other = -1
        for (var n = 1; n < memory.game.cards.length; n++) {
            if (memory.game.cards[n].id === memory.game.cards[0].id) {
                other = n
                break
            }
        }
        verify(other > 0)
        memory.turn(other)
        compare(memory.game.matched, 1)
        memory.covers = []
        memory.useClassicFallback()
        compare(memory.mode, "classic")
        compare(memory.phase, "playing")
        verify(memory.fallbackNotice)
    }
}
