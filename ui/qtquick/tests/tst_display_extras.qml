import QtQuick 2.15
import QtQuick.Controls 2.15
import QtTest 1.2
import ".." as UI

TestCase {
    id: test
    name: "DisplayExtras"
    when: windowShown
    visible: true
    width: 800; height: 480
    UI.App { id: app; anchors.fill: parent }
    function named(item, name) {
        if (!item) return null
        if (item.objectName === name) return item
        var list = item.children || []
        for (var i = 0; i < list.length; i++) { var found = named(list[i], name); if (found) return found }
        return null
    }
    function twoFingers(from, to) {
        var t = touchEvent(app)
        t.press(1, app, 300, from).press(2, app, 450, from).commit()
        for (var i = 1; i <= 8; i++) { var y = from + (to - from) * i / 8; t.move(1, app, 300, y).move(2, app, 450, y).commit(); wait(16) }
        t.release(1, app, 300, to).release(2, app, 450, to).commit()
        wait(100)
    }
    function test_fullscreen() {
        wait(500)
        var bar = named(app, "global-status-bar")
        app.playerView = false
        app.parentalLocked = false
        app.activeCategoryId = "c"
        app.extras = {}
        var y = bar.y
        twoFingers(360, 120)
        compare(app.coverFullscreen, false, "off by default")
        app.extras = {cover_fullscreen: true}
        twoFingers(360, 120)
        compare(app.coverFullscreen, true, "two fingers up")
        verify(bar.y + bar.height <= 0.5, "header gone " + bar.y)
        verify(named(app, "cover-fullscreen-exit").visible)
        twoFingers(120, 360)
        compare(app.coverFullscreen, false, "two fingers down")
        compare(bar.y, y)
        twoFingers(360, 120)
        mouseClick(named(app, "cover-fullscreen-exit"))
        compare(app.coverFullscreen, false, "button")
        twoFingers(360, 120)
        app.activeCategoryId = ""
        compare(app.coverFullscreen, false, "leaving the covers")
        app.activeCategoryId = "c"
        compare(app.coverFullscreen, false, "not remembered")
    }
    ListView {
        id: list
        width: 400; height: 100; orientation: ListView.Horizontal
        boundsBehavior: Flickable.DragOverBounds
        model: 8
        delegate: Item { width: 100; height: 100 }
        onDragEnded: app.coverDragEnded(this)
        z: 2000
    }
    // A cover under the fingers must not count as tapped.
    MouseArea { id: cover; x: 250; y: 200; width: 250; height: 180; z: 1500; property int taps: 0; onClicked: taps++ }
    function test_swipe_is_no_tap() {
        app.playerView = false
        app.activeCategoryId = "c"
        app.extras = {cover_fullscreen: true}
        twoFingers(360, 120)
        compare(app.coverFullscreen, true)
        compare(cover.taps, 0)
        app.coverFullscreenWanted = false
    }

    // The real lists of the box, with their own snapping and highlight range.
    function covers(count) {
        var items = []
        for (var i = 0; i < count; i++)
            items.push({id: "i" + i, kind: "local-folder", title: "Album " + i, cover: "", provider: "local-library",
                        capabilities: {can_play: true}})
        return [{id: "c", labels: {de: "Musik"}, rows: [{id: "r", labels: {de: "Musik"}, display_mode: "coverflow", items: items}]}]
    }
    function find(item, test) {
        if (!item) return null
        if (test(item)) return item
        var list = item.children || []
        for (var i = 0; i < list.length; i++) { var found = find(list[i], test); if (found) return found }
        return null
    }
    // In screen pixels, like a finger: the canvas is scaled on small displays.
    function drag(list, dx) {
        var p = list.mapToItem(app, list.width / 2, list.height / 2)
        var way = (dx < 0 ? -1 : 1) * app.width * 0.45
        var x = app.width / 2 - way / 2
        mousePress(app, x, p.y)
        for (var i = 1; i <= 10; i++) mouseMove(app, x + way * i / 10, p.y, 16)
        mouseRelease(app, x + way, p.y)
        wait(900)
    }
    function wraps(list, label) {
        verify(list, label)
        compare(list.count, 6, label)
        list.currentIndex = 5; list.positionViewAtIndex(5, ListView.Center); wait(400)
        drag(list, -360)
        compare(list.currentIndex, 0, label + ": past the end")
        list.currentIndex = 0; list.positionViewAtIndex(0, ListView.Center); wait(400)
        drag(list, 360)
        compare(list.currentIndex, 5, label + ": past the start")
    }
    function show(classic) {
        app.playerView = false
        app.parentalLocked = false
        app.homeReady = true
        app.classicHome = classic
        app.categories = covers(6)
        app.activeCategoryId = classic ? "" : "c"
        wait(800)
    }
    function test_real_cover_flow() {
        app.extras = {cover_loop: true, cover_fullscreen: true}
        show(false)
        var list = find(app, function(i) { return i.visible && i.count === 6 && i.spacing < 0 && i.currentIndex !== undefined })
        wraps(list, "cover flow")
        // Two fingers over the real covers.
        twoFingers(360, 120)
        compare(app.coverFullscreen, true, "swipe over the covers")
        app.coverFullscreenWanted = false
        app.extras = {cover_hide_names: true, cover_hide_scrollbar: true}
        wait(400)
    }
    function test_real_classic_stage() {
        app.extras = {cover_loop: true}
        show(true)
        var list = named(app, "classic-cover-strip")
        wraps(list, "classic stage")
        app.classicHome = false
    }

    function test_loop() {
        app.extras = {cover_loop: true}
        list.positionViewAtEnd(); list.currentIndex = 7
        wait(100)
        mouseDrag(list, 350, 50, -300, 0)
        wait(100)
        compare(list.currentIndex, 0, "past the end")
        wait(400)
        list.positionViewAtBeginning()
        mouseDrag(list, 50, 50, 300, 0)
        wait(100)
        compare(list.currentIndex, 7, "past the start")
        wait(400)
        app.extras = {}
        list.positionViewAtEnd(); list.currentIndex = 7
        mouseDrag(list, 350, 50, -300, 0)
        compare(list.currentIndex, 7, "off")
    }
}
