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

    function test_back_from_a_letter() {
        var app = createApp()
        app.spotifyBrowseStack = [library, letter]
        app.spotifyBrowseBack()
        compare(app.spotifyBrowseStack.length, 1)
        verify(app.spotifyBrowseLoading)
        app.destroy()
    }
}
