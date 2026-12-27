import QtQuick 2.15
import QtTest 1.0
import ".." as UI

TestCase {
    name: "ModularMediaSearch"
    when: windowShown
    visible: true
    width: 800
    height: 480

    QtObject {
        id: fakeKeyboard
        property var target: null
        readonly property bool active: target !== null
    }

    UI.MediaSearchOverlay {
        id: search
        anchors.fill: parent
        keyboard: fakeKeyboard
        enabledByAdmin: false
        labels: ({placeholder:"Search media",hint:"Enter 2 characters",all:"All"})
    }

    function test_search_disabled_by_default() {
        search.enabledByAdmin = false
        search.closeSearch()
        search.openSearch()
        compare(search.opened, false)
        compare(search.visible, false)
        compare(fakeKeyboard.target, null)
    }

    function test_open_close_and_keyboard() {
        search.enabledByAdmin = true
        search.openSearch()
        verify(search.opened)
        verify(search.visible)
        verify(fakeKeyboard.active)
        search.closeSearch()
        compare(search.opened, false)
        compare(fakeKeyboard.target, null)
        compare(search.visible, false)
    }

    function test_disabling_closes_the_overlay() {
        search.enabledByAdmin = true
        search.openSearch()
        verify(search.opened)
        search.enabledByAdmin = false
        compare(search.opened, false)
        compare(search.visible, false)
        compare(fakeKeyboard.target, null)
    }

    SignalSpy { id: chosenSpy; target: search; signalName: "chosen" }

    function hit(provider, id, group) {
        return {provider: provider, type: "spotify-album", provider_type: "album", id: id,
                display_name: "Folge 1", search_key: provider + ":" + id, group_key: group || ""}
    }

    function test_results_are_grouped_and_only_appended() {
        search.enabledByAdmin = true
        search.openSearch()
        search.addResults([hit("local-library", "a", "album|folge1|x"), hit("local-library", "b")])
        search.addResults([hit("spotify", "c", "album|folge1|x"), hit("local-library", "b"), hit("spotify", "d")])
        compare(search.results.length, 3)
        compare(search.results[0].sources.length, 2)
        compare(search.results[1].id, "b")
        compare(search.results[2].id, "d")

        search.source = "spotify"
        compare(search.visibleResults.length, 2)
        search.source = "all"
        search.typeFilter = "artist"
        compare(search.visibleResults.length, 0)
        search.typeFilter = "album"
        compare(search.visibleResults.length, 3)

        chosenSpy.clear()
        search.select(search.results[0])
        compare(chosenSpy.count, 0)
        verify(search.chooser !== null)
        search.pick(search.chooser.sources[1])
        compare(chosenSpy.count, 1)
        compare(chosenSpy.signalArguments[0][0].id, "c")
        compare(search.opened, false)
        compare(search.chooser, null)
        compare(search.typeFilter, "all")
    }

    // MuPiBox-NG#151: closing the search removes the tapped row at once.
    function test_tapping_a_result_opens_it_once() {
        search.enabledByAdmin = true
        search.openSearch()
        search.addResults([hit("local-library", "a", "album|folge1|x"), hit("spotify", "c", "album|folge1|x"), hit("local-library", "b")])
        search.dismissKeyboard() // it leaves room for one row only
        chosenSpy.clear()
        var list = findChild(search, "mediaSearchResults")
        verify(list)
        tryCompare(list, "count", 2)
        list.forceLayout()
        mouseClick(list.itemAtIndex(1))
        compare(chosenSpy.count, 1)
        compare(chosenSpy.signalArguments[0][0].id, "b")
        compare(search.opened, false)
        compare(search.results.length, 0)

        // Several sources: the tap asks first, the choice opens it.
        search.openSearch()
        search.addResults([hit("local-library", "a", "album|folge1|x"), hit("spotify", "c", "album|folge1|x")])
        chosenSpy.clear()
        tryCompare(list, "count", 1)
        list.forceLayout()
        mouseClick(list.itemAtIndex(0))
        compare(chosenSpy.count, 0)
        verify(search.chooser)
        search.pick(search.chooser.sources[1])
        compare(chosenSpy.count, 1)
        compare(chosenSpy.signalArguments[0][0].id, "c")
        compare(search.opened, false)
    }

    function test_media_kinds() {
        var expected = {
            "album": ["album", "local-metadata-album", "local-folder", "nas-folder", "local-metadata-series"],
            "artist": ["artist", "local-metadata-artist"],
            "track": ["track", "episode", "ard-sounds-episode", "podcast-episode"],
            "playlist": ["playlist", "local-playlist"],
            "show": ["show", "podcast", "podcast-feed", "ard-sounds-show"],
            "audiobook": ["audiobook", "audiobookshelf-book", "audible-book"],
            "radio": ["radio", "radio-station", "radio-browser-station"]
        }
        for (var kind in expected)
            expected[kind].forEach(function(type) {
                compare(search.kindOf({provider_type: type}), kind, type)
            })
    }
}
