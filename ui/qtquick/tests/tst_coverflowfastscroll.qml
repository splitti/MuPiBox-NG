import QtQuick
import QtTest

TestCase {
    id: testCase
    name: "CoverflowFastScroll"
    width: 800
    height: 480
    visible: true
    when: windowShown
    property var app

    function init() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        // Isolate synthetic models from the real box polling its live library.
        app = component.createObject(testCase, {width: width, height: height, apiCandidates: ["http://127.0.0.1:1"]})
        verify(app !== null, component.errorString())
    }

    function cleanup() {
        if (app) app.destroy()
        app = null
        wait(10)
    }

    function items(count) {
        var result = []
        for (var i = 0; i < count; ++i) {
            result.push({id:"item"+i, title:"Album "+i, name:"Album "+i,
                requires:"offline", kind:"album", provider_type:"album",
                provider_uri:"spotify:album:"+i, command:"local:album:"+i})
        }
        return result
    }

    function setCategory(count) {
        app.categories = [{id:"test", labels:{de:"Test"}, rows:[
            {id:"r", display_mode:"coverflow", items:items(count)}]}]
        app.activeCategoryId = "test"
    }

    function setBrowse(count) {
        app.spotifyBrowseStack = [{provider:"spotify", type:"artist", id:"test",
                                    title:"Test", display_mode:"coverflow"}]
        app.spotifyBrowseItems = items(count)
        app.spotifyBrowseLoading = false
        app.spotifyBrowseComplete = true
    }

    function checkNavigation(slider, view) {
        tryCompare(view, "count", 200)
        tryCompare(slider, "visible", true)
        verify(slider.y >= view.y + view.height, "slider overlaps card viewport")
        compare(slider.to, 199)
        // Touch/click endpoints must reach the first and last selected item.
        mouseClick(slider, slider.width - 6, slider.height / 2)
        tryCompare(view, "currentIndex", 199)
        tryCompare(slider, "value", 199)
        tryVerify(function() { return view.currentItem !== null }, 1000)
        tryVerify(function() { return view.currentItem && Math.abs(view.currentItem.x + view.currentItem.width / 2
                        - view.contentX - view.width / 2) < 10 }, 1500, "last cover not centered")
        mouseClick(slider, 6, slider.height / 2)
        tryCompare(view, "currentIndex", 0)
        tryCompare(slider, "value", 0)
        tryVerify(function() { return view.currentItem && Math.abs(view.currentItem.x + view.currentItem.width / 2
                        - view.contentX - view.width / 2) < 10 }, 1500, "first cover not centered")
        // Drag the handle across the track.
        mouseDrag(slider, slider.handle.x + slider.handle.width/2,
                  slider.height/2, slider.width/2 - 15, 0)
        tryVerify(function() { return view.currentIndex > 80 && view.currentIndex < 120 })
        compare(slider.value, view.currentIndex)
        // Ordinary carousel flicks must move the same thumb, without
        // requiring a new tap on the slider.
        var prior = view.currentIndex
        view.flick(-1000, 0)
        tryVerify(function() { return view.currentIndex > prior }, 2000)
        tryCompare(slider, "value", view.currentIndex)
        tryVerify(function() { return !view.moving }, 3000)
        compare(slider.value, view.currentIndex)
        verify(!app.spotifyPending && !app.playerView, "scroll must not start playback")
    }

    function test_category_navigation_and_compact_player() {
        app.playerMode = "persistent"
        app.miniPlayerSize = "compact"
        app.activeSource = "local"
        app.playerState = {state:"paused", queue:[{id:"old", title:"Old"}], index:0, position:0, duration:100}
        setCategory(200)
        tryVerify(function() { return !!findChild(app, "category-coverflow-fast-scroll") })
        var slider = findChild(app, "category-coverflow-fast-scroll")
        var view = findChild(app, "category-coverflow-list")
        var player = findChild(app, "mini-player-bar")
        verify(player.visible)
        checkNavigation(slider, view)
        verify(slider.mapToItem(app, 0, slider.height).y <= player.mapToItem(app, 0, 0).y,
               "slider must be above the compact mini player")
        setCategory(3)
        tryVerify(function() {
            var next = findChild(app, "category-coverflow-fast-scroll")
            return next && !next.visible
        })
    }

    function test_browse_touch_and_pagination() {
        setBrowse(30)
        app.spotifyBrowseComplete = false
        var slider = findChild(app, "browse-coverflow-fast-scroll")
        var view = findChild(app, "spotify-coverflow-list")
        tryCompare(slider, "visible", true)
        compare(slider.to, 29)
        var y = slider.height / 2
        touchEvent(slider).press(0, slider, slider.width - 6, y).commit()
        touchEvent(slider).release(0, slider, slider.width - 6, y).commit()
        tryCompare(view, "currentIndex", 29)
        touchEvent(slider).press(0, slider, slider.handle.x + slider.handle.width/2, y).commit()
        touchEvent(slider).move(0, slider, slider.width / 2, y).commit()
        touchEvent(slider).release(0, slider, slider.width / 2, y).commit()
        tryVerify(function() { return view.currentIndex >= 13 && view.currentIndex <= 16 })
        compare(slider.value, view.currentIndex)
        // The slider must only navigate the loaded list, not request more.
        verify(!app.spotifyBrowseLoadingMore)
        compare(view.count, 30)
        verify(slider.mapToItem(app, 0, slider.height).y < app.height - 48)
    }

    function test_browse_navigation_and_model_changes() {
        setBrowse(200)
        var slider = findChild(app, "browse-coverflow-fast-scroll")
        var view = findChild(app, "spotify-coverflow-list")
        verify(slider && view)
        checkNavigation(slider, view)
        app.spotifyBrowseItems = items(9)
        tryCompare(view, "count", 9)
        tryCompare(slider, "visible", false)
        app.spotifyBrowseItems = items(10)
        tryCompare(slider, "visible", true)
        compare(slider.to, 9)
        verify(slider.value >= 0 && slider.value <= 9)
        app.spotifyBrowseItems = []
        tryCompare(view, "count", 0)
        tryCompare(slider, "visible", false)
    }
}
