import QtQuick
import QtTest
import ".." as Ui

// The player view redraws only when there is something new to see.
TestCase {
    id: screen
    name: "PlayerRedraws"
    width: 800
    height: 480
    visible: true
    when: windowShown
    property int frames: 0
    property int paints: 0

    Connections {
        target: screen.Window.window
        function onFrameSwapped() { screen.frames++ }
    }
    Ui.App {
        id: app
        anchors.fill: parent
        visible: false
        apiCandidates: ["http://127.0.0.1:1"]
    }
    Ui.PlayerVisualizer {
        id: visualizer
        width: 400; height: 80
        visible: false
        playing: true
    }
    Connections {
        target: findChild(visualizer, "visualizer-canvas")
        function onPainted() { screen.paints++ }
    }
    Timer {
        id: levels // the backend delivers new levels ten times a second
        interval: 100; repeat: true
        onTriggered: visualizer.analysis = {"available": true, "rms": Math.random(), "peak": 0.8, "transient": 0.2,
            "bands": [Math.random(), Math.random(), Math.random(), Math.random()], "waveform": [0.1, -0.2, 0.3]}
    }
    function cleanup() { levels.stop(); visualizer.visible = false; app.visible = false }

    function test_visualizerPaintsOncePerStep_data() {
        return [
            {tag: "bars"}, {tag: "wave"}, {tag: "mirror-spectrum"}, {tag: "retro-peak"},
            {tag: "dots"}, {tag: "pulse"}, {tag: "fog"}, {tag: "fireflies"}, {tag: "aurora"}, {tag: "particle-orb"}
        ]
    }
    function test_visualizerPaintsOncePerStep(row) {
        visualizer.visualStyle = row.tag
        visualizer.visible = true
        wait(50) // the levels arrive between two steps of the movement
        levels.start()
        wait(300)
        const phase = visualizer.phase
        paints = 0
        wait(1500)
        verify(paints >= 10, "the picture stands still: " + paints + " paints in 1.5 s")
        verify(paints <= 18, paints + " paints in 1.5 s for 15 new levels")
        compare(visualizer.phase > phase, visualizer.needsPhaseAnimation())
    }
    function test_pausedMovingStyleStillShowsItsLastLevels() {
        visualizer.visualStyle = "fog"
        visualizer.playing = false
        visualizer.visible = true
        wait(300)
        paints = 0
        visualizer.analysis = {"available": true, "rms": 0.5, "peak": 0.8, "transient": 0.2, "bands": [0.5, 0.2], "waveform": []}
        tryVerify(() => paints > 0, 1000)
        visualizer.playing = true
    }
    function test_progressMovesInHalfPixels() {
        app.playerState = {"state": "playing", "queue": [{"id": "a", "title": "Test", "duration": 449}], "index": 0, "position": 60, "duration": 449}
        let last = app.progressPixels(400)
        compare(last * 2, Math.round(last * 2))
        fuzzyCompare(last, 400 * 60 / 449, 0.6)
        let changes = 0
        for (let i = 0; i < 20; i++) {
            app.interpTick++
            wait(50)
            const now = app.progressPixels(400)
            if (now !== last) changes++
            last = now
        }
        // 400 pixels in 449 seconds: not even two half pixels per second.
        verify(changes <= 3, changes + " redraws of the bar in one second")
        app.playerState = {"state": "playing", "queue": [{"id": "a", "title": "Test", "duration": 4}], "index": 0, "position": 4, "duration": 4}
        compare(app.progressPixels(400), 400)
    }
}
