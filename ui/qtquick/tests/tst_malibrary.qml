import QtQuick 2.15
import QtTest 1.2

// A whole Music Assistant library: late answers, sorting and patience.
TestCase {
    id: testCase
    name: "MusicAssistantLibrary"
    visible: true
    width: 800
    height: 480
    when: windowShown

    property var library: ({provider: "music-assistant", type: "library", id: "albums:all", title: "Alben", sort_mode: "alpha_desc"})
    property var letter: ({provider: "music-assistant", type: "library", id: "albums:all:A", title: "A", sort_mode: "alpha_desc"})

    function createApp() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480, apiCandidates: ["http://127.0.0.1:1"]})
        verify(app !== null)
        return app
    }

    function test_late_answer_is_dropped() {
        var app = createApp()
        verify(app.staleBrowseAnswer(library), "nothing is open")
        app.spotifyBrowseStack = [library]
        verify(!app.staleBrowseAnswer(library))
        app.spotifyBrowseStack = [library, letter]
        verify(app.staleBrowseAnswer(library), "the child is one level deeper")
        verify(!app.staleBrowseAnswer(letter))
        verify(!app.staleBrowseAnswer({provider: "spotify", type: "artist", id: "x"}), "other lists behave as before")
        app.destroy()
    }

    function test_sorting_is_kept_and_first_load_may_take_longer() {
        var app = createApp()
        verify(app.contentBrowseEndpoint(letter).indexOf("id=albums%3Aall%3AA") > 0)
        verify(app.contentBrowseEndpoint(letter).indexOf("sort_mode=alpha_desc") > 0)
        verify(app.contentBrowseTimeout(library) > 20000)
        compare(app.contentBrowseTimeout({provider: "music-assistant", type: "album"}), 0)
        compare(app.contentBrowseTimeout({provider: "tidal", type: "library"}), 0)
        app.destroy()
    }

    function countObjects(item) {
        var n = 1
        for (var i = 0; i < item.children.length; i++) n += countObjects(item.children[i])
        return n
    }

    function test_long_letter_data() {
        return [{tag: "vertical"}, {tag: "horizontal"}, {tag: "coverflow"}]
    }

    // A series files hundreds of titles under one letter. The display must
    // only build what is visible, no matter how long the list is.
    function test_long_letter(data) {
        var app = createApp()
        app.spotifyBrowseStack = [{provider: "music-assistant", type: "library", id: "albums:all:F", title: "F", display_mode: data.tag}]
        var area = findChild(app, "spotify-browse-area")
        verify(area !== null)
        var built = []
        for (var size of [200, 1500]) {
            var items = []
            for (var i = 0; i < size; i++)
                items.push({provider: "music-assistant", name: "Folge " + (i + 1), subtitle: "Band", kind: "album",
                            browse_target: {provider: "music-assistant", type: "album", id: String(i), uri: "library://album/" + i}})
            var started = Date.now()
            app.spotifyBrowseItems = items
            app.spotifyBrowseLoading = false
            tryVerify(function() { return area.visible })
            waitForRendering(app)
            wait(50)
            compare(area.mode, data.tag)
            built.push(countObjects(area))
            console.log(data.tag, size, "objects", built[built.length - 1], "ms", Date.now() - started)
        }
        verify(built[0] > 20, "something is shown")
        verify(built[1] < built[0] * 1.2, "1500 titles build " + built[1] + " objects, 200 build " + built[0])
        app.destroy()
    }

    function test_back_from_a_letter() {
        var app = createApp()
        app.spotifyBrowseStack = [library, letter]
        app.spotifyBrowseBack()
        compare(app.spotifyBrowseStack.length, 1)
        verify(app.spotifyBrowseLoading)
        // Left before the library answered: nothing may stay in progress.
        app.spotifyBrowseBack()
        compare(app.spotifyBrowseStack.length, 0)
        verify(!app.spotifyBrowseLoading)
        app.destroy()
    }
}
