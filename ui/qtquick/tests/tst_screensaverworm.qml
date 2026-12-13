import QtQuick 2.15
import QtTest 1.2
import "../ScreensaverWorm.js" as SW

// Game-logic tests for the pixel-worm screensaver (ScreensaverWorm.js).
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    name: "ScreensaverWorm"

    function seeded(seed) {
        var a = seed
        return function() {
            a = (a + 0x6D2B79F5) >>> 0
            var t = a
            t = Math.imul(t ^ (t >>> 15), t | 1)
            t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
            return ((t ^ (t >>> 14)) >>> 0) / 4294967296
        }
    }

    // Builds a worm whose body cells (tail first) and direction are fixed.
    function make(gw, gh, cells, dx, dy, food) {
        var w = SW.create(gw, gh, 3, seeded(1))
        while (w.length > 0) {
            var t = w.ring[w.start]
            w.occ[t] = 0
            w.start = (w.start + 1) % w.cells
            w.length -= 1
        }
        for (var i = 0; i < cells.length; ++i) {
            w.ring[(w.start + w.length) % w.cells] = cells[i]
            w.length += 1
            w.occ[cells[i]] = 1
        }
        w.dx = dx
        w.dy = dy
        w.food = food === undefined ? -1 : food
        return w
    }

    function bodyCells(w) {
        var out = []
        for (var i = 0; i < w.length; ++i) out.push(SW.cellAt(w, i))
        return out
    }

    function assertConsistent(w) {
        var seen = {}
        var cells = bodyCells(w)
        for (var i = 0; i < cells.length; ++i) {
            verify(!seen[cells[i]], "body overlaps itself at cell " + cells[i])
            seen[cells[i]] = true
            compare(w.occ[cells[i]], 1)
        }
        var occupied = 0
        for (var c = 0; c < w.cells; ++c) occupied += w.occ[c]
        compare(occupied, w.length, "occupancy grid matches body length")
    }

    function test_neverReversesIntoOwnBody() {
        // Worm heading right on row 5, neck directly left of the head.
        var w = make(20, 10, [53, 54, 55], 1, 0)
        var rng = seeded(3)
        for (var i = 0; i < 200; ++i) {
            var dir = SW.chooseMove(w, rng)
            verify(dir >= 0)
            verify(!(SW.DX[dir] === -w.dx && SW.DY[dir] === -w.dy), "reversed")
            SW.advance(w, dir, rng)
        }
        assertConsistent(w)
    }

    function test_avoidsWalls() {
        // Head in the top-right corner moving right: only down is legal.
        var w = make(10, 8, [8, 9], 1, 0)
        var dir = SW.chooseMove(w, seeded(2))
        compare(SW.DX[dir], 0)
        compare(SW.DY[dir], 1)
    }

    function test_avoidsBodyCollision() {
        // Head at (5,5) heading right; body blocks up and right, tail is far away.
        //   . X .      row 4: (5,4) blocked
        //   <- H X     row 5: (6,5) blocked
        var gw = 12
        var cells = [4 * gw + 5, 4 * gw + 6, 5 * gw + 6, 6 * gw + 6, 6 * gw + 5, 5 * gw + 5]
        // tail (5,4) ... head (5,5): worm curls; down (5,6) is body too.
        var w = make(gw, 10, cells, 0, 1)
        var dir = SW.chooseMove(w, seeded(4))
        verify(dir >= 0)
        var next = (5 + SW.DY[dir]) * gw + 5 + SW.DX[dir]
        verify(w.occ[next] === 0 || next === SW.tailCell(w), "moved into the body")
    }

    function test_followingTailIsLegal() {
        // A 2x2 loop: the only way out is into the cell the tail is leaving.
        var gw = 6
        var cells = [1 * gw + 1, 1 * gw + 2, 2 * gw + 2, 2 * gw + 1]   // tail (1,1) head (1,2)... square
        var w = make(gw, 6, cells, 0, -1)
        var dir = SW.chooseMove(w, seeded(5))
        verify(dir >= 0, "tail cell must count as free when the worm does not grow")
    }

    function test_prefersFoodWhenSafe() {
        // Straight on is blocked by the wall; up and down are both safe and the
        // food sits straight above, so "up" must win every time.
        var gw = 40, gh = 24, y = 12
        for (var i = 0; i < 40; ++i) {
            var w = make(gw, gh, [y * gw + 37, y * gw + 38, y * gw + 39], 1, 0, 5 * gw + 39)
            var dir = SW.chooseMove(w, seeded(100 + i))
            compare(SW.DY[dir], -1, "should turn towards the food")
        }
    }

    function test_keepsHeadingRatherThanZigZagging() {
        // Food is slightly off to the side: the straight bonus keeps the worm on
        // course most of the time instead of jittering (same weights as before).
        var gw = 60, gh = 30, y = 15, straight = 0
        for (var i = 0; i < 60; ++i) {
            var w = make(gw, gh, [y * gw + 10, y * gw + 11, y * gw + 12], 1, 0, 12 * gw + 40)
            if (SW.DX[SW.chooseMove(w, seeded(300 + i))] === 1) straight += 1
        }
        verify(straight >= 50, "straight " + straight + "/60")
    }

    function test_eatingGrowsAndRespawnsFood() {
        var gw = 20, gh = 10
        var w = make(gw, gh, [5 * gw + 3, 5 * gw + 4, 5 * gw + 5], 1, 0, 5 * gw + 6)
        var rng = seeded(8)
        var dir = SW.chooseMove(w, rng)
        // Force the move onto the food cell.
        dir = 0
        verify(SW.advance(w, dir, rng))
        compare(w.length, 4)
        compare(w.score, 1)
        verify(w.food >= 0 && w.occ[w.food] === 0, "new food must be on a free cell")
        assertConsistent(w)
    }

    function test_leavesDeadEndWhenPossible() {
        // Head at (8,4) heading right. Ahead is a closed one-cell-wide corridor
        // (x 9..12 on row 4, roof/floor/cap made of body) with the food inside;
        // up is open space. The area check must keep the worm out.
        var gw = 20, gh = 10, body = []
        // Tail first. The tail (8,5) is far from the corridor, so freeing it
        // does not open the dead end.
        body.push(5 * gw + 8)                                      // tail, below the head
        for (var x = 9; x <= 13; ++x) body.push(5 * gw + x)        // floor
        body.push(4 * gw + 13)                                     // cap
        for (var x2 = 13; x2 >= 9; --x2) body.push(3 * gw + x2)    // roof
        body.push(4 * gw + 8)                                      // head
        var entered = 0
        for (var i = 0; i < 30; ++i) {
            var w = make(gw, gh, body, 1, 0, 4 * gw + 11)
            var dir = SW.chooseMove(w, seeded(50 + i))
            verify(dir >= 0)
            if (SW.DX[dir] === 1) entered += 1
            verify(w.floodFills > 0, "dead-end decision must use the area check")
        }
        compare(entered, 0, "worm entered the closed corridor")
    }

    function test_gameOverWhenNoLegalMove() {
        // Head boxed in by walls and its own body: (0,0) corner, body at (1,0) and (0,1).
        var gw = 8
        var cells = [1 * gw + 1, 1 * gw + 0, 0 * gw + 0 + 0]
        // build: tail (1,1), then (0,1), head (0,0); free neighbour (1,0) is occupied by extra segment
        cells = [2 * gw + 1, 1 * gw + 1, 0 * gw + 1, 1 * gw + 0, 0 * gw + 0]
        var w = make(gw, 8, cells, -1, 0)
        compare(SW.chooseMove(w, seeded(7)), -1)
        compare(SW.step(w, seeded(7)), 0)
    }

    function test_longWormOnLongGridStaysConsistent() {
        var rng = seeded(11)
        var w = SW.create(133, 80, 80, rng)      // pixel 6: widest grid
        var ate = 0
        for (var i = 0; i < 4000; ++i) {
            var r = SW.step(w, rng)
            if (r === 0) w = SW.create(133, 80, 80, rng)
            if (r === 2) ate += 1
            if (i % 500 === 0) assertConsistent(w)
        }
        assertConsistent(w)
        verify(ate > 0, "worm never found any food")
    }

    function test_smallGridStaysConsistent() {
        var rng = seeded(12)
        var w = SW.create(4, 4, 80, rng)
        for (var i = 0; i < 2000; ++i) {
            if (SW.step(w, rng) === 0) w = SW.create(4, 4, 80, rng)
            assertConsistent(w)
        }
    }

    function test_initialLengthIsClampedToGrid() {
        var w = SW.create(66, 40, 80, seeded(1))
        compare(w.length, 31, "start length is limited to half the grid width, the worm grows by eating")
        var tiny = SW.create(4, 4, 80, seeded(1))
        verify(tiny.length >= 3 && tiny.length < 16)
    }

    function test_oneFloodFillServesAllCandidatesInOpenSpace() {
        var gw = 66, gh = 40
        var w = make(gw, gh, [20 * gw + 30, 20 * gw + 31, 20 * gw + 32], 1, 0, 10 * gw + 50)
        SW.chooseMove(w, seeded(21))
        compare(w.floodFills, 1, "candidates in one open region share a single flood fill")
        verify(w.expanded <= SW.AREA_CAP, "flood fill must stop at the cap")
    }

    function test_separateRegionsGetSeparateAreas() {
        // The head sits in a one-cell gap of a vertical wall of body cells with a
        // closed pocket on one side: candidates lead to different regions.
        var gw = 14, gh = 9
        var body = []
        for (var y = 8; y >= 0; --y) if (y !== 4) body.push(y * gw + 7)   // wall x=7, gap at y=4
        body.push(4 * gw + 6)                                              // head in front of the gap
        var w = make(gw, gh, body, 1, 0, 4 * gw + 12)
        var dir = SW.chooseMove(w, seeded(31))
        verify(dir >= 0)
        verify(w.floodFills >= 1)
    }

    function test_floodAreaIsExactBelowTheCap() {
        // A sealed 3x2 room: from inside, exactly six cells are reachable.
        var gw = 12, gh = 8
        var body = []
        for (var x = 2; x <= 6; ++x) body.push(1 * gw + x)     // top wall
        for (var x2 = 6; x2 >= 2; --x2) body.push(4 * gw + x2) // bottom wall
        body.push(2 * gw + 2); body.push(3 * gw + 2)           // left wall
        body.push(2 * gw + 6); body.push(3 * gw + 6)           // right wall
        var w = make(gw, gh, body, 1, 0)
        compare(SW.reachableArea(w, 2 * gw + 3, false, SW.AREA_CAP), 6)
    }

    function test_floodAreaIsCapped() {
        var w = SW.create(66, 40, 31, seeded(1))
        compare(SW.reachableArea(w, 0, true, SW.AREA_CAP), SW.AREA_CAP)
    }

    function test_turboOnlyChangesTiming() {
        // Turbo state is separate from the worm: identical seeds give identical games.
        function play(turbo) {
            var rng = seeded(77)
            var turboRng = seeded(5)
            var w = SW.create(66, 40, 31, rng)
            var turboSteps = 0
            var trace = []
            for (var i = 0; i < 600; ++i) {
                turboSteps = SW.nextTurboSteps(turboSteps, turbo, 25, turboRng)
                if (SW.step(w, rng) === 0) w = SW.create(66, 40, 31, rng)
                trace.push(SW.headCell(w))
            }
            return trace.join(",")
        }
        compare(play(true), play(false))
    }

    function test_turboBurstLength() {
        var rng = function() { return 0 }          // always below the chance, minimal burst
        compare(SW.nextTurboSteps(0, true, 5, rng), 7)
        compare(SW.nextTurboSteps(0, false, 5, rng), 0)
        compare(SW.nextTurboSteps(3, true, 5, rng), 2)
        var high = function() { return 0.999 }
        compare(SW.nextTurboSteps(0, true, 5, high), 0)
    }
}
