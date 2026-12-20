import QtQuick
import QtTest
import ".." as Ui

// A slowly drifting decoration must not make the screen redraw at the full
// display rate. On an idle box it is the only thing that moves.
TestCase {
    id: screen
    name: "EffectFrameRate"
    width: 800
    height: 480
    visible: true
    when: windowShown
    property int frames: 0

    Connections {
        target: screen.Window.window
        function onFrameSwapped() { screen.frames++ }
    }
    Ui.EffectEngine { id: engine; anchors.fill: parent; allowed: true }

    function cleanup() { engine.mode = "off"; engine.calendarDate = new Date(2026, 11, 20) }
    function framesWithin(ms) {
        wait(300) // first frames after loading
        frames = 0
        wait(ms)
        return frames
    }
    function test_effectsDrawSlowly_data() {
        return [
            {tag: "snow", first: "snow-flake-0", limit: 25},
            {tag: "bubbles", first: "ambient-bubbles-0", limit: 25},
            {tag: "leaves", first: "ambient-leaves-0", limit: 25},
            {tag: "fireflies", first: "ambient-fireflies-0", limit: 25},
            {tag: "ghosts", first: "seasonal-figure-0", limit: 35},
            {tag: "halloween", first: "seasonal-figure-0", limit: 35},
            {tag: "birthday", first: "seasonal-figure-0", limit: 35}
        ]
    }
    function test_effectsDrawSlowly(row) {
        engine.mode = row.tag
        tryCompare(engine, "effectLoaded", true)
        const first = findChild(engine, row.first)
        verify(first)
        const before = first.progress
        const drawn = framesWithin(2000) / 2
        verify(drawn <= row.limit, drawn + " frames per second, at most " + row.limit)
        verify(drawn >= 5, "the effect stands still: " + drawn + " frames per second")
        // It covers the same distance as before: 8 to 32 seconds per pass.
        const moved = first.progress - before
        verify(moved < 0 || (moved > 2 / 40 && moved < 3.5 / 8), "progress moved by " + moved)
    }
    function test_poppedBubbleStaysInPlace() {
        engine.mode = "bubbles"
        tryCompare(engine, "effectLoaded", true)
        const bubble = findChild(engine, "ambient-bubbles-3")
        verify(bubble)
        bubble.pop()
        verify(bubble.popping)
        const place = bubble.progress
        wait(120) // two steps, the bubble bursts for 180 ms
        verify(bubble.popping)
        compare(bubble.progress, place)
        tryCompare(bubble, "popping", false)
        const start = bubble.progress
        tryVerify(() => bubble.progress > start, 1000, "the new bubble does not rise")
    }
    // Items with different opacities cannot be drawn in one call. The
    // particles therefore carry their transparency in their colours.
    function test_particlesShareOneOpacity_data() {
        return [{tag: "snow", first: "snow-flake-"}, {tag: "bubbles", first: "ambient-bubbles-"},
                {tag: "leaves", first: "ambient-leaves-"}, {tag: "fireflies", first: "ambient-fireflies-"}]
    }
    function test_particlesShareOneOpacity(row) {
        engine.mode = row.tag
        engine.intensity = "high"
        tryCompare(engine, "effectLoaded", true)
        const opacities = {}
        let alphas = 0
        for (let i = 0; i < 40; i++) {
            const p = findChild(engine, row.first + i)
            if (!p) continue
            opacities[p.opacity] = true
            if (p.color.a < 1) alphas++
        }
        compare(Object.keys(opacities).length, 1, JSON.stringify(Object.keys(opacities)))
        if (row.tag !== "bubbles" && row.tag !== "leaves") verify(alphas > 10, "transparency moved into the colour")
        engine.intensity = "low"
    }
    function test_burstParticlesShareOneOpacity() {
        engine.mode = "confetti"
        tryCompare(engine, "effectLoaded", true)
        engine.touch(300, 200)
        tryVerify(() => engine.activeParticleCount > 0)
        wait(400)
        const pool = engine.children[0].item.children
        const opacities = {}
        let fading = 0
        for (const p of pool) {
            if (!p.visible || p.lifetime === undefined) continue
            opacities[p.opacity] = true
            if (p.color.a < 0.8) fading++
        }
        compare(Object.keys(opacities).length, 1)
        verify(fading > 0, "particles fade through their colour")
    }
    function test_nothingIsDrawnWithoutAnEffect() {
        engine.mode = "off"
        tryCompare(engine, "effectLoaded", false)
        verify(framesWithin(1000) <= 2)
    }
}
