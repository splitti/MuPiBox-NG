import QtQuick 2.15
import QtTest 1.2

// Regression tests for hiding Home items whose requirement is not met
// (Spotify only with internet and a logged-in player, podcasts/radio/Audible
// only with internet, local media and built-in apps always). Mirrors
// App.qml's itemAvailable(), markInternetUnavailable(), markSpotifyUnready()
// and the availability part of refreshSystem() exactly -- keep these bodies
// in sync.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: root
    property var lockedTileIDs: []
    name: "Availability"

    QtObject {
        id: subject
        property bool networkOnline: true
        property real networkOfflineSince: 0
        property int networkOfflineThresholdMs: 12000
        property bool internetOnline: false
        property bool spotifyReady: false
        property bool audibleReady: false
        property bool tidalReady: false
        property real internetOfflineSince: 0
        property real audibleUnreadySince: 0
        property real spotifyUnreadySince: 0
        property bool systemStatusKnown: false

        function itemAvailable(item) {
            if (!item) return false
            if (item.tile_quota_id && root.lockedTileIDs.indexOf(item.tile_quota_id)>=0) return false
            if (item.offline_available) return true
            switch (item.requires || "") {
            case "offline": return true
            case "spotify": return internetOnline && spotifyReady
            case "audible": return internetOnline && audibleReady
            case "tidal": return internetOnline && tidalReady
            case "internet": return internetOnline
            default: return networkOnline
            }
        }
        function providerLocked(item) {
            return !!item && (item.requires === "spotify" || item.requires === "audible" || item.requires === "tidal") && !itemAvailable(item)
        }
        property string boxLanguage: "de"
        function providerLockedHint(item) {
            var de = boxLanguage === "de"
            if (!internetOnline) return de ? "Kein Internet – Streamingdienste sind gerade nicht verfügbar." : "No internet – streaming services are unavailable right now."
            if (item && item.requires === "tidal") return de ? "TIDAL noch nicht bereit – Verbindung und Anmeldung im Adminbereich prüfen." : "TIDAL is not ready – check connection and login in Admin."
            if (item && item.requires === "spotify") return de ? "Spotify noch nicht bereit – Box einmal in der Spotify-App auswählen." : "Spotify is not ready – select the box once in the Spotify app."
            return de ? "Audible wird noch abgeglichen – gleich noch einmal versuchen." : "Audible is still syncing – try again in a moment."
        }
        function itemVisible(item) {
            return itemAvailable(item) || providerLocked(item)
        }
        function markInternetUnavailable(now) {
            if (!systemStatusKnown) { internetOnline = false; return }
            if (internetOfflineSince === 0) internetOfflineSince = now
            if (now - internetOfflineSince >= networkOfflineThresholdMs) internetOnline = false
        }
        function markSpotifyUnready(now) {
            if (!systemStatusKnown) { spotifyReady = false; return }
            if (spotifyUnreadySince === 0) spotifyUnreadySince = now
            if (now - spotifyUnreadySince >= networkOfflineThresholdMs) spotifyReady = false
        }
        function markAudibleUnready(now) {
            if (!systemStatusKnown) { audibleReady = false; return }
            if (audibleUnreadySince === 0) audibleUnreadySince = now
            if (now - audibleUnreadySince >= networkOfflineThresholdMs) audibleReady = false
        }
        function applySystem(data, now) {
            var reportedOnline = data && data.online !== undefined ? data.online : true
            var reportedInternet = data && data.internet !== undefined ? !!data.internet : reportedOnline
            var reportedSpotify = data && data.spotify_ready !== undefined ? !!data.spotify_ready : reportedInternet
            var reportedAudible = data && data.audible_ready !== undefined ? !!data.audible_ready : reportedInternet
            var reportedTIDAL = !!(data && data.tidal_ready)
            if (reportedOnline) {
                networkOfflineSince = 0
                networkOnline = true
            } else {
                var since = networkOfflineSince === 0 ? now : networkOfflineSince
                networkOfflineSince = since
                if (now - since >= networkOfflineThresholdMs) networkOnline = false
            }
            if (reportedInternet) {
                internetOfflineSince = 0
                internetOnline = true
            } else {
                markInternetUnavailable(now)
            }
            if (reportedSpotify) {
                spotifyUnreadySince = 0
                spotifyReady = true
            } else {
                markSpotifyUnready(now)
            }
            if (reportedAudible) {
                audibleUnreadySince = 0
                audibleReady = true
            } else {
                markAudibleUnready(now)
            }
            tidalReady = reportedTIDAL
            systemStatusKnown = true
        }
    }

    readonly property var spotifyItem: ({"provider": "spotify", "requires": "spotify"})
    readonly property var audibleItem: ({"provider": "audible", "requires": "audible"})
    readonly property var podcastItem: ({"provider": "podcast", "requires": "internet"})
    readonly property var downloadedPodcast: ({"provider": "podcast", "requires": "offline", "offline_available": true})
    readonly property var localItem: ({"provider": "local-library", "requires": "offline", "offline_available": true})
    readonly property var pianoItem: ({"provider": "piano", "requires": "offline"})
    readonly property var nasItem: ({"provider": "nas-library", "requires": "network"})
    readonly property var oldBackendItem: ({"provider": "spotify"})

    function init() {
        root.lockedTileIDs = []
        subject.networkOnline = true
        subject.networkOfflineSince = 0
        subject.internetOnline = false
        subject.spotifyReady = false
        subject.audibleReady = false
        subject.tidalReady = false
        subject.internetOfflineSince = 0
        subject.audibleUnreadySince = 0
        subject.spotifyUnreadySince = 0
        subject.systemStatusKnown = false
    }

    function test_tileQuotaOverridesOfflineAvailability() {
        var item = {"requires": "offline", "offline_available": true, "tile_quota_id": "book-1"}
        verify(subject.itemAvailable(item))
        root.lockedTileIDs = ["book-1"]
        verify(!subject.itemAvailable(item))
        root.lockedTileIDs = []
        verify(subject.itemAvailable(item))
    }

    function test_bootShowsOnlyOfflineContentUntilTheBackendConfirms() {
        verify(!subject.itemAvailable(spotifyItem))
        verify(!subject.itemAvailable(podcastItem))
        verify(subject.itemAvailable(localItem))
        verify(subject.itemAvailable(pianoItem))
        verify(subject.itemAvailable(downloadedPodcast))
        // The first answer applies at once, even a negative one.
        subject.applySystem({"online": true, "internet": false, "spotify_ready": false}, 1000)
        verify(!subject.itemAvailable(podcastItem))
        verify(subject.itemAvailable(nasItem), "home network content needs no internet")
    }

    function test_spotifyNeedsInternetAndALogin() {
        subject.applySystem({"online": true, "internet": true, "spotify_ready": false}, 1000)
        verify(subject.itemAvailable(podcastItem))
        verify(!subject.itemAvailable(spotifyItem), "Soloist has not logged in yet")
        subject.applySystem({"online": true, "internet": true, "spotify_ready": true}, 3000)
        verify(subject.itemAvailable(spotifyItem))
    }

    function test_lossesWaitForTheThresholdButRecoveryIsImmediate() {
        subject.applySystem({"online": true, "internet": true, "spotify_ready": true}, 1000)
        subject.applySystem({"online": true, "internet": false, "spotify_ready": false}, 2000)
        verify(subject.itemAvailable(podcastItem), "a short blip must not hide content")
        verify(subject.itemAvailable(spotifyItem))
        subject.applySystem({"online": true, "internet": false, "spotify_ready": false}, 2000 + subject.networkOfflineThresholdMs)
        verify(!subject.itemAvailable(podcastItem))
        verify(!subject.itemAvailable(spotifyItem))
        subject.applySystem({"online": true, "internet": true, "spotify_ready": true}, 30000)
        verify(subject.itemAvailable(podcastItem))
        verify(subject.itemAvailable(spotifyItem))
    }

    function test_providerCoversStayVisibleButLockedUntilReady() {
        verify(subject.itemVisible(spotifyItem))
        verify(subject.itemVisible(audibleItem))
        verify(subject.providerLocked(spotifyItem))
        verify(subject.providerLocked(audibleItem))
        subject.applySystem({"online":true, "internet":true, "spotify_ready":false, "audible_ready":false}, 1000)
        verify(subject.providerLocked(audibleItem), "Internet alone must not unlock Audible")
        subject.applySystem({"online":true, "internet":true, "spotify_ready":true, "audible_ready":true}, 2000)
        verify(subject.itemAvailable(audibleItem))
        verify(subject.itemAvailable(spotifyItem))
        verify(!subject.providerLocked(audibleItem))
        verify(!subject.providerLocked(spotifyItem))
        subject.applySystem({"online":true, "internet":true, "spotify_ready":true, "audible_ready":false}, 3000)
        verify(subject.itemAvailable(audibleItem), "brief outages retain readiness")
        subject.applySystem({"online":true, "internet":true, "spotify_ready":true, "audible_ready":false}, 16000)
        verify(subject.providerLocked(audibleItem))
        verify(subject.itemVisible(audibleItem))
    }

    function test_tidalVisibleButLockedUntilAuthenticated() {
        var item = {requires:"tidal", provider:"tidal"}
        verify(subject.itemVisible(item))
        verify(subject.providerLocked(item))
        subject.applySystem({online:true,internet:true,tidal_ready:false},1000)
        verify(subject.providerLocked(item))
        subject.applySystem({online:true,internet:true,tidal_ready:true},2000)
        verify(subject.itemAvailable(item))
        subject.applySystem({online:true,internet:true,tidal_ready:false},3000)
        verify(subject.providerLocked(item))
        verify(subject.providerLockedHint(item).indexOf("TIDAL")===0)
        subject.applySystem({online:true,internet:true},4000)
        verify(subject.providerLocked(item))
        subject.applySystem({online:true,internet:true,tidal_ready:true},5000)
        verify(subject.itemAvailable(item))
    }

    function test_noNetworkKeepsOfflineMediaAndApps() {
        subject.applySystem({"online": false, "internet": false, "spotify_ready": false}, 1000)
        subject.applySystem({"online": false, "internet": false, "spotify_ready": false}, 1000 + subject.networkOfflineThresholdMs)
        verify(!subject.itemAvailable(nasItem))
        verify(!subject.itemAvailable(podcastItem))
        verify(subject.itemAvailable(downloadedPodcast))
        verify(subject.itemAvailable(localItem))
        verify(subject.itemAvailable(pianoItem))
    }

    function test_olderBackendKeepsThePreviousNetworkRule() {
        subject.applySystem({"online": true}, 1000)
        verify(subject.itemAvailable(oldBackendItem))
        verify(subject.itemAvailable(podcastItem))
        verify(subject.itemAvailable(spotifyItem))
    }

    // A tap on a grey cover explains the lock: no internet first, then which
    // provider is not ready (a fresh install waits for the Spotify app).
    function test_providerLockedHintNamesTheReason() {
        subject.boxLanguage = "de"
        subject.internetOnline = false
        compare(subject.providerLockedHint({ requires: "spotify" }).indexOf("Kein Internet"), 0)
        subject.internetOnline = true
        subject.spotifyReady = false
        verify(subject.providerLocked({ requires: "spotify" }))
        verify(subject.providerLockedHint({ requires: "spotify" }).indexOf("Spotify-App") > 0)
        verify(subject.providerLockedHint({ requires: "audible" }).indexOf("Audible") === 0)
        subject.boxLanguage = "en"
        verify(subject.providerLockedHint({ requires: "spotify" }).indexOf("Spotify app") > 0)
        subject.boxLanguage = "de"
    }
}
