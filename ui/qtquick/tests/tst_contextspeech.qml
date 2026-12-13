import QtQuick 2.15
import QtTest 1.2

// Regression tests for ContextBar TTS speech-source resolution (Phase 11
// hardware-acceptance FINAL CORRECTNESS round, §3: "long-press TTS on the
// Player context title spoke a completely different album" bug).
//
// Root cause: contextBarSpeechSource() used to return null for the Player
// context (no speech source was ever registered there), which disabled
// the context-title MouseArea -- a disabled QtQuick MouseArea does not
// consume touch events, so a long-press fell through to whatever was
// rendered underneath (a stale Home/browse card) and fired ITS OWN
// unrelated speech source. Like tst_activesource.qml, this re-declares
// the exact functions under test as a standalone QtObject rather than
// loading the real Main.qml (whose Component.onCompleted fires real
// network requests) -- keep these bodies byte-identical to Main.qml's
// contextBarActive/contextBarTitle/contextBarSpeechSource/currentTrack/
// currentDisplayTitle and their showSpotifyBar dependency.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "ContextSpeech"

    QtObject {
        id: subject
        property bool largeUI: true
        property var playerState: ({"state": "stopped", "queue": [], "index": 0})
        property var spotifyState: ({"connected": false, "playing": false, "paused": false, "track": null})
        property bool spotifyActive: spotifyState.connected && (spotifyState.playing || spotifyState.paused)
        property string activeSource: "none"
        property bool showSpotifyBar: activeSource === "spotify"
        property var spotifyBrowseStack: []
        property bool spotifyBrowseActive: spotifyBrowseStack.length > 0
        property bool playerView: false
        property bool playerQueueViewOpen: false
        property var categories: []
        property string activeCategoryId: ""
        property var activeCategory: {
            if (activeCategoryId === "") return null
            for (var i = 0; i < categories.length; ++i) {
                if (categories[i].id === activeCategoryId) return categories[i]
            }
            return null
        }

        function currentTrack() {
            var queue = playerState.queue || []
            var index = Number(playerState.index || 0)
            return index >= 0 && index < queue.length ? queue[index] : null
        }
        function currentDisplayTitle() {
            if (showSpotifyBar) return (spotifyState.track && spotifyState.track.name) || "Spotify Connect"
            var track = currentTrack()
            return track ? track.title : "Such dir etwas aus"
        }
        function contextBarActive() {
            if (spotifyBrowseActive && !playerView) return "spotify"
            if (largeUI && playerView && ((playerState.queue || []).length > 0 || spotifyActive)) return "player"
            if (activeCategory) return "category"
            return ""
        }
        function contextBarTitle() {
            var active = contextBarActive()
            if (active === "spotify") {
                var top = spotifyBrowseStack.length > 0 ? spotifyBrowseStack[spotifyBrowseStack.length - 1] : null
                return top ? top.title : ""
            }
            if (active === "player") {
                if (playerQueueViewOpen) return "Titelliste"
                return currentDisplayTitle()
            }
            if (active === "category") return activeCategory.labels ? (activeCategory.labels.de || activeCategory.id) : activeCategory.id
            return ""
        }
        function contextBarSpeechSource() {
            var active = contextBarActive()
            if (active === "category" && activeCategory)
                return {type: activeCategory.speech_source_type, ref: activeCategory.speech_source_ref}
            if (active === "player" && !playerQueueViewOpen) {
                if (showSpotifyBar) {
                    var uri = spotifyState.track && spotifyState.track.uri
                    return uri ? {type: "spotify-track", ref: uri} : null
                }
                if ((playerState.queue || []).length > 0)
                    return {type: "queue-item", ref: String(playerState.index || 0)}
            }
            return null
        }

        function reset() {
            playerState = {"state": "stopped", "queue": [], "index": 0}
            spotifyState = {"connected": false, "playing": false, "paused": false, "track": null}
            activeSource = "none"
            spotifyBrowseStack = []
            playerView = false
            playerQueueViewOpen = false
            categories = []
            activeCategoryId = ""
        }
    }

    function init() {
        subject.reset()
    }

    // Album A browse -> start Album B/track -> Player context displays B
    // -> long press context -> speech request must resolve B, never A.
    function test_album_switch_resolves_current_not_previous() {
        // Browsing artist -> Album A opened as a browse frame.
        subject.spotifyBrowseStack = [{type: "artist", id: "artist1", title: "Artist"}, {type: "album", id: "albumA", title: "Album A"}]
        // Player starts playing a track from Album B instead (e.g. the
        // user backed out and played something else) -- spotifyBrowseStack
        // is deliberately left populated (see navBack's restore design),
        // so the Player being frontmost is what must win.
        subject.activeSource = "spotify"
        subject.playerView = true
        subject.spotifyState = {"connected": true, "playing": true, "paused": false, "track": {"name": "Danger Zone", "uri": "spotify:track:B123"}}
        compare(subject.contextBarActive(), "player")
        compare(subject.contextBarTitle(), "Danger Zone")
        var source = subject.contextBarSpeechSource()
        verify(source !== null)
        compare(source.type, "spotify-track")
        compare(source.ref, "spotify:track:B123")
        verify(source.ref !== "albumA")
    }

    // After Next track: the speech source ref must follow the track.
    function test_next_track_updates_speech_source() {
        subject.activeSource = "spotify"
        subject.playerView = true
        subject.spotifyState = {"connected": true, "playing": true, "paused": false, "track": {"name": "Track One", "uri": "spotify:track:1"}}
        var first = subject.contextBarSpeechSource()
        compare(first.ref, "spotify:track:1")
        subject.spotifyState = {"connected": true, "playing": true, "paused": false, "track": {"name": "Track Two", "uri": "spotify:track:2"}}
        var second = subject.contextBarSpeechSource()
        compare(second.ref, "spotify:track:2")
        compare(subject.contextBarTitle(), "Track Two")
    }

    // Local queue: speech source follows the queue index, matching the
    // queue view's own per-row source type ("queue-item").
    function test_local_queue_item_resolves_current_index() {
        subject.activeSource = "local"
        subject.playerView = true
        subject.playerState = {"state": "playing", "queue": [{"title": "First"}, {"title": "Second"}], "index": 1}
        var source = subject.contextBarSpeechSource()
        compare(source.type, "queue-item")
        compare(source.ref, "1")
        compare(subject.contextBarTitle(), "Second")
    }

    // Spotify -> Radio -> Spotify transitions: the stale first Spotify
    // track's URI must never resurface once Radio (local) took over and
    // a different Spotify track later starts.
    function test_spotify_radio_spotify_transition_never_stale() {
        subject.activeSource = "spotify"
        subject.playerView = true
        subject.spotifyState = {"connected": true, "playing": true, "paused": false, "track": {"name": "Old Song", "uri": "spotify:track:old"}}
        compare(subject.contextBarSpeechSource().ref, "spotify:track:old")

        // Radio (local) takes over.
        subject.activeSource = "local"
        subject.playerState = {"state": "playing", "queue": [{"title": "Radio Station", "provider": "radio"}], "index": 0}
        var radioSource = subject.contextBarSpeechSource()
        compare(radioSource.type, "queue-item")
        compare(subject.contextBarTitle(), "Radio Station")

        // Spotify resumes with a genuinely different track.
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected": true, "playing": true, "paused": false, "track": {"name": "New Song", "uri": "spotify:track:new"}}
        var finalSource = subject.contextBarSpeechSource()
        compare(finalSource.ref, "spotify:track:new")
        verify(finalSource.ref !== "spotify:track:old")
    }

    // Back/forward navigation: after Back restores an open category, its
    // own registered speech source resolves, not a leftover Player one.
    function test_back_to_category_resolves_category_source() {
        subject.categories = [{id: "cat1", labels: {de: "Musik"}, speech_source_type: "category", speech_source_ref: "cat1"}]
        subject.activeCategoryId = "cat1"
        subject.playerView = false
        var source = subject.contextBarSpeechSource()
        compare(source.type, "category")
        compare(source.ref, "cat1")
    }

    // Queue view open: the title is the generic "Titelliste" label, which
    // has nothing meaningful to speak -- must stay a genuine no-op, not
    // resolve to the underlying track.
    function test_queue_view_open_has_no_speech_source() {
        subject.activeSource = "local"
        subject.playerView = true
        subject.playerQueueViewOpen = true
        subject.playerState = {"state": "playing", "queue": [{"title": "First"}], "index": 0}
        compare(subject.contextBarTitle(), "Titelliste")
        compare(subject.contextBarSpeechSource(), null)
    }
}
