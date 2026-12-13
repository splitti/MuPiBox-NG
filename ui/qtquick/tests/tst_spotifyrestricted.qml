import QtQuick 2.15
import QtTest 1.2

// Regression for Soloist accepting Play but refusing an account-restricted
// track later. Keep the state transitions synchronized with App.qml.
TestCase {
    name: "SpotifyRestricted"

    Item {
        id: subject
        property var playerState: ({"queue":[]})
        property var spotifyState: ({"connected":false,"playing":false,"paused":false,"track":null})
        property string activeSource: "none"
        readonly property bool spotifyActive: spotifyState.connected && (spotifyState.playing || spotifyState.paused)
        readonly property bool showSpotifyBar: activeSource === "spotify"
        property bool playerView: false
        property bool playerQueueViewOpen: false
        property bool spotifyQueueLoading: false
        property string spotifyActiveContentType: ""
        property string spotifyActiveContentId: ""
        property var spotifyQueueItems: []
        property string _spotifyQueueLoadedFor: ""
        readonly property bool playerContentVisible: (playerState.queue || []).length > 0 || spotifyActive
            || (showSpotifyBar && spotifyActiveContentType !== "")
        readonly property bool playerLayerShown: playerView && playerContentVisible
        property string spotifyTrackProbeURI: ""
        property int spotifyTrackProbeRetry: 0
        property string lastMessage: ""

        Timer { id: spotifyTrackPlayProbe; interval: 5000; repeat: false }
        function showMessage(msg) { lastMessage = msg }
        function parseSpotifyContainerURI(uri) {
            if (!uri) return null
            var match = /^spotify:(album|playlist|show):([^:]+)$/.exec(uri)
            return match ? {type: match[1], id: match[2]} : null
        }
        function clearSpotifyActiveContent() {
            spotifyActiveContentType = ""
            spotifyActiveContentId = ""
            spotifyQueueItems = []
            _spotifyQueueLoadedFor = ""
        }
        // Mirrors the Spotify branch of playContentTarget().
        function genericPlaySucceeded(target) {
            activeSource = "spotify"
            var container = parseSpotifyContainerURI(target.context_uri || target.uri || "")
            if (container) {
                if (spotifyActiveContentType !== container.type || spotifyActiveContentId !== container.id) {
                    spotifyQueueItems = []
                    _spotifyQueueLoadedFor = ""
                }
                spotifyActiveContentType = container.type
                spotifyActiveContentId = container.id
            } else {
                clearSpotifyActiveContent()
            }
            playerView = true
        }
        function queueCount() {
            if (showSpotifyBar && spotifyQueueLoading) return "Lädt …"
            var titles = showSpotifyBar ? spotifyQueueItems : (playerState.queue || [])
            return String(titles.length) + " Titel"
        }
        function isRowCurrent(uri) {
            return !!(spotifyActive && uri && spotifyState.track && uri === spotifyState.track.uri)
        }
        function verifySpotifySelectedTrack(data) {
            if (!spotifyTrackProbeURI) return
            if (data && data.buffering && spotifyTrackProbeRetry === 0) {
                spotifyTrackProbeRetry = 1
                spotifyTrackPlayProbe.restart()
                return
            }
            var requested = spotifyTrackProbeURI
            spotifyTrackProbeURI = ""
            if (!showSpotifyBar || !data) return
            if (!data.connected) {
                showMessage("Spotify-Verbindung nicht aktiv. Bitte MuPiBox in Spotify als Gerät auswählen.")
                return
            }
            if ((data.playing || data.paused) && data.track && data.track.uri === requested) return
            showMessage("Spotify hat den gewählten Titel nicht abgespielt. Möglicherweise nicht verfügbar oder im Konto gesperrt.")
        }
        function reset() {
            spotifyTrackPlayProbe.stop()
            playerState = {"queue":[]}
            spotifyState = {"connected":false,"playing":false,"paused":false,"track":null}
            activeSource = "none"
            playerView = false
            playerQueueViewOpen = false
            spotifyQueueLoading = false
            spotifyQueueItems = []
            spotifyTrackProbeURI = ""
            spotifyTrackProbeRetry = 0
            lastMessage = ""
            clearSpotifyActiveContent()
        }
    }
    function init() { subject.reset() }
    function test_generic_album_starts_with_known_context() {
        subject.genericPlaySucceeded({"type":"spotify-album","uri":"spotify:album:TOURLAUB"})
        compare(subject.spotifyActiveContentType, "album")
        compare(subject.spotifyActiveContentId, "TOURLAUB")
    }
    function test_generic_track_preserves_parent_album_context() {
        subject.genericPlaySucceeded({"type":"spotify-track","uri":"spotify:track:abc","context_uri":"spotify:album:TOURLAUB"})
        compare(subject.spotifyActiveContentType, "album")
        compare(subject.spotifyActiveContentId, "TOURLAUB")
    }
    function test_changing_album_resets_old_queue() {
        subject.genericPlaySucceeded({"type":"spotify-album","uri":"spotify:album:A"})
        subject.spotifyQueueItems = [{"name":"Old"}]
        subject._spotifyQueueLoadedFor = "album:A"
        subject.genericPlaySucceeded({"type":"spotify-album","uri":"spotify:album:B"})
        compare(subject.spotifyQueueItems.length, 0)
        compare(subject._spotifyQueueLoadedFor, "")
    }
    function test_stopped_spotify_retains_player_and_queue() {
        subject.genericPlaySucceeded({"type":"spotify-album","uri":"spotify:album:TOURLAUB"})
        subject.playerQueueViewOpen = true
        subject.spotifyQueueItems = [{"name":"In the Netto"}]
        subject.spotifyState = {"connected":true,"playing":false,"paused":false,"track":null}
        verify(!subject.spotifyActive)
        verify(subject.playerLayerShown)
        compare(subject.queueCount(), "1 Titel")
    }
    function test_external_stopped_spotify_has_no_fabricated_queue() {
        subject.activeSource = "spotify"
        subject.playerView = true
        verify(!subject.playerLayerShown)
    }
    function test_loading_count_and_local_count() {
        subject.genericPlaySucceeded({"type":"spotify-album","uri":"spotify:album:A"})
        subject.spotifyQueueLoading = true
        compare(subject.queueCount(), "Lädt …")
        subject.spotifyQueueLoading = false
        subject.activeSource = "local"
        subject.playerState = {"queue":[{},{}]}
        compare(subject.queueCount(), "2 Titel")
    }
    function test_missing_spotify_track_returns_bool_false() {
        compare(typeof subject.isRowCurrent("spotify:track:abc"), "boolean")
        verify(!subject.isRowCurrent("spotify:track:abc"))
    }
    function test_stopped_track_does_not_block_queue_tap() {
        subject.activeSource = "spotify"
        subject.spotifyState = {"connected":true,"playing":false,"paused":false,"track":{"uri":"spotify:track:abc"}}
        verify(!subject.isRowCurrent("spotify:track:abc"))
    }
    function test_track_played_as_requested_has_no_error() {
        subject.activeSource = "spotify"
        subject.spotifyTrackProbeURI = "spotify:track:abc"
        subject.verifySpotifySelectedTrack({"connected":true,"playing":true,"track":{"uri":"spotify:track:abc"}})
        compare(subject.lastMessage, "")
        compare(subject.spotifyTrackProbeURI, "")
    }
    function test_accepted_but_stopped_shows_no_unconfirmed_reason() {
        subject.activeSource = "spotify"
        subject.spotifyTrackProbeURI = "spotify:track:3eN9iafrVs6Hm4kiKPqVCT"
        subject.verifySpotifySelectedTrack({"connected":true,"playing":false,"paused":false,"track":null})
        verify(subject.lastMessage.indexOf("nicht abgespielt") !== -1)
        verify(subject.lastMessage.indexOf("Möglicherweise") !== -1)
    }
    function test_automatically_skipped_track_reports_unavailable() {
        subject.activeSource = "spotify"
        subject.spotifyTrackProbeURI = "spotify:track:blocked"
        subject.verifySpotifySelectedTrack({"connected":true,"playing":true,"track":{"uri":"spotify:track:next"}})
        verify(subject.lastMessage.indexOf("nicht abgespielt") !== -1)
    }
    function test_buffering_delays_judgement_once() {
        subject.activeSource = "spotify"
        subject.spotifyTrackProbeURI = "spotify:track:abc"
        subject.verifySpotifySelectedTrack({"connected":true,"buffering":true,"playing":false,"track":null})
        compare(subject.spotifyTrackProbeRetry, 1)
        compare(subject.spotifyTrackProbeURI, "spotify:track:abc")
        verify(spotifyTrackPlayProbe.running)
    }
    function test_disconnected_status_explains_connection_problem() {
        subject.activeSource = "spotify"
        subject.spotifyTrackProbeURI = "spotify:track:abc"
        subject.verifySpotifySelectedTrack({"connected":false,"playing":false})
        verify(subject.lastMessage.indexOf("Spotify-Verbindung") !== -1)
    }
    function test_other_source_cannot_trigger_spotify_warning() {
        subject.activeSource = "local"
        subject.spotifyTrackProbeURI = "spotify:track:abc"
        subject.verifySpotifySelectedTrack({"connected":true,"playing":false,"track":null})
        compare(subject.lastMessage, "")
    }
}
