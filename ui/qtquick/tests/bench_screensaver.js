// Benchmark + behaviour comparison for the pixel-worm screensaver logic.
//   node ui/qtquick/tests/bench_screensaver.js [steps] [pixel] [length]
// "legacy" is the move logic that App.qml used before ScreensaverWorm.js
// (string keys, a flood fill per candidate on every step), kept verbatim so the
// speed-up and the game behaviour can be compared on the same seed.
const fs = require('fs'), path = require('path')
const src = fs.readFileSync(path.join(__dirname, '..', 'ScreensaverWorm.js'), 'utf8')
// new Function runs in the main realm; vm.runInNewContext is ~25x slower in V8.
const SW = new Function(src.replace(/^\.pragma.*\n/, '') + '\n;return {create,step,chooseMove,advance,cellAt,cellX,cellY,headCell}')()

function rngFor(seed) {                       // mulberry32, reproducible
  let a = seed >>> 0
  return () => { a = (a + 0x6D2B79F5) >>> 0; let t = a; t = Math.imul(t ^ (t >>> 15), t | 1); t ^= t + Math.imul(t ^ (t >>> 7), t | 61); return ((t ^ (t >>> 14)) >>> 0) / 4294967296 }
}

// ---- legacy implementation (copied from the old App.qml) ----
function legacyGame(gw, gh, requested, rng) {
  const g = {dx: 1, dy: 0, fx: -1, fy: -1, score: 0, segments: [], flood: 0}
  const key = (x, y) => String(x) + ':' + String(y)
  const initial = Math.min(requested, Math.max(3, Math.floor(gw / 2) - 2))
  const sx = Math.max(1, Math.floor((gw - initial) / 2)), y = Math.floor(gh / 2)
  for (let i = 0; i < initial; ++i) g.segments.push({x: sx + i, y})
  function spawn(segments) {
    const occ = {}
    segments.forEach(s => occ[key(s.x, s.y)] = true)
    for (let a = 0; a < 240; ++a) {
      const x = Math.floor(rng() * gw), yy = Math.floor(rng() * gh)
      if (!occ[key(x, yy)]) { g.fx = x; g.fy = yy; return }
    }
    g.fx = g.fy = -1
  }
  function area(sx, sy, segments, tailMoves) {
    g.flood += 1
    const blocked = {}
    for (let i = tailMoves ? 1 : 0; i < segments.length; ++i) blocked[key(segments[i].x, segments[i].y)] = true
    delete blocked[key(sx, sy)]
    const queue = [{x: sx, y: sy}], seen = {}
    seen[key(sx, sy)] = true
    let count = 0
    const dirs = [{x: 1, y: 0}, {x: -1, y: 0}, {x: 0, y: 1}, {x: 0, y: -1}]
    while (queue.length > 0 && count < 500) {
      const cell = queue.shift(); count += 1
      for (const d of dirs) {
        const nx = cell.x + d.x, ny = cell.y + d.y
        if (nx < 0 || nx >= gw || ny < 0 || ny >= gh) continue
        const k = key(nx, ny)
        if (blocked[k] || seen[k]) continue
        seen[k] = true; queue.push({x: nx, y: ny})
      }
    }
    return count
  }
  function choose(segments) {
    const head = segments[segments.length - 1]
    const dirs = [{x: 1, y: 0}, {x: -1, y: 0}, {x: 0, y: 1}, {x: 0, y: -1}], choices = []
    for (const d of dirs) {
      if (d.x === -g.dx && d.y === -g.dy) continue
      const nx = head.x + d.x, ny = head.y + d.y
      if (nx < 0 || nx >= gw || ny < 0 || ny >= gh) continue
      const eating = nx === g.fx && ny === g.fy
      let collision = false
      for (let j = eating ? 0 : 1; j < segments.length; ++j) if (segments[j].x === nx && segments[j].y === ny) { collision = true; break }
      if (collision) continue
      const a = area(nx, ny, segments, !eating)
      const dist = g.fx >= 0 ? Math.abs(g.fx - nx) + Math.abs(g.fy - ny) : 0
      choices.push({x: d.x, y: d.y, nx, ny, eating, score: a * 5 - dist * 2 + (d.x === g.dx && d.y === g.dy ? 6 : 0) + rng() * 3})
    }
    if (!choices.length) return null
    choices.sort((a, b) => b.score - a.score)
    return choices[0]
  }
  spawn(g.segments)
  g.step = () => {
    const segments = g.segments.slice()
    const m = choose(segments)
    if (!m) return 0
    g.dx = m.x; g.dy = m.y
    segments.push({x: m.nx, y: m.ny})
    if (m.eating) { g.score += 1; spawn(segments) } else segments.shift()
    g.segments = segments
    return m.eating ? 2 : 1
  }
  g.cells = () => g.segments.map(s => s.y * gw + s.x)
  return g
}

// ---- driver ----
const steps = +process.argv[2] || 20000
const pixel = +process.argv[3] || 12
const length = +process.argv[4] || 80
const gw = Math.max(4, Math.floor(800 / pixel)), gh = Math.max(4, Math.floor(480 / pixel))

function run(name, make, seed) {
  const rng = rngFor(seed)
  let game = make(rng), over = 0, ate = 0, selfHits = 0, done = 0
  const t0 = process.hrtime.bigint()
  while (done < steps) {
    const r = game.step(rng)
    done += 1
    if (r === 0) { over += 1; game = make(rng); continue }
    if (r === 2) ate += 1
    const cells = game.cells(), set = new Set(cells)
    if (set.size !== cells.length) selfHits += 1
  }
  const ms = Number(process.hrtime.bigint() - t0) / 1e6
  return {name, ms, over, ate, selfHits, flood: game.flood}
}
function modern(rng) {
  const w = SW.create(gw, gh, length, rng)
  return {step: r => SW.step(w, r), cells: () => { const o = []; for (let i = 0; i < w.length; ++i) o.push(SW.cellAt(w, i)); return o }, get flood() { return w.floodFills }}
}
const legacy = rng => legacyGame(gw, gh, length, rng)

console.log(`grid ${gw}x${gh}, length ${length}, ${steps} steps (checks included in time)`)
// Time without the per-step self-collision verification: run bare loops too.
function bare(make, seed) {
  const rng = rngFor(seed); let g = make(rng), n = 0
  const t0 = process.hrtime.bigint()
  while (n < steps) { n += 1; if (g.step(rng) === 0) g = make(rng) }
  return Number(process.hrtime.bigint() - t0) / 1e6
}
const rows = []
for (const seed of [1, 2, 3]) {
  rows.push(run('legacy', legacy, seed), run('modern', modern, seed))
}
const agg = {}
for (const r of rows) { const a = agg[r.name] ||= {over: 0, ate: 0, selfHits: 0}; a.over += r.over; a.ate += r.ate; a.selfHits += r.selfHits }
const tl = bare(legacy, 9), tm = bare(modern, 9)
console.log(`legacy: ${(tl / steps * 1000).toFixed(1)} us/step   modern: ${(tm / steps * 1000).toFixed(1)} us/step   speed-up x${(tl / tm).toFixed(1)}`)
for (const k of Object.keys(agg)) console.log(`${k.padEnd(7)} per ${3 * steps} steps: game-overs ${agg[k].over}, food eaten ${agg[k].ate}, self-collisions ${agg[k].selfHits}`)
if (agg.modern.selfHits) { console.error('FAIL: modern logic let the worm hit itself'); process.exit(1) }
