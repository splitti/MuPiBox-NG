.pragma library

// Pixel-worm screensaver game logic (no QML dependencies, unit-testable).
//
// Cells are numeric ids (y * gw + x). The body lives in a ring buffer of cell
// ids plus a occupancy grid, so a step needs no allocation and no string keys.
// Move choice: largest reachable area first (so the worm does not wall itself
// in), then food distance and a straight-ahead bonus. One flood fill normally
// serves all candidates.

var DX = [1, -1, 0, 0]
var DY = [0, 0, 1, -1]

// Upper bound for the flood fill. The original code counted up to 500 cells;
// 300 keeps game-overs rare (~1 per 50k steps) for 40% less work than 500.
var AREA_CAP = 300

function create(gw, gh, requestedLength, rng) {
    gw = Math.max(4, gw | 0)
    gh = Math.max(4, gh | 0)
    var cells = gw * gh
    var initial = Math.min(Math.max(3, requestedLength | 0), Math.max(3, Math.floor(gw / 2) - 2))
    initial = Math.min(initial, cells - 1)
    var w = {
        gw: gw, gh: gh, cells: cells,
        ring: new Int32Array(cells),   // body cell ids, oldest first from `start`
        start: 0, length: 0,
        occ: new Uint8Array(cells),
        mark: new Int32Array(cells), stamp: 0,
        queue: new Int32Array(cells),
        cand: new Int32Array(12), areas: new Int32Array(4),
        dx: 1, dy: 0,
        food: -1, score: 0,
        // diagnostics for tests/benchmarks
        floodFills: 0, expanded: 0, steps: 0,
        lastDir: -1, lastAte: false
    }
    var startX = Math.max(1, Math.floor((gw - initial) / 2))
    var y = Math.floor(gh / 2)
    for (var i = 0; i < initial; ++i) pushHead(w, y * gw + startX + i)
    spawnFood(w, rng)
    return w
}

function pushHead(w, cell) {
    w.ring[(w.start + w.length) % w.cells] = cell
    w.length += 1
    w.occ[cell] = 1
}

function popTail(w) {
    var cell = w.ring[w.start]
    w.start = (w.start + 1) % w.cells
    w.length -= 1
    w.occ[cell] = 0
}

function cellAt(w, index) {            // 0 = tail ... length-1 = head
    return w.ring[(w.start + index) % w.cells]
}

function headCell(w) { return cellAt(w, w.length - 1) }
function tailCell(w) { return w.ring[w.start] }
function cellX(w, cell) { return cell % w.gw }
function cellY(w, cell) { return (cell - (cell % w.gw)) / w.gw }

function spawnFood(w, rng) {
    if (w.length >= w.cells) { w.food = -1; return false }
    for (var attempt = 0; attempt < 240; ++attempt) {
        var cell = Math.floor(rng() * w.cells)
        if (w.occ[cell] === 0) { w.food = cell; return true }
    }
    for (var c = 0; c < w.cells; ++c) {
        if (w.occ[c] === 0) { w.food = c; return true }
    }
    w.food = -1
    return false
}

function floodLimit(w) {
    return AREA_CAP
}

// Number of cells reachable from `from`, counted up to `limit`. The tail cell
// is walkable when `tailMoves` (the worm does not grow on this step).
function reachableArea(w, from, tailMoves, limit) {
    w.floodFills += 1
    w.stamp += 1
    if (w.stamp > 2000000000) { w.mark.fill(0); w.stamp = 1 }
    var stamp = w.stamp, mark = w.mark, occ = w.occ, queue = w.queue
    var gw = w.gw, gh = w.gh
    var tail = tailMoves ? tailCell(w) : -1
    var head = 0, tailIdx = 0
    queue[tailIdx++] = from
    mark[from] = stamp
    while (head < tailIdx && head < limit) {
        var cell = queue[head++]
        var x = cell % gw
        var y = (cell - x) / gw
        for (var d = 0; d < 4; ++d) {
            var nx = x + DX[d], ny = y + DY[d]
            if (nx < 0 || nx >= gw || ny < 0 || ny >= gh) continue
            var n = ny * gw + nx
            if (mark[n] === stamp) continue
            if (occ[n] !== 0 && n !== tail) continue
            mark[n] = stamp
            queue[tailIdx++] = n
        }
    }
    w.expanded += head
    return head
}

// Picks a direction index (0..3 into DX/DY) or -1 when no legal move exists.
//
// The area behind each candidate is counted with a flood fill. The candidates
// are neighbours of the head, so when one flood reaches another candidate both
// share the same area (same tail rule): one flood then serves all of them.
function chooseMove(w, rng) {
    var head = headCell(w)
    var hx = cellX(w, head), hy = cellY(w, head)
    var tail = tailCell(w)
    var foodX = w.food >= 0 ? cellX(w, w.food) : -1
    var foodY = w.food >= 0 ? cellY(w, w.food) : -1
    var limit = floodLimit(w)
    var cand = w.cand, areas = w.areas, count = 0
    for (var d = 0; d < 4; ++d) {
        if (DX[d] === -w.dx && DY[d] === -w.dy) continue
        var nx = hx + DX[d], ny = hy + DY[d]
        if (nx < 0 || nx >= w.gw || ny < 0 || ny >= w.gh) continue
        var n = ny * w.gw + nx
        var eating = n === w.food
        if (w.occ[n] !== 0 && !(n === tail && !eating)) continue
        cand[count * 3] = d
        cand[count * 3 + 1] = n
        cand[count * 3 + 2] = eating ? 1 : 0
        areas[count] = -1
        count += 1
    }
    var best = -1, bestScore = -1e9
    for (var i = 0; i < count; ++i) {
        var cell = cand[i * 3 + 1], isEating = cand[i * 3 + 2]
        if (areas[i] < 0) {
            var area = reachableArea(w, cell, isEating === 0, limit)
            areas[i] = area
            for (var j = i + 1; j < count; ++j) {
                if (areas[j] < 0 && cand[j * 3 + 2] === isEating && w.mark[cand[j * 3 + 1]] === w.stamp)
                    areas[j] = area
            }
        }
        var score = Math.min(areas[i], limit) * 5
        if (foodX >= 0) score -= (Math.abs(foodX - cellX(w, cell)) + Math.abs(foodY - cellY(w, cell))) * 2
        var dir = cand[i * 3]
        if (DX[dir] === w.dx && DY[dir] === w.dy) score += 6
        score += rng() * 3
        if (score > bestScore) { bestScore = score; best = dir }
    }
    return best
}

// Advances the worm one cell in direction `dir`. Returns true when it ate.
function advance(w, dir, rng) {
    var head = headCell(w)
    var n = (cellY(w, head) + DY[dir]) * w.gw + cellX(w, head) + DX[dir]
    var eating = n === w.food
    if (!eating) popTail(w)
    pushHead(w, n)
    w.dx = DX[dir]
    w.dy = DY[dir]
    if (eating) {
        w.score += 1
        spawnFood(w, rng)
    }
    return eating
}

// One game tick. Returns 1 = moved, 2 = moved and ate, 0 = no legal move.
function step(w, rng) {
    w.steps += 1
    var dir = chooseMove(w, rng)
    w.lastDir = dir
    if (dir < 0) return 0
    w.lastAte = advance(w, dir, rng)
    return w.lastAte ? 2 : 1
}

// Turbo only shortens the timer interval; this decides when a burst starts.
function nextTurboSteps(current, enabled, chancePercent, rng) {
    if (current > 0) return current - 1
    var chance = Math.max(1, Math.min(25, chancePercent))
    if (enabled && rng() * 100 < chance) return 7 + Math.floor(rng() * 10)
    return 0
}
