import QtQuick // unversioned: per-corner Rectangle radii need Qt >= 6.7
import QtQuick.Window 2.15
import QtQuick.Controls 2.15
import QtQuick.Shapes
import "UiStrings.js" as UiStrings
import "ThemeDefs.js" as ThemeDefs
import "ScreensaverWorm.js" as ScreensaverWorm
import "ProgressClock.js" as ProgressClock
import "ClockFormat.js" as ClockFormat
import "CoverflowMotion.js" as CoverflowMotion
import "CoverLaunch.js" as CoverLaunch
import "SourceProviders.js" as SourceProviders
import "CoverUrl.js" as CoverUrl
import "CommunityHome.js" as CommunityHome
// MupiKeyboard.qml (same directory) is auto-registered by QML's directory
// import -- no explicit import needed. Replaces the former Qt Quick
// Virtual Keyboard import, which is GPLv3-only in the open-source Qt edition.

Item {
    id: root
    anchors.fill: parent


    // Only the active theme's font is loaded (empty source = system font).
    Loader {
        id: themeFont
        active: root.themeDef.fontFile !== ""
        sourceComponent: FontLoader { source: root.themeDef.fontFile }
    }

    // Main.qml already transforms the scene and its input coordinates.
    // Select the explicit logical layout independently of physical panel rotation.
    property bool classicHome: false
    // USB media: the list this profile may open, and how Home shows it.
    property var usbItems: []
    property var usbSources: []
    property bool usbReading: false
    property string usbOnPlug: "row"
    property string classicSymbolRail: "left"
    property bool classicSymbolRailOnly: false
    property string classicLayout: "stage"
    // Home starts with one large picture per category, in both interfaces.
    property bool categoryCards: false
    property string categoryCardsLayout: "three"
    // Own pictures of the automatic app groups, see pluginHomeCategories().
    property var groupCovers: ({})
    property int parentHoldMs: 3000
    property var classicSymbols: ({})
    property var classicHiddenCategories: null
    property var communityCategoryTargets: ({})
    property var communityAppTargets: ({})
    property var homeCategoryOrder: []
    property string seasonalEffectMode: "off"
    property string seasonalEffectIntensity: "low"
    property var seasonalEffectSeasons: null
    property var seasonalEffectBirthdays: []
    property var seasonalEffectDate: new Date()
    property bool displayPowerMenuOpen: false
    property string layoutMode: "landscape"
    readonly property bool portraitDisplay: height > width
    // Legacy fixed-coordinate screens retain their original canvas and
    // touch geometry until individually adapted. Never crop their controls.
    readonly property bool portraitLayout: layoutMode === "portrait" &&
        (!gamesView || portraitWebPlugin) && !pianoView && !tonstudioView && !coloringBookView &&
        !galleryView && !outputPanelVisible && !bluetoothPanelVisible &&
        !wifiPanelVisible && !karaokeViewOpen && !mediaSearchOverlay.opened
    // Native data-only scenes still have a fixed design canvas.
    readonly property bool portraitWebPlugin: pluginActive() &&
        activeTouchPlugin.runtime === "web" && activeTouchPlugin.display &&
        (activeTouchPlugin.display.orientation === "portrait" || activeTouchPlugin.display.orientation === "any") &&
        Number(activeTouchPlugin.display.minWidth || 0) <= 600 &&
        Number(activeTouchPlugin.display.minHeight || 0) <= 1000
    readonly property int designWidth: portraitLayout ? 600 : 800
    readonly property int designHeight: portraitLayout ? 1000 : 480
    readonly property int backgroundDesignWidth: portraitDisplay ? 600 : 800
    readonly property int backgroundDesignHeight: portraitDisplay ? 1000 : 480
    readonly property real uiScale: Math.max(0.01, Math.min(width / designWidth, height / designHeight))
    property real backgroundScale: Math.max(width / backgroundDesignWidth, height / backgroundDesignHeight)
    readonly property real logicalViewportWidth: designWidth * uiScale
    readonly property real logicalViewportHeight: designHeight * uiScale
    readonly property real logicalViewportLeft: (width-logicalViewportWidth)/2
    readonly property real logicalViewportTop: (height-logicalViewportHeight)/2
    property var apiCandidates: ["http://127.0.0.1:8090", "http://127.0.0.1:8080"]
    property int apiIndex: 0
    property string apiBase: apiCandidates[apiIndex]
    property bool backendOnline: false
    property bool pending: false
    // A delayed Sendspin start must not steal focus after another action.
    property int maNavigationGeneration: 0
    property double maOpenPlayerDeadline: 0
    onPendingChanged: { if (pending) root.maOpenPlayerDeadline = 0 }
    property var touchProfiles: ({mode:"off",active:"",profiles:[]})
    readonly property bool profileSwitcherAvailable: (touchProfiles.mode==="tap"||touchProfiles.mode==="hold") && (touchProfiles.profiles||[]).length>0
    readonly property bool profileSwitcherVisible: profileSwitcherAvailable && !standbyBlack && !screensaverActive && !haPairingCode && !haPairingWaiting && !criticalBatteryScreenVisible && !displayPowerMenuOpen && !gamesView && !galleryView && !tonstudioView && !pianoView && !coloringBookView && !outputPanelVisible && !wifiPanelVisible && !bluetoothPanelVisible && !karaokeViewOpen && !mediaSearchOverlay.opened
    property string askedProfileID: ""
    property var phoneState: null
    function profileColor() {
        var colors=["#47a3dc","#f6ad55","#8dd37a","#d88ad7","#ef7373","#65c8bd","#b7a4ec","#c7bc6d"]
        var items=touchProfiles.profiles||[]
        for(var i=0;i<items.length;i++) if(items[i].id===touchProfiles.active) return items[i].color || colors[i%colors.length]
        return touchProfiles.color || "#9098a3"
    }
    function resetProfileNavigation() {
        root.activeCategoryId=""
        root.spotifyBrowseStack=[]
        root.navHistory=[]
        root.playerView=false
        root.playerQueueViewOpen=false
        root.listeningStatusRevision++
        root.listeningStatuses=({})
        root.favoriteKeys=({})
        root.favoriteScope=""
        root.favoriteExpectedScope=""
        root.homeETag=""
        root.refreshHome()
        root.refreshFavoriteKeys()
        root.refreshInfo()
    }
    function selectTouchProfile(id,pin) {
        root.requestJson("POST","/api/parental-control/touch-profile",{id:id,pin:pin},function(data){
            root.touchProfiles=data
            profileSwitcher.close()
            root.resetProfileNavigation()
        },function(status){
            profileSwitcher.fail(status===429 ? (root.trUi("profile.locked")) : status===403 ? (root.trUi("profile.incorrect_pin")) : (root.trUi("profile.switch_failed")))
        },12000)
    }
    property var lockedTileIDs: []
    property var tileRemainingSeconds: ({})
    property var favoriteKeys: ({})
    property string favoriteScope: ""
    property string favoriteExpectedScope: ""
    property var listeningStatuses: ({})
    property var spotifyBrowseVisibleItems: root.filteredListeningItems(root.spotifyBrowseItems)
    property bool listeningRequestRunning: false
    property bool listeningRefreshPending: false
    property int listeningStatusRevision: 0
    property int listeningStatusErrorCode: 0 // 0=OK, -1=network/invalid response, >0=HTTP status
    property double listeningLastRefreshMS: 0
    property string listeningFilter: "all" // all|unheard|started|completed; unknown stays internal
    property var listeningMenuItem: null
    function openListeningStatusMenu(item) {
        var snapshot=root.favoriteSnapshot(item)
        if (root.canTrackListening(item)) root.listeningMenuItem=item
    }
    function listeningState(item) {
        var key=root.favoriteKeyFor(item)
        var entry=key ? root.listeningStatuses[key] : null
        // A missing or failed status lookup is unknown, not "unheard".
        return entry && entry.state ? entry.state : "unknown"
    }
    function listeningMenuSelection(item) {
        var key=root.favoriteKeyFor(item)
        var entry=key ? root.listeningStatuses[key] : null
        return entry ? (entry.manual_status || "") : ""
    }
    function listeningPercent(item) {
        var key=root.favoriteKeyFor(item)
        var entry=key ? root.listeningStatuses[key] : null
        return entry ? Number(entry.percent || 0) : 0
    }
    function listeningLabel(state) {
        var labels={
            de:{all:"Alle",unheard:"Ungehört",started:"Angefangen",completed:"Gehört",unknown:"Nicht geladen"},
            en:{all:"All",unheard:"Unheard",started:"Started",completed:"Heard",unknown:"Not loaded"},
            es:{all:"Todos",unheard:"Sin escuchar",started:"Empezado",completed:"Escuchado",unknown:"Sin cargar"},
            fr:{all:"Tous",unheard:"Non écouté",started:"Commencé",completed:"Écouté",unknown:"Non chargé"},
            it:{all:"Tutti",unheard:"Non ascoltato",started:"Iniziato",completed:"Ascoltato",unknown:"Non caricato"},
            nl:{all:"Alle",unheard:"Niet beluisterd",started:"Begonnen",completed:"Beluisterd",unknown:"Niet geladen"},
            sv:{all:"Alla",unheard:"Olyssnat",started:"Påbörjat",completed:"Lyssnat",unknown:"Ej laddat"},
            cs:{all:"Vše",unheard:"Neposlechnuté",started:"Rozposlouchané",completed:"Poslechnuté",unknown:"Nenačteno"},
            da:{all:"Alle",unheard:"Ikke hørt",started:"Påbegyndt",completed:"Hørt",unknown:"Ikke indlæst"},
            el:{all:"Όλα",unheard:"Δεν ακούστηκαν",started:"Ξεκίνησαν",completed:"Ακούστηκαν",unknown:"Δεν φορτώθηκε"},
            fi:{all:"Kaikki",unheard:"Kuuntelemattomat",started:"Aloitetut",completed:"Kuunnellut",unknown:"Ei ladattu"},
            nb:{all:"Alle",unheard:"Ikke hørt",started:"Påbegynt",completed:"Hørt",unknown:"Ikke lastet"},
            pl:{all:"Wszystkie",unheard:"Nieodsłuchane",started:"Rozpoczęte",completed:"Odsłuchane",unknown:"Nie wczytano"},
            pt:{all:"Tudo",unheard:"Por ouvir",started:"Começado",completed:"Ouvido",unknown:"Não carregado"},
            ru:{all:"Все",unheard:"Не слушали",started:"Начато",completed:"Прослушано",unknown:"Не загружено"},
            tr:{all:"Tümü",unheard:"Dinlenmedi",started:"Başlandı",completed:"Dinlendi",unknown:"Yüklenmedi"},
            uk:{all:"Усі",unheard:"Не слухали",started:"Розпочато",completed:"Прослухано",unknown:"Не завантажено"}
        }
        var selected=labels[root.boxLanguage] || labels.en
        return selected[state] || state
    }
    function canTrackListening(item) {
        var snapshot=root.favoriteSnapshot(item)
        if (!snapshot || !snapshot.playback_target) return false
        var target=snapshot.playback_target
        return target.provider !== "radio" && String(target.type || "").indexOf("radio") < 0
    }
    function listeningCount(items, state) {
        var count=0
        for (var i=0;i<(items || []).length;i++) {
            if (root.canTrackListening(items[i]) && root.listeningState(items[i])===state) count++
        }
        return count
    }
    function listeningPlays(item) {
        var key=root.favoriteKeyFor(item)
        var entry=key ? root.listeningStatuses[key] : null
        return entry ? Number(entry.plays || 0) : 0
    }
    function filteredListeningItems(items) {
        if (!items || root.listeningFilter==="all") return items || []
        return items.filter(function(item) {
            return root.canTrackListening(item) && root.listeningState(item) === root.listeningFilter
        })
    }
    function listeningStatusItems() {
        var seen={}, items=[]
        function include(item) {
            // Browse responses contain ProviderContentItem-specific fields
            // (e.g. display_name/provider_type) that HomeItem's strict JSON
            // decoder rejects with HTTP 400. Send the normalized HomeItem
            // payload, not the original navigation object.
            var snapshot=root.favoriteSnapshot(item)
            if (!snapshot || !snapshot.playback_target) return
            var key=root.favoriteKeyFor(snapshot)
            if (!key || seen[key]) return
            seen[key]=true
            items.push(snapshot)
        }
        // Prioritize the current Spotify page over the background catalogue.
        for (var n=0;n<root.spotifyBrowseItems.length;n++) include(root.spotifyBrowseItems[n])
        for (var i=0;i<root.categories.length;i++) {
            var rows=root.categories[i].rows || []
            for (var j=0;j<rows.length;j++) {
                var entries=rows[j].items || []
                for (var k=0;k<entries.length;k++) include(entries[k])
            }
        }
        return items
    }
    function refreshListeningStatuses(force) {
        if (!root.backendOnline) return
        if (root.listeningRequestRunning) {
            // An incoming page or manual change must be resolved after the
            // already-running lookup, not silently dropped.
            if (force) root.listeningRefreshPending=true
            return
        }
        var now = Date.now()
        if (!force && now - root.listeningLastRefreshMS < 9000) return
        var items=root.listeningStatusItems()
        if (!items.length) { root.listeningStatuses = ({}); return }
        root.listeningLastRefreshMS=now
        root.listeningRequestRunning=true
        var revision=root.listeningStatusRevision, offset=0
        function finish(failed) {
            root.listeningRequestRunning=false
            if (failed) root.listeningLastRefreshMS=0 // retry on next poll
            if (root.listeningRefreshPending || revision!==root.listeningStatusRevision) {
                root.listeningRefreshPending=false
                Qt.callLater(function() { root.refreshListeningStatuses(true) })
            }
        }
        function reportListeningStatusFailure(code) {
            var status=Number(code || -1)
            if (root.listeningStatusErrorCode!==status) {
                root.showMessage((root.trUi("listening.status_unavailable")) +
                                 (status>0 ? " (HTTP "+status+")" : ""))
            }
            root.listeningStatusErrorCode=status
            finish(true)
        }
        function next() {
            if (revision!==root.listeningStatusRevision) { finish(false); return }
            if (offset>=items.length) { finish(false); return }
            var batch=items.slice(offset,offset+40)
            offset+=batch.length
            root.requestJson("POST","/api/listening-status/resolve",{items:batch},function(data) {
                // Ignore a response started before an acknowledged manual edit.
                if (revision!==root.listeningStatusRevision) { finish(false); return }
                if (!data || !data.statuses || typeof data.statuses !== "object") {
                    reportListeningStatusFailure(-1)
                    return
                }
                root.listeningStatusErrorCode=0
                var found=data.statuses
                var updated=Object.assign({},root.listeningStatuses)
                for (var key in found) updated[key]=found[key]
                root.listeningStatuses=updated // update filters after each batch
                next()
            },function(code) { reportListeningStatusFailure(code) })
        }
        next()
    }
    function markListening(item, status) {
        var snapshot=root.favoriteSnapshot(item)
        if (!snapshot || !snapshot.playback_target) return
        var itemKey=root.favoriteKeyFor(item)
        var scope=root.favoriteExpectedScope
        root.requestJson("POST","/api/listening-status/mark",{item:snapshot,status:status,scope:scope},function(data) {
            if (scope!==root.favoriteExpectedScope) return
            // Update only after the API acknowledges the write. A running
            // lookup must not overwrite it with a pre-change response.
            root.listeningStatusRevision++
            var key=data && data.key ? data.key : itemKey
            var updated=Object.assign({},root.listeningStatuses)
            var previous=updated[key] || updated[itemKey] || {}
            var entry={state:status==="" ? "unknown" : status,
                       percent:status==="completed" ? 100 : 0,
                       plays:Number(previous.plays || 0),manual_status:status}
            if (key) updated[key]=entry
            if (itemKey && itemKey!==key) updated[itemKey]=entry
            root.listeningStatuses=updated
            root.refreshListeningStatuses(true)
        },function() {root.showMessage(root.trUi("listening.save_failed"))})
    }
    Timer {
        interval: 10000; repeat: true; running: true; triggeredOnStart: true
        onTriggered: root.refreshListeningStatuses()
    }
    onSpotifyBrowseItemsChanged: Qt.callLater(function() { root.refreshListeningStatuses(true) })
    function favoriteSnapshot(media) {
        if (!media || media.resume_target) return null
        var play=media.playback_target || null
        var browse=media.browse_target || null
        var provider=media.provider || (play ? play.provider : (browse ? browse.provider : ""))
        var title=media.title || media.display_name || media.name || ""
        var kind=media.kind || media.provider_type || ""
        // Older Spotify browse responses can lack the shared target envelope.
        if (!play && !browse && media.provider_type && media.provider_id) {
            var kindName=String(media.provider_type).replace(/^spotify-/, "")
            var frame=root.spotifyBrowseStack.length ? root.spotifyBrowseStack[root.spotifyBrowseStack.length-1] : null
            var source=provider || (frame ? frame.provider : "")
            if (source === "spotify" && ["artist","show","album","playlist","track","episode"].indexOf(kindName)>=0) {
                var uri=media.provider_uri || "spotify:"+kindName+":"+media.provider_id
                provider="spotify"
                if (kindName==="artist" || kindName==="show")
                    browse={provider:"spotify",type:kindName,id:media.provider_id,uri:uri}
                else play={provider:"spotify",type:"spotify-"+kindName,id:media.provider_id,uri:uri}
            }
        }
        if (!play && !browse && !(media.command && media.command.folder_id)) return null
        if (!provider) provider=play ? play.provider : (browse ? browse.provider : "local-library")
        if (!title) return null
        return {id: media.id || media.provider_id || "",kind:kind,title:title,
                subtitle:media.subtitle||"",cover:media.cover||media.artwork||"",
                provider:provider,playback_target:play,browse_target:browse,
                command:media.command||{}}
    }
    function favoriteKeyFor(media) {
        var snap=root.favoriteSnapshot(media)
        if (!snap) return ""
        var t=snap.playback_target || snap.browse_target
        if (t && t.provider && t.type) {
            var id=String(t.uri || t.id || t.path || "").trim()
            if (id) return t.provider+"|"+t.type+"|"+id+
                             (t.type==="local-track"?"#"+(t.track_id||String(Number(t.item_index||0))):"")
        }
        if (snap.command && snap.command.folder_id)
            return "local-library|local-folder|"+snap.command.folder_id
        return ""
    }
    function canFavorite(media) { return root.favoriteKeyFor(media)!=="" }
    function isFavorite(media) { var key=root.favoriteKeyFor(media); return key!=="" && !!root.favoriteKeys[key] }
    function refreshFavoriteKeys() {
        requestJson("GET", "/api/favorites", null, function(data) {
            if (root.favoriteExpectedScope && data.scope !== root.favoriteExpectedScope) return
            root.favoriteScope=data.scope || ""
            var keys={}
            var list=data && data.keys ? data.keys : []
            for (var i=0;i<list.length;i++) keys[list[i]]=true
            root.favoriteKeys=keys
        }, function(){})
    }
    function toggleFavorite(media) {
        var snapshot=root.favoriteSnapshot(media)
        if (!snapshot) return
        if (root.favoriteExpectedScope && root.favoriteScope !== root.favoriteExpectedScope) {root.refreshFavoriteKeys();return}
        requestJson("POST", "/api/favorites/toggle", {item:snapshot,scope:root.favoriteScope}, function(data) {
            if (root.favoriteExpectedScope && data.scope !== root.favoriteExpectedScope) {root.refreshFavoriteKeys();return}
            var keys=Object.assign({},root.favoriteKeys)
            if (data.saved) keys[data.key]=true
            else delete keys[data.key]
            root.favoriteKeys=keys
            root.refreshHome()
        }, function() { root.showMessage(root.trUi("favorite.save_failed")) })
    }
    Timer {
        interval: 30000; repeat: true; running: true; triggeredOnStart: true
        onTriggered: root.refreshFavoriteKeys()
    }
    // Prevent periodic GETs from piling up if the backend or UI is busy.
    // Keep the normal polling cadence; each endpoint can have one request in flight.
    property var periodicPollsInFlight: ({})
    property bool statusRequestRunning: false
    property bool audioAnalysisRequestRunning: false
    property int localMinute: 0
    property string clockText: "--:--"
    // Small display options of the box (/api/info "extras"); empty = as before.
    property var extras: ({})
    property bool powerWarning: false
    property bool poweringOff: false
    // Own pictures for some screens: slot -> revision (/api/info "own_screens").
    property var ownScreens: ({})
    function ownScreenSource(slot) {
        return ownScreens[slot] ? apiBase + "/api/own-screens/" + slot + "?v=" + ownScreens[slot] : ""
    }
    property bool extrasLoaded: false
    property bool startCategoryDone: false
    // Once after the start: open the chosen category, if this child sees it.
    function applyStartCategory() {
        // Not before there is something to open: an empty first answer must
        // not use up the one chance.
        if (startCategoryDone || !homeReady || !extrasLoaded || homeVisibleCategories.length === 0) return
        startCategoryDone = true
        var id = extras.start_category || ""
        // The classic home has its own tabs and picks the right one itself.
        if (id === "" || (classicHome && !categoryCards) || activeCategoryId !== "" || spotifyBrowseStack.length > 0) return
        for (var i = 0; i < homeVisibleCategories.length; ++i)
            if (homeVisibleCategories[i].id === id) { openCategory(id); return }
    }
    property string clockFormat: "24h"
    property var categories: []
    // Keep the Home ListView's *model identity* stable across status polls.
    // Binding the model directly to categories.filter(categoryItems) creates
    // a fresh JS array whenever the network/Spotify readiness flips; Qt Quick
    // can reset a scrolled ListView to its first row on that reassignment.
    property var homeVisibleCategories: []
    property string homeVisibleCategoryIDs: ""
    onCategoriesChanged: {
        root.refreshHomeVisibleCategories(true)
        Qt.callLater(root.refreshListeningStatuses)
    }
    onNetworkOnlineChanged: root.refreshHomeVisibleCategories(false)
    onInternetOnlineChanged: root.refreshHomeVisibleCategories(false)
    onSpotifyReadyChanged: root.refreshHomeVisibleCategories(false)
    onAudibleReadyChanged: root.refreshHomeVisibleCategories(false)
    onTidalReadyChanged: root.refreshHomeVisibleCategories(false)
    property string homeSignature: ""
    property string homeETag: ""
    property string uiSize: "large"
    property string themeName: "modern-dark"
    property string configuredThemeName: ""
    readonly property var scheduledThemeRule: themeNightOverrides[ThemeDefs.nightRuleKey(configuredThemeName)] || null
    readonly property bool scheduledThemeNight: scheduledThemeRule !== null && ThemeDefs.isNight(scheduledThemeRule, localMinute, parentalControlEnabled && parentalQuietTime)
    readonly property string scheduledThemeName: !configuredThemeName ? "" : (scheduledThemeRule ? ((scheduledThemeNight ? scheduledThemeRule.night_theme : scheduledThemeRule.day_theme) || configuredThemeName) : configuredThemeName)
    onScheduledThemeNameChanged: { if (scheduledThemeName) { themeName=scheduledThemeName; loadCommunityTheme(themeName) } }
    property var customThemeSettings: ({})
    property string customThemeSignature: ""
    // Optional box-wide background image. "theme" keeps the existing
    // ThemeBackdrop; "library" selects a bundled child-friendly image;
    // "custom" loads the image uploaded from Admin. A symmetric adjustment
    // lets users darken or brighten only that image without altering content.
    property string appBackgroundSource: "theme"
    property string appBackgroundID: ""
    property int appBackgroundAdjustment: 0
    property string appBackgroundRevision: ""
    // Display power policy. The admin settings already persisted these values;
    // the native UI now owns inactivity/fade timing while the privileged system
    // agent handles the physical Linux backlight when one is available.
    property int displayBrightness: 80
    property int displayEffectiveBrightness: 80
    property bool displayNightActive: false
    // Idle sequences (display.idle_playing / idle_stopped): stages of
    // {after_seconds, action}, each counted from the previous one. The
    // "stopped" sequence counts from the later of the last touch and the end
    // of playback; stages advance in sequence order until a wake or playback change.
    property var idlePlayingSteps: []
    property var idleStoppedSteps: []
    property string idleStepsSignature: ""
    property bool backendPlaying: false
    property bool sendspinActive: false
    property bool sendspinVolumeKnown: false
    property int sendspinVolume: 0
    property string sendspinTitle: ""
    property string sendspinArtist: ""
    property string sendspinArtwork: ""
    property string sendspinState: ""
    property real sendspinPosition: 0
    property real sendspinDuration: 0
    property var sendspinProgressClock: null
    property string sendspinSampleKey: ""
    property double sendspinPollIssued: 0
    property double sendspinPollApplied: 0
    property double sendspinControlGeneration: 0
    property bool sendspinControlPending: false
    readonly property bool sendspinDisplayed: sendspinActive
        && root.playerState.state !== "playing" && !spotifyState.playing
    property real playbackStoppedMs: 0
    property int idleDepth: 0 // number of applied stages, not action severity
    property string displayIdleStageAction: "" // dim|screensaver|off while idle
    property bool idlePowerPending: false
    // display.status_hidden: status icons the owner switched off (volume,
    // wifi, bluetooth, battery, clock); empty shows all of them.
    property var statusHiddenIcons: []
    property bool statusPowerShown: false
    // The switch-off symbol always asks for the sleep timer PIN and is hidden
    // without one. touchSleepPINRequired says something else: it is only set
    // while a timer runs.
    function openStatusPower() {
        if (!root.touchPINSet) return
        statusPowerPin.open()
        statusPowerPin.selectedId = "power"
    }
    function checkStatusPowerPin(code) {
        root.requestJson("POST", "/api/parental-control/touch-pin", {pin: code}, function() {
            statusPowerPin.close()
            root.displayPowerMenuOpen = true
        }, function(status) {
            statusPowerPin.fail(root.trUi(status === 429 ? "profile.locked" : status === 403 ? "profile.incorrect_pin" : "power.failed"))
        })
    }
    // Key lock (extras.key_lock): "" off, "hold" or "pin". Only until the next
    // start, and gone as soon as parents switch the option off.
    readonly property bool keyLockShown: extras.key_lock === "hold" || extras.key_lock === "pin"
    property bool keyLocked: false
    onKeyLockShownChanged: if (!keyLockShown) unlockKeys()
    onParentalLockedChanged: if (parentalLocked) unlockKeys()
    function lockKeys() {
        if (!keyLockShown || parentalLocked) return
        root.statusVolumePanelVisible = false
        keyLocked = true
    }
    function unlockKeys() { keyLocked = false; keyLockPin.close() }
    // Without a PIN on the box, holding is enough: nobody gets locked out.
    function releaseKeys() {
        if (!keyLocked) return
        if (extras.key_lock !== "pin" || !touchPINSet) { unlockKeys(); return }
        keyLockPin.open()
        keyLockPin.selectedId = "keys"
    }
    function checkKeyLockPin(code) {
        root.requestJson("POST", "/api/parental-control/touch-pin", {pin: code}, function() {
            root.unlockKeys()
        }, function(status) {
            keyLockPin.fail(root.trUi(status === 429 ? "profile.locked" : status === 403 ? "profile.incorrect_pin" : "power.failed"))
        })
    }
    function statusIconShown(name) { return root.statusHiddenIcons.indexOf(name) < 0 }
    property int displayIdleBrightness: 20
    property bool displayIdleActive: false
    property string screensaverStyle: "pixel-worm"
    // Display settings can be changed while idle: tear down the previous
    // provider immediately instead of keeping stale photos or worm state.
    onScreensaverStyleChanged: {
        if (!root.screensaverActive) return
        root.releaseGalleryScreensaver()
        if (root.screensaverStyle === "photo-gallery") root.galleryScreensaverStart()
        else root.resetScreensaverWorm()
    }
    property string screensaverGalleryAlbum: ""
    onScreensaverGalleryAlbumChanged: {
        if (!root.screensaverActive || root.screensaverStyle !== "photo-gallery") return
        root.galleryScreensaverStart()
    }
    property var galleryScreensaverPhotos: []
    property int galleryScreensaverIndex: 0
    property var galleryScreensaverPlayOrder: []
    property int galleryScreensaverPlayStep: 0
    property bool galleryScreensaverReady: false
    property bool galleryScreensaverLoading: false
    property bool galleryScreensaverFallback: false
    property bool galleryScreensaverHasMore: false
    property int galleryScreensaverPage: 0
    property string galleryScreensaverPhotosURL: ""
    // The box's own photos stand in when the chosen album's NAS or Immich
    // is unavailable or stops answering mid-show.
    property var galleryScreensaverBackup: null
    property bool galleryScreensaverOnBackup: false
    property int galleryScreensaverGeneration: 0
    property color screensaverBackground: "#020305"
    property string screensaverColorMode: "rainbow"
    property color screensaverColor: "#55FFAA"
    property int screensaverPixelSize: 14
    property int screensaverLength: 26
    property int screensaverSpeedMs: 125
    property bool screensaverTurboEnabled: true
    property int screensaverTurboChance: 4
    // Game state lives in ScreensaverWorm.js (typed arrays, no QML bindings);
    // QML only holds the object and the display-facing values.
    property var screensaverWorm: null
    property int screensaverTurboSteps: 0
    // Bumped after every step so the rectangle layer re-reads the worm.
    property int screensaverTick: 0
    property int screensaverBodyLength: 0
    readonly property int screensaverCellSize: Math.max(6, Math.min(32, root.screensaverPixelSize))
    property real screensaverHue: 0
    property int screensaverScore: 0
    // True while the opaque screensaver hides the whole UI; the layers below
    // are then not rendered at all (opacity 0 keeps focus and state intact).
    // Animation and rendering share this gate. Changing to a deeper idle
    // stage (or entering backend standby) stops all game computations.
    readonly property bool screensaverActive: displayIdleActive
                                            && displayIdleStageAction === "screensaver"
                                            && displaySleepState === "screensaver"
                                            && !idlePowerPending && !standbyBlack
    readonly property bool screensaverCovering: screensaverOverlay.visible
    property bool screensaverGameOver: false
    property double screensaverGameOverUntil: 0
    property bool displayPowerSettingsLoaded: false
    property string displaySleepState: "awake" // awake|dimmed|screensaver|fading-out|sleeping|waking
    property string reportedUIIdleStage: ""
    property double lastDisplayActivityMs: Date.now()
    // Wall clock seen by the previous idle tick (0: no tick yet), see
    // compensateIdleClockJump().
    property double idleClockLastMs: 0
    property int displayFadeOutMs: 1800
    property int displayFadeInMs: 260
    property bool displayBacklightHardwareAvailable: false
    // No panel answers and no other output is connected. Only decorations
    // depend on this, so a wrong guess never leaves the screen black, and the
    // first touch proves that somebody is looking at it.
    property bool displayPanelSilent: false
    property bool displayTouched: false
    readonly property bool displayPanelMissing: displayPanelSilent && !displayTouched
    // Standby: the backend asks for a black screen before it freezes the UI
    // (displays without a backlight device would keep the last frame lit).
    property bool standbyBlack: false
    property bool illuminationFollowDisplayIdle: false
    property bool illuminationFollowNight: false
    property int illuminationActiveBrightness: 100
    property int illuminationIdleBrightness: 20
    property int illuminationAppliedBrightness: -1
    property int uiActivityGeneration: -1
    // MuPiHAT battery icon style, configured in Admin > Hardware > MuPiHAT.
    // modern is the backward-compatible default until /api/info arrives.
    property string batteryIconStyle: "modern"
    // ROADMAP.md §15.1/§15.2 (Phase 11): box-level global intermediate-view
    // display mode ("vertical"|"horizontal"|"coverflow") plus optional
    // per-media-type overrides, mirroring store.ContentDisplaySettings.
    // Populated from GET /api/info (see refreshInfo below); "vertical"
    // until the first response arrives, matching the backend's own default.
    property string contentDisplayMode: "vertical"
    property bool mediaSearchEnabled: false
    onMediaSearchEnabledChanged: if (!mediaSearchEnabled) mediaSearchOverlay.closeSearch()
    // The box's configured content/TTS language (store.BoxSettings.Language,
    // GET /api/info's "language" field), used by root.localized() below --
    // never hardcoded to German. Defaults to "de" only until the first
    // refreshInfo() response arrives, matching the backend's own default.
    property string boxLanguage: "de"
    function trUi(key) { return UiStrings.text(boxLanguage, key) }
    // Player seek step (Phase 11 round 3, §3: "configurable at box level,
    // default 10s, future-selectable 5/10/15/30s"). From GET /api/info's
    // "player.seek_step_seconds" (store.PlayerSettings); 10 until the
    // first refreshInfo() response, matching the backend's own default.
    property int seekStepSeconds: 10
    // Percentage of allowed volume per press; defaults to 5%.
    property int volumeStepPercent: 5
    // Optional visual controls only: "off" hides the relative ±N-second
    // buttons in both full Player views while keeping progress-bar seeking
    // and the underlying seek action fully available.
    property bool seekStepButtonsVisible: true
    // Phase 14 / ROADMAP §23-§24. Dedicated is deliberately the safe
    // children's-box default; Persistent keeps playback alive while browsing.
    property string playerMode: "dedicated"
    // The display-signal power saving path stops and restarts the entire Qt
    // process. Audio is still running in the backend, but QML navigation is
    // fresh on the new process. Restore the dedicated Player once initial
    // local/Spotify statuses AND the configured player mode have arrived.
    // Persistent mode intentionally stays on Home with its mini-player.
    property bool playerBootRestorePending: true
    property bool playerBootLocalReady: false
    property bool playerBootSpotifyReady: false
    property bool playerBootInfoReady: false
    function restorePlayerAfterUIRestart() {
        if (!root.startupAutostartChecked || !root.playerBootRestorePending || !root.playerBootLocalReady
                || !root.playerBootSpotifyReady || !root.playerBootInfoReady) return
        root.playerBootRestorePending = false
        if (!root.playbackSessionActive || (root.playerMode !== "dedicated" && !(root.showSpotifyBar && root.spotifyState.externally_originated && root.spotifyState.playing))) return
        root.playerView = true
        root.playerQueueViewOpen = false
    }
    // Persistent mini-player layout. Existing installations remain standard.
    property string miniPlayerSize: "standard"
    property bool showSourceBadges: false
    property bool showListeningBadges: false
    function mediaSourceBadge(item) { return SourceProviders.badgeForItem(item) }
    function currentSourceBadge() { if (root.sendspinDisplayed) return "music-assistant"; return SourceProviders.badgeForPlayback(root.showSpotifyBar, root.currentTrack(), root.isRadioActive()) }
    // Phase 14 §23.0a: optional lightweight visualization below the main
    // cover. Off is deliberately the backward-compatible default.
    property string playerVisualizerStyle: "off"
    property string playerVisualizerIntensity: "normal"
    property string playerVisualizerPlacement: "cover"
    // KARAOKE-001: provider-neutral synchronized lyrics. The backend resolves
    // local LRC/Enhanced-LRC first and can fall back to LRCLIB; the QML layer
    // only consumes the normalized timed-line model.
    property bool karaokeEnabled: false
    property string karaokeDisplay: "ball"
    property bool karaokeShowPrevious: true
    property bool karaokeShowNext: true
    property bool karaokeViewOpen: false
    property bool karaokeRequestRunning: false
    property string karaokeTrackKey: ""
    property var karaokeLyrics: ({"available": false, "sync_type": "none", "lines": []})
    property bool karaokeControlsVisible: false
    function effectivePlayerVisualizerStyle() {
        if (playerVisualizerStyle !== "auto") return playerVisualizerStyle
        if (retroTheme || themeName === "classic" || themeName === "block-world") return "retro-peak"
        if (themeName === "pulse") return "mirror-spectrum"
        if (themeName === "space" || themeName === "neon-arcade" || themeName === "neon-grid" || themeName === "neon-grid-red" || themeName === "moonwalk") return "particle-orb"
        if (themeName === "magic" || themeName === "dreamy-pastel" || themeName === "fairy-garden") return "aurora"
        if (themeName === "mupi-kids" || themeName === "ark-storybook" || themeName === "kawaii-pop" || themeName === "dino") return "fireflies"
        if (themeName === "web-hero" || themeName === "night-guardian") return "fog"
        if (themeName === "football" || themeName === "lcars") return "bars"
        if (themeName === "ocean") return "aurora"
        if (themeName === "vinyl") return "retro-peak"
        if (themeName === "rainbow") return "fireflies"
        return "pulse"
    }
    // FINAL PLAYER UX POLISH round §3/§4: shared Player layout constants
    // -- kept as named properties (not scattered literals) so the cover
    // sizing formula and the right column agree on the same margins.
    // playerRightColumnMinWidth matches the transport row's real worst-case
    // total width (5 buttons at 68/68/84/68/68 + 4*14 spacing = 412, plus
    // a little breathing room) -- if that row's button sizes ever change,
    // update this too.
    // Phase 18: the full-screen Player and theme-independent system panels
    // participate in the same Small/Normal/Big setting as Home/navigation.
    // Small deliberately compresses dense controls, Normal preserves the
    // established 5-inch geometry, and Big grows touch/text affordances while
    // reserving enough width for the 800x480 Player control column.
    // Big: the 800 px canvas caps the Player at 1.24 -- the transport row
    // (tighter spacing, fixed side margins) plus the minimum cover just fit.
    property real uiTierFactor: uiSize === "normal" ? 0.88 : (uiSize === "xlarge" ? 1.24 : 1.0)
    property real systemPanelFactor: uiSize === "normal" ? 0.90 : (uiSize === "xlarge" ? 1.18 : 1.0)
    function playerSize(value) { return Math.round(value * uiTierFactor) }
    function systemSize(value) { return Math.round(value * systemPanelFactor) }
    property real playerSideMargin: xlargeUI ? 24 : playerSize(24)
    property real playerTransportSpacing: xlargeUI ? playerSize(10) : playerSize(14)
    // Owner rule: at every UI size the cover takes the full height of the
    // player (down to the bottom margin); with a visualizer a strip below it
    // stays free for the animation. The control column gets the rest of the
    // width and its transport row scales to it (not below 60 %).
    readonly property bool playerCoverFillsHeight: effectivePlayerVisualizerStyle() === "off"
    readonly property real playerVisualizerReserve: playerSize(56) + 8
    readonly property real playerTransportMinScale: 0.6
    readonly property real playerTransportNaturalWidth: 4 * playerSize(68) + playerSize(84) + 4 * playerTransportSpacing
    property real playerTransportScale: Math.max(playerTransportMinScale, Math.min(1, (playerHeaderColumn.width - 8) / playerTransportNaturalWidth))
    function transportSize(value) { return Math.round(playerSize(value) * playerTransportScale) }
    property real playerRightColumnMinWidth: uiSize === "normal" ? 390 : (uiSize === "xlarge" ? 496 : 430)
    // Optional Player artwork backdrop. The canonical setting is
    // off|auto|dark|light; the bool remains derived for the rendering code.
    // "auto" follows the current theme background luminance, so future light
    // themes do not need a separate player-specific setting.
    property string playerArtworkBackgroundStyle: "off"
    property bool playerArtworkBackground: playerArtworkBackgroundStyle !== "off"
    property bool playerThemeLight: (0.299 * backgroundColor.r + 0.587 * backgroundColor.g + 0.114 * backgroundColor.b) > 0.55
    property bool playerArtworkBackdropLight: playerArtworkBackgroundStyle === "light"
                                             || (playerArtworkBackgroundStyle === "auto" && playerThemeLight)
    property bool ttsEnabled: false
    property bool speaking: false
    // Box-wide parental control is enforced by the backend as well as
    // represented here. The overlay is only presentation; RFID/API/GPIO
    // cannot bypass the backend policy.
    property bool parentalControlEnabled: false
    property bool parentalQuietTime: false
    property bool parentalLocked: false
    // "track" or "queue" while the running title or album may still end.
    property string parentalFinishing: ""
    property bool parentalGameLimitsEnabled: false
    property bool parentalBlockOutputSelection: false
    property bool parentalBlockOfflineChanges: false
    property string parentalAllowedStart: "06:00"
    property string parentalAllowedEnd: "21:00"
    property string parentalReason: ""
    property string parentalActiveQuietWindow: ""
    property string parentalNextChange: ""
    property string parentalSleepReleaseAt: ""
    property var ringingAlarm: null
    property bool alarmDue: false
    function alarmEnded() { ringingAlarm = null }
    property bool touchSleepEnabled: false
    property bool touchSleepPINRequired: false
    property bool touchAlarmSetup: false
    property bool touchPINSet: false
    property bool alarmSetupOpen: false
    property int touchSleepRemaining: 0
    function applyTouchSleepStatus(data) {
        touchSleepEnabled = !!data.touch_sleep_enabled
        touchSleepPINRequired = !!data.touch_sleep_pin_required
        touchAlarmSetup = !!data.touch_alarm_setup
        touchPINSet = !!data.touch_pin_set
        touchSleepRemaining = Math.max(0, Number(data.sleep_timer_remaining_seconds || 0))
        touchSleepAction = String(data.sleep_timer_action || "stop")
        timedPoweroffRemaining = Math.max(0, Number(data.poweroff_timer_remaining_seconds || 0))
    }
    property string touchSleepAction: "stop"
    // The next power-off by any timer, also one started in Home Assistant.
    property int timedPoweroffRemaining: 0
    // Running timers for the status bar and the dialog, the earliest first.
    readonly property var runningTimers: {
        var timers = []
        if (touchSleepRemaining > 0) timers.push({action: touchSleepAction, seconds: touchSleepRemaining})
        if (timedPoweroffRemaining > 0 && !(touchSleepRemaining > 0 && touchSleepAction === "poweroff" && Math.abs(timedPoweroffRemaining - touchSleepRemaining) <= 2))
            timers.push({action: "poweroff", seconds: timedPoweroffRemaining})
        return timers.sort(function(a, b) { return a.seconds - b.seconds })
    }
    property int parentalListeningSecondsToday: 0
    property int parentalRemainingSecondsToday: 0
    property int parentalDailyLimitMinutes: 0
    property int parentalDailyExtensionMinutes: 0
    property bool bluetoothEnabled: false
    property bool bluetoothStatusRequestRunning: false
    property var bluetoothConnectedNames: []
    // Null means BlueZ has no usable percentage for the connected headset.
    property var bluetoothHeadphoneBattery: null
    // Child-facing, theme-independent quick settings opened from long-press
    // gestures in the shared status bar. Both panels intentionally use their
    // own high-contrast palette, just like the Wi-Fi setup panel, so even a
    // custom/light/photo theme can never make pairing/output selection hard
    // to read.
    // The speaker in the status bar opens a quick volume control on tap.
    // Long press remains reserved for choosing the audio output.
    property bool statusVolumePanelVisible: false
    property bool outputPanelVisible: false
    property bool outputTargetsBusy: false
    property var outputTargets: []
    property bool bluetoothPanelVisible: false
    property bool bluetoothPanelBusy: false
    property var bluetoothDevices: []
    // Internal values keep legacy installations visually stable:
    // normal = user-visible Klein, large = user-visible Normal, xlarge = Groß.
    property bool largeUI: uiSize !== "normal"
    property bool xlargeUI: uiSize === "xlarge"
    function uiLarge(value) { return xlargeUI ? Math.round(value * 1.28) : value }
    // The mini player keeps its earlier Big size: at 1.28 it would take
    // more than a quarter of the 480 px screen.
    function uiMini(value) { return xlargeUI ? Math.round(value * 1.12) : value }
    // Left inset for the title/metadata lines under a cover. A strongly
    // rounded bottom corner plus its outline reaches further into the card
    // than the plain 9-10 px margin and cut into the last line. baselineGap
    // is the distance from the card's bottom edge to that line's baseline.
    function cardTextInset(radius, baselineGap, minimum) {
        var r = Math.max(0, radius)
        var d = Math.max(0, Math.min(r, baselineGap))
        var curve = r - Math.sqrt(r * r - (r - d) * (r - d))
        var outline = Math.max(1, themeDef.cardBorder + 1)
        return Math.max(minimum, Math.ceil(curve + outline + 2))
    }
    // Strongly rounded cards also lift the text block a little, so the last
    // line does not sit on the bottom outline (0 px up to radius 16).
    function cardTextLift(radius) {
        return Math.max(0, Math.min(4, Math.round((radius - 16) / 3)))
    }
    // Physical 5-inch enclosures can hide a few pixels at the display edge.
    // Keep the status/header bar comfortably below the bezel and make its
    // controls easier to hit with a finger. The bar keeps one size for every
    // UI size (owner decision): only the content below it scales.
    property real statusBarTopInset: 9
    property real statusBarHeight: 58
    // Theme tokens come from ThemeDefs.js (unknown ids fall back to
    // modern-dark). retroTheme stays the "square pixel look" switch used by
    // the existing radius/glow code; radiusFactor scales every other corner.
    // Community packages are loaded by the trusted local API, never
    // imported as QML code. Pending or missing packages render modern-dark.
    property string communityThemeID: ""
    property string communityThemeRequested: ""
    property var communityThemeTokens: ({})
    property var communityThemeAssets: ({})
    property var communityThemeDecorations: []
    property var communityThemeIcons: ({})
    property var communityThemeVisuals: ({})
    property var communityThemeColorAlphas: ({})
    property string communityThemeBase: "modern-dark"
    property var communityNight: null
    property var themeNightOverrides: ({})
    readonly property var effectiveNightRule: communityNight === null ? null : Object.assign({}, communityNight, themeNightOverrides[themeName] || {})
    // A theme chosen as the night theme of another one shows its own night
    // variant; as the day theme of another one it always shows the day variant.
    readonly property bool nightThemeActive: communityThemeID === themeName && communityNight !== null
        && (!configuredThemeName || configuredThemeName === themeName
            ? ThemeDefs.isNight(effectiveNightRule, localMinute, parentalControlEnabled && parentalQuietTime)
            : scheduledThemeNight && scheduledThemeRule.night_theme === themeName)
    readonly property var activeThemeAssets: nightThemeActive
        ? Object.assign({}, communityThemeAssets, communityNight.assets) : communityThemeAssets
    property var themeDef: communityThemeID === themeName
        ? ThemeDefs.resolveCommunity(communityThemeBase,
            nightThemeActive ? Object.assign({}, communityThemeTokens, communityNight.tokens) : communityThemeTokens,
            activeThemeAssets, communityThemeColorAlphas)
        : ThemeDefs.resolve(themeName, customThemeSettings)
    property var playerStyle: ThemeDefs.playerStyle(themeDef)
    property bool retroTheme: themeDef.pixel
    property real radiusFactor: themeDef.radius
    // Appearance/geometry tokens are range-checked by the host. Unspecified
    // properties preserve the visual values of the bundled themes.
    readonly property real homeHeadingSize: themeDef.homeHeadingSize !== undefined ? themeDef.homeHeadingSize : 19
    readonly property real homeHeadingGap: themeDef.homeHeadingGap !== undefined ? themeDef.homeHeadingGap : 8
    readonly property real homeCardSpacing: themeDef.homeCardSpacing !== undefined ? themeDef.homeCardSpacing : 14
    readonly property real homeCardCoverInset: themeDef.homeCardCoverInset !== undefined
        ? themeDef.homeCardCoverInset : (lcarsChrome ? 4 : (glassChrome ? 3 : 0))
    readonly property string homeCardCoverFit: themeDef.homeCardCoverFit || "crop"
    readonly property bool homeCardCoverClip: themeDef.homeCardCoverClip !== undefined
        ? themeDef.homeCardCoverClip : storybookChrome
    readonly property real playerCoverRadiusFactor: themeDef.playerCoverRadius !== undefined ? themeDef.playerCoverRadius : radiusFactor
    readonly property real coverflowTiltDegrees: themeDef.coverflowTiltDegrees !== undefined ? themeDef.coverflowTiltDegrees : 60
    readonly property real coverflowOverlap: themeDef.coverflowOverlap !== undefined ? themeDef.coverflowOverlap : 0.55
    readonly property real coverflowSideScale: themeDef.coverflowSideScale !== undefined ? themeDef.coverflowSideScale : 0.82
    readonly property real coverflowSideOpacity: themeDef.coverflowSideOpacity !== undefined ? themeDef.coverflowSideOpacity : 0.70
    readonly property int coverflowSnapMs: themeDef.coverflowSnapMs !== undefined ? themeDef.coverflowSnapMs : 180
    readonly property real coverflowCardRatio: themeDef.coverflowCardRatio !== undefined ? themeDef.coverflowCardRatio : 0.8
    readonly property real navigationBarGap: themeDef.navigationBarGap !== undefined ? themeDef.navigationBarGap : 8
    readonly property real navigationTitleSize: themeDef.navigationTitleSize !== undefined ? themeDef.navigationTitleSize : 18
    readonly property real navigationBackRadiusFactor: themeDef.navigationBackRadius !== undefined ? themeDef.navigationBackRadius : radiusFactor
    readonly property real mediaListSpacing: themeDef.mediaListSpacing !== undefined ? themeDef.mediaListSpacing : 8
    readonly property real mediaListRowHeight: themeDef.mediaListRowHeight !== undefined ? themeDef.mediaListRowHeight : 78
    readonly property real mediaListTitleSize: themeDef.mediaListTitleSize !== undefined ? themeDef.mediaListTitleSize : 15
    readonly property bool lcarsChrome: themeDef.chromeStyle === "lcars"
    readonly property bool glassChrome: themeDef.chromeStyle === "glass"
    readonly property bool storybookChrome: themeDef.chromeStyle === "storybook"
    // StorybookCoverMask.qml needs the Qt5Compat module. Check once, so a box
    // without it shows square covers instead of failing per card.
    readonly property bool storybookCoverMaskAvailable: {
        var component = Qt.createComponent("StorybookCoverMask.qml")
        var ok = component.status === Component.Ready
        if (!ok) console.warn("Storybook cover masks disabled: " + component.errorString())
        return ok
    }
    readonly property bool statusIconsPillChrome: themeDef.statusShape === "icons"
    // Custom themes can opt into the same compact floating top-bar geometry
    // without inheriting any special LCARS/glass/storybook decoration.
    readonly property bool floatingChrome: lcarsChrome || glassChrome || storybookChrome || themeDef.statusShape === "floating"
    property bool networkOnline: true
    // networkOfflineSince/-ThresholdMs implement the offline-transition
    // hysteresis policy (NAV10 acceptance §7). Current mechanism, exactly:
    // refreshSystem() polls GET /api/system every 2000ms (see the Timer
    // below); "online" there is server.networkAvailable() -- a pure network
    // *interface* check (any non-loopback interface that is UP+RUNNING with
    // an address), never a gateway/internet reachability probe. Previously
    // a single poll reporting online:false, or a single failed request
    // (backend hiccup, one dropped local request), flipped networkOnline
    // to false immediately -- no hysteresis at all -- which could hide
    // online-only category content (Spotify/Radio) on a momentary blip.
    // Policy chosen here: both "confirmed offline" and "request failed"
    // start (or continue) the same countdown, and networkOnline only
    // actually flips to false once that state has been continuously true
    // for networkOfflineThresholdMs (chosen at the low end of the
    // suggested 10-20s range so a genuinely lost connection is still
    // reflected reasonably promptly). Recovery is deliberately NOT
    // hysteresis-delayed: the very next poll that confirms online:true
    // resets the timer and flips back immediately, since a false "online"
    // signal is comparatively low-risk (content that then fails to load
    // simply fails, same as today), while the actual complaint here was
    // about content flickering away unnecessarily.
    property real networkOfflineSince: 0
    property int networkOfflineThresholdMs: 12000
    // internetOnline/spotifyReady come from /api/system's internet and
    // spotify_ready (backend checks real reachability and the Soloist
    // login) and gate items by their "requires" field, see itemAvailable().
    // Both start false so a boot never flashes Spotify or podcasts before
    // they can play; the first answer applies at once, later losses use the
    // same hysteresis as networkOnline.
    property bool internetOnline: false
    property bool spotifyReady: false
    property bool audibleReady: false
    property bool tidalReady: false
    property real internetOfflineSince: 0
    property real audibleUnreadySince: 0
    property real spotifyUnreadySince: 0
    property bool systemStatusKnown: false
    property bool playerView: false
    // The retro player appears only once the parents uploaded a skin.
    property var retroSkin: ({})
    function refreshRetroSkin() {
        root.requestJson("GET", "/api/retro-skin", null, function(data) {
            var next = data && data.installed ? data : ({})
            if (!root.samePollPayload(root.retroSkin, next)) root.retroSkin = next
        }, function() {})
    }
    // Shared cover-to-player morph for Home, category and provider browsing.
    // Work with a detached image: virtualized list delegates may disappear as
    // soon as the Player becomes visible. Audio requests are NEVER delayed.
    // Per-box setting, live-refreshed by /api/info. Legacy installations
    // keep the current animated behaviour until the user opts out.
    property bool coverLaunchEnabled: true
    onCoverLaunchEnabledChanged: {
        // Turning the option off while a transition is pending/active must
        // immediately restore the Player without a stranded overlay/timer.
        if (!root.coverLaunchEnabled) root.cancelCoverLaunch()
    }
    property bool coverLaunchRequested: false
    property bool coverLaunchActive: false
    property bool coverLaunchReveal: true
    property string coverLaunchImage: ""
    // Keep the selected art over the Player cover until the Player has
    // decoded the new art. Without this handoff, the final morph frame can
    // reveal the previous track's artwork (or the placeholder colour).
    property bool coverHandoffVisible: false
    property bool coverHandoffFading: false
    property string coverLaunchPreviousCover: ""
    property string coverHandoffCandidate: ""
    property real coverHandoffCandidateSince: 0
    // Upper bound for the handoff mask. Replaying a selection whose card URL
    // differs from the (unchanged) track artwork, or a track without any
    // artwork, never satisfies playerArtworkReady(); without this bound the
    // mask stayed over the Player cover and its 80 ms poll ran indefinitely.
    property real coverHandoffStartedAt: 0
    readonly property int coverHandoffMaxMs: 5000
    property real coverLaunchX: 0
    property real coverLaunchY: 0
    property real coverLaunchW: 0
    property real coverLaunchH: 0
    property real coverLaunchZoomSide: 0
    property real coverLaunchEndX: 0
    property real coverLaunchEndY: 0
    property real coverLaunchEndSide: 0

    function prepareCoverLaunch(coverItem, coverSource) {
        // Live radio switches in persistent mini-player mode already update
        // the compact bar as soon as the new status arrives. Avoid holding
        // the full Player behind a second delayed cover zoom/handoff; that
        // visually leaves the old station on the large Player longer.
        if (root.miniPlayerVisible && root.isRadioActive()) {
            root.cancelCoverLaunch()
            return
        }
        // No cover artwork: play normally rather than zoom a theme-coloured
        // placeholder that cannot become a meaningful Player cover.
        if (!root.coverLaunchEnabled || !coverItem || !String(coverSource || "").trim() ||
            root.playerLayerShown || root.coverLaunchActive) return
        // Cosmetic effect only: even invalid/deleted ListView delegates
        // must never prevent a playback command reaching the backend.
        try {
            var point = coverItem.mapToItem(root, 0, 0)
            if (!CoverLaunch.usableRectangle(point.x, point.y, coverItem.width, coverItem.height)) return
            root.coverLaunchX = point.x
            root.coverLaunchY = point.y
            root.coverLaunchW = coverItem.width
            root.coverLaunchH = coverItem.height
            coverHandoffFadeTimer.stop()
            root.coverHandoffVisible = false
            root.coverHandoffFading = false
            root.coverHandoffCandidate = ""
            root.coverLaunchPreviousCover = String(root.currentCoverUrl() || "")
            root.coverLaunchImage = coverSource || root.coverPlaceholderSource
            root.coverLaunchRequested = true
            root.coverLaunchReveal = false
            coverLaunchTimeout.restart()
        } catch (error) {
            console.warn("cover launch skipped; playback continues:", error)
            root.cancelCoverLaunch()
        }
    }

    function finishCoverLaunch() {
        coverLaunchTimeout.stop()
        root.coverLaunchActive = false
        root.coverLaunchRequested = false
        root.coverLaunchReveal = true
    }
    function settleCoverLaunch() {
        // Keep THE SAME loaded artwork at the exact target coordinates.
        // Creating another async Image here showed its theme-coloured
        // background while the duplicate texture decoded on the Pi.
        root.coverHandoffVisible = true
        root.coverHandoffCandidate = ""
        root.coverHandoffStartedAt = Date.now()
        root.finishCoverLaunch()
    }
    function fadeCoverHandoff() {
        root.coverHandoffFading = true
        root.coverHandoffVisible = false
        coverHandoffFadeTimer.start()
    }

    function checkCoverHandoff() {
        if (!root.coverHandoffVisible) return
        if (Date.now() - root.coverHandoffStartedAt >= root.coverHandoffMaxMs) {
            root.fadeCoverHandoff()
            return
        }
        var current = String(root.currentCoverUrl() || "")
        if (!CoverLaunch.playerArtworkReady(current, root.coverLaunchPreviousCover,
                                           root.coverLaunchImage,
                                           playerCover.status === Image.Ready && !playerCover.fallbackActive)) {
            root.coverHandoffCandidate = ""
            return
        }
        // A brief stable interval avoids revealing an intermediate old
        // cover while provider metadata is being updated asynchronously.
        if (root.coverHandoffCandidate !== current) {
            root.coverHandoffCandidate = current
            root.coverHandoffCandidateSince = Date.now()
            return
        }
        if (Date.now() - root.coverHandoffCandidateSince >= 160)
            root.fadeCoverHandoff()
    }

    function cancelCoverLaunch() {
        coverLaunchAnimation.stop()
        coverLaunchArtworkWait.stop()
        coverHandoffFadeTimer.stop()
        root.coverHandoffVisible = false
        root.coverHandoffFading = false
        root.finishCoverLaunch()
        // Do not retain an unused decoded cover on low-memory Pi models.
        root.coverLaunchImage = ""
    }

    function startCoverLaunch() {
        if (!root.coverLaunchEnabled || !root.coverLaunchRequested ||
            !root.playerLayerShown || root.coverLaunchActive) return
        // Never launch an unpainted image. Wait briefly for the chosen cover
        // to decode, then skip only this cosmetic animation if unavailable.
        // Audio playback and the full Player remain unaffected.
        if (coverLaunchFlyingImage.status !== Image.Ready ||
            coverLaunchFlyingImage.fallbackActive) {
            if (!coverLaunchArtworkWait.running) coverLaunchArtworkWait.start()
            return
        }
        coverLaunchArtworkWait.stop()
        // A resolved player image may be different from the album cover
        // (e.g. an episode). Prefer the actual playing cover once loaded.
        // Keep the selection's image if the new provider has no art yet.
        var dest = playerCoverBox.mapToItem(root, 0, 0)
        if (!CoverLaunch.usableRectangle(dest.x, dest.y, playerCoverBox.width, playerCoverBox.height)) {
            root.cancelCoverLaunch()
            return
        }
        root.coverLaunchZoomSide = CoverLaunch.zoomSide(root.width)
        root.coverLaunchEndX = dest.x
        root.coverLaunchEndY = dest.y
        root.coverLaunchEndSide = playerCoverBox.width
        coverLaunchFlying.x = root.coverLaunchX
        coverLaunchFlying.y = root.coverLaunchY
        coverLaunchFlying.width = root.coverLaunchW
        coverLaunchFlying.height = root.coverLaunchH
        root.coverLaunchActive = true
        coverLaunchAnimation.start()
    }
    onPlayerLayerShownChanged: {
        if (root.playerLayerShown && root.coverLaunchRequested)
            Qt.callLater(root.startCoverLaunch)
        else if (!root.playerLayerShown &&
                 (root.coverLaunchRequested || root.coverLaunchActive || root.coverHandoffVisible))
            root.cancelCoverLaunch()
    }

    readonly property bool pianoView: false
    property bool tonstudioView: false
    property bool gamesView: false
    property string gamesScreen: "menu"
    // Refreshed from /api/info.
    // Installed, locally approved Community Apps populate their designated
    // native menus (Spiele/Malbuch) and Home sections. Installation stays Admin-only.
    property var touchPlugins: []
    property var activeTouchPlugin: ({})
    property string pluginOrigin: "games"
    property bool gameActivityPending: false
    property int gameActivityFailures: 0
    property string gameActivityLastID: ""
    property int gameWarningStage: 0
    property string gameTimeLabel: ""
    function currentGameActivityID() {
        if (!root.gamesView || root.standbyBlack
                || (root.displaySleepState !== "awake" && root.displaySleepState !== "dimmed")) return ""
        if (root.gamesScreen === "plugin") return String(root.activeTouchPlugin.id || "")
        return ""
    }
    function reportGameActivity() {
        if (root.gameActivityPending ||
                (!root.backendOnline && !root.parentalGameLimitsEnabled)) return
        var id = root.currentGameActivityID()
        if (id !== root.gameActivityLastID) {
            root.gameWarningStage = 0
            root.gameActivityLastID = id
            root.gameTimeLabel = ""
        }
        root.gameActivityPending = true
        root.requestJson("POST", "/api/parental-control/game-activity", {app_id:id}, function(status) {
            root.gameActivityPending = false
            root.gameActivityFailures = 0
            if (root.currentGameActivityID() !== id) { root.reportGameActivity(); return }
            if (!id || !status || !status.limited) {root.gameTimeLabel="";return}
            var seconds = Number(status.remaining_seconds || 0)
            root.gameTimeLabel = (root.trUi("parental.game_time"))
                                 + Math.floor(seconds/60) + ":" + String(seconds%60).padStart(2,"0")
            var stage = seconds <= 60 ? 2 : (seconds <= 300 ? 1 : 0)
            if (stage > root.gameWarningStage) {
                root.gameWarningStage = stage
                root.showMessage(root.gameTimeLabel, 5000)
            }
        }, function(code) {
            root.gameActivityPending = false
            if (root.currentGameActivityID() !== id) { root.reportGameActivity(); return }
            if (code !== 403) root.gameActivityFailures++
            if (id && code !== 403 && root.parentalGameLimitsEnabled &&
                    root.gameActivityFailures >= 3) {
                root.showMessage(root.trUi("parental.game_check_failed"), 8500)
                root.exitTouchPlugin("parental_backend_unavailable")
                return
            }
            if (code === 403 && id) {
                root.gameTimeLabel = ""
                root.showMessage(root.trUi("parental.game_limit"), 8500)
                root.exitTouchPlugin("parental_game_limit")
                root.reportGameActivity()
            }
        }, 4000)
    }
    Timer {
        interval: 2000
        repeat: true
        triggeredOnStart: true
        running: root.gamesView
        onTriggered: root.reportGameActivity()
    }
    function pluginActive() { return root.gamesView && root.gamesScreen === "plugin" }
    // MuPi Run draws its own illustrated title (x=70..206) within the
    // trusted Qt game scene. Keep the shell Back button, but don't print the
    // generic app name over that illustration.
    function nativeMuPiRunActive() {
        return root.pluginActive() &&
               root.activeTouchPlugin.id === "community.mupi-run-native" &&
               root.activeTouchPlugin.runtime === "qtquick-scene"
    }
    function pluginSetting(key, fallback) {
        if (!root.pluginActive()) return fallback
        // Declarative native scenes cannot execute arbitrary exit handlers.
        // Keep an unconditional trusted touchscreen escape hatch even if an
        // administrator hides the normal back button in presentation settings.
        if (key === "showBackButton" && root.activeTouchPlugin.runtime === "qtquick-scene") return true
        // The links page brings its own bar with an unconditional way back.
        if (root.activeTouchPlugin.runtime === "links") {
            if (key === "fullScreen") return true
            if (key === "showBackButton" || key === "showSystemInfo") return false
        }
        var p = root.activeTouchPlugin.presentation || {}
        return p[key] === undefined ? fallback : p[key]
    }
    function pluginsForCategory(category) {
        var result=[]
        for (var i=0; i<root.touchPlugins.length; i++)
            if (String(root.touchPlugins[i].category||"games") === category)
                result.push(root.touchPlugins[i])
        return result
    }
    function exitTouchPlugin(reason) {
        console.warn("MUPIBOX_PLUGIN_EXIT: app=" + String(root.activeTouchPlugin.id || "")
                     + " reason=" + String(reason || "unspecified")
                     + " origin=" + root.pluginOrigin)
        root.gamesScreen = "menu"
        if (root.pluginOrigin !== "games") {
            root.navBack()
        }
        root.pluginOrigin = "games"
    }
    function launchTouchPluginFromElsewhere(app) {
        if (!app || !app.id || !root.backendOnline) return
        var found=false
        for (var i=0;i<root.touchPlugins.length;i++)
            if (root.touchPlugins[i].id===app.id) found=true
        if (!found) return
        root.navPush()
        // The gallery lies above the app layer. Left open, it would cover the
        // app, whose settings may hide the status bar with the way back (#167).
        // navBack opens the gallery again at the same photo.
        root.gallerySlideshowRunning = false
        root.galleryControlsVisible = true
        root.galleryView = false
        root.pluginOrigin = "home"
        root.stopMusicWhenGameOpens()
        root.activeTouchPlugin=app
        root.gamesView=true
        root.gamesScreen="plugin"
    }
    function pluginHomeItems(category) {
        var apps=root.pluginsForCategory(category)
        var result=[]
        for (var i=0;i<apps.length;i++) {
            var app=apps[i]
            // Qt Quick on stripped-down DietPi installations does not have
            // a reliable SVG decoder. Use a declared raster cover first,
            // then raster app icons; missing/invalid art falls back to the
            // category's bundled illustration (not a music-note symbol).
            var art=String(app.cover || "")
            var title=CommunityHome.appTitle(app, root.boxLanguage)
            var declared=""
            if (app.id === "official.mupi-lost-notes" && art === "assets/community-cover-de.jpg" &&
                    String(root.boxLanguage).toLowerCase().startsWith("en")) {
                // Not every package brings an English picture.
                declared = art
                art = "assets/community-cover-en.jpg"
                title = "MuPi & the lost notes"
            }
            if (!art && /\.(png|jpe?g|webp)$/i.test(String(app.icon || ""))) art=app.icon
            var cover=art ? "/api/plugin-apps/assets/"+encodeURIComponent(app.id)+"/"+art.split("/").map(encodeURIComponent).join("/") : ""
            result.push({id:"plugin-"+app.id,kind:"plugin-app",title:title,
                         plugin_category:category,
                         subtitle:root.localized(CommunityHome.categoryLabels(category), "App"),
                         cover_fallback:declared ? "/api/plugin-apps/assets/"+encodeURIComponent(app.id)+"/"+declared : "",
                         cover:cover,offline_available:true,requires:"offline",provider:"games",plugin_id:app.id})
        }
        return result
    }
    function pluginHomeCategories() {
        var output=[]
        for (var category of ["games","creative","learning","tools","other"]) {
            var items=root.pluginHomeItems(category)
            if (items.length>0) output.push({id:"community-"+category,labels:CommunityHome.categoryLabels(category),
                cover:root.groupCovers["community-"+category]||"",
                rows:[{id:"community-"+category,items:items}]})
        }
        return output
    }
    onTouchPluginsChanged: root.refreshHomeVisibleCategories(true)
    property bool rfidAppClaimPending: false
    function claimRFIDApp() {
        if (!root.startupAutostartChecked || root.startupAutostartLoading || root.rfidAppClaimPending) return
        root.rfidAppClaimPending = true
        root.requestJson("POST", "/api/plugin-apps/touch/rfid-launch", {}, function(data) {
            root.rfidAppClaimPending = false
            var app = data && data.app
            if (!app || !app.id) return
            if (root.pluginActive() && root.activeTouchPlugin.id === app.id) return
            var apps = root.touchPlugins.slice()
            var index = apps.findIndex(function(item) { return item.id === app.id })
            if (index < 0) { apps.push(app); root.touchPlugins = apps }
            else if (JSON.stringify(apps[index]) !== JSON.stringify(app)) { apps[index] = app; root.touchPlugins = apps }
            if (root.pluginActive()) root.exitTouchPlugin("rfid_app_switch")
            root.launchTouchPluginFromElsewhere(app)
        }, function() { root.rfidAppClaimPending = false })
    }
    property bool communityTimerClaimPending: false
    function claimCommunityTimer() {
        if (!root.startupAutostartChecked || root.startupAutostartLoading || root.communityTimerClaimPending ||
                root.rfidAppClaimPending || root.standbyBlack || profileSwitcher.opened || profileSwitcher.busy ||
                root.criticalBatteryScreenVisible || root.haPairingCode || root.haPairingWaiting) return
        root.communityTimerClaimPending = true
        root.requestJson("POST", "/api/plugin-apps/touch/timer-launch", {}, function(data) {
            root.communityTimerClaimPending = false
            var app = data && data.app
            if (!app || !app.id || app.runtime !== "web") return
            root.wakeDisplay()
            if (root.pluginActive() && root.activeTouchPlugin.id === app.id) {
                if (communityWebLoader.item) communityWebLoader.item.notifyTimer(Number(data.slot))
                return
            }
            var apps = root.touchPlugins.slice()
            var index = apps.findIndex(function(item) { return item.id === app.id })
            if (index < 0) apps.push(app)
            else apps[index] = app
            root.touchPlugins = apps
            if (root.pluginActive()) root.exitTouchPlugin("timer_app_switch")
            root.launchTouchPluginFromElsewhere(app)
        }, function() { root.communityTimerClaimPending = false })
    }
    function openStatusBarApp(id) {
        var app = root.touchPlugins.find(function(item) { return item.id === id })
        if (!app) { root.refreshTouchPlugins(); return }
        if (root.pluginActive() && root.activeTouchPlugin.id === id) return
        if (root.pluginActive()) root.exitTouchPlugin("statusbar_app_switch")
        root.launchTouchPluginFromElsewhere(app)
    }
    property string lastTouchPluginDenial: ""
    function refreshTouchPlugins() {
        if (!root.backendOnline) return
        root.requestPeriodicPoll("/api/plugin-apps/touch/apps", function(data) {
            root.lastTouchPluginDenial = ""
            var apps = data && data.apps ? data.apps : []
            // The 30-second poll must not reset the Home ListView model
            // when the installed app metadata is byte-for-byte unchanged.
            if (JSON.stringify(root.touchPlugins) !== JSON.stringify(apps))
                root.touchPlugins = apps
            if (root.pluginActive() && root.activeTouchPlugin.id) {
                var found = false
                for (var i = 0; i < apps.length; i++)
                    if (apps[i].id === root.activeTouchPlugin.id) found = true
                if (!found) root.exitTouchPlugin("app_removed_from_list")
            }
        }, function(status, xhr) {
            // A transient refresh error must not end a running community app.
            // Expected policy denials are not service failures. Log transitions
            // only, and never copy arbitrary response text into diagnostics.
            var reason = ""
            if (status === 403 && xhr) {
                try {
                    var message = String(JSON.parse(xhr.responseText).error || "")
                    if (message === "community apps disabled") reason = "disabled"
                    else if (message.indexOf("parental control:") === 0) reason = "parental"
                } catch (error) {}
            }
            if (reason) {
                if (root.lastTouchPluginDenial !== reason)
                    console.info("MUPIBOX_PLUGIN_LIST_POLICY_DENIED: " + reason)
                root.lastTouchPluginDenial = reason
                if (reason === "disabled") {
                    if (root.pluginActive()) root.exitTouchPlugin("community_apps_disabled")
                    if (root.touchPlugins.length) root.touchPlugins = []
                }
                return
            }
            root.lastTouchPluginDenial = ""
            console.warn("MUPIBOX_PLUGIN_LIST_REFRESH_FAILED: http=" + String(status))
        })
    }
    Timer {
        repeat: true
        running: root.backendOnline
        triggeredOnStart: true
        interval: 30000
        onTriggered: root.refreshTouchPlugins()
    }
    // Games take over box audio even in persistent Player mode.
    // The Spotify command API has no "stop" action: only PAUSE is supported.
    // In particular, a stale paused track with connected:false must not
    // trigger a futile Spotify request (and a misleading red error toast).
    function stopMusicWhenGameOpens() {
        if (root.pluginOrigin === "autostart" && root.activeTouchPlugin.category === "tools") return
        if (!root.backendOnline) return
        if (root.spotifyState.connected && root.spotifyState.playing &&
                !root.spotifyPending)
            root.spotifyCommand({"action":"pause"})
        if ((root.playerState.state === "playing" || root.playerState.state === "paused") &&
                !root.pending)
            root.command({"action":"stop"})
    }
    // Read-only picture gallery: local Fotos folders and configured mounted NAS.
    property bool photoActivityPending: false
    property bool photoActivityAuthorized: false
    property bool photoActivitySent: false
    property bool photoPolicyAllowed: true
    property bool photoIndependent: false
    property string photoTimeLabel: ""
    property int photoWarningStage: 0
    readonly property bool photoActivityWanted: galleryView && galleryAlbumIndex >= 0 &&
        !standbyBlack && !screensaverActive &&
        (displaySleepState === "awake" || displaySleepState === "dimmed")
    onPhotoActivityWantedChanged: {
        root.photoActivityAuthorized = false
        root.photoTimeLabel = ""
        root.photoWarningStage = 0
        root.reportPhotoActivity()
    }
    function closePhotoForPolicy(message) {
        root.photoActivityAuthorized = false
        root.gallerySlideshowRunning = false
        root.galleryAlbumIndex = -1
        root.showMessage(message, 8500)
    }
    function reportPhotoActivity() {
        if (root.photoActivityPending) return
        var active = root.photoActivityWanted
        if (!active && !root.photoActivitySent) return
        root.photoActivityPending = true
        root.requestJson("POST", "/api/parental-control/photo-activity", {active:active}, function(status) {
            root.photoActivityPending = false
            root.photoActivitySent = active
            if (root.photoActivityWanted !== active) { root.reportPhotoActivity(); return }
            if (!active) return
            if (!status || !status.allowed) {
                root.closePhotoForPolicy(root.trUi("parental.photo_time_over"))
                return
            }
            root.photoActivityAuthorized = true
            if (!status.limited) {root.photoTimeLabel = "";return}
            var seconds = Math.max(0,Number(status.remaining_seconds || 0))
            root.photoTimeLabel = (root.trUi("parental.photo_time")) +
                    Math.floor(seconds/60) + ":" + String(seconds%60).padStart(2,"0")
            var stage = seconds <= 60 ? 2 : (seconds <= 300 ? 1 : 0)
            if (stage > root.photoWarningStage) {root.photoWarningStage=stage;root.showMessage(root.photoTimeLabel,5000)}
        }, function(code) {
            root.photoActivityPending = false
            root.photoActivitySent = active
            if (root.photoActivityWanted !== active) {root.reportPhotoActivity();return}
            if (!active) {root.photoActivitySent=false;return}
            root.closePhotoForPolicy(code === 403 ?
                (root.trUi("parental.photo_time_over")) :
                (root.trUi("parental.photo_check_failed")))
        }, 4000)
    }
    Timer {
        interval: 2000
        repeat: true
        running: root.photoActivityWanted
        onTriggered: root.reportPhotoActivity()
    }
    property bool galleryView: false
    property var galleryAlbums: []
    property int galleryAlbumIndex: -1
    property int galleryPhotoIndex: 0
    property bool galleryBusy: false
    property bool galleryControlsVisible: true
    // User starts slideshow explicitly; no slideshow timer runs in sleep/standby.
    property bool gallerySlideshowRunning: false
    property int gallerySlideshowIntervalSeconds: 10
    property int gallerySlideshowFadeTenths: 0
    property bool galleryIncludeSubdirs: false
    property string galleryShuffle: "off"
    property var galleryPlayOrder: []
    property int galleryPlayStep: 0
    property bool gallerySlideshowMotionEnabled: true
    property string galleryPortraitZoom: "medium"
    property bool galleryPhotoLoading: false
    property bool galleryPhotoHasMore: false
    property int galleryPhotoPage: 0
    property string galleryError: ""
    // Photo viewer controls follow the active theme instead of plain black
    // boxes: header elements (Back, album title, caption, status icons) use
    // the status bar's palette and corner style, the paging buttons the
    // player's control colours and Play/Pause its main button colours.
    readonly property color galleryOverlayColor: Qt.rgba(statusColor.r, statusColor.g, statusColor.b,
                                                         Math.max(0.86, Number(themeDef.statusAlpha) || 0))
    readonly property color galleryOverlayBorderColor: storybookChrome ? "#D6EDF1" : (lcarsChrome ? statusAccentColor : statusEdgeColor)
    readonly property real galleryOverlayBorderWidth: storybookChrome ? 1 : statusBorderWidth
    function galleryOverlayRadius(height) {
        if (lcarsChrome) return Math.min(height / 2, 28)
        if (glassChrome) return 18
        if (storybookChrome) return height / 2
        return Math.min(height / 2, height / 2 * radiusFactor)
    }
    function galleryControlRadius(width) {
        if (lcarsChrome) return Math.min(width / 3, 14)
        if (storybookChrome) return width / 2
        if (glassChrome) return 18
        return radiusFactor * width / 2
    }
    readonly property bool coloringBookView: false
    function openTonstudio() {
        root.navPush()
        root.tonstudioView = true
    }
    onGamesViewChanged: {
        if (root.gamesView) {
            root.stopMusicWhenGameOpens()
        } else {
            root.gameTimeLabel = ""
            root.reportGameActivity()
            if (root.activeTouchPlugin.id)
                console.warn("MUPIBOX_PLUGIN_VIEW_CLOSED: app=" + root.activeTouchPlugin.id)
            root.activeTouchPlugin = ({})
        }
    }
    onGamesScreenChanged: {
        root.reportGameActivity()
        if (root.activeTouchPlugin.id)
            console.log("MUPIBOX_PLUGIN_SCREEN: app=" + root.activeTouchPlugin.id
                        + " screen=" + root.gamesScreen)
        if (root.gamesView && root.gamesScreen === "plugin")
            root.stopMusicWhenGameOpens()
    }
    function galleryCurrentAlbum() {
        if (root.galleryAlbumIndex < 0 || root.galleryAlbumIndex >= root.galleryAlbums.length) return null
        return root.galleryAlbums[root.galleryAlbumIndex]
    }
    // Photos of every album are loaded page by page from its photos_url
    // (older backends only paged Immich albums).
    function galleryAlbumPhotosURL(album) {
        if (!album) return ""
        if (album.photos_url) return String(album.photos_url)
        return album.source === "immich" ? "/api/gallery/immich/album/" + encodeURIComponent(String(album.id || "")) : ""
    }
    function galleryPhotos() {
        var album = root.galleryCurrentAlbum()
        return album && album.photos ? album.photos : []
    }
    function galleryCurrentPhoto() {
        var photos = root.galleryPhotos()
        return root.galleryPhotoIndex >= 0 && root.galleryPhotoIndex < photos.length ? photos[root.galleryPhotoIndex] : null
    }
    // Prefetch one photo ahead in the second QML image buffer. The loaded
    // metadata list already contains the URLs; do not issue an extra API
    // request or decode an album's entire collection.
    function galleryShuffleIndices(start, end) {
        var order = []
        for (var i = start; i < end; i++) order.push(i)
        for (var j = order.length - 1; j > 0; j--) {
            var k = Math.floor(Math.random() * (j + 1))
            var tmp = order[j]; order[j] = order[k]; order[k] = tmp
        }
        return order
    }
    function galleryResetPlayOrder() {
        var count = root.galleryPhotos().length
        root.galleryPlayOrder = root.galleryShuffle === "off" ? [] : root.galleryShuffleIndices(0, count)
        root.galleryPlayStep = 0
        if (root.galleryPlayOrder.length > 0) root.galleryPhotoIndex = root.galleryPlayOrder[0]
    }
    // The second frame preloads the actual next shuffled photo, not the
    // next alphabetic file: avoids an extra decode on Pi hardware.
    // A clip has a still or nothing; its own address is never loaded as a picture.
    function galleryStillURL(photo) {
        if (!photo) return ""
        var address = photo.video ? photo.poster : photo.url
        return address ? root.coverUrl(address) : ""
    }
    readonly property var galleryClip: {
        var photo = root.galleryView && root.galleryAlbumIndex >= 0 ? root.galleryCurrentPhoto() : null
        return photo && photo.video ? photo : null
    }
    // Set when the clip has ended or cannot be played: the slideshow goes on.
    // Tied to the address, a reloaded page must not start it over.
    property bool galleryClipOver: false
    readonly property string galleryClipURL: galleryClip ? String(galleryClip.url) : ""
    onGalleryClipURLChanged: galleryClipOver = false
    function galleryNextPhotoURL() {
        var photos = root.galleryPhotos()
        if (photos.length < 2 || root.galleryPhotoIndex < 0) return ""
        var nextIndex = (root.galleryPhotoIndex + 1) % photos.length
        if (root.galleryShuffle !== "off" && root.galleryPlayOrder.length > 0) {
            nextIndex = root.galleryPlayStep + 1 < root.galleryPlayOrder.length
                      ? root.galleryPlayOrder[root.galleryPlayStep + 1] : root.galleryPlayOrder[0]
        }
        if (((root.galleryShuffle === "off" && root.galleryPhotoIndex + 1 >= photos.length) ||
             (root.galleryShuffle !== "off" && root.galleryPlayStep + 1 >= root.galleryPlayOrder.length))
             && root.galleryPhotoHasMore) return ""
        var next = photos[nextIndex]
        return root.galleryStillURL(next)
    }
    function galleryScreensaverResetOrder() {
        var n = root.galleryScreensaverPhotos.length
        root.galleryScreensaverPlayOrder = root.galleryShuffle === "off" ? [] : root.galleryShuffleIndices(0, n)
        root.galleryScreensaverPlayStep = 0
        if (root.galleryScreensaverPlayOrder.length > 0)
            root.galleryScreensaverIndex = root.galleryScreensaverPlayOrder[0]
    }
    function galleryScreensaverNextPhotoURL() {
        var photos = root.galleryScreensaverPhotos
        if (!root.galleryScreensaverReady || photos.length < 2) return ""
        var nextIndex = (root.galleryScreensaverIndex + 1) % photos.length
        if (root.galleryShuffle !== "off" && root.galleryScreensaverPlayOrder.length > 0) {
            nextIndex = root.galleryScreensaverPlayStep + 1 < root.galleryScreensaverPlayOrder.length
                      ? root.galleryScreensaverPlayOrder[root.galleryScreensaverPlayStep + 1]
                      : root.galleryScreensaverPlayOrder[0]
        }
        if (((root.galleryShuffle === "off" && root.galleryScreensaverIndex + 1 >= photos.length) ||
             (root.galleryShuffle !== "off" && root.galleryScreensaverPlayStep + 1 >= root.galleryScreensaverPlayOrder.length))
             && root.galleryScreensaverHasMore) return ""
        var next = photos[nextIndex]
        return next ? root.coverUrl(next.url) : ""
    }
    function openGallery() {
        root.navPush()
        root.galleryView = true
        root.galleryAlbumIndex = -1
        root.galleryPhotoIndex = 0
        root.galleryControlsVisible = true
        root.gallerySlideshowRunning = false
        root.galleryPhotoLoading = false
        root.galleryPhotoHasMore = false
        root.galleryPhotoPage = 0
        root.galleryBusy = true
        root.galleryError = ""
        root.galleryAlbums = []
        var xhr = new XMLHttpRequest()
        xhr.open("GET", root.apiBase + "/api/gallery/albums?videos=1")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            root.galleryBusy = false
            if (xhr.status === 200) {
                try {
                    var response = JSON.parse(xhr.responseText)
                    root.galleryAlbums = response.albums || []
                    root.gallerySlideshowIntervalSeconds =
                        Math.max(5, Math.min(60, Number(response.slideshow_interval_seconds || 10)))
                    root.gallerySlideshowFadeTenths = Math.max(0, Math.min(50, Number(response.slideshow_fade_tenths || 0)))
                    root.galleryIncludeSubdirs = !!response.slideshow_include_subdirs
                    root.galleryShuffle = response.slideshow_shuffle || "off"
                    root.gallerySlideshowMotionEnabled = response.slideshow_motion !== "off"
                    root.galleryPortraitZoom = response.portrait_zoom || "medium"
                    if (response.warnings && response.warnings.length) root.galleryError = response.warnings.join(" · ")
                }
                catch (err) { root.galleryError = root.trUi("gallery.albums_failed") }
            } else root.galleryError = root.trUi("gallery.unavailable")
        }
        xhr.send()
    }
    function galleryLoadPage(index, page) {
        var album = root.galleryAlbums[index]
        var photosURL = root.galleryAlbumPhotosURL(album)
        if (!album || !album.paged || !photosURL || root.galleryPhotoLoading) return
        root.galleryPhotoLoading = true
        var xhr = new XMLHttpRequest()
        xhr.open("GET", root.apiBase + photosURL + "?page=" + page + "&size=120&videos=1")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            // Also taken while an app covers the gallery: Back returns to it.
            if (root.galleryAlbumIndex !== index ||
                root.galleryAlbumPhotosURL(root.galleryAlbums[index]) !== photosURL) return
            root.galleryPhotoLoading = false
            if (xhr.status !== 200) {
                root.galleryError = root.trUi("gallery.photos_failed")
                root.gallerySlideshowRunning = false
                return
            }
            try {
                var response = JSON.parse(xhr.responseText)
                var updated = root.galleryAlbums.slice(0)
                var item = updated[index]
                var photos = page === 1 ? [] : (item.photos || []).slice(0)
                photos = photos.concat(response.photos || [])
                var copy = {}
                for (var key in item) copy[key] = item[key]
                copy.photos = photos
                updated[index] = copy
                root.galleryAlbums = updated
                if (root.galleryShuffle !== "off") {
                    if (page === 1) root.galleryResetPlayOrder()
                    else root.galleryPlayOrder = root.galleryPlayOrder.concat(
                        root.galleryShuffleIndices(photos.length - (response.photos || []).length, photos.length))
                }
                root.galleryPhotoPage = page
                root.galleryPhotoHasMore = !!response.has_more
                root.galleryError = ""
            } catch (err) { root.galleryError = root.trUi("gallery.invalid_response") }
        }
        xhr.send()
    }
    function galleryOpenAlbum(index) {
        if (index < 0 || index >= root.galleryAlbums.length) return
        root.galleryAlbumIndex = index
        root.galleryPhotoIndex = 0
        root.galleryPlayOrder = []
        root.galleryPlayStep = 0
        root.galleryPhotoPage = 0
        root.galleryPhotoHasMore = false
        root.galleryPhotoLoading = false
        root.galleryControlsVisible = true
        root.gallerySlideshowRunning = false
        root.galleryError = ""
        if (root.galleryAlbums[index].paged) root.galleryLoadPage(index, 1)
    }
    function galleryMove(delta) {
        var count = root.galleryPhotos().length
        if (count < 1) return
        root.galleryPhotoIndex = Math.max(0, Math.min(count - 1, root.galleryPhotoIndex + delta))
        if (root.galleryPhotoHasMore && !root.galleryPhotoLoading &&
            root.galleryPhotoIndex >= count - 25)
            root.galleryLoadPage(root.galleryAlbumIndex, root.galleryPhotoPage + 1)
        if (root.gallerySlideshowRunning) gallerySlideshowTimer.restart()
    }
    function gallerySlideshowNext() {
        var count = root.galleryPhotos().length
        if (!root.gallerySlideshowRunning || count < 1) return
        if (root.galleryShuffle !== "off") {
            if (root.galleryPlayOrder.length === 0) root.galleryResetPlayOrder()
            if (root.galleryPlayStep + 1 < root.galleryPlayOrder.length) {
                root.galleryPlayStep++
                root.galleryPhotoIndex = root.galleryPlayOrder[root.galleryPlayStep]
                if (root.galleryPhotoHasMore && !root.galleryPhotoLoading &&
                    root.galleryPlayStep >= root.galleryPlayOrder.length - 25)
                    root.galleryLoadPage(root.galleryAlbumIndex, root.galleryPhotoPage + 1)
                return
            }
            if (root.galleryPhotoHasMore) {
                if (!root.galleryPhotoLoading) root.galleryLoadPage(root.galleryAlbumIndex, root.galleryPhotoPage + 1)
                return
            }
            if (root.galleryShuffle === "all" && root.galleryAlbums.length > 1) {
                var offset = 1 + Math.floor(Math.random() * (root.galleryAlbums.length - 1))
                root.galleryOpenAlbum((root.galleryAlbumIndex + offset) % root.galleryAlbums.length)
                root.gallerySlideshowRunning = true
                root.galleryControlsVisible = false
                return
            }
            root.galleryResetPlayOrder()
            if (count === 1) galleryImage.restartMotion()
            return
        }
        if (root.galleryPhotoIndex + 1 < count) {
            root.galleryPhotoIndex += 1
            if (root.galleryPhotoHasMore && !root.galleryPhotoLoading &&
                root.galleryPhotoIndex >= count - 25)
                root.galleryLoadPage(root.galleryAlbumIndex, root.galleryPhotoPage + 1)
        } else if (root.galleryPhotoHasMore) {
            if (!root.galleryPhotoLoading) root.galleryLoadPage(root.galleryAlbumIndex, root.galleryPhotoPage + 1)
        } else {
            root.galleryPhotoIndex = 0
            if (count === 1) galleryImage.restartMotion()
        }
    }
    // True while the full-screen Player layer (playerViewLayer) is on screen. The
    // Home/category views and the mini bar are hidden then, so the theme
    // background (colour + ThemeBackdrop) shows instead of the views underneath.
    // An accepted Spotify Play request can stop without playable audio.
    // Preserve a known album/playlist UI even while Soloist is stopped.
    readonly property bool playerContentVisible: (playerState.queue || []).length > 0 || spotifyActive
        || root.sendspinDisplayed || (showSpotifyBar && spotifyActiveContentType !== "")
    readonly property bool playerLayerShown: playerView && playerContentVisible
    readonly property bool localPlaybackSessionActive: (playerState.queue || []).length > 0
                                                        && (playerState.state === "playing" || playerState.state === "paused")
    readonly property bool playbackSessionActive: (activeSource === "spotify" && spotifyActive)
                                                  || (activeSource === "local" && localPlaybackSessionActive)
    readonly property bool miniPlayerVisible: playerMode === "persistent"
                                              && playbackSessionActive && !playerLayerShown
                                              || (root.sendspinDisplayed && !playerLayerShown)
    // playerQueueViewOpen is the Player's internal second state (ROADMAP.md
    // §15.10): long-pressing the main Player cover switches from the
    // normal player to this queue/playlist subview, without leaving
    // playerViewLayer. Reset whenever the full Player itself is closed so
    // re-opening it always starts on the normal player, not a stale queue
    // view from a previous session.
    property bool playerQueueViewOpen: false
    property bool wifiPanelVisible: false
    property bool wifiBusy: false
    property string wifiError: ""
    property var wifiNetworks: []
    property string wifiScannedInterface: ""
    property string wifiLiveSSID: ""
    property bool wifiLiveKnown: false
    property bool wifiStatusPending: false
    property int wifiScanEpoch: 0

    Timer {
        interval: 3000
        repeat: true
        running: root.wifiPanelVisible
        onTriggered: root.refreshWifiAssociation()
    }

    // New networks appear without a tap on the reload button. The radio scan
    // is much more expensive than the status query above, so it runs rarely
    // and only while the list is what the user looks at.
    property bool wifiQuietScanPending: false
    Timer {
        interval: 15000
        repeat: true
        running: root.wifiPanelVisible && !root.wifiBusy && root.wifiSelectedSSID === ""
        onTriggered: root.refreshWifiNetworks(wifiNetworkList)
    }
    property string wifiSelectedSSID: ""
    property string wifiSelectedSecurity: ""
    property string wifiSelectedInterface: ""
    property string wifiPassword: ""
    property var wifiSavedSSIDs: []
    property bool wifiSelectedSaved: false
    property bool wifiChangePassword: false
    readonly property bool wifiUseSaved: wifiSelectedSaved && !wifiChangePassword
    property int wifiHoldMs: 0
    property int playerCoverHoldMs: 0
    property int contextTitleHoldMs: 0
    property color backgroundColor: themeDef.bg
    property color statusColor: themeDef.status
    property color panelColor: themeDef.panel
    property color cardColor: themeDef.card
    property color textColor: themeDef.text
    property color mutedColor: themeDef.muted
    property color accentColor: themeDef.accent
    // Cover/artwork placeholder: theme panel tinted with the accent, so it
    // follows every theme (incl. classic) instead of a fixed purple. The
    // storybook theme has its own illustrated fallback cover; keep its brief
    // loading/error surface neutral instead of showing a beige block behind it.
    property color placeholderColor: storybookChrome ? cardColor : Qt.tint(themeDef.panel, Qt.rgba(accentColor.r, accentColor.g, accentColor.b, 0.28))
    property url coverPlaceholderSource: (themeDef.coverPlaceholder || "") !== ""
                                         ? Qt.resolvedUrl(themeDef.coverPlaceholder)
                                         : ""
    property color accentPressedColor: themeDef.accentPressed
    property color lineColor: themeDef.line
    property color accentTextColor: themeDef.accentText
    property color accent2Color: themeDef.accent2
    property color focusColor: themeDef.focus
    property color successColor: themeDef.success
    property color warningColor: themeDef.warning
    property color errorColor: themeDef.error
    property color headingColor: themeDef.heading || themeDef.text
    property color playerColor: themeDef.player || themeDef.panel
    property color statusEdgeColor: themeDef.statusEdge || themeDef.line
    property color statusTextColor: themeDef.statusText || textColor
    property color statusMutedTextColor: themeDef.statusMuted || mutedColor
    property color statusAccentColor: themeDef.statusAccent || accentColor
    property string statusShadowStyle: themeDef.statusShadow || "none"
    property real statusBorderWidth: themeDef.statusBorderWidth !== undefined ? themeDef.statusBorderWidth : 1
    property color playerEdgeColor: themeDef.playerEdge || themeDef.accent2
    property color playerControlColor: playerStyle.control
    property color playerControlPressedColor: playerStyle.controlPressed
    property color playerControlTextColor: themeDef.controlText || textColor
    property color playerMainColor: themeDef.playAccent || accentColor
    property color playerMainPressedColor: themeDef.playAccentPressed || accentPressedColor
    property color playerMainTextColor: themeDef.playAccentText || accentTextColor
    property color playerProgressTrackColor: playerStyle.progressTrack
    property color playerProgressFillColor: playerStyle.progressFill
    property color playerProgressThumbColor: playerStyle.progressThumb
    property color playerQueueCardColor: playerStyle.queueCard
    property color playerQueueActiveColor: playerStyle.queueActive
    property color playerQueueActiveTextColor: playerStyle.queueActiveText
    property string uiFont: themeFont.item && themeFont.item.status === FontLoader.Ready ? themeFont.item.name : themeDef.fallback

    function cardIsActive(command) {
        var currentID = String(root.playerState.folder_id || "")
        var targetID = String(command && command.folder_id || "")
        return currentID !== "" && targetID !== "" && currentID === targetID
    }

    function cardBorderColor(index) {
        if (root.themeDef.cardBorderStyle === "alternating")
            return index % 2 === 0 ? root.accentColor : root.accent2Color
        return root.lineColor
    }
    property int uiRestartGeneration: -1
    property bool vpnConnected: false
    property var wifiStatus: ({"connected": false, "quality_percent": 0, "signal_dbm": 0, "interface": "", "ipv4": ""})
    property var networkStatus: ({"connected": false, "type": "", "interface": "", "ipv4": ""})
    property var mupihatStatus: ({"enabled": false, "hardware_available": false, "battery_present": false, "battery_percent": null, "charging": false, "external_power": false, "error": ""})
    property var audioAnalysis: ({"available": false, "rms": 0, "peak": 0, "transient": 0, "bands": [], "waveform": [], "age_ms": -1, "source": "pipewire-bus"})
    property bool criticalBatteryScreenVisible: false
    property int criticalBatteryPercent: 10
    property int criticalBatteryRecoverPercent: 12
    onMupihatStatusChanged: root.updateCriticalBatteryScreen()
    onCriticalBatteryScreenVisibleChanged: {
        if (root.criticalBatteryScreenVisible) root.wakeDisplay()
    }
    property bool uiReadyReported: false
    property bool startupUIShown: false
    property bool startupAutostartChecked: false
    property bool startupAutostartRequest: false
    property bool startupAutostartLoading: false
    property bool startupFallbackElapsed: false
    property string startupAutostartID: ""
    // Resolve the local setting before loading Home or revealing the splash.
    // No remote catalog, provider, or network readiness is required.
    function resolveStartupApp() {
        if (root.startupAutostartChecked || root.startupAutostartRequest) return
        root.startupAutostartRequest = true
        root.requestJson("GET", "/api/plugin-apps/touch/autostart", null, function(data) {
            root.startupAutostartRequest = false
            if (root.startupAutostartChecked) return
            var app = data && data.app
            if (!app || !app.id) { root.completeStartupDecision(); return }
            if (["web", "qtquick-scene", "qtquick", "links"].indexOf(app.runtime) < 0) {
                root.completeStartupDecision(); return
            }
            root.startupAutostartID = app.id
            root.startupAutostartLoading = true
            root.startupAutostartChecked = true
            root.playerBootRestorePending = false
            root.cancelCoverLaunch()
            root.playerView = false
            root.playerQueueViewOpen = false
            var apps = root.touchPlugins.filter(function(item) { return item.id !== app.id })
            apps.push(app)
            root.touchPlugins = apps
            root.navPush()
            root.pluginOrigin = "autostart"
            root.activeTouchPlugin = app
            root.gamesScreen = "plugin"
            root.gamesView = true
            console.log("MUPIBOX_PLUGIN_AUTOSTART: " + app.id)
        }, function(status) {
            root.startupAutostartRequest = false
            if (status === 404 || status === 403) root.completeStartupDecision()
        }, 2500)
    }
    function completeStartupDecision() {
        if (root.startupAutostartChecked) return
        root.startupAutostartChecked = true
        root.restorePlayerAfterUIRestart()
        root.refreshHome()
        if (root.startupFallbackElapsed || root.homeReady) root.showStartupUI()
    }
    function finishStartupApp(ok) {
        if (!root.startupAutostartLoading) return
        root.startupAutostartLoading = false
        if (!ok) {
            console.warn("MUPIBOX_PLUGIN_AUTOSTART_FALLBACK: " + root.startupAutostartID)
            if (root.pluginActive() && root.activeTouchPlugin.id === root.startupAutostartID)
                root.exitTouchPlugin("autostart_failed")
        }
        root.showStartupUI()
        root.refreshHome()
    }
    function checkStartupRenderer() {
        if (!root.startupAutostartLoading) return
        if (!root.pluginActive() || root.activeTouchPlugin.id !== root.startupAutostartID) {
            root.finishStartupApp(false); return
        }
        var runtime = root.activeTouchPlugin.runtime
        var loader = runtime === "web" ? communityWebLoader :
                     runtime === "qtquick-scene" ? communityQtSceneLoader :
                     runtime === "links" ? communityLinksLoader : notesGuestLoader
        if (loader.status === Loader.Error) { root.finishStartupApp(false); return }
        var page = loader.item
        if (!page) return
        if (runtime === "web") {
            if (page.loadError) root.finishStartupApp(false)
            else if (page.loadedSuccessfully) root.finishStartupApp(true)
        } else if (runtime === "qtquick-scene") {
            if (page.errorMessage) root.finishStartupApp(false)
            else if (page.sceneReady && page.sessionToken) root.finishStartupApp(true)
        } else if (runtime === "links") {
            if (page.failure) root.finishStartupApp(false)
            else if (page.loaded) root.finishStartupApp(true)
        } else {
            if (page.failureCode) root.finishStartupApp(false)
            else if (page.receivedImage) root.finishStartupApp(true)
        }
    }
    property int screenshotRequestedGeneration: 0
    property bool screenshotCapturePending: false
    property bool homeReady: false
    property bool startupSoundReadyReported: false
    property bool homeRequestRunning: false
    property var playerState: ({
        "queue": [],
        "index": 0,
        "position": 0,
        "duration": 0,
        "volume": 30,
        "max_volume": 60,
        "state": "stopped",
        "folder": "",
        "folder_id": "",
        "cover": ""
    })
    property string transientMessage: ""
    property double remoteMessageID: 0
    property string haPairingCode: ""
    property bool haPairingWaiting: false
    property var spotifyState: ({
        "connected": false, "playing": false, "paused": false,
        "volume": 0, "volume_steps": 100, "track": null
    })
    // Arbitration (internal/server) already keeps local playback and Spotify
    // mutually exclusive; this only decides which one the single player bar
    // displays during the brief moments both could otherwise look inactive.
    property bool spotifyActive: spotifyState.connected && (spotifyState.playing || spotifyState.paused)

    // activeSource (Phase 11 hardware-acceptance FINAL POLISH round, §4):
    // real-hardware bug -- Radio (local) playing, user presses Pause ->
    // UI suddenly switched to showing a stale, previously-played Spotify
    // album. Root cause: showSpotifyBar used to be derived reactively as
    // `spotifyActive && playerState.state !== "playing"` -- i.e. "Spotify
    // is the active source" was INFERRED from "local isn't currently
    // playing", not tracked explicitly. Pausing Radio makes
    // playerState.state "paused" (not "playing"), which flipped that
    // condition true -- and internal/server's arbitration deliberately
    // does NOT clear spotifyState when local takes over (it only pauses
    // Spotify server-side, see pauseSpotifyIfPlaying), so a long-stale
    // but still "connected"+"paused" Spotify session was sitting there
    // ready to incorrectly resurface on every local pause.
    //
    // Fix: track which source is active EXPLICITLY, in one place, changed
    // ONLY by an explicit forward action (a folder/radio command
    // succeeding, or a Spotify play command succeeding -- see command()/
    // spotifyCommand() below) or by a genuine rising-edge transition from
    // not-playing to playing (covers this box's own state being replaced
    // by an externally-originated session, e.g. someone else starting
    // Spotify from their phone, and covers first-load bootstrap) --
    // NEVER by a falling edge (pause) or by mere polling. This is exactly
    // the "ACTIVE SOURCE must remain known while PAUSED" rule.
    property string activeSource: "none" // "none" | "local" | "spotify"
    property bool _prevLocalPlaying: false
    property bool _prevSpotifyPlaying: false
    function reconcileActiveSourceFromLocal() {
        var playingNow = root.playerState.state === "playing"
        if (playingNow && !root._prevLocalPlaying) root.activeSource = "local"
        root._prevLocalPlaying = playingNow
    }
    function reconcileActiveSourceFromSpotify() {
        var playingNow = !!spotifyState.playing
        if (playingNow && !root._prevSpotifyPlaying) root.activeSource = "spotify"
        root._prevSpotifyPlaying = playingNow
    }
    // Bootstrap: the very first status refreshes may arrive with
    // something already PAUSED (app reload mid-session) rather than a
    // playing->paused edge this session ever observed -- rising-edge
    // detection alone would never adopt that as active. Cheap and
    // idempotent (a no-op once activeSource is no longer "none"), so
    // both refresh callbacks can just call it every cycle until
    // something real is observed.
    function reconcileInitialActiveSource() {
        if (root.activeSource !== "none") return
        if ((root.playerState.state === "playing" || root.playerState.state === "paused") && (root.playerState.queue || []).length > 0) {
            root.activeSource = "local"
            return
        }
        if (root.spotifyActive) root.activeSource = "spotify"
    }
    property bool showSpotifyBar: root.activeSource === "spotify"

    // Live progress interpolation (Phase 11 hardware-acceptance round 3,
    // §2): playerState/spotifyState only change on a ~1s poll/event, which
    // made the progress bar visibly step instead of flow, and (combined
    // with go-librespot's event-only staleness, see internal/providers/
    // spotify.Manager.Run's doc comment) is what made Spotify playback
    // look "too fast" even though real playback is exactly 1.0x -- see
    // ProgressClock compensates for stale backend samples without ever
    // moving the thumb backwards for ordinary polling jitter. Real seeks,
    // track changes and playback state transitions still snap immediately.
    property var localProgressClock: null
    property var spotifyProgressClock: null
    property bool localProgressForceReset: false
    property bool spotifyProgressForceReset: false
    // Dummy tick makes the interpolated position bindings refresh at 10 Hz.
    property int interpTick: 0
    onPlayerStateChanged: {
        var track = root.currentTrack()
        var identity = String(playerState.folder_id || "") + "|" + String(playerState.index)
                       + "|" + (track ? String(track.id || track.title || "") : "")
        root.localProgressClock = ProgressClock.reconcile(
            root.localProgressClock, Number(playerState.position || 0), Date.now(),
            playerState.state === "playing", identity, Number(playerState.duration || 0),
            root.localProgressForceReset)
        root.localProgressForceReset = false
    }
    onSpotifyStateChanged: {
        var track = spotifyState.track
        var identity = track ? String(track.uri || track.id || track.name || "")
                             + "|" + String(track.duration_ms || 0) : ""
        root.spotifyProgressClock = ProgressClock.reconcile(
            root.spotifyProgressClock, (track ? Number(track.position_ms || 0) : 0) / 1000,
            Date.now(), !!spotifyState.playing, identity,
            (track ? Number(track.duration_ms || 0) : 0) / 1000,
            root.spotifyProgressForceReset)
        root.spotifyProgressForceReset = false
    }
    // Position interpolation is needed only while the full Player is visible
    // and playback is moving. 10 Hz is smooth enough for the 800x480 UI and
    // leaves substantially more headroom on Pi 3 than a permanent animation.
    Timer {
        interval: 100; running: root.playerLayerShown && root.isCurrentlyPlaying(); repeat: true
        onTriggered: root.interpTick = (root.interpTick + 1) % 100000
    }
    Timer {
        interval: 700
        running: root.karaokeEnabled && root.playerLayerShown
        repeat: true
        triggeredOnStart: true
        onTriggered: root.refreshKaraokeLyricsIfNeeded(false)
    }
    Timer {
        id: karaokeControlsTimer
        interval: 3000
        repeat: false
        onTriggered: root.karaokeControlsVisible = false
    }
    // Ratio helper shared by every progress-bar fill: a track/stream with
    // no meaningful duration (e.g. a live radio stream, see
    // internal/core.Controller's "radio" command case) must show an
    // honestly-empty bar, not a fabricated one that races to 100% because
    // of a division fallback -- ROADMAP.md §2 explicitly forbids
    // fabricating finite progress when duration isn't meaningful.
    function progressRatio(positionSeconds, durationSeconds) {
        return durationSeconds > 0 ? Math.min(1, positionSeconds / durationSeconds) : 0
    }
    // One shared interpolation rule for local media and Spotify.
    function interpolatedPositionSeconds() {
        root.interpTick // establish binding dependency on the 100ms tick
        var clock = root.sendspinDisplayed ? root.sendspinProgressClock : (root.showSpotifyBar ? root.spotifyProgressClock : root.localProgressClock)
        return ProgressClock.positionAt(clock, Date.now(), root.currentDurationSeconds())
    }

    // Bars move in half pixels. A seven minute title moves the bar by less
    // than a tenth of a pixel per tick, and every change redraws the screen.
    function progressPixels(total) {
        return Math.round(2 * total * root.progressRatio(root.interpolatedPositionSeconds(), root.currentDurationSeconds())) / 2
    }

    // Spotify content browsing (Phase 3B): a generic drill-down stack, e.g.
    // artist -> albums -> tracks. QML only ever calls the backend's generic
    // GET /api/spotify/content/{type}/{id}/children -- no Spotify-specific
    // logic lives here (see docs/spotify.md's Phase 3B section).
    property var spotifyBrowseStack: []
    property var spotifyBrowseItems: []
    property bool spotifyBrowseLoading: false
    property bool spotifyBrowseLoadingMore: false
    property string spotifyBrowseLoadMoreError: ""
    property string spotifyBrowseError: ""
    // false when more Spotify pages exist. Artist/show pages are loaded only
    // on request (plus a single idle-time warm-up), not by the poll timer.
    property bool spotifyBrowseComplete: true
    property string spotifyBrowseIncompleteReason: ""
    // Spotify's reported album count of the open artist (0 = unknown).
    property int spotifyBrowseTotal: 0
    property bool spotifyBrowseActive: spotifyBrowseStack.length > 0
    property string podcastDeleteConfirmID: ""
    property int podcastOfflinePollCursor: 0

    // Known active Spotify content context (Phase 11 hardware-acceptance
    // FINAL CORRECTNESS round, §4): "ACTIVE CONTENT TRACK LIST" vs.
    // "SPOTIFY'S ARBITRARY PROVIDER QUEUE" -- we never fabricate
    // Spotify's own global queue, but when MuPiBox itself starts a known
    // album/playlist (spotifyCommand's "play" success handler below sets
    // these from the URI actually played), we DO know that context's
    // track list and can show it the same way the local queue is shown.
    // For external Connect sessions use only the backend's verified
    // known_content_uri from registered box content; clear it when no
    // trustworthy container exists, never invent a provider queue. spotifyQueueItems/-Loading/
    // -Error mirror spotifyBrowseItems/-Loading/-Error's own shape
    // deliberately (same field names as spotifyChildren's response) so
    // the queue delegate below can reuse the exact same rendering logic
    // as the Spotify browse delegates elsewhere in this file.
    property string spotifyActiveContentType: ""
    property string spotifyActiveContentId: ""
    property var spotifyQueueItems: []
    property bool spotifyQueueLoading: false
    property bool spotifyQueueComplete: true
    property string spotifyQueueIncompleteReason: ""
    property string spotifyQueueError: ""
    function clearSpotifyActiveContent() {
        root.spotifyActiveContentType = ""
        root.spotifyActiveContentId = ""
        root.spotifyQueueItems = []
        root.spotifyQueueComplete = true
        root.spotifyQueueIncompleteReason = ""
        root.spotifyQueueError = ""
        root.spotifyQueueLoading = false
        root._spotifyQueueLoadedFor = ""
        root._spotifyQueueRequestFor = ""
    }
    // Parses Spotify containers whose ordered child list is known to MuPiBox.
    // Albums/playlists contain tracks, Shows contain episodes. An artist URI
    // has no ordered playback list of its own; a bare track/episode URI has no
    // siblings we can safely invent.
    function parseSpotifyContainerURI(uri) {
        if (!uri) return null
        var match = /^spotify:(album|playlist|show):([^:]+)$/.exec(uri)
        return match ? {type: match[1], id: match[2]} : null
    }
    // Fetches the known context's child list via the same generic
    // GET /api/spotify/content/{type}/{id}/children endpoint the browse
    // view uses (server-side cached, see cachedJSON in spotify_content.go
    // -- "no duplicate provider catalog fetch" holds there already).
    // This function additionally skips the request entirely if
    // spotifyQueueItems already holds this exact context's result, so
    // reopening the queue view for the same still-playing album/playlist/show
    // does not even repeat the HTTP round trip.
    property string _spotifyQueueLoadedFor: ""
    property string _spotifyQueueRequestFor: ""
    function ensureSpotifyQueueItems(type, id, refresh) {
        var key = type + ":" + id
        if (root._spotifyQueueRequestFor === key) return
        if (!refresh && root._spotifyQueueLoadedFor === key && root.spotifyQueueItems.length > 0) return
        var hadItems = root._spotifyQueueLoadedFor === key && root.spotifyQueueItems.length > 0
        root._spotifyQueueRequestFor = key
        root.spotifyQueueLoading = !hadItems
        if (!hadItems) root.spotifyQueueError = ""
        requestJson("GET", "/api/spotify/content/" + type + "/" + id + "/children", null, function(data) {
            if (key !== root.spotifyActiveContentType + ":" + root.spotifyActiveContentId) return
            root._spotifyQueueRequestFor = ""
            var items = (data && data.items) || []
            // A transient provider failure must not shrink a working title
            // list. This is only a catalogue view, never Spotify's queue.
            if (!hadItems || items.length >= root.spotifyQueueItems.length)
                root.spotifyQueueItems = items
            root.spotifyQueueComplete = !(data && data.complete === false)
            root.spotifyQueueIncompleteReason = (data && data.incomplete_reason) || ""
            root.spotifyQueueLoading = false
            root._spotifyQueueLoadedFor = key
        }, function() {
            if (key !== root.spotifyActiveContentType + ":" + root.spotifyActiveContentId) return
            root._spotifyQueueRequestFor = ""
            if (!hadItems) {
                root.spotifyQueueItems = []
                root.spotifyQueueError = root.trUi("common.load_failed")
                root._spotifyQueueLoadedFor = ""
            }
            root.spotifyQueueLoading = false
        })
    }
    // Poll the box's cached playlist listing, not Spotify's Web API.
    // The server controls background completion, quota and deduplication.
    Timer {
        id: spotifyQueueCompletionPoll
        interval: 20000
        repeat: true
        running: root.playerQueueViewOpen && root.showSpotifyBar
                 && root.spotifyActiveContentType === "playlist"
                 && root.spotifyQueueItems.length > 0 && !root.spotifyQueueComplete
        onTriggered: root.ensureSpotifyQueueItems("playlist", root.spotifyActiveContentId, true)
    }

    // Category navigation (ROADMAP.md "Category Navigation"): a real,
    // logical back stack -- Home/category overview -> one open category's
    // contents -> (for Spotify content) an opened artist's albums, reusing
    // spotifyBrowseStack above rather than a second stack -- -> Player.
    // Deliberately just an id + a reactive lookup, not a generic
    // browser-history list: "back" from any level always means exactly
    // one specific, known parent level, never "whatever was visited
    // before" (see categoryBack()/spotifyBrowseBack()/playerBackTouch,
    // each already only ever pops its own one level).
    // Explicit logical navigation stack (Phase 11 hardware-acceptance
    // round 3, §4): each entry is a full snapshot of the four properties
    // that together define "which screen is showing" (activeCategoryId,
    // spotifyBrowseStack, playerView, playerQueueViewOpen), pushed at
    // every one of the four known forward-navigation points (openCategory,
    // openSpotifyBrowse, opening the Player, opening its queue subview --
    // see navPush's call sites) and popped+restored verbatim by navBack.
    // This is deliberately NOT generic browser history: it only ever
    // records these four specific, known transitions, and restoring a
    // snapshot always reproduces the exact prior logical screen (open
    // category, open artist/album browse level, scroll/selection state
    // of an open category or browse level is preserved for free since
    // those live in the ListView's own model/currentIndex, which this
    // never touches) -- never a generically-reconstructed different one.
    property var navHistory: []
    function navSnapshot() {
        return {
            activeCategoryId: root.activeCategoryId,
            spotifyBrowseStack: root.spotifyBrowseStack.slice(),
            playerView: root.playerView,
            playerQueueViewOpen: root.playerQueueViewOpen,
            gamesView: root.gamesView,
            gamesScreen: root.gamesScreen,
            tonstudioView: root.tonstudioView,
            galleryView: root.galleryView,
            galleryAlbumIndex: root.galleryAlbumIndex,
            galleryPhotoIndex: root.galleryPhotoIndex
        }
    }
    function navPush() {
        root.maNavigationGeneration++
        root.maOpenPlayerDeadline = 0
        root.navHistory = root.navHistory.concat([root.navSnapshot()])
    }
    // Dedicated mode stops audible playback only when navigation actually
    // leaves the full Player. Moving from the long-press title list back to
    // the normal Player is an internal Player transition and must not stop.
    // RFID/headless playback is unaffected because this is called only from
    // on-screen navigation.
    function stopPlaybackForDedicatedExit() {
        if (root.playerMode !== "dedicated") return
        if (root.showSpotifyBar) {
            if (root.spotifyActive && !root.spotifyPending)
                root.spotifyCommand({"action": "pause"})
            return
        }
        if ((root.playerState.queue || []).length > 0
                && (root.playerState.state === "playing" || root.playerState.state === "paused")
                && !root.pending)
            root.command({"action": "stop"})
    }
    function navBack() {
        root.maNavigationGeneration++
        root.maOpenPlayerDeadline = 0
        if (root.gamesView && root.gamesScreen === "plugin") {
            if (communityLinksLoader.item && communityLinksLoader.item.pageOpen) {
                communityLinksLoader.item.closePage()
                return
            }
            root.exitTouchPlugin("back_navigation")
            return
        }
        if (root.gamesView && root.gamesScreen === "plugins") {
            root.gamesScreen = "menu"
            return
        }
        // Karaoke is an internal Player layer, not a navigation level.
        // Back always returns to the normal Player first and never stops
        // dedicated-mode playback merely because Karaoke was closed.
        if (root.karaokeViewOpen) {
            root.closeKaraoke()
            return
        }
        if (root.navHistory.length === 0) {
            // No recorded forward transition to undo (e.g. Back tapped in
            // a state this session never pushed from) -- fall back to the
            // old single-level behavior so Back never does nothing.
            if (root.galleryView) {
                if (root.galleryAlbumIndex >= 0) root.galleryAlbumIndex = -1
                else root.galleryView = false
            }
            else if (root.gamesView) root.gamesView = false
            else if (root.tonstudioView) root.tonstudioView = false
            else if (root.spotifyBrowseActive && !root.playerView) root.spotifyBrowseBack()
            else if (root.playerView) {
                if (root.playerQueueViewOpen) root.playerQueueViewOpen = false
                else { root.stopPlaybackForDedicatedExit(); root.playerView = false }
            }
            else if (root.activeCategory) root.categoryBack()
            return
        }
        var prev = root.navHistory[root.navHistory.length - 1]
        root.navHistory = root.navHistory.slice(0, root.navHistory.length - 1)
        if (root.playerView && !root.playerQueueViewOpen && !prev.playerView)
            root.stopPlaybackForDedicatedExit()
        root.activeCategoryId = prev.activeCategoryId
        root.spotifyBrowseStack = prev.spotifyBrowseStack
        // DEEP local-AI review (Phase 11 round 3): defends against
        // restoring playerView=true for a snapshot whose queue/Spotify
        // session has since ended (e.g. playback was stopped elsewhere
        // while several levels deep) -- playerViewLayer's own visible
        // condition already hides an empty Player, this just keeps the
        // state property itself consistent with that instead of leaving
        // a stale "true" nothing then depends on.
        root.playerView = prev.playerView && root.playerContentVisible
        root.playerQueueViewOpen = prev.playerQueueViewOpen
        root.tonstudioView = !!prev.tonstudioView
        root.gamesView = !!prev.gamesView
        root.gamesScreen = prev.gamesScreen || "menu"
        root.galleryView = !!prev.galleryView
        root.galleryAlbumIndex = prev.galleryAlbumIndex === undefined ? -1 : prev.galleryAlbumIndex
        root.galleryPhotoIndex = prev.galleryPhotoIndex || 0
        if (prev.spotifyBrowseStack.length > 0) {
            var top = prev.spotifyBrowseStack[prev.spotifyBrowseStack.length - 1]
            root.fetchSpotifyChildren(top.type, top.id, top.provider || "spotify", top.path || "", top.uri || "", top.source || "", top.sort_mode || "")
        } else {
            root.spotifyBrowseItems = []
            root.spotifyBrowseError = ""
        }
    }
    property string activeCategoryId: ""
    // Reactively re-evaluated whenever root.categories or activeCategoryId
    // changes. null both while no category is open AND if the open
    // category no longer exists (deleted in Admin while this screen was
    // showing it) -- the category-contents view's visibility already
    // requires activeCategory to be non-null, so that case falls back to
    // the overview on its own, without extra reset code.
    property var activeCategory: {
        if (root.activeCategoryId === "") return null
        for (var i = 0; i < root.homeVisibleCategories.length; ++i) {
            if (root.homeVisibleCategories[i].id === root.activeCategoryId) return root.homeVisibleCategories[i]
        }
        return null
    }
    function openCategory(id) {
        root.navPush()
        root.listeningFilter = "all"
        root.activeCategoryId = id
    }
    function categoryBack() {
        root.activeCategoryId = ""
    }

    // Phase 17: one provider-neutral navigation contract. Provider-specific
    // details stay in the backend; QML only knows how to open a browse target
    // or submit a playback target.
    function openContentBrowse(target, title, displayMode) {
        if (!target || !target.provider || !target.type) return
        root.listeningFilter = "all"
        root.navPush()
        var frame = {
            provider: target.provider,
            type: target.type,
            id: target.id || "",
            title: title || "",
            uri: target.uri || "",
            path: target.path || "",
            source: target.source || "",
            sort_mode: target.sort_mode || "",
            display_mode: root.browseDisplayModeOverride(displayMode)
        }
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchContentChildren(frame, false)
    }
    // Only an explicit successful local MA start can request this transition.
    // Wait for the existing UI-state poll to report Sendspin as playing so
    // we never flash the previously paused local/Spotify cover and controls.
    function requestMusicAssistantPlayer(data, generation) {
        if (!data || data.open_now_playing !== true || generation !== root.maNavigationGeneration)
            return false
        root.cancelCoverLaunch()
        root.maOpenPlayerDeadline = Date.now() + 12000
        root.maybeOpenMusicAssistantPlayer()
        return true
    }
    function maybeOpenMusicAssistantPlayer() {
        if (!root.maOpenPlayerDeadline) return
        if (Date.now() >= root.maOpenPlayerDeadline || root.pending || root.spotifyPending
                || root.gamesView || root.galleryView || root.tonstudioView) {
            root.maOpenPlayerDeadline = 0
            return
        }
        if (!root.sendspinDisplayed || root.sendspinState !== "playing") return
        root.maOpenPlayerDeadline = 0
        if (!root.playerView) {
            root.navPush()
            root.playerView = true
        }
        root.playerQueueViewOpen = false
    }
    function nasPlaybackError(xhr) {
        try {
            return xhr && JSON.parse(xhr.responseText).code === "nas_unavailable"
        } catch (error) {
            return false
        }
    }
    // Errors of Music Assistant that a person can act on; "" for all others.
    function musicResponseError(xhr) {
        try {
            var code = JSON.parse(xhr.responseText).code
            if (code === "music_reference_outdated") return root.trUi("playback.title_outdated")
            if (code === "music_autoplay_refused") return root.trUi("playback.autoplay_refused")
        } catch (error) {
            // Not every failure has a JSON reply.
        }
        return ""
    }

    function playContentTarget(target) {
        if (root.pending || !target || !target.type) return
        root.pending = true
        var generation = root.maNavigationGeneration
        requestJson("POST", "/api/content/play", target, function(data) {
            root.pending = false
            if (data && data.player_source === "spotify") {
                root.activeSource = "spotify"
                if (data.status) root.spotifyState = data.status
                // Generic Home/content playback bypasses spotifyCommand().
                // A track's context_uri takes precedence over its own URI.
                var container = root.parseSpotifyContainerURI(target.context_uri || target.uri || "")
                if (container) {
                    if (root.spotifyActiveContentType !== container.type || root.spotifyActiveContentId !== container.id) {
                        root.spotifyQueueItems = []
                        root.spotifyQueueComplete = true
                        root.spotifyQueueIncompleteReason = ""
                        root._spotifyQueueLoadedFor = ""
                    }
                    root.spotifyActiveContentType = container.type
                    root.spotifyActiveContentId = container.id
                } else {
                    root.clearSpotifyActiveContent()
                }
                if (!root.playerView) { root.navPush(); root.playerView = true; root.playerQueueViewOpen = false }
                if (target.type === "spotify-track" && target.uri) {
                    root.spotifyTrackProbeURI = target.uri
                    root.spotifyTrackProbeRetry = 0
                    spotifyTrackPlayProbe.restart()
                }
                return
            }
            if (data && data.player_source === "local") {
                if (data.status) root.playerState = data.status
                root.activeSource = "local"
                if (!root.playerView) { root.navPush(); root.playerView = true; root.playerQueueViewOpen = false }
                return
            }
            if (root.requestMusicAssistantPlayer(data, generation)) return
            root.cancelCoverLaunch()
            if (data && data.message) root.showMessage(data.message)
        }, function(status, xhr) {
            root.pending = false
            root.cancelCoverLaunch()
            root.showMessage(root.nasPlaybackError(xhr) ? root.trUi("playback.nas_unavailable") : root.musicResponseError(xhr) || (status === 403 ? root.trUi("playback.parental_locked") : root.trUi("playback.failed")), root.musicResponseError(xhr) ? 10000 : 6000)
        }, target.type === "spotify-album" ? 48000 : (target.type === "spotify-playlist" ? 60000 : undefined))
    }

    function openCollectionBrowse(rowID, title, displayMode) {
        root.navPush()
        var frame = {provider: "collection", type: "collection", id: rowID, title: title, uri: "", display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren("collection", rowID, "collection")
    }
    function openSpotifyBrowse(providerType, providerID, title, parentURI, displayMode) {
        root.listeningFilter = "all"
        root.navPush()
        var contextURI = parentURI || (providerType && providerID ? "spotify:" + providerType + ":" + providerID : "")
        var frame = {provider: "spotify", type: providerType, id: providerID, title: title, uri: contextURI, display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren(providerType, providerID, "spotify")
    }
    function openPodcastBrowse(feedURL, title, displayMode) {
        root.navPush()
        var frame = {provider: "podcast", type: "feed", id: feedURL, title: title, uri: "", display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren("feed", feedURL, "podcast")
    }
    function openARDSoundsBrowse(showRef, title, displayMode) {
        root.navPush()
        var frame = {provider: "ard-sounds", type: "show", id: showRef, title: title, uri: "", display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren("show", showRef, "ard-sounds")
    }
    function openNASBrowse(sourceRef, browsePath, title, displayMode) {
        root.navPush()
        var frame = {provider: "nas", type: "folder", id: sourceRef, path: browsePath || "", title: title, uri: "", display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren("folder", sourceRef, "nas", browsePath || "")
    }
    function openLocalBrowse(browsePath, title, displayMode) {
        root.navPush()
        var frame = {provider: "local", type: "folder", id: browsePath || "", path: browsePath || "", title: title, uri: "", display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren("folder", browsePath || "", "local", browsePath || "")
    }
    function openAudibleBrowse(rowID, title, displayMode) {
        root.navPush()
        var frame = {provider: "audible", type: "collection", id: rowID, title: title, uri: "", display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren("collection", rowID, "audible")
    }
    function openExternalBrowse(target, title, displayMode) {
        if (!target || !target.provider || !target.media_type || !target.provider_id) return
        root.navPush()
        var frame = {provider: target.provider, type: target.media_type, id: target.provider_id,
                     title: title, uri: target.provider_uri || "", source: target.source || "", display_mode: root.browseDisplayModeOverride(displayMode)}
        spotifyBrowseStack = spotifyBrowseStack.concat([frame])
        fetchSpotifyChildren(target.media_type, target.provider_id, target.provider, "", target.provider_uri || "", target.source || "")
    }
    function externalPlay(target, title, cover) {
        if (root.pending || !target || !target.provider) return
        root.pending = true
        var generation = root.maNavigationGeneration
        requestJson("POST", "/api/external/" + encodeURIComponent(target.provider) + "/play", {
            "media_type": target.media_type || "",
            "provider_id": target.provider_id || "",
            "provider_uri": target.provider_uri || "",
            "name": title || "",
            "cover": cover || ""
        }, function(data) {
            root.pending = false
            if (data && data.status) {
                root.playerState = data.status
                root.activeSource = "local"
                if (!root.playerView) { root.navPush(); root.playerView = true; root.playerQueueViewOpen = false }
            } else if (root.requestMusicAssistantPlayer(data, generation)) {
                return
            } else {
                // A remote renderer has no local full-screen Player target.
                root.cancelCoverLaunch()
                root.showMessage(target.provider === "music-assistant" ? root.trUi("playback.music_assistant_started") : root.trUi("playback.started"))
            }
        }, function(status, xhr) {
            root.pending = false
            root.cancelCoverLaunch()
            root.showMessage(root.musicResponseError(xhr) || (target.provider === "music-assistant" ? root.trUi("playback.music_assistant_failed") : root.trUi("playback.failed")), root.musicResponseError(xhr) ? 10000 : 6000)
        })
    }
    function resolveHomeSpotifyAlbum(target) {
        if (root.pending || !target || !target.artist_id || !target.key) return
        root.pending = true
        requestJson("POST", "/api/spotify/content/artist/" + target.artist_id + "/album-target", {"key": target.key}, function(resolved) {
            root.pending = false
            root.spotifyCommand({"action": "play", "uri": resolved.uri, "skip_to_uri": resolved.skip_to_uri || ""})
        }, function(status) {
            root.pending = false
            root.cancelCoverLaunch()
            showMessage(status === 429 ? root.trUi("spotify.rate_limited") : root.trUi("spotify.album_failed"))
        })
    }
    function spotifyBrowseBack() {
        if (spotifyBrowseStack.length === 0) return
        spotifyBrowseStack = spotifyBrowseStack.slice(0, spotifyBrowseStack.length - 1)
        if (spotifyBrowseStack.length > 0) {
            var top = spotifyBrowseStack[spotifyBrowseStack.length - 1]
            fetchSpotifyChildren(top.type, top.id, top.provider || "spotify", top.path || "", top.uri || "", top.source || "", top.sort_mode || "")
        } else {
            spotifyBrowseItems = []
            spotifyBrowseError = ""
            spotifyBrowseLoading = false
        }
    }
    // ROADMAP.md §15.6 (Phase 11 unified context/status bar): a single
    // source of truth for "which view is the front-most non-Home layer
    // right now", so statusBar's context row (Back + title + count) never
    // has to be duplicated per view. Priority follows the existing
    // z-order of the overlay Rectangles below (spotifyBrowseLayer z:65 >
    // playerViewLayer z:60 > the category view, which has no z/sits at
    // the base level) -- highest z wins if more than one happens to be
    // true at once (e.g. browsing a Spotify artist opened from within an
    // open category).
    function contextBarActive() {
        if (root.galleryView) return "gallery"
        if (root.gamesView) return "games"
        if (root.tonstudioView) return "tonstudio"
        // §4: spotifyBrowseStack is deliberately no longer cleared when
        // playback starts (see spotifyBrowseItemTapped) so navBack can
        // restore that exact browse level -- so "browse is active" must
        // also require the Player not to be the frontmost layer right
        // now, matching spotifyBrowseLayer's own visible condition below.
        if (root.spotifyBrowseActive && !root.playerView) return "spotify"
        // Matches playerViewLayer's own visibility condition exactly
        // (local queue OR active Spotify session) now that both share one
        // full-screen Player shell.
        if (root.playerView && root.playerContentVisible) return "player"
        if (root.activeCategory) return "category"
        return ""
    }
    function contextBarTitle() {
        var active = root.contextBarActive()
        if (active === "gallery") return root.galleryCurrentAlbum() ? root.galleryCurrentAlbum().name : root.trUi("gallery.title")
        if (active === "games") {
            // Reuse the existing trusted context bar instead of overlaying
            // a second HUD on native games such as MuPi Run.
            var suffix = root.gameTimeLabel !== "" ? "  ·  " + root.gameTimeLabel : ""
            if (root.gamesScreen === "plugins") return root.trUi("games.plugins_title")
            if (root.gamesScreen === "plugin") {
                // The native game already displays its branded MuPi Run logo.
                // Keep the single, trusted Back button and place the optional
                // game-time countdown in the compact badge beside the logo.
                if (root.nativeMuPiRunActive()) return ""
                return (root.activeTouchPlugin.name || root.trUi("games.community_app")) + suffix
            }
            return root.trUi("games.title") + suffix
        }
        if (active === "tonstudio") return root.trUi("studio.title")
        if (active === "spotify") {
            var top = root.spotifyBrowseStack.length > 0 ? root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1] : null
            return top ? top.title : ""
        }
        if (active === "player") {
            if (root.playerQueueViewOpen) return root.trUi("player.track_list")
            // FINAL PLAYER UX POLISH round §1: the top ContextBar shows
            // CONTEXT (artist/series/station), never the current track
            // title -- see currentContextLabel's own doc comment.
            return root.currentContextLabel()
        }
        if (active === "category") return root.localized(root.activeCategory.labels, root.activeCategory.id)
        return ""
    }
    function contextBarCount() { return "" }
    // §4: Back always restores the exact previous logical screen via the
    // explicit navHistory stack (see navPush/navBack above) instead of
    // each view guessing its own single parent level -- e.g. Player ->
    // Back now returns to the specific category/artist browse level it
    // was opened from (or Home, if that's genuinely where it was opened
    // from), never unconditionally to Home.
    function contextBarBack() {
        if (root.galleryView && root.galleryAlbumIndex >= 0) {
            root.gallerySlideshowRunning = false
            root.galleryAlbumIndex = -1
            return
        }
        if (root.gamesView && root.gamesScreen === "plugin") {
            root.exitTouchPlugin()
            return
        }
        if (root.gamesView && root.gamesScreen === "plugins") {
            root.gamesScreen = "menu"
            return
        }
        root.navBack()
    }
    // contextBarSpeechSource: the category context has a registered TTS
    // speech source (see HomeCategory.SpeechSourceType/Ref in server.go).
    // The Player context (FINAL CORRECTNESS round, §3) resolves to the
    // CURRENTLY PLAYING item -- the same live object that produced the
    // visible title (root.contextBarTitle()'s "player" branch), not a
    // copy of the string: for local/radio, "queue-item" + the current
    // queue index (the exact same source type the queue view's own
    // per-row long-press already uses, see playerQueueListView's
    // delegate); for Spotify, the current track's own stable URI (so a
    // track change immediately changes the ref too, never staying
    // pinned to whatever was playing before). Spotify-browse frames
    // still have no durable per-item TTS registration today, so that
    // case stays null (an honest no-op, not a fabricated announcement --
    // see the MouseArea below, which no longer disables itself for a
    // null source, only skips the action).
    function contextBarSpeechSource() {
        var active = root.contextBarActive()
        if (active === "category" && root.activeCategory)
            return {type: root.activeCategory.speech_source_type, ref: root.activeCategory.speech_source_ref}
        if (active === "player" && !root.playerQueueViewOpen) {
            if (root.showSpotifyBar) {
                var uri = spotifyState.track && spotifyState.track.uri
                return uri ? {type: "spotify-track", ref: uri} : null
            }
            if ((root.playerState.queue || []).length > 0)
                return {type: "queue-item", ref: String(root.playerState.index || 0)}
        }
        return null
    }

    function offlineEpisodeSupported(item) {
        return !!item && (item.provider_type === "podcast-episode" || item.provider_type === "ard-sounds-episode")
    }
    function updatePodcastOfflineItem(providerType, episodeID, status) {
        var next = []
        for (var i = 0; i < root.spotifyBrowseItems.length; ++i) {
            var current = root.spotifyBrowseItems[i]
            if (current.provider_type === providerType && current.provider_id === episodeID) {
                var copy = {}
                for (var key in current) copy[key] = current[key]
                copy.offline_state = (status && status.state) || "online"
                copy.offline_progress = (status && status.progress) || 0
                copy.offline_size_bytes = (status && status.size_bytes) || 0
                if (status && status.child_manage !== undefined) copy.offline_child_manage = !!status.child_manage
                next.push(copy)
            } else {
                next.push(current)
            }
        }
        root.spotifyBrowseItems = next
    }
    function podcastOfflineStatus(item) {
        if (!root.offlineEpisodeSupported(item)) return
        var endpoint = item.provider_type === "ard-sounds-episode"
                ? "/api/ard-sounds/offline/status?show_ref=" + encodeURIComponent(item.show_ref || "") + "&episode_id=" + encodeURIComponent(item.provider_id || "")
                : "/api/podcast/offline/status?feed_url=" + encodeURIComponent(item.feed_url || "") + "&episode_id=" + encodeURIComponent(item.provider_id || "")
        requestJson("GET", endpoint, null, function(status) {
            root.updatePodcastOfflineItem(item.provider_type, item.provider_id, status)
        })
    }
    function podcastOfflineAction(item) {
        if (!root.offlineEpisodeSupported(item) || !item.offline_child_manage) return
        var state = item.offline_state || "online"
        if (state === "downloading" || state === "queued") return
        var isARD = item.provider_type === "ard-sounds-episode"
        var payload = isARD
                ? {"show_ref": item.show_ref || "", "episode_id": item.provider_id}
                : {"feed_url": item.feed_url, "episode_id": item.provider_id}
        if (state === "offline") {
            if (root.podcastDeleteConfirmID !== item.provider_id) {
                root.podcastDeleteConfirmID = item.provider_id
                podcastDeleteConfirmTimer.restart()
                root.showMessage(root.trUi("offline.confirm_delete"))
                return
            }
            root.podcastDeleteConfirmID = ""
            var deleteEndpoint = isARD ? "/api/ard-sounds/offline/delete" : "/api/podcast/offline/delete"
            requestJson("POST", deleteEndpoint, payload, function() {
                root.updatePodcastOfflineItem(item.provider_type, item.provider_id, {"state":"online","child_manage": isARD ? !!item.download_allowed : true})
                root.showMessage(root.trUi("offline.deleted"))
            }, function() {
                root.showMessage(root.trUi("offline.delete_failed"))
            })
            return
        }
        root.updatePodcastOfflineItem(item.provider_type, item.provider_id, {"state":"queued","child_manage":true})
        var downloadEndpoint = isARD ? "/api/ard-sounds/offline/download" : "/api/podcast/offline/download"
        requestJson("POST", downloadEndpoint, payload, function() {
            root.showMessage(root.trUi("offline.started"))
            root.podcastOfflineStatus(item)
        }, function(status) {
            var canRetry = !(isARD && status === 403)
            root.updatePodcastOfflineItem(item.provider_type, item.provider_id, {"state":"online","child_manage":canRetry})
            root.showMessage(status === 507
                             ? root.trUi("offline.disk_full")
                             : (isARD && status === 403)
                               ? root.trUi("offline.ard_blocked")
                               : root.trUi("offline.download_failed"))
        })
    }
    function podcastOfflineBadgeText(item) {
        var state = item && item.offline_state || "online"
        if (state === "offline") return "✓ Offline"
        if (state === "downloading") return "↓ " + String(item.offline_progress || 0) + "%"
        if (state === "queued") return "↓"
        if (state === "error") return "!"
        return "↓"
    }
    function podcastOfflineBadgeVisible(item) {
        if (!root.offlineEpisodeSupported(item)) return false
        var state = item.offline_state || "online"
        return !!item.offline_child_manage || state === "offline" || state === "downloading" || state === "queued" || state === "error"
    }
    function podcastOfflineBadgeColor(item) {
        var state = item && item.offline_state || "online"
        if (state === "offline") return root.successColor
        if (state === "error") return root.errorColor
        if (state === "downloading" || state === "queued") return root.accentColor
        return root.mutedColor
    }
    function pollPodcastOfflineProgress() {
        if (!root.spotifyBrowseActive || root.spotifyBrowseStack.length === 0) return
        var top = root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1]
        var source = top.provider || ""
        if (source !== "podcast" && source !== "ard-sounds") return
        var active = []
        for (var i = 0; i < root.spotifyBrowseItems.length; ++i) {
            var item = root.spotifyBrowseItems[i]
            if (root.offlineEpisodeSupported(item) && (item.offline_state === "queued" || item.offline_state === "downloading"))
                active.push(item)
        }
        if (active.length === 0) return
        var start = root.podcastOfflinePollCursor % active.length
        var count = Math.min(8, active.length)
        for (var n = 0; n < count; ++n)
            root.podcastOfflineStatus(active[(start + n) % active.length])
        root.podcastOfflinePollCursor = (start + count) % active.length
    }
    Timer {
        id: podcastOfflinePollTimer
        interval: 2000
        repeat: true
        running: root.spotifyBrowseActive
        onTriggered: root.pollPodcastOfflineProgress()
    }
    Timer {
        id: podcastDeleteConfirmTimer
        interval: 4000
        repeat: false
        onTriggered: root.podcastDeleteConfirmID = ""
    }

    function contentBrowseEndpoint(target, poll, loadMore) {
        var endpoint = "/api/content/browse?provider=" + encodeURIComponent(target.provider || "")
                     + "&type=" + encodeURIComponent(target.type || "")
                     + "&id=" + encodeURIComponent(target.id || "")
                     + "&uri=" + encodeURIComponent(target.uri || "")
                     + "&path=" + encodeURIComponent(target.path || "")
                     + "&source=" + encodeURIComponent(target.source || "")
                     + "&sort_mode=" + encodeURIComponent(target.sort_mode || "")
        if (poll) endpoint += "&poll=1"
        if (loadMore) endpoint += "&load_more=1&known_count=" + encodeURIComponent(root.spotifyBrowseItems.length)
        return endpoint
    }
    // A large Music Assistant library takes a while the first time. Its answer
    // must not replace what the child has opened since.
    function staleBrowseAnswer(target) {
        if (target.type !== "album-tracks" && target.type !== "library") return false
        var top = root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1]
        return !top || top.type !== target.type || top.id !== target.id || top.provider !== target.provider
    }
    function fetchContentChildren(target, poll, loadMore) {
        spotifyBrowseLoading = !poll && !loadMore
        if (loadMore) spotifyBrowseLoadingMore = true
        if (!poll && !loadMore) spotifyBrowseError = ""
        requestJson("GET", root.contentBrowseEndpoint(target, !!poll, !!loadMore), null, function(data) {
            if (root.staleBrowseAnswer(target)) return
            var items = (data && data.items) || []
            if ((target.provider || "") === "collection")
                items = items.filter(function(item) { return root.itemAvailable(item) || root.providerLocked(item) })
            if (poll) {
                if (items.length > spotifyBrowseItems.length) spotifyBrowseItems = items
            } else if (loadMore) {
                // Appending a QML JS-array model may reset its view position.
                // Keep the child's place in a long series when a page arrives.
                var savedY = spotifyBrowseListView.contentY
                var savedX = spotifyBrowseCoverflowList.contentX
                spotifyBrowseItems = items
                Qt.callLater(function() {
                    spotifyBrowseListView.contentY = Math.max(0, Math.min(savedY,
                        Math.max(0, spotifyBrowseListView.contentHeight - spotifyBrowseListView.height)))
                    spotifyBrowseCoverflowList.contentX = Math.max(0, Math.min(savedX,
                        Math.max(0, spotifyBrowseCoverflowList.contentWidth - spotifyBrowseCoverflowList.width)))
                })
            } else {
                spotifyBrowseItems = items
                if (target.type === "album-tracks") {
                    Qt.callLater(function() {
                        var top = root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1]
                        if (!top || top.type !== target.type || top.id !== target.id) return
                        var idx = root.spotifyBrowseVisibleItems.findIndex(function(item) { return item.resume_here === true })
                        if (idx >= 0) spotifyBrowseListView.positionViewAtIndex(idx, ListView.Center)
                    })
                }
            }
            spotifyBrowseComplete = !(data && data.complete === false)
            spotifyBrowseIncompleteReason = (data && data.incomplete_reason) || ""
            spotifyBrowseTotal = (data && data.total) || items.length
            spotifyBrowseLoading = false
            spotifyBrowseLoadingMore = false
        }, function(status) {
            if (poll || root.staleBrowseAnswer(target)) return
            if (loadMore) {
                spotifyBrowseLoadingMore = false
                spotifyBrowseLoadMoreError = status === 429 ? "Spotify-Limit erreicht" : "Nachladen fehlgeschlagen"
                return
            }
            spotifyBrowseItems = []
            spotifyBrowseComplete = true
            spotifyBrowseLoading = false
            spotifyBrowseError = status === 429
                    ? root.trUi("spotify.rate_limited")
                    : root.trUi("common.contents_failed")
        }, root.contentBrowseTimeout(target))
    }
    // The server collects a whole Music Assistant library page by page and
    // answers after 20 seconds at the latest.
    function contentBrowseTimeout(target) {
        return target.provider === "music-assistant" && target.type === "library" ? 25000 : 0
    }
    // Compatibility wrapper for the existing navigation-history helpers. New
    // code passes ContentBrowseTarget directly to openContentBrowse().
    function fetchSpotifyChildren(providerType, providerID, provider, browsePath, providerURI, providerSource, sortMode) {
        var source = provider || "spotify"
        if (source === "nas") source = "nas-library"
        if (source === "local") source = "local-library"
        fetchContentChildren({provider: source, type: providerType, id: providerID,
                              path: browsePath || "", uri: providerURI || "", source: providerSource || "",
                              sort_mode: sortMode || ""}, false)
    }
    // Playlist status polls remain cache-only. Artists and Spotify shows have
    // an explicit 'Weitere laden' action; polling must never spend quota.
    function loadMoreSpotifyChildren() {
        if (spotifyBrowseStack.length === 0 || spotifyBrowseLoadingMore || spotifyBrowseComplete) return
        var top = spotifyBrowseStack[spotifyBrowseStack.length - 1]
        if ((top.provider || "spotify") !== "spotify" || (top.type !== "artist" && top.type !== "show")) return
        spotifyBrowseLoadMoreError = ""
        root.fetchContentChildren(top, false, true)
    }
    function pollSpotifyChildren() {
        if (spotifyBrowseStack.length === 0) { spotifyBrowseComplete = true; return }
        var top = spotifyBrowseStack[spotifyBrowseStack.length - 1]
        // Playlist polling only reads the cached result. The background
        // completion owns the paced API requests and deduplication.
        if ((top.provider || "spotify") !== "spotify") return
        root.fetchContentChildren(top, true)
    }
    Timer {
        id: spotifyBrowsePollTimer
        interval: root.spotifyBrowseStack.length > 0
                  && root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1].type === "playlist"
                  ? 20000 : 4000
        repeat: true
        running: root.spotifyBrowseActive && !root.spotifyBrowseComplete
                 && root.spotifyBrowseStack.length > 0
                 && root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1].type === "playlist"
        onTriggered: root.pollSpotifyChildren()
    }
    function activateHomeItem(mediaData, coverItem) {
        if (!mediaData) return
        if (root.providerLocked(mediaData)) { root.showMessage(root.providerLockedHint(mediaData), 9000); return }
        if (CoverLaunch.homeIsPlayable(mediaData))
            root.prepareCoverLaunch(coverItem, root.coverUrl(mediaData.cover || ""))
        if (mediaData.kind === "plugin-app") {
            for (var i=0;i<root.touchPlugins.length;i++)
                if (root.touchPlugins[i].id === mediaData.plugin_id) {
                    root.launchTouchPluginFromElsewhere(root.touchPlugins[i])
                    return
                }
            return
        }
        if (mediaData.kind === "tonstudio-app") {
            root.openTonstudio()
            return
        }
        if (mediaData.kind === "gallery-app") {
            root.openGallery()
            return
        }
        if (mediaData.browse_target) {
            root.openContentBrowse(mediaData.browse_target, mediaData.title || mediaData.display_name || mediaData.name || "", mediaData.display_mode || "")
            return
        }
        if (mediaData.playback_target) {
            root.playContentTarget(mediaData.playback_target)
            return
        }
        // Compatibility path for old backends during rolling updates.
        if (mediaData.collection_browse) root.openCollectionBrowse(mediaData.collection_browse.row_id, mediaData.title, mediaData.display_mode || "")
        else if (mediaData.resume_target) root.resumeMedia(mediaData.resume_target)
        else if (mediaData.audible_play_asin) root.audiblePlay(mediaData.audible_play_asin)
        else if (mediaData.audible_browse) root.openAudibleBrowse(mediaData.audible_browse.row_id, mediaData.title, mediaData.display_mode || "")
        else if (mediaData.external_browse) root.openExternalBrowse(mediaData.external_browse, mediaData.title, mediaData.display_mode || "")
        else if (mediaData.external_play) root.externalPlay(mediaData.external_play, mediaData.title, mediaData.cover || "")
        else if (mediaData.spotify_browse) root.openSpotifyBrowse(mediaData.spotify_browse.provider_type, mediaData.spotify_browse.provider_id, mediaData.title, "", mediaData.display_mode || "")
        else if (mediaData.podcast_browse) root.openPodcastBrowse(mediaData.podcast_browse.feed_url, mediaData.title, mediaData.display_mode || "")
        else if (mediaData.ard_sounds_browse) root.openARDSoundsBrowse(mediaData.ard_sounds_browse.show_ref, mediaData.title, mediaData.display_mode || "")
        else if (mediaData.nas_browse) root.openNASBrowse(mediaData.nas_browse.source_ref, mediaData.nas_browse.path || "", mediaData.title, mediaData.display_mode || "")
        else if (mediaData.local_browse) root.openLocalBrowse(mediaData.local_browse.path || "", mediaData.title, mediaData.display_mode || "")
        else if (mediaData.spotify_album_resolve) root.resolveHomeSpotifyAlbum(mediaData.spotify_album_resolve)
        else if (mediaData.spotify_play_uri) root.spotifyCommand({"action": "play", "uri": mediaData.spotify_play_uri})
        else if (mediaData.command && mediaData.command.action) root.command(mediaData.command)
    }
    function spotifyBrowseItemTapped(item, coverItem) {
        if (root.providerLocked(item)) { root.showMessage(root.providerLockedHint(item), 9000); return }
        if (CoverLaunch.browseIsPlayable(item))
            root.prepareCoverLaunch(coverItem, root.coverUrl(item.cover || ""))
        if (item && item.browse_target) {
            root.openContentBrowse(item.browse_target, item.display_name || item.name || "", item.display_mode || "")
            return
        }
        if (item && item.playback_target) {
            root.playContentTarget(item.playback_target)
            return
        }
        if (item && item.collection_item) {
            root.activateHomeItem(item, coverItem)
            return
        }
        // ROADMAP.md "Category Navigation": artists and Shows are browse
        // containers. Albums, playlists, tracks and episodes are directly
        // playable content -- tapping any of them starts
        // playback immediately, the same rule whether they were reached
        // from a top-level Home card (mediaTouch) or, as here, from
        // within an opened artist.
        //
        // §4 (Phase 11 round 3): spotifyBrowseStack is deliberately left
        // untouched here (it used to be cleared) so Back from the Player
        // this playback opens can restore this exact browse level --
        // spotifyBrowseLayer's own visible condition and contextBarActive
        // already stop showing the browse overlay the instant playerView
        // becomes true, so leaving the stack populated no longer hides
        // the Player behind it.
        if (item.provider_type === "ard-sounds-episode") {
            root.ardSoundsPlay(item.provider_id, item.show_ref || "")
            return
        }
        if (item.provider_type === "podcast-episode") {
            requestJson("POST", "/api/podcast/play", {"feed_url": item.feed_url, "episode_id": item.provider_id}, function(data) {
                if (data && data.status) root.playerState = data.status
                root.activeSource = "local"
                if (!root.playerView) { root.navPush(); root.playerView = true; root.playerQueueViewOpen = false }
            }, function() {
                root.cancelCoverLaunch()
                root.showMessage(root.trUi("podcast.play_failed"))
            })
            return
        }
        if (item.provider_type === "nas-folder") {
            root.openNASBrowse(item.provider_uri, item.provider_id, item.name)
            return
        }
        if (item.provider_type === "local-directory") {
            root.openLocalBrowse(item.provider_id, item.name)
            return
        }
        if (item.provider_type === "local-folder" && item.command) {
            root.command(item.command)
            return
        }
        if (item.provider_type === "audible-book") {
            root.audiblePlay(item.provider_id)
            return
        }
        if (item.external_provider) {
            var externalTarget = {
                provider: item.external_provider,
                media_type: item.provider_type,
                provider_id: item.provider_id,
                provider_uri: item.provider_uri || "",
                source: item.external_source || ""
            }
            if (item.capabilities && item.capabilities.can_browse)
                root.openExternalBrowse(externalTarget, item.name, "")
            else
                root.externalPlay(externalTarget, item.name, item.cover || "")
            return
        }
        if (item.provider_type === "artist" || item.provider_type === "show") {
            root.openSpotifyBrowse(item.provider_type, item.provider_id, item.name, item.provider_uri)
            return
        }
        if (item.resolve_key) {
            // An album derived from the artist's listing that has no ID yet:
            // the backend looks the ID up once (or falls back to playing the
            // artist from this album's first track), see album-target.
            var artistFrame = spotifyBrowseStack.length > 0 ? spotifyBrowseStack[spotifyBrowseStack.length - 1] : null
            if (!artistFrame || artistFrame.type !== "artist") return
            requestJson("POST", "/api/spotify/content/artist/" + artistFrame.id + "/album-target", {"key": item.resolve_key}, function(target) {
                root.spotifyCommand({"action": "play", "uri": target.uri, "skip_to_uri": target.skip_to_uri || ""})
            }, function(status) {
                root.cancelCoverLaunch()
                showMessage(status === 429 ? root.trUi("spotify.rate_limited") : root.trUi("spotify.album_failed"))
            })
            return
        }
        var contextURI = item.provider_uri
        var skipTo = ""
        if (item.provider_type === "track" || item.provider_type === "episode") {
            var parent = spotifyBrowseStack.length > 0 ? spotifyBrowseStack[spotifyBrowseStack.length - 1] : null
            contextURI = parent && parent.uri ? parent.uri : item.provider_uri
            skipTo = contextURI === item.provider_uri ? "" : item.provider_uri
        }
        root.spotifyCommand({"action": "play", "uri": contextURI, "skip_to_uri": skipTo})
    }

    // Mirrors internal/server/labels.go's resolveLabel exactly -- the one
    // authoritative label-resolution order, shared (conceptually; QML
    // cannot call Go code directly) with TTS registration and admin
    // RFID-binding display so they never silently disagree. Lookup order:
    // the configured box language (root.boxLanguage, from GET /api/info,
    // see refreshInfo) -> its base subtag (e.g. "en" for "en-US") -> "de"
    // -> "en" (the original de/en compatibility fallback, kept so labels
    // stored before this box had a language configured still resolve the
    // same way) -> any remaining stored label, sorted by language key so
    // this never depends on JS object key iteration order -> fallback.
    // German is never hardcoded as the primary language; a box configured
    // for "en" or "fr" resolves to that language first whenever a matching
    // label exists. If server.go's resolveLabel ever changes, update this
    // to match -- see labels_test.go for the authoritative test cases.
    function localized(labels, fallback) {
        if (!labels) return fallback || ""
        var lang = String(root.boxLanguage || "").toLowerCase().trim()
        if (lang && labels[lang]) return labels[lang]
        var base = lang.split("-")[0]
        if (base && base !== lang && labels[base]) return labels[base]
        if (labels.de) return labels.de
        if (labels.en) return labels.en
        var keys = Object.keys(labels).sort()
        for (var i = 0; i < keys.length; ++i) {
            if (labels[keys[i]]) return labels[keys[i]]
        }
        return fallback || ""
    }

    // itemAvailable: may this item be offered right now? "requires" is set
    // by the backend (internal/server/availability.go); items from an older
    // backend without it keep the previous network-only rule.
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

    // Keep cached Spotify/Audible/TIDAL covers while login finishes; only lock taps.
    function providerLocked(item) {
        return !!item && ((item.tile_quota_id && root.lockedTileIDs.indexOf(item.tile_quota_id)>=0) || ((item.requires === "spotify" || item.requires === "audible" || item.requires === "tidal") && !root.itemAvailable(item)))
    }
    // A tap on a greyed-out cover says why it is locked instead of doing nothing.
    function providerLockedHint(item) {
        if (item && item.tile_quota_id && root.lockedTileIDs.indexOf(item.tile_quota_id)>=0) return root.trUi("parental.tile_limit")
        if (!root.internetOnline) return root.trUi("network.streaming_offline")
        if (item && item.requires === "tidal") return root.trUi("provider.unavailable")
        if (item && item.requires === "spotify") return root.trUi("spotify.not_ready")
        return root.trUi("audible.syncing")
    }
    function mediaSubtitle(item) {
        if (!item) return ""
        if (item.subtitle && String(item.subtitle).indexOf("music-assistant-") !== 0) return item.subtitle
        var kind = String(item.subtitle || item.kind || "")
        var maTypes = {"music-assistant-artist": root.trUi("media.artist"),
                       "music-assistant-album": "Album",
                       "music-assistant-playlist": root.trUi("media.playlist"),
                       "music-assistant-track": root.trUi("media.track"),
                       "music-assistant-radio": "Radio",
                       "music-assistant-audiobook": root.trUi("media.audiobook"),
                       "music-assistant-podcast": "Podcast"}
        if (kind.indexOf("music-assistant-") === 0) return maTypes[kind] || "Music Assistant"
        return kind
    }
    function categoryItems(category) {
        var result = []
        var rows = category && category.rows ? category.rows : []
        for (var rowIndex = 0; rowIndex < rows.length; ++rowIndex) {
            var items = rows[rowIndex].items || []
            for (var itemIndex = 0; itemIndex < items.length; ++itemIndex) {
                if (root.itemAvailable(items[itemIndex]) || root.providerLocked(items[itemIndex])) result.push(items[itemIndex])
            }
        }
        return result
    }

    function refreshHomeVisibleCategories(contentChanged) {
        var next = CommunityHome.mergeCategories(root.categories, root.pluginHomeCategories(), root.communityCategoryTargets, root.communityAppTargets)
        next = CommunityHome.orderCategories(next, root.categories, root.homeCategoryOrder)
        next = next.filter(function(c) { return root.categoryItems(c).length > 0 })
        var IDs = next.map(function(c) { return String(c.id || "") }).join("|") +
            "|"+root.touchPlugins.map(function(p){return p.id+":"+p.category}).join(",")
        // Transient Spotify/network status changes must not replace an
        // equivalent ListView model, or a user's scroll position gets lost.
        if (!contentChanged && IDs === root.homeVisibleCategoryIDs) return
        var priorY = homeListView.contentY
        var preserveY = homeListView.count > 0 && priorY > 0
        root.homeVisibleCategoryIDs = IDs
        root.homeVisibleCategories = next
        if (preserveY) {
            // Even real admin edits may replace the model. Restore the
            // viewport after Qt Quick recalculates delegate geometry.
            Qt.callLater(function() {
                if (homeListView.count === 0) return
                var maxY = Math.max(0, homeListView.contentHeight - homeListView.height + homeListView.bottomMargin)
                homeListView.contentY = Math.min(priorY, maxY)
            })
        }
    }

    function signalLevel(percent) {
        var value = Math.max(0, Math.min(100, Number(percent || 0)))
        return value >= 75 ? 4 : (value >= 50 ? 3 : (value >= 25 ? 2 : (value > 0 ? 1 : 0)))
    }

    function signalColor(percent) {
        var level = signalLevel(percent)
        return level >= 3 ? root.successColor : (level === 2 ? root.warningColor : root.errorColor)
    }

    function batteryColor(percent) {
        var value = Math.max(0, Math.min(100, Number(percent || 0)))
        if (value <= 10) return "#ef4b5f"
        if (value <= 30) return "#f39a4a"
        if (value <= 60) return "#f2cf4a"
        return "#69c76f"
    }

    function batteryMood(percent) {
        var value = Math.max(0, Math.min(100, Number(percent || 0)))
        if (value <= 10) return "sad"
        if (value <= 30) return "uneasy"
        if (value <= 60) return "neutral"
        return "happy"
    }

    // batteryKnown/-Percent/-Charging/-ExternalOnly turn the raw MuPiHAT
    // telemetry (mupihatStatus, from GET /api/mupihat/status) into the
    // distinct UI states docs/mupihat.md requires: charging, external power
    // present but not charging (e.g. battery full), battery-only operation,
    // and unknown (no MuPiHAT reachable / no battery present) -- never a
    // fabricated percentage when the backend didn't report one.
    function batteryKnown() {
        return root.mupihatStatus.hardware_available === true
            && root.mupihatStatus.battery_present === true
            && root.mupihatStatus.battery_percent !== null
            && root.mupihatStatus.battery_percent !== undefined
    }

    function batteryPercentValue() {
        return root.batteryKnown() ? Number(root.mupihatStatus.battery_percent) : 0
    }

    function batteryIsCharging() {
        return root.batteryKnown() && root.mupihatStatus.charging === true
    }

    function batteryExternalOnly() {
        return root.batteryKnown() && !root.batteryIsCharging() && root.mupihatStatus.external_power === true
    }

    // Full-screen, child-readable low-battery state. The entry threshold
    // comes from Admin > Hardware > MuPiHAT; external power clears it
    // immediately and a small +2% hysteresis prevents flicker.
    function updateCriticalBatteryScreen() {
        if (!root.batteryKnown()) {
            root.criticalBatteryScreenVisible = false
            return
        }
        if (root.mupihatStatus.external_power === true || root.batteryIsCharging()) {
            root.criticalBatteryScreenVisible = false
            return
        }
        var percent = root.batteryPercentValue()
        if (!root.criticalBatteryScreenVisible && percent <= root.criticalBatteryPercent)
            root.criticalBatteryScreenVisible = true
        else if (root.criticalBatteryScreenVisible && percent > root.criticalBatteryRecoverPercent)
            root.criticalBatteryScreenVisible = false
    }

    // batteryLevelSpeechText builds the natural-German sentence spoken on a
    // battery-icon tap (see batteryTouch above), e.g. "Der Akku ist zu
    // fünfzig Prozent geladen." Charging/external-power/unknown get their
    // own honest phrasing rather than a possibly-stale percentage.
    function batteryLevelSpeechText() {
        if (!root.batteryKnown()) return root.trUi("status.battery_unknown")
        var percent = Math.round(root.batteryPercentValue())
        var base = root.trUi("status.battery_prefix") + percent + root.trUi("status.battery_suffix")
        if (root.batteryIsCharging()) return base + root.trUi("status.battery_charging")
        if (root.batteryExternalOnly()) return base + root.trUi("status.battery_external")
        return base
    }

    // timeSpeechText builds the natural-German time sentence spoken on a
    // clock tap (see clockTouch above), never digit-by-digit: "20:00" ->
    // "Es ist zwanzig Uhr.", "08:05" -> "Es ist acht Uhr und fünf Minuten.".
    // The displayed clockText stays 24h -- only the spoken phrasing differs.
    function timeSpeechText() {
        var now = new Date()
        var hour = now.getHours()
        var minute = now.getMinutes()
        if (root.boxLanguage !== "de") return "It is " + hour + ":" + String(minute).padStart(2, "0") + "."
        if (minute === 0) return "Es ist " + hour + " Uhr."
        return "Es ist " + hour + " Uhr und " + minute + " Minute" + (minute === 1 ? "" : "n") + "."
    }

    // wifiStatusSpeechText builds the natural-German sentence spoken on a
    // short tap of the Wi-Fi icon (ROADMAP.md §15.9). wifiStatus (from
    // GET /api/system, see refreshSystem) currently carries connected/
    // quality_percent/interface but not the connected SSID -- speaking a
    // name here would require a connectivity refactor out of scope for
    // this phase (documented in ROADMAP.md §15.9), so this honestly
    // speaks signal quality instead of fabricating a network name.
    function wifiStatusSpeechText() {
        if (root.networkStatus.connected && root.networkStatus.type === "ethernet") return root.trUi("status.lan_connected")
        if (!root.wifiStatus.connected) return root.trUi("status.wifi_disconnected")
        var percent = Math.round(Number(root.wifiStatus.quality_percent || 0))
        return root.trUi("status.wifi_signal") + percent + root.trUi("status.percent_word")
    }

    function validBluetoothBattery(percent) {
        return typeof percent === "number" && isFinite(percent) && percent >= 0 && percent <= 100
    }

    function bluetoothBatteryColor(percent) {
        if (percent <= 15) return "#F06B6B"
        if (percent <= 40) return "#F5C05A"
        return root.statusAccentColor
    }

    function bluetoothConnected() {
        return root.bluetoothEnabled && root.bluetoothConnectedNames.length > 0
    }

    function bluetoothStatusSpeechText() {
        if (!root.bluetoothEnabled) return root.trUi("bluetooth.off")
        if (!root.bluetoothConnected()) return root.trUi("status.bluetooth_disconnected")
        if (root.bluetoothConnectedNames.length === 1)
            return root.trUi("status.bt_connected_with") + root.bluetoothConnectedNames[0] + "."
        var names = root.bluetoothConnectedNames.slice(0)
        var last = names.pop()
        return root.trUi("status.bt_connected_with") + names.join(", ") + root.trUi("status.bt_and") + last + "."
    }

    function refreshBluetoothStatus() {
        if (!root.bluetoothEnabled || root.bluetoothStatusRequestRunning) return
        root.bluetoothStatusRequestRunning = true
        requestJson("GET", "/api/connectivity/bluetooth", null, function(data) {
            var names = []
            var seen = {}
            var battery = null
            var devices = data && data.devices ? data.devices : []
            for (var i = 0; i < devices.length; ++i) {
                var device = devices[i]
                if (!device || !device.connected) continue
                if (device.audio_sink && root.validBluetoothBattery(device.battery_percent)) {
                    // A selected route takes precedence if more than one
                    // audio device is connected; otherwise show the first.
                    var preferred = false
                    for (var j = 0; j < root.outputTargets.length; ++j) {
                        var target = root.outputTargets[j]
                        if (target && target.active && String(target.id || "").toUpperCase()
                                === "BLUETOOTH:" + String(device.address || "").toUpperCase()) {
                            preferred = true
                            break
                        }
                    }
                    if (battery === null || preferred) battery = device.battery_percent
                }
                var name = String(device.name || device.address || "").trim()
                if (name === "" || seen[name]) continue
                seen[name] = true
                names.push(name)
            }
            if (!root.samePollPayload(names, root.bluetoothConnectedNames)) root.bluetoothConnectedNames = names
            if (root.bluetoothHeadphoneBattery !== battery) root.bluetoothHeadphoneBattery = battery
            root.bluetoothStatusRequestRunning = false
        }, function() {
            root.bluetoothHeadphoneBattery = null
            root.bluetoothConnectedNames = []
            root.bluetoothStatusRequestRunning = false
        })
    }

    function outputKindBadge(kind) {
        if (kind === "local") return "BOX"
        if (kind === "headphones") return "HP"
        if (kind === "bluetooth") return "BT"
        if (kind === "alexa") return "A"
        if (kind === "sonos") return "S"
        if (kind === "music-assistant") return "MA"
        return "OUT"
    }

    function childOutputTargets(targets) {
        var result = []
        var items = targets || []
        for (var i = 0; i < items.length; ++i) {
            var item = items[i]
            if (item && (item.active || (item.available && item.selectable))) result.push(item)
        }
        return result
    }

    function childBluetoothDevices(devices) {
        // Match the Admin Bluetooth discovery semantics: newly discovered
        // devices often do not expose their final Audio Sink UUID until they
        // have been paired, so filtering on audio_sink here makes legitimate
        // speakers/headphones disappear from the child's scan results. The
        // pairing page therefore shows every device BlueZ discovers; only the
        // separate output-target picker filters down to real audio sinks.
        return (devices || []).slice(0)
    }

    function openOutputPanel() {
        if (root.parentalControlEnabled && root.parentalBlockOutputSelection) {
            root.showMessage(root.trUi("parental.output_locked"))
            return
        }
        root.wifiPanelVisible = false
        root.bluetoothPanelVisible = false
        root.outputPanelVisible = true
        root.refreshOutputTargets()
    }

    function refreshOutputTargets() {
        if (root.outputTargetsBusy) return
        root.outputTargetsBusy = true
        requestJson("GET", "/api/output-targets", null, function(data) {
            root.outputTargets = root.childOutputTargets(data && data.targets ? data.targets : [])
            root.outputTargetsBusy = false
        }, function() {
            root.outputTargetsBusy = false
            root.showMessage(root.trUi("output.load_failed"))
        })
    }

    function selectOutputTarget(target) {
        if (!target || !target.selectable || root.outputTargetsBusy) return
        root.outputTargetsBusy = true
        requestJson("POST", "/api/output-targets/select", {"target_id": target.id}, function(data) {
            root.outputTargets = root.childOutputTargets(data && data.targets ? data.targets : [])
            root.outputTargetsBusy = false
            root.outputPanelVisible = false
            root.refreshBluetoothStatus()
            root.showMessage(root.trUi("output.playback") + String(target.kind === "headphones" ? root.trUi("output.headphones") : (target.name || root.trUi("output.device"))))
        }, function(status, xhr) {
            root.outputTargetsBusy = false
            var cause = ""
            try { cause = String(JSON.parse(xhr.responseText).error || "") } catch (e) {}
            if (cause.indexOf("not powered") >= 0 || cause.indexOf("rfkill") >= 0 || cause.indexOf("hardware blocked") >= 0)
                root.showMessage(root.trUi("bluetooth.adapter_blocked"), 11000)
            else
                root.showMessage(root.trUi("output.switch_failed") + (cause ? ": " + cause.substring(0, 115) : ""), 9000)
        }, 65000)
    }

    function sortBluetoothDevices(devices) {
        var copy = (devices || []).slice(0)
        copy.sort(function(a, b) {
            if (!!a.connected !== !!b.connected) return a.connected ? -1 : 1
            if (!!a.paired !== !!b.paired) return a.paired ? -1 : 1
            return String(a.name || a.address || "").toLowerCase().localeCompare(String(b.name || b.address || "").toLowerCase())
        })
        return copy
    }

    function openBluetoothPanel() {
        if (!root.bluetoothEnabled) {
            root.showMessage(root.trUi("bluetooth.off"))
            return
        }
        root.wifiPanelVisible = false
        root.outputPanelVisible = false
        root.bluetoothPanelVisible = true
        root.loadKnownBluetoothDevices(true)
    }

    function loadKnownBluetoothDevices(startScan) {
        if (root.bluetoothPanelBusy) return
        root.bluetoothPanelBusy = true
        requestJson("GET", "/api/connectivity/bluetooth", null, function(data) {
            root.bluetoothDevices = root.sortBluetoothDevices(root.childBluetoothDevices(data && data.devices ? data.devices : []))
            root.bluetoothPanelBusy = false
            if (startScan) root.scanBluetoothDevices()
        }, function() {
            root.bluetoothPanelBusy = false
            if (startScan) root.scanBluetoothDevices()
        })
    }

    function scanBluetoothDevices() {
        if (root.bluetoothPanelBusy || !root.bluetoothEnabled) return
        root.bluetoothPanelBusy = true
        requestJson("GET", "/api/connectivity/bluetooth?scan=1", null, function(data) {
            root.bluetoothDevices = root.sortBluetoothDevices(root.childBluetoothDevices(data && data.devices ? data.devices : []))
            root.bluetoothPanelBusy = false
            root.refreshBluetoothStatus()
        }, function(status, xhr) {
            root.bluetoothPanelBusy = false
            var explanation = ""
            if (xhr && xhr.responseText) {
                try { explanation = JSON.parse(xhr.responseText).error || "" }
                catch (error) { }
            }
            root.showMessage(explanation || root.trUi("bluetooth.scan_failed"))
        }, 22000)
    }

    function bluetoothPanelAction(device) {
        if (!device) return ""
        if (device.connected) return "disconnect"
        if (device.paired) return "connect"
        return "pair"
    }

    function bluetoothPanelActionLabel(device) {
        var action = root.bluetoothPanelAction(device)
        if (action === "disconnect") return "Trennen"
        if (action === "connect") return root.trUi("common.connect")
        return "Koppeln"
    }

    function runBluetoothPanelAction(device) {
        if (!device || root.bluetoothPanelBusy) return
        root.bluetoothPanelBusy = true
        var action = root.bluetoothPanelAction(device)
        requestJson("POST", "/api/connectivity/bluetooth/command", {"action": action, "address": device.address}, function() {
            root.bluetoothPanelBusy = false
            root.loadKnownBluetoothDevices(false)
            root.refreshBluetoothStatus()
            root.refreshOutputTargets()
        }, function() {
            root.bluetoothPanelBusy = false
            root.showMessage(root.trUi("bluetooth.prefix") + root.bluetoothPanelActionLabel(device) + root.trUi("common.failed_suffix"))
        }, 26000)
    }

    function wifiSecurityRequired(security) {
        var value = String(security || "").toLowerCase()
        return value !== "" && value !== "--" && value !== "open" && value !== "offen"
    }

    function loadCommunityTheme(id) {
        if (!id || id.indexOf(".") === -1) {
            communityThemeID = ""
            communityThemeRequested = ""
            return
        }
        if (communityThemeID === id || communityThemeRequested === id)
            return
        communityThemeRequested = id
        requestJson("GET", "/api/themes/" + encodeURIComponent(id), null, function(data) {
            if (root.communityThemeRequested !== id) return
            root.communityThemeRequested = ""
            if (root.themeName !== id || !data || !data.tokens || !data.extends) return
            const prefix = root.apiBase + "/api/themes/" + encodeURIComponent(id) + "/assets/"
            const night = data.night
            root.communityNight = night ? Object.assign({}, night, {
                assets: ThemeDefs.assetUrls(prefix, night.assets)
            }) : null
            root.communityThemeBase = data.extends
            root.communityThemeTokens = data.tokens
            root.communityThemeAssets = ThemeDefs.assetUrls(prefix, data.assets)
            root.communityThemeDecorations = data.decorations || []
            root.communityThemeIcons = data.icons || ({})
            root.communityThemeVisuals = data.visuals || ({})
            root.communityThemeColorAlphas = data.colorAlphas || ({})
            root.communityThemeID = id
        }, function() {
            if (root.communityThemeRequested === id)
                root.communityThemeRequested = ""
        }, 8000)
    }

    // All editable surface styles originate in strict host-validated JSON.
    // Never evaluate QML/JS/CSS supplied by a package.
    function visualStyle(slot) {
        if (root.communityThemeID !== root.themeName || !root.communityThemeVisuals)
            return ({})
        return root.communityThemeVisuals[slot] || ({})
    }
    function visualValue(slot, propertyName, fallback) {
        var v = root.visualStyle(slot)[propertyName]
        return v === undefined ? fallback : v
    }
    function visualFill(color, slot) {
        var a = root.visualValue(slot, "opacity", 1)
        return Qt.rgba(color.r, color.g, color.b, color.a * a)
    }
    function visualCorner(slot, corner, fallback) {
        return root.visualValue(slot, corner, fallback)
    }
    function visualBorderColor(slot, fallback) {
        var spec = root.visualStyle(slot)
        var c = spec.borderColor || fallback
        if (spec.borderOpacity === undefined) return c
        var alpha = spec.borderOpacity
        if (typeof c === "string" && /^#[0-9a-fA-F]{6}$/.test(c)) {
            return Qt.rgba(parseInt(c.substring(1, 3), 16) / 255,
                           parseInt(c.substring(3, 5), 16) / 255,
                           parseInt(c.substring(5, 7), 16) / 255, alpha)
        }
        // Fallback is normally a native QColor from a status/card palette.
        if (c && c.r !== undefined)
            return Qt.rgba(c.r, c.g, c.b, c.a * alpha)
        return c
    }
    function visualBorderWidth(slot, fallback) {
        return root.visualValue(slot, "borderWidth", fallback)
    }

    function themeIconURL(slot) {
        if (!root.communityThemeID || root.communityThemeID !== root.themeName ||
            !root.communityThemeIcons || !root.communityThemeIcons[slot])
            return ""
        return root.apiBase + "/api/themes/" + encodeURIComponent(root.communityThemeID) +
               "/assets/" + root.communityThemeIcons[slot]
    }

    function resolvedThemeBackgroundUrl() {
        if (!root.themeDef || root.themeDef.backgroundImage === undefined) return ""
        var value = String(root.themeDef.backgroundImage || "").trim()
        if (value === "") return ""
        // ThemeDefs.js stores portable relative paths. Resolve them explicitly
        // against this QML document before assigning Image.source; otherwise
        // Qt can treat a URL string originating in imported JS as relative to
        // the process working directory and silently lose the theme artwork.
        if (value.indexOf(root.apiBase + "/api/themes/") === 0) return value
        return Qt.resolvedUrl(value)
    }

    // WebEngine may composite an opaque black surface even when QtQuick
    // requests transparency. Supply the same selected wallpaper URL to its
    // trusted local runner so HTML games paint it inside the browser too.
    // Never pass local file:// paths to the untrusted plugin document.
    function pluginWallpaperURL() {
        if (root.appBackgroundSource === "custom")
            return root.apiBase + "/api/background/custom?r=" + encodeURIComponent(root.appBackgroundRevision)
        if (root.appBackgroundSource === "library" && root.appBackgroundID !== "")
            return root.apiBase + "/api/background/" + encodeURIComponent(root.appBackgroundID)
        if (root.appBackgroundSource === "theme" && root.communityThemeID === root.themeName
                && root.activeThemeAssets.background) {
            var imagePath = String(root.activeThemeAssets.background)
            return imagePath.replace(root.apiBase, "")
        }
        if (root.appBackgroundSource === "theme" && root.themeDef && root.themeDef.backgroundImage) {
            var imagePath = String(root.themeDef.backgroundImage)
            var imageName = imagePath.substring(imagePath.lastIndexOf("/") + 1)
            if (/^[a-z0-9-]+\.(png|jpe?g)$/.test(imageName))
                return root.apiBase + "/api/background/theme/" + encodeURIComponent(imageName)
        }
        return ""
    }

    function coverUrl(path) {
        return CoverUrl.resolve(apiBase, path)
    }
    function mediaCoverFallback(mediaData) {
        if (mediaData && mediaData.kind === "plugin-app") {
            if (mediaData.cover_fallback) return root.coverUrl(mediaData.cover_fallback)
            var covers = {
                creative:"/community-creative-cover.jpg",
                learning:"/community-learning-cover.jpg",
                tools:"/community-tools-cover.jpg",
                other:"/community-other-cover.jpg"
            }
            return root.coverUrl(covers[mediaData.plugin_category] || covers.other)
        }
        if (mediaData && mediaData.kind === "piano-app")
            return root.coverUrl("/piano-cover.png")
        if (mediaData && mediaData.kind === "games-app")
            return root.coverUrl("/games-cover.png")
        if (mediaData && mediaData.kind === "coloring-book-app")
            return root.coverUrl("/coloring-book-cover.png")
        if (mediaData && mediaData.kind === "gallery-app")
            return root.coverUrl("/admin/icons/providers/gallery.png")
        return root.coverPlaceholderSource
    }

    function currentTrack() {
        var queue = playerState.queue || []
        var index = Number(playerState.index || 0)
        return index >= 0 && index < queue.length ? queue[index] : null
    }

    function formatTime(seconds) {
        var value = Math.max(0, Math.floor(Number(seconds || 0)))
        return Math.floor(value / 60) + ":" + String(value % 60).padStart(2, "0")
    }

    function parentalDurationText(seconds) {
        var total = Math.max(0, Math.floor(Number(seconds || 0) / 60))
        var hours = Math.floor(total / 60)
        var minutes = total % 60
        return hours > 0 ? hours + " h " + minutes + " min" : total + " min"
    }

    function parentalLockTitle() {
        var quiet = parentalReason === "quiet_now" || parentalReason === "quiet_window"
        var own = parentalReason === "daily_limit" ? extras.limit_title : quiet ? extras.quiet_title : ""
        if (own) return own
        if (parentalReason === "daily_limit") return root.trUi("parental.time_expired")
        if (parentalReason === "sleep_timer") return root.trUi("parental.bedtime")
        if (parentalReason === "quiet_now") return root.trUi("parental.quiet_time")
        if (parentalReason === "quiet_window")
            return parentalActiveQuietWindow !== "" ? parentalActiveQuietWindow : root.trUi("parental.quiet_time")
        return root.trUi("parental.break")
    }

    function parentalLockMessage() {
        var quiet = parentalReason === "quiet_now" || parentalReason === "quiet_window"
        var own = parentalReason === "daily_limit" ? extras.limit_text : quiet ? extras.quiet_text : ""
        if (own) return own
        if (parentalReason === "daily_limit") return root.trUi("parental.limit_reached")
        if (parentalReason === "sleep_timer") return root.trUi("parental.sleep_finished")
        if (parentalReason === "quiet_now") return root.trUi("parental.paused")
        if (parentalReason === "quiet_window") return root.trUi("parental.quiet_paused")
        return root.trUi("parental.allowed_from") + parentalAllowedStart + " – " + parentalAllowedEnd
    }

    function parentalNextText() {
        var sleepRelease = parentalReason === "sleep_timer" && parentalSleepReleaseAt !== ""
        var deadline = sleepRelease ? parentalSleepReleaseAt : parentalNextChange
        if (!deadline) return ""
        var next = new Date(deadline)
        if (isNaN(next.getTime())) return ""
        var hh = String(next.getHours()).padStart(2, "0")
        var mm = String(next.getMinutes()).padStart(2, "0")
        if (sleepRelease) {
            return (root.trUi("parental.sleep_lock_ends")) + Qt.formatDateTime(next, "ddd dd.MM. HH:mm")
        }
        return root.trUi("parental.available_at") + hh + ":" + mm
    }

    function showMessage(message, durationMs) {
        transientMessage = message || ""
        var requested = Number(durationMs || 6000)
        messageTimer.interval = Math.max(2000, Math.min(30000, requested))
        messageTimer.restart()
    }

    // The active network can be wired or wireless. Keep the Wi-Fi field as
    // a compatibility fallback for older backend versions.
    function activeNetworkIPv4() {
        var ip = String(root.networkStatus.ipv4 || "").trim()
        return ip !== "" ? ip : String(root.wifiStatus.ipv4 || "").trim()
    }

    function networkConnectionDescription() {
        var ip = root.activeNetworkIPv4()
        if (ip === "") return root.trUi("status.no_network")
        var network = root.networkStatus || {}
        var kind = network.type === "ethernet" ? "LAN" : "WLAN"
        var iface = String(network.interface || root.wifiStatus.interface || "")
        return kind + root.trUi("status.network_connected") + (iface !== "" ? " (" + iface + ")" : "") + " · IP: " + ip
    }

    function adminPageUrl() {
        var ip = root.activeNetworkIPv4()
        return ip === "" ? "" : "http://" + ip + ":8090/"
    }

    function adminQRCodeUrl() {
        var ip = root.activeNetworkIPv4()
        return ip === "" ? "" : root.apiBase + "/api/admin-link-qr?host=" + encodeURIComponent(ip)
    }

    function openWifiPanel() {
        wifiError = ""
        wifiPanelVisible = true
        wifiLiveKnown = false
        wifiLiveSSID = ""
        wifiSelectedSSID = ""
        wifiNetworks = []
        wifiSavedSSIDs = []
        wifiSelectedSaved = false
        wifiChangePassword = false
        wifiSelectedSecurity = ""
        wifiSelectedInterface = ""
        wifiPassword = ""
        scanWifiNetworks()
    }

    function scanWifiNetworks() {
        if (wifiBusy) return
        wifiError = ""
        wifiBusy = true
        wifiScanEpoch++
        // A real wpa_supplicant scan can legitimately take longer than the
        // generic 8 s API timeout, especially with dual-band USB adapters.
        // The backend resolves the currently selected/preferred adapter
        // (e.g. wlan1) and returns it together with the scan result.
        requestJson("GET", "/api/connectivity/wifi?interface=auto", null, function(data) {
            wifiNetworks = data && data.networks ? data.networks : []
            wifiSavedSSIDs = data && data.saved_ssids ? data.saved_ssids : []
            wifiScannedInterface = String(data && data.interface || "")
            // Never reuse a selection from a different adapter after a rescan.
            if (wifiSelectedInterface !== wifiScannedInterface ||
                    !wifiNetworks.some(function(n) { return n.ssid === wifiSelectedSSID })) {
                wifiSelectedSSID = ""
                wifiSelectedInterface = ""
                wifiSelectedSecurity = ""
                wifiPassword = ""
                wifiChangePassword = false
            }
            wifiSelectedSaved = wifiSavedSSIDs.indexOf(wifiSelectedSSID) >= 0
            wifiLiveKnown = false
            wifiLiveSSID = ""
            wifiBusy = false
            refreshWifiAssociation()
        }, function() {
            wifiBusy = false
            wifiError = root.trUi("wifi.scan_unavailable")
        }, 35000)
    }

    // Rescan in the background: no busy state, no error, and the list keeps
    // its scroll position. The result is dropped when the user has started
    // something else in the meantime.
    function refreshWifiNetworks(list) {
        function idle() {
            return root.wifiPanelVisible && !root.wifiBusy && root.wifiSelectedSSID === "" && !list.moving
        }
        if (root.wifiQuietScanPending || !idle()) return
        var epoch = root.wifiScanEpoch
        root.wifiQuietScanPending = true
        root.requestJson("GET", "/api/connectivity/wifi?interface=auto", null, function(data) {
            root.wifiQuietScanPending = false
            var networks = data && data.networks ? data.networks : []
            // An empty answer right after a full list is a failed scan.
            if (epoch !== root.wifiScanEpoch || !idle() || networks.length === 0) return
            root.wifiSavedSSIDs = data.saved_ssids ? data.saved_ssids : []
            root.wifiScannedInterface = String(data.interface || "")
            root.replaceWifiNetworks(list, networks)
        }, function() {
            root.wifiQuietScanPending = false
        }, 35000)
    }

    // A new model moves a ListView back to its top.
    function replaceWifiNetworks(list, networks) {
        var top = list.contentY
        root.wifiNetworks = networks
        list.forceLayout()
        list.contentY = Math.max(0, Math.min(top, list.contentHeight - list.height))
    }

    // Keep the connection marker live without triggering another radio scan.
    function refreshWifiAssociation() {
        if (!wifiPanelVisible || wifiBusy || wifiStatusPending || wifiScannedInterface === "") return
        var iface = wifiScannedInterface
        var epoch = wifiScanEpoch
        wifiStatusPending = true
        requestJson("GET", "/api/connectivity/wifi/status?interface=" + encodeURIComponent(iface), null, function(data) {
            wifiStatusPending = false
            if (!wifiPanelVisible || wifiBusy || epoch !== wifiScanEpoch || iface !== wifiScannedInterface) return
            wifiLiveKnown = true
            wifiLiveSSID = data && data.connected && data.interface === iface ? String(data.ssid || "") : ""
        }, function() {
            wifiStatusPending = false
            if (!wifiPanelVisible || wifiBusy || epoch !== wifiScanEpoch || iface !== wifiScannedInterface) return
            wifiLiveKnown = true
            wifiLiveSSID = ""
        }, 4500)
    }

    function wifiNetworkConnected(network) {
        if (!root.wifiLiveKnown) return !!network.connected
        return root.wifiLiveSSID !== "" && network.ssid === root.wifiLiveSSID
                && (!network.interface || network.interface === root.wifiScannedInterface)
    }

    function openWifiKeyboard() {
        wifiPasswordInput.forceActiveFocus()
        mupiKeyboard.target = wifiPasswordInput
    }

    function connectSelectedWifi() {
        if (wifiBusy || wifiSelectedSSID === "") return
        var secure = wifiSecurityRequired(wifiSelectedSecurity)
        if (!wifiUseSaved && secure && wifiPassword.length < 8) { wifiError = root.trUi("wifi.password_length"); return }
        wifiError = ""
        mupiKeyboard.target = null
        wifiBusy = true
        requestJson("POST", "/api/connectivity/wifi/connect", {"ssid": wifiSelectedSSID, "password": wifiUseSaved ? "" : wifiPassword, "use_saved": wifiUseSaved, "interface": wifiSelectedInterface}, function(data) {
            wifiBusy = false
            if (!data || !data.connected) { wifiError = root.trUi("wifi.connection_failed"); return }
            wifiPassword = ""
            wifiPanelVisible = false
            mupiKeyboard.target = null
            showMessage(root.trUi("wifi.connection_confirmed"))
            refreshSystem()
        }, function(status, xhr) {
            wifiBusy = false
            var code = ""
            try { code = JSON.parse(xhr.responseText).code } catch (error) {}
            wifiError = root.trUi(code === "wifi_wrong_key" ? "wifi.wrong_key" : "wifi.connection_failed")
        }, 85000)
    }

    // requestTimeoutMs bounds every requestJson() call: without it, a
    // backend that accepts the connection but never responds (a hung NAS/
    // USB-backed handler, a dead WLAN link that still holds the TCP
    // connection open) never reaches XMLHttpRequest.DONE, so
    // onreadystatechange never fires -- callers' pending/*RequestRunning
    // guard flags then stay true forever and the touch UI stops reacting
    // to Play/Pause/Skip until it is restarted (see MuPiBox-NG review
    // finding UI-001). Qt Quick's XMLHttpRequest does not honor the
    // standard .timeout/.ontimeout properties (verified empirically: they
    // are silently no-ops here), so the bound is enforced with a one-shot
    // Timer that explicitly settles the request and aborts it. The failure
    // callback is invoked even when Qt does not dispatch DONE on abort.
    property int requestTimeoutMs: 8000

    Component {
        id: requestTimeoutTimerComponent
        Timer { repeat: false }
    }

    // requestHeaders is optional. A 304 answer (only possible when the caller
    // sent If-None-Match) reaches done with data === null; done also receives
    // the request so callers can read response headers such as ETag.
    function requestPeriodicPoll(path, done, failed) {
        if (root.periodicPollsInFlight[path]) return
        root.periodicPollsInFlight[path] = true
        var released = false
        function release() {
            if (released) return
            released = true
            delete root.periodicPollsInFlight[path]
        }
        try {
            root.requestJson("GET", path, null, function(data, xhr) {
                release()
                done(data, xhr)
            }, function(status, xhr) {
                release()
                if (failed) failed(status, xhr)
            })
        } catch (error) {
            release()
            if (failed) failed()
        }
    }

    function requestJson(method, path, payload, done, failed, timeoutOverrideMs, requestHeaders, candidateBase) {
        var xhr = new XMLHttpRequest()
        var timeoutValue = Number(timeoutOverrideMs || requestTimeoutMs)
        var timeoutTimer = requestTimeoutTimerComponent.createObject(root, {"interval": timeoutValue})
        var settled = false
        function settle() {
            if (settled) return false
            settled = true
            timeoutTimer.stop()
            timeoutTimer.destroy()
            return true
        }
        timeoutTimer.triggered.connect(function() {
            if (!settle()) return
            xhr.abort()
            if (failed) failed(0, xhr)
        })
        xhr.open(method, (candidateBase || apiBase) + path)
        xhr.setRequestHeader("Accept", "application/json")
        if (payload !== undefined && payload !== null)
            xhr.setRequestHeader("Content-Type", "application/json")
        for (var header in (requestHeaders || {}))
            xhr.setRequestHeader(header, requestHeaders[header])
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE || !settle()) return
            if (xhr.status === 304 && requestHeaders && requestHeaders["If-None-Match"]) {
                backendOnline = true
                try {
                    done(null, xhr)
                } catch (error) {
                    if (failed) failed()
                }
            } else if (xhr.status >= 200 && xhr.status < 300) {
                backendOnline = true
                try {
                    done(JSON.parse(xhr.responseText), xhr)
                } catch (error) {
                    if (failed) failed()
                }
            } else if (failed) {
                failed(xhr.status, xhr)
            }
        }
        try {
            xhr.send(payload !== undefined && payload !== null ? JSON.stringify(payload) : "")
            timeoutTimer.start()
        } catch (error) {
            if (settle() && failed) failed()
        }
    }

    function tryApi(index, done, failed) {
        // Never change the artwork or command origin for an unverified
        // fallback port. Keep the last working origin during health checks.
        var candidate = apiCandidates[index]
        requestJson("GET", "/api/health", null, function() {
            apiIndex = index
            apiBase = candidate
            done()
        }, function() {
            if (index + 1 < apiCandidates.length)
                tryApi(index + 1, done, failed)
            else
                failed()
        }, undefined, undefined, candidate)
    }

    // Backlight requests are strictly serialized: an "off" that is still in
    // flight must never be overtaken by the "on" of an immediate wake (the box
    // would stay dark while the UI believes it is awake). While one request is
    // running only the newest desired state is kept; all callbacks collected
    // meanwhile run once that final state has been applied.
    property bool displayBacklightBusy: false
    property var displayBacklightPending: null

    function setDisplayBacklight(power, brightness, done) {
        var targetBrightness = Number(brightness)
        if (!isFinite(targetBrightness) || targetBrightness < 1)
            targetBrightness = root.displayEffectiveBrightness
        targetBrightness = Math.max(1, Math.min(100, Math.round(targetBrightness)))
        var dones = done ? [done] : []
        if (root.displayBacklightBusy) {
            var queued = root.displayBacklightPending
            root.displayBacklightPending = {
                "power": power,
                "brightness": targetBrightness,
                "dones": (queued ? queued.dones : []).concat(dones)
            }
            return
        }
        root.sendDisplayBacklight(power, targetBrightness, dones)
    }

    function sendDisplayBacklight(power, targetBrightness, dones) {
        root.displayBacklightBusy = true
        function finish(ok) {
            root.displayBacklightBusy = false
            for (var i = 0; i < dones.length; ++i) dones[i](ok)
            var next = root.displayBacklightPending
            root.displayBacklightPending = null
            if (next) root.sendDisplayBacklight(next.power, next.brightness, next.dones)
        }
        requestJson("POST", "/api/ui/display/backlight", {
            "power": power,
            "brightness": targetBrightness,
            "idle_playing": root.backendPlaying
        }, function(data) {
            root.displayBacklightHardwareAvailable = !!(data && data.hardware_available)
            root.displayPanelSilent = false
            finish(true)
        }, function(status, xhr) {
            // A software-black overlay remains the safe fallback on displays
            // without a Linux backlight class device or while the agent is down.
            root.displayBacklightHardwareAvailable = false
            root.displayPanelSilent = root.panelReportedMissing(xhr)
            finish(false)
        }, 1200)
    }

    function panelReportedMissing(xhr) {
        try {
            return JSON.parse(xhr.responseText).panel_missing === true
        } catch (error) {
            return false // timeout, backend gone: assume a display
        }
    }

    function targetIlluminationBrightness() {
        if (root.displayIdleActive && root.illuminationFollowDisplayIdle)
            return root.illuminationIdleBrightness
        if (root.displayNightActive && root.illuminationFollowNight)
            return root.illuminationIdleBrightness
        return root.illuminationActiveBrightness
    }

    function applyIlluminationBrightness() {
        var target = Math.max(0, Math.min(100, Math.round(root.targetIlluminationBrightness())))
        if (target === root.illuminationAppliedBrightness) return
        requestJson("POST", "/api/ui/illumination", {"brightness": target}, function() {
            root.illuminationAppliedBrightness = target
        }, function() {}, 1200)
    }

    function noteDisplayActivity() {
        root.lastDisplayActivityMs = Date.now()
    }

    // Every press and drag on the screen counts as activity for the idle
    // sequences (see touchActivityLayer). Kids apps such as piano, games and
    // the coloring book do not count as playback, so without this a child
    // drawing or playing would get the screensaver, standby or even shutdown
    // of "Wenn nichts läuft". Drags report many points per second, hence the
    // one-second throttle. In the screensaver and display-off stages the
    // full-screen wake overlays handle (and swallow) that first touch, so
    // nothing is done here; only a dimmed display is woken directly.
    function noteTouchActivity() {
        root.displayTouched = true
        if (root.displayIdleActive) {
            if (root.displaySleepState === "dimmed") root.wakeDisplay()
            return
        }
        if (root.displaySleepState !== "awake") return
        var now = Date.now()
        if (now >= root.lastDisplayActivityMs && now - root.lastDisplayActivityMs < 1000) return
        root.noteDisplayActivity()
    }

    function idleActionDepth(action) {
        return ({"dim": 1, "screensaver": 2, "off": 3, "standby": 4, "shutdown": 5})[action] || 0
    }

    function idleStepsFrom(raw) {
        var steps = []
        if (!raw || raw.length === undefined) return steps
        for (var i = 0; i < raw.length; i++) {
            var seconds = Math.round(Number(raw[i] && raw[i].after_seconds || 0))
            var action = String(raw[i] && raw[i].action || "")
            if (seconds > 0 && root.idleActionDepth(action) > 0) steps.push({"after_seconds": seconds, "action": action})
        }
        return steps
    }

    // The Pi has no real-time clock: shortly after boot NTP moves the wall
    // clock by the whole power-off time (or back, when the saved clock was
    // ahead). The idle anchors are wall-clock timestamps, so a forward jump
    // made the deepest idle stage -- standby or switching off -- fire right
    // after boot, and a backward jump kept the box awake until the clock
    // caught up. The idle timer ticks every second on Qt's monotonic timer;
    // a tick that sees the wall clock go backwards or move far more than one
    // interval shifts the anchors by the jump, so only real idle time counts.
    // A long UI stall is treated the same way and merely delays idle.
    function compensateIdleClockJump(now, intervalMs) {
        var last = root.idleClockLastMs
        root.idleClockLastMs = now
        if (last <= 0) return
        var delta = now - last
        if (delta >= 0 && delta <= intervalMs * 5) return
        var shift = delta - intervalMs
        root.lastDisplayActivityMs += shift
        if (root.playbackStoppedMs > 0) root.playbackStoppedMs += shift
    }

    // Depth is a position in one sequence, never shared across sequences.
    function updateIdlePlayback(playingNow) {
        if (root.backendPlaying === playingNow) return
        root.backendPlaying = playingNow
        root.playbackStoppedMs = playingNow ? 0 : Date.now()
        if (!root.standbyBlack) root.wakeDisplay()
        else root.idleDepth = 0
    }

    // advanceIdle runs every second: apply the latest due stage by its
    // sequence position, not action depth (screensaver -> dim is allowed).
    function advanceIdle(now) {
        if (!root.displayPowerSettingsLoaded || root.criticalBatteryScreenVisible || root.standbyBlack || root.idlePowerPending) return
        var steps = root.backendPlaying ? root.idlePlayingSteps : root.idleStoppedSteps
        if (steps.length === 0) return
        var since = root.lastDisplayActivityMs
        if (!root.backendPlaying && root.playbackStoppedMs > since) since = root.playbackStoppedMs
        var elapsed = (now || Date.now()) - since
        var due = 0
        var target = ""
        var position = 0
        for (var i = 0; i < steps.length; i++) {
            due += steps[i].after_seconds * 1000
            if (elapsed < due) break
            target = steps[i].action
            position = i + 1
        }
        if (position > root.idleDepth) root.enterIdleStage(target, position)
    }

    function enterIdleStage(action, depth) {
        root.idleDepth = depth
        if (action === "standby" || action === "shutdown") {
            // The backend checks again that nothing plays; a refused stage
            // stays passed until the next activity.
            // Leave the screensaver stage before the network request;
            // otherwise the worm can run during the standby handover.
            var previousDisplayAction = root.displayIdleStageAction
            root.displayIdleStageAction = action
            root.idlePowerPending = true
            requestJson("POST", "/api/ui/idle-power", {"action": action}, function() {
                root.idlePowerPending = false
            }, function() {
                // If rejected because playback resumed, keep the previous
                // idle display stage; this depth waits for the next activity.
                if (root.idleDepth === depth && root.displayIdleStageAction === action)
                    root.displayIdleStageAction = previousDisplayAction
                root.idlePowerPending = false
            }, 30000)
            return
        }
        // Dim the existing screensaver in place: changing the stage action
        // would destroy the worm/gallery overlay and restart its animation.
        var dimScreensaver = action === "dim" && root.displaySleepState === "screensaver"
        console.info("display: idle stage=" + action + " depth=" + depth + " from=" + root.displaySleepState
                     + " preserveScreensaver=" + dimScreensaver)
        root.displayIdleActive = true
        if (!dimScreensaver) root.displayIdleStageAction = action
        root.applyIlluminationBrightness()
        if (action === "dim") {
            if (!dimScreensaver) root.displaySleepState = "dimmed"
            root.setDisplayBacklight("on", root.displayIdleBrightness, null)
            return
        }
        if (action === "screensaver") {
            // A following dim stage is the first request to lower brightness.
            // Preserve the old idle brightness behavior for standalone savers.
            var steps = root.backendPlaying ? root.idlePlayingSteps : root.idleStoppedSteps
            var willDimLater = false
            for (var i = depth; i < steps.length; i++) {
                if (steps[i].action === "dim") { willDimLater = true; break }
            }
            root.displaySleepState = "screensaver"
            root.setDisplayBacklight("on", willDimLater ? root.displayEffectiveBrightness : root.displayIdleBrightness, null)
            return
        }
        if (root.displaySleepState === "fading-out" || root.displaySleepState === "sleeping") return
        root.displaySleepState = "fading-out"
        displayFadeOffTimer.restart()
        displaySleepOverlay.opacity = 1
    }

    function wakeDisplay() {
        if (root.displaySleepState !== "awake")
            console.info("display: wake input state=" + root.displaySleepState +
                         " overlay=" + root.displayIdleStageAction + " depth=" + root.idleDepth)
        root.noteDisplayActivity()
        var wasIdle = root.displayIdleActive
        root.displayIdleActive = false
        root.idleDepth = 0
        root.displayIdleStageAction = ""
        displayFadeOffTimer.stop()
        root.applyIlluminationBrightness()

        if (root.displaySleepState === "awake") {
            if (wasIdle) root.applyDisplayBrightness()
            return
        }
        if (root.displaySleepState === "waking") return
        if (root.displaySleepState === "sleeping") {
            root.displaySleepState = "waking"
            // Keep the black overlay in front until the physical backlight is
            // enabled, then reveal the UI quickly without a full-power flash.
            root.setDisplayBacklight("on", root.displayEffectiveBrightness, function() {
                root.displaySleepState = "awake"
                displaySleepOverlay.opacity = 0
            })
            return
        }
        if (root.displaySleepState === "dimmed") {
            root.displaySleepState = "awake"
            root.setDisplayBacklight("on", root.displayEffectiveBrightness, null)
            return
        }
        // During the slow fade-out the hardware is still on. A touch or
        // hardware event cancels the pending power-down and reverses the fade.
        root.displaySleepState = "awake"
        root.setDisplayBacklight("on", root.displayEffectiveBrightness, null)
        displaySleepOverlay.opacity = 0
    }

    // Photo screensaver is a separate, read-only consumer of the gallery
    // API. No network activity or retained photo array outside its idle stage.
    function releaseGalleryScreensaver() {
        root.galleryScreensaverGeneration += 1
        root.galleryScreensaverReady = false
        root.galleryScreensaverLoading = false
        root.galleryScreensaverFallback = false
        root.galleryScreensaverPhotos = []
        root.galleryScreensaverIndex = 0
        root.galleryScreensaverPlayOrder = []
        root.galleryScreensaverPlayStep = 0
        root.galleryScreensaverPage = 0
        root.galleryScreensaverHasMore = false
        root.galleryScreensaverPhotosURL = ""
        root.galleryScreensaverBackup = null
        root.galleryScreensaverOnBackup = false
    }
    function galleryScreensaverStart() {
        root.releaseGalleryScreensaver()
        if (!root.screensaverActive || root.screensaverStyle !== "photo-gallery") return
        if (!root.photoPolicyAllowed) {root.galleryScreensaverFallback=true;return}
        var generation = root.galleryScreensaverGeneration
        root.galleryScreensaverLoading = true
        var xhr = new XMLHttpRequest()
        xhr.open("GET", root.apiBase + "/api/gallery/albums")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE || generation !== root.galleryScreensaverGeneration ||
                !root.screensaverActive || root.screensaverStyle !== "photo-gallery") return
            root.galleryScreensaverLoading = false
            if (xhr.status !== 200) {
                root.galleryScreensaverFail()
                return
            }
            try {
                var data = JSON.parse(xhr.responseText)
                var albums = data.albums || []
                var chosen = null
                for (var i = 0; i < albums.length; i++) {
                    var album = albums[i]
                    var identity = String(album.source || "") + ":" + String(album.id || album.name || "")
                    if (!root.screensaverGalleryAlbum || identity === root.screensaverGalleryAlbum) {
                        chosen = album
                        break
                    }
                }
                root.galleryScreensaverBackup = data.fallback || null
                if (!chosen && root.galleryScreensaverBackup) {
                    chosen = root.galleryScreensaverBackup
                    root.galleryScreensaverOnBackup = true
                }
                if (!chosen) {
                    root.galleryScreensaverFail()
                    return
                }
                root.gallerySlideshowIntervalSeconds = Math.max(5, Math.min(60, Number(data.slideshow_interval_seconds || 10)))
                root.gallerySlideshowFadeTenths = Math.max(0, Math.min(50, Number(data.slideshow_fade_tenths || 0)))
                root.galleryShuffle = data.slideshow_shuffle || "off"
                root.gallerySlideshowMotionEnabled = data.slideshow_motion !== "off"
                root.galleryPortraitZoom = data.portrait_zoom || "medium"
                if (chosen.paged) {
                    root.galleryScreensaverPhotosURL = root.galleryAlbumPhotosURL(chosen)
                    root.galleryScreensaverPage = 0
                    root.galleryScreensaverLoadPage(generation, 1)
                } else {
                    root.galleryScreensaverPhotos = chosen.photos || []
                    root.galleryScreensaverIndex = 0
                    root.galleryScreensaverResetOrder()
                    root.galleryScreensaverReady = root.galleryScreensaverPhotos.length > 0
                    if (root.galleryScreensaverReady) root.releaseScreensaverWorm()
                    else root.galleryScreensaverFail()
                }
            } catch (err) {
                root.galleryScreensaverFail()
                console.warn("Foto-Bildschirmschoner: Albumliste ungueltig")
            }
        }
        xhr.send()
    }
    function galleryScreensaverLoadPage(generation, page) {
        if (root.galleryScreensaverLoading || !root.galleryScreensaverPhotosURL) return
        root.galleryScreensaverLoading = true
        var xhr = new XMLHttpRequest()
        xhr.open("GET", root.apiBase + root.galleryScreensaverPhotosURL + "?page=" + page + "&size=120")
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE || generation !== root.galleryScreensaverGeneration ||
                !root.screensaverActive || root.screensaverStyle !== "photo-gallery") return
            root.galleryScreensaverLoading = false
            if (xhr.status !== 200) {
                root.galleryScreensaverHasMore = false
                if (!root.galleryScreensaverReady) root.galleryScreensaverFail()
                return
            }
            try {
                var result = JSON.parse(xhr.responseText)
                var photos = page === 1 ? [] : root.galleryScreensaverPhotos.slice(0)
                photos = photos.concat(result.photos || [])
                root.galleryScreensaverPhotos = photos
                if (root.galleryShuffle !== "off") {
                    if (page === 1) root.galleryScreensaverResetOrder()
                    else root.galleryScreensaverPlayOrder = root.galleryScreensaverPlayOrder.concat(
                        root.galleryShuffleIndices(photos.length - (result.photos || []).length, photos.length))
                }
                root.galleryScreensaverPage = page
                root.galleryScreensaverHasMore = !!result.has_more
                root.galleryScreensaverReady = photos.length > 0
                if (root.galleryScreensaverReady) root.releaseScreensaverWorm()
                else root.galleryScreensaverFail()
            } catch (err) {
                if (!root.galleryScreensaverReady) root.galleryScreensaverFail()
                console.warn("Foto-Bildschirmschoner: Fotoliste ungueltig")
            }
        }
        xhr.send()
    }
    function galleryScreensaverNext() {
        if (!root.screensaverActive || root.screensaverStyle !== "photo-gallery" ||
            !root.galleryScreensaverReady || root.galleryScreensaverLoading) return
        var count = root.galleryScreensaverPhotos.length
        if (root.galleryShuffle !== "off") {
            if (root.galleryScreensaverPlayOrder.length === 0) root.galleryScreensaverResetOrder()
            if (root.galleryScreensaverPlayStep + 1 < root.galleryScreensaverPlayOrder.length) {
                root.galleryScreensaverPlayStep++
                root.galleryScreensaverIndex = root.galleryScreensaverPlayOrder[root.galleryScreensaverPlayStep]
                if (root.galleryScreensaverHasMore &&
                    root.galleryScreensaverPlayStep >= root.galleryScreensaverPlayOrder.length - 25)
                    root.galleryScreensaverLoadPage(root.galleryScreensaverGeneration, root.galleryScreensaverPage + 1)
            } else if (root.galleryScreensaverHasMore) {
                root.galleryScreensaverLoadPage(root.galleryScreensaverGeneration, root.galleryScreensaverPage + 1)
            } else {
                root.galleryScreensaverResetOrder()
                if (count === 1) galleryScreensaverImage.restartMotion()
            }
            return
        }
        if (root.galleryScreensaverIndex + 1 < count) {
            root.galleryScreensaverIndex += 1
            if (root.galleryScreensaverHasMore && root.galleryScreensaverIndex >= count - 25)
                root.galleryScreensaverLoadPage(root.galleryScreensaverGeneration, root.galleryScreensaverPage + 1)
        } else if (root.galleryScreensaverHasMore) {
            root.galleryScreensaverLoadPage(root.galleryScreensaverGeneration, root.galleryScreensaverPage + 1)
        } else {
            root.galleryScreensaverIndex = 0
            if (count === 1) galleryScreensaverImage.restartMotion()
        }
    }
    function galleryScreensaverImageError() {
        if (!root.screensaverActive || !root.galleryScreensaverReady) return
        // Avoid a permanent blank screen or a fast retry loop if an album
        // consists of unsupported images (e.g. NAS WebP on stock Qt).
        root.galleryScreensaverFail()
    }
    // Switches the running photo screensaver to the box's own photos; false
    // when there is no (further) backup and the worm has to take over.
    function galleryScreensaverUseBackup() {
        var backup = root.galleryScreensaverBackup
        var photosURL = root.galleryAlbumPhotosURL(backup)
        if (!backup || !photosURL || root.galleryScreensaverOnBackup) return false
        root.galleryScreensaverGeneration += 1
        root.galleryScreensaverOnBackup = true
        root.galleryScreensaverPhotosURL = photosURL
        root.galleryScreensaverPhotos = []
        root.galleryScreensaverIndex = 0
        root.galleryScreensaverPage = 0
        root.galleryScreensaverHasMore = false
        root.galleryScreensaverReady = false
        root.galleryScreensaverLoading = false
        galleryScreensaverLoadingTimeout.restart()
        root.galleryScreensaverLoadPage(root.galleryScreensaverGeneration, 1)
        return true
    }
    function galleryScreensaverFail() {
        if (!root.screensaverActive || root.screensaverStyle !== "photo-gallery") return
        if (root.galleryScreensaverUseBackup()) return
        root.releaseGalleryScreensaver()
        root.galleryScreensaverFallback = true
        root.resetScreensaverWorm()
    }

    function screensaverGrid() {
        var pixel = Math.max(6, Math.min(32, root.screensaverPixelSize))
        return {gw: Math.max(4, Math.floor((root.portraitDisplay ? root.width : 800) / pixel)), gh: Math.max(4, Math.floor((root.portraitDisplay ? root.height : 480) / pixel))}
    }

    function resetScreensaverWorm() {
        var grid = root.screensaverGrid()
        var requested = Math.max(3, Math.min(80, root.screensaverLength))
        root.screensaverWorm = ScreensaverWorm.create(grid.gw, grid.gh, requested, Math.random)
        root.screensaverTurboSteps = 0
        root.screensaverHue = Math.random()
        root.screensaverScore = 0
        root.screensaverGameOver = false
        root.screensaverGameOverUntil = 0
        root.screensaverBodyLength = root.screensaverWorm.length
        root.screensaverTick += 1
    }

    function releaseScreensaverWorm() {
        // Empty Repeater delegates before dropping the typed-array game
        // state; the next screensaver entry creates a fresh game.
        root.screensaverBodyLength = 0
        root.screensaverWorm = null
        root.screensaverTurboSteps = 0
        root.screensaverGameOver = false
        root.screensaverGameOverUntil = 0
    }

    function screensaverStep() {
        // Ignore a trigger already queued when the idle stage changed.
        if (!root.screensaverActive) return
        if (root.screensaverGameOver) {
            if (Date.now() >= root.screensaverGameOverUntil)
                root.resetScreensaverWorm()
            return
        }
        var worm = root.screensaverWorm
        if (!worm) {
            root.resetScreensaverWorm()
            return
        }
        var result = ScreensaverWorm.step(worm, Math.random)
        if (result === 0) {
            root.screensaverScore = worm.score
            root.screensaverGameOver = true
            root.screensaverGameOverUntil = Date.now() + 1150
            root.screensaverTurboSteps = 0
            root.screensaverTick += 1
            return
        }
        if (result === 2) root.screensaverScore = worm.score
        root.screensaverTurboSteps = ScreensaverWorm.nextTurboSteps(
                    root.screensaverTurboSteps, root.screensaverTurboEnabled,
                    root.screensaverTurboChance, Math.random)
        root.screensaverHue = (root.screensaverHue + 0.006) % 1
        if (result === 2) root.screensaverBodyLength = worm.length
        root.screensaverTick += 1
    }

    function screensaverSegmentColor(index, total) {
        if (root.screensaverColorMode === "mono") return root.screensaverColor
        if (root.screensaverColorMode === "theme")
            return index % 2 === 0 ? root.accentColor : root.accent2Color
        if (root.screensaverColorMode === "neon") {
            var neon = ["#FF37D1", "#3CF6FF", "#FFE84A", "#63FF6B", "#9B6CFF"]
            return neon[index % neon.length]
        }
        var hue = (root.screensaverHue + (total - index) * 0.045) % 1
        return Qt.hsla(hue, 0.92, 0.58, 1.0)
    }

    function applyDisplayBrightness() {
        if (!root.displayPowerSettingsLoaded || root.displaySleepState !== "awake") return
        root.setDisplayBacklight("on", root.displayEffectiveBrightness, null)
    }

    // Acceptance marker: only becomes true when QML is alive AND the local
    // MuPiBox API is reachable. This is intentionally independent from the
    // selected apiBase/network path so boot timing never depends on WLAN.
    // The battery history records what the box was doing (Phase 45b); the
    // backend only learns the idle stage from here. Sent on every change and
    // once a minute, so a restarted backend picks the stage up again.
    function uiIdleStageForReport() {
        var state = root.displaySleepState
        if (state === "dimmed" || state === "screensaver") return state
        if (state === "fading-out" || state === "sleeping") return "off"
        return "awake"
    }

    function reportUIIdleStage(force) {
        var stage = root.uiIdleStageForReport()
        if (!force && stage === root.reportedUIIdleStage) return
        root.reportedUIIdleStage = stage
        requestJson("POST", "/api/ui/idle-state", {"stage": stage}, function() {}, function() {
            root.reportedUIIdleStage = ""
        }, 1500)
    }

    onDisplaySleepStateChanged: reportUIIdleStage(false)

    Timer {
        interval: 60000
        running: true
        repeat: true
        triggeredOnStart: true
        onTriggered: root.reportUIIdleStage(true)
    }

    function reportUIReady() {
        if (uiReadyReported || !startupUIShown) return
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState === XMLHttpRequest.DONE && xhr.status >= 200 && xhr.status < 300)
                uiReadyReported = true
        }
        try {
            xhr.open("POST", "http://127.0.0.1:8090/api/ui/ready")
            xhr.setRequestHeader("Content-Type", "application/json")
            xhr.send("{}")
        } catch (error) {}
    }

    function showStartupUI() {
        if (startupUIShown || !startupAutostartChecked || startupAutostartLoading) return
        startupUIShown = true
        reportUIReady()
    }

    // Phase 23: the startup jingle belongs to the finished UI, not merely to
    // backend process startup. Report this marker only after Home content has
    // arrived, and retry locally until the backend acknowledges it.
    function reportStartupSoundReady() {
        if (startupSoundReadyReported || !homeReady || !startupUIShown) return
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState === XMLHttpRequest.DONE && xhr.status >= 200 && xhr.status < 300)
                startupSoundReadyReported = true
        }
        try {
            xhr.open("POST", "http://127.0.0.1:8090/api/ui/system-sound/startup-ready")
            xhr.setRequestHeader("Content-Type", "application/json")
            xhr.send("{}")
        } catch (error) {}
    }

    // The screenshot request generation rides along with /api/ui-state
    // (refreshUIState), so no separate polling timer is needed.
    function automaticScreenshotAllowed() {
        return root.contextBarActive() === "player" && !root.playerQueueViewOpen
            && !root.galleryView && !root.gamesView && !root.pianoView && !root.tonstudioView
            && !root.coloringBookView && !root.pluginActive()
            && !root.standbyBlack && !root.screensaverActive && !root.displayPowerMenuOpen
            && !root.haPairingCode && !root.haPairingWaiting
            && !root.transientMessage && !root.coverLaunchRequested && !root.criticalBatteryScreenVisible
            && !root.outputPanelVisible && !root.bluetoothPanelVisible && !root.wifiPanelVisible
            && !root.karaokeViewOpen && !mediaSearchOverlay.opened
    }
    function handleScreenshotGeneration(generation, playerOnly) {
        if (!startupUIShown || screenshotCapturePending || profileSwitcher.opened || sleepTimerDialog.opened) return
        // The backend generation counter restarts at zero when mupibox-ng
        // restarts, while the long-lived QML process can stay up. Detect
        // that wrap/reset so screenshots and screencasts keep working
        // after backend updates without requiring a UI restart.
        if (generation < screenshotRequestedGeneration)
            screenshotRequestedGeneration = 0
        if (generation <= screenshotRequestedGeneration) return
        screenshotCapturePending = true
        function completeCapture(safePlayer) {
            requestJson("POST", "/api/ui/screenshot-ready", {"generation": generation, "safe_player": !!safePlayer}, function() {
                screenshotRequestedGeneration = generation
                screenshotCapturePending = false
            }, function() { screenshotCapturePending = false })
        }
        if (playerOnly && !root.automaticScreenshotAllowed()) { completeCapture(false); return }
        root.grabToImage(function(result) {
            if (profileSwitcher.opened || sleepTimerDialog.opened) { screenshotCapturePending=false; return }
            if (playerOnly && !root.automaticScreenshotAllowed()) { completeCapture(false); return }
            var saved = false
            try { saved = result.saveToFile("/run/mupibox-ui/screenshot.png") } catch (error) {}
            if (!saved) {
                screenshotCapturePending = false
                return
            }
            completeCapture(playerOnly)
        })
    }
    function refreshHome() {
        if (homeRequestRunning || !startupAutostartChecked || startupAutostartLoading) return
        homeRequestRunning = true
        // While Home is unchanged the backend answers 304 to our ETag, so
        // the ~50 KB payload is neither parsed nor compared on every poll.
        var headers = homeETag !== "" && homeReady ? {"If-None-Match": homeETag} : null
        requestJson("GET", "/api/home", null, function(data, xhr) {
            homeRequestRunning = false
            if (data !== null) {
                var nextCategories = data && data.categories ? data.categories : []
                var nextGroupCovers = data && data.group_covers ? data.group_covers : ({})
                var signature = JSON.stringify([nextCategories, nextGroupCovers])
                if (signature !== homeSignature) {
                    homeSignature = signature
                    groupCovers = nextGroupCovers
                    categories = nextCategories
                }
                homeETag = String(xhr.getResponseHeader("ETag") || "")
            }
            homeReady = true
            root.applyStartCategory()
            Qt.callLater(root.refreshListeningStatuses)
            showStartupUI()
            reportStartupSoundReady()
        }, function() {
            homeRequestRunning = false
            homeETag = ""
            backendOnline = false
        }, undefined, headers)
    }

    function refreshUSB() {
        root.requestPeriodicPoll("/api/usb-media", function(data) {
            if (!data) return
            var next = data.items || []
            if (JSON.stringify(next) !== JSON.stringify(root.usbItems)) root.usbItems = next
            root.usbSources = data.sources || []
            root.usbReading = !!data.reading
            root.usbOnPlug = data.on_plug || "row"
            root.leaveRemovedUSB()
        })
    }
    // A pulled stick must not stay open as a folder that can no longer play.
    function leaveRemovedUSB() {
        // Only while that folder is what is on screen: Back would otherwise
        // end a game or close the player. A hidden one is left when it shows.
        for (var guard = 0; guard < 12 && root.spotifyBrowseStack.length > 0
                && root.contextBarActive() === "spotify" && !root.karaokeViewOpen; guard++) {
            var frame = root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1]
            if (frame.provider !== "usb-library" || root.usbSources.indexOf(frame.id) >= 0) return
            root.navBack()
        }
    }
    function openUSB() {
        if (root.usbItems.length === 1 && !root.usbReading) root.activateHomeItem(root.usbItems[0], null)
        else usbMediaOverlay.opened = true
    }

    function refreshInfo() {
        root.requestPeriodicPoll("/api/info", function(data) {
            var effectDisplay = data && data.display ? data.display : ({})
            root.seasonalEffectMode = effectDisplay.effects_mode || (effectDisplay.snow_effect === "always" ? "snow" : effectDisplay.snow_effect === "december" ? "snow-december" : "off")
            root.seasonalEffectIntensity = effectDisplay.effects_intensity || "low"
            root.seasonalEffectSeasons = effectDisplay.effects_seasons
            root.seasonalEffectBirthdays = data && data.effects_birthday_today ? [data.effects_birthday_today] : []
            if (JSON.stringify((data && data.extras) || {}) !== JSON.stringify(root.extras)) root.extras = (data && data.extras) || {}
            root.extrasLoaded = true
            if (JSON.stringify((data && data.own_screens) || {}) !== JSON.stringify(root.ownScreens)) root.ownScreens = (data && data.own_screens) || {}
            uiSize = data && data.display && data.display.ui_size ? data.display.ui_size : "large"
            root.layoutMode = data && data.display && data.display.layout_mode === "portrait" ? "portrait" : "landscape"
            var nextClockFormat = data && data.display && data.display.clock_format === "12h" ? "12h" : "24h"
            if (root.clockFormat !== nextClockFormat) {
                root.clockFormat = nextClockFormat
                root.updateClock()
            }
            var nextDisplayBrightness = data && data.display && data.display.brightness !== undefined
                    ? Number(data.display.brightness) : 80
            var nextEffectiveBrightness = data && data.display_policy && data.display_policy.brightness !== undefined
                    ? Number(data.display_policy.brightness) : nextDisplayBrightness
            var nextNightActive = !!(data && data.display_policy && data.display_policy.night_active)
            var nextIdlePlaying = root.idleStepsFrom(data && data.display ? data.display.idle_playing : null)
            var nextIdleStopped = root.idleStepsFrom(data && data.display ? data.display.idle_stopped : null)
            var nextIdleSignature = JSON.stringify([nextIdlePlaying, nextIdleStopped])
            var nextIdleBrightness = data && data.display && data.display.idle_brightness !== undefined
                    ? Number(data.display.idle_brightness) : 20
            var nextScreensaverStyle = data && data.display && data.display.screensaver_style
                    ? String(data.display.screensaver_style) : "pixel-worm"
            var nextScreensaverBackground = data && data.display && data.display.screensaver_background
                    ? String(data.display.screensaver_background) : "#020305"
            var nextScreensaverColorMode = data && data.display && data.display.screensaver_color_mode
                    ? String(data.display.screensaver_color_mode) : "rainbow"
            var nextScreensaverColor = data && data.display && data.display.screensaver_color
                    ? String(data.display.screensaver_color) : "#55FFAA"
            var nextScreensaverPixelSize = data && data.display && data.display.screensaver_pixel_size !== undefined
                    ? Number(data.display.screensaver_pixel_size) : 14
            var nextScreensaverLength = data && data.display && data.display.screensaver_length !== undefined
                    ? Number(data.display.screensaver_length) : 26
            var nextScreensaverSpeed = data && data.display && data.display.screensaver_speed_ms !== undefined
                    ? Number(data.display.screensaver_speed_ms) : 125
            var nextScreensaverTurbo = !(data && data.display && data.display.screensaver_turbo_enabled === false)
            var nextScreensaverTurboChance = data && data.display && data.display.screensaver_turbo_chance !== undefined
                    ? Number(data.display.screensaver_turbo_chance) : 4
            var illumination = data && data.illumination ? data.illumination : ({})
            var firstDisplayPowerLoad = !root.displayPowerSettingsLoaded
            var effectiveBrightnessChanged = Math.round(nextEffectiveBrightness) !== root.displayEffectiveBrightness
            var idlePolicyChanged = nextIdleSignature !== root.idleStepsSignature
                    || Math.round(nextIdleBrightness) !== root.displayIdleBrightness
            root.displayBrightness = Math.max(1, Math.min(100, Math.round(nextDisplayBrightness)))
            root.displayEffectiveBrightness = Math.max(1, Math.min(100, Math.round(nextEffectiveBrightness)))
            root.displayNightActive = nextNightActive
            root.idlePlayingSteps = nextIdlePlaying
            root.idleStoppedSteps = nextIdleStopped
            root.idleStepsSignature = nextIdleSignature
            var nextHiddenIcons = data && data.display && data.display.status_hidden ? data.display.status_hidden.map(String) : []
            if (JSON.stringify(nextHiddenIcons) !== JSON.stringify(root.statusHiddenIcons)) root.statusHiddenIcons = nextHiddenIcons
            root.statusPowerShown = !!(data && data.display && data.display.status_power)
            root.displayIdleBrightness = Math.max(1, Math.min(100, Math.round(nextIdleBrightness)))
            root.screensaverStyle = ["pixel-worm", "photo-gallery"].indexOf(nextScreensaverStyle) >= 0 ? nextScreensaverStyle : "pixel-worm"
            root.screensaverGalleryAlbum = data && data.display && data.display.screensaver_gallery_album
                ? String(data.display.screensaver_gallery_album) : ""
            root.screensaverBackground = nextScreensaverBackground
            root.screensaverColorMode = ["rainbow","neon","theme","mono"].indexOf(nextScreensaverColorMode) >= 0 ? nextScreensaverColorMode : "rainbow"
            root.screensaverColor = nextScreensaverColor
            root.screensaverPixelSize = Math.max(6, Math.min(32, Math.round(nextScreensaverPixelSize)))
            root.screensaverLength = Math.max(6, Math.min(80, Math.round(nextScreensaverLength)))
            root.screensaverSpeedMs = Math.max(40, Math.min(500, Math.round(nextScreensaverSpeed)))
            root.screensaverTurboEnabled = nextScreensaverTurbo
            root.screensaverTurboChance = Math.max(1, Math.min(25, Math.round(nextScreensaverTurboChance)))
            root.illuminationFollowDisplayIdle = !!illumination.follow_display_idle
            root.illuminationFollowNight = !!illumination.follow_night
            root.illuminationActiveBrightness = illumination.active_brightness !== undefined
                    ? Math.max(0, Math.min(100, Math.round(Number(illumination.active_brightness)))) : 100
            root.illuminationIdleBrightness = illumination.idle_brightness !== undefined
                    ? Math.max(0, Math.min(100, Math.round(Number(illumination.idle_brightness)))) : 20
            if (firstDisplayPowerLoad) {
                root.displayPowerSettingsLoaded = true
                root.noteDisplayActivity()
                root.applyDisplayBrightness()
                root.applyIlluminationBrightness()
            } else {
                if (idlePolicyChanged && root.displayIdleActive) root.wakeDisplay()
                else if (effectiveBrightnessChanged && root.displaySleepState === "awake") root.applyDisplayBrightness()
                root.applyIlluminationBrightness()
            }
            if (nextIdlePlaying.length === 0 && nextIdleStopped.length === 0 && root.displayIdleActive) root.wakeDisplay()
            playerArtworkBackgroundStyle = data && data.display && data.display.player_artwork_background_style
                    ? data.display.player_artwork_background_style
                    : ((data && data.display && data.display.player_artwork_background) ? "dark" : "off")
            var nightOverrides = data?.theme_night_overrides || {}
            if (!root.samePollPayload(root.themeNightOverrides, nightOverrides)) root.themeNightOverrides = nightOverrides
            configuredThemeName = data && data.theme ? data.theme : "modern-dark"
            if (scheduledThemeName && themeName !== scheduledThemeName) themeName = scheduledThemeName
            root.loadCommunityTheme(themeName)
            var nextCustomTheme = data && data.custom_theme ? data.custom_theme : ({})
            var nextCustomThemeSignature = JSON.stringify(nextCustomTheme)
            if (nextCustomThemeSignature !== customThemeSignature) {
                customThemeSignature = nextCustomThemeSignature
                customThemeSettings = nextCustomTheme
            }
            appBackgroundSource = data && data.display && data.display.app_background_source
                    ? data.display.app_background_source : "theme"
            appBackgroundID = data && data.display && data.display.app_background_id
                    ? data.display.app_background_id : ""
            appBackgroundAdjustment = data && data.display && data.display.app_background_adjustment !== undefined
                    ? data.display.app_background_adjustment
                    : (data && data.display && data.display.app_background_dim !== undefined
                       ? -data.display.app_background_dim : 0)
            appBackgroundRevision = data && data.app_background_revision ? String(data.app_background_revision) : ""
            batteryIconStyle = data && data.mupihat && data.mupihat.battery_icon_style
                    ? data.mupihat.battery_icon_style
                    : "modern"
            criticalBatteryPercent = data && data.mupihat && data.mupihat.battery_image_percent
                    ? Number(data.mupihat.battery_image_percent) : 10
            criticalBatteryRecoverPercent = Math.min(100, criticalBatteryPercent + 2)
            updateCriticalBatteryScreen()
            ttsEnabled = !!(data && data.tts && data.tts.enabled)
            var parental = data && data.parental_control ? data.parental_control : ({})
            if (root.favoriteExpectedScope !== String(parental.favorite_scope || "")) {
                var oldProfileScope=root.favoriteExpectedScope
                if (oldProfileScope) {
                    root.activeCategoryId=""
                    root.spotifyBrowseStack=[]
                    root.navHistory=[]
                    root.playerView=false
                    root.playerQueueViewOpen=false
                }
                root.listeningStatusRevision++
                root.listeningStatuses=({})
                root.favoriteExpectedScope=String(parental.favorite_scope || "")
                root.favoriteKeys=({})
                root.favoriteScope=""
                root.refreshFavoriteKeys()
                root.refreshHome()
            }
            root.lockedTileIDs=parental.locked_tile_ids || []
            root.tileRemainingSeconds=parental.tile_remaining_seconds || ({})
            parentalControlEnabled = !!parental.enabled
            parentalLocked = !!parental.locked
            root.parentalFinishing = parental.locked ? String(parental.finishing || "") : ""
            parentalGameLimitsEnabled = !!parental.game_limits_enabled
            photoPolicyAllowed = !parental.photos || parental.photos.allowed !== false
            photoIndependent = !!(parental.photos && parental.photos.independent)
            if (!photoPolicyAllowed && (root.galleryScreensaverReady || root.galleryScreensaverLoading)) {
                root.releaseGalleryScreensaver()
                root.galleryScreensaverFallback = true
                root.resetScreensaverWorm()
            }
            if (!photoPolicyAllowed && root.galleryView && root.galleryAlbumIndex >= 0)
                root.closePhotoForPolicy(root.trUi("parental.photo_time_over"))
            parentalBlockOutputSelection = !!parental.block_output_selection
            parentalBlockOfflineChanges = !!parental.block_child_offline_changes
            parentalAllowedStart = parental.allowed_start || "06:00"
            parentalAllowedEnd = parental.allowed_end || "21:00"
            parentalReason = parental.reason || ""
            parentalQuietTime = !!(parental.in_quiet_window || parental.quiet_now || parentalReason === "quiet_window")
            parentalActiveQuietWindow = parental.active_quiet_window || ""
            parentalNextChange = parental.next_change || ""
            parentalSleepReleaseAt = parental.sleep_release_at || ""
            root.applyTouchSleepStatus(parental)
            parentalListeningSecondsToday = Number(parental.listening_seconds_today || 0)
            parentalRemainingSecondsToday = Number(parental.remaining_seconds_today || 0)
            parentalDailyLimitMinutes = Number(parental.daily_limit_minutes || 0)
            parentalDailyExtensionMinutes = Number(parental.daily_extension_minutes || 0)
            if (parentalBlockOutputSelection) outputPanelVisible = false
            var bluetoothWasEnabled = bluetoothEnabled
            bluetoothEnabled = !!(data && data.bluetooth && data.bluetooth.enabled)
            if (!bluetoothEnabled) {
                if (bluetoothConnectedNames.length > 0) bluetoothConnectedNames = []
                bluetoothHeadphoneBattery = null
            } else if (!bluetoothWasEnabled) refreshBluetoothStatus()
            if (data && data.language && boxLanguage !== data.language) {
                boxLanguage = data.language
                root.refreshHomeVisibleCategories(true)
            }
            if (data && data.player && data.player.seek_step_seconds) seekStepSeconds = data.player.seek_step_seconds
            volumeStepPercent = data && [1, 2, 5, 10].indexOf(Number(data.volume_step_percent)) >= 0 ? Number(data.volume_step_percent) : 5
            seekStepButtonsVisible = !(data && data.player && data.player.seek_buttons === "off")
            playerMode = data && data.player && data.player.mode ? data.player.mode : "dedicated"
            root.playerBootInfoReady = true
            root.restorePlayerAfterUIRestart()
            coverLaunchEnabled = !(data && data.player && data.player.cover_launch_animation === "off")
            showSourceBadges = !!(data && data.player && data.player.source_badges === "on")
            showListeningBadges = !!(data && data.player && data.player.listening_badges === "on")
            miniPlayerSize = data && data.player && (data.player.mini_player_size === "slim" || data.player.mini_player_size === "compact") ? data.player.mini_player_size : "standard"
            playerVisualizerStyle = data && data.player && data.player.visualizer_style ? data.player.visualizer_style : "off"
            playerVisualizerIntensity = data && data.player && data.player.visualizer_intensity ? data.player.visualizer_intensity : "normal"
            playerVisualizerPlacement = data && data.player && data.player.visualizer_placement ? data.player.visualizer_placement : "cover"
            karaokeEnabled = !!(data && data.player && data.player.karaoke_enabled)
            karaokeDisplay = data && data.player && data.player.karaoke_display ? data.player.karaoke_display : "ball"
            karaokeShowPrevious = !(data && data.player && data.player.karaoke_show_previous === false)
            karaokeShowNext = !(data && data.player && data.player.karaoke_show_next === false)
            if (!karaokeEnabled) {
                karaokeViewOpen = false
                karaokeTrackKey = ""
                var noLyrics = ({"available": false, "sync_type": "none", "lines": []})
                if (!root.samePollPayload(karaokeLyrics, noLyrics)) karaokeLyrics = noLyrics
            }
            var cd = data && data.content_display
            root.classicHome = !!(cd && cd.classic_home)
            root.classicSymbolRail = cd?.classic_symbol_rail || "left"
            root.classicSymbolRailOnly = !!cd?.classic_symbol_rail_only
            root.classicLayout = cd?.classic_layout || "stage"
            root.categoryCards = !!cd?.category_cards
            root.categoryCardsLayout = cd?.category_cards_layout || "three"
            root.applyStartCategory()
            root.parentHoldMs = 1000 * (cd?.parent_hold_seconds || 3)
            var symbols = (cd && cd.classic_categories) || {}
            if (!root.samePollPayload(root.classicSymbols, symbols)) root.classicSymbols = symbols
            var hiddenCategories = cd?.classic_hidden_categories ?? null
            if (!root.samePollPayload(root.classicHiddenCategories, hiddenCategories)) root.classicHiddenCategories = hiddenCategories
            var groupTargets = cd?.community_category_targets || {}
            var appTargets = cd?.community_app_targets || {}
            var categoryOrder = cd?.home_category_order || []
            if (!root.samePollPayload(root.communityCategoryTargets, groupTargets) || !root.samePollPayload(root.communityAppTargets, appTargets) || !root.samePollPayload(root.homeCategoryOrder, categoryOrder)) {
                root.communityCategoryTargets = groupTargets
                root.communityAppTargets = appTargets
                root.homeCategoryOrder = categoryOrder
                root.refreshHomeVisibleCategories(true)
            }
            contentDisplayMode = (cd && cd.mode) ? cd.mode : "vertical"
            mediaSearchEnabled = !!(cd && cd.search_enabled)
        }, function() {})
    }

    // A configured medium may override the box-wide layout for the
    // intermediate view it opens. Missing/"inherit" means: keep the global
    // setting. Per-media-type overrides remain unused until all matching
    // views can consume them consistently.
    function normalizedMediumDisplayMode(mode) {
        return mode === "vertical" || mode === "horizontal" || mode === "coverflow" ? mode : ""
    }
    function currentBrowseDisplayModeOverride() {
        var top = root.spotifyBrowseStack.length > 0 ? root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1] : null
        return top ? root.normalizedMediumDisplayMode(top.display_mode) : ""
    }
    function browseDisplayModeOverride(mode) {
        if (mode !== undefined && mode !== null) return root.normalizedMediumDisplayMode(mode)
        return root.currentBrowseDisplayModeOverride()
    }
    function resolveDisplayMode(mediaType, mediumOverride) {
        var mode = root.normalizedMediumDisplayMode(mediumOverride)
        return mode || root.contentDisplayMode || "vertical"
    }
    function categoryDisplayMode(category) {
        var rows = category && category.rows ? category.rows : []
        var mediumOverride = rows.length === 1 ? (rows[0].display_mode || "") : ""
        return root.resolveDisplayMode("albums", mediumOverride)
    }

    // Cover Flow tier helpers (ROADMAP.md §16), shared by both consumers
    // (the category view and the Spotify artist->album browse view) so
    // the tier-2 (4-9 items) and tier-3 (10+ items) selection/tilt math
    // can't drift out of sync between the two -- only the surrounding
    // QML markup (different field names, different tap actions) has to
    // be duplicated, since this Qt/QML toolchain does not support a
    // reusable inline `component` (confirmed: qmllint 6.8.2 rejects the
    // `component Name: Type {}` syntax outright, even in a minimal
    // reproduction) and a separate imported .qml file would need its own
    // large surface of passed-through properties/callbacks for no real
    // benefit here.
    //
    // coverflowTiltAngle: §16.1/§16.2's "neighbouring covers tilted
    // consistently, angled toward the selected item" -- a real Y-axis
    // Rotation (see the "transform: Rotation" usage below), not just
    // scale/opacity.
    function coverflowTiltAngle(index, selectedIndex) {
        if (index === selectedIndex) return 0
        // Phase 11 hardware-acceptance round 2, §6: classic iPod/iTunes
        // Cover Flow reference range (55-65 degrees), not a subtle tilt --
        // rotation/perspective is meant to be the defining effect here,
        // not scale/opacity.
        return index < selectedIndex ? root.coverflowTiltDegrees : -root.coverflowTiltDegrees
    }
    // coverflowRowCardWidth: §16.2's "all available covers should fit
    // sensibly across the available screen width... no endless carousel
    // behaviour" for the 4-9 item tier -- caps the per-card width so
    // `count` cards (plus spacing) always fit `availableWidth` exactly,
    // instead of scrolling, while never exceeding the normal card size.
    function coverflowRowCardWidth(availableWidth, count, spacing, maxCardWidth) {
        if (count <= 0) return maxCardWidth
        var fitted = (availableWidth - spacing * (count - 1)) / count
        return Math.max(64, Math.min(maxCardWidth, fitted))
    }
    // coverflowDragSelect: §16.2's "drag/touch may move selection
    // smoothly" for the non-scrolling 4-9 tier (which has no Flickable/
    // ListView to snap for it) -- a plain horizontal drag distance,
    // thresholded per card width, converted into a selectedIndex delta,
    // clamped to the valid range. Positive return = move selection right.
    function coverflowDragSelect(deltaX, cardWidth, selectedIndex, count) {
        if (cardWidth <= 0) return selectedIndex
        var steps = -Math.round(deltaX / cardWidth)
        return Math.max(0, Math.min(count - 1, selectedIndex + steps))
    }

    // speakText is the one, provider-neutral tap-to-speak entry point (see
    // docs "Tap auf sichtbaren Text -> Text vorlesen, kein Öffnen"): it
    // never decides by media kind/provider, only by whether TTS is on and
    // the tapped item actually has a pre-registered speech source (see
    // HomeItem.SpeechSourceType/Ref, set from Capabilities.CanTTS
    // server-side). Reuses the existing on-demand /api/speak path (cache
    // hit plays immediately, a miss synthesizes once, HIGH priority) --
    // no separate TTS logic here. "speaking" just debounces rapid repeat
    // taps into one in-flight request, it never blocks playback commands.
    // Reading names: a swipe that comes to rest on a cover says its name.
    function coverRested(list) {
        if (!extras.read_names) return
        coverNameTimer.list = list
        coverNameTimer.restart()
    }
    function coverMoving() { coverNameTimer.stop() }

    // Endless lists: a drag past one end goes on at the other. The model stays
    // as it is; short lists do not wrap.
    function coverDragEnded(list) {
        if (!extras.cover_loop || list.count <= 3 || Math.abs(list.horizontalOvershoot) < 40) return
        var index = list.horizontalOvershoot > 0 ? 0 : list.count - 1
        // The swing of the drag starts after this signal and would carry the
        // list on from the new place: stop it first, then jump.
        Qt.callLater(function() {
            list.cancelFlick()
            list.currentIndex = index
            list.positionViewAtIndex(index, ListView.Center)
            root.coverRested(list)
        })
    }

    // Full screen: the header slides out. It is back as soon as the covers go.
    property bool coverFullscreenWanted: false
    readonly property bool coverFullscreen: coverFullscreenWanted && extras.cover_fullscreen === true
        && !playerView && !parentalLocked && (activeCategoryId !== "" || spotifyBrowseStack.length > 0)
    onCoverFullscreenChanged: if (!coverFullscreen) coverFullscreenWanted = false
    function coverSwipe(distance) {
        if (distance < -60) coverFullscreenWanted = true
        else if (distance > 60) coverFullscreenWanted = false
    }
    Timer {
        id: coverNameTimer
        objectName: "cover-name-timer"
        interval: 900
        property var list: null
        onTriggered: {
            if (!list || !list.visible || list.moving || !root.extras.read_names) return
            if (root.parentalLocked || root.screensaverActive || root.standbyBlack || root.playerView || root.pending) return
            var item = list.model ? list.model[list.currentIndex] : null
            if (!item || !(item.capabilities && item.capabilities.can_tts)) return
            root.speakText(item.speech_source_type, item.speech_source_ref, item.title, root.extras.read_names === "keep")
        }
    }

    function speakText(sourceType, sourceRef, text, keepMusic) {
        if (!ttsEnabled || speaking || !sourceType || !text) return
        speaking = true
        requestJson("POST", "/api/speak", {"source_type": sourceType, "source_ref": sourceRef || "", "text": text, "keep_music": keepMusic === true}, function() {
            speaking = false
        }, function() {
            speaking = false
        })
    }

    // "apps" or "system" while the box updates these: the display asks to wait.
    property string updateWait: ""
    function applyUpdateWait(kind) {
        if (kind !== "" && root.updateWait === "" && !root.standbyBlack) root.wakeDisplay()
        root.updateWait = kind
        if (kind !== "") updateWaitExpiry.restart()
        else updateWaitExpiry.stop()
    }
    // Without an answer of the core the display must not stay covered.
    Timer { id: updateWaitExpiry; interval: 15000; onTriggered: root.updateWait = "" }

    // The backend adds ha_pairing to /api/ui-state for this local process
    // only, so the one-time code arrives with the ui-state poll that already
    // runs every 500 ms instead of a second timer of its own.
    function applyHAPairingDisplay(remote) {
        var expiresAt = Number(remote && remote.expires_at_ms || 0)
        if (!remote || Date.now() >= expiresAt) {
            root.haPairingCode = ""
            root.haPairingWaiting = false
            return
        }
        var title = String(remote.title || "")
        var body = String(remote.message || "")
        if (title === "Home Assistant koppeln" && /^Code: [0-9]{6}/.test(body)) {
            root.haPairingWaiting = false
            root.haPairingCode = body.slice(6, 12)
        } else if (title === "Home Assistant: Warte auf Kopplung") {
            root.haPairingCode = ""
            root.haPairingWaiting = true
        }
    }

    property double rfidPlayerGeneration: 0
    function presentRFIDPlayer(data) {
        if (!root.startupAutostartChecked || root.startupAutostartLoading) return
        var generation = Number(data && data.rfid_player_generation || 0)
        if (!generation) { root.rfidPlayerGeneration = 0; return }
        if (generation === root.rfidPlayerGeneration || data.ha_pairing) return
        root.rfidPlayerGeneration = generation
        // Do not interrupt an interactive app or pairing; keep its existing priority.
        if (root.gamesView || root.coloringBookView || root.galleryView
                || root.pianoView || root.tonstudioView) return
        root.cancelCoverLaunch()
        if (!root.playerView) {
            root.navPush()
            root.playerView = true
        }
        root.playerQueueViewOpen = false
    }

    // UI-state polls can overlap (500ms). Discard only the Sendspin
    // portion of old snapshots, not unrelated pairing/standby messages.
    function applySendspinSnapshot(data, sequence, generation) {
        if (root.sendspinControlPending || generation !== root.sendspinControlGeneration
                || sequence <= root.sendspinPollApplied) return
        root.sendspinPollApplied = sequence
        root.sendspinActive = !!(data && data.sendspin_active)
        root.sendspinTitle = data && data.sendspin_title ? String(data.sendspin_title) : "Music Assistant"
        root.sendspinArtist = data && data.sendspin_artist ? String(data.sendspin_artist) : ""
        root.sendspinArtwork = data && data.sendspin_artwork ? String(data.sendspin_artwork) : ""
        root.sendspinState = data && data.sendspin_state ? String(data.sendspin_state) : ""
        root.sendspinPosition = root.sendspinActive ? Number(data.sendspin_position_seconds || 0) : 0
        root.sendspinDuration = root.sendspinActive ? Number(data.sendspin_duration_seconds || 0) : 0
        var maIdentity = root.sendspinActive ? String(data.sendspin_media_id || root.sendspinTitle) + "|" + root.sendspinDuration : ""
        var maSampleKey = root.sendspinActive ? String(data.sendspin_sample_ms || 0) + "|" + maIdentity + "|" + root.sendspinState + "|" + root.sendspinPosition : ""
        if (!root.sendspinActive) {
            root.sendspinProgressClock = null
            root.sendspinSampleKey = ""
        } else if (maSampleKey !== root.sendspinSampleKey) {
            root.sendspinProgressClock = ProgressClock.reconcile(
                root.sendspinProgressClock, root.sendspinPosition, Date.now(),
                root.sendspinState === "playing", maIdentity, root.sendspinDuration, false)
            root.sendspinSampleKey = maSampleKey
        }
        if (root.sendspinActive && data.sendspin_volume_known) {
            root.sendspinVolumeKnown = true
            root.sendspinVolume = Number(data.sendspin_volume)
        } else if (!root.sendspinActive) {
            root.sendspinVolumeKnown = false
        }
        root.maybeOpenMusicAssistantPlayer()
    }

    function refreshUIState() {
        if (root.periodicPollsInFlight["/api/ui-state"]) return
        var sendspinSequence = ++root.sendspinPollIssued
        var sendspinGeneration = root.sendspinControlGeneration
        root.requestPeriodicPoll("/api/ui-state", function(data) {
            var generation = Number(data && data.restart_generation || 0)
            if (uiRestartGeneration < 0) uiRestartGeneration = generation
            else if (generation !== uiRestartGeneration) {
                // Distinguish intentional UI restarts from unexpected exits.
                console.warn("MUPIBOX_UI_RESTART_REQUESTED: generation "
                             + uiRestartGeneration + " -> " + generation)
                Qt.quit()
            }

            var activityGeneration = Number(data && data.activity_generation || 0)
            var activityChanged = root.uiActivityGeneration >= 0
                                  && activityGeneration !== root.uiActivityGeneration
            root.uiActivityGeneration = activityGeneration
            // A thawed UI may miss the activity counter transition while it
            // is frozen. Always reset its own idle/black-display state when
            // backend standby ends, even if the counter did not change.
            var leavingStandby = root.standbyBlack && !(data && data.standby)
            if (activityChanged || leavingStandby) root.wakeDisplay()
            root.standbyBlack = !!(data && data.standby)
            root.applyUpdateWait(data && data.updating ? String(data.updating) : "")
            var nextAlarm = data && data.alarm ? data.alarm : null
            if (!root.samePollPayload(root.ringingAlarm, nextAlarm)) {
                if (nextAlarm && !root.ringingAlarm) root.wakeDisplay()
                root.ringingAlarm = nextAlarm
            }
            root.alarmDue = !!(data && data.alarm_due)
            var playingNow = !!(data && data.playing)
            root.updateIdlePlayback(playingNow)
            root.applySendspinSnapshot(data, sendspinSequence, sendspinGeneration)
            var nextProfiles=data && data.touch_profiles ? data.touch_profiles : ({mode:"off",active:"",profiles:[]})
            var previousProfile=root.touchProfiles.active
            var previousMode=root.touchProfiles.mode
            if (!root.samePollPayload(root.touchProfiles, nextProfiles)) root.touchProfiles=nextProfiles
            var asked=String(nextProfiles.asked && nextProfiles.asked.id || "")
            if (asked !== root.askedProfileID) {
                root.askedProfileID=asked
                if (asked) profileSwitcher.ask(asked)
                else if (profileSwitcher.asked) profileSwitcher.close()
            }
            if (previousMode!=="off" && previousProfile!==nextProfiles.active && !profileSwitcher.busy) root.resetProfileNavigation()
            if (!root.profileSwitcherVisible && profileSwitcher.opened && !profileSwitcher.busy) profileSwitcher.close()
            if (sleepTimerDialog.opened && !sleepTimerDialog.busy && (root.standbyBlack || root.screensaverActive || (root.parentalLocked && root.timedPoweroffRemaining === 0) || !root.touchSleepEnabled)) sleepTimerDialog.close()
            statusBarApps.revision = Number(data && data.statusbar_revision || 0)
            var captureGeneration=Number(data && data.screenshot_generation || 0)
            root.handleScreenshotGeneration(captureGeneration, captureGeneration > 0 && captureGeneration === Number(data && data.screenshot_player_only || 0))
            root.applyHAPairingDisplay(data && data.ha_pairing ? data.ha_pairing : null)
            root.phoneState = data && data.phone ? data.phone : null
            if (data && data.rfid_app_pending && !data.ha_pairing) root.claimRFIDApp()
            else root.presentRFIDPlayer(data)
            if (data && data.community_timer_pending && !data.rfid_app_pending && !data.ha_pairing) root.claimCommunityTimer()

            var remote = data && data.message ? data.message : null
            var id = Number(remote && remote.id || 0)
            if (id > 0 && id !== remoteMessageID) {
                remoteMessageID = id
                var expiresAt = Number(remote.expires_at_ms || 0)
                if (!expiresAt || Date.now() <= expiresAt) {
                    var title = String(remote.title || "").trim()
                    var body = String(remote.message || "").trim()
                    var text = title !== "" ? title + ": " + body : body
                    if (remote.kind === "not_in_library") text = root.trUi("profile.not_in_library").replace("{name}", title)
                    if (remote.kind === "address" && /^https?:\/\//.test(body)) {
                        var host = body.replace(/^https?:\/\//, "").replace(/[:\/].*$/, "")
                        addressCard.show(body, root.apiBase + "/api/admin-link-qr?host=" + encodeURIComponent(host), Number(remote.duration_ms || 10000))
                    } else if (title === "Home Assistant koppeln" && /^Code: [0-9]{6}/.test(body)) {
                        root.haPairingWaiting = false
                        root.haPairingCode = body.slice(6, 12)
                        haPairingTimer.interval = Math.max(1000, Math.min(300000, expiresAt - Date.now()))
                        haPairingTimer.restart()
                    } else if (title === "Home Assistant: Warte auf Kopplung") {
                        root.haPairingCode = ""
                        root.haPairingWaiting = true
                        haPairingTimer.interval = Math.max(1000, Math.min(60000, expiresAt - Date.now()))
                        haPairingTimer.restart()
                    } else if (text !== "") showMessage(text, Number(remote.duration_ms || 8000))
                }
            }
        }, function() {})
    }

    // markNetworkUnavailable is the shared "we don't currently have
    // confirmation of connectivity" path for refreshSystem's two failure
    // shapes (an explicit online:false response, and a request that failed
    // outright) -- see networkOfflineSince's doc comment above for the
    // full policy.
    function markNetworkUnavailable() {
        vpnConnected = false
        var now = Date.now()
        if (networkOfflineSince === 0) networkOfflineSince = now
        if (now - networkOfflineSince >= networkOfflineThresholdMs) networkOnline = false
        markInternetUnavailable(now)
        markSpotifyUnready(now)
        markAudibleUnready(now)
        tidalReady = false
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

    function refreshSystem() {
        root.requestPeriodicPoll("/api/system", function(data) {
            root.powerWarning = !!(data && data.power && data.power.recent)
            root.poweringOff = !!(data && data.powering_off)
            var reportedOnline = data && data.online !== undefined ? data.online : true
            // An older backend without the fields: internet follows the
            // interface state and Spotify follows internet, as before.
            var reportedInternet = data && data.internet !== undefined ? !!data.internet : reportedOnline
            var reportedSpotify = data && data.spotify_ready !== undefined ? !!data.spotify_ready : reportedInternet
            // Older backends have no audible_ready; preserve their internet rule.
            var reportedAudible = data && data.audible_ready !== undefined ? !!data.audible_ready : reportedInternet
            var reportedTIDAL = !!(data && data.tidal_ready)
            var now = Date.now()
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
            vpnConnected = !!(data && data.vpn_connected)
            var nextWifiStatus = data && data.wifi ? data.wifi : {"connected": false, "quality_percent": 0, "ipv4": ""}
            if (!root.samePollPayload(nextWifiStatus, wifiStatus)) wifiStatus = nextWifiStatus
            var nextNetworkStatus = data && data.network ? data.network : {"connected": false, "type": "", "interface": "", "ipv4": ""}
            if (!root.samePollPayload(nextNetworkStatus, networkStatus)) networkStatus = nextNetworkStatus
        }, function() {
            markNetworkUnavailable()
        })
    }

    // MuPiHAT telemetry changes slowly (voltage/current), so this is on its
    // own low-frequency timer rather than riding along with refreshSystem --
    // never read hardware directly from QML, always through the backend's
    // cached GET /api/mupihat/status (see internal/server/mupihat_status.go).
    // The status bar reads only these fields. Voltage, current, temperature
    // and last_update change on every poll and would otherwise repaint both
    // battery canvases and redraw the screen every five seconds.
    function batteryViewKey(status) {
        var s = status || {}
        return [s.enabled === true, s.hardware_available === true, s.battery_present === true,
                s.battery_percent, s.charging === true, s.external_power === true].join("|")
    }

    function refreshMuPiHAT() {
        requestJson("GET", "/api/mupihat/status", null, function(data) {
            if (!data) return

            // A transient I2C/system-agent read failure must not make the
            // battery disappear from the status bar. Keep the last known
            // good telemetry until a valid reading arrives. Explicit,
            // successful state changes (MuPiHAT disabled or battery really
            // absent while hardware is reachable) still update immediately.
            var transientReadFailure = data.enabled === true
                    && data.hardware_available !== true
                    && String(data.error || "") !== ""
            if (transientReadFailure && root.batteryKnown())
                return

            if (root.batteryViewKey(data) !== root.batteryViewKey(mupihatStatus)) mupihatStatus = data
        }, function() {
            // Network/backend hiccup: if we already have a real battery
            // reading, retain it rather than flashing the icon away.
            if (!root.batteryKnown()) {
                var unreachable = {"enabled": false, "hardware_available": false, "battery_present": false, "battery_percent": null, "charging": false, "external_power": false, "error": "unreachable"}
                if (root.batteryViewKey(unreachable) !== root.batteryViewKey(mupihatStatus)) mupihatStatus = unreachable
            }
        })
    }

    function refreshAudioAnalysis() {
        if (audioAnalysisRequestRunning || root.effectivePlayerVisualizerStyle() === "off") return
        audioAnalysisRequestRunning = true
        requestJson("GET", "/api/audio-analysis", null, function(data) {
            audioAnalysis = data || {"available": false, "bands": [], "waveform": [], "age_ms": -1}
            audioAnalysisRequestRunning = false
        }, function() {
            audioAnalysis = {"available": false, "rms": 0, "peak": 0, "transient": 0, "bands": [], "waveform": [], "age_ms": -1, "source": "pipewire-bus"}
            audioAnalysisRequestRunning = false
        })
    }

    // Polls return a fresh object every time, and reassigning a var property
    // re-runs every binding on it and redraws, even when nothing changed. The
    // polled payloads are small, so compare them first.
    function samePollPayload(a, b) {
        return JSON.stringify(a) === JSON.stringify(b)
    }

    // The core increments playback_session only when a new selection is
    // accepted. Routine progress polls, seeking and automatic chapters don't.
    property bool localPlaybackObserved: false
    property bool spotifyPlaybackObserved: false
    function localPlaybackStarted(previous, current) {
        if (!current || current.state !== "playing" || !(current.queue || []).length) return false
        var wasActive = previous && (previous.state === "playing" || previous.state === "paused")
        var beforeSession = Number(previous && previous.playback_session || 0)
        var afterSession = Number(current.playback_session || 0)
        if (beforeSession > 0 && afterSession > 0) return beforeSession !== afterSession
        // Compatibility for older /api/status responses without a session ID.
        if (!wasActive) return true
        var beforeQueue = previous.queue || []
        var afterQueue = current.queue || []
        var beforeFirst = beforeQueue.length ? beforeQueue[0] : ({})
        var afterFirst = afterQueue.length ? afterQueue[0] : ({})
        return String(previous.folder_id || "") !== String(current.folder_id || "")
            || String(beforeFirst.provider || "") !== String(afterFirst.provider || "")
            || String(beforeFirst.id || beforeFirst.path || "") !== String(afterFirst.id || afterFirst.path || "")
    }
    function spotifyPlaybackStarted(previous, current) {
        if (!current || !current.playing) return false
        // A song change, seek or pause/resume must not steal display focus.
        // A new verified external context also counts as a remote start.
        // An old paused Spotify session can be replaced while local is
        // the active source, e.g. via Spotify Connect.
        return !(previous && (previous.playing || previous.paused))
            || (root.activeSource !== "spotify" && !(previous && previous.playing))
            || (!!current.externally_originated && previous &&
                (!previous.externally_originated ||
                 String(current.known_content_uri || "") !== String(previous.known_content_uri || "")))
    }
    function presentExternallyStartedPlayback(forceSpotify) {
        if (!root.startupAutostartChecked || root.startupAutostartLoading) return
        if (!root.playerBootLocalReady || !root.playerBootSpotifyReady || !root.playerBootInfoReady) return
        if ((!forceSpotify && root.playerMode !== "dedicated") || root.playerView) return
        // Games, Community Apps and other interactive views keep priority.
        if (root.gamesView || root.coloringBookView || root.galleryView
                || root.pianoView || root.tonstudioView) return
        root.navPush()
        root.playerView = true
        root.playerQueueViewOpen = false
    }

    function refreshStatus() {
        if (statusRequestRunning) return
        statusRequestRunning = true
        requestJson("GET", "/api/status", null, function(data) {
            var remoteStart = root.localPlaybackObserved && root.localPlaybackStarted(root.playerState, data)
            // While playing, keep assigning: onPlayerStateChanged re-anchors
            // the position interpolation on every poll.
            if (data && (data.state === "playing" || !root.samePollPayload(data, playerState)))
                playerState = data
            root.reconcileActiveSourceFromLocal()
            root.reconcileInitialActiveSource()
            root.playerBootLocalReady = true
            root.restorePlayerAfterUIRestart()
            root.localPlaybackObserved = true
            if (remoteStart) root.presentExternallyStartedPlayback()
            statusRequestRunning = false
        }, function() {
            // Spotify can still be playable even when local /api/status
            // fails. Do not block startup Player recovery on that poll.
            root.playerBootLocalReady = true
            root.restorePlayerAfterUIRestart()
            backendOnline = false
            statusRequestRunning = false
            tryApi(0, function() {
                refreshHome()
            }, function() {})
        })
    }

    function command(payload) {
        if (pending || !backendOnline) return
        pending = true
        requestJson("POST", "/api/command", payload, function(data) {
            if (payload && ["seek", "previous", "next", "folder", "radio", "podcast", "item", "stop"].indexOf(payload.action) !== -1)
                root.localProgressForceReset = true
            playerState = data || playerState
            root.reconcileActiveSourceFromLocal()
            // Explicit forward action (§4: "ACTIVE SOURCE must remain
            // known while PAUSED" / "only an explicit source change / new
            // playback action should replace the active source") --
            // Starting a folder or radio station always makes local the
            // active source immediately. The full-screen Player is used on
            // every UI size; uiSize only controls visual sizing, never
            // whether the Player exists.
            if (payload && (payload.action === "folder" || payload.action === "radio" || payload.action === "podcast")) root.activeSource = "local"
            // Remote Radio and Podcast streams use the same native full-screen
            // Player shell as local media; only their queue/provider semantics
            // differ in the backend.
            if (payload && (payload.action === "folder" || payload.action === "radio" || payload.action === "podcast") && !root.playerView) { root.navPush(); playerView = true; playerQueueViewOpen = false }
            pending = false
        }, function(status, xhr) {
            pending = false
            root.cancelCoverLaunch()
            showMessage(root.trUi(root.nasPlaybackError(xhr) ? "playback.nas_unavailable" : "common.command_failed"))
        })
    }

    function ardSoundsPlay(episodeID, showRef) {
        if (pending || !backendOnline || !episodeID) return
        pending = true
        requestJson("POST", "/api/ard-sounds/play", {"episode_id": episodeID, "show_ref": showRef || ""}, function(data) {
            playerState = data && data.status ? data.status : playerState
            root.activeSource = "local"
            if (!root.playerView) { root.navPush(); playerView = true; playerQueueViewOpen = false }
            pending = false
        }, function() {
            pending = false
            root.cancelCoverLaunch()
            showMessage(root.trUi("playback.ard_failed"))
        })
    }

    function audiblePlay(asin) {
        if (pending || !backendOnline || !asin) return
        pending = true
        requestJson("POST", "/api/audible/play", {"asin": asin}, function(data) {
            playerState = data && data.status ? data.status : playerState
            root.activeSource = "local"
            if (!root.playerView) { root.navPush(); playerView = true; playerQueueViewOpen = false }
            pending = false
        }, function() {
            pending = false
            root.cancelCoverLaunch()
            showMessage(root.trUi("playback.audible_failed"))
        })
    }

    function resumeMedia(target) {
        if (pending || !backendOnline || !target) return
        pending = true
        requestJson("POST", "/api/resume", target, function(data) {
            var provider = data && data.provider ? data.provider : ""
            var status = data && data.status ? data.status : {}
            if (provider === "spotify") {
                root.spotifyProgressForceReset = true
                spotifyState = status
                root.activeSource = "spotify"
                var container = root.parseSpotifyContainerURI(target.context_id || "")
                if (container) {
                    root.spotifyActiveContentType = container.type
                    root.spotifyActiveContentId = container.id
                    root.spotifyQueueItems = []
                    root.spotifyQueueComplete = true
                    root.spotifyQueueIncompleteReason = ""
                    root._spotifyQueueLoadedFor = ""
                } else {
                    root.clearSpotifyActiveContent()
                }
            } else {
                root.localProgressForceReset = true
                playerState = status
                root.activeSource = "local"
            }
            if (!root.playerView) { root.navPush(); playerView = true; playerQueueViewOpen = false }
            pending = false
        }, function(status, xhr) {
            pending = false
            root.cancelCoverLaunch()
            showMessage(root.nasPlaybackError(xhr) ? root.trUi("playback.nas_unavailable")
                        : (status === 409 ? root.trUi("spotify.resume_account_mismatch")
                        : root.trUi("playback.resume_failed")))
        }, target.provider === "spotify" && String(target.context_id||"").indexOf("spotify:playlist:")===0 ? 60000 : 48000)
    }

    property bool spotifyPending: false
    // Spotify/Soloist may accept Play and then skip or stop a restricted
    // track. Verify the actual status rather than trusting HTTP 200.
    property string spotifyTrackProbeURI: ""
    property int spotifyTrackProbeRetry: 0
    function verifySpotifySelectedTrack(data) {
        if (!root.spotifyTrackProbeURI) return
        if (data && data.buffering && root.spotifyTrackProbeRetry === 0) {
            root.spotifyTrackProbeRetry = 1
            spotifyTrackPlayProbe.restart()
            return
        }
        var requested = root.spotifyTrackProbeURI
        root.spotifyTrackProbeURI = ""
        if (!root.showSpotifyBar || !data) return
        if (!data.connected) {
            root.showMessage(root.trUi("spotify.not_connected"))
            return
        }
        if ((data.playing || data.paused) && data.track && data.track.uri === requested) return
        root.showMessage(root.trUi("spotify.track_failed"))
    }
    Timer {
        id: spotifyTrackPlayProbe
        interval: 5000
        repeat: false
        onTriggered: {
            if (!root.spotifyTrackProbeURI) return
            root.requestJson("GET", "/api/spotify/status", null, root.verifySpotifySelectedTrack,
                function() { root.spotifyTrackProbeURI = "" })
        }
    }
    // The box also starts albums on its own (card, button, resume). Two
    // reports in a row count, so one late report cannot undo a fresh tap and
    // a wrong list still corrects itself.
    function followSpotifyContext(previous, current) {
        if (!current || current.externally_originated || !(current.playing || current.paused)) return
        var uri = String(current.context_uri || "")
        if (uri === "" || !previous || uri !== String(previous.context_uri || "")) return
        var container = root.parseSpotifyContainerURI(uri)
        if (!container) {
            if (root.spotifyActiveContentType !== "") root.clearSpotifyActiveContent()
        } else if (root.spotifyActiveContentType !== container.type || root.spotifyActiveContentId !== container.id) {
            root.clearSpotifyActiveContent()
            root.spotifyActiveContentType = container.type
            root.spotifyActiveContentId = container.id
            if (root.playerQueueViewOpen) root.ensureSpotifyQueueItems(container.type, container.id)
        }
    }
    function refreshSpotify() {
        root.requestPeriodicPoll("/api/spotify/status", function(data) {
            var remoteStart = root.spotifyPlaybackObserved && root.spotifyPlaybackStarted(root.spotifyState, data)
            root.followSpotifyContext(spotifyState, data)
            if (data && (data.playing || !root.samePollPayload(data, spotifyState)))
                spotifyState = data
            root.reconcileActiveSourceFromSpotify()
            root.reconcileInitialActiveSource()
            root.playerBootSpotifyReady = true
            root.restorePlayerAfterUIRestart()
            root.spotifyPlaybackObserved = true
            if (remoteStart) root.presentExternallyStartedPlayback(!!data.externally_originated)
            if (data && data.externally_originated && (data.playing || data.paused)) {
                var container = root.parseSpotifyContainerURI(data.known_content_uri)
                if (!container) {
                    if (root.spotifyActiveContentType !== "") root.clearSpotifyActiveContent()
                } else if (root.spotifyActiveContentType !== container.type || root.spotifyActiveContentId !== container.id) {
                    root.clearSpotifyActiveContent()
                    root.spotifyActiveContentType = container.type
                    root.spotifyActiveContentId = container.id
                    if (root.playerQueueViewOpen) root.ensureSpotifyQueueItems(container.type, container.id)
                }
            }
        }, function() {
            // A Spotify outage must not hide a playing local session
            // after the Qt UI has been restarted for Display-Off.
            root.playerBootSpotifyReady = true
            root.restorePlayerAfterUIRestart()
        })
    }
    function spotifyCommand(payload) {
        if (spotifyPending || !backendOnline) return
        if (payload && payload.action !== "volume") {
            spotifyTrackPlayProbe.stop()
            root.spotifyTrackProbeURI = ""
        }
        spotifyPending = true
        requestJson("POST", "/api/spotify/command", payload, function(data) {
            if (payload && ["seek", "previous", "next", "play", "stop"].indexOf(payload.action) !== -1)
                root.spotifyProgressForceReset = true
            spotifyState = data || spotifyState
            root.reconcileActiveSourceFromSpotify()
            // Explicit forward action (§4), matches command()'s folder/
            // radio case above -- starting Spotify playback always makes
            // Spotify the active source immediately.
            if (payload && payload.action === "play") {
                root.activeSource = "spotify"
                // §4: capture the known content context (album/playlist/show)
                // this play action started, if any -- a bare track URI or
                // anything else parses to null, correctly clearing any
                // previous context rather than leaving it stale.
                var container = root.parseSpotifyContainerURI(payload.uri)
                if (container) {
                    // Switching to a genuinely different container (not
                    // just a new track within the same one, e.g. Album A
                    // -> Album B) must drop the previous container's
                    // cached track list immediately, not just once the
                    // queue view is next opened -- otherwise a queue view
                    // already open at the moment of the switch would keep
                    // showing Album A's stale tracks.
                    if (root.spotifyActiveContentType !== container.type || root.spotifyActiveContentId !== container.id) {
                        root.spotifyQueueItems = []
                        root.spotifyQueueComplete = true
                        root.spotifyQueueIncompleteReason = ""
                        root._spotifyQueueLoadedFor = ""
                    }
                    root.spotifyActiveContentType = container.type
                    root.spotifyActiveContentId = container.id
                } else {
                    root.clearSpotifyActiveContent()
                }
            }
            // §15 unified full-screen Player: starting Spotify playback
            // opens the same shell local media/radio already open,
            // instead of leaving Spotify on the small bottom bar only.
            if (payload && payload.action === "play" && !root.playerView) { root.navPush(); playerView = true; playerQueueViewOpen = false }
            if (payload && payload.action === "play" && payload.skip_to_uri) {
                root.spotifyTrackProbeURI = payload.skip_to_uri
                root.spotifyTrackProbeRetry = 0
                spotifyTrackPlayProbe.restart()
            }
            spotifyPending = false
        }, function(status) {
            spotifyPending = false
            root.cancelCoverLaunch()
            // 409: the box is not a signed-in Spotify Connect device yet (see
            // POST /api/spotify/command); 429: Web API rate limited.
            showMessage(status === 409 ? root.trUi("spotify.select_device")
                        : root.trUi("spotify.command_failed"))
        }, payload && payload.action === "play" && String(payload.uri||"").indexOf("spotify:playlist:")===0 ? 60000 : undefined)
    }

    // Unified accessors so the single player bar can show either the local
    // player or an active Spotify Connect session (see showSpotifyBar) --
    // arbitration in internal/server already keeps the two mutually
    // exclusive, this just decides what the shared bar renders/sends.
    function currentDisplayTitle() {
        if (root.sendspinDisplayed) return root.sendspinTitle || "Music Assistant"
        if (root.showSpotifyBar) return (spotifyState.track && spotifyState.track.name) || "Spotify Connect"
        if (root.isRadioActive()) {
            var parts = root.radioNowPlayingParts()
            if (parts && parts.title) return parts.title
        }
        var track = root.currentTrack()
        return track ? track.title : root.trUi("player.choose_media")
    }
    function currentDisplaySubtitle() {
        if (root.sendspinDisplayed) return root.sendspinArtist || "Music Assistant"
        if (root.showSpotifyBar) {
            var artists = spotifyState.track && spotifyState.track.artists
            return (artists && artists.length ? artists.join(", ") : "Spotify Connect")
        }
        if (root.isRadioActive()) {
            var parts = root.radioNowPlayingParts()
            if (parts && parts.artist) return parts.artist
            var radioTrack = root.currentTrack()
            return radioTrack ? radioTrack.title : "Radio"
        }
        return root.playerState.folder || root.trUi("player.idle_subtitle")
    }
    function currentDisplayStatusLine() {
        if (root.sendspinDisplayed) return "Music Assistant · " + root.trUi(root.sendspinState === "paused" ? "player.paused" : "player.playing")
        if (root.showSpotifyBar) return spotifyState.paused ? "Spotify · " + root.trUi("player.paused") : root.trUi("spotify.playback")
        var queue = root.playerState.queue || []
        if (!queue.length) return ""
        var states = {"playing": root.trUi("player.playing"), "paused": root.trUi("player.paused"), "stopped": root.trUi("player.stopped"), "error": root.trUi("player.error")}
        if (root.isRadioActive()) return "Live · " + (states[root.playerState.state] || "")
        return String(Number(root.playerState.index || 0) + 1) + " / " + String(queue.length) + " · " + (states[root.playerState.state] || "")
    }
    function currentCoverUrl() {
        if (root.sendspinDisplayed) return root.sendspinArtwork
        if (root.showSpotifyBar) return (spotifyState.track && spotifyState.track.cover) || ""
        return root.coverUrl(root.playerState.cover || "")
    }

    // FINAL PLAYER UX POLISH round, §1/§2: the fullscreen Player now
    // separates CONTEXT (top bar -- artist/series/station, never the
    // current track title) from the CURRENT PLAYING ITEM (right side --
    // album/playlist/collection, then the current title below it).
    // Deliberately separate from currentDisplayTitle/-Subtitle above,
    // which the mini bar still uses unchanged (its own, already-accepted
    // title+artist+status layout is out of scope for this round).
    //
    // currentContextLabel: TOP BAR.
    function currentContextLabel() {
        if (root.sendspinDisplayed) return root.sendspinArtist || "Music Assistant"
        if (root.showSpotifyBar) {
            var artists = spotifyState.track && spotifyState.track.artists
            return (artists && artists.length) ? artists.join(", ") : "Spotify Connect"
        }
        if (root.isRadioActive()) {
            var track = root.currentTrack()
            return track ? track.title : "Radio"
        }
        return root.playerState.folder || root.trUi("player.idle_subtitle")
    }
    // §2: best-effort parse of the backend's raw ICY "Artist - Title"
    // stream-title convention (see internal/audio.Snapshot.NowPlaying) --
    // never scraped, never fabricated; a station that sends no " - "
    // separator is treated as title-only (no invented artist). Returns
    // null if there is no metadata at all.
    function radioNowPlayingParts() {
        var raw = String(root.playerState.now_playing || "").trim()
        if (!raw) return null
        var idx = raw.indexOf(" - ")
        if (idx > 0 && idx < raw.length - 3) {
            return {artist: raw.substring(0, idx).trim(), title: raw.substring(idx + 3).trim()}
        }
        return {artist: "", title: raw}
    }
    // currentCollectionLabel: RIGHT SIDE, line 1 -- album/playlist/
    // collection name, or (Radio) the ICY artist if known. Empty string
    // ("", not a placeholder) when there genuinely is no such tier --
    // the QML delegate hides this line entirely rather than inventing a
    // fake second line, per §1's explicit instruction.
    function currentCollectionLabel() {
        if (root.sendspinDisplayed) return ""
        if (root.showSpotifyBar) return (spotifyState.track && spotifyState.track.album) || ""
        if (root.isRadioActive()) {
            var parts = root.radioNowPlayingParts()
            return (parts && parts.artist) ? parts.artist : ""
        }
        // Local: the folder is already shown as the top-bar context: our
        // library model has no separate, distinct "album" tier beyond
        // that folder (see internal/library.Folder), so showing it again
        // here would be a duplicate, not a genuine second tier.
        return ""
    }
    // currentTrackLabel: RIGHT SIDE, the current title -- always shown,
    // on its own if currentCollectionLabel() is empty.
    function currentTrackLabel() {
        if (root.sendspinDisplayed) return root.sendspinTitle || "Music Assistant"
        if (root.showSpotifyBar) return (spotifyState.track && spotifyState.track.name) || "Spotify Connect"
        if (root.isRadioActive()) {
            var parts = root.radioNowPlayingParts()
            // §2/§12: an honest minimal fallback, never an invented
            // song title, when the station sends no ICY metadata at all.
            return (parts && parts.title) ? parts.title : "Live"
        }
        var track = root.currentTrack()
        return track ? track.title : root.trUi("player.choose_media")
    }
    function currentKaraokeIdentity() {
        if (!root.karaokeEnabled) return null
        if (root.showSpotifyBar) {
            var spotifyTrack = root.spotifyState.track
            if (!spotifyTrack || !spotifyTrack.uri) return null
            return {source: "spotify", id: String(spotifyTrack.uri)}
        }
        var track = root.currentTrack()
        if (!track || !track.id || track.provider === "radio" || track.provider === "podcast") return null
        return {source: "local", id: String(track.id)}
    }
    function resetKaraokeLyrics() {
        root.karaokeLyrics = ({"available": false, "sync_type": "none", "lines": []})
    }
    function refreshKaraokeLyricsIfNeeded(force) {
        if (!root.karaokeEnabled || !root.playerLayerShown) return
        var identity = root.currentKaraokeIdentity()
        if (!identity) {
            root.karaokeTrackKey = ""
            root.karaokeRequestRunning = false
            root.karaokeViewOpen = false
            root.resetKaraokeLyrics()
            return
        }
        var key = identity.source + "|" + identity.id
        if (!force && key === root.karaokeTrackKey) return
        root.karaokeTrackKey = key
        root.karaokeRequestRunning = true
        root.resetKaraokeLyrics()
        var url = "/api/lyrics/current?source=" + encodeURIComponent(identity.source)
                + "&track_id=" + encodeURIComponent(identity.id)
        requestJson("GET", url, null, function(data) {
            if (root.karaokeTrackKey !== key) return
            root.karaokeRequestRunning = false
            root.karaokeLyrics = data || ({"available": false, "sync_type": "none", "lines": []})
            if (!root.karaokeLyrics.available && root.karaokeViewOpen)
                root.karaokeViewOpen = false
        }, function() {
            if (root.karaokeTrackKey !== key) return
            root.karaokeRequestRunning = false
            root.karaokeViewOpen = false
            root.resetKaraokeLyrics()
        })
    }
    function openKaraoke() {
        if (!root.karaokeEnabled || !root.karaokeLyrics.available) return
        root.karaokeViewOpen = true
        // Enter cleanly: only the global top bar + lyrics are visible.
        // A tap on the lyrics area reveals the temporary transport overlay.
        root.karaokeControlsVisible = false
        karaokeControlsTimer.stop()
    }
    function closeKaraoke() {
        root.karaokeViewOpen = false
        root.karaokeControlsVisible = false
        karaokeControlsTimer.stop()
    }
    function karaokeCurrentLineIndex() {
        root.interpTick
        var lines = root.karaokeLyrics && root.karaokeLyrics.lines ? root.karaokeLyrics.lines : []
        if (!lines.length) return -1
        var now = root.interpolatedPositionSeconds() * 1000
        var found = 0
        for (var i = 0; i < lines.length; i++) {
            if (Number(lines[i].start_ms || 0) <= now) found = i
            else break
        }
        return found
    }
    function karaokeLineAt(offset) {
        var lines = root.karaokeLyrics && root.karaokeLyrics.lines ? root.karaokeLyrics.lines : []
        var index = root.karaokeCurrentLineIndex() + offset
        return index >= 0 && index < lines.length ? lines[index] : null
    }
    function karaokeWordIndex(line) {
        root.interpTick
        if (!line || !line.words || !line.words.length) return -1
        var now = root.interpolatedPositionSeconds() * 1000
        var found = -1
        for (var i = 0; i < line.words.length; i++) {
            if (Number(line.words[i].start_ms || 0) <= now) found = i
            else break
        }
        return found
    }
    function karaokeWordPositionProgress(words, index) {
        if (!words || !words.length || index < 0) return 0
        if (words.length === 1) return 0.5
        var total = 0
        var before = 0
        for (var i = 0; i < words.length; i++) {
            var text = String(words[i].text !== undefined ? words[i].text : words[i] || "")
            var weight = Math.max(1, text.replace(/[^A-Za-zÀ-ÿ0-9]/g, "").length) + 1
            if (i < index) before += weight
            total += weight
        }
        if (total <= 0) return index / Math.max(1, words.length - 1)
        var activeText = String(words[index].text !== undefined ? words[index].text : words[index] || "")
        var activeWeight = Math.max(1, activeText.replace(/[^A-Za-zÀ-ÿ0-9]/g, "").length) + 1
        return Math.max(0, Math.min(1, (before + activeWeight * 0.5) / total))
    }
    function karaokeHasExactWordTiming(line) {
        return !!(line && line.words && line.words.length > 0
                  && root.karaokeLyrics && root.karaokeLyrics.sync_type === "word")
    }
    function karaokeMarkerProgress(line) {
        root.interpTick
        if (!root.karaokeHasExactWordTiming(line)) return 0
        var index = root.karaokeWordIndex(line)
        if (index < 0) index = 0
        return root.karaokeWordPositionProgress(line.words, index)
    }
    function karaokeLineProgress(line) {
        root.interpTick
        if (!line) return 0
        var now = root.interpolatedPositionSeconds() * 1000
        var words = line.words || []
        if (words.length > 0) {
            var wi = root.karaokeWordIndex(line)
            if (wi < 0) return 0
            var word = words[wi]
            var start = Number(word.start_ms || 0)
            var end = Math.max(start + 1, Number(word.end_ms || line.end_ms || (start + 500)))
            var local = Math.max(0, Math.min(1, (now - start) / (end - start)))
            return Math.max(0, Math.min(1, (wi + local) / words.length))
        }
        var lineStart = Number(line.start_ms || 0)
        var lineEnd = Math.max(lineStart + 1, Number(line.end_ms || (lineStart + 4000)))
        return Math.max(0, Math.min(1, (now - lineStart) / (lineEnd - lineStart)))
    }
    function karaokeEscapeHTML(value) {
        return String(value || "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    }
    function karaokeRichLine(line) {
        if (!line) return ""
        var words = line.words || []
        if (root.karaokeDisplay !== "word" || !words.length)
            return root.karaokeEscapeHTML(line.text || "")
        var active = root.karaokeWordIndex(line)
        var chunks = []
        for (var i = 0; i < words.length; i++) {
            var word = root.karaokeEscapeHTML(words[i].text || "")
            if (i === active)
                chunks.push("<b><font color='" + String(root.accentColor) + "'>" + word + "</font></b>")
            else
                chunks.push(word)
        }
        return chunks.join(" ")
    }
    function transportEnabled() {
        if (root.sendspinDisplayed) return root.backendOnline
        if (root.showSpotifyBar) return root.backendOnline && spotifyState.connected
        return root.backendOnline && (root.playerState.queue || []).length > 0
    }
    function isCurrentlyPlaying() {
        if (root.sendspinDisplayed) return root.sendspinState === "playing" || root.sendspinState === "buffering"
        if (root.showSpotifyBar) return !!spotifyState.playing
        return root.playerState.state === "playing"
    }
    // FINAL CORRECTNESS round §2: real hardware showed Player icons
    // (Previous/Next, volume) as square "glyph missing" boxes. Root
    // cause: the non-retro theme's uiFont is "DejaVu Sans" (see uiFont
    // above), which has no glyphs for U+23EE/U+23ED (⏮/⏭, Miscellaneous
    // Technical block) or U+1F50A (🔊, an actual emoji codepoint,
    // Supplementary Multilingual Plane) -- neither is a Basic
    // Multilingual Plane symbol DejaVu Sans covers, and depending on a
    // DIFFERENT system font (an emoji font) would be non-deterministic
    // across boxes/images, which the owner explicitly ruled out. Fix:
    // draw Previous/Next/Play/Pause/Volume as simple filled-shape vector
    // icons via QtQuick Canvas (always available, no extra import, no
    // font/glyph dependency at all) instead of any Unicode symbol.
    // Geometry is intentionally simple (triangles/bars/arcs) -- this is
    // an icon-rendering fix, not a Player redesign.
    function paintPlayerIcon(ctx, w, h, kind, color) {
        ctx.reset()
        ctx.fillStyle = color
        ctx.strokeStyle = color
        var m = Math.min(w, h)
        var cx = w / 2, cy = h / 2
        if (kind === "play") {
            // The primary action is slightly larger than the secondary
            // controls, but keeps generous breathing room in round buttons.
            var s = m * 0.27
            ctx.beginPath()
            ctx.moveTo(cx - s * 0.62, cy - s)
            ctx.lineTo(cx - s * 0.62, cy + s)
            ctx.lineTo(cx + s * 0.83, cy)
            ctx.closePath()
            ctx.fill()
        } else if (kind === "pause") {
            var bw = m * 0.16, bh = m * 0.54, gap = m * 0.12
            ctx.fillRect(cx - gap / 2 - bw, cy - bh / 2, bw, bh)
            ctx.fillRect(cx + gap / 2, cy - bh / 2, bw, bh)
        } else if (kind === "previous" || kind === "next") {
            // Compact, mirrored skip icons. Two slim triangles with small
            // gaps and a leading end-bar leave space around circular edges.
            var dir = kind === "next" ? 1 : -1
            var triW = m * 0.23, triH = m * 0.20
            var barW = m * 0.064, gap = m * 0.018
            var totalW = triW * 2 + barW + gap * 2
            ctx.save()
            ctx.translate(cx - dir * m * 0.012, cy)
            ctx.scale(dir, 1)
            var x = -totalW / 2
            for (var i = 0; i < 2; i++) {
                ctx.beginPath()
                ctx.moveTo(x, -triH)
                ctx.lineTo(x, triH)
                ctx.lineTo(x + triW, 0)
                ctx.closePath()
                ctx.fill()
                x += triW + gap
            }
            ctx.fillRect(x, -triH, barW, triH * 2)
            ctx.restore()
        } else if (kind === "volume") {
            // Similar stroke weight and inset to the transport icons; drawn
            // as vectors to avoid unavailable loudspeaker font glyphs.
            var bw2 = m * 0.14, bh2 = m * 0.31
            ctx.beginPath()
            ctx.moveTo(cx - bw2 * 2.2, cy - bh2 * 0.32)
            ctx.lineTo(cx - bw2 * 0.9, cy - bh2 * 0.32)
            ctx.lineTo(cx + bw2 * 0.4, cy - bh2)
            ctx.lineTo(cx + bw2 * 0.4, cy + bh2)
            ctx.lineTo(cx - bw2 * 0.9, cy + bh2 * 0.32)
            ctx.lineTo(cx - bw2 * 2.2, cy + bh2 * 0.32)
            ctx.closePath()
            ctx.fill()
            ctx.lineWidth = Math.max(1.4, m * 0.052)
            ctx.lineCap = "round"
            ctx.beginPath()
            ctx.arc(cx + bw2 * 0.4, cy, bw2 * 1.5, -0.6, 0.6)
            ctx.stroke()
            ctx.beginPath()
            ctx.arc(cx + bw2 * 0.4, cy, bw2 * 2.4, -0.7, 0.7)
            ctx.stroke()
        } else if (kind === "microphone") {
            // Original handheld microphone, inspired only by the generic
            // physical shape: segmented grille, collar, tapered grip and a
            // short cable. Static Canvas geometry keeps it license/font-free.
            ctx.save()
            ctx.translate(cx, cy)
            ctx.rotate(-0.58)

            var headW = m * 0.36
            var headH = m * 0.29
            var handleW = m * 0.15
            var headY = -m * 0.27
            var gap = Math.max(1.2, m * 0.030)

            // Grille built from separated bands so detail remains readable
            // even at the 44 px button size.
            var bandH = (headH - gap * 3) / 4
            var widths = [0.66, 0.94, 1.00, 0.78]
            for (var gi = 0; gi < 4; ++gi) {
                var gw = headW * widths[gi]
                var gy = headY - headH * 0.50 + gi * (bandH + gap)
                ctx.fillRect(-gw / 2, gy, gw, bandH)
            }

            // Narrow collar.
            var collarY = headY + headH * 0.56
            ctx.fillRect(-handleW * 0.64, collarY, handleW * 1.28, m * 0.075)

            // Tapered grip with rounded-looking lower tip.
            var gripTop = collarY + m * 0.095
            var gripBottom = m * 0.31
            ctx.beginPath()
            ctx.moveTo(-handleW * 0.62, gripTop)
            ctx.lineTo(handleW * 0.62, gripTop)
            ctx.lineTo(handleW * 0.40, gripBottom - m * 0.035)
            ctx.quadraticCurveTo(handleW * 0.28, gripBottom + m * 0.025, 0, gripBottom + m * 0.040)
            ctx.quadraticCurveTo(-handleW * 0.28, gripBottom + m * 0.025, -handleW * 0.40, gripBottom - m * 0.035)
            ctx.closePath()
            ctx.fill()

            // Short cable curl: enough to read as a handheld microphone,
            // without turning the small icon into visual clutter.
            ctx.lineWidth = Math.max(1.3, m * 0.040)
            ctx.lineCap = "round"
            ctx.beginPath()
            ctx.moveTo(0, gripBottom + m * 0.035)
            ctx.bezierCurveTo(m * 0.02, m * 0.43,
                              -m * 0.11, m * 0.46,
                              -m * 0.14, m * 0.37)
            ctx.stroke()

            ctx.restore()
        }
    }
    function musicAssistantCommand(action) {
        if (root.sendspinControlPending) return
        root.sendspinControlPending = true
        root.sendspinControlGeneration++
        function finish() {
            // Invalidate every poll issued before the command completed.
            root.sendspinControlGeneration++
            root.sendspinControlPending = false
            root.refreshUIState()
        }
        requestJson("POST", "/api/ui/music-assistant-control", {"action":action}, function() {
            if (action === "pause" || action === "play" || action === "next" || action === "previous") {
                if (root.sendspinProgressClock) {
                    var clock = root.sendspinProgressClock
                    root.sendspinProgressClock = ProgressClock.reset(
                        ProgressClock.positionAt(clock, Date.now(), root.sendspinDuration),
                        Date.now(), false, clock.identity, root.sendspinDuration)
                }
                root.sendspinState = action === "pause" ? "paused" : "buffering"
                root.sendspinSampleKey = ""
            }
            finish()
        }, function() {
            finish()
            root.showMessage(root.trUi("ma.unavailable"))
        })
    }
    function onPreviousTapped() {
        if (root.sendspinDisplayed) {root.musicAssistantCommand("previous");return}
        if (root.showSpotifyBar) root.spotifyCommand({"action": "previous"})
        else root.command({"action": "previous"})
    }
    function onToggleTapped() {
        if (root.sendspinDisplayed) {root.musicAssistantCommand((root.sendspinState === "playing" || root.sendspinState === "buffering") ? "pause" : "play");return}
        if (root.showSpotifyBar) root.spotifyCommand({"action": spotifyState.playing ? "pause" : "resume"})
        else root.command({"action": "toggle"})
    }
    function onNextTapped() {
        if (root.sendspinDisplayed) {root.musicAssistantCommand("next");return}
        if (root.showSpotifyBar) root.spotifyCommand({"action": "next"})
        else root.command({"action": "next"})
    }
    function currentPositionSeconds() {
        if (root.sendspinDisplayed) return root.sendspinPosition
        if (root.showSpotifyBar) return (spotifyState.track ? Number(spotifyState.track.position_ms || 0) : 0) / 1000
        return Number(root.playerState.position || 0)
    }
    function currentDurationSeconds() {
        if (root.sendspinDisplayed) return root.sendspinDuration
        if (root.showSpotifyBar) return (spotifyState.track ? Number(spotifyState.track.duration_ms || 0) : 0) / 1000
        if (root.isRadioActive()) return 0
        return Number(root.playerState.duration || 0)
    }
    function seekEnabled() {
        if (root.sendspinDisplayed) return false
        if (root.isRadioActive()) return false
        if (root.showSpotifyBar) return root.backendOnline && spotifyState.connected && root.currentDurationSeconds() > 0
        return root.backendOnline && Number(root.playerState.duration || 0) > 0
    }
    function onSeekTapped(localX, trackWidth) {
        var duration = root.currentDurationSeconds()
        if (root.showSpotifyBar) root.spotifyCommand({"action": "seek", "value": Math.round(localX / trackWidth * duration * 1000)})
        else root.command({"action": "seek", "value": Math.round(localX / trackWidth * duration)})
    }
    // Phase 11 hardware-acceptance FINAL PLAYER POLISH round, §1: the ±X
    // fine-seek buttons' relative-position variant of the same seek
    // dispatch onSeekTapped already uses -- deliberately not a second,
    // parallel Spotify seek implementation, just a different way of
    // computing the target position (current +/- N seconds, clamped,
    // instead of an absolute pixel-ratio position) before handing off to
    // the exact same command()/spotifyCommand() "seek" action either
    // function ultimately calls.
    function playModeState() { return root.showSpotifyBar ? root.spotifyState : root.playerState }
    // Music only: the box says for which queue shuffle and repeat apply.
    function playModesSupported() { return !root.sendspinDisplayed && !!root.playModeState().play_modes }
    function playModeCommand(payload) {
        if (root.showSpotifyBar) root.spotifyCommand(payload)
        else root.command(payload)
    }
    // Holding "forward" plays at double speed until released. Box player only.
    property bool fastHeld: false
    function holdFast(on) {
        if (on && (root.showSpotifyBar || root.sendspinDisplayed || root.playerState.state !== "playing")) return
        if (!on && !root.fastHeld) return
        root.fastHeld = on
        root.sendFast(on)
    }
    // Not command(): that drops a request while another one runs, and a lost
    // release would leave the box at double speed for some seconds.
    function sendFast(on) {
        root.requestJson("POST", "/api/command", {"action": "fast", "value": on ? 1 : 0}, function(data) {
            if (root.fastHeld !== on) root.sendFast(root.fastHeld)
            else if (data) root.playerState = data
        }, function() { if (on) root.fastHeld = false })
    }
    Timer { interval: 2000; repeat: true; running: root.fastHeld; onTriggered: root.sendFast(true) }
    function onSeekStepTapped(deltaSeconds) {
        var duration = root.currentDurationSeconds()
        var target = Math.max(0, root.currentPositionSeconds() + deltaSeconds)
        if (duration > 0) target = Math.min(target, duration)
        if (root.showSpotifyBar) root.spotifyCommand({"action": "seek", "value": Math.round(target * 1000)})
        else root.command({"action": "seek", "value": Math.round(target)})
    }
    function currentVolume() {
        if (root.sendspinDisplayed && root.sendspinVolumeKnown) return root.sendspinVolume
        if (root.showSpotifyBar) return Number(spotifyState.volume || 0)
        return Number(root.playerState.volume || 0)
    }
    function currentMaxVolume() {
        // max_volume is a safety ceiling, not a user-facing percentage.
        // 100% on every surface means that configured ceiling, regardless
        // of whether the active source is local media or Spotify.
        return Number(root.playerState.max_volume || 60)
    }
    function currentVolumePercent() {
        var max = Math.max(1, root.currentMaxVolume())
        return Math.max(0, Math.min(100, Math.round(root.currentVolume() / max * 100)))
    }
    function volumeSpeechText() {
        return root.trUi("status.volume") + root.currentVolumePercent() + root.trUi("status.percent_word")
    }
    function currentVolumeWaveCount() {
        var p = root.currentVolumePercent()
        if (p <= 0) return -1
        if (p <= 20) return 0
        if (p <= 50) return 1
        if (p <= 80) return 2
        return 3
    }
    function openPlayerQueueFromCover() {
        if (root.sendspinDisplayed) return
        if (root.playerQueueViewOpen || root.isRadioActive()) return
        root.navPush()
        root.playerQueueViewOpen = true
        // A verified local album/playlist/show can populate the context
        // track list, including external Spotify Connect playback.
        // Unknown contexts still open the overview without a fabricated queue.
        if (root.showSpotifyBar && root.spotifyActiveContentType !== "")
            root.ensureSpotifyQueueItems(root.spotifyActiveContentType, root.spotifyActiveContentId)
    }
    function volumeStepTarget(current, max, direction) {
        max = Math.max(1, Number(max || 0))
        var step = Math.max(1, Math.round(max * root.volumeStepPercent / 100))
        return Math.max(0, Math.min(max, Math.round(Number(current || 0)) + direction * step))
    }
    function onVolumeStepTapped(direction) {
        var max = root.currentMaxVolume()
        var value = root.volumeStepTarget(root.currentVolume(), max, direction)
        if (root.sendspinDisplayed) {
            requestJson("POST", "/api/ui/music-assistant-volume", {"volume": value}, function(result) {
                root.sendspinVolume = Number(result.volume)
                root.sendspinVolumeKnown = true
            }, function() {
                root.showMessage(root.trUi("ma.volume_unavailable"))
            })
        } else if (root.showSpotifyBar) root.spotifyCommand({"action": "volume", "value": value})
        else root.command({"action": "volume", "value": value})
    }
    function volumePercentTarget(percent, maxVolume) {
        var maximum = Math.max(1, Number(maxVolume || 0))
        var clamped = Math.max(0, Math.min(100, Number(percent) || 0))
        return Math.round(maximum * clamped / 100)
    }
    function setStatusVolumePercent(percent) {
        if (!root.backendOnline || root.pending || root.spotifyPending) return
        var value = root.volumePercentTarget(percent, root.currentMaxVolume())
        if (root.showSpotifyBar) root.spotifyCommand({"action": "volume", "value": value})
        else root.command({"action": "volume", "value": value})
    }
    function openStatusVolumePanel() {
        if (!root.backendOnline || root.pending || root.spotifyPending) return
        root.wifiPanelVisible = false
        root.bluetoothPanelVisible = false
        root.outputPanelVisible = false
        statusVolumeSlider.value = root.currentVolumePercent()
        root.statusVolumePanelVisible = true
        statusVolumeAutoHide.restart()
    }

    // Capability model (Phase 11 hardware-acceptance round 3, §3):
    // "capability-aware rendering is MANDATORY... RADIO must NOT show
    // meaningless Previous/Next (no queue) or ±X seek unless truly
    // supported." A radio "queue" (internal/core.Controller's "radio"
    // command case) is always exactly one library.Track with
    // Provider=="radio" -- there is never a second item to skip to, so
    // Previous/Next/fine-seek are not real capabilities there, unlike a
    // real multi-track local folder queue or a Spotify session (which
    // does support previous/next/seek via go-librespot's API).
    function isRadioActive() {
        if (root.sendspinDisplayed || root.showSpotifyBar) return false
        var track = root.currentTrack()
        return !!(track && track.provider === "radio")
    }
    // Previous/Next only mean something when there is more than one item
    // to move between -- Spotify always potentially has a playback
    // context to skip within, a local queue only if it has >1 track.
    function previousNextSupported() {
        if (root.sendspinDisplayed) return true
        if (root.showSpotifyBar) return true
        return !root.isRadioActive() && (root.playerState.queue || []).length > 1
    }
    // FINAL PLAYER POLISH round §1/§4: Spotify genuinely supports
    // arbitrary seek-to-position (already used by the shared drag-seek
    // bar, onSeekTapped above, and verified working on real hardware --
    // "Spotify title-list buttons work" is an accepted, tested
    // capability) -- ±X is the exact same capability, just expressed as
    // a relative step instead of an absolute drag position, so it is
    // supported for Spotify too, gated on there being a real, finite
    // duration to seek within (no track loaded yet -> no meaningful
    // step). Local keeps its previous unconditional support. Radio still
    // has no meaningful position to seek within at all.
    function seekStepSupported() {
        if (root.sendspinDisplayed) return false
        if (root.isRadioActive()) return false
        if (root.showSpotifyBar) return root.currentDurationSeconds() > 0
        return true
    }

    function updateClock() {
        const now = new Date()
        seasonalEffectDate = now
        localMinute = now.getHours() * 60 + now.getMinutes()
        clockText = ClockFormat.formatClock(now, root.clockFormat)
    }

    Component.onCompleted: {
        updateClock()
        tryApi(0, function() {
            refreshHome()
            refreshInfo()
            refreshSystem()
            refreshUIState()
            refreshStatus()
            refreshSpotify()
            refreshMuPiHAT()
        }, function() {
            backendOnline = false
        })
    }

    Timer { interval: 250; running: !root.homeReady; repeat: true; onTriggered: root.refreshHome() }
    Timer { interval: 250; running: root.startupUIShown && !root.uiReadyReported; repeat: true; onTriggered: root.reportUIReady() }
    Timer { interval: 350; running: root.homeReady && !root.startupSoundReadyReported; repeat: true; onTriggered: root.reportStartupSoundReady() }
    Timer { interval: 350; running: !root.startupUIShown; repeat: false; onTriggered: {
        root.startupFallbackElapsed = true
        root.showStartupUI()
    } }
    Timer { interval: 250; running: !root.startupAutostartChecked; repeat: true; triggeredOnStart: true; onTriggered: root.resolveStartupApp() }
    Timer { interval: 6000; running: !root.startupAutostartChecked; repeat: false; onTriggered: root.completeStartupDecision() }
    Timer { interval: 100; running: root.startupAutostartLoading; repeat: true; onTriggered: root.checkStartupRenderer() }
    Timer { interval: 20000; running: root.startupAutostartLoading; repeat: false; onTriggered: root.finishStartupApp(false) }
    Timer { interval: 750; running: true; repeat: true; onTriggered: root.refreshStatus() }
    Timer { interval: 100; running: root.playerLayerShown && !root.karaokeViewOpen && root.effectivePlayerVisualizerStyle() !== "off" && (root.displaySleepState === "awake" || root.displaySleepState === "dimmed"); repeat: true; onTriggered: root.refreshAudioAnalysis() }
    // Active Connect sessions need ~1 s granularity; an idle/disconnected box only
    // has to notice a controller picking it, so poll at half the rate.
    Timer { interval: root.spotifyActive ? 1000 : 2000; running: true; repeat: true; onTriggered: root.refreshSpotify() }
    Timer { interval: 6000; running: root.bluetoothEnabled; repeat: true; onTriggered: root.refreshBluetoothStatus() }
    Timer { interval: 15000; running: root.outputPanelVisible; repeat: true; onTriggered: root.refreshOutputTargets() }
    Timer { interval: 5000; running: true; repeat: true; onTriggered: root.refreshMuPiHAT() }
    Timer {
        interval: 2000
        running: true
        repeat: true
        property int tick: 0
        onTriggered: {
            // /api/home rebuilds every row and is JSON-compared in QML; once the
            // first payload is in, a 6 s cadence is plenty for admin edits.
            if (!root.homeReady || tick % 3 === 0) root.refreshHome()
            if (root.homeReady && tick % 2 === 0) root.refreshUSB()
            tick++
            root.refreshInfo()
            root.refreshSystem()
        }
    }
    Timer { interval: 500; running: true; repeat: true; onTriggered: root.refreshUIState() }
    Timer { interval: 30000; running: true; repeat: true; onTriggered: root.updateClock() }
    Timer {
        id: displayIdleTimer
        interval: 1000 // idle timeouts are whole seconds
        running: root.displayPowerSettingsLoaded && (root.idlePlayingSteps.length > 0 || root.idleStoppedSteps.length > 0)
        repeat: true
        onRunningChanged: root.idleClockLastMs = 0
        onTriggered: {
            var now = Date.now()
            root.compensateIdleClockJump(now, interval)
            root.advanceIdle(now)
        }
    }
    Timer {
        id: displayFadeOffTimer
        interval: root.displayFadeOutMs + 80
        repeat: false
        onTriggered: {
            if (root.displaySleepState !== "fading-out") return
            root.displaySleepState = "sleeping"
            root.setDisplayBacklight("off", root.displayEffectiveBrightness, null)
        }
    }
    Timer { id: haPairingTimer; repeat: false; onTriggered: { root.haPairingCode = ""; root.haPairingWaiting = false } }
    Timer { id: messageTimer; interval: 6000; repeat: false; onTriggered: root.transientMessage = "" }

    Rectangle {
        anchors.fill: parent
        color: root.backgroundColor
    }

    Item {
        id: backgroundCanvas
        objectName:"mupibox-background-canvas"
        width: root.backgroundDesignWidth
        height: root.backgroundDesignHeight
        opacity: root.screensaverCovering ? 0 : 1
        anchors.centerIn: parent
        scale: root.backgroundScale

        ThemeBackdrop {
            decor: root.themeDef.decor
            accent: root.accentColor
            accent2: root.accent2Color
            focusTint: root.focusColor
            line: root.lineColor
            card: root.cardColor
        }

        Image {
            id: appBackgroundImage
            anchors.fill: parent
            visible: (root.appBackgroundSource === "theme"
                      && root.themeDef.backgroundImage !== undefined
                      && root.themeDef.backgroundImage !== "")
                     || root.appBackgroundSource === "library"
                     || root.appBackgroundSource === "custom"
            source: root.appBackgroundSource === "theme"
                    && root.themeDef.backgroundImage !== undefined
                    && root.themeDef.backgroundImage !== ""
                    ? root.resolvedThemeBackgroundUrl()
                    : (root.appBackgroundSource === "library" && root.appBackgroundID !== ""
                       ? root.apiBase + "/api/background/" + root.appBackgroundID
                       : (root.appBackgroundSource === "custom"
                          ? root.apiBase + "/api/background/custom?r=" + root.appBackgroundRevision
                          : ""))
            fillMode: Image.PreserveAspectCrop
            // Decode at the size shown, like the cover images: an uploaded
            // background may be 7680x4320, about 127 MiB as decoded RGBA.
            sourceSize.width: width
            sourceSize.height: height
            asynchronous: true
            cache: root.appBackgroundSource === "library" || root.appBackgroundSource === "theme"
            opacity: root.appBackgroundSource === "theme" ? root.visualValue("background", "opacity", 1) : 1
        }

        // Static, noninteractive graphic layers from validated theme data.
        CommunityThemeDecor {
            anchors.fill: parent
            visible: root.communityThemeID === root.themeName
                     && root.appBackgroundSource === "theme"
            decorations: root.communityThemeDecorations
            assetPrefix: root.apiBase + "/api/themes/" +
                         encodeURIComponent(root.communityThemeID) + "/assets/"
        }

        Rectangle {
            anchors.fill: parent
            visible: root.storybookChrome && appBackgroundImage.visible && appBackgroundImage.status === Image.Ready
            color: "#FFFFFF"
            opacity: 0.10
        }

        Rectangle {
            anchors.fill: parent
            visible: appBackgroundImage.visible && appBackgroundImage.status === Image.Ready
                     && root.appBackgroundAdjustment < 0
            color: "#000000"
            opacity: Math.max(0, Math.min(80, -root.appBackgroundAdjustment)) / 100
        }

        Rectangle {
            anchors.fill: parent
            visible: appBackgroundImage.visible && appBackgroundImage.status === Image.Ready
                     && root.appBackgroundAdjustment > 0
            color: "#FFFFFF"
            opacity: Math.max(0, Math.min(80, root.appBackgroundAdjustment)) / 100
        }
    }

    Item {
        id: canvas
        objectName:"mupibox-ui-canvas"
        width: root.designWidth
        height: root.designHeight
        opacity: root.screensaverCovering ? 0 : 1
        anchors.centerIn: parent
        scale: root.uiScale

        Rectangle {
            id: statusBar
            // A fixed home-only fallback also works if all status icons are hidden.
            MouseArea {
                anchors { left: parent.left; top: parent.top; bottom: parent.bottom }
                width: Math.max(0, Math.min(60, (usbMediaButton.visible ? usbMediaButton.x : mediaSearchButton.visible ? mediaSearchButton.x : statusIconsRow.x)))
                enabled: homeListView.onHome && !root.displayPowerMenuOpen
                pressAndHoldInterval: root.parentHoldMs
                onPressAndHold: root.displayPowerMenuOpen = true
            }
            objectName: "global-status-bar"
            visible: !(root.galleryView && root.galleryAlbumIndex >= 0 && root.gallerySlideshowRunning) &&
                     (!root.pluginActive() || root.pluginSetting("showBackButton",true) || root.pluginSetting("showSystemInfo",true))
            // Slideshow hides all status indicators, not just the album bar.
            // The pill backgrounds start at the first visible status icon.
            readonly property real iconsStartX: volumeStatusIcon.visible ? volumeStatusIcon.x
                : (wifiStatusIcon.visible ? wifiStatusIcon.x
                : (bluetoothStatusIcon.visible ? bluetoothStatusIcon.x
                : (batteryStatusIcon.visible ? batteryStatusIcon.x : clockStatusIcon.x)))
            readonly property bool anyIconShown: volumeStatusIcon.visible || wifiStatusIcon.visible
                || bluetoothStatusIcon.visible || batteryStatusIcon.visible || clockStatusIcon.visible
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.leftMargin: root.lcarsChrome ? 16 : (root.glassChrome ? 14 : (root.storybookChrome ? 16 : (root.floatingChrome ? 14 : 0)))
            anchors.rightMargin: root.lcarsChrome ? 16 : (root.glassChrome ? 14 : (root.storybookChrome ? 16 : (root.floatingChrome ? 14 : 0)))
            // Also hidden: on a letterboxed display it would still show above.
            opacity: root.coverFullscreen ? 0 : 1
            enabled: !root.coverFullscreen
            anchors.topMargin: root.coverFullscreen ? -height : root.lcarsChrome ? 14 : (root.glassChrome ? 10 : (root.storybookChrome ? 10 : (root.floatingChrome ? 10 : 0)))
            height: root.floatingChrome ? root.statusBarHeight : root.statusBarHeight + root.statusBarTopInset
            // A floating bar follows the theme's corner factor (square for the
            // pixel themes, a capsule for the round kids themes).
            radius: root.lcarsChrome ? Math.min(height / 2, 28) : (root.glassChrome ? 18 : (root.floatingChrome ? Math.min(height / 2, 16 * root.radiusFactor) : 0))
            topLeftRadius: root.visualCorner("status.bar", "topLeft", radius)
            topRightRadius: root.visualCorner("status.bar", "topRight", radius)
            bottomRightRadius: root.visualCorner("status.bar", "bottomRight", radius)
            bottomLeftRadius: root.visualCorner("status.bar", "bottomLeft", radius)
            // ROADMAP.md §15.6: a compact, semi-transparent overlay rather
            // than an opaque reserved header -- z above Home's content
            // (which now runs full-height behind it, see homeListView)
            // and above the category view's content (still anchored
            // below it, unchanged). The alpha is theme-adjustable here
            // (slightly less transparent for the retro theme, matching
            // its already-higher-contrast palette) without touching any
            // other theme color definition.
            z: 70
            color: (root.pluginActive() && root.pluginSetting("fullScreen",false)) ||
                   (root.galleryView && root.galleryAlbumIndex >= 0) || root.storybookChrome || root.statusIconsPillChrome
                   ? "transparent" : root.visualFill(Qt.rgba(root.statusColor.r, root.statusColor.g, root.statusColor.b, root.themeDef.statusAlpha), "status.bar")
            border.color: (root.pluginActive() && root.pluginSetting("fullScreen",false)) ||
                          (root.galleryView && root.galleryAlbumIndex >= 0) || root.storybookChrome || root.statusIconsPillChrome
                          ? "transparent" : root.visualBorderColor("status.bar", (root.lcarsChrome ? root.statusAccentColor : root.statusEdgeColor))
            border.width: (root.pluginActive() && root.pluginSetting("fullScreen",false)) ||
                          (root.galleryView && root.galleryAlbumIndex >= 0) || root.storybookChrome || root.statusIconsPillChrome
                          ? 0 : root.visualBorderWidth("status.bar", root.statusBorderWidth)

            Item {
                id: classicHeaderSlot
                objectName: "classic-header-slot"
                // Reserve the home-only parent gesture and all status/search hitboxes.
                x: 62
                width: Math.max(0, (usbMediaButton.visible ? usbMediaButton.x : mediaSearchButton.visible ? mediaSearchButton.x : statusIconsRow.x) - x - 12)
                height: root.statusBarHeight
                anchors.verticalCenter: statusIconsRow.verticalCenter
                visible: root.classicHome && homeListView.onHome && !root.playerLayerShown
                         && !mediaSearchOverlay.opened && !contextBarRow.visible
            }

            // The games header normally prints the app name next to Back.
            // MuPi Run already draws its own title in that exact location.
            // When parental game limits apply, preserve the remaining-time
            // information in the free gap between its logo and Meter card.
            Rectangle {
                id: nativeRunnerTimeBadge
                objectName: "native-runner-time-badge"
                z: 75
                x: 211
                y: root.floatingChrome ? 0 : 9
                width: 108
                height: 48
                radius: 12
                visible: root.nativeMuPiRunActive() && root.gameTimeLabel !== ""
                color: "#e6182e28"
                border.width: 1
                border.color: "#9ce9daa3"
                Column {
                    anchors.centerIn: parent
                    spacing: 1
                    Text {
                        width: 98
                        text: root.trUi("parental.game_time_heading")
                        color: "#aaf4df"
                        font.pixelSize: 10
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                    }
                    Text {
                        width: 98
                        text: root.gameTimeLabel.split(" ").pop()
                        color: "#ffffff"
                        font.pixelSize: 18
                        font.bold: true
                        horizontalAlignment: Text.AlignHCenter
                    }
                }
            }

            // LCARS status bar: intentionally clean and uniform. The real
            // fixed bar itself is the design element; no differently coloured
            // endcaps/segments may overlap the frame.

            // ROADMAP.md §15.6: the context row -- Back + current context
            // name + item count -- for whichever non-Home view is active
            // (see root.contextBarActive/-Title/-Count/-Back above).
            // Empty/invisible on Home, matching "no large reserved/dead
            // header area" there; the previous per-view back+title blocks
            // (category/Spotify-browse/Player) were removed in favor of
            // this single shared row so the three views can no longer
            // drift out of sync with each other.
            Row {
                id: contextBarRow
                // A photo has its own small Back/album overlay; don't draw
                // the regular text header over the picture.
                visible: root.contextBarActive() !== "" && !(root.galleryView && root.galleryAlbumIndex >= 0)
                         && (!root.pluginActive() || root.pluginSetting("showBackButton",true))
                anchors.left: parent.left
                // Recessed displays need more space between bezel and Back.
                anchors.leftMargin: root.floatingChrome ? 16 : 20
                anchors.right: usbMediaButton.visible ? usbMediaButton.left : mediaSearchButton.visible ? mediaSearchButton.left : statusIconsRow.left
                anchors.rightMargin: 8
                anchors.verticalCenter: parent.verticalCenter
                anchors.verticalCenterOffset: root.floatingChrome ? 0 : root.statusBarTopInset / 2
                height: root.floatingChrome ? statusBar.height : root.statusBarHeight
                spacing: root.navigationBarGap
                opacity: root.visualValue("navigation.bar", "opacity", 1)

                Rectangle {
                    id: contextBackButton
                    objectName: "context-back-button"
                    anchors.verticalCenter: parent.verticalCenter
                    width: parent.height + 8
                    height: parent.height
                    // A framed header is already the visual container. Never
                    // draw a second surface inside it, even for custom themes.
                    // Unframed headers may retain explicit community styling.
                    readonly property bool framedHeader: statusBar.border.width > 0 && statusBar.border.color.a > 0
                    readonly property bool customFill: !framedHeader && root.visualStyle("navigation.back").opacity !== undefined
                    radius: root.themeDef.navigationBackRadius !== undefined
                            ? root.navigationBackRadiusFactor * 12
                            : root.radiusFactor * 12
                    topLeftRadius: root.visualCorner("navigation.back", "topLeft", radius)
                    topRightRadius: root.visualCorner("navigation.back", "topRight", radius)
                    bottomRightRadius: root.visualCorner("navigation.back", "bottomRight", radius)
                    bottomLeftRadius: root.visualCorner("navigation.back", "bottomLeft", radius)
                    color: customFill
                           ? root.visualFill(Qt.rgba(root.statusTextColor.r, root.statusTextColor.g,
                                     root.statusTextColor.b, 0.10), "navigation.back")
                           : "transparent"
                    border.width: framedHeader ? 0 : root.visualBorderWidth("navigation.back", 0)
                    border.color: root.visualBorderColor("navigation.back",
                                 Qt.rgba(root.statusTextColor.r, root.statusTextColor.g, root.statusTextColor.b, 0.26))
                    Image {
                        id: communityBackIcon
                        anchors.centerIn: parent
                        width: 32
                        height: 32
                        source: root.themeIconURL("navigation.back")
                        fillMode: Image.PreserveAspectFit
                        asynchronous: true
                        cache: true
                        smooth: true
                        visible: status === Image.Ready
                        opacity: root.visualValue("icons", "opacity", 1) * (contextBackTouch.pressed ? 0.65 : 1)
                        enabled: false
                    }
                    BackArrow {
                        objectName: "context-back-arrow"
                        visible: communityBackIcon.status !== Image.Ready
                        anchors.centerIn: parent
                        width: 34
                        height: width
                        ink: root.statusTextColor
                        opacity: root.visualValue("icons", "opacity", 1) * (contextBackTouch.pressed ? 0.65 : 1)
                        lineThickness: 3.8
                    }
                    // A large hitbox that does not steal presses from the title.
                    MouseArea {
                        id: contextBackTouch
                        anchors.fill: parent
                        anchors.leftMargin: -8
                        anchors.topMargin: -6
                        anchors.rightMargin: -2
                        anchors.bottomMargin: -6
                        onClicked: root.contextBarBack()
                    }
                }

                Item {
                    id: contextBarTitleArea
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.max(0, contextBarRow.width - contextBackButton.width - root.navigationBarGap)
                    height: contextBarTitleColumn.implicitHeight

                    Column {
                        id: contextBarTitleColumn
                        width: parent.width
                        Text {
                            width: parent.width
                            text: root.contextBarTitle()
                            color: root.statusTextColor
                            font.pixelSize: root.navigationTitleSize
                            font.family: root.uiFont
                            font.bold: true
                            elide: Text.ElideRight
                        }
                        Text {
                            width: parent.width
                            visible: text !== ""
                            text: root.storybookChrome && root.contextBarActive() === "player"
                                  ? root.currentTrackLabel()
                                  : root.contextBarCount()
                            color: root.statusMutedTextColor
                            font.pixelSize: 12
                            font.family: root.uiFont
                            elide: Text.ElideRight
                        }
                    }

                    // §15.7/§15.8: long press the context title to speak
                    // it, where a speech source is actually registered
                    // (currently only the category context, see
                    // root.contextBarSpeechSource) -- §15.8 touch-point
                    // feedback: a small dot at the touch position that
                    // grows/fills during the hold, not a ring around the
                    // whole title.
                    Rectangle {
                        x: contextTitleTouch.x + contextTitleTouch.mouseX - width / 2
                        y: contextTitleTouch.y + contextTitleTouch.mouseY - height / 2
                        width: 10 + 24 * Math.min(1, root.contextTitleHoldMs / 500)
                        height: width
                        radius: width / 2
                        color: root.statusAccentColor
                        visible: contextTitleTouch.pressed
                        opacity: 0.6 * Math.min(1, root.contextTitleHoldMs / 500)
                    }
                    // FINAL CORRECTNESS round §3 ROOT CAUSE: this
                    // MouseArea used to be `enabled: ... && !!
                    // root.contextBarSpeechSource()` -- while in Player
                    // context, contextBarSpeechSource() used to always
                    // return null (no speech source existed for the
                    // Player title at all), which disabled this
                    // MouseArea. A disabled QtQuick MouseArea does not
                    // consume touch events, it lets them fall through to
                    // whatever is rendered underneath at that screen
                    // position (the statusBar is a semi-transparent
                    // overlay, not a reserved layout area -- see its own
                    // "compact, semi-transparent overlay" comment) --
                    // exactly the same root cause already fixed once for
                    // the Player cover's long-press (Phase 11 round 2).
                    // A long-press on the context title while the Player
                    // was open could therefore silently fall through to
                    // whatever Home/browse card happened to sit behind
                    // it and fire THAT card's own long-press handler with
                    // ITS OWN unrelated speech source -- "speaks a
                    // completely different album" is exactly that.
                    // Fix: this MouseArea now always stays enabled
                    // (ttsEnabled/pending permitting) so it always
                    // consumes the press -- contextBarSpeechSource() now
                    // also resolves a real source for the Player context
                    // (see its own doc comment), so this is no longer
                    // "always enabled but usually a no-op" the way the
                    // Spotify-browse-frame case still legitimately is.
                    MouseArea {
                        id: contextTitleTouch
                        anchors.fill: parent
                        anchors.margins: -4
                        pressAndHoldInterval: 500
                        enabled: root.ttsEnabled && !root.pending
                        onPressed: root.contextTitleHoldMs = 0
                        onReleased: root.contextTitleHoldMs = 0
                        onCanceled: root.contextTitleHoldMs = 0
                        onPressAndHold: {
                            root.contextTitleHoldMs = 0
                            var source = root.contextBarSpeechSource()
                            if (source) root.speakText(source.type, source.ref, root.contextBarTitle())
                        }
                    }
                    Timer {
                        interval: 30
                        running: contextTitleTouch.pressed
                        repeat: true
                        onTriggered: root.contextTitleHoldMs = Math.min(500, root.contextTitleHoldMs + interval)
                    }
                }
            }

            Rectangle {
                id: customStatusIconsShadow
                visible: root.statusIconsPillChrome && root.statusShadowStyle !== "none" && statusIconsRow.visible && statusBar.anyIconShown
                x: statusIconsRow.x + statusBar.iconsStartX - 8 + (root.statusShadowStyle === "deep" ? 3 : (root.statusShadowStyle === "glow" ? -4 : 1))
                y: statusIconsRow.y + (statusIconsRow.height - height) / 2 + (root.statusShadowStyle === "deep" ? 7 : (root.statusShadowStyle === "glow" ? -4 : 4))
                width: Math.max(0, statusIconsRow.width - statusBar.iconsStartX + 16) + (root.statusShadowStyle === "glow" ? 8 : 0)
                height: 44 + (root.statusShadowStyle === "glow" ? 8 : 0)
                radius: Math.min(height / 2, height / 2 * root.radiusFactor)
                color: root.statusShadowStyle === "glow" ? root.statusAccentColor : "#000000"
                opacity: root.statusShadowStyle === "deep" ? 0.44 : (root.statusShadowStyle === "glow" ? 0.24 : 0.24)
                z: -1
            }
            Rectangle {
                id: customStatusIconsSurface
                visible: root.statusIconsPillChrome && statusIconsRow.visible && statusBar.anyIconShown
                x: statusIconsRow.x + statusBar.iconsStartX - 8
                y: statusIconsRow.y + (statusIconsRow.height - height) / 2
                width: Math.max(0, statusIconsRow.width - statusBar.iconsStartX + 16)
                height: 44
                // Square chip for the pixel themes, a pill otherwise.
                radius: Math.min(height / 2, height / 2 * root.radiusFactor)
                color: Qt.rgba(root.statusColor.r, root.statusColor.g, root.statusColor.b, root.themeDef.statusAlpha)
                border.width: root.statusBorderWidth
                border.color: root.statusEdgeColor
                z: 0
            }

            Rectangle {
                id: storybookStatusGroupShadow
                visible: root.storybookChrome && statusIconsRow.visible && statusBar.anyIconShown
                x: statusIconsRow.x + statusBar.iconsStartX - 6
                y: statusIconsRow.y + (statusIconsRow.height - height) / 2 + 5
                width: Math.max(0, statusIconsRow.width - statusBar.iconsStartX + 12)
                height: 44
                radius: height / 2
                color: "#164F63"
                opacity: 0.20
                z: -1
            }
            Rectangle {
                id: storybookStatusGroupSurface
                visible: root.storybookChrome && statusIconsRow.visible && statusBar.anyIconShown
                x: statusIconsRow.x + statusBar.iconsStartX - 6
                y: statusIconsRow.y + (statusIconsRow.height - height) / 2
                width: Math.max(0, statusIconsRow.width - statusBar.iconsStartX + 12)
                height: 44
                radius: height / 2
                color: "#FFFFFF"
                border.width: 1
                border.color: "#D6EDF1"
                z: 0
            }

            // Only needed by non-pill themes: give status icons legibility
            // over bright photos without covering the rest of the picture.
            Rectangle {
                visible: root.galleryView && root.galleryAlbumIndex >= 0 &&
                         !root.storybookChrome && !root.statusIconsPillChrome && statusIconsRow.visible && statusBar.anyIconShown
                x: statusIconsRow.x + statusBar.iconsStartX - 8
                y: statusIconsRow.y + (statusIconsRow.height - height) / 2
                width: Math.max(0, statusIconsRow.width - statusBar.iconsStartX + 16)
                height: 44
                radius: root.galleryOverlayRadius(height)
                color: root.galleryOverlayColor
                border.width: root.galleryOverlayBorderWidth
                border.color: root.galleryOverlayBorderColor
            }

            // Only there while a stick is: always while it is read, afterwards
            // where the interface has no own row for it.
            Rectangle {
                id: usbMediaButton
                objectName: "usb-media-button"
                visible: (root.usbReading || (root.usbItems.length > 0 && root.usbOnPlug === "symbol"))
                         && !root.playerView && !root.gamesView && !root.galleryView
                         && !root.coloringBookView && !root.pianoView && !root.tonstudioView && !root.parentalLocked
                anchors.right: mediaSearchButton.left
                anchors.rightMargin: 8
                anchors.verticalCenter: statusIconsRow.verticalCenter
                width: visible ? 44 : 0
                height: 44
                z: 5
                radius: Math.min(height / 2, 12 * root.radiusFactor)
                color: usbTouch.pressed ? root.panelColor : root.cardColor
                border.width: 1
                border.color: root.lineColor
                opacity: root.usbReading ? 0.6 : 1
                Accessible.role: Accessible.Button
                Accessible.name: "USB"
                CategorySymbol { width: 26; height: 26; anchors.centerIn: parent; ink: root.statusTextColor; symbol: "usb" }
                MouseArea { id: usbTouch; anchors.fill: parent; onClicked: root.openUSB() }
            }

            // Optional media search is a separate control; it does not alter
            // the fixed status icons or the existing navigation stack.
            Rectangle {
                id: mediaSearchButton
                objectName: "media-search-button"
                visible: root.mediaSearchEnabled && !root.playerView
                         && !root.gamesView && !root.galleryView && !root.coloringBookView
                         && !root.pianoView && !root.tonstudioView && !root.parentalLocked
                anchors.right: statusIconsRow.left
                anchors.rightMargin: 8
                anchors.verticalCenter: statusIconsRow.verticalCenter
                width: visible ? 44 : 0
                height: 44
                z: 5
                radius: Math.min(height / 2, 12 * root.radiusFactor)
                color: mediaSearchTouch.pressed ? root.panelColor : root.cardColor
                border.width: 1
                border.color: root.lineColor
                Canvas {
                    anchors.centerIn: parent
                    width: 26; height: 26
                    property color ink: root.statusTextColor
                    onInkChanged: requestPaint()
                    onPaint: {
                        var ctx = getContext("2d"); ctx.clearRect(0, 0, width, height)
                        ctx.strokeStyle = ink; ctx.lineWidth = 3
                        ctx.lineCap = "round"; ctx.beginPath()
                        ctx.arc(11, 10, 7, 0, 2 * Math.PI)
                        ctx.moveTo(16, 16); ctx.lineTo(23, 23); ctx.stroke()
                    }
                }
                MouseArea { id: mediaSearchTouch; anchors.fill: parent; onClicked: mediaSearchOverlay.openSearch() }
            }

            Row {
                id: statusIconsRow
                visible: !root.pluginActive() || root.pluginSetting("showSystemInfo",true)
                anchors.right: parent.right
                // A little extra breathing room prevents the enlarged clock
                // and status glyphs from visually touching/cropping at the
                // physical right edge of the 800x480 display.
                anchors.rightMargin: 18
                anchors.verticalCenter: parent.verticalCenter
                anchors.verticalCenterOffset: root.floatingChrome ? 0 : root.statusBarTopInset / 2
                // Keep the enlarged touch targets from overlapping, so a
                // finger near the gap cannot trigger the neighbouring icon.
                spacing: (root.portraitLayout || root.storybookChrome || root.statusIconsPillChrome) ? 8 : 18

                // ROADMAP.md §15.9 (Phase 11 final owner decision):
                // SHORT TAP on status icons speaks the current state via TTS.
                // LONG PRESS opens the corresponding child-safe quick page:
                // speaker = output target, Wi-Fi = network, Bluetooth = pairing.
                // A long press must never also fire the short-tap TTS action.

                StatusBarApps {
                    id: statusBarApps
                    host: root
                    anchors.verticalCenter: parent.verticalCenter
                    // Nothing to press on a locked box.
                    opacity: root.parentalLocked ? 0 : 1
                    enabled: !root.parentalLocked
                }

                Rectangle {
                    objectName: "sleep-timer-chip"
                    Accessible.role: Accessible.Button
                    Accessible.name: root.trUi("sleep.title")
                    readonly property var timer: root.runningTimers.length > 0 ? root.runningTimers[0] : null
                    visible: root.backendOnline && (root.touchSleepEnabled || root.touchAlarmSetup || timer !== null)
                    width: visible ? (timer !== null ? 76 : 44) : 0
                    height: 44
                    radius: 12
                    anchors.verticalCenter: parent.verticalCenter
                    color: root.cardColor
                    border.color: root.lineColor
                    Row {
                        anchors.centerIn: parent
                        spacing: 5
                        CategorySymbol {
                            visible: parent.parent.timer !== null && parent.parent.timer.action !== "stop"
                            width: 18; height: 18
                            anchors.verticalCenter: parent.verticalCenter
                            ink: root.statusTextColor
                            symbol: visible ? parent.parent.timer.action : "moon"
                        }
                        Text {
                            anchors.verticalCenter: parent.verticalCenter
                            color: root.statusTextColor
                            font.pixelSize: 17
                            text: parent.parent.timer === null ? "☾"
                                : (parent.parent.timer.action === "stop" ? "☾ " : "") + Math.ceil(parent.parent.timer.seconds / 60) + "m"
                        }
                    }
                    MouseArea {
                        anchors.fill: parent
                        enabled: (root.touchSleepEnabled || root.touchAlarmSetup) && !root.parentalLocked
                        onClicked: if (root.touchSleepEnabled) sleepTimerDialog.open(); else root.alarmSetupOpen = true
                    }
                }
                Rectangle {
                    objectName: "profile-switch-chip"
                    // With switching off the dot still says whose turn it is.
                    visible: root.profileSwitcherVisible || !!root.touchProfiles.color
                    width: visible ? 32 : 0; height: 32
                    radius: height/2
                    anchors.verticalCenter: parent.verticalCenter
                    color: root.profileColor()
                    border.width: 2; border.color: root.statusTextColor
                    Text {anchors.centerIn:parent;text:"●";color:"#ffffff";font.pixelSize:16}
                    MouseArea {
                        anchors.fill:parent
                        pressAndHoldInterval:3000
                        onClicked: if(root.touchProfiles.mode==="tap")profileSwitcher.open()
                        onPressAndHold: if(root.touchProfiles.mode==="hold")profileSwitcher.open()
                    }
                }
                Item {
                    id: storybookTrackCountPill
                    visible: root.storybookChrome && root.contextBarActive() === "player"
                             && !root.showSpotifyBar && !root.isRadioActive()
                             && (root.playerState.queue || []).length > 0
                    anchors.verticalCenter: parent.verticalCenter
                    width: visible ? 66 : 0
                    height: 34
                    Rectangle {
                        anchors.left: parent.left; anchors.right: parent.right
                        anchors.top: parent.top; anchors.bottom: parent.bottom
                        anchors.topMargin: 3; anchors.bottomMargin: -3
                        radius: height / 2; color: "#164F63"; opacity: 0.18
                    }
                    Rectangle { anchors.fill: parent; radius: height / 2; color: "#FFFFFF"; border.width: 1; border.color: "#D6EDF1" }
                    Text {
                        anchors.centerIn: parent
                        text: String(Number(root.playerState.index || 0) + 1) + "/" + String((root.playerState.queue || []).length)
                        color: root.statusTextColor; font.pixelSize: 16; font.bold: true; font.family: root.uiFont
                    }
                }

                // Owner refinement 2026-09-29: move the precise volume
                // readout into the shared top status bar. The large white
                // speaker plus cyan sound waves are understandable without
                // reading; the percentage stays available for exact feedback.
                // A short tap speaks the same percentage via TTS.
                Item {
                    id: volumeStatusIcon
                    visible: root.statusIconShown("volume")
                    anchors.verticalCenter: parent.verticalCenter
                    width: root.storybookChrome ? 94 : 108
                    height: root.storybookChrome ? 36 : 32


                    Row {
                        z: 1
                        anchors.centerIn: parent
                        spacing: 6

                        Canvas {
                            id: statusVolumeCanvas
                            width: 42
                            height: root.storybookChrome ? 26 : 30
                            property int volumePercent: root.currentVolumePercent()
                            property color speakerColor: root.statusTextColor
                            property color waveColor: root.statusAccentColor
                            onVolumePercentChanged: requestPaint()
                            onSpeakerColorChanged: requestPaint()
                            onWaveColorChanged: requestPaint()
                            onPaint: {
                                var ctx = getContext("2d")
                                ctx.reset()
                                var p = Math.max(0, Math.min(100, volumePercent))
                                var cx = 17
                                var cy = height / 2

                                ctx.fillStyle = speakerColor
                                ctx.beginPath()
                                ctx.moveTo(3, cy - 4.5)
                                ctx.lineTo(9, cy - 4.5)
                                ctx.lineTo(16, cy - 10)
                                ctx.lineTo(16, cy + 10)
                                ctx.lineTo(9, cy + 4.5)
                                ctx.lineTo(3, cy + 4.5)
                                ctx.closePath()
                                ctx.fill()

                                var waves = root.currentVolumeWaveCount()
                                ctx.strokeStyle = waveColor
                                ctx.lineCap = "round"
                                ctx.lineWidth = 2.8

                                // The status icon grows visually with volume:
                                // 1-20 % no wave, 21-50 % one small wave,
                                // 51-80 % two waves, 81-100 % three waves.
                                if (waves >= 1) {
                                    ctx.beginPath()
                                    ctx.arc(cx, cy, 6.5, -0.75, 0.75)
                                    ctx.stroke()
                                }
                                if (waves >= 2) {
                                    ctx.beginPath()
                                    ctx.arc(cx, cy, 11, -0.75, 0.75)
                                    ctx.stroke()
                                }
                                if (waves >= 3) {
                                    ctx.beginPath()
                                    ctx.arc(cx, cy, 15.5, -0.75, 0.75)
                                    ctx.stroke()
                                }

                                // 0 % is deliberately different from merely
                                // quiet: a compact red X marks muted output.
                                if (waves < 0) {
                                    ctx.strokeStyle = "#FF4B57"
                                    ctx.lineWidth = 2.8
                                    ctx.lineCap = "round"
                                    ctx.beginPath()
                                    ctx.moveTo(24, 10)
                                    ctx.lineTo(34, 20)
                                    ctx.moveTo(34, 10)
                                    ctx.lineTo(24, 20)
                                    ctx.stroke()
                                }
                            }
                        }

                        Text {
                            anchors.verticalCenter: parent.verticalCenter
                            text: root.currentVolumePercent() + " %"
                            color: root.statusTextColor
                            font.pixelSize: root.storybookChrome ? 18 : 21
                            font.bold: true
                            font.family: root.uiFont
                        }
                    }

                    MouseArea {
                        id: volumeStatusTouch
                        anchors.fill: parent
                        anchors.margins: -7
                        enabled: !root.pending
                        property bool longPressFired: false
                        pressAndHoldInterval: 900
                        onPressed: longPressFired = false
                        onPressAndHold: {
                            longPressFired = true
                            root.statusVolumePanelVisible = false
                            root.openOutputPanel()
                        }
                        onClicked: {
                            if (longPressFired) return
                            root.openStatusVolumePanel()
                        }
                    }
                }

                Text {
                    visible: root.vpnConnected
                    anchors.verticalCenter: parent.verticalCenter
                    text: "VPN"
                    color: root.statusTextColor
                    font.family: root.uiFont
                    font.bold: true
                    font.pixelSize: root.storybookChrome ? 13 : 11
                }

                Item {
                    id: wifiStatusIcon
                    visible: root.statusIconShown("wifi")
                    anchors.verticalCenter: parent.verticalCenter
                    width: root.storybookChrome ? 42 : 36
                    height: root.storybookChrome ? 36 : 28
                    readonly property bool lanActive: root.networkStatus.connected && root.networkStatus.type === "ethernet"
                    opacity: lanActive || root.wifiStatus.connected ? 1 : 0.45

                    Text {
                        visible: wifiStatusIcon.lanActive
                        anchors.centerIn: parent
                        text: "LAN"
                        font.family: root.uiFont
                        font.pixelSize: root.storybookChrome ? 16 : 14
                        font.bold: true
                        color: root.statusTextColor
                    }

                    Row {
                        visible: !wifiStatusIcon.lanActive
                        z: 1
                        // The bars are bottom-aligned inside their own
                        // 22px-high row and that row is vertically centred.
                        // Previously they used the full 28px item height,
                        // making the Wi-Fi glyph look a few pixels too low.
                        anchors.horizontalCenter: parent.horizontalCenter
                        anchors.verticalCenter: parent.verticalCenter
                        height: 22
                        spacing: 2
                        Repeater {
                            model: 4
                            delegate: Rectangle {
                                width: 6
                                height: 7 + index * 5
                                anchors.bottom: parent.bottom
                                radius: root.radiusFactor * 1
                                color: index < root.signalLevel(root.wifiStatus.quality_percent)
                                       ? root.signalColor(root.wifiStatus.quality_percent)
                                       : Qt.rgba(root.statusMutedTextColor.r, root.statusMutedTextColor.g, root.statusMutedTextColor.b, 0.28)
                            }
                        }
                    }

                    Text {
                        visible: root.wifiBusy
                        anchors.centerIn: parent
                        text: "↻"
                        color: root.statusAccentColor
                        font.pixelSize: 24
                        font.family: root.uiFont
                        NumberAnimation on rotation {
                            running: root.wifiBusy
                            loops: Animation.Infinite
                            from: 0
                            to: 360
                            duration: 700
                        }
                    }

                    // §15.8 touch-point feedback: a small dot at the touch
                    // position, growing/filling during the hold, rather
                    // than the old bottom progress bar or a full ring.
                    Rectangle {
                        x: wifiStatusTouch.x + wifiStatusTouch.mouseX - width / 2
                        y: wifiStatusTouch.y + wifiStatusTouch.mouseY - height / 2
                        width: 10 + 24 * Math.min(1, root.wifiHoldMs / 1000)
                        height: width
                        radius: width / 2
                        color: root.statusAccentColor
                        visible: wifiStatusTouch.pressed
                        opacity: 0.6 * Math.min(1, root.wifiHoldMs / 1000)
                    }

                    MouseArea {
                        id: wifiStatusTouch
                        anchors.fill: parent
                        anchors.margins: -10
                        property bool longPressFired: false
                        pressAndHoldInterval: 1000
                        onPressed: {
                            longPressFired = false
                            root.wifiHoldMs = 0
                            wifiHoldProgress.start()
                        }
                        onReleased: {
                            wifiHoldProgress.stop()
                            root.wifiHoldMs = 0
                        }
                        onCanceled: {
                            wifiHoldProgress.stop()
                            root.wifiHoldMs = 0
                        }
                        onPressAndHold: {
                            wifiHoldProgress.stop()
                            root.wifiHoldMs = 0
                            longPressFired = true
                            root.openWifiPanel()
                        }
                        onClicked: {
                            if (longPressFired) return
                            root.speakText("system", "wifi-status", root.wifiStatusSpeechText())
                        }
                    }

                    Timer {
                        id: wifiHoldProgress
                        interval: 30
                        repeat: true
                        onTriggered: root.wifiHoldMs = Math.min(1000, root.wifiHoldMs + interval)
                    }
                }

                Item {
                    id: bluetoothStatusIcon
                    anchors.verticalCenter: parent.verticalCenter
                    visible: root.bluetoothEnabled && root.statusIconShown("bluetooth")
                    width: visible ? (root.validBluetoothBattery(root.bluetoothHeadphoneBattery)
                                      ? (root.storybookChrome ? 85 : 79)
                                      : (root.storybookChrome ? 40 : 32)) : 0
                    height: root.storybookChrome ? 36 : 30
                    opacity: root.bluetoothConnected() ? 1 : 0.45

                    Canvas {
                        z: 1
                        id: bluetoothGlyph
                        anchors.left: parent.left
                        anchors.verticalCenter: parent.verticalCenter
                        width: root.storybookChrome ? 40 : 32
                        height: parent.height
                        antialiasing: true
                        property bool headphoneMode: root.validBluetoothBattery(root.bluetoothHeadphoneBattery)
                        property color glyphColor: root.bluetoothConnected() ? root.statusAccentColor : root.statusMutedTextColor
                        onHeadphoneModeChanged: requestPaint()
                        onGlyphColorChanged: requestPaint()
                        onWidthChanged: requestPaint()
                        onHeightChanged: requestPaint()
                        onPaint: {
                            var ctx = getContext("2d")
                            ctx.clearRect(0, 0, width, height)
                            ctx.strokeStyle = glyphColor
                            ctx.lineWidth = Math.max(2, width * 0.09)
                            ctx.lineCap = "round"
                            ctx.lineJoin = "round"
                            if (headphoneMode) {
                                // Connected headset: replace the BT glyph with
                                // headphones so the separate percentage is clear.
                                ctx.beginPath()
                                ctx.arc(width * 0.5, height * 0.48, width * 0.27, Math.PI, 0, false)
                                ctx.moveTo(width * 0.23, height * 0.48)
                                ctx.lineTo(width * 0.23, height * 0.81)
                                ctx.moveTo(width * 0.77, height * 0.48)
                                ctx.lineTo(width * 0.77, height * 0.81)
                                ctx.stroke()
                                ctx.fillStyle = glyphColor
                                ctx.fillRect(width * 0.15, height * 0.60, width * 0.16, height * 0.25)
                                ctx.fillRect(width * 0.69, height * 0.60, width * 0.16, height * 0.25)
                                return
                            }
                            var left = width * 0.18
                            var center = width * 0.48
                            var right = width * 0.78
                            ctx.strokeStyle = glyphColor
                            ctx.lineWidth = Math.max(2, width * 0.09)
                            ctx.lineCap = "round"
                            ctx.lineJoin = "round"
                            ctx.beginPath()
                            ctx.moveTo(center, height * 0.08)
                            ctx.lineTo(right, height * 0.29)
                            ctx.lineTo(center, height * 0.50)
                            ctx.lineTo(right, height * 0.71)
                            ctx.lineTo(center, height * 0.92)
                            ctx.lineTo(center, height * 0.08)
                            ctx.moveTo(left, height * 0.25)
                            ctx.lineTo(right, height * 0.71)
                            ctx.moveTo(left, height * 0.75)
                            ctx.lineTo(right, height * 0.29)
                            ctx.stroke()
                        }
                    }

                    Text {
                        visible: root.validBluetoothBattery(root.bluetoothHeadphoneBattery)
                        anchors.left: bluetoothGlyph.right
                        anchors.leftMargin: 2
                        anchors.verticalCenter: parent.verticalCenter
                        width: 44
                        horizontalAlignment: Text.AlignHCenter
                        text: visible ? Math.round(root.bluetoothHeadphoneBattery) + "%" : ""
                        color: root.bluetoothBatteryColor(root.bluetoothHeadphoneBattery)
                        font.pixelSize: root.storybookChrome ? 17 : 15
                        font.bold: true
                        font.family: root.uiFont
                    }

                    MouseArea {
                        id: bluetoothStatusTouch
                        anchors.fill: parent
                        anchors.margins: -9
                        enabled: !root.pending
                        property bool longPressFired: false
                        pressAndHoldInterval: 900
                        onPressed: longPressFired = false
                        onPressAndHold: {
                            longPressFired = true
                            root.openBluetoothPanel()
                        }
                        onClicked: {
                            if (longPressFired) return
                            if (root.ttsEnabled) root.speakText("system", "bluetooth-status", root.bluetoothStatusSpeechText())
                        }
                    }
                }

                Item {
                    // Centered like the neighbouring status icons; the former
                    // -2 offset lifted the battery above them in every
                    // non-floating theme (measured offscreen: 2 px too high).
                    id: batteryStatusIcon
                    anchors.verticalCenter: parent.verticalCenter
                    visible: root.mupihatStatus.enabled === true && root.mupihatStatus.battery_present === true
                             && root.statusIconShown("battery")
                    // Portrait battery: rotating the established battery
                    // renderer keeps all three selectable icon styles and
                    // naturally turns their left-to-right fill into a
                    // bottom-to-top fill. The charging/mains bolt is a
                    // separate glyph beside it, never painted over the cell.
                    width: visible ? (root.storybookChrome ? 54 : 52) : 0
                    height: root.storybookChrome ? 36 : 40
                    opacity: root.batteryKnown() ? 1 : 0.45

                    Canvas {
                        z: 1
                        id: batteryCanvas
                        anchors.verticalCenter: parent.verticalCenter
                        anchors.left: parent.left
                        anchors.leftMargin: 1
                        width: 26
                        height: 38
                        antialiasing: true

                        function roundedRect(ctx, x, y, w, h, r) {
                            var rr = Math.max(0, Math.min(r, Math.min(w, h) / 2))
                            ctx.beginPath()
                            ctx.moveTo(x + rr, y)
                            ctx.lineTo(x + w - rr, y)
                            ctx.quadraticCurveTo(x + w, y, x + w, y + rr)
                            ctx.lineTo(x + w, y + h - rr)
                            ctx.quadraticCurveTo(x + w, y + h, x + w - rr, y + h)
                            ctx.lineTo(x + rr, y + h)
                            ctx.quadraticCurveTo(x, y + h, x, y + h - rr)
                            ctx.lineTo(x, y + rr)
                            ctx.quadraticCurveTo(x, y, x + rr, y)
                            ctx.closePath()
                        }

                        onPaint: {
                            var ctx = getContext("2d")
                            ctx.reset()

                            var percent = Math.max(0, Math.min(100, root.batteryPercentValue()))
                            var ratio = root.batteryKnown() ? percent / 100 : 0
                            var fill = root.batteryColor(percent)
                            var outline = root.statusTextColor
                            var dark = "#161b22"
                            var style = root.batteryIconStyle

                            // Top terminal.
                            ctx.fillStyle = outline
                            roundedRect(ctx, 9, 1, 8, 4, 1.5)
                            ctx.fill()

                            if (style === "round") {
                                // Kid-friendly rounded: four chunky segments,
                                // lighting from bottom to top.
                                roundedRect(ctx, 3, 5, 20, 31, 7)
                                ctx.lineWidth = 2
                                ctx.strokeStyle = outline
                                ctx.stroke()

                                var filled = percent <= 0 ? 0 : Math.ceil(percent / 25)
                                for (var i = 0; i < 4; ++i) {
                                    var yy = 28 - i * 6
                                    roundedRect(ctx, 6, yy, 14, 4.5, 2.2)
                                    ctx.fillStyle = i < filled ? fill : dark
                                    ctx.fill()
                                }
                            } else if (style === "retro") {
                                // "Kindgerecht MuPiBox": a friendly rounded
                                // battery whose face remains readable even at
                                // a low charge. The fill and the expression are
                                // deliberately independent layers.
                                roundedRect(ctx, 3, 5, 20, 31, 6)
                                ctx.lineWidth = 2
                                ctx.strokeStyle = outline
                                ctx.stroke()

                                var kidInnerH = 25
                                if (ratio > 0) {
                                    var kidFillH = Math.max(1, kidInnerH * ratio)
                                    roundedRect(ctx, 6, 8 + (kidInnerH - kidFillH), 14, kidFillH, 3)
                                    ctx.fillStyle = fill
                                    ctx.fill()
                                }

                                var mood = root.batteryMood(percent)
                                var faceColor = percent <= 60 ? outline : "#10151c"
                                ctx.fillStyle = faceColor
                                ctx.strokeStyle = faceColor
                                ctx.lineCap = "round"
                                ctx.lineWidth = 1.8

                                // Eyes.
                                ctx.beginPath()
                                ctx.arc(9, 18, 1.25, 0, Math.PI * 2)
                                ctx.arc(17, 18, 1.25, 0, Math.PI * 2)
                                ctx.fill()

                                // Mouth: :)  :|  :/  :(
                                ctx.beginPath()
                                if (mood === "happy") {
                                    ctx.arc(13, 22, 4, 0.25, Math.PI - 0.25)
                                } else if (mood === "neutral") {
                                    ctx.moveTo(10, 24)
                                    ctx.lineTo(16, 24)
                                } else if (mood === "uneasy") {
                                    ctx.moveTo(10, 25)
                                    ctx.lineTo(16, 22)
                                } else {
                                    ctx.arc(13, 27, 4, Math.PI + 0.25, Math.PI * 2 - 0.25)
                                }
                                ctx.stroke()
                            } else {
                                // Minimal modern: smooth proportional fill.
                                roundedRect(ctx, 3, 5, 20, 31, 4)
                                ctx.lineWidth = 2
                                ctx.strokeStyle = outline
                                ctx.stroke()

                                if (ratio > 0) {
                                    var innerH = 25
                                    var fillH = Math.max(1, innerH * ratio)
                                    roundedRect(ctx, 6, 8 + (innerH - fillH), 14, fillH, 2)
                                    ctx.fillStyle = fill
                                    ctx.fill()
                                }
                            }
                        }

                        Connections {
                            target: root
                            function onMupihatStatusChanged() { batteryCanvas.requestPaint() }
                            function onBatteryIconStyleChanged() { batteryCanvas.requestPaint() }
                            function onTextColorChanged() { batteryCanvas.requestPaint() }
                        }
                    }

                    Canvas {
                        id: batteryPowerBolt
                        // The bolt means "external power connected". The
                        // charger can legitimately report "done"/idle while
                        // the cable is still attached (as on the real box),
                        // so using charging=true alone would make the bolt
                        // disappear exactly when mains power is still present.
                        visible: root.mupihatStatus.external_power === true || root.batteryIsCharging()
                        anchors.verticalCenter: parent.verticalCenter
                        anchors.left: batteryCanvas.right
                        anchors.leftMargin: 3
                        width: 18
                        height: 28
                        antialiasing: true

                        onVisibleChanged: requestPaint()
                        onPaint: {
                            var ctx = getContext("2d")
                            ctx.reset()

                            // Clean, classic "flash" silhouette. The previous
                            // narrow outlined polygon visually broke into two
                            // white fragments on the real 5-inch display.
                            // Draw one broad connected shape with only a
                            // subtle offset shadow instead of a heavy outline.
                            function boltPath(dx, dy) {
                                ctx.beginPath()
                                ctx.moveTo(11.2 + dx, 1.0 + dy)
                                ctx.lineTo(2.4 + dx, 14.8 + dy)
                                ctx.lineTo(8.1 + dx, 14.8 + dy)
                                ctx.lineTo(6.4 + dx, 27.0 + dy)
                                ctx.lineTo(16.0 + dx, 10.7 + dy)
                                ctx.lineTo(10.2 + dx, 10.7 + dy)
                                ctx.closePath()
                            }

                            boltPath(1.0, 1.1)
                            ctx.fillStyle = "#10131A"
                            ctx.fill()

                            boltPath(0, 0)
                            ctx.fillStyle = root.statusAccentColor
                            ctx.fill()
                        }

                        Connections {
                            target: root
                            function onMupihatStatusChanged() { batteryPowerBolt.requestPaint() }
                            function onTextColorChanged() { batteryPowerBolt.requestPaint() }
                            function onStatusAccentColorChanged() { batteryPowerBolt.requestPaint() }
                        }
                    }

                    // Phase 11 final gesture: a simple tap speaks the
                    // current battery state; holding on Home opens the parent menu.
                    MouseArea {
                        id: batteryTouch
                        anchors.fill: parent
                        anchors.margins: -11
                        enabled: !root.pending && (root.ttsEnabled || homeListView.onHome)
                        pressAndHoldInterval: root.parentHoldMs
                        onPressAndHold: if (homeListView.onHome) root.displayPowerMenuOpen = true
                        onClicked: if (root.ttsEnabled) root.speakText("system", "battery-level", root.batteryLevelSpeechText())
                    }
                }

                // The supply is too weak: a sign only, the advice is in the admin page.
                Text {
                    objectName: "status-power-warning"
                    visible: root.powerWarning && root.extras.hide_power_warning !== true
                    anchors.verticalCenter: parent.verticalCenter
                    text: "⚠"
                    color: root.warningColor
                    font.pixelSize: 26
                }

                Item {
                    id: clockStatusIcon
                    objectName: "status-clock"
                    readonly property bool analog: root.extras.clock_style === "analog"
                    visible: root.statusIconShown("clock")
                    anchors.verticalCenter: parent.verticalCenter
                    width: analog ? 40 : root.clockFormat === "12h" ? 103 : (root.storybookChrome ? 66 : 78)
                    height: 36

                    Text {
                        z: 1
                        visible: !clockStatusIcon.analog
                        anchors.centerIn: parent
                        text: root.clockText
                        color: root.statusTextColor
                        font.pixelSize: root.clockFormat === "12h" ? 19 : 22
                        font.bold: true
                        font.family: root.uiFont
                    }

                    // A dial has twelve hours whatever the clock format says.
                    Rectangle {
                        objectName: "status-dial"
                        z: 1
                        visible: clockStatusIcon.analog
                        anchors.centerIn: parent
                        width: 32; height: 32; radius: 16
                        color: "transparent"
                        border.width: 2; border.color: root.statusTextColor
                        Rectangle {
                            objectName: "status-hour-hand"
                            x: 14.5; y: 7; width: 3; height: 9; radius: 1.5
                            color: root.statusTextColor
                            transformOrigin: Item.Bottom
                            rotation: (root.localMinute % 720) * 0.5
                        }
                        Rectangle {
                            objectName: "status-minute-hand"
                            x: 15; y: 3; width: 2; height: 13; radius: 1
                            color: root.statusAccentColor
                            transformOrigin: Item.Bottom
                            rotation: (root.localMinute % 60) * 6
                        }
                    }

                    // Phase 11 final gesture: a simple tap speaks the
                    // current time naturally; holding on Home opens the parent menu.
                    MouseArea {
                        id: clockTouch
                        anchors.fill: parent
                        anchors.margins: -8
                        enabled: !root.pending && (root.ttsEnabled || homeListView.onHome)
                        pressAndHoldInterval: root.parentHoldMs
                        onPressAndHold: if (homeListView.onHome) root.displayPowerMenuOpen = true
                        onClicked: if (root.ttsEnabled) root.speakText("system", "current-time", root.timeSpeechText())
                    }
                }

                Rectangle {
                    objectName: "status-key-lock"
                    Accessible.role: Accessible.Button
                    Accessible.name: root.trUi("keylock.lock")
                    Accessible.onPressAction: root.lockKeys()
                    visible: root.keyLockShown && !root.parentalLocked
                    width: visible ? 44 : 0
                    height: 44
                    radius: 12
                    anchors.verticalCenter: parent.verticalCenter
                    color: root.cardColor
                    border.color: root.lineColor
                    CategorySymbol { width: 20; height: 20; anchors.centerIn: parent; ink: root.statusTextColor; symbol: "lock" }
                    MouseArea { anchors.fill: parent; onClicked: root.lockKeys() }
                }

                // Same menu and confirmation as a long press on Home.
                Rectangle {
                    objectName: "status-power"
                    Accessible.role: Accessible.Button
                    Accessible.name: root.trUi("power.title")
                    visible: root.statusPowerShown && root.touchPINSet && !root.parentalLocked
                    width: visible ? 44 : 0
                    height: 44
                    radius: 12
                    anchors.verticalCenter: parent.verticalCenter
                    color: root.cardColor
                    border.color: root.lineColor
                    CategorySymbol { width: 20; height: 20; anchors.centerIn: parent; ink: root.statusTextColor; symbol: "poweroff" }
                    MouseArea { anchors.fill: parent; onClicked: root.openStatusPower() }
                }
            }
        }

        // Release hidden modern delegates while Classic is selected. Disabling
        // this binding restores the modern ListView's original model binding.
        Binding {
            target: homeListView
            property: "model"
            when: root.classicHome || root.categoryCards
            value: null
            restoreMode: Binding.RestoreBindingOrValue
        }
        Loader {
            id: classicHomeLoader
            anchors.fill: homeListView
            anchors.topMargin: homeListView.topMargin
            active: root.classicHome || root.categoryCards
            visible: active && (homeListView.onHome || (contentFlick.onCategory && contentFlick.inClassic))
            sourceComponent: ClassicHome {
                host: root
                categories: root.homeVisibleCategories
                symbols: root.classicSymbols
                hiddenCategories: root.classicHome ? root.classicHiddenCategories : ({})
                categoryCards: root.categoryCards
                cardLayout: root.categoryCardsLayout
                openedCategory: root.activeCategory
                headerSlot: classicHeaderSlot
                railPosition: root.classicSymbolRail
                allowHeader: !root.classicSymbolRailOnly
                layout: root.classicLayout
            }
        }

        Loader {
            id: powerMenuLoader
            anchors.fill: parent
            z: 1800
            active: root.displayPowerMenuOpen
            sourceComponent: DisplayPowerMenu {
                host: root
                onClosed: root.displayPowerMenuOpen = false
            }
        }

        // Quick volume control: stays above the normal UI, but below system
        // screensaver/standby overlays. A tap outside closes it without
        // accidentally launching content underneath.
        Item {
            id: statusVolumeOverlay
            anchors.fill: parent
            z: 1200
            visible: root.statusVolumePanelVisible && statusBar.visible && volumeStatusIcon.visible
            onVisibleChanged: {
                if (!visible) {
                    statusVolumeAutoHide.stop()
                    root.statusVolumePanelVisible = false
                }
            }

            MouseArea {
                anchors.fill: parent
                onClicked: root.statusVolumePanelVisible = false
            }

            Rectangle {
                id: statusVolumeCard
                width: 320
                height: 160
                x: Math.max(10, Math.min(canvas.width - width - 10,
                    statusBar.x + statusIconsRow.x + volumeStatusIcon.x
                    + volumeStatusIcon.width / 2 - width / 2))
                y: Math.min(canvas.height - height - 10, statusBar.y + statusBar.height + 8)
                radius: Math.max(8, root.radiusFactor * 14)
                color: root.cardColor
                border.color: root.accentColor
                border.width: 2

                Column {
                    anchors.fill: parent
                    anchors.margins: 14
                    spacing: 4

                    Item {
                        width: parent.width
                        height: 30
                        Text {
                            anchors.left: parent.left
                            anchors.verticalCenter: parent.verticalCenter
                            text: root.trUi("audio.volume")
                            font.family: root.uiFont
                            font.pixelSize: 19
                            font.bold: true
                            color: root.textColor
                        }
                        Text {
                            anchors.right: parent.right
                            anchors.verticalCenter: parent.verticalCenter
                            text: Math.round(statusVolumeSlider.value) + " %"
                            font.family: root.uiFont
                            font.pixelSize: 20
                            font.bold: true
                            color: root.accentColor
                        }
                    }

                    Slider {
                        id: statusVolumeSlider
                        width: parent.width
                        height: 52
                        from: 0
                        to: 100
                        stepSize: 1
                        snapMode: Slider.SnapAlways
                        enabled: root.backendOnline && !root.pending && !root.spotifyPending
                        onPressedChanged: {
                            if (pressed) {
                                statusVolumeAutoHide.stop()
                            } else {
                                if (Math.round(value) !== root.currentVolumePercent())
                                    root.setStatusVolumePercent(value)
                                statusVolumeAutoHide.restart()
                            }
                        }
                        background: Rectangle {
                            x: statusVolumeSlider.leftPadding
                            y: statusVolumeSlider.topPadding + statusVolumeSlider.availableHeight / 2 - height / 2
                            width: statusVolumeSlider.availableWidth
                            height: 12
                            radius: 6
                            color: root.panelColor
                            Rectangle {
                                width: statusVolumeSlider.visualPosition * parent.width
                                height: parent.height
                                radius: parent.radius
                                color: root.accentColor
                            }
                        }
                        handle: Rectangle {
                            x: statusVolumeSlider.leftPadding
                               + statusVolumeSlider.visualPosition * (statusVolumeSlider.availableWidth - width)
                            y: statusVolumeSlider.topPadding + statusVolumeSlider.availableHeight / 2 - height / 2
                            width: 32
                            height: 32
                            radius: width / 2
                            color: root.textColor
                            border.color: root.accentColor
                            border.width: 3
                        }
                    }

                    Item {
                        width: parent.width
                        height: 35
                        Text {
                            anchors.left: parent.left
                            anchors.verticalCenter: parent.verticalCenter
                            text: "0 %"
                            color: root.mutedColor
                            font.pixelSize: 13
                            font.family: root.uiFont
                        }
                        Text {
                            anchors.horizontalCenter: parent.horizontalCenter
                            anchors.verticalCenter: parent.verticalCenter
                            text: "100 %"
                            color: root.mutedColor
                            font.pixelSize: 13
                            font.family: root.uiFont
                        }
                        Rectangle {
                            visible: root.ttsEnabled
                            anchors.right: parent.right
                            anchors.verticalCenter: parent.verticalCenter
                            width: 94
                            height: 32
                            radius: Math.max(5, root.radiusFactor * 8)
                            color: statusVolumeSpeakTouch.pressed ? root.accentPressedColor : root.panelColor
                            Text {
                                anchors.centerIn: parent
                                text: root.trUi("audio.speech")
                                color: root.textColor
                                font.pixelSize: 13
                                font.family: root.uiFont
                            }
                            MouseArea {
                                id: statusVolumeSpeakTouch
                                anchors.fill: parent
                                onClicked: {
                                    root.speakText("system", "volume-level", root.volumeSpeechText())
                                    statusVolumeAutoHide.restart()
                                }
                            }
                        }
                    }
                }
            }

            Connections {
                target: root
                function onPlayerStateChanged() {
                    if (root.statusVolumePanelVisible && !root.showSpotifyBar && !statusVolumeSlider.pressed)
                        statusVolumeSlider.value = root.currentVolumePercent()
                }
                function onSpotifyStateChanged() {
                    if (root.statusVolumePanelVisible && root.showSpotifyBar && !statusVolumeSlider.pressed)
                        statusVolumeSlider.value = root.currentVolumePercent()
                }
                function onShowSpotifyBarChanged() {
                    if (root.statusVolumePanelVisible && !statusVolumeSlider.pressed)
                        statusVolumeSlider.value = root.currentVolumePercent()
                }
            }
        }
        Timer {
            id: statusVolumeAutoHide
            interval: 8000
            repeat: false
            onTriggered: root.statusVolumePanelVisible = false
        }

        // Theme-controlled top-bar depth. This deliberately uses simple
        // geometry instead of a graphical-effects dependency so it works on
        // the small Raspberry Pi Qt runtime as well as on development hosts.
        Rectangle {
            id: statusBarShadow
            visible: statusBar.visible && !(root.galleryView && root.galleryAlbumIndex >= 0) &&
                     !(root.pluginActive() && root.pluginSetting("fullScreen",false)) &&
                     !root.storybookChrome && !root.statusIconsPillChrome &&
                     root.statusShadowStyle !== "none" && Number(root.themeDef.statusAlpha) > 0.02
            z: 69
            x: statusBar.x + (root.statusShadowStyle === "deep" ? 3 : (root.statusShadowStyle === "glow" ? -4 : 1))
            y: statusBar.y + (root.statusShadowStyle === "deep" ? 7 : (root.statusShadowStyle === "glow" ? -4 : 4))
            width: statusBar.width + (root.statusShadowStyle === "glow" ? 8 : 0)
            height: statusBar.height + (root.statusShadowStyle === "glow" ? 8 : 0)
            radius: statusBar.radius + (root.statusShadowStyle === "glow" ? 4 : 0)
            color: root.statusShadowStyle === "glow" ? root.statusAccentColor : "#000000"
            opacity: root.statusShadowStyle === "deep" ? 0.44 : (root.statusShadowStyle === "glow" ? 0.24 : 0.24)
        }

        Tonstudio {
            anchors.fill: parent
            visible: root.tonstudioView
            z: 68
            apiBase: root.apiBase
            language: root.boxLanguage
            foreground: root.textColor
            panel: root.backgroundColor
            accent: root.accentColor
        }

        Rectangle {
            id: gamesLayer
            anchors.fill: parent
            visible: root.gamesView
            z: 68
            // Reveal the selected theme behind system-background plugins.
            // A solid Games layer here previously covered the wallpaper.
            color: (root.gamesScreen === "menu" ||
                    (root.pluginActive() && root.pluginSetting("background", "system") === "system"))
                   ? "transparent" : root.backgroundColor

            MouseArea { anchors.fill: parent }

            Loader {
                id: communityWebLoader
                anchors.fill: parent
                z: 25
                active: root.gamesView && root.gamesScreen === "plugin" && !!root.activeTouchPlugin.id &&
                        root.activeTouchPlugin.runtime === "web"
                visible: active
                source: "game/CommunityWebView.qml"
                onLoaded: {
                    item.apiBase = root.apiBase
                    item.appTitle = root.activeTouchPlugin.name
                    item.language = String(root.boxLanguage || "de")
                    item.renderScale = Qt.binding(function() { return Math.min(5, Math.max(1, root.uiScale)) })
                    // One shared system bar. The plugin browser begins below
                    // it so native Back/title/battery never obscure the app.
                    item.chromeInset = root.pluginSetting("fullScreen",false) ? 0 :
                        (!root.pluginSetting("showBackButton",true) && !root.pluginSetting("showSystemInfo",true)
                        ? 0 : statusBar.y + statusBar.height + 7)
                    item.backgroundMode = root.pluginSetting("background","system")
                    item.hostBackgroundColor = root.backgroundColor
                    item.wallpaperURL = root.pluginWallpaperURL()
                    item.wallpaperAdjustment = root.appBackgroundAdjustment
                    // Set the app ID last: changing it loads Chromium. Otherwise
                    // the first navigation races the wallpaper URL and reloads.
                    item.appID = root.activeTouchPlugin.id
                    item.exitRequested.connect(function(reason) { root.exitTouchPlugin(reason) })
                    item.forceActiveFocus()
                }
            }
            Binding {
                target: communityWebLoader.item
                property: "chromeInset"
                when: communityWebLoader.item !== null
                value: root.pluginSetting("fullScreen",false) ? 0 :
                    (!root.pluginSetting("showBackButton",true) && !root.pluginSetting("showSystemInfo",true)
                    ? 0 : statusBar.y + statusBar.height + 7)
            }
            Binding {
                target: communityWebLoader.item
                property: "backgroundMode"
                when: communityWebLoader.item !== null
                value: root.pluginSetting("background","system")
            }
            Binding {
                target: communityWebLoader.item
                property: "hostBackgroundColor"
                when: communityWebLoader.item !== null
                value: root.backgroundColor
            }
            Binding {
                target: communityWebLoader.item
                property: "wallpaperURL"
                when: communityWebLoader.item !== null
                value: root.pluginWallpaperURL()
            }
            Binding {
                target: communityWebLoader.item
                property: "wallpaperAdjustment"
                when: communityWebLoader.item !== null
                value: root.appBackgroundAdjustment
            }
            // Declarative Qt Quick scenes avoid WebEngine entirely. The scene
            // JSON contains no executable QML/JS, so it is safe to draw inside
            // the privileged Qt process. Arbitrary QML would NOT be safe here.
            Loader {
                id: communityQtSceneLoader
                anchors.fill: parent
                z: 25
                active: root.gamesView && root.gamesScreen === "plugin" && !!root.activeTouchPlugin.id &&
                        root.activeTouchPlugin.runtime === "qtquick-scene"
                visible: active
                source: "game/CommunityQtScene.qml"
                onLoaded: {
                    item.apiBase = root.apiBase
                    item.appTitle = root.activeTouchPlugin.name
                    item.language = String(root.boxLanguage || "de")
                    item.chromeInset = root.pluginSetting("fullScreen",false) ? 0 :
                        (!root.pluginSetting("showBackButton",true) && !root.pluginSetting("showSystemInfo",true)
                        ? 0 : statusBar.y + statusBar.height + 7)
                    item.backgroundMode = root.pluginSetting("background","app")
                    item.hostBackgroundColor = root.backgroundColor
                    item.entry = root.activeTouchPlugin.entry
                    item.appID = root.activeTouchPlugin.id
                    item.exitRequested.connect(function(reason) { root.exitTouchPlugin(reason) })
                    item.forceActiveFocus()
                }
            }
            Binding {
                target: communityQtSceneLoader.item
                property: "chromeInset"
                when: communityQtSceneLoader.item !== null
                value: root.pluginSetting("fullScreen",false) ? 0 :
                    (!root.pluginSetting("showBackButton",true) && !root.pluginSetting("showSystemInfo",true)
                    ? 0 : statusBar.y + statusBar.height + 7)
            }
            Binding {
                target: communityQtSceneLoader.item
                property: "backgroundMode"
                when: communityQtSceneLoader.item !== null
                value: root.pluginSetting("background","app")
            }
            Loader {
                id: communityLinksLoader
                anchors.fill: parent
                z: 25
                readonly property bool requested: root.gamesView && root.gamesScreen === "plugin" &&
                    root.activeTouchPlugin.runtime === "links"
                // Like the Lost Notes page: stays loaded once it was needed.
                property bool initialized: false
                active: requested || initialized
                visible: requested
                source: "game/LinksPage.qml"
                onLoaded: {
                    item.apiBase = root.apiBase
                    item.title = Qt.binding(function() { return String(root.activeTouchPlugin.name || "") })
                    item.tr = Qt.binding(function() { var language = root.boxLanguage; return function(key) { return root.trUi(key) } })
                    item.exitRequested.connect(function(reason) { root.exitTouchPlugin(reason) })
                    initialized = true
                    item.requested = requested
                }
                onRequestedChanged: {
                    if (item) item.requested = requested
                }
            }
            Loader {
                id: notesGuestLoader
                anchors.fill: parent
                z: 25
                readonly property bool requested: root.gamesView && root.gamesScreen === "plugin" &&
                    root.activeTouchPlugin.runtime === "qtquick"
                property bool initialized: false
                active: requested || initialized
                visible: requested
                source: "game/guest/NotesGuestPage.qml"
                onLoaded: {
                    item.showBackButton = Qt.binding(function() { return root.pluginSetting("showBackButton",true) })
                    item.apiBase = root.apiBase
                    item.language = String(root.boxLanguage || "de")
                    item.exitRequested.connect(function(reason) { root.exitTouchPlugin(reason) })
                    initialized = true
                    item.requested = requested
                }
                onRequestedChanged: {
                    if (item) item.requested = requested
                }
            }
            Rectangle {
                anchors.fill: parent
                z: 26
                visible: root.gamesScreen === "plugin" &&
                    (communityQtSceneLoader.status === Loader.Error ||
                     (communityLinksLoader.requested && communityLinksLoader.status === Loader.Error) ||
                     (notesGuestLoader.requested && notesGuestLoader.status === Loader.Error))
                color: "#15263f"
                Text {
                    anchors.centerIn: parent
                    text: root.trUi("games.plugin_qt_renderer_unavailable")
                    color: "white"; font.pixelSize: 19; width: 620; wrapMode: Text.WordWrap
                }
                MouseArea { anchors.fill:parent;onClicked:root.exitTouchPlugin("qtquick_renderer_error") }
            }
            Rectangle {
                anchors.fill: parent
                z: 26
                visible: root.gamesScreen === "plugin" && communityWebLoader.status === Loader.Error
                color: "#15263f"
                Text {
                    anchors.centerIn: parent
                    text: root.trUi("games.plugin_renderer_unavailable")
                    color: "white"; font.pixelSize: 19; width: 620; wrapMode: Text.Wrap
                }
                MouseArea { anchors.fill: parent; onClicked: root.exitTouchPlugin("renderer_error_tapped") }
            }

        }


        // Photo gallery: browse albums, then swipe or tap to change photos.
        // All images are served read-only by the gallery API, never from
        // arbitrary file:// paths or unvalidated user URLs.
        Rectangle {
            id: galleryLayer
            anchors.fill: parent
            visible: root.galleryView
            z: 69
            color: root.backgroundColor
            MouseArea { anchors.fill: parent }
            // No branded loading overlay in the gallery for now.
            // The ordinary root.trUi("gallery.loading_albums") label below remains.
            Item {
                anchors.fill: parent
                visible: root.galleryAlbumIndex < 0
                Text {
                    x: 32; y: 78; width: parent.width - 64
                    text: root.galleryBusy ? root.trUi("gallery.loading_albums") : root.galleryError ? root.galleryError : root.galleryAlbums.length === 0 ? root.trUi("gallery.no_albums") : root.trUi("gallery.choose_album")
                    color: root.textColor; font.family: root.uiFont; font.pixelSize: 21
                }
                GridView {
                    id: galleryAlbumGrid
                    x: 30; y: 123
                    width: parent.width - 60
                    height: parent.height - y - 10
                    clip: true
                    cellWidth: Math.max(150, width / 3)
                    cellHeight: 172
                    model: root.galleryAlbums
                    boundsBehavior: Flickable.StopAtBounds
                    delegate: Rectangle {
                        width: galleryAlbumGrid.cellWidth - 10
                        height: 158
                        radius: 13
                        color: albumTouch.pressed ? root.lineColor : root.cardColor
                        border.color: root.lineColor
                        Rectangle {
                            x: 8; y: 8; width: parent.width - 16; height: 100
                            color: root.placeholderColor; radius: 9; clip: true
                            Image {
                                anchors.fill: parent
                                source: root.coverUrl(modelData.cover || "")
                                // Album tiles stay cropped but honor EXIF rotation.
                                fillMode: Image.PreserveAspectCrop
                                autoTransform: true
                                asynchronous: true; cache: true
                                sourceSize.width: 360
                                sourceSize.height: 240
                            }
                        }
                        Text {
                            x: 9; y: 112; width: parent.width - 18
                            text: modelData.name || "Album"
                            color: root.textColor; font.family: root.uiFont
                            font.pixelSize: 14; font.bold: true; elide: Text.ElideRight
                        }
                        Text {
                            x: 9; y: 136; width: parent.width - 18
                            text: (modelData.source_name || "") + " · " + modelData.count
                            color: root.mutedColor; font.family: root.uiFont
                            font.pixelSize: 10; elide: Text.ElideRight
                        }
                        MouseArea {
                            id: albumTouch; anchors.fill: parent
                            onClicked: root.galleryOpenAlbum(index)
                        }
                    }
                }
            }
            // Fullscreen photo viewer. Two image buffers preload the upcoming
            // frame while the current photo remains visible; a 170ms opacity
            // transition runs on Qt's scene graph only once the next frame
            // reports Ready. AspectCrop fills the panel without black bars.
            Item {
                id: galleryFullscreenViewer
                anchors.fill: parent
                visible: root.galleryAlbumIndex >= 0
                Rectangle {
                    visible: root.photoTimeLabel !== "" && root.photoActivityAuthorized
                    z: 50
                    anchors.right: parent.right
                    anchors.top: parent.top
                    anchors.margins: 12
                    radius: 8
                    color: "#b0202020"
                    width: photoBudgetLabel.implicitWidth + 18
                    height: photoBudgetLabel.implicitHeight + 10
                    Text { id: photoBudgetLabel; anchors.centerIn: parent; text: root.photoTimeLabel; color: "white"; font.pixelSize: 16 }
                }
                Timer {
                    id: gallerySlideshowTimer
                    interval: root.gallerySlideshowIntervalSeconds * 1000
                    repeat: true
                    running: root.galleryView && root.galleryAlbumIndex >= 0 &&
                             root.photoActivityAuthorized && root.gallerySlideshowRunning && !root.galleryPhotoLoading &&
                             !galleryImage.transitionPending &&
                             // A clip says itself when it is over.
                             (!root.galleryClip || root.galleryClipOver) &&
                             root.galleryError === "" && root.galleryPhotos().length > 0 &&
                             !root.standbyBlack && !root.displayIdleActive &&
                             root.displaySleepState === "awake"
                    onTriggered: galleryVideoLoader.advance()
                }
                Timer {
                    id: galleryControlsTimer
                    interval: 4500
                    repeat: false
                    running: galleryFullscreenViewer.visible && root.galleryControlsVisible
                    onTriggered: root.galleryControlsVisible = false
                }
                Rectangle {
                    anchors.fill: parent
                    color: "#000000"
                    KenBurnsPhoto {
                        id: galleryImage
                        anchors.fill: parent
                        portraitZoom: root.galleryPortraitZoom
                        photoSource: root.photoActivityAuthorized ? root.galleryStillURL(root.galleryCurrentPhoto()) : ""
                        nextPhotoSource: root.photoActivityAuthorized ? root.galleryNextPhotoURL() : ""
                        slideNumber: root.galleryPhotoIndex
                        durationMs: root.gallerySlideshowIntervalSeconds * 1000
                        fadeDurationMs: root.gallerySlideshowFadeTenths * 100
                        animate: root.galleryView && root.galleryAlbumIndex >= 0 &&
                                 root.gallerySlideshowRunning && root.gallerySlideshowMotionEnabled &&
                                 !root.galleryPhotoLoading && !root.standbyBlack &&
                                 !root.displayIdleActive && root.displaySleepState === "awake"
                    }
                    Loader {
                        id: galleryVideoLoader
                        anchors.fill: parent
                        active: !!root.galleryClip && root.photoActivityAuthorized && !root.standbyBlack &&
                                !root.displayIdleActive && root.displaySleepState === "awake"
                        source: active ? "VideoClip.qml" : ""
                        onLoaded: {
                            root.galleryClipOver = false
                            item.source = Qt.binding(function() {
                                return root.galleryClipURL ? root.coverUrl(root.galleryClipURL) : ""
                            })
                        }
                        onStatusChanged: if (status === Loader.Error) root.galleryClipOver = true
                        // The next slide; the only clip of an album starts again.
                        function advance() {
                            var before = root.galleryClipURL
                            root.gallerySlideshowNext()
                            if (before !== "" && root.galleryClipURL === before && !root.galleryPhotoLoading && item) {
                                root.galleryClipOver = false
                                item.start()
                            }
                        }
                        Connections {
                            target: galleryVideoLoader.item
                            function onFailed() { root.galleryClipOver = true }
                            function onFinished() {
                                root.galleryClipOver = true
                                if (root.gallerySlideshowRunning) galleryVideoLoader.advance()
                            }
                        }
                    }
                    // Swipe without a navigation bar; a short tap reveals/hides
                    // controls. Navigation stays usable when overlays are hidden.
                    MouseArea {
                        anchors.fill: parent
                        property real startX: 0
                        onPressed: function(mouse) { startX = mouse.x }
                        onReleased: function(mouse) {
                            var distance = mouse.x - startX
                            if (distance < -40) root.galleryMove(1)
                            else if (distance > 40) root.galleryMove(-1)
                            else {
                                root.galleryControlsVisible = !root.galleryControlsVisible
                                if (root.galleryControlsVisible) galleryControlsTimer.restart()
                            }
                        }
                    }
                    Text {
                        anchors.centerIn: parent
                        visible: root.galleryPhotoLoading && !root.galleryCurrentPhoto()
                        text: root.trUi("gallery.loading_photos")
                        color: "#FFFFFF"; font.family: root.uiFont
                    }
                    Text {
                        anchors.centerIn: parent
                        visible: !root.galleryPhotoLoading && root.galleryError !== "" && !root.galleryCurrentPhoto()
                        text: root.galleryError
                        color: "#FFFFFF"; font.family: root.uiFont
                    }
                    Text {
                        anchors.centerIn: parent
                        visible: galleryImage.status === Image.Error
                        text: root.trUi("gallery.image_error")
                        color: "#FFFFFF"; font.family: root.uiFont
                    }
                }
                // Controls sit on top of the image and fade away automatically.
                Item {
                    anchors.fill: parent
                    visible: root.galleryControlsVisible
                    // Large touch region, with the button set away from
                    // recessed bezels and clear of the album title.
                    Item {
                        x: 16; y: 4; width: 144; height: 100
                        Rectangle {
                            x: 32; y: 17; width: 62; height: 54
                            radius: root.galleryOverlayRadius(height)
                            color: galleryBackTouch.pressed ? root.lineColor
                                   : (root.storybookChrome ? root.accent2Color : root.galleryOverlayColor)
                            border.width: root.storybookChrome ? 2 : root.galleryOverlayBorderWidth
                            border.color: root.storybookChrome ? "#FFFFFF" : root.galleryOverlayBorderColor
                            BackArrow {
                                anchors.centerIn: parent
                                width: 34
                                height: width
                                ink: root.storybookChrome ? root.playerControlTextColor : root.statusTextColor
                                lineThickness: 3.8
                            }
                        }
                        MouseArea {
                            id: galleryBackTouch
                            anchors.fill: parent
                            onClicked: root.contextBarBack()
                        }
                    }
                    Rectangle {
                        x: 174; y: 12; width: Math.min(parent.width - 280, 220); height: 48
                        radius: root.galleryOverlayRadius(height)
                        color: root.galleryOverlayColor
                        border.width: root.galleryOverlayBorderWidth
                        border.color: root.galleryOverlayBorderColor
                        Column {
                            anchors.fill: parent
                            anchors.leftMargin: 12; anchors.rightMargin: 12
                            anchors.topMargin: 5
                            Text {
                                width: parent.width
                                text: root.galleryCurrentAlbum() ? root.galleryCurrentAlbum().name : ""
                                color: root.statusTextColor; font.family: root.uiFont
                                font.pixelSize: 14; font.bold: true; elide: Text.ElideRight
                            }
                            Text {
                                width: parent.width
                                text: String(root.gallerySlideshowRunning && root.galleryShuffle !== "off"
                                             ? root.galleryPlayStep + 1 : root.galleryPhotoIndex + 1) + " / " +
                                    String(root.galleryCurrentAlbum() ? root.galleryCurrentAlbum().count || root.galleryPhotos().length : 0)
                                color: root.statusMutedTextColor; font.family: root.uiFont; font.pixelSize: 11
                            }
                        }
                    }
                    // Keep slideshow controls clear of the variable-width
                    // global status icons and their enlarged touch targets.
                    Rectangle {
                        objectName: "gallery-slideshow-toggle"
                        anchors.horizontalCenter: parent.horizontalCenter
                        anchors.bottom: galleryPhotoCaption.top
                        anchors.bottomMargin: 12
                        width: 52; height: 48
                        radius: root.galleryControlRadius(height)
                        visible: root.galleryPhotos().length > 0
                        color: galleryPlayTouch.pressed ? root.playerMainPressedColor : root.playerMainColor
                        border.width: root.storybookChrome ? 2 : 0
                        border.color: root.storybookChrome ? "#E9FBFF" : "transparent"
                        ThemeActionIcon {
                            anchors.fill: parent
                            ink: root.playerMainTextColor
                            property bool running: root.gallerySlideshowRunning
                            iconKind: running ? "pause" : "play"
                            customSource: root.themeIconURL("player." + iconKind)
                            opacity: root.visualValue("icons", "opacity", 1)
                            onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                        }
                        MouseArea {
                            id: galleryPlayTouch
                            anchors.fill: parent
                            onClicked: {
                                root.gallerySlideshowRunning = !root.gallerySlideshowRunning
                                if (root.gallerySlideshowRunning) {
                                    if (root.galleryShuffle !== "off" && root.galleryPlayOrder.length === 0)
                                        root.galleryResetPlayOrder()
                                    gallerySlideshowTimer.restart()
                                }
                                galleryControlsTimer.restart()
                            }
                        }
                    }
                    Rectangle {
                        x: 8; y: Math.round((parent.height - height) / 2)
                        width: 48; height: 58
                        radius: root.galleryControlRadius(width)
                        visible: root.galleryPhotoIndex > 0
                        color: galleryPrevTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        border.width: root.storybookChrome ? 2 : 0
                        border.color: root.storybookChrome ? "#E9FBFF" : "transparent"
                        Text {
                            anchors.centerIn: parent
                            text: "❮"; color: root.playerControlTextColor; font.pixelSize: 29
                        }
                        MouseArea {
                            id: galleryPrevTouch
                            anchors.fill: parent
                            onClicked: { root.galleryMove(-1); galleryControlsTimer.restart() }
                        }
                    }
                    Rectangle {
                        x: parent.width - width - 8
                        y: Math.round((parent.height - height) / 2)
                        width: 48; height: 58
                        radius: root.galleryControlRadius(width)
                        visible: root.galleryPhotoIndex < root.galleryPhotos().length - 1
                        color: galleryNextTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        border.width: root.storybookChrome ? 2 : 0
                        border.color: root.storybookChrome ? "#E9FBFF" : "transparent"
                        Text {
                            anchors.centerIn: parent
                            text: "❯"; color: root.playerControlTextColor; font.pixelSize: 29
                        }
                        MouseArea {
                            id: galleryNextTouch
                            anchors.fill: parent
                            onClicked: { root.galleryMove(1); galleryControlsTimer.restart() }
                        }
                    }
                    Rectangle {
                        id: galleryPhotoCaption
                        anchors.horizontalCenter: parent.horizontalCenter
                        anchors.bottom: parent.bottom
                        anchors.bottomMargin: 10
                        width: Math.min(parent.width - 90, 560); height: 34
                        radius: root.galleryOverlayRadius(height)
                        color: root.galleryOverlayColor
                        border.width: root.galleryOverlayBorderWidth
                        border.color: root.galleryOverlayBorderColor
                        visible: !!root.galleryCurrentPhoto()
                        Text {
                            anchors.centerIn: parent
                            width: parent.width - 20
                            horizontalAlignment: Text.AlignHCenter
                            text: root.galleryCurrentPhoto() ? root.galleryCurrentPhoto().title : ""
                            color: root.statusTextColor; font.family: root.uiFont
                            font.pixelSize: 12; elide: Text.ElideRight
                        }
                    }
                }
            }
        }

        // Home ("Netflix-style") rows: the landing view, and now its own
        // top-level virtualized ListView rather than a Column+Repeater. A
        // plain Repeater instantiates EVERY delegate for EVERY category
        // immediately, whether visible or not -- with large covers and
        // several categories that meant dozens of simultaneously-live
        // Image/MouseArea/Flickable trees competing for the render thread
        // on every scroll frame, identified as the root cause of the
        // reported sluggish vertical scrolling and occasional missed
        // touches (too many active gesture recognizers at once). ListView
        // only realizes delegates near the current viewport (plus a small
        // cacheBuffer margin) and destroys/recreates them as the list
        // scrolls -- the "lazy instantiation/virtualization" fix. The
        // horizontal per-category strip below is a nested horizontal
        // ListView for the same reason (a category with many items no
        // longer creates every card up front, only the visible few).
        // Large cover sizes are unchanged from the previous version.
        //
        // Touch model (applies here and to every card below): SHORT tap =
        // the normal action (open category / open, resp. play, a medium).
        // LONG press = speak the name via TTS, no navigation, no
        // playback. Cover and text no longer need separate touch targets.
        ListView {
            id: homeListView
            objectName: "home-list-view"
            // ROADMAP.md §15.6: Home has no reserved/dead header area --
            // content runs the full canvas height, with the semi-
            // transparent statusBar floating above it (z-ordered higher,
            // see statusBar below). topMargin keeps the first row's top
            // edge clear of the bar instead of starting hidden under it.
            anchors.top: parent.top
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: root.miniPlayerSize === "compact" && root.miniPlayerVisible ? parent.bottom : playerBar.top
            readonly property bool onHome: !root.activeCategory && (!root.playerLayerShown || (root.coverLaunchRequested && !root.coverLaunchReveal)) && !(root.spotifyBrowseActive && !root.playerView) && !root.pianoView && !root.tonstudioView && !root.gamesView && !root.coloringBookView && !root.galleryView
            visible: onHome && !root.classicHome && !root.categoryCards
            clip: true
            spacing: 22
            topMargin: root.statusBarTopInset + root.statusBarHeight + 10
            bottomMargin: 10
            boundsBehavior: Flickable.StopAtBounds
            flickDeceleration: 1800
            cacheBuffer: root.largeUI ? root.uiLarge(600) : 460
            // Categories with zero displayable items are excluded from the
            // model entirely (see root.categoryItems) rather than
            // instantiated as a hidden, zero-height delegate -- simpler and
            // correct for a virtualized list, and also part of the fix for
            // "category with assigned content missing from Home" (an empty
            // category must never occupy a list slot that pushed a later,
            // non-empty category out of view).
            model: root.homeVisibleCategories

            Item {
                visible: root.categories.length === 0
                anchors.top: parent.top
                anchors.topMargin: 10
                x: 14
                width: parent.width - 28
                height: !!root.themeDef.mascotAwake ? 130 : 32

                Image {
                    visible: !!root.themeDef.mascotAwake
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    width: 112; height: 112
                    source: parent.visible ? (root.themeDef.mascotAwake || "") : ""
                    fillMode: Image.PreserveAspectFit
                    smooth: true
                    cache: true
                }
                Text {
                    anchors.left: parent.left
                    anchors.leftMargin: !!root.themeDef.mascotAwake ? 126 : 0
                    anchors.right: parent.right
                    anchors.verticalCenter: parent.verticalCenter
                    text: root.backendOnline ? root.trUi("home.no_categories") : root.trUi("home.connecting")
                    color: root.mutedColor
                    font.pixelSize: !!root.themeDef.mascotAwake ? 18 : 13
                    font.bold: !!root.themeDef.mascotAwake
                    font.family: root.uiFont
                    wrapMode: Text.WordWrap
                }
            }

            delegate: Item {
                id: homeRow
                property var categoryData: modelData
                // Guaranteed non-empty: the ListView's model above already
                // filters out categories with zero displayable items.
                property var homeItems: root.categoryItems(categoryData)
                width: ListView.view ? ListView.view.width : 0
                property real headingBlockHeight: root.lcarsChrome
                    ? Math.max(root.largeUI ? root.uiLarge(42) : 34, homeHeadingText.implicitHeight + 4)
                    : (root.glassChrome ? Math.max(root.largeUI ? root.uiLarge(44) : 36, homeHeadingText.implicitHeight + 4) : homeHeadingText.implicitHeight)
                height: headingBlockHeight + root.homeHeadingGap + homeMediaListView.height

                Rectangle {
                    id: lcarsHeadingTab
                    visible: root.lcarsChrome
                    x: 10
                    y: 2
                    height: Math.max(24, homeRow.headingBlockHeight - 4)
                    width: Math.min(parent.width * 0.42, Math.max(132, homeHeadingText.implicitWidth + 48))
                    radius: 0
                    topLeftRadius: height / 2
                    bottomLeftRadius: height / 2
                    topRightRadius: 8
                    bottomRightRadius: 8
                    color: root.accentColor
                }
                Rectangle {
                    id: lcarsRowSpine
                    visible: false
                    x: 2
                    y: homeRow.headingBlockHeight - 1
                    width: 8
                    height: Math.max(0, homeMediaListView.height - 6)
                    radius: 4
                    color: index % 2 === 0 ? root.accentColor : root.accent2Color
                }
                Rectangle {
                    id: lcarsRowFoot
                    visible: false
                    x: 2
                    y: homeRow.headingBlockHeight + homeMediaListView.height - 7
                    width: 84
                    height: 6
                    radius: 3
                    color: index % 2 === 0 ? root.playerEdgeColor : root.accentColor
                }
                Rectangle {
                    id: lcarsHeadingRail
                    visible: root.lcarsChrome
                    x: lcarsHeadingTab.x + lcarsHeadingTab.width + 8
                    y: Math.round(homeRow.headingBlockHeight / 2) - 3
                    width: Math.max(0, parent.width - x - 22)
                    height: 6
                    radius: 3
                    color: root.accent2Color
                    Rectangle {
                        anchors.right: parent.right
                        width: Math.min(92, parent.width * 0.22)
                        height: parent.height
                        radius: parent.radius
                        color: root.playerEdgeColor
                    }
                }

                Rectangle {
                    id: pulseHeadingPanel
                    visible: root.glassChrome
                    x: 14
                    y: 2
                    width: parent.width - 28
                    height: Math.max(28, homeRow.headingBlockHeight - 4)
                    radius: height / 2
                    color: Qt.rgba(root.panelColor.r, root.panelColor.g, root.panelColor.b, 0.82)
                    border.width: 1
                    border.color: root.lineColor

                    Rectangle {
                        anchors.left: parent.left
                        anchors.leftMargin: 8
                        anchors.verticalCenter: parent.verticalCenter
                        width: 5
                        height: parent.height - 12
                        radius: 2.5
                        color: index % 2 === 0 ? root.accentColor : root.accent2Color
                    }
                    Rectangle {
                        anchors.right: parent.right
                        anchors.rightMargin: 10
                        anchors.verticalCenter: parent.verticalCenter
                        width: 42
                        height: 4
                        radius: 2
                        color: index % 2 === 0 ? root.accent2Color : root.accentColor
                        opacity: 0.85
                    }
                }

                Text {
                    id: homeHeadingText
                    opacity: root.visualValue("home.heading", "opacity", 1)
                    x: root.lcarsChrome ? 30 : (root.glassChrome ? 34 : 14)
                    y: root.floatingChrome ? Math.max(0, (homeRow.headingBlockHeight - implicitHeight) / 2 - 1) : 0
                    width: root.lcarsChrome
                        ? Math.max(70, lcarsHeadingTab.width - 38)
                        : (root.glassChrome ? parent.width - 92 : parent.width - 28)
                    text: root.localized(homeRow.categoryData.labels, homeRow.categoryData.id)
                    color: root.lcarsChrome ? root.accentTextColor : root.headingColor
                    font.pixelSize: root.largeUI ? root.uiLarge(root.homeHeadingSize + 5) : root.homeHeadingSize
                    font.bold: true
                    font.family: root.uiFont
                    elide: Text.ElideRight
                }
                // §15.8 touch-point feedback dot.
                Rectangle {
                    x: homeHeadingTouch.x + homeHeadingTouch.mouseX - width / 2
                    y: homeHeadingTouch.y + homeHeadingTouch.mouseY - height / 2
                    width: 10 + 24 * Math.min(1, homeHeadingHoldMs / 500)
                    height: width
                    radius: width / 2
                    color: root.accentColor
                    visible: homeHeadingTouch.pressed
                    opacity: 0.6 * Math.min(1, homeHeadingHoldMs / 500)
                }
                property int homeHeadingHoldMs: 0
                Timer {
                    interval: 30; running: homeHeadingTouch.pressed; repeat: true
                    onTriggered: homeHeadingHoldMs = Math.min(500, homeHeadingHoldMs + interval)
                    onRunningChanged: if (!running) homeHeadingHoldMs = 0
                }
                MouseArea {
                    id: homeHeadingTouch
                    anchors.fill: homeHeadingText
                    property bool longPressFired: false
                    pressAndHoldInterval: 500
                    enabled: root.backendOnline
                    onPressed: longPressFired = false
                    onPressAndHold: {
                        longPressFired = true
                        if (root.ttsEnabled && !!homeRow.categoryData.speech_source_type)
                            root.speakText(homeRow.categoryData.speech_source_type, homeRow.categoryData.speech_source_ref, homeHeadingText.text)
                    }
                    onClicked: {
                        if (longPressFired) return
                        root.openCategory(homeRow.categoryData.id)
                    }
                }

                ListView {
                    id: homeMediaListView
                    orientation: ListView.Horizontal
                    x: 0
                    y: homeRow.headingBlockHeight + root.homeHeadingGap
                    width: parent.width
                    height: root.largeUI ? root.uiLarge(268) : 208
                    clip: true
                    spacing: root.largeUI ? root.uiLarge(root.homeCardSpacing + 4) : root.homeCardSpacing
                    leftMargin: root.floatingChrome ? 18 : 14
                    rightMargin: 14
                    boundsBehavior: Flickable.StopAtBounds
                    flickDeceleration: 1800
                    cacheBuffer: root.largeUI ? root.uiLarge(440) : 340
                    model: homeRow.homeItems

                    delegate: Rectangle {
                        id: homeCard
                        width: root.largeUI ? root.uiLarge(220) : 168
                        height: root.largeUI ? root.uiLarge(268) : 208
                        radius: root.lcarsChrome ? 12 : (root.glassChrome ? (root.largeUI ? root.uiLarge(20) : 17) : root.radiusFactor * (root.largeUI ? root.uiLarge(16) : 14))
                        // Cover sits flush at the top: square top corners, rounded bottom only.
                        topLeftRadius: root.visualCorner("home.card", "topLeft", root.floatingChrome ? radius : 0)
                        topRightRadius: root.visualCorner("home.card", "topRight", root.floatingChrome ? radius : 0)
                        bottomRightRadius: root.visualCorner("home.card", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("home.card", "bottomLeft", radius)
                        color: root.visualFill(homeCardTouch.pressed ? root.panelColor : root.cardColor, "home.card")
                        // One outline above the artwork, not another border under it.
                        border.width: 0
                        border.color: "transparent"
                        clip: true
                        property var mediaData: modelData
                        property int cardOutlineWidth: root.cardIsActive(mediaData.command) ? Math.max(2, root.themeDef.cardBorder + 1) : Math.max(1, root.themeDef.cardBorder)
                        property color cardOutlineColor: root.cardIsActive(mediaData.command) ? root.focusColor : (root.themeDef.cardBorder > 0 ? root.cardBorderColor(index) : "transparent")

                        Rectangle {
                            id: homeCoverBackground
                            anchors.left: parent.left
                            anchors.right: parent.right
                            anchors.top: parent.top
                            height: root.storybookChrome ? (root.largeUI ? root.uiLarge(210) : 160) : (root.largeUI ? root.uiLarge(220) : 168)
                            // Rectangle.clip alone is a rectangular scissor and
                            // cannot clip the Image to asymmetric rounded corners.
                            // Round the placeholder, then alpha-mask the artwork.
                            radius: 0
                            topLeftRadius: homeCard.topLeftRadius
                            topRightRadius: homeCard.topRightRadius
                            bottomLeftRadius: 0
                            bottomRightRadius: 0
                            color: root.storybookChrome || root.homeCardCoverClip
                                   ? "transparent" : root.placeholderColor

                            RetryCoverImage {
                                id: homeCoverImage
                                fallbackSource: root.mediaCoverFallback(mediaData)
                                anchors.fill: parent
                                anchors.margins: root.homeCardCoverInset
                                requestedSource: root.coverUrl(mediaData.cover || "")
                                fillMode: root.homeCardCoverFit === "contain"
                                          ? Image.PreserveAspectFit : Image.PreserveAspectCrop
                                asynchronous: true
                                cache: true
                                // Caps decode cost to the displayed size
                                // instead of a full-resolution cover, same
                                // fix already applied to spotifyBrowseListView.
                                sourceSize.width: root.largeUI ? root.uiLarge(220) : 168
                                sourceSize.height: Math.round(homeCoverBackground.height)
                                // In Storybook the source is rendered through an
                                // alpha mask below so the real background can
                                // remain visible outside the rounded card.
                                visible: status !== Image.Null && status !== Image.Error
                            }
                            Rectangle {
                                z: 42
                                visible: !!mediaData.new
                                anchors.left: parent.left; anchors.top: parent.top
                                anchors.margins: Math.max(4, parent.width * 0.04)
                                width: newMark.implicitWidth + 14; height: newMark.implicitHeight + 6
                                radius: height / 2
                                color: root.accentColor
                                Text {
                                    id: newMark
                                    anchors.centerIn: parent
                                    text: root.trUi("media.new")
                                    // Readable on light and dark accent colours.
                                    color: (parent.color.r * 0.299 + parent.color.g * 0.587 + parent.color.b * 0.114) > 0.6 ? "#000000" : "#ffffff"
                                    font.pixelSize: root.largeUI ? root.uiLarge(17) : 13
                                    font.bold: true
                                }
                            }
                            SourceBadge {
                                z: 40
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                apiBase: root.apiBase
                                iconName: root.showSourceBadges ? root.mediaSourceBadge(mediaData) : ""
                                visible: root.showSourceBadges && iconName !== ""
                            }
                            ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(mediaData)
                                z: 41
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                listeningState: root.listeningState(mediaData)
                                percent: root.listeningPercent(mediaData)
                                editMode: root.canTrackListening(mediaData)
                                fresh: !!(mediaData && mediaData.fresh)
                                onActivated: root.openListeningStatusMenu(mediaData)
                            }


                            Item {
                                id: homeCoverAlphaMask
                                anchors.fill: parent
                                visible: false
                                clip: true
                                // Use the FULL card contour, clipped to the
                                // visible cover region. Very large lower radii
                                // can overlap the bottom of the cover.
                                Rectangle {
                                    width: homeCard.width
                                    height: homeCard.height
                                    anchors.top: parent.top
                                    anchors.left: parent.left
                                    radius: 0
                                    topLeftRadius: homeCard.topLeftRadius
                                    topRightRadius: homeCard.topRightRadius
                                    bottomRightRadius: homeCard.bottomRightRadius
                                    bottomLeftRadius: homeCard.bottomLeftRadius
                                    color: "white"
                                    antialiasing: true
                                }
                            }
                            Loader {
                                anchors.fill: parent
                                z: 10
                                active: root.homeCardCoverClip && root.storybookCoverMaskAvailable
                                        && (homeCard.topLeftRadius > 0 || homeCard.topRightRadius > 0
                                        || homeCard.bottomLeftRadius > homeCard.height - homeCoverBackground.height
                                        || homeCard.bottomRightRadius > homeCard.height - homeCoverBackground.height)
                                visible: homeCoverImage.status !== Image.Null && homeCoverImage.status !== Image.Error
                                source: "StorybookCoverMask.qml"
                                onLoaded: { item.coverItem = homeCoverImage; item.alphaMask = homeCoverAlphaMask }
                            }

                            Text {
                                anchors.centerIn: parent
                                visible: homeCoverImage.status === Image.Null || homeCoverImage.status === Image.Error
                                text: "♫"
                                color: root.accentColor
                                font.pixelSize: 54
                                font.family: root.uiFont
                            }
                        }

                        property real textInset: root.cardTextInset(radius, height - (homeCardSubtitle.y + homeCardSubtitle.baselineOffset), 10)
                        property real textLift: root.cardTextLift(radius)
                        Text {
                            x: homeCard.textInset
                            y: homeCoverBackground.height + 6 - Math.floor(homeCard.textLift / 2)
                            width: parent.width - 2 * homeCard.textInset
                            text: mediaData.title || root.trUi("media.untitled")
                            color: root.textColor
                            font.pixelSize: root.largeUI ? root.uiLarge(17) : 13
                            font.family: root.uiFont
                            font.bold: true
                            elide: Text.ElideRight
                        }
                        Text {
                            id: homeCardSubtitle
                            x: homeCard.textInset
                            y: homeCoverBackground.height + 6 + (root.largeUI ? root.uiLarge(24) : 19) - homeCard.textLift
                            width: parent.width - 2 * homeCard.textInset
                            text: root.mediaSubtitle(mediaData)
                            color: root.mutedColor
                            font.pixelSize: root.largeUI ? root.uiLarge(12) : 10
                            font.family: root.uiFont
                            elide: Text.ElideRight
                        }

                        // Paint the outline above the artwork so cover and
                        // metadata read as one continuous framed card.
                        Rectangle {
                            anchors.fill: parent
                            radius: parent.radius
                            topLeftRadius: parent.topLeftRadius; topRightRadius: parent.topRightRadius
                            bottomRightRadius: parent.bottomRightRadius; bottomLeftRadius: parent.bottomLeftRadius
                            color: "transparent"
                            border.width: root.visualBorderWidth("home.card", parent.cardOutlineWidth)
                            border.color: root.visualBorderColor("home.card", parent.cardOutlineColor)
                            z: 20
                        }

                        // §15.8 touch-point feedback dot.
                        Rectangle {
                            x: homeCardTouch.x + homeCardTouch.mouseX - width / 2
                            y: homeCardTouch.y + homeCardTouch.mouseY - height / 2
                            width: 10 + 24 * Math.min(1, homeCardHoldMs / 500)
                            height: width
                            radius: width / 2
                            color: root.accentColor
                            visible: homeCardTouch.pressed
                            opacity: 0.6 * Math.min(1, homeCardHoldMs / 500)
                        }
                        property int homeCardHoldMs: 0
                        Timer {
                            interval: 30; running: homeCardTouch.pressed; repeat: true
                            onTriggered: homeCardHoldMs = Math.min(500, homeCardHoldMs + interval)
                            onRunningChanged: if (!running) homeCardHoldMs = 0
                        }

                        ProviderLockedOverlay {
                            anchors.fill: parent
                            locked: root.providerLocked(mediaData)
                            remainingSeconds: root.tileRemainingSeconds[mediaData.tile_quota_id] === undefined ? -1 : Number(root.tileRemainingSeconds[mediaData.tile_quota_id])
                            onLockedTapped: root.showMessage(root.providerLockedHint(mediaData), 9000)
                        }
                        MouseArea {
                            id: homeCardTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                            anchors.fill: parent
                            property bool longPressFired: false
                            pressAndHoldInterval: 500
                            enabled: root.backendOnline && root.itemAvailable(mediaData) && !root.pending && (mediaData.kind === "plugin-app" || mediaData.kind === "gallery-app" || !!mediaData.browse_target || !!mediaData.playback_target || !!mediaData.collection_browse || !!mediaData.resume_target || !!mediaData.audible_play_asin || !!mediaData.audible_browse || !!mediaData.external_browse || !!mediaData.external_play || !!mediaData.spotify_browse || !!mediaData.podcast_browse || !!mediaData.ard_sounds_browse || !!mediaData.nas_browse || !!mediaData.local_browse || !!mediaData.spotify_album_resolve || !!mediaData.spotify_play_uri || (!!mediaData.command && !!mediaData.command.action))
                            onPressed: longPressFired = false
                            onPressAndHold: {
                                longPressFired = true
                                if (root.ttsEnabled && !root.pending && !!(mediaData.capabilities && mediaData.capabilities.can_tts) && !!mediaData.speech_source_type)
                                    root.speakText(mediaData.speech_source_type, mediaData.speech_source_ref, mediaData.title)
                            }
                            onClicked: {
                                if (longPressFired) return
                                // ROADMAP.md "Category Navigation": an artist browses into
                                // its albums, an album/playlist/radio/local folder plays
                                // directly -- see HomeItem.SpotifyPlayURI in
                                // internal/server/server.go.
                                root.activateHomeItem(mediaData, homeCoverBackground)
                            }
                        }
                    }

                    Text {
                        visible: homeRow.homeItems.length === 0
                        anchors.verticalCenter: parent.verticalCenter
                        x: 14
                        text: root.trUi("media.no_content")
                        color: root.mutedColor
                        font.pixelSize: 12
                        font.family: root.uiFont
                    }
                }
            }
        }

        // Category drilldown (unchanged from before this performance
        // pass): a single open category's full contents, reached via a
        // short tap on a Home row's heading. Kept as the original
        // Flickable+Column+Repeater -- one category at a time, so
        // virtualization is not the concern here that it is for the Home
        // list above.
        Flickable {
            id: contentFlick
            objectName: "category-page"
            // Classic with category cards shows the contents in its own layout.
            readonly property bool inClassic: root.classicHome && root.categoryCards
            visible: onCategory && !inClassic
            readonly property bool onCategory: !!root.activeCategory && (!root.playerLayerShown || (root.coverLaunchRequested && !root.coverLaunchReveal)) && !(root.spotifyBrowseActive && !root.playerView) && !root.pianoView && !root.tonstudioView && !root.gamesView && !root.coloringBookView && !root.galleryView
            anchors.top: statusBar.bottom
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: root.miniPlayerSize === "compact" && root.miniPlayerVisible ? parent.bottom : playerBar.top
            contentWidth: width
            contentHeight: Math.max(height, categoryColumn.implicitHeight + 18)
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            flickDeceleration: 1800

            Column {
                id: categoryColumn
                width: contentFlick.width
                y: 10
                spacing: 12

                Repeater {
                    // Like the home list: with the app groups the display adds.
                    model: root.homeVisibleCategories

                    delegate: Item {
                        width: categoryColumn.width
                        // ROADMAP.md "Category Navigation": a category's
                        // contents only render once it is the open one
                        // (root.activeCategoryId).
                        property bool isActiveCategory: categoryData.id === root.activeCategoryId
                        objectName: "category-shell-" + categoryData.id
                        // Always the full shell (back button + header) while
                        // active, even with zero items -- an empty category
                        // must never strand the user on a blank screen with
                        // no way back (see the "Noch keine Inhalte" Text
                        // below for the actual empty state).
                        height: isActiveCategory ? categoryContent.implicitHeight : 0
                        visible: isActiveCategory
                        property var categoryData: modelData
                        property var visibleItems: root.filteredListeningItems(root.categoryItems(categoryData))

                        Column {
                            id: categoryContent
                            width: parent.width
                            spacing: 5

                            // Back button, title and item count now live in
                            // the shared statusBar context row (§15.6) --
                            // see root.contextBarActive/-Title/-Count/-Back
                            // and contextBarTitleArea's long-press-to-speak,
                            // which replaced this view's own copies of all
                            // three so the header can no longer drift out
                            // of sync between views.

                            Row {
                                id: listeningCategoryFilters
                                anchors.horizontalCenter: parent.horizontalCenter
                                height: 32
                                spacing: 7
                                Repeater {
                                    model: ["all", "unheard", "started", "completed"]
                                    delegate: Rectangle {
                                        id: filterChip
                                        required property string modelData
                                        property bool selected: root.listeningFilter === modelData
                                        width: Math.max(72, filterText.implicitWidth + 25)
                                        height: 30
                                        radius: 15
                                        color: selected ? root.accentColor : root.panelColor
                                        border.width: 1
                                        border.color: selected ? root.accentColor : root.mutedColor
                                        Text {
                                            id: filterText
                                            anchors.centerIn: parent
                                            font.family: root.uiFont
                                            font.pixelSize: 12
                                            font.bold: parent.selected
                                            color: parent.selected ? root.accentTextColor : root.textColor
                                            text: root.listeningLabel(filterChip.modelData) + (filterChip.modelData === "all" ? "" :
                                                " (" + root.listeningCount(root.categoryItems(categoryData), filterChip.modelData) + ")")
                                        }
                                        MouseArea {
                                            anchors.fill: parent
                                            onClicked: root.listeningFilter = filterChip.modelData
                                        }
                                    }
                                }
                            }

                            // ROADMAP.md §15.1/§15.3/§15.4/§15.5 (Phase 11):
                            // this category's items render in the box's
                            // resolved intermediate-view display mode
                            // instead of a single fixed horizontal row.
                            // Media-type overrides (§15.2) are not applied
                            // here: a category row mixes arbitrary item
                            // kinds (an existing, already-documented
                            // limitation, see §18/Phase 12's "no reliable
                            // way to tell an album collection row apart
                            // from any other row") -- only the global
                            // default applies at this level. All three
                            // ListViews are virtualized with a cacheBuffer,
                            // reusing the Phase 10 approach, so this must
                            // not regress the large-category (200+ items)
                            // performance fix.
                            Item {
                                id: categoryItemsArea
                                width: categoryContent.width
                                property string mode: root.categoryDisplayMode(categoryData)
                                // Phase 11 hardware-acceptance round 2, §5:
                                // horizontal/coverflow height now derives
                                // from the actual available viewport
                                // (contentFlick's own height, i.e. canvas
                                // height minus statusBar minus playerBar)
                                // instead of a small uiSize-keyed constant
                                // that left most of the screen as unused
                                // black space. uiSize still affects text/
                                // spacing elsewhere, just not this.
                                // §6: -16 instead of -30 reclaims a little
                                // more of the viewport for horizontal/
                                // coverflow artwork -- 30 left a bigger
                                // black gap below than was actually needed.
                                property real normalHeight: root.portraitLayout ? (mode === "vertical" ? Math.max(220, contentFlick.height - 64) : Math.min(width - 28, Math.max(220, contentFlick.height - 16))) : (mode === "vertical" ? (root.largeUI ? root.uiLarge(380) : 300) : Math.max(220, contentFlick.height - 16))
                                // Keep the entire fast-scroll touch zone on screen,
                                // including when listening filters or a floating
                                // compact mini player consume part of the viewport.
                                height: categoryFastScroll.visible
                                    ? Math.min(normalHeight, Math.max(100, contentFlick.height - categoryColumn.y
                                        - listeningCategoryFilters.height - categoryContent.spacing
                                        - (root.miniPlayerSize === "compact" && playerBar.visible
                                            ? playerBar.height + playerBar.anchors.bottomMargin : 0) - 6))
                                    : normalHeight

                                Text {
                                    visible: visibleItems.length === 0
                                    x: 14
                                    anchors.verticalCenter: parent.verticalCenter
                                    text: root.trUi("media.no_content")
                                    color: root.mutedColor
                                    font.pixelSize: 12
                                    font.family: root.uiFont
                                }

                                // Horizontal (classic): the pre-Phase-11 layout,
                                // now a virtualized ListView instead of a plain
                                // Row+Repeater.
                                ListView {
                                    id: categoryHorizontalList
                                    visible: categoryItemsArea.mode === "horizontal"
                                    orientation: ListView.Horizontal
                                    anchors.fill: parent
                                    leftMargin: 14
                                    rightMargin: 14
                                    spacing: root.largeUI ? root.uiLarge(14) : 10
                                    clip: true
                                    boundsBehavior: Flickable.StopAtBounds
                                    flickDeceleration: 1800
                                    cacheBuffer: root.largeUI ? root.uiLarge(440) : 340
                                    model: visibleItems
                                    ScrollBar.horizontal: ScrollBar {
                                        policy: categoryHorizontalList.contentWidth > categoryHorizontalList.width ? ScrollBar.AlwaysOn : ScrollBar.AlwaysOff
                                        height: 26
                                        contentItem: Rectangle {
                                            implicitHeight: 9
                                            radius: 4
                                            color: root.accentColor
                                            opacity: parent.pressed ? 0.95 : 0.65
                                        }
                                    }
                                    delegate: Rectangle {
                                        id: horizCard
                                        // §5: card size derives from the actual
                                        // list height (i.e. viewport size), not
                                        // uiSize -- a bigger available area
                                        // makes bigger cards/covers, on any
                                        // uiSize setting.
                                        // §6 (Phase 11 round 3 + 2026-09-27
                                        // hardware polish): artwork dominates.
                                        // 0.84 still left the metadata footer a
                                        // little too tall on the real 5-inch
                                        // display; 0.87 keeps both text lines
                                        // readable while making the card feel
                                        // more cover-led and compact.
                                        // Keep the entire card comfortably above the
                                        // attached 26 px horizontal ScrollBar. On
                                        // the real 5-inch display the previous
                                        // 34 px reserve still looked too low, so
                                        // 58 px now leaves a clearly separate
                                        // scrollbar zone below the card.
                                        property real cardH: (ListView.view ? ListView.view.height : 200) - 58
                                        property real coverH: cardH * (root.storybookChrome ? 0.82 : 0.87)
                                        width: cardH * 0.8
                                        height: cardH
                                        radius: root.lcarsChrome ? 10 : (root.glassChrome ? 16 : root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12))
                                        // Cover sits flush at the top: square top corners, rounded bottom only.
                                        topLeftRadius: root.floatingChrome ? radius : 0; topRightRadius: root.floatingChrome ? radius : 0
                                        color: horizCardTouch.pressed ? root.panelColor : root.cardColor
                                        border.width: 0
                                        border.color: "transparent"
                                        clip: true
                                        property var mediaData: modelData
                                        property int cardOutlineWidth: root.cardIsActive(mediaData.command) ? Math.max(2, root.themeDef.cardBorder + 1) : Math.max(1, root.themeDef.cardBorder)
                                        property color cardOutlineColor: root.cardIsActive(mediaData.command) ? root.focusColor : (root.themeDef.cardBorder > 0 ? root.cardBorderColor(index) : "transparent")

                                        Rectangle {
                                            id: horizCoverBox
                                            anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                                            height: horizCard.coverH
                                            color: root.storybookChrome ? "transparent" : root.placeholderColor
                                            RetryCoverImage { id: horizCover; fallbackSource: root.mediaCoverFallback(mediaData); anchors.fill: parent; anchors.margins: root.glassChrome ? 3 : 0; requestedSource: root.coverUrl(mediaData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: horizCard.width; sourceSize.height: horizCard.coverH; visible: status !== Image.Null && status !== Image.Error }
                                            SourceBadge {
                                                z: 40
                                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                apiBase: root.apiBase
                                                iconName: root.showSourceBadges ? root.mediaSourceBadge(mediaData) : ""
                                                visible: root.showSourceBadges && iconName !== ""
                                            }
                                            ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(mediaData)
                                                z: 41
                                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                listeningState: root.listeningState(mediaData)
                                                percent: root.listeningPercent(mediaData)
                                                editMode: root.canTrackListening(mediaData)
                                                fresh: !!(mediaData && mediaData.fresh)
                                                onActivated: root.openListeningStatusMenu(mediaData)
                                            }

                                            Text { anchors.centerIn: parent; visible: horizCover.status === Image.Null || horizCover.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: Math.round(horizCard.coverH * 0.3); font.family: root.uiFont }
                                            Item {
                                                id: horizCoverAlphaMask
                                                anchors.fill: parent
                                                visible: false
                                                Rectangle {
                                                    anchors.fill: parent
                                                    radius: Math.max(8, horizCard.radius)
                                                    color: "white"
                                                }
                                                Rectangle {
                                                    anchors.left: parent.left
                                                    anchors.right: parent.right
                                                    anchors.bottom: parent.bottom
                                                    height: Math.max(8, horizCard.radius)
                                                    color: "white"
                                                }
                                            }
                                            Loader {
                                                anchors.fill: parent
                                                z: 10
                                                active: root.storybookChrome && root.storybookCoverMaskAvailable
                                                visible: horizCover.status !== Image.Null && horizCover.status !== Image.Error
                                                source: "StorybookCoverMask.qml"
                                                onLoaded: { item.coverItem = horizCover; item.alphaMask = horizCoverAlphaMask }
                                            }
                                        }
                                        property real textInset: root.cardTextInset(radius, height - (horizCardSubtitle.y + horizCardSubtitle.baselineOffset), 9)
                                        property real textLift: root.cardTextLift(radius)
                                        Text {
                                            x: parent.textInset; y: horizCard.coverH + 6 - Math.floor(parent.textLift / 2); width: parent.width - 2 * parent.textInset
                                            text: mediaData.title || root.trUi("media.untitled"); color: root.textColor
                                            font.pixelSize: root.largeUI ? root.uiLarge(16) : 13; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                                        }
                                        Text {
                                            id: horizCardSubtitle; x: parent.textInset; y: horizCard.coverH + (root.storybookChrome ? 24 : 26) - parent.textLift; width: parent.width - 2 * parent.textInset
                                            text: root.mediaSubtitle(mediaData); color: root.mutedColor
                                            font.pixelSize: root.largeUI ? root.uiLarge(11) : 9; font.family: root.uiFont; elide: Text.ElideRight
                                        }
                                        // Paint the outline above the artwork so cover and
                                        // metadata read as one continuous framed card.
                                        Rectangle {
                                            anchors.fill: parent
                                            radius: parent.radius
                                            topLeftRadius: parent.topLeftRadius; topRightRadius: parent.topRightRadius
                                            color: "transparent"
                                            border.width: parent.cardOutlineWidth
                                            border.color: parent.cardOutlineColor
                                            z: 20
                                        }

                                        // §15.8 touch-point feedback dot.
                                        Rectangle {
                                            x: horizCardTouch.x + horizCardTouch.mouseX - width / 2; y: horizCardTouch.y + horizCardTouch.mouseY - height / 2
                                            width: 10 + 24 * Math.min(1, horizHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                                            visible: horizCardTouch.pressed
                                            opacity: 0.6 * Math.min(1, horizHoldMs / 500)
                                        }
                                        property int horizHoldMs: 0
                                        Timer {
                                            interval: 30; running: horizCardTouch.pressed; repeat: true
                                            onTriggered: horizHoldMs = Math.min(500, horizHoldMs + interval)
                                            onRunningChanged: if (!running) horizHoldMs = 0
                                        }
                                        ProviderLockedOverlay {
                                            anchors.fill: parent
                                            locked: root.providerLocked(mediaData)
                            remainingSeconds: root.tileRemainingSeconds[mediaData.tile_quota_id] === undefined ? -1 : Number(root.tileRemainingSeconds[mediaData.tile_quota_id])
                                            onLockedTapped: root.showMessage(root.providerLockedHint(mediaData), 9000)
                                        }
                                        FavoriteHeart {
                                            anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                                            visible: root.canFavorite(mediaData) && !root.providerLocked(mediaData)
                                            saved: root.isFavorite(mediaData)
                                            onToggleRequested: root.toggleFavorite(mediaData)
                                        }
                                        MouseArea {
                                            id: horizCardTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                                            anchors.fill: parent
                                            property bool longPressFired: false
                                            pressAndHoldInterval: 500
                                            enabled: root.backendOnline && root.itemAvailable(mediaData) && !root.pending && (mediaData.kind === "plugin-app" || mediaData.kind === "gallery-app" || !!mediaData.browse_target || !!mediaData.playback_target || !!mediaData.collection_browse || !!mediaData.resume_target || !!mediaData.audible_play_asin || !!mediaData.audible_browse || !!mediaData.external_browse || !!mediaData.external_play || !!mediaData.spotify_browse || !!mediaData.podcast_browse || !!mediaData.ard_sounds_browse || !!mediaData.nas_browse || !!mediaData.local_browse || !!mediaData.spotify_album_resolve || !!mediaData.spotify_play_uri || (!!mediaData.command && !!mediaData.command.action))
                                            onPressed: longPressFired = false
                                            onPressAndHold: {
                                                longPressFired = true
                                                if (root.ttsEnabled && !root.pending && !!(mediaData.capabilities && mediaData.capabilities.can_tts) && !!mediaData.speech_source_type)
                                                    root.speakText(mediaData.speech_source_type, mediaData.speech_source_ref, mediaData.title)
                                            }
                                            onClicked: {
                                                if (longPressFired) return
                                                root.activateHomeItem(mediaData, horizCoverBox)
                                            }
                                        }
                                    }
                                }

                                // Vertical: large readable rows, scrollbar on
                                // the far right (§15.3).
                                ListView {
                                    id: categoryVerticalList
                                    visible: categoryItemsArea.mode === "vertical"
                                    anchors.fill: parent
                                    anchors.margins: 8
                                    // §5 (Phase 11 round 3): 18 left the
                                    // 26px-wide ScrollBar hit area
                                    // overlapping the last ~18px of every
                                    // card (cards used the full, already
                                    // narrowed viewport width) -- widened
                                    // to clear the hit area with a small
                                    // clean gutter, matching the other two
                                    // ScrollBar-bearing lists below, which
                                    // already shorten delegate width too.
                                    anchors.rightMargin: 30
                                    spacing: root.mediaListSpacing
                                    clip: true
                                    boundsBehavior: Flickable.StopAtBounds
                                    flickDeceleration: 1800
                                    cacheBuffer: root.largeUI ? root.uiLarge(440) : 340
                                    model: visibleItems
                                    ScrollBar.vertical: ScrollBar {
                                        policy: categoryVerticalList.contentHeight > categoryVerticalList.height ? ScrollBar.AlwaysOn : ScrollBar.AlwaysOff
                                        width: 26
                                        contentItem: Rectangle {
                                            implicitWidth: 9
                                            radius: 4
                                            color: root.accentColor
                                            opacity: parent.pressed ? 0.95 : 0.65
                                        }
                                        // §5: subtle glass-like rail showing
                                        // the full scrollable range, so the
                                        // thumb's position/size reads as
                                        // "you are here, in this much
                                        // content" even before touching it,
                                        // without visually dominating.
                                        background: Rectangle {
                                            implicitWidth: 9
                                            radius: 4
                                            color: root.textColor
                                            opacity: 0.08
                                        }
                                    }
                                    delegate: Rectangle {
                                        // Album/category rows need a little more visual
                                        // breathing room than the compact Player queue.
                                        // Reserve the 26 px scrollbar touch zone plus
                                        // a clearly visible gutter at 800x480.
                                        width: ListView.view ? ListView.view.width - 56 : 0
                                        height: root.largeUI ? root.uiLarge(root.mediaListRowHeight + 18) : root.mediaListRowHeight
                                        radius: root.radiusFactor * 12
                                        topLeftRadius: root.visualCorner("media.list", "topLeft", radius)
                                        topRightRadius: root.visualCorner("media.list", "topRight", radius)
                                        bottomRightRadius: root.visualCorner("media.list", "bottomRight", radius)
                                        bottomLeftRadius: root.visualCorner("media.list", "bottomLeft", radius)
                                        color: root.visualFill(vertCardTouch.pressed ? root.panelColor : root.cardColor, "media.list")
                                        border.width: root.visualBorderWidth("media.list", 0)
                                        border.color: root.visualBorderColor("media.list", "transparent")
                                        clip: true
                                        property var mediaData: modelData
                                        property int cardOutlineWidth: root.cardIsActive(mediaData.command) ? Math.max(2, root.themeDef.cardBorder + 1) : Math.max(1, root.themeDef.cardBorder)
                                        property color cardOutlineColor: root.cardIsActive(mediaData.command) ? root.focusColor : (root.themeDef.cardBorder > 0 ? root.cardBorderColor(index) : "transparent")

                                        Rectangle {
                                            id: vertCover
                                            x: 6; anchors.verticalCenter: parent.verticalCenter
                                            width: parent.height - 12; height: parent.height - 12
                                            radius: root.radiusFactor * 8; color: root.placeholderColor; clip: true
                                            RetryCoverImage { id: vertCoverImage; fallbackSource: root.mediaCoverFallback(mediaData); anchors.fill: parent; requestedSource: root.coverUrl(mediaData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: 132; sourceSize.height: 132; visible: status !== Image.Null && status !== Image.Error }
                                            SourceBadge {
                                                z: 40
                                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                apiBase: root.apiBase
                                                iconName: root.showSourceBadges ? root.mediaSourceBadge(mediaData) : ""
                                                visible: root.showSourceBadges && iconName !== ""
                                            }
                                            ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(mediaData)
                                                z: 41
                                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                listeningState: root.listeningState(mediaData)
                                                percent: root.listeningPercent(mediaData)
                                                editMode: root.canTrackListening(mediaData)
                                                fresh: !!(mediaData && mediaData.fresh)
                                                onActivated: root.openListeningStatusMenu(mediaData)
                                            }

                                            Text { anchors.centerIn: parent; visible: vertCoverImage.status === Image.Null || vertCoverImage.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: 22; font.family: root.uiFont }
                                        }
                                        Text {
                                            x: vertCover.width + 20; y: parent.height / 2 - (root.largeUI ? root.uiLarge(22) : 18)
                                            width: parent.width - vertCover.width - 30
                                            text: mediaData.title || root.trUi("media.untitled"); color: root.textColor
                                            font.pixelSize: root.largeUI ? root.uiLarge(root.mediaListTitleSize + 5) : root.mediaListTitleSize; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                                        }
                                        Text {
                                            x: vertCover.width + 20; y: parent.height / 2 + (root.largeUI ? root.uiLarge(2) : 1)
                                            width: parent.width - vertCover.width - 30
                                            text: root.mediaSubtitle(mediaData); color: root.mutedColor
                                            font.pixelSize: root.largeUI ? root.uiLarge(14) : 11; font.family: root.uiFont; elide: Text.ElideRight
                                        }
                                        // Keep whole-card framing consistent in vertical mode.
                                        Rectangle {
                                            anchors.fill: parent
                                            radius: parent.radius
                                            color: "transparent"
                                            border.width: parent.cardOutlineWidth
                                            border.color: parent.cardOutlineColor
                                            z: 20
                                        }

                                        // §15.8 touch-point feedback dot.
                                        Rectangle {
                                            x: vertCardTouch.x + vertCardTouch.mouseX - width / 2; y: vertCardTouch.y + vertCardTouch.mouseY - height / 2
                                            width: 10 + 24 * Math.min(1, vertHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                                            visible: vertCardTouch.pressed
                                            opacity: 0.6 * Math.min(1, vertHoldMs / 500)
                                        }
                                        property int vertHoldMs: 0
                                        Timer {
                                            interval: 30; running: vertCardTouch.pressed; repeat: true
                                            onTriggered: vertHoldMs = Math.min(500, vertHoldMs + interval)
                                            onRunningChanged: if (!running) vertHoldMs = 0
                                        }
                                        ProviderLockedOverlay {
                                            anchors.fill: parent
                                            locked: root.providerLocked(mediaData)
                            remainingSeconds: root.tileRemainingSeconds[mediaData.tile_quota_id] === undefined ? -1 : Number(root.tileRemainingSeconds[mediaData.tile_quota_id])
                                            onLockedTapped: root.showMessage(root.providerLockedHint(mediaData), 9000)
                                        }
                                        FavoriteHeart {
                                            anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                                            visible: root.canFavorite(mediaData) && !root.providerLocked(mediaData)
                                            saved: root.isFavorite(mediaData)
                                            onToggleRequested: root.toggleFavorite(mediaData)
                                        }
                                        MouseArea {
                                            id: vertCardTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                                            anchors.fill: parent
                                            property bool longPressFired: false
                                            pressAndHoldInterval: 500
                                            enabled: root.backendOnline && root.itemAvailable(mediaData) && !root.pending && (mediaData.kind === "plugin-app" || mediaData.kind === "gallery-app" || !!mediaData.browse_target || !!mediaData.playback_target || !!mediaData.collection_browse || !!mediaData.resume_target || !!mediaData.audible_play_asin || !!mediaData.audible_browse || !!mediaData.external_browse || !!mediaData.external_play || !!mediaData.spotify_browse || !!mediaData.podcast_browse || !!mediaData.ard_sounds_browse || !!mediaData.nas_browse || !!mediaData.local_browse || !!mediaData.spotify_album_resolve || !!mediaData.spotify_play_uri || (!!mediaData.command && !!mediaData.command.action))
                                            onPressed: longPressFired = false
                                            onPressAndHold: {
                                                longPressFired = true
                                                if (root.ttsEnabled && !root.pending && !!(mediaData.capabilities && mediaData.capabilities.can_tts) && !!mediaData.speech_source_type)
                                                    root.speakText(mediaData.speech_source_type, mediaData.speech_source_ref, mediaData.title)
                                            }
                                            onClicked: {
                                                if (longPressFired) return
                                                root.activateHomeItem(mediaData, vertCover)
                                            }
                                        }
                                    }
                                }

                                // Cover Flow (§15.5), matching ROADMAP.md
                                // §16's item-count tiers exactly:
                                // <=3 items (§16.3): a plain centered Row,
                                // no perspective, no scrollbar.
                                // 4-9 items (§16.2): a fitted, non-scrolling
                                // Row (categoryCoverflowRow below) -- all
                                // covers fit the available width at once,
                                // no endless carousel, selected cover
                                // dominant, neighbours tilted toward it,
                                // drag/tap changes selection.
                                // 10+ items (§16.1): the virtualized/
                                // scrolling ListView carousel
                                // (categoryCoverflowList below) --
                                // side-cover tap centers/selects it, the
                                // already-centered cover's tap opens/plays.
                                Row {
                                    id: categoryCoverflowSimple
                                    visible: categoryItemsArea.mode === "coverflow" && visibleItems.length <= 3 && visibleItems.length > 0
                                    anchors.centerIn: parent
                                    spacing: 16
                                    // Small Cover Flow collections use the same
                                    // viewport-driven proportions as Horizontal.
                                    // This avoids tiny fixed cards when only one,
                                    // two or three items are present.
                                    property int itemCount: visibleItems.length
                                    property real desiredCardH: Math.max(106, categoryItemsArea.height - 58)
                                    property real maxCardW: Math.max(96, (categoryItemsArea.width - 28 - spacing * Math.max(0, itemCount - 1)) / Math.max(1, itemCount))
                                    property real cardW: Math.min(desiredCardH * 0.8, maxCardW)
                                    property real cardH: cardW / 0.8
                                    property real coverH: cardH * (root.storybookChrome ? 0.82 : 0.87)
                                    Repeater {
                                        model: categoryCoverflowSimple.visible ? visibleItems : []
                                        delegate: Rectangle {
                                            width: categoryCoverflowSimple.cardW
                                            height: categoryCoverflowSimple.cardH
                                            radius: root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12)
                                            color: simpleCardTouch.pressed ? root.panelColor : root.cardColor
                                            clip: true
                                            property var mediaData: modelData
                                            Rectangle {
                                                id: simpleCoverBox
                                                anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                                                height: categoryCoverflowSimple.coverH
                                                color: root.storybookChrome ? "transparent" : root.placeholderColor
                                                RetryCoverImage { id: simpleCoverImage; fallbackSource: root.mediaCoverFallback(mediaData); anchors.fill: parent; requestedSource: root.coverUrl(mediaData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: categoryCoverflowSimple.cardW; sourceSize.height: categoryCoverflowSimple.coverH; visible: status !== Image.Null && status !== Image.Error }
                                                SourceBadge {
                                                    z: 40
                                                    anchors.right: parent.right; anchors.bottom: parent.bottom
                                                    anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                                    anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                    badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                    apiBase: root.apiBase
                                                    iconName: root.showSourceBadges ? root.mediaSourceBadge(mediaData) : ""
                                                    visible: root.showSourceBadges && iconName !== ""
                                                }
                                                ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(mediaData)
                                                    z: 41
                                                    anchors.right: parent.right; anchors.bottom: parent.bottom
                                                    anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                                    anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                    badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                    listeningState: root.listeningState(mediaData)
                                                    percent: root.listeningPercent(mediaData)
                                                editMode: root.canTrackListening(mediaData)
                                                fresh: !!(mediaData && mediaData.fresh)
                                                onActivated: root.openListeningStatusMenu(mediaData)
                                                }

                                                Text { anchors.centerIn: parent; visible: simpleCoverImage.status === Image.Null || simpleCoverImage.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: Math.round(categoryCoverflowSimple.coverH * 0.3); font.family: root.uiFont }
Item {
    id: simpleCoverAlphaMask
    anchors.fill: parent
    visible: false
    Rectangle {
        anchors.fill: parent
        radius: Math.max(8, simpleCoverBox.parent.radius)
        color: "white"
    }
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: Math.max(8, simpleCoverBox.parent.radius)
        color: "white"
    }
}
                                            Loader {
                                                anchors.fill: parent
                                                z: 10
                                                active: root.storybookChrome && root.storybookCoverMaskAvailable
                                                visible: simpleCoverImage.status !== Image.Null && simpleCoverImage.status !== Image.Error
                                                source: "StorybookCoverMask.qml"
                                                onLoaded: { item.coverItem = simpleCoverImage; item.alphaMask = simpleCoverAlphaMask }
                                            }
                                            Shape {
                                                id: simpleCoverMask
                                                anchors.fill: parent
                                                visible: false // replaced by real alpha mask for Storybook
                                                z: 10
                                                antialiasing: true
                                                property real r: Math.max(8, parent.parent.radius)
                                                property real k: 0.55228475
                                                ShapePath {
                                                    fillColor: simpleCoverBox.parent.color; strokeColor: "transparent"
                                                    startX: 0; startY: 0
                                                    PathLine { x: simpleCoverMask.r; y: 0 }
                                                    PathCubic { x: 0; y: simpleCoverMask.r; control1X: simpleCoverMask.r * (1 - simpleCoverMask.k); control1Y: 0; control2X: 0; control2Y: simpleCoverMask.r * (1 - simpleCoverMask.k) }
                                                    PathLine { x: 0; y: 0 }
                                                }
                                                ShapePath {
                                                    fillColor: simpleCoverBox.parent.color; strokeColor: "transparent"
                                                    startX: width; startY: 0
                                                    PathLine { x: width - simpleCoverMask.r; y: 0 }
                                                    PathCubic { x: width; y: simpleCoverMask.r; control1X: width - simpleCoverMask.r * (1 - simpleCoverMask.k); control1Y: 0; control2X: width; control2Y: simpleCoverMask.r * (1 - simpleCoverMask.k) }
                                                    PathLine { x: width; y: 0 }
                                                }
                                            }
                                            }
                                            property real textInset: root.cardTextInset(radius, height - (categoryCoverflowSimpleSubtitle.y + categoryCoverflowSimpleSubtitle.baselineOffset), 9)
                                            property real textLift: root.cardTextLift(radius)
                                            Text {
                                                x: parent.textInset; y: categoryCoverflowSimple.coverH + 6 - Math.floor(parent.textLift / 2); width: parent.width - 2 * parent.textInset
                                                text: mediaData.title || root.trUi("media.untitled"); color: root.textColor
                                                font.pixelSize: root.largeUI ? root.uiLarge(16) : 13; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                                            }
                                            Text {
                                                id: categoryCoverflowSimpleSubtitle; x: parent.textInset; y: categoryCoverflowSimple.coverH + (root.storybookChrome ? 24 : 26) - parent.textLift; width: parent.width - 2 * parent.textInset
                                                text: root.mediaSubtitle(mediaData); color: root.mutedColor
                                                font.pixelSize: root.largeUI ? root.uiLarge(11) : 9; font.family: root.uiFont; elide: Text.ElideRight
                                            }
                                            // §15.8 touch-point feedback dot.
                                            Rectangle {
                                                x: simpleCardTouch.x + simpleCardTouch.mouseX - width / 2; y: simpleCardTouch.y + simpleCardTouch.mouseY - height / 2
                                                width: 10 + 24 * Math.min(1, simpleHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                                                visible: simpleCardTouch.pressed
                                                opacity: 0.6 * Math.min(1, simpleHoldMs / 500)
                                            }
                                            property int simpleHoldMs: 0
                                            Timer {
                                                interval: 30; running: simpleCardTouch.pressed; repeat: true
                                                onTriggered: simpleHoldMs = Math.min(500, simpleHoldMs + interval)
                                                onRunningChanged: if (!running) simpleHoldMs = 0
                                            }
                                            ProviderLockedOverlay {
                                                anchors.fill: parent
                                                locked: root.providerLocked(mediaData)
                            remainingSeconds: root.tileRemainingSeconds[mediaData.tile_quota_id] === undefined ? -1 : Number(root.tileRemainingSeconds[mediaData.tile_quota_id])
                                                onLockedTapped: root.showMessage(root.providerLockedHint(mediaData), 9000)
                                            }
                                            FavoriteHeart {
                                                anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                                                visible: root.canFavorite(mediaData) && !root.providerLocked(mediaData)
                                                saved: root.isFavorite(mediaData)
                                                onToggleRequested: root.toggleFavorite(mediaData)
                                            }
                                            MouseArea {
                                                id: simpleCardTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                                                anchors.fill: parent
                                                property bool longPressFired: false
                                                pressAndHoldInterval: 500
                                                enabled: root.backendOnline && root.itemAvailable(mediaData) && !root.pending && (mediaData.kind === "plugin-app" || mediaData.kind === "gallery-app" || !!mediaData.browse_target || !!mediaData.playback_target || !!mediaData.collection_browse || !!mediaData.resume_target || !!mediaData.audible_play_asin || !!mediaData.audible_browse || !!mediaData.external_browse || !!mediaData.external_play || !!mediaData.spotify_browse || !!mediaData.podcast_browse || !!mediaData.ard_sounds_browse || !!mediaData.nas_browse || !!mediaData.local_browse || !!mediaData.spotify_album_resolve || !!mediaData.spotify_play_uri || (!!mediaData.command && !!mediaData.command.action))
                                                onPressed: longPressFired = false
                                                onPressAndHold: {
                                                    longPressFired = true
                                                    if (root.ttsEnabled && !root.pending && !!(mediaData.capabilities && mediaData.capabilities.can_tts) && !!mediaData.speech_source_type)
                                                        root.speakText(mediaData.speech_source_type, mediaData.speech_source_ref, mediaData.title)
                                                }
                                                onClicked: {
                                                    if (longPressFired) return
                                                    root.activateHomeItem(mediaData, simpleCoverBox)
                                                }
                                            }
                                        }
                                    }
                                }

                                // §16.2 (4-9 items): all covers fit across
                                // the available width at once -- no
                                // scrolling/endless carousel -- with the
                                // selected cover dominant and neighbours
                                // tilted toward it, matching §16.1's "10+"
                                // visual language but laid out as a fitted
                                // row instead of a virtualized/scrolling
                                // ListView (which would be the wrong tool
                                // here per the roadmap: a 4-9 item "small
                                // collection" must not require scrolling
                                // merely to see it).
                                Item {
                                    id: categoryCoverflowRow
                                    // §8 PRODUCT OVERRIDE: superseded by
                                    // categoryCoverflowList above (now
                                    // handles 4+ items, not just 10+) --
                                    // kept in place rather than deleted so
                                    // this large delegate block doesn't
                                    // need a risky bulk removal, but never
                                    // shows again.
                                    visible: false
                                    anchors.fill: parent
                                    property int selectedIndex: 0
                                    onVisibleChanged: if (visible) selectedIndex = Math.max(0, Math.min(selectedIndex, visibleItems.length - 1))

                                    Row {
                                        id: categoryCoverflowRowLayout
                                        anchors.centerIn: parent
                                        spacing: 14
                                        property real cardW: root.coverflowRowCardWidth(categoryCoverflowRow.width - 20, visibleItems.length, spacing, root.largeUI ? root.uiLarge(176) : 132)

                                        Repeater {
                                            // §8: this tier is permanently
                                            // hidden now (see
                                            // categoryCoverflowRow.visible
                                            // above) -- an unconditional
                                            // `model: visibleItems` binding
                                            // would still eagerly
                                            // instantiate one delegate per
                                            // item regardless of visible
                                            // (Repeater doesn't virtualize
                                            // or defer on ancestor
                                            // visibility), wasting memory/
                                            // CPU for a large category. An
                                            // empty model while hidden
                                            // means zero delegates exist.
                                            model: categoryCoverflowRow.visible ? visibleItems : []
                                            delegate: Rectangle {
                                                id: rowCard
                                                width: categoryCoverflowRowLayout.cardW
                                                height: (root.largeUI ? root.uiLarge(144) : 106) * (width / (root.largeUI ? root.uiLarge(176) : 132))
                                                radius: root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12)
                                                color: rowCardTouch.pressed ? root.panelColor : root.cardColor
                                                clip: true
                                                property var mediaData: modelData
                                                property bool isSelected: index === categoryCoverflowRow.selectedIndex
                                                scale: isSelected ? 1 : 0.82
                                                opacity: isSelected ? 1 : 0.75
                                                z: isSelected ? 10 : 0
                                                transform: Rotation {
                                                    origin.x: rowCard.width / 2
                                                    origin.y: rowCard.height / 2
                                                    axis { x: 0; y: 1; z: 0 }
                                                    angle: root.coverflowTiltAngle(index, categoryCoverflowRow.selectedIndex)
                                                }
                                                Behavior on scale { NumberAnimation { duration: 150 } }
                                                Behavior on opacity { NumberAnimation { duration: 150 } }

                                                Rectangle {
                                                    id: rowCoverBox
                                                    anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                                                    height: parent.height * 0.72
                                                    color: root.placeholderColor
                                                    RetryCoverImage { id: rowCoverImage; fallbackSource: root.mediaCoverFallback(mediaData); anchors.fill: parent; requestedSource: root.coverUrl(mediaData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: root.largeUI ? root.uiLarge(176) : 132; sourceSize.height: root.largeUI ? root.uiLarge(104) : 76; visible: status !== Image.Null && status !== Image.Error }
                                                    SourceBadge {
                                                        z: 40
                                                        anchors.right: parent.right; anchors.bottom: parent.bottom
                                                        anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                                        anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                        badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                        apiBase: root.apiBase
                                                        iconName: root.showSourceBadges ? root.mediaSourceBadge(mediaData) : ""
                                                        visible: root.showSourceBadges && iconName !== ""
                                                    }
                                                    ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(mediaData)
                                                        z: 41
                                                        anchors.right: parent.right; anchors.bottom: parent.bottom
                                                        anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                                        anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                        badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                        listeningState: root.listeningState(mediaData)
                                                        percent: root.listeningPercent(mediaData)
                                                editMode: root.canTrackListening(mediaData)
                                                fresh: !!(mediaData && mediaData.fresh)
                                                onActivated: root.openListeningStatusMenu(mediaData)
                                                    }

                                                    Text { anchors.centerIn: parent; visible: rowCoverImage.status === Image.Null || rowCoverImage.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: 28; font.family: root.uiFont }
                                                }
                                                Text {
                                                    x: 7; y: parent.height * 0.72 + 4; width: parent.width - 14
                                                    text: mediaData.title || root.trUi("media.untitled"); color: root.textColor
                                                    font.pixelSize: root.largeUI ? root.uiLarge(14) : 10; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                                                }
                                                // §15.8 touch-point feedback dot.
                                                Rectangle {
                                                    x: rowCardTouch.x + rowCardTouch.mouseX - width / 2; y: rowCardTouch.y + rowCardTouch.mouseY - height / 2
                                                    width: 10 + 24 * Math.min(1, rowCardHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                                                    visible: rowCardTouch.pressed
                                                    opacity: 0.6 * Math.min(1, rowCardHoldMs / 500)
                                                }
                                                property int rowCardHoldMs: 0
                                                Timer {
                                                    interval: 30; running: rowCardTouch.pressed; repeat: true
                                                    onTriggered: rowCardHoldMs = Math.min(500, rowCardHoldMs + interval)
                                                    onRunningChanged: if (!running) rowCardHoldMs = 0
                                                }
                                                // No ListView/Flickable here to snap-and-drag for
                                                // us (deliberately, per §16.2's "no endless
                                                // carousel"), so onReleased itself distinguishes a
                                                // tap (small dx) from a drag (large dx) using
                                                // root.coverflowDragSelect, instead of a separate
                                                // onClicked -- a fired long press still suppresses
                                                // both.
                                                ProviderLockedOverlay {
                                                    anchors.fill: parent
                                                    locked: root.providerLocked(mediaData)
                            remainingSeconds: root.tileRemainingSeconds[mediaData.tile_quota_id] === undefined ? -1 : Number(root.tileRemainingSeconds[mediaData.tile_quota_id])
                                                    onLockedTapped: root.showMessage(root.providerLockedHint(mediaData), 9000)
                                                }
                                                MouseArea {
                                                    id: rowCardTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                                                    anchors.fill: parent
                                                    property bool longPressFired: false
                                                    property real pressStartX: 0
                                                    pressAndHoldInterval: 500
                                                    enabled: root.backendOnline && root.itemAvailable(mediaData) && !root.pending && (mediaData.kind === "plugin-app" || mediaData.kind === "gallery-app" || !!mediaData.browse_target || !!mediaData.playback_target || !!mediaData.collection_browse || !!mediaData.resume_target || !!mediaData.audible_play_asin || !!mediaData.audible_browse || !!mediaData.external_browse || !!mediaData.external_play || !!mediaData.spotify_browse || !!mediaData.podcast_browse || !!mediaData.ard_sounds_browse || !!mediaData.nas_browse || !!mediaData.local_browse || !!mediaData.spotify_album_resolve || !!mediaData.spotify_play_uri || (!!mediaData.command && !!mediaData.command.action))
                                                    onPressed: function(mouse) { longPressFired = false; pressStartX = mouse.x }
                                                    onPressAndHold: {
                                                        longPressFired = true
                                                        if (root.ttsEnabled && !root.pending && !!(mediaData.capabilities && mediaData.capabilities.can_tts) && !!mediaData.speech_source_type)
                                                            root.speakText(mediaData.speech_source_type, mediaData.speech_source_ref, mediaData.title)
                                                    }
                                                    onReleased: function(mouse) {
                                                        if (longPressFired) return
                                                        var dx = mouse.x - pressStartX
                                                        if (Math.abs(dx) > 8) {
                                                            categoryCoverflowRow.selectedIndex = root.coverflowDragSelect(dx, rowCard.width, categoryCoverflowRow.selectedIndex, visibleItems.length)
                                                            return
                                                        }
                                                        if (!rowCard.isSelected) { categoryCoverflowRow.selectedIndex = index; return }
                                                        root.activateHomeItem(mediaData, rowCoverBox)
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }

                                // §16.1 (10+ items): virtualized/scrolling
                                // carousel -- see coverflowTiltAngle above
                                // for the shared tilt math with the 4-9
                                // tier; this tier additionally needs
                                // ListView's cacheBuffer/lazy realization
                                // for large collections (e.g. 200+ album
                                // "LEGO Ninjago" artists).
                                CoverflowFastScroll {
                                    id: categoryFastScroll
                                    objectName: "category-coverflow-fast-scroll"
                                    view: categoryCoverflowList
                                    visible: root.extras.cover_hide_scrollbar !== true && view.visible && view.count >= minimumCount
                                    accent: root.accentColor
                                    trackColor: root.lineColor
                                    anchors.left: parent.left
                                    anchors.right: parent.right
                                    anchors.bottom: parent.bottom
                                    anchors.leftMargin: 14
                                    anchors.rightMargin: 14
                                    height: root.largeUI ? root.uiLarge(32) : 30
                                    z: 100
                                }

                                ListView {
                                    id: categoryCoverflowList
                                    onMovementStarted: root.coverMoving()
                                    onMovementEnded: root.coverRested(this)
                                    objectName: "category-coverflow-list"
                                    // §8 (Phase 11 round 3, PRODUCT OVERRIDE):
                                    // the previous "4-9 forced to fit the
                                    // width in a non-scrolling Row" tier
                                    // failed real-device visual acceptance
                                    // (tiny covers, wasted space) -- 4+ now
                                    // shares this exact virtualized/
                                    // overlapping/tilted carousel with
                                    // large collections; only <=3 keeps its
                                    // own simple large row below. See
                                    // ROADMAP.md's updated §16 wording.
                                    visible: categoryItemsArea.mode === "coverflow" && visibleItems.length >= 4
                                    orientation: ListView.Horizontal
                                    anchors.fill: parent
                                    anchors.bottomMargin: categoryFastScroll.visible ? categoryFastScroll.height + 4 : 0
                                    clip: false
                                    boundsBehavior: root.extras.cover_loop ? Flickable.DragOverBounds : Flickable.StopAtBounds
                                    onDragEnded: root.coverDragEnded(this)
                                    flickDeceleration: 1800
                                    cacheBuffer: root.largeUI ? root.uiLarge(440) : 340
                                    // §6: negative spacing makes neighbouring
                                    // covers overlap/compress toward the
                                    // center instead of sitting edge to edge
                                    // like a normal card row -- combined with
                                    // the Y-axis rotation below, this is what
                                    // actually produces the classic Cover
                                    // Flow look instead of "flat cards with a
                                    // bigger one in the middle".
                                    spacing: -(height * root.coverflowCardRatio) * root.coverflowOverlap
                                    preferredHighlightBegin: width / 2 - (height * root.coverflowCardRatio) / 2
                                    preferredHighlightEnd: width / 2 + (height * root.coverflowCardRatio) / 2
                                    highlightRangeMode: ListView.StrictlyEnforceRange
                                    // §7: an explicit short duration (not the
                                    // default velocity-based snap) is what
                                    // "the selected cover should appear to
                                    // smoothly become the new center item
                                    // rather than visually 'snap'" needs --
                                    // 180ms is within the requested
                                    // 100-200ms, short enough that rapid
                                    // swiping doesn't visibly lag/shake.
                                    highlightMoveDuration: categoryFastScroll.pressed ? 0 : root.coverflowSnapMs
                                    model: visibleItems
                                    delegate: Rectangle {
                                        id: coverflowCard
                                        // §6: size derives from the actual
                                        // available viewport height
                                        // (categoryItemsArea, via the
                                        // ListView's own height), not uiSize
                                        // -- "aggressive use of available
                                        // screen area", never shrunk just
                                        // because uiSize is small/normal.
                                        //
                                        // FINAL POLISH round §1: -8/0.84
                                        // instead of -16/0.72 -- matches
                                        // horizontal mode's own card/cover
                                        // formula exactly (see
                                        // categoryHorizontalList's delegate)
                                        // per the owner's explicit "Cover
                                        // Flow artwork should be
                                        // approximately as large as the
                                        // currently accepted Horizontal-mode
                                        // artwork" request.
                                        property real cardH: ListView.view.height - 8
                                        width: cardH * root.coverflowCardRatio
                                        height: cardH
                                        radius: root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12)
                                        // Cover sits flush at the top: square top corners, rounded bottom only.
                                        topLeftRadius: root.visualCorner("media.coverflow", "topLeft", root.floatingChrome ? radius : 0)
                                        topRightRadius: root.visualCorner("media.coverflow", "topRight", root.floatingChrome ? radius : 0)
                                        bottomRightRadius: root.visualCorner("media.coverflow", "bottomRight", radius)
                                        bottomLeftRadius: root.visualCorner("media.coverflow", "bottomLeft", radius)
                                        color: root.visualFill(coverCardTouch.pressed ? root.panelColor : root.cardColor, "media.coverflow")
                                        border.width: root.visualBorderWidth("media.coverflow", 0)
                                        border.color: root.visualBorderColor("media.coverflow", "transparent")
                                        clip: true
                                        property var mediaData: modelData
                                        property bool isCentered: ListView.isCurrentItem
                                        property int cardOutlineWidth: root.themeName === "lcars"
                                            ? (isCentered ? 3 : 0)
                                            : (root.cardIsActive(mediaData.command) ? Math.max(2, root.themeDef.cardBorder + 1) : Math.max(1, root.themeDef.cardBorder))
                                        property color cardOutlineColor: root.themeName === "lcars"
                                            ? root.accentColor
                                            : (root.cardIsActive(mediaData.command) ? root.focusColor : (root.themeDef.cardBorder > 0 ? root.cardBorderColor(index) : "transparent"))
                                        // Scroll-relative pose: the neighbouring cover starts
                                        // rotating as soon as it moves toward the center,
                                        // rather than jumping when currentIndex changes.
                                        property real flowDistance: CoverflowMotion.distance(
                                            coverflowCard.x, coverflowCard.width,
                                            categoryCoverflowList.contentX, categoryCoverflowList.width,
                                            categoryCoverflowList.spacing)
                                        scale: CoverflowMotion.cardScale(flowDistance, root.coverflowSideScale)
                                        opacity: CoverflowMotion.cardOpacity(flowDistance, root.coverflowSideOpacity) * root.visualValue("media.coverflow", "opacity", 1)
                                        // Distance-based stacking, not just
                                        // "centered vs. not": with the
                                        // overlap above, covers nearer the
                                        // center must render on top of
                                        // covers further away, or the
                                        // perspective effect looks wrong.
                                        z: CoverflowMotion.stacking(flowDistance)
                                        transform: Rotation {
                                            origin.x: coverflowCard.width / 2
                                            origin.y: coverflowCard.height / 2
                                            axis { x: 0; y: 1; z: 0 }
                                            // Geometry-driven rotation follows ListView's
                                            // 180 ms highlight animation and finger drag
                                            // frame-by-frame, without a lagging second timer.
                                            angle: CoverflowMotion.tilt(coverflowCard.flowDistance, root.coverflowTiltDegrees)
                                        }

                                        Rectangle {
                                            id: coverflowCoverBox
                                            anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                                            height: coverflowCard.cardH * 0.84
                                            color: root.storybookChrome ? "transparent" : root.placeholderColor
                                            RetryCoverImage { id: coverFlowCoverImage; fallbackSource: root.mediaCoverFallback(mediaData); anchors.fill: parent; anchors.margins: root.lcarsChrome ? 4 : (root.glassChrome ? 3 : 0); requestedSource: root.coverUrl(mediaData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: coverflowCard.width; sourceSize.height: coverflowCard.cardH * 0.84; visible: status !== Image.Null && status !== Image.Error }
                                            SourceBadge {
                                                z: 40
                                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                apiBase: root.apiBase
                                                iconName: root.showSourceBadges ? root.mediaSourceBadge(mediaData) : ""
                                                visible: root.showSourceBadges && iconName !== ""
                                            }
                                            ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(mediaData)
                                                z: 41
                                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                                listeningState: root.listeningState(mediaData)
                                                percent: root.listeningPercent(mediaData)
                                                editMode: root.canTrackListening(mediaData)
                                                fresh: !!(mediaData && mediaData.fresh)
                                                onActivated: root.openListeningStatusMenu(mediaData)
                                            }

                                            Text { anchors.centerIn: parent; visible: coverFlowCoverImage.status === Image.Null || coverFlowCoverImage.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: Math.round(coverflowCard.cardH * 0.26); font.family: root.uiFont }
Item {
    id: coverflowCoverAlphaMask
    anchors.fill: parent
    visible: false
    Rectangle {
        anchors.fill: parent
        radius: Math.max(8, coverflowCard.radius)
        color: "white"
    }
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: Math.max(8, coverflowCard.radius)
        color: "white"
    }
}
                                            Loader {
                                                anchors.fill: parent
                                                z: 10
                                                active: root.storybookChrome && root.storybookCoverMaskAvailable
                                                visible: coverFlowCoverImage.status !== Image.Null && coverFlowCoverImage.status !== Image.Error
                                                source: "StorybookCoverMask.qml"
                                                onLoaded: { item.coverItem = coverFlowCoverImage; item.alphaMask = coverflowCoverAlphaMask }
                                            }
                                            Shape {
                                                id: coverflowCoverMask
                                                anchors.fill: parent
                                                visible: false // replaced by real alpha mask for Storybook
                                                z: 10
                                                antialiasing: true
                                                property real r: Math.max(8, coverflowCard.radius)
                                                property real k: 0.55228475
                                                ShapePath {
                                                    fillColor: coverflowCard.color; strokeColor: "transparent"
                                                    startX: 0; startY: 0
                                                    PathLine { x: coverflowCoverMask.r; y: 0 }
                                                    PathCubic { x: 0; y: coverflowCoverMask.r; control1X: coverflowCoverMask.r * (1 - coverflowCoverMask.k); control1Y: 0; control2X: 0; control2Y: coverflowCoverMask.r * (1 - coverflowCoverMask.k) }
                                                    PathLine { x: 0; y: 0 }
                                                }
                                                ShapePath {
                                                    fillColor: coverflowCard.color; strokeColor: "transparent"
                                                    startX: width; startY: 0
                                                    PathLine { x: width - coverflowCoverMask.r; y: 0 }
                                                    PathCubic { x: width; y: coverflowCoverMask.r; control1X: width - coverflowCoverMask.r * (1 - coverflowCoverMask.k); control1Y: 0; control2X: width; control2Y: coverflowCoverMask.r * (1 - coverflowCoverMask.k) }
                                                    PathLine { x: width; y: 0 }
                                                }
                                            }
                                        }
                                        Rectangle {
                                            visible: root.floatingChrome
                                            x: 9
                                            y: coverflowCard.cardH * 0.84 + 1
                                            width: Math.min(parent.width * 0.52, 88)
                                            height: 3
                                            radius: 1.5
                                            color: coverflowCard.isCentered ? root.accentColor : root.accent2Color
                                            opacity: coverflowCard.isCentered ? 1 : 0.45
                                        }
                                        property real textInset: root.cardTextInset(radius, height - (coverflowCardSubtitle.y + coverflowCardSubtitle.baselineOffset), 9)
                                        property real textLift: root.cardTextLift(radius)
                                        Text {
                                            x: parent.textInset; y: coverflowCard.cardH * 0.84 + 6 - Math.floor(parent.textLift / 2); width: parent.width - 2 * parent.textInset
                                            visible: root.extras.cover_hide_names !== true; text: mediaData.title || root.trUi("media.untitled"); color: root.textColor
                                            font.pixelSize: root.largeUI ? root.uiLarge(16) : 13; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                                        }
                                        Text {
                                            id: coverflowCardSubtitle; opacity: root.extras.cover_hide_names === true ? 0 : 1; x: parent.textInset; y: coverflowCard.cardH * 0.84 + 22 - parent.textLift; width: parent.width - 2 * parent.textInset
                                            text: root.mediaSubtitle(mediaData); color: root.mutedColor
                                            font.pixelSize: root.largeUI ? root.uiLarge(11) : 9; font.family: root.uiFont; elide: Text.ElideRight
                                        }
                                        // Keep the frame visible above perspective artwork.
                                        Rectangle {
                                            anchors.fill: parent
                                            radius: parent.radius
                                            topLeftRadius: parent.topLeftRadius; topRightRadius: parent.topRightRadius
                                            color: "transparent"
                                            border.width: parent.cardOutlineWidth
                                            border.color: parent.cardOutlineColor
                                            z: 20
                                        }

                                        // §15.8 touch-point feedback dot.
                                        Rectangle {
                                            x: coverCardTouch.x + coverCardTouch.mouseX - width / 2; y: coverCardTouch.y + coverCardTouch.mouseY - height / 2
                                            width: 10 + 24 * Math.min(1, coverHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                                            visible: coverCardTouch.pressed
                                            opacity: 0.6 * Math.min(1, coverHoldMs / 500)
                                        }
                                        property int coverHoldMs: 0
                                        Timer {
                                            interval: 30; running: coverCardTouch.pressed; repeat: true
                                            onTriggered: coverHoldMs = Math.min(500, coverHoldMs + interval)
                                            onRunningChanged: if (!running) coverHoldMs = 0
                                        }
                                        // §16.1: side-cover tap selects/centers it (scrolls the
                                        // carousel via currentIndex, which StrictlyEnforceRange
                                        // then snaps to center); only the already-centered
                                        // cover's tap performs the normal open/play action. Long
                                        // press still speaks regardless of centered state.
                                        ProviderLockedOverlay {
                                            anchors.fill: parent
                                            locked: root.providerLocked(mediaData)
                            remainingSeconds: root.tileRemainingSeconds[mediaData.tile_quota_id] === undefined ? -1 : Number(root.tileRemainingSeconds[mediaData.tile_quota_id])
                                            onLockedTapped: root.showMessage(root.providerLockedHint(mediaData), 9000)
                                        }
                                        FavoriteHeart {
                                            anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                                            visible: root.canFavorite(mediaData) && !root.providerLocked(mediaData)
                                            saved: root.isFavorite(mediaData)
                                            onToggleRequested: root.toggleFavorite(mediaData)
                                        }
                                        MouseArea {
                                            id: coverCardTouch
                                            anchors.fill: parent
                                            property bool longPressFired: false
                                            pressAndHoldInterval: 500
                                            enabled: root.backendOnline && root.itemAvailable(mediaData) && !root.pending && (mediaData.kind === "plugin-app" || mediaData.kind === "gallery-app" || !!mediaData.browse_target || !!mediaData.playback_target || !!mediaData.collection_browse || !!mediaData.resume_target || !!mediaData.audible_play_asin || !!mediaData.audible_browse || !!mediaData.external_browse || !!mediaData.external_play || !!mediaData.spotify_browse || !!mediaData.podcast_browse || !!mediaData.ard_sounds_browse || !!mediaData.nas_browse || !!mediaData.local_browse || !!mediaData.spotify_album_resolve || !!mediaData.spotify_play_uri || (!!mediaData.command && !!mediaData.command.action))
                                            onPressed: longPressFired = false
                                            onPressAndHold: {
                                                longPressFired = true
                                                if (root.ttsEnabled && !root.pending && !!(mediaData.capabilities && mediaData.capabilities.can_tts) && !!mediaData.speech_source_type)
                                                    root.speakText(mediaData.speech_source_type, mediaData.speech_source_ref, mediaData.title)
                                            }
                                            onClicked: {
                                                if (longPressFired) return
                                                if (!coverflowCard.isCentered) { categoryCoverflowList.currentIndex = index; return }
                                                root.activateHomeItem(mediaData, coverflowCoverBox)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        Rectangle {
            id: playerBar
            objectName: "mini-player-bar"
            visible: root.miniPlayerVisible &&
                     !(root.galleryView && root.galleryAlbumIndex >= 0 && root.gallerySlideshowRunning)
            // Compact floats at bottom right without reserving a full-width row.
            width: root.miniPlayerSize === "compact" ? Math.min(parent.width - 20, root.largeUI ? root.uiMini(330) : 290) : parent.width - (root.glassChrome ? 28 : 0)
            x: root.miniPlayerSize === "compact" ? parent.width - width - (root.glassChrome ? 14 : 10) : (root.glassChrome ? 14 : 0)
            anchors.bottom: parent.bottom
            anchors.bottomMargin: root.glassChrome ? 10 : (root.miniPlayerSize === "compact" ? 8 : 0)
            height: visible ? (root.miniPlayerSize === "compact" ? (root.largeUI ? root.uiMini(58) : 52) : root.miniPlayerSize === "slim" ? (root.largeUI ? root.uiMini(64) : 54) : (root.portraitLayout ? 144 : (root.largeUI ? root.uiMini(104) : 88))) : 0
            radius: root.miniPlayerSize === "compact" ? 14 : (root.glassChrome ? 18 : 0)
            color: root.playerColor
            border.color: root.glassChrome ? root.statusEdgeColor : root.lineColor

            Rectangle {
                visible: root.themeDef.stripe
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                height: 3
                color: root.playerEdgeColor
            }

            Rectangle {
                id: miniArt
                x: 10
                anchors.verticalCenter: parent.verticalCenter
                anchors.verticalCenterOffset: root.portraitLayout && root.miniPlayerSize === "standard" ? -30 : 0
                width: root.miniPlayerSize === "compact" ? (root.largeUI ? root.uiMini(40) : 36) : root.miniPlayerSize === "slim" ? (root.largeUI ? root.uiMini(42) : 36) : (root.largeUI ? root.uiMini(66) : 54)
                height: width
                radius: root.glassChrome ? (root.largeUI ? root.uiMini(16) : 13) : root.radiusFactor * (root.largeUI ? root.uiMini(13) : 10)
                color: root.placeholderColor
                clip: true

                RetryCoverImage {
                    id: nowCover
                    fallbackSource: root.coverPlaceholderSource
                    anchors.fill: parent
                    anchors.margins: root.glassChrome ? 2 : 0
                    requestedSource: root.currentCoverUrl()
                    fillMode: Image.PreserveAspectCrop
                    asynchronous: true
                    // UI-002: never leave a failed-to-load cover as an empty
                    // area -- fall back to the "no cover" placeholder below.
                    // Qt-6.8 url-compare round: status, not source !== "",
                    // is the only reliable signal -- see tst_urlcompare.qml.
                    visible: status !== Image.Null && status !== Image.Error
                }
                SourceBadge {
                    z: 40
                    anchors.right: parent.right; anchors.bottom: parent.bottom
                    anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                    anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                    badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                    apiBase: root.apiBase
                    iconName: root.showSourceBadges ? root.currentSourceBadge() : ""
                    visible: root.showSourceBadges && iconName !== ""
                }


                Text {
                    anchors.centerIn: parent
                    visible: nowCover.status === Image.Null || nowCover.status === Image.Error
                    text: "♫"
                    color: root.accentColor
                    font.pixelSize: root.miniPlayerSize === "slim" || root.miniPlayerSize === "compact" ? 19 : 28
                    font.family: root.uiFont
                }
                MouseArea {
                    anchors.fill: parent
                    enabled: root.miniPlayerVisible
                    onClicked: {
                        root.navPush()
                        root.playerView = true
                        root.playerQueueViewOpen = false
                    }
                }
            }

            Column {
                x: root.miniPlayerSize === "standard" ? (root.largeUI ? root.uiMini(86) : 76) : (miniArt.x + miniArt.width + (root.miniPlayerSize === "compact" ? 8 : 12))
                anchors.verticalCenter: parent.verticalCenter
                anchors.verticalCenterOffset: root.portraitLayout && root.miniPlayerSize === "standard" ? -30 : 0
                width: root.miniPlayerSize === "standard" && !root.portraitLayout ? 205 : Math.max(24, transport.x - x - 8)
                spacing: root.miniPlayerSize === "slim" || root.miniPlayerSize === "compact" ? 1 : 3

                Text {
                    width: parent.width
                    text: root.currentDisplayTitle()
                    color: root.textColor
                    font.pixelSize: root.miniPlayerSize === "slim" || root.miniPlayerSize === "compact" ? (root.largeUI ? root.uiMini(13) : 12) : (root.largeUI ? root.uiMini(16) : 13)
                    font.family: root.uiFont
                    font.bold: true
                    elide: Text.ElideRight
                }
                Text {
                    width: parent.width
                    text: root.currentDisplaySubtitle()
                    color: root.mutedColor
                    font.pixelSize: 9
                    font.family: root.uiFont
                    elide: Text.ElideRight
                }
                Text {
                    width: parent.width
                    visible: root.miniPlayerSize === "standard"
                    text: root.currentDisplayStatusLine()
                    color: root.mutedColor
                    font.pixelSize: 9
                    font.family: root.uiFont
                    elide: Text.ElideRight
                }
            }

            Row {
                id: transport
                anchors.verticalCenterOffset: root.portraitLayout && root.miniPlayerSize === "standard" ? -30 : 0
                x: root.portraitLayout || root.miniPlayerSize === "compact" ? playerBar.width - implicitWidth - 10 : root.miniPlayerSize === "slim" ? Math.max(miniArt.x + miniArt.width + 96, playerBar.width - implicitWidth - 12) : 292
                anchors.verticalCenter: parent.verticalCenter
                spacing: root.miniPlayerSize === "compact" ? 4 : 7

                Rectangle {
                    visible: root.previousNextSupported()
                    width: root.miniPlayerSize === "compact" ? (root.largeUI ? root.uiMini(37) : 33) : root.miniPlayerSize === "slim" ? (root.largeUI ? root.uiMini(42) : 35) : (root.largeUI ? root.uiMini(50) : 42); height: width; radius: root.radiusFactor * width / 2
                    color: previousTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                    opacity: root.transportEnabled() ? 1 : 0.4
                    ThemeActionIcon {
                        anchors.fill: parent
                        ink: root.textColor
                        iconKind: "previous"
                        customSource: root.themeIconURL("player." + iconKind)
                        opacity: root.visualValue("icons", "opacity", 1)
                        onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                    }
                    MouseArea {
                        id: previousTouch
                        anchors.fill: parent
                        enabled: root.transportEnabled()
                        onClicked: root.onPreviousTapped()
                    }
                }

                Rectangle {
                    width: root.miniPlayerSize === "compact" ? (root.largeUI ? root.uiMini(42) : 38) : root.miniPlayerSize === "slim" ? (root.largeUI ? root.uiMini(46) : 40) : (root.largeUI ? root.uiMini(58) : 48); height: width; radius: root.radiusFactor * width / 2
                    color: toggleTouch.pressed ? root.accentPressedColor : root.accentColor
                    opacity: root.transportEnabled() ? 1 : 0.4
                    ThemeActionIcon {
                        anchors.fill: parent
                        property bool playing: root.isCurrentlyPlaying()
                        ink: root.playerMainTextColor
                        iconKind: playing ? "pause" : "play"
                        customSource: root.themeIconURL("player." + iconKind)
                        opacity: root.visualValue("icons", "opacity", 1)
                        onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                    }
                    MouseArea {
                        id: toggleTouch
                        anchors.fill: parent
                        enabled: root.transportEnabled()
                        onClicked: root.onToggleTapped()
                    }
                }

                Rectangle {
                    visible: root.previousNextSupported()
                    width: root.miniPlayerSize === "compact" ? (root.largeUI ? root.uiMini(37) : 33) : root.miniPlayerSize === "slim" ? (root.largeUI ? root.uiMini(42) : 35) : (root.largeUI ? root.uiMini(50) : 42); height: width; radius: root.radiusFactor * width / 2
                    color: nextTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                    opacity: root.transportEnabled() ? 1 : 0.4
                    ThemeActionIcon {
                        anchors.fill: parent
                        ink: root.textColor
                        iconKind: "next"
                        customSource: root.themeIconURL("player." + iconKind)
                        opacity: root.visualValue("icons", "opacity", 1)
                        onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                    }
                    MouseArea {
                        id: nextTouch
                        anchors.fill: parent
                        enabled: root.transportEnabled()
                        onClicked: root.onNextTapped()
                    }
                }
            }

            Item {
                // Only the full-width Normal bar has seek and volume controls.
                visible: root.miniPlayerSize === "standard"
                x: root.portraitLayout ? 12 : 476
                y: root.portraitLayout ? 78 : (root.largeUI ? root.uiMini(20) : 12)
                width: root.portraitLayout ? parent.width - 24 : 314
                height: 64

                Row {
                    // Webradio/live streams have no seekable timeline.
                    visible: root.currentDurationSeconds() > 0 && !root.isRadioActive()
                    width: parent.width
                    height: 27
                    spacing: 6

                    Text {
                        width: 28
                        anchors.verticalCenter: parent.verticalCenter
                        text: root.formatTime(root.interpolatedPositionSeconds())
                        color: root.mutedColor
                        font.pixelSize: 8
                        font.family: root.uiFont
                    }

                    Rectangle {
                        id: seekTrack
                        width: Math.max(0, parent.width - 28 - 36 - 12)
                        height: 5
                        anchors.verticalCenter: parent.verticalCenter
                        radius: root.radiusFactor * 2
                        color: root.playerProgressTrackColor

                        Rectangle {
                            height: parent.height
                            radius: parent.radius
                            color: root.playerProgressFillColor
                            width: root.progressPixels(parent.width)
                        }
                        Rectangle {
                            width: 14; height: 14; radius: root.radiusFactor * 7
                            anchors.verticalCenter: parent.verticalCenter
                            x: Math.max(0, Math.min(parent.width - width,
                               root.progressPixels(parent.width) - width / 2))
                            color: root.playerProgressThumbColor
                            border.width: 1; border.color: root.playerColor
                        }

                        MouseArea {
                            anchors.fill: parent
                            anchors.margins: -10
                            enabled: root.seekEnabled()
                            onReleased: function(mouse) {
                                var localX = Math.max(0, Math.min(seekTrack.width, mouse.x + 10))
                                root.onSeekTapped(localX, seekTrack.width)
                            }
                        }
                    }

                    Text {
                        width: 36
                        anchors.verticalCenter: parent.verticalCenter
                        horizontalAlignment: Text.AlignRight
                        text: root.formatTime(root.currentDurationSeconds())
                        color: root.mutedColor
                        font.pixelSize: 8
                        font.family: root.uiFont
                    }
                }

                Row {
                    y: root.isRadioActive() ? 11 : 31
                    width: 154
                    anchors.right: parent.right
                    height: 34
                    spacing: 12

                    Rectangle {
                        width: 34; height: 34; radius: root.radiusFactor * width / 2
                        color: miniVolumeDownTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        Text { anchors.centerIn: parent; text: "−"; color: root.playerControlTextColor; font.pixelSize: 18; font.bold: true }
                        MouseArea { id: miniVolumeDownTouch; anchors.fill: parent; enabled: root.backendOnline; onClicked: root.onVolumeStepTapped(-1) }
                    }
                    Item {
                        // Keep the original button positions. The volume
                        // percentage remains in the shared top status bar.
                        width: 62; height: 34
                        ThemeActionIcon {
                            anchors.centerIn: parent
                            width: 24; height: 24
                            ink: root.playerControlTextColor
                            iconKind: "volume"
                            customSource: root.themeIconURL("player." + iconKind)
                            opacity: root.visualValue("icons", "opacity", 1)
                            onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                        }
                    }
                    Rectangle {
                        width: 34; height: 34; radius: root.radiusFactor * width / 2
                        color: miniVolumeUpTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        Text { anchors.centerIn: parent; text: "+"; color: root.playerControlTextColor; font.pixelSize: 17; font.bold: true }
                        MouseArea { id: miniVolumeUpTouch; anchors.fill: parent; enabled: root.backendOnline; onClicked: root.onVolumeStepTapped(1) }
                    }
                }
            }
        }

        Rectangle {
            id: outputPanel
            objectName: "mupibox-output-panel"
            visible: root.outputPanelVisible
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: statusBar.bottom
            anchors.bottom: parent.bottom
            // The device cards remain high-contrast, while the selected
            // wallpaper is blurred and darkened beneath them.
            color: "#0A0F18"
            property color surface: "#151D29"
            property color surfacePressed: "#202B3A"
            property color line: "#40506A"
            property color textColor: "#F7F9FC"
            property color mutedColor: "#B8C2D0"
            property color accent: "#58A9FF"
            property color success: "#43C86A"
            property string panelFont: "DejaVu Sans"
            z: 92

            Item {
                // Blur only the theme wallpaper, not the UI beneath it.
                objectName: "mupibox-output-backdrop"
                anchors.fill: parent
                clip: true
                readonly property real wallpaperScale: root.backgroundScale / root.uiScale

                Item {
                    // Align the cover-scaled wallpaper on non-5:3 displays.
                    objectName: "mupibox-output-wallpaper-surface"
                    x: (canvas.width - backgroundCanvas.width * parent.wallpaperScale) / 2 - outputPanel.x
                    y: (canvas.height - backgroundCanvas.height * parent.wallpaperScale) / 2 - outputPanel.y
                    width: backgroundCanvas.width * parent.wallpaperScale
                    height: backgroundCanvas.height * parent.wallpaperScale

                    ShaderEffectSource {
                        objectName: "mupibox-output-wallpaper-fallback"
                        anchors.fill: parent
                        sourceItem: backgroundCanvas
                        live: false
                        visible: wallpaperBlur.status !== Loader.Ready
                    }
                    Loader {
                        id: wallpaperBlur
                        objectName: "mupibox-output-wallpaper-blur"
                        anchors.fill: parent
                        active: root.outputPanelVisible
                        source: "OutputWallpaperBlur.qml"
                        // Optional effect: show the original theme if the
                        // Qt5Compat blur module is not installed.
                        onLoaded: item.backdropSource = backgroundCanvas
                    }
                }

                Rectangle {
                    anchors.fill: parent
                    color: "#0A0F18"
                    opacity: 0.65
                }
            }

            Text { x: root.systemSize(20); y: root.systemSize(8); text: root.trUi("output.title"); color: outputPanel.textColor; font.pixelSize: root.systemSize(26); font.family: outputPanel.panelFont; font.bold: true }
            Text { x: root.systemSize(20); y: root.systemSize(40); width: 570; text: root.trUi("output.choose_device"); color: outputPanel.mutedColor; font.pixelSize: root.systemSize(12); font.family: outputPanel.panelFont }

            Rectangle {
                anchors.right: outputCloseButton.left; anchors.rightMargin: root.systemSize(12); y: root.systemSize(8); width: root.systemSize(58); height: root.systemSize(44); radius: root.systemSize(11)
                color: outputRefreshTouch.pressed ? outputPanel.surfacePressed : outputPanel.surface
                border.color: outputPanel.line
                Text { anchors.centerIn: parent; text: "↻"; color: outputPanel.textColor; font.pixelSize: root.systemSize(25); font.family: outputPanel.panelFont; rotation: 0
                    NumberAnimation on rotation { running: root.outputTargetsBusy; loops: Animation.Infinite; from: 0; to: 360; duration: 700 }
                }
                MouseArea { id: outputRefreshTouch; anchors.fill: parent; enabled: !root.outputTargetsBusy; onClicked: root.refreshOutputTargets() }
            }
            Rectangle {
                id: outputCloseButton
                anchors.right: parent.right; anchors.rightMargin: root.systemSize(22); y: root.systemSize(8); width: root.systemSize(58); height: root.systemSize(44); radius: root.systemSize(11)
                color: outputCloseTouch.pressed ? outputPanel.surfacePressed : outputPanel.surface
                border.color: outputPanel.line
                Text { anchors.centerIn: parent; text: "×"; color: outputPanel.textColor; font.pixelSize: root.systemSize(27); font.family: outputPanel.panelFont }
                MouseArea { id: outputCloseTouch; anchors.fill: parent; onClicked: root.outputPanelVisible = false }
            }

            Text {
                visible: !root.outputTargetsBusy && root.outputTargets.length === 0
                anchors.centerIn: parent
                text: root.trUi("output.no_devices")
                color: outputPanel.mutedColor
                font.pixelSize: root.systemSize(18)
                font.family: outputPanel.panelFont
            }

            GridView {
                id: outputTargetGrid
                x: root.systemSize(18); y: root.systemSize(68); width: parent.width - x * 2; height: parent.height - y - root.systemSize(14)
                clip: true
                model: root.outputTargets
                cellWidth: 248
                cellHeight: 157
                flow: GridView.FlowTopToBottom
                boundsBehavior: Flickable.StopAtBounds
                snapMode: GridView.SnapToRow
                highlightMoveDuration: 120
                delegate: Item {
                    property var targetData: modelData
                    width: 238; height: 147
                    Rectangle {
                        anchors.fill: parent
                        radius: 15
                        color: outputTargetTouch.pressed ? outputPanel.surfacePressed : outputPanel.surface
                        border.width: targetData.active ? 3 : 1
                        border.color: targetData.active ? outputPanel.success : outputPanel.line
                        opacity: targetData.available ? 1 : 0.45

                        Rectangle {
                            x: root.systemSize(14); y: root.systemSize(14); width: root.systemSize(58); height: width; radius: width / 2
                            color: targetData.active ? outputPanel.success : outputPanel.accent
                            Text {
                                anchors.centerIn: parent
                                text: root.outputKindBadge(String(targetData.kind || ""))
                                color: "#06111F"
                                font.pixelSize: root.systemSize(String(targetData.kind || "") === "music-assistant" ? 17 : 20)
                                font.bold: true
                                font.family: outputPanel.panelFont
                            }
                        }
                        Text {
                            id: outputTargetName
                            // Two lines: "Diese MuPiBox" did not fit one line in wide theme fonts.
                            x: root.systemSize(84); y: root.systemSize(16); width: parent.width - x - root.systemSize(14)
                            text: String(targetData.kind === "headphones" ? root.trUi("output.headphones") : (targetData.name || root.trUi("output.device")))
                            color: outputPanel.textColor
                            font.pixelSize: root.systemSize(17)
                            font.bold: true
                            font.family: outputPanel.panelFont
                            wrapMode: Text.WordWrap
                            maximumLineCount: 2
                            elide: Text.ElideRight
                        }
                        Text {
                            x: root.systemSize(84); y: Math.max(root.systemSize(43), outputTargetName.y + outputTargetName.height + root.systemSize(3)); width: parent.width - x - root.systemSize(14)
                            text: String(targetData.subtitle || "")
                            color: outputPanel.mutedColor
                            font.pixelSize: root.systemSize(11)
                            font.family: outputPanel.panelFont
                            elide: Text.ElideRight
                        }
                        Text {
                            x: root.systemSize(14); y: root.systemSize(92); width: parent.width - x * 2
                            text: targetData.active ? root.trUi("output.active") : targetData.id === "bluetooth-pair" && targetData.preferred ? root.trUi("output.pair_incomplete") : (targetData.available ? root.trUi("output.tap_to_select") : root.trUi("common.unavailable"))
                            color: targetData.active ? outputPanel.success : outputPanel.mutedColor
                            font.pixelSize: root.systemSize(13)
                            font.bold: targetData.active
                            font.family: outputPanel.panelFont
                            horizontalAlignment: Text.AlignHCenter
                            wrapMode: Text.WordWrap
                            maximumLineCount: 2
                            elide: Text.ElideRight
                        }
                        Row {
                            visible: !!targetData.connected && root.validBluetoothBattery(targetData.battery_percent)
                            x: (parent.width - width) / 2
                            y: root.systemSize(120)
                            height: root.systemSize(16)
                            spacing: root.systemSize(6)
                            Rectangle {
                                width: root.systemSize(20); height: root.systemSize(11)
                                anchors.verticalCenter: parent.verticalCenter
                                radius: 2
                                color: "transparent"
                                border.width: 1
                                border.color: outputPanel.mutedColor
                                Rectangle {
                                    x: 2; y: 2
                                    height: parent.height - 4
                                    width: (parent.width - 4) * (Number(targetData.battery_percent || 0) / 100)
                                    radius: 1
                                    color: root.bluetoothBatteryColor(targetData.battery_percent)
                                }
                                Rectangle {
                                    x: parent.width; y: 3
                                    width: 3; height: parent.height - 6
                                    color: outputPanel.mutedColor
                                }
                            }
                            Text {
                                text: visible ? Math.round(targetData.battery_percent) + "%" : ""
                                color: root.bluetoothBatteryColor(targetData.battery_percent)
                                font.pixelSize: root.systemSize(12)
                                font.family: outputPanel.panelFont
                                font.bold: true
                            }
                        }
                        MouseArea {
                            id: outputTargetTouch
                            anchors.fill: parent
                            enabled: !!targetData.selectable && !!targetData.available && !targetData.active && !root.outputTargetsBusy
                            onClicked: root.selectOutputTarget(targetData)
                        }
                    }
                }
            }
        }

        Rectangle {
            id: bluetoothPanel
            visible: root.bluetoothPanelVisible
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: statusBar.bottom
            anchors.bottom: parent.bottom
            // Same neutral system palette as Wi-Fi/output selection. Pairing
            // must remain readable and predictable for children regardless of
            // the currently selected theme.
            color: "#0A0F18"
            property color surface: "#151D29"
            property color surfacePressed: "#202B3A"
            property color line: "#40506A"
            property color textColor: "#F7F9FC"
            property color mutedColor: "#B8C2D0"
            property color accent: "#58A9FF"
            property color success: "#43C86A"
            property string panelFont: "DejaVu Sans"
            z: 93

            Text { x: root.systemSize(20); y: root.systemSize(8); text: root.trUi("bluetooth.title"); color: bluetoothPanel.textColor; font.pixelSize: root.systemSize(26); font.family: bluetoothPanel.panelFont; font.bold: true }
            Text { x: root.systemSize(20); y: root.systemSize(40); width: 570; text: root.bluetoothPanelBusy ? root.trUi("bluetooth.scanning") : root.trUi("bluetooth.hint"); color: bluetoothPanel.mutedColor; font.pixelSize: root.systemSize(12); font.family: bluetoothPanel.panelFont }

            Rectangle {
                anchors.right: bluetoothCloseButton.left; anchors.rightMargin: root.systemSize(12); y: root.systemSize(8); width: root.systemSize(58); height: root.systemSize(44); radius: root.systemSize(11)
                color: bluetoothScanPanelTouch.pressed ? bluetoothPanel.surfacePressed : bluetoothPanel.surface
                border.color: bluetoothPanel.line
                Text { anchors.centerIn: parent; text: "↻"; color: bluetoothPanel.textColor; font.pixelSize: root.systemSize(25); font.family: bluetoothPanel.panelFont
                    NumberAnimation on rotation { running: root.bluetoothPanelBusy; loops: Animation.Infinite; from: 0; to: 360; duration: 700 }
                }
                MouseArea { id: bluetoothScanPanelTouch; anchors.fill: parent; enabled: !root.bluetoothPanelBusy; onClicked: root.scanBluetoothDevices() }
            }
            Rectangle {
                id: bluetoothCloseButton
                anchors.right: parent.right; anchors.rightMargin: root.systemSize(22); y: root.systemSize(8); width: root.systemSize(58); height: root.systemSize(44); radius: root.systemSize(11)
                color: bluetoothClosePanelTouch.pressed ? bluetoothPanel.surfacePressed : bluetoothPanel.surface
                border.color: bluetoothPanel.line
                Text { anchors.centerIn: parent; text: "×"; color: bluetoothPanel.textColor; font.pixelSize: root.systemSize(27); font.family: bluetoothPanel.panelFont }
                MouseArea { id: bluetoothClosePanelTouch; anchors.fill: parent; onClicked: root.bluetoothPanelVisible = false }
            }

            Text {
                visible: !root.bluetoothPanelBusy && root.bluetoothDevices.length === 0
                anchors.centerIn: parent
                text: root.trUi("bluetooth.no_devices")
                color: bluetoothPanel.mutedColor
                font.pixelSize: root.systemSize(17)
                font.family: bluetoothPanel.panelFont
                horizontalAlignment: Text.AlignHCenter
            }

            GridView {
                id: bluetoothDeviceGrid
                x: root.systemSize(18); y: root.systemSize(68); width: parent.width - x * 2; height: parent.height - y - root.systemSize(14)
                clip: true
                model: root.bluetoothDevices
                cellWidth: 248
                cellHeight: 157
                flow: GridView.FlowTopToBottom
                boundsBehavior: Flickable.StopAtBounds
                snapMode: GridView.SnapToRow
                delegate: Item {
                    property var deviceData: modelData
                    width: 238; height: 147
                    Rectangle {
                        anchors.fill: parent
                        radius: 15
                        color: bluetoothDeviceTouch.pressed ? bluetoothPanel.surfacePressed : bluetoothPanel.surface
                        border.width: deviceData.connected ? 3 : 1
                        border.color: deviceData.connected ? bluetoothPanel.success : bluetoothPanel.line

                        Rectangle {
                            x: root.systemSize(14); y: root.systemSize(14); width: root.systemSize(54); height: width; radius: width / 2
                            color: deviceData.connected ? bluetoothPanel.success : bluetoothPanel.accent
                            Text { anchors.centerIn: parent; text: "BT"; color: "#06111F"; font.pixelSize: root.systemSize(18); font.bold: true; font.family: bluetoothPanel.panelFont }
                        }
                        Text {
                            x: root.systemSize(80); y: root.systemSize(14); width: parent.width - x - root.systemSize(14)
                            text: String(deviceData.name || deviceData.address || "Bluetooth")
                            color: bluetoothPanel.textColor
                            font.pixelSize: root.systemSize(16)
                            font.bold: true
                            font.family: bluetoothPanel.panelFont
                            elide: Text.ElideRight
                        }
                        Text {
                            x: root.systemSize(80); y: root.systemSize(40); width: parent.width - x - root.systemSize(14)
                            text: deviceData.connected ? root.trUi("bluetooth.connected") : (deviceData.paired ? root.trUi("bluetooth.paired") : root.trUi("bluetooth.new_device"))
                            color: deviceData.connected ? bluetoothPanel.success : bluetoothPanel.mutedColor
                            font.pixelSize: root.systemSize(11)
                            font.family: bluetoothPanel.panelFont
                        }
                        Rectangle {
                            x: root.systemSize(14); y: parent.height - height - root.systemSize(16); width: parent.width - x * 2; height: root.systemSize(44); radius: root.systemSize(10)
                            color: bluetoothDeviceTouch.pressed ? "#3C8FE8" : bluetoothPanel.accent
                            opacity: root.bluetoothPanelBusy ? 0.45 : 1
                            Text {
                                anchors.centerIn: parent
                                text: root.bluetoothPanelActionLabel(deviceData)
                                color: "#06111F"
                                font.pixelSize: root.systemSize(15)
                                font.bold: true
                                font.family: bluetoothPanel.panelFont
                            }
                            MouseArea {
                                id: bluetoothDeviceTouch
                                anchors.fill: parent
                                enabled: !root.bluetoothPanelBusy
                                onClicked: root.runBluetoothPanelAction(deviceData)
                            }
                        }
                    }
                }
            }
        }

        Rectangle {
            id: wifiPanel
            objectName: "wifi-panel"
            visible: root.wifiPanelVisible
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: statusBar.bottom
            anchors.bottom: parent.bottom
            // WLAN setup is deliberately theme-independent. It must stay
            // readable even when a custom/light/image-heavy theme is active.
            color: "#0A0F18"
            property color wifiSurface: "#151D29"
            property color wifiSurfacePressed: "#202B3A"
            property color wifiField: "#0E1520"
            property color wifiLine: "#40506A"
            property color wifiText: "#F7F9FC"
            property color wifiMuted: "#B8C2D0"
            property color wifiAccent: "#58A9FF"
            property color wifiAccentPressed: "#3C8FE8"
            property color wifiAccentText: "#06111F"
            property string wifiFont: "DejaVu Sans"
            z: 85

            // A painted Rectangle alone does not accept pointer events.
            MouseArea { anchors.fill: parent; acceptedButtons: Qt.AllButtons; onWheel: function(wheel) { wheel.accepted = true } }

            Text { x: root.systemSize(20); y: root.systemSize(8); text: root.trUi("wifi.title"); color: wifiPanel.wifiText; font.pixelSize: root.systemSize(26); font.family: wifiPanel.wifiFont; font.bold: true }
            Text {
                x: root.systemSize(20); y: root.systemSize(39); width: root.systemSize(610)
                text: root.networkConnectionDescription() + (root.wifiLiveSSID !== "" ? " · " + root.wifiLiveSSID : "")
                color: wifiPanel.wifiMuted
                font.pixelSize: root.systemSize(12)
                font.family: wifiPanel.wifiFont
                elide: Text.ElideRight
            }
            Rectangle {
                anchors.right: wifiCloseButton.left; anchors.rightMargin: root.systemSize(12); y: root.systemSize(8); width: root.systemSize(58); height: root.systemSize(44); radius: root.systemSize(11); color: wifiScanTouch.pressed ? wifiPanel.wifiSurfacePressed : wifiPanel.wifiSurface; border.color: wifiPanel.wifiLine
                Text {
                    anchors.centerIn: parent; text: "↻"; color: wifiPanel.wifiText; font.pixelSize: root.systemSize(25); font.family: wifiPanel.wifiFont
                    NumberAnimation on rotation { running: root.wifiBusy; loops: Animation.Infinite; from: 0; to: 360; duration: 700 }
                }
                MouseArea { id: wifiScanTouch; anchors.fill: parent; enabled: !root.wifiBusy; onClicked: root.scanWifiNetworks() }
            }
            Rectangle {
                id: wifiCloseButton
                anchors.right: parent.right; anchors.rightMargin: root.systemSize(22); y: root.systemSize(8); width: root.systemSize(58); height: root.systemSize(44); radius: root.systemSize(11); color: wifiCloseTouch.pressed ? wifiPanel.wifiSurfacePressed : wifiPanel.wifiSurface; border.color: wifiPanel.wifiLine
                Text { anchors.centerIn: parent; text: "×"; color: wifiPanel.wifiText; font.pixelSize: root.systemSize(27); font.family: wifiPanel.wifiFont }
                MouseArea { id: wifiCloseTouch; anchors.fill: parent; enabled: !root.wifiBusy; onClicked: { mupiKeyboard.target = null; root.wifiPassword = ""; root.wifiSelectedSecurity = ""; root.wifiSelectedInterface = ""; root.wifiPanelVisible = false } }
            }

            Rectangle {
                x: 18; y: 62; width: 330; height: 354; radius: 14; color: wifiPanel.wifiSurface; border.color: wifiPanel.wifiLine
                Text { visible: root.wifiBusy; anchors.centerIn: parent; text: root.trUi("wifi.scanning"); color: wifiPanel.wifiMuted; font.pixelSize: root.systemSize(20); font.family: wifiPanel.wifiFont }
                Text { visible: !root.wifiBusy && root.wifiNetworks.length === 0; anchors.centerIn: parent; text: root.trUi("wifi.no_networks"); color: wifiPanel.wifiMuted; font.pixelSize: root.systemSize(17); font.family: wifiPanel.wifiFont }
                ListView {
                    id: wifiNetworkList
                    objectName: "wifi-network-list"
                    anchors.fill: parent; anchors.margins: 8; clip: true; spacing: 5; model: root.wifiNetworks
                    delegate: Rectangle {
                        property var networkData: modelData
                        width: ListView.view.width; height: root.systemSize(54); radius: root.systemSize(10)
                        color: root.wifiSelectedSSID === networkData.ssid ? wifiPanel.wifiAccent : (wifiNetworkTouch.pressed ? wifiPanel.wifiSurfacePressed : wifiPanel.wifiField)
                        border.color: root.wifiNetworkConnected(networkData) ? "#43C86A" : wifiPanel.wifiLine
                        Text { x: 12; y: 7; width: 225; text: (root.wifiNetworkConnected(networkData) ? "✓ " : "") + networkData.ssid; color: root.wifiSelectedSSID === networkData.ssid ? wifiPanel.wifiAccentText : wifiPanel.wifiText; font.pixelSize: root.systemSize(17); font.family: wifiPanel.wifiFont; font.bold: true; elide: Text.ElideRight }
                        Text { x: 12; y: 31; width: 225; text: (root.wifiSavedSSIDs.indexOf(networkData.ssid) >= 0 ? root.trUi("wifi.saved") + " · " : "") + (networkData.security || root.trUi("wifi.open")) + (networkData.interface ? " · " + networkData.interface : ""); color: root.wifiSelectedSSID === networkData.ssid ? wifiPanel.wifiAccentText : wifiPanel.wifiMuted; font.pixelSize: root.systemSize(10); font.family: wifiPanel.wifiFont; elide: Text.ElideRight }
                        Row {
                            anchors.right: parent.right; anchors.rightMargin: 10; anchors.bottom: parent.bottom; anchors.bottomMargin: 10; spacing: 2
                            Repeater { model: 4; delegate: Rectangle { width: 5; height: 6 + index * 4; anchors.bottom: parent.bottom; color: index < root.signalLevel(networkData.signal_percent)
                                ? (networkData.signal_percent >= 55 ? "#45D483" : (networkData.signal_percent >= 30 ? "#FFD447" : "#FF7A85"))
                                : "#344154" } }
                        }
                        MouseArea {
                            id: wifiNetworkTouch
                            anchors.fill: parent
                            enabled: !root.wifiBusy && !mupiKeyboard.active
                            onClicked: {
                                root.wifiError = ""
                                root.wifiSelectedSSID = networkData.ssid
                                root.wifiSelectedSecurity = networkData.security || ""
                                root.wifiSelectedInterface = networkData.interface || ""
                                root.wifiSelectedSaved = root.wifiSavedSSIDs.indexOf(networkData.ssid) >= 0
                                root.wifiChangePassword = false
                                root.wifiPassword = ""
                                if (!root.wifiUseSaved && root.wifiSecurityRequired(root.wifiSelectedSecurity)) root.openWifiKeyboard()
                                else mupiKeyboard.target = null
                            }
                        }
                    }
                }
            }

            Item {
                x: 370; y: 62; width: 410; height: 354
                Text { x: 0; y: 0; width: parent.width; text: root.wifiSelectedSSID === "" ? root.trUi("wifi.choose") : root.wifiSelectedSSID; color: wifiPanel.wifiText; font.pixelSize: root.systemSize(20); font.family: wifiPanel.wifiFont; font.bold: true; elide: Text.ElideRight }
                Text { x: 0; y: 30; width: parent.width; text: root.wifiSelectedSSID === "" ? "" : (root.wifiSelectedSecurity || root.trUi("wifi.open")) + (root.wifiSelectedInterface ? " · " + root.wifiSelectedInterface : ""); color: wifiPanel.wifiMuted; font.pixelSize: root.systemSize(12); font.family: wifiPanel.wifiFont; elide: Text.ElideRight }
                Rectangle {
                    x: 0; y: root.systemSize(54); width: parent.width; height: root.systemSize(54); radius: root.systemSize(9); color: wifiPanel.wifiField; border.color: wifiPasswordInput.activeFocus ? wifiPanel.wifiAccent : wifiPanel.wifiLine
                    visible: !root.wifiUseSaved
                    opacity: root.wifiSelectedSSID === "" || !root.wifiSecurityRequired(root.wifiSelectedSecurity) ? 0.45 : 1
                    TextInput {
                        id: wifiPasswordInput
                        anchors.fill: parent
                        anchors.margins: 12
                        text: root.wifiPassword
                        onTextChanged: if (text !== root.wifiPassword) root.wifiPassword = text.slice(0,63)
                        // The keyboard is opened explicitly (openWifiKeyboard); focus only ever closes it,
                        // so there is no focus <-> visibility feedback loop.
                        onActiveFocusChanged: if (!activeFocus && mupiKeyboard.target === wifiPasswordInput) mupiKeyboard.target = null
                        echoMode: TextInput.Password
                        inputMethodHints: Qt.ImhSensitiveData | Qt.ImhNoPredictiveText
                        color: wifiPanel.wifiText
                        font.pixelSize: root.systemSize(20)
                        font.family: wifiPanel.wifiFont
                        enabled: !root.wifiBusy && !root.wifiUseSaved && root.wifiSelectedSSID !== "" && root.wifiSecurityRequired(root.wifiSelectedSecurity)
                        clip: true
                        Keys.onReturnPressed: root.connectSelectedWifi()
                    }
                    // Reopens the keyboard after OK/Cancel even though the field kept focus.
                    MouseArea {
                        anchors.fill: parent
                        enabled: wifiPasswordInput.enabled
                        onClicked: root.openWifiKeyboard()
                    }
                    Text {
                        visible: wifiPasswordInput.text === "" && !wifiPasswordInput.activeFocus
                        anchors.fill: parent
                        anchors.margins: 12
                        text: root.wifiSelectedSSID !== "" && !root.wifiSecurityRequired(root.wifiSelectedSecurity) ? root.trUi("wifi.no_password_needed") : root.trUi("wifi.password")
                        color: wifiPanel.wifiMuted
                        font.pixelSize: root.systemSize(17)
                        font.family: wifiPanel.wifiFont
                        verticalAlignment: Text.AlignVCenter
                    }
                }
                Rectangle {
                    x: 0; y: root.systemSize(54); width: parent.width; height: root.systemSize(54); radius: root.systemSize(9)
                    visible: root.wifiUseSaved && root.wifiSecurityRequired(root.wifiSelectedSecurity)
                    color: wifiPanel.wifiSurface; border.color: wifiPanel.wifiLine
                    Text { anchors.centerIn: parent; text: root.trUi("wifi.change_password"); color: wifiPanel.wifiText; font.pixelSize: root.systemSize(17); font.family: wifiPanel.wifiFont }
                    MouseArea { anchors.fill: parent; enabled: !root.wifiBusy; onClicked: { root.wifiChangePassword = true; root.wifiPassword = ""; root.openWifiKeyboard() } }
                }
                Text { x: 0; y: 122; width: parent.width; text: root.wifiError || (root.wifiUseSaved ? root.trUi("wifi.saved_connect") : root.wifiSecurityRequired(root.wifiSelectedSecurity) ? root.trUi("wifi.tap_password") : root.trUi("wifi.open_network")); color: root.wifiError ? "#FFB4B4" : wifiPanel.wifiMuted; font.pixelSize: root.systemSize(13); font.family: wifiPanel.wifiFont; wrapMode: Text.WordWrap }
                Rectangle {
                    x: 0; y: 170; width: parent.width; height: root.systemSize(58); radius: root.systemSize(10); color: connectWifiTouch.pressed ? wifiPanel.wifiAccentPressed : wifiPanel.wifiAccent; opacity: root.wifiSelectedSSID === "" || root.wifiBusy ? 0.45 : 1
                    Text { anchors.centerIn: parent; text: root.wifiBusy ? root.trUi("common.please_wait") : root.trUi("common.connect"); color: wifiPanel.wifiAccentText; font.pixelSize: root.systemSize(18); font.family: wifiPanel.wifiFont; font.bold: true }
                    MouseArea { id: connectWifiTouch; anchors.fill: parent; enabled: root.wifiSelectedSSID !== "" && !root.wifiBusy; onClicked: root.connectSelectedWifi() }
                }
                Item {
                    x: 0; y: 242; width: parent.width; height: 108
                    visible: root.adminPageUrl() !== ""
                    Rectangle {
                        x: 0; y: 0; width: 108; height: 108; radius: 8; color: "#FFFFFF"
                        Image { anchors.fill: parent; anchors.margins: 4; source: root.adminQRCodeUrl(); fillMode: Image.PreserveAspectFit; smooth: false; cache: false; asynchronous: true }
                    }
                    Text { x: 122; y: 5; width: parent.width - 122; text: root.trUi("wifi.open_admin"); color: wifiPanel.wifiText; font.pixelSize: root.systemSize(17); font.family: wifiPanel.wifiFont; font.bold: true }
                    Text { x: 122; y: 34; width: parent.width - 122; text: root.trUi("wifi.scan_qr"); color: wifiPanel.wifiMuted; font.pixelSize: root.systemSize(12); font.family: wifiPanel.wifiFont; wrapMode: Text.WordWrap }
                    Text { x: 122; y: 67; width: parent.width - 122; text: root.adminPageUrl(); color: wifiPanel.wifiAccent; font.pixelSize: root.systemSize(11); font.family: wifiPanel.wifiFont; wrapMode: Text.WrapAnywhere }
                }

            }
        }

        Rectangle {
            id: playerViewLayer
            objectName: "player-view-layer"
            onVisibleChanged: if (visible) root.refreshRetroSkin()
            Loader {
                objectName: "retro-player-loader"
                anchors.fill: parent
                z: 500
                active: playerViewLayer.visible && !!root.retroSkin.installed && !root.playerQueueViewOpen
                        && !root.sendspinDisplayed
                // Properties are handed over at creation: the view reads the
                // player through them from its first frame on.
                function show() {
                    if (active) setSource("RetroPlayer.qml", {"app": root, "skin": root.retroSkin,
                                          "base": root.apiBase + "/api/retro-skin/files/"})
                    else source = ""
                }
                onActiveChanged: show()
                Component.onCompleted: show()
                onLoaded: item.skin = Qt.binding(function() { return root.retroSkin })
            }
            radius: root.visualCorner("player.surface", "topLeft", 0)
            topLeftRadius: root.visualCorner("player.surface", "topLeft", 0)
            topRightRadius: root.visualCorner("player.surface", "topRight", 0)
            bottomRightRadius: root.visualCorner("player.surface", "bottomRight", 0)
            bottomLeftRadius: root.visualCorner("player.surface", "bottomLeft", 0)
            border.width: root.visualBorderWidth("player.surface", 0)
            border.color: root.visualBorderColor("player.surface", "transparent")
            opacity: root.coverLaunchReveal ? 1 : 0
            Behavior on opacity {
                // The player must be fully hidden before the zoom begins;
                // animate only its reveal during the zoom-out phase.
                enabled: root.coverLaunchReveal
                NumberAnimation { duration: 240; easing.type: Easing.OutCubic }
            }
            // ROADMAP.md §15 (Phase 11 hardware-acceptance correction):
            // one common full-screen Player shell for every active
            // playback source -- local, Spotify and Radio (radio is
            // already just a single-item local queue, see internal/core's
            // "radio" command case) -- instead of local getting the full
            // Player while Spotify/Radio only got the small bottom bar.
            // Backend arbitration already keeps local and Spotify mutually
            // exclusive, so showing either "local has a queue" or
            // "Spotify is active" is enough; the content below reads
            // through the existing provider-neutral adapters
            // (currentDisplayTitle/-Subtitle/-CoverUrl/transportEnabled/
            // etc., already shared with the bottom mini bar) rather than
            // reading playerState directly, so it never needs its own
            // second copy of the local/Spotify branching.
            visible: root.playerLayerShown
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: statusBar.bottom
            anchors.bottom: parent.bottom
            color: root.visualStyle("player.surface").opacity !== undefined ?
                   root.visualFill(root.playerColor, "player.surface") : "transparent"
            z: 60

            // FINAL PLAYER UX POLISH round §9/§10: optional, OFF-by-
            // default atmospheric Player background using the current
            // cover artwork -- heavily darkened, low opacity, no blur
            // (Qt.GraphicalEffects/shader modules aren't imported in this
            // file; a shader-less overlay is the "measured safe" choice
            // for Pi 3 rather than an unverified blur). Async load, no
            // MouseArea so it never intercepts touch (§10), and a short
            // opacity fade keyed off Image.status rather than a real
            // crossfade -- cheap, and it still avoids a harsh flash and
            // never shows a stale previous cover (the Image simply swaps
            // source and re-fades once the new one is decoded). Hidden
            // entirely -- not just faded to 0 -- for the queue view and
            // whenever the setting is off or there is no cover, so it can
            // never look like a duplicated cover next to playerCoverBox.
            RetryCoverImage {
                id: playerArtworkBackdropImage
                visible: root.playerArtworkBackground && !root.playerQueueViewOpen
                         && !root.coverLaunchActive && !root.coverHandoffVisible
                         && !root.coverHandoffFading && source !== ""
                anchors.fill: parent
                requestedSource: root.currentCoverUrl()
                // Local-AI DEEP review (this round, §13B): cap the decode
                // target well below the panel's real pixel size -- this is
                // a heavily darkened backdrop, not the sharp cover, so a
                // cheap low-res decode is plenty and keeps memory/CPU cost
                // down on a Pi 3. sourceSize scales down, never up.
                sourceSize.width: 480
                fillMode: Image.PreserveAspectCrop
                asynchronous: true
                cache: true
                smooth: true
                // Dark style: clearly visible (image 50 %) but dimmed by the overlay below so text stays readable.
                readonly property real readyOpacity: root.playerArtworkBackdropLight ? 0.4 : 0.5
                opacity: status === Image.Ready ? readyOpacity : 0
                Behavior on opacity { NumberAnimation { duration: 260 } }
            }
            Rectangle {
                anchors.fill: parent
                color: root.playerArtworkBackdropLight ? "#FFFFFF" : "#000000"
                // Local-AI DEEP review (this round, §13B, confirmed): the
                // dark overlay used to have a fixed opacity independent of
                // the artwork Image's own fade-in, so it popped in
                // instantly while the artwork faded in separately --
                // tying it to the same readiness/opacity keeps both as one
                // smooth combined fade instead of two mismatched ones.
                visible: playerArtworkBackdropImage.visible
                opacity: playerArtworkBackdropImage.opacity > 0 ? (root.playerArtworkBackdropLight ? 0.10 : 0.4) : 0
                Behavior on opacity { NumberAnimation { duration: 260 } }
            }

            // ROADMAP.md §15.6/§7 (Phase 11 hardware-acceptance round 2):
            // exactly ONE Back button, in the shared statusBar context
            // row (root.contextBarBack -- its "player" branch already
            // implements this exact same queue-then-player logical-back
            // step). The Player view's own separate Back button/handler
            // that used to duplicate it here has been removed.
            // FINAL POLISH round §2 (coherent Player layout): the old
            // full-width title/subtitle/count banner above the cover was
            // removed -- root.contextBarTitle() in the shared statusBar
            // context row above already shows the identical title
            // (contextBarTitle's "player" branch literally returns
            // currentDisplayTitle()), so repeating it here was pure
            // duplication. Title/subtitle/seek now live in the header
            // column to the right of the cover instead, matching the
            // requested "cover left, title/artist/seek right" layout.

            Rectangle {
                id: playerCoverBox
                objectName: "player-cover-box"
                visible: !root.playerQueueViewOpen
                opacity: (root.coverLaunchActive ? 0 : 1) * root.visualValue("player.cover", "opacity", 1)
                // FINAL PLAYER UX POLISH round §3/§4: responsive cover
                // size, computed from the actual available viewport --
                // never a hardcoded constant. Phase 18 lets uiSize influence the
                // margins/minimum control-column budget so accessibility sizes
                // grow controls without overflowing the 800x480 canvas.
                // Square, sized to the smaller of: (a) whatever width is
                // left after the left/gap/right margins and the right
                // column's own minimum usable width (root.
                // playerRightColumnMinWidth, kept in sync with the
                // transport row's real total width below), and (b)
                // whatever height is left after the top margin. The
                // Classic-inspired seek bar now lives inside the right-hand
                // control column, so no separate bottom reservation is needed.
                // Full height down to the bottom margin, minus the visualizer
                // strip when one is shown (see playerCoverFillsHeight); the
                // control column keeps at least the transport row at its
                // minimum scale.
                property real maxWidthBudget: root.portraitLayout ? parent.width - root.playerSideMargin * 2 : parent.width - root.playerSideMargin * 3
                                              - (root.playerTransportNaturalWidth * root.playerTransportMinScale + 8)
                property real maxHeightBudget: root.portraitLayout ? Math.floor(parent.height * 0.47) : parent.height - root.playerSideMargin * 2
                                               - (root.playerCoverFillsHeight ? 0 : root.playerVisualizerReserve)
                property real side: Math.max(root.playerSize(160), Math.min(maxWidthBudget, maxHeightBudget))
                x: root.portraitLayout ? (parent.width - side) / 2 : root.playerSideMargin; y: root.playerSideMargin; width: side; height: side
                radius: root.playerCoverRadiusFactor * root.playerSize(18)
                topLeftRadius: root.visualCorner("player.cover", "topLeft", radius)
                topRightRadius: root.visualCorner("player.cover", "topRight", radius)
                bottomRightRadius: root.visualCorner("player.cover", "bottomRight", radius)
                bottomLeftRadius: root.visualCorner("player.cover", "bottomLeft", radius)
                color: root.storybookChrome ? "#FFFFFF" : (root.lcarsChrome ? root.backgroundColor : root.placeholderColor)
                property real frameBorderWidth: root.visualBorderWidth("player.cover", 0)
                property color frameBorderColor: root.visualBorderColor("player.cover", "transparent")
                clip: true
                // Rectangle.clip is rectangular, not a rounded clip. Use the
                // actual theme contour for all four artwork corners, including
                // community themes that only set playerCoverRadius.
                readonly property real maxCornerRadius: Math.min(side / 2,
                    Math.max(topLeftRadius, topRightRadius, bottomRightRadius, bottomLeftRadius))
                readonly property bool roundedMaskSupported: root.storybookCoverMaskAvailable
                    && GraphicsInfo.api !== GraphicsInfo.Software
                readonly property real preferredCoverInset: root.storybookChrome
                                         ? Math.max(root.playerSize(8), Math.round(radius * 0.30))
                                         : (root.lcarsChrome ? root.playerSize(5) : (root.glassChrome ? 5 : 0))
                // Older installations without the optional mask module must
                // still keep square artwork inside the rounded frame.
                property real coverInset: roundedMaskSupported ? preferredCoverInset
                    : Math.max(preferredCoverInset, Math.ceil(maxCornerRadius * (1 - Math.SQRT1_2)))
                RetryCoverImage { id: playerCover; fallbackSource: root.coverPlaceholderSource; anchors.fill: parent; anchors.margins: playerCoverBox.coverInset; requestedSource: root.currentCoverUrl(); fillMode: Image.PreserveAspectCrop; asynchronous: true; visible: status !== Image.Null && status !== Image.Error }
                SourceBadge {
                    z: 40
                    anchors.right: parent.right; anchors.bottom: parent.bottom
                    anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                    anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                    badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                    apiBase: root.apiBase
                    iconName: root.showSourceBadges ? root.currentSourceBadge() : ""
                    visible: root.showSourceBadges && iconName !== ""
                }


                Rectangle {
                    id: playerCoverAlphaMask
                    objectName: "player-cover-alpha-mask"
                    anchors.fill: playerCover
                    visible: false
                    color: "white"
                    antialiasing: true
                    topLeftRadius: Math.max(0, Math.min(playerCoverBox.side / 2, playerCoverBox.topLeftRadius) - playerCoverBox.coverInset)
                    topRightRadius: Math.max(0, Math.min(playerCoverBox.side / 2, playerCoverBox.topRightRadius) - playerCoverBox.coverInset)
                    bottomRightRadius: Math.max(0, Math.min(playerCoverBox.side / 2, playerCoverBox.bottomRightRadius) - playerCoverBox.coverInset)
                    bottomLeftRadius: Math.max(0, Math.min(playerCoverBox.side / 2, playerCoverBox.bottomLeftRadius) - playerCoverBox.coverInset)
                }
                Loader {
                    id: playerCoverCornerMask
                    objectName: "player-cover-corner-mask"
                    anchors.fill: playerCover
                    z: 20
                    active: root.playerView && !root.playerQueueViewOpen && playerCoverBox.roundedMaskSupported
                        && playerCoverBox.maxCornerRadius > playerCoverBox.coverInset
                    visible: playerCover.visible
                    source: "StorybookCoverMask.qml"
                    onLoaded: { item.coverItem = playerCover; item.alphaMask = playerCoverAlphaMask }
                }

                Text { anchors.centerIn: parent; visible: playerCover.status === Image.Null || playerCover.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: Math.round(playerCoverBox.side * 0.27); font.family: root.uiFont }
                Rectangle {
                    visible: root.floatingChrome || playerCoverBox.frameBorderWidth > 0
                    anchors.fill: parent
                    radius: parent.radius
                    topLeftRadius: playerCoverBox.topLeftRadius
                    topRightRadius: playerCoverBox.topRightRadius
                    bottomRightRadius: playerCoverBox.bottomRightRadius
                    bottomLeftRadius: playerCoverBox.bottomLeftRadius
                    color: "transparent"
                    border.width: playerCoverBox.frameBorderWidth > 0 ? playerCoverBox.frameBorderWidth
                        : (root.storybookChrome ? 5 : (root.lcarsChrome ? 4 : 2))
                    border.color: playerCoverBox.frameBorderWidth > 0 ? playerCoverBox.frameBorderColor
                        : (root.storybookChrome ? "#FFFFFF" : (root.lcarsChrome ? root.accentColor : root.accent2Color))
                    opacity: playerCoverBox.frameBorderWidth > 0 || !root.floatingChrome || root.lcarsChrome || root.storybookChrome ? 1 : 0.9
                    z: 25
                }

                // §15.10/§15.7: long-press on the main Player cover is the
                // ONE documented exception to the ordinary cover
                // long-press-speaks rule -- it opens the queue/playlist
                // subview instead of TTS. §15.8 touch-point feedback dot.
                Rectangle {
                    x: playerCoverTouch.x + playerCoverTouch.mouseX - width / 2
                    y: playerCoverTouch.y + playerCoverTouch.mouseY - height / 2
                    width: 12 + 28 * Math.min(1, root.playerCoverHoldMs / 500)
                    height: width
                    radius: width / 2
                    color: root.accentColor
                    visible: playerCoverTouch.pressed
                    opacity: 0.6 * Math.min(1, root.playerCoverHoldMs / 500)
                }
                // ROOT CAUSE (Phase 11 hardware-acceptance round 2): this
                // MouseArea used to have `enabled: !root.showSpotifyBar`.
                // A disabled QtQuick MouseArea becomes transparent to
                // touch/mouse events -- it does NOT consume them, it lets
                // them fall through to whatever is underneath in z-order.
                // During Spotify playback that meant a long-press on the
                // Player cover silently passed through to whatever
                // element happened to be rendered at that screen position
                // behind this overlay (e.g. a Home card, or a stale
                // element from before the overlay opened), firing THAT
                // element's own unrelated long-press-to-speak handler --
                // exactly the "unrelated/stale TTS phrase" symptom.
                // Fix: this MouseArea now always stays enabled (so it
                // always captures/consumes the press, never leaking to
                // whatever is underneath) -- the "no fake Spotify queue"
                // rule is enforced by gating the ACTION inside
                // onPressAndHold instead of by disabling the MouseArea.
                // During Spotify playback the MouseArea must remain enabled
                // so the gesture is consumed here. The action itself opens
                // the overview; only trustworthy MuPiBox-started contexts
                // populate a multi-item Spotify title list.
                MouseArea {
                    id: playerCoverTouch
                    anchors.fill: parent
                    pressAndHoldInterval: 500
                    onPressed: { root.playerCoverHoldMs = 0; playerCoverHoldProgress.start() }
                    onReleased: { playerCoverHoldProgress.stop(); root.playerCoverHoldMs = 0 }
                    onCanceled: { playerCoverHoldProgress.stop(); root.playerCoverHoldMs = 0 }
                    onPressAndHold: {
                        playerCoverHoldProgress.stop()
                        root.playerCoverHoldMs = 0
                        // Player cover long-press NEVER speaks TTS. It opens
                        // the title-list/Now-Playing overview for every real
                        // track session except Radio. For Spotify, only a known
                        // MuPiBox-started album/playlist may populate a multi-
                        // item list; externally-started playback still opens
                        // the view but does not fabricate provider queue items.
                        root.openPlayerQueueFromCover()
                    }
                }
                Timer {
                    id: playerCoverHoldProgress
                    interval: 30; repeat: true
                    onTriggered: root.playerCoverHoldMs = Math.min(500, root.playerCoverHoldMs + interval)
                }
            }

            // Phase 14 §23.0a: optional provider-neutral visualization. All
            // real analysis data comes from the central PipeWire bus; this
            // component keeps a deterministic fallback for outputs that do not
            // traverse the box (e.g. a remote renderer controlled directly).
            PlayerVisualizer {
                id: playerVisualizer
                visible: !root.playerQueueViewOpen
                         && !root.karaokeViewOpen
                         && root.effectivePlayerVisualizerStyle() !== "off"
                         && height >= 24
                // Placement is user-selectable without changing the visual style.
                x: root.portraitLayout ? root.playerSideMargin : root.playerVisualizerPlacement === "full" ? root.playerSideMargin
                   : (root.playerVisualizerPlacement === "controls" ? playerHeaderColumn.x : playerCoverBox.x)
                // Below the controls where they reach past the cover (Big),
                // so a wide visualizer never runs under the volume buttons.
                y: Math.max(playerCoverBox.y + playerCoverBox.height + 6,
                            !root.portraitLayout && root.playerVisualizerPlacement !== "full" && root.playerVisualizerPlacement !== "controls" ? 0
                            : (playerLcarsControlPanel.visible ? playerLcarsControlPanel.y + playerLcarsControlPanel.height
                               : playerHeaderColumn.y + playerVolumeButtons.y + playerVolumeButtons.height + 6))
                width: root.portraitLayout || root.playerVisualizerPlacement === "full"
                       ? Math.max(0, parent.width - root.playerSideMargin * 2)
                       : (root.playerVisualizerPlacement === "controls" ? playerHeaderColumn.width : playerCoverBox.width)
                // Use the entire genuinely free lower strip. This increases
                // presence without taking a single pixel from cover/controls.
                height: Math.max(0, parent.height - y - 4)
                visualStyle: root.effectivePlayerVisualizerStyle()
                intensity: root.playerVisualizerIntensity
                playing: root.isCurrentlyPlaying()
                muted: root.currentVolumePercent() <= 0
                retroTheme: root.retroTheme
                primaryColor: root.accentColor
                secondaryColor: root.accent2Color
                edgeColor: root.playerEdgeColor
                analysis: root.audioAnalysis
            }

            // FINAL PLAYER POLISH round §2: this column to the right of
            // the cover now holds EVERYTHING interactive -- title,
            // subtitle, progress, transport, and volume -- instead of
            // just title/subtitle/progress with transport/volume
            // centered below the cover in a separate large empty area.
            // Height now spans the real available viewport (not just the
            // cover's own height), so there is room for the extra rows;
            // the area below the cover itself is deliberately left
            // mostly empty, per the owner's explicit direction. Long
            // titles (long Spotify track names) elide rather than
            // pushing/resizing anything else -- width is fixed to this
            // column, never derived from the text itself.
            Rectangle {
                id: playerLcarsControlPanel
                visible: root.floatingChrome && !root.playerQueueViewOpen
                x: root.portraitLayout ? playerHeaderColumn.x - 8 : playerCoverBox.x + playerCoverBox.width + root.playerSideMargin - 8
                y: playerHeaderColumn.y - 6
                width: parent.width - x - root.playerSideMargin + 8
                // Big: the controls reach below the cover; the panel follows.
                height: (root.portraitLayout ? playerVolumeButtons.y + playerVolumeButtons.height + root.playerSize(10) : Math.max(playerCoverBox.height, playerVolumeButtons.y + playerVolumeButtons.height + root.playerSize(10))) + 12
                radius: root.lcarsChrome ? 18 : 22
                color: root.storybookChrome ? "transparent" : (root.lcarsChrome ? "#05060A" : Qt.rgba(root.panelColor.r, root.panelColor.g, root.panelColor.b, 0.90))
                border.width: root.storybookChrome ? 0 : (root.lcarsChrome ? 2 : 1)
                border.color: root.storybookChrome ? "transparent" : (root.lcarsChrome ? root.accentColor : root.lineColor)
            }

            Item {
                id: playerHeaderColumn
                visible: !root.playerQueueViewOpen
                objectName: "player-header-column"
                x: root.portraitLayout ? root.playerSideMargin : playerCoverBox.x + playerCoverBox.width + root.playerSideMargin
                y: root.portraitLayout ? playerCoverBox.y + playerCoverBox.height + root.playerSideMargin : root.playerSideMargin
                width: parent.width - x - root.playerSideMargin
                height: root.portraitLayout ? Math.max(0, parent.height - y - root.playerSideMargin) : playerCoverBox.height

                Rectangle {
                    id: playerLcarsTitleBand
                    visible: root.lcarsChrome || root.glassChrome
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.top: parent.top
                    // Pulse: the information surface uses exactly the same
                    // outside geometry as the control-panel frame. The header
                    // column itself is inset by 8 px, so compensate that inset
                    // here instead of leaving the former 2 px mismatch visible.
                    anchors.leftMargin: root.glassChrome ? -8 : -6
                    anchors.rightMargin: root.glassChrome ? -8 : -6
                    anchors.topMargin: root.glassChrome ? -6 : -4
                    // On Pulse the information surface finishes exactly at the
                    // lower edge of the seek track. This makes the timeline the
                    // clean dividing edge between metadata and controls. Live/
                    // durationless playback keeps the compact title surface.
                    height: root.glassChrome && playerSeekBlock.visible
                            ? playerSeekBlock.y + playerSeekTrack.y + playerSeekTrack.height + root.playerSize(6)
                            : root.playerSize(62)
                    radius: 0
                    topLeftRadius: root.glassChrome ? root.playerSize(22) : root.playerSize(15)
                    topRightRadius: root.glassChrome ? root.playerSize(22) : root.playerSize(15)
                    bottomLeftRadius: 0
                    bottomRightRadius: 0
                    color: root.glassChrome ? root.cardColor : root.playerEdgeColor
                    border.width: root.glassChrome ? 1 : 0
                    border.color: root.lineColor
                    z: 0
                }

                // FINAL PLAYER UX POLISH round §1: CURRENT PLAYING ITEM,
                // strictly separate from the top ContextBar's CONTEXT
                // (root.currentContextLabel(), e.g. artist/series/station
                // name -- see contextBarTitle's "player" branch). Line 1
                // is the album/playlist/collection name and only shows up
                // when one genuinely exists (root.currentCollectionLabel()
                // already returns "" rather than inventing one -- see its
                // own doc comment); line 2 is always the current
                // track/title. The Classic-inspired seek/timeline now
                // sits directly below this metadata in the same right-hand
                // column instead of spanning the full bottom edge.
                Text {
                    id: playerHeaderCollection
                    visible: text !== "" && !root.storybookChrome
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.leftMargin: root.lcarsChrome ? 10 : (root.glassChrome ? 18 : 0)
                    anchors.rightMargin: root.lcarsChrome ? 10 : (root.glassChrome ? 14 : (root.storybookChrome ? 8 : 0))
                    anchors.top: parent.top
                    anchors.topMargin: root.floatingChrome ? 3 : 0
                    height: visible ? root.playerSize(22) : 0
                    text: root.currentCollectionLabel()
                    color: root.lcarsChrome ? root.accentTextColor : (root.storybookChrome ? root.statusMutedTextColor : root.mutedColor)
                    font.pixelSize: root.playerSize(15); font.family: root.uiFont
                    elide: Text.ElideRight
                }
                Text {
                    id: playerHeaderTitle
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.leftMargin: root.lcarsChrome ? 10 : (root.glassChrome ? 18 : 0)
                    anchors.rightMargin: root.lcarsChrome ? 10 : (root.glassChrome ? 14 : 0)
                    anchors.top: playerHeaderCollection.bottom
                    anchors.topMargin: root.floatingChrome ? 1 : 0
                    visible: !root.storybookChrome
                    height: visible ? root.playerSize(32) : 0
                    text: root.currentTrackLabel()
                    color: root.lcarsChrome ? root.accentTextColor : root.textColor
                    font.pixelSize: root.playerSize(23); font.family: root.uiFont; font.bold: true
                    elide: Text.ElideRight
                }
                // §15.10/§3: a track index/total only means something for
                // a real local queue -- Spotify does not expose one (see
                // Queue-view comment below), so this stays empty rather
                // than showing a fabricated position. Not shown at all
                // while a queue-less Radio stream is active either.
                Text {
                    visible: !root.storybookChrome && !root.showSpotifyBar && !root.isRadioActive() && (root.playerState.queue || []).length > 0
                    anchors.top: playerHeaderTitle.bottom
                    anchors.topMargin: root.lcarsChrome ? 10 : (root.glassChrome ? 8 : 4)
                    anchors.right: parent.right
                    text: String(Number(root.playerState.index || 0) + 1) + " / " + String((root.playerState.queue || []).length)
                    color: root.mutedColor; font.pixelSize: root.playerSize(12); font.family: root.uiFont
                }

                // Owner refinement 2026-09-27: Classic-inspired seek placement.
                // The timeline sits in the right-hand information/control column,
                // with the current/total time directly below it and a deliberately
                // large thumb so the current position is obvious on a 5-inch touch
                // display. For LCARS, rows without a collection label get the same visual
                // breathing room above the seek track as rows that do have one;
                // this prevents the orange title band from touching/overlapping
                // the progress bar. Radio/live streams remain durationless and hide it.
                Item {
                    id: playerSeekBlock
                    visible: !roundControlLoader.wanted && root.currentDurationSeconds() > 0
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.top: playerHeaderTitle.bottom
                    anchors.topMargin: root.playerSize(root.storybookChrome
                                                       ? 18
                                                       : (root.lcarsChrome
                                                          ? (playerHeaderCollection.visible ? 14 : 34)
                                                          : 16))
                    height: root.playerSize(46)

                    Rectangle {
                        id: playerSeekTrack
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: parent.top
                        anchors.topMargin: root.playerSize(6)
                        height: root.playerSize(8)
                        radius: root.radiusFactor * 4
                        color: root.playerProgressTrackColor
                        Rectangle {
                            height: parent.height
                            radius: parent.radius
                            color: root.playerProgressFillColor
                            width: root.progressPixels(parent.width)
                        }
                        Rectangle {
                            width: root.playerSize(22); height: width; radius: root.radiusFactor * width / 2
                            anchors.verticalCenter: parent.verticalCenter
                            x: Math.max(0, Math.min(parent.width - width,
                               root.progressPixels(parent.width) - width / 2))
                            color: root.playerProgressThumbColor
                            border.width: 2
                            border.color: root.playerColor
                        }
                        MouseArea {
                            anchors.fill: parent
                            anchors.margins: -root.playerSize(12)
                            enabled: root.seekEnabled()
                            onReleased: function(mouse) {
                                var localX = Math.max(0, Math.min(playerSeekTrack.width, mouse.x + root.playerSize(12)))
                                root.onSeekTapped(localX, playerSeekTrack.width)
                            }
                        }
                    }
                    Text {
                        anchors.left: parent.left; anchors.bottom: parent.bottom
                        text: root.formatTime(root.interpolatedPositionSeconds())
                        color: root.mutedColor; font.pixelSize: root.playerSize(13); font.family: root.uiFont
                    }
                    Text {
                        anchors.right: parent.right; anchors.bottom: parent.bottom
                        text: root.formatTime(root.currentDurationSeconds())
                        color: root.mutedColor; font.pixelSize: root.playerSize(13); font.family: root.uiFont
                    }
                }

                // FINAL PLAYER POLISH round §2 / FINAL PLAYER UX POLISH
                // round §3: transport is centered in the freed vertical
                // space below the title (no in-column progress row to
                // clear anymore). Same capability-gated Row as before
                // (previousNextSupported/seekStepSupported/
                // isCurrentlyPlaying); QtQuick's Row still skips invisible
                // children, so Radio/Spotify-without-seek still re-center
                // the remaining buttons for free -- satisfying §12's
                // "use the freed space elegantly" for Radio too.
                // The round control takes the place of the seek bar and
                // both button rows, if it is switched on and fits.
                Loader {
                    id: roundControlLoader
                    objectName: "round-control-loader"
                    readonly property real dialTop: playerHeaderTitle.y + playerHeaderTitle.height + root.playerSize(4)
                    readonly property bool wanted: !!root.extras.round_control && !root.sendspinDisplayed
                        && !root.retroSkin.installed && Math.min(parent.width, parent.height - dialTop - 26) >= 200
                    y: dialTop
                    width: parent.width
                    height: Math.max(0, parent.height - dialTop)
                    active: false
                    function show() {
                        if (wanted) {
                            setSource("RoundControl.qml", {"app": root, "design": root.extras.round_control})
                            active = true
                        } else {
                            active = false
                            source = ""
                        }
                    }
                    onWantedChanged: show()
                    Component.onCompleted: show()
                    onLoaded: item.design = Qt.binding(function() { return root.extras.round_control || "classic" })
                }

                Row {
                    id: playerTransportRow
                    visible: !roundControlLoader.wanted
                    objectName: "player-transport-row"
                    anchors.horizontalCenter: parent.horizontalCenter
                    // Big: the centered row would cover the seek bar's
                    // times, so it follows the seek bar (or the title). A y
                    // binding, not anchors: switching between top and
                    // verticalCenter anchors at runtime (changing the UI size)
                    // kept the row too low and the volume row slid over it.
                    y: (root.portraitLayout || root.xlargeUI)
                       ? (playerSeekBlock.visible ? playerSeekBlock.y + playerSeekBlock.height : playerHeaderTitle.y + playerHeaderTitle.height) + root.playerSize(4)
                       : (parent.height - height) / 2 + (root.uiSize === "normal" ? root.playerSize(18) : 24)
                    spacing: Math.round(root.playerTransportSpacing * root.playerTransportScale)

                    Rectangle {
                        visible: root.previousNextSupported()
                        width: root.transportSize(68); height: width; radius: root.lcarsChrome ? root.transportSize(14) : (root.storybookChrome ? width / 2 : (root.glassChrome ? root.transportSize(18) : root.radiusFactor * width / 2))
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((transportPreviousTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", root.storybookChrome ? 2 : 0)
                        border.color: root.visualBorderColor("player.transport", root.storybookChrome ? "#E9FBFF" : "transparent")
                        Rectangle {
                            visible: root.storybookChrome
                            anchors.left: parent.left; anchors.right: parent.right
                            anchors.top: parent.top; anchors.bottom: parent.bottom
                            anchors.topMargin: root.transportSize(5); anchors.bottomMargin: -root.transportSize(5)
                            radius: parent.radius; color: "#0E5369"; opacity: 0.34; z: -1
                        }
                        opacity: root.transportEnabled() ? 1 : 0.4
                        ThemeActionIcon {
                            anchors.centerIn: parent
                            width: root.storybookChrome ? parent.width * 0.72 : parent.width
                            height: root.storybookChrome ? parent.height * 0.72 : parent.height
                            ink: root.playerControlTextColor
                            iconKind: "previous"
                            customSource: root.themeIconURL("player." + iconKind)
                            opacity: root.visualValue("icons", "opacity", 1)
                            onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                        }
                        MouseArea { id: transportPreviousTouch; anchors.fill: parent; enabled: root.transportEnabled(); onClicked: root.onPreviousTapped() }
                    }
                    Rectangle {
                        visible: root.seekStepButtonsVisible && root.seekStepSupported()
                        width: root.transportSize(68); height: width; radius: root.lcarsChrome ? root.transportSize(14) : (root.storybookChrome ? width / 2 : (root.glassChrome ? root.transportSize(18) : root.radiusFactor * width / 2))
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((transportBackStepTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", root.storybookChrome ? 2 : 0)
                        border.color: root.visualBorderColor("player.transport", root.storybookChrome ? "#E9FBFF" : "transparent")
                        Rectangle {
                            visible: root.storybookChrome
                            anchors.left: parent.left; anchors.right: parent.right
                            anchors.top: parent.top; anchors.bottom: parent.bottom
                            anchors.topMargin: root.transportSize(5); anchors.bottomMargin: -root.transportSize(5)
                            radius: parent.radius; color: "#0E5369"; opacity: 0.34; z: -1
                        }
                        opacity: root.transportEnabled() ? 1 : 0.4
                        Text { anchors.centerIn: parent; text: "−" + root.seekStepSeconds; color: root.playerControlTextColor; font.pixelSize: root.transportSize(18); font.family: root.uiFont; font.bold: true }
                        MouseArea { id: transportBackStepTouch; anchors.fill: parent; enabled: root.transportEnabled(); onClicked: root.onSeekStepTapped(-root.seekStepSeconds) }
                    }
                    // §6: the Play/Pause button gets a restrained, static
                    // (non-pulsing) accent glow while playing, gone the
                    // instant it's paused. Two stacked low-opacity accent
                    // rings behind the button instead of a real blur --
                    // no GraphicalEffects/shader module is imported here
                    // (kept import list minimal per project convention),
                    // and plain Rectangles are effectively free to render
                    // even on a Pi 3, unlike a per-frame blur. The Item
                    // wrapper keeps the Row's layout math (still exactly
                    // 84x84) unaffected by the glow's visual overflow.
                    Item {
                        width: root.transportSize(84); height: width
                        Rectangle {
                            anchors.centerIn: parent; width: root.transportSize(112); height: width; radius: width / 2
                            color: "transparent"; border.width: root.transportSize(14); border.color: root.accentColor
                            opacity: (root.isCurrentlyPlaying() && !root.retroTheme && !root.lcarsChrome) ? (root.glassChrome ? 0.14 : 0.10) : 0
                            Behavior on opacity { NumberAnimation { duration: 220 } }
                        }
                        Rectangle {
                            anchors.centerIn: parent; width: root.transportSize(96); height: width; radius: width / 2
                            color: "transparent"; border.width: root.transportSize(8); border.color: root.accentColor
                            opacity: (root.isCurrentlyPlaying() && !root.retroTheme && !root.lcarsChrome) ? (root.glassChrome ? 0.22 : 0.16) : 0
                            Behavior on opacity { NumberAnimation { duration: 220 } }
                        }
                        Rectangle {
                            anchors.centerIn: parent
                            width: root.transportSize(84); height: width; radius: root.lcarsChrome ? root.transportSize(14) : (root.storybookChrome ? width / 2 : (root.glassChrome ? root.transportSize(22) : root.radiusFactor * width / 2))
                            topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                            topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                            bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                            bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                            color: root.visualFill((transportToggleTouch.pressed ? root.playerMainPressedColor : root.playerMainColor), "player.transport")
                            border.width: root.visualBorderWidth("player.transport", root.storybookChrome ? 2 : 0)
                            border.color: root.visualBorderColor("player.transport", root.storybookChrome ? "#FFE49B" : "transparent")
                            Rectangle {
                                visible: root.storybookChrome
                                anchors.left: parent.left; anchors.right: parent.right
                                anchors.top: parent.top; anchors.bottom: parent.bottom
                                anchors.topMargin: root.transportSize(7); anchors.bottomMargin: -root.transportSize(7)
                                radius: parent.radius; color: "#C88413"; opacity: 0.58; z: -1
                            }
                            opacity: root.transportEnabled() ? 1 : 0.4
                            ThemeActionIcon {
                                anchors.fill: parent
                                property bool playing: root.isCurrentlyPlaying()
                                ink: root.playerMainTextColor
                                iconKind: playing ? "pause" : "play"
                                customSource: root.themeIconURL("player." + iconKind)
                                opacity: root.visualValue("icons", "opacity", 1)
                                onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                            }
                            MouseArea { id: transportToggleTouch; anchors.fill: parent; enabled: root.transportEnabled(); onClicked: root.onToggleTapped() }
                        }
                    }
                    Rectangle {
                        visible: root.seekStepButtonsVisible && root.seekStepSupported()
                        width: root.transportSize(68); height: width; radius: root.lcarsChrome ? root.transportSize(14) : (root.storybookChrome ? width / 2 : (root.glassChrome ? root.transportSize(18) : root.radiusFactor * width / 2))
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((transportForwardStepTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", root.storybookChrome ? 2 : 0)
                        border.color: root.visualBorderColor("player.transport", root.storybookChrome ? "#E9FBFF" : "transparent")
                        Rectangle {
                            visible: root.storybookChrome
                            anchors.left: parent.left; anchors.right: parent.right
                            anchors.top: parent.top; anchors.bottom: parent.bottom
                            anchors.topMargin: root.transportSize(5); anchors.bottomMargin: -root.transportSize(5)
                            radius: parent.radius; color: "#0E5369"; opacity: 0.34; z: -1
                        }
                        opacity: root.transportEnabled() ? 1 : 0.4
                        Text { anchors.centerIn: parent; text: "+" + root.seekStepSeconds; color: root.playerControlTextColor; font.pixelSize: root.transportSize(18); font.family: root.uiFont; font.bold: true }
                        MouseArea {
                            id: transportForwardStepTouch
                            anchors.fill: parent
                            enabled: root.transportEnabled()
                            onClicked: root.onSeekStepTapped(root.seekStepSeconds)
                            onPressAndHold: root.holdFast(true)
                            onReleased: root.holdFast(false)
                            onCanceled: root.holdFast(false)
                        }
                    }
                    Rectangle {
                        visible: root.previousNextSupported()
                        width: root.transportSize(68); height: width; radius: root.lcarsChrome ? root.transportSize(14) : (root.storybookChrome ? width / 2 : (root.glassChrome ? root.transportSize(18) : root.radiusFactor * width / 2))
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((transportNextTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", root.storybookChrome ? 2 : 0)
                        border.color: root.visualBorderColor("player.transport", root.storybookChrome ? "#E9FBFF" : "transparent")
                        Rectangle {
                            visible: root.storybookChrome
                            anchors.left: parent.left; anchors.right: parent.right
                            anchors.top: parent.top; anchors.bottom: parent.bottom
                            anchors.topMargin: root.transportSize(5); anchors.bottomMargin: -root.transportSize(5)
                            radius: parent.radius; color: "#0E5369"; opacity: 0.34; z: -1
                        }
                        opacity: root.transportEnabled() ? 1 : 0.4
                        ThemeActionIcon {
                            anchors.centerIn: parent
                            width: root.storybookChrome ? parent.width * 0.72 : parent.width
                            height: root.storybookChrome ? parent.height * 0.72 : parent.height
                            ink: root.playerControlTextColor
                            iconKind: "next"
                            customSource: root.themeIconURL("player." + iconKind)
                            opacity: root.visualValue("icons", "opacity", 1)
                            onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                        }
                        MouseArea { id: transportNextTouch; anchors.fill: parent; enabled: root.transportEnabled(); onClicked: root.onNextTapped() }
                    }
                }

                // Owner refinement 2026-09-27: volume follows the Classic
                // player interaction model. Large decrement/increment buttons
                // replace the fine-grained slider; each tap moves by 10 % of
                // the provider's supported range and clamps at 0/max.
                Row {
                    id: playerVolumeButtons
                    visible: !roundControlLoader.wanted
                    objectName: "player-volume-buttons"
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.top: playerTransportRow.bottom
                    anchors.topMargin: root.playerSize(12)
                    height: root.playerSize(58)
                    spacing: root.playerSize(14)

                    PlayModeButton {
                        objectName: "player-shuffle"
                        visible: root.playModesSupported()
                        enabled: root.transportEnabled()
                        width: root.playerSize(58)
                        glyph: "\u21c4"
                        active: !!root.playModeState().shuffle
                        textColor: root.playerControlTextColor; idleColor: root.playerControlColor; activeColor: root.accentColor
                        onTapped: root.playModeCommand({"action": "shuffle", "value": active ? 0 : 1})
                    }

                    Rectangle {
                        width: root.playerSize(58); height: width; radius: root.lcarsChrome ? root.playerSize(12) : (root.storybookChrome ? width / 2 : (root.glassChrome ? root.playerSize(16) : root.radiusFactor * width / 2))
                        color: volumeDownTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        border.width: root.storybookChrome ? 2 : 0
                        border.color: root.storybookChrome ? "#E9FBFF" : "transparent"
                        Rectangle {
                            visible: root.storybookChrome
                            anchors.left: parent.left; anchors.right: parent.right
                            anchors.top: parent.top; anchors.bottom: parent.bottom
                            anchors.topMargin: root.playerSize(5); anchors.bottomMargin: -root.playerSize(5)
                            radius: parent.radius; color: "#0E5369"; opacity: 0.34; z: -1
                        }
                        // Center the sole glyph on the touch target. The current
                        // volume is already displayed in the status bar.
                        Text {
                            anchors.centerIn: parent
                            text: "−"; color: root.playerControlTextColor; font.pixelSize: root.playerSize(22); font.family: root.uiFont; font.bold: true
                        }
                        MouseArea { id: volumeDownTouch; anchors.fill: parent; onClicked: root.onVolumeStepTapped(-1) }
                    }
                    Item {
                        // Keep volume +/- in their established positions. When
                        // synchronized lyrics are available, the former spacer
                        // becomes the Karaoke entry point without widening or
                        // reflowing the controls row.
                        width: root.playerSize(70); height: root.playerSize(58)
                        Rectangle {
                            id: karaokeOpenButton
                            visible: root.karaokeEnabled && root.karaokeLyrics && root.karaokeLyrics.available
                            anchors.centerIn: parent
                            width: root.playerSize(44); height: width
                            radius: root.radiusFactor * width / 2
                            color: karaokeOpenTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                            opacity: karaokeOpenTouch.pressed ? 1.0 : 0.82
                            ThemeActionIcon {
                                anchors.fill: parent
                                ink: root.storybookChrome ? root.playerControlTextColor : (karaokeOpenTouch.pressed ? root.textColor : root.mutedColor)
                                iconKind: "microphone"
                                customSource: root.themeIconURL("player." + iconKind)
                                opacity: root.visualValue("icons", "opacity", 1)
                                onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                            }
                            MouseArea {
                                id: karaokeOpenTouch
                                anchors.fill: parent
                                onClicked: root.openKaraoke()
                            }
                        }
                    }
                    Rectangle {
                        width: root.playerSize(58); height: width; radius: root.lcarsChrome ? root.playerSize(12) : (root.storybookChrome ? width / 2 : (root.glassChrome ? root.playerSize(16) : root.radiusFactor * width / 2))
                        color: volumeUpTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        border.width: root.storybookChrome ? 2 : 0
                        border.color: root.storybookChrome ? "#E9FBFF" : "transparent"
                        Rectangle {
                            visible: root.storybookChrome
                            anchors.left: parent.left; anchors.right: parent.right
                            anchors.top: parent.top; anchors.bottom: parent.bottom
                            anchors.topMargin: root.playerSize(5); anchors.bottomMargin: -root.playerSize(5)
                            radius: parent.radius; color: "#0E5369"; opacity: 0.34; z: -1
                        }
                        Text {
                            anchors.centerIn: parent
                            text: "+"; color: root.playerControlTextColor; font.pixelSize: root.playerSize(20); font.family: root.uiFont; font.bold: true
                        }
                        MouseArea { id: volumeUpTouch; anchors.fill: parent; onClicked: root.onVolumeStepTapped(1) }
                    }
                    PlayModeButton {
                        objectName: "player-repeat"
                        visible: root.playModesSupported()
                        enabled: root.transportEnabled()
                        width: root.playerSize(58)
                        readonly property string mode: root.playModeState().repeat || "off"
                        glyph: mode === "one" ? "\u21bb1" : "\u21bb"
                        active: mode !== "off"
                        textColor: root.playerControlTextColor; idleColor: root.playerControlColor; activeColor: root.accentColor
                        onTapped: root.playModeCommand({"action": "repeat", "mode": mode === "off" ? "all" : (mode === "all" ? "one" : "off")})
                    }
                }
            }

            // Phase 14 §23.1: cover-long-press opens the Classic-inspired
            // title-list layout: artwork/current metadata form the left anchor,
            // the scrollable queue uses the right side, and Player controls stay
            // reachable in the footer below that list.
            Item {
                id: queueOverviewHeader
                visible: root.playerQueueViewOpen && !root.portraitLayout
                x: root.playerSize(24); y: root.playerSize(12); width: root.playerSize(170); height: parent.height - root.playerSize(24)

                Rectangle {
                    id: queueOverviewCoverBox
                    x: 0; y: 0; width: root.playerSize(160); height: width
                    radius: root.radiusFactor * 16
                    color: root.placeholderColor
                    clip: true
                    RetryCoverImage {
                        id: queueOverviewCoverImage
                        fallbackSource: root.coverPlaceholderSource
                        anchors.fill: parent
                        requestedSource: root.currentCoverUrl()
                        fillMode: Image.PreserveAspectCrop
                        asynchronous: true
                        // UI-002: never leave a failed-to-load cover as an
                        // empty area -- fall back to the placeholder.
                        // Qt-6.8 url-compare round: status, not source !== "",
                        // is the only reliable signal -- see tst_urlcompare.qml.
                        visible: status !== Image.Null && status !== Image.Error
                    }
                    SourceBadge {
                        z: 40
                        anchors.right: parent.right; anchors.bottom: parent.bottom
                        anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                        anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                        badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                        apiBase: root.apiBase
                        iconName: root.showSourceBadges ? root.currentSourceBadge() : ""
                        visible: root.showSourceBadges && iconName !== ""
                    }

                    Text {
                        anchors.centerIn: parent
                        visible: queueOverviewCoverImage.status === Image.Null || queueOverviewCoverImage.status === Image.Error
                        text: "♫"
                        color: root.accentColor
                        font.pixelSize: root.playerSize(42)
                        font.family: root.uiFont
                    }
                }

                Text {
                    id: queueOverviewTrack
                    x: 0; y: root.playerSize(174); width: root.playerSize(160); height: root.playerSize(44)
                    text: root.currentTrackLabel()
                    color: root.textColor
                    font.pixelSize: root.playerSize(18)
                    font.family: root.uiFont
                    font.bold: true
                    wrapMode: Text.Wrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                }
                Text {
                    id: queueOverviewCollection
                    visible: text !== ""
                    x: 0; y: queueOverviewTrack.y + queueOverviewTrack.height + 6
                    width: root.playerSize(160); height: root.playerSize(38)
                    text: root.currentCollectionLabel()
                    color: root.mutedColor
                    font.pixelSize: root.playerSize(13)
                    font.family: root.uiFont
                    wrapMode: Text.Wrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                }
                Text {
                    id: queueOverviewContext
                    x: 0
                    y: queueOverviewCollection.visible
                       ? queueOverviewCollection.y + queueOverviewCollection.height + 4
                       : queueOverviewTrack.y + queueOverviewTrack.height + 8
                    width: root.playerSize(160); height: root.playerSize(36)
                    text: root.currentContextLabel()
                    color: root.mutedColor
                    font.pixelSize: root.playerSize(12)
                    font.family: root.uiFont
                    wrapMode: Text.Wrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                }
                Text {
                    x: 0; anchors.bottom: parent.bottom; width: root.playerSize(160); height: root.playerSize(20)
                    text: root.currentDisplayStatusLine()
                    color: root.mutedColor
                    font.pixelSize: root.playerSize(12)
                    font.family: root.uiFont
                    elide: Text.ElideRight
                }
            }

            // §15.10 Queue view: virtualized (matches the Phase 10
            // ListView/cacheBuffer approach), shows the actually active
            // local-media queue, highlights the current item, tap jumps
            // directly to that track via the existing "resume" command
            // (internal/core.Controller already supports folder_id +
            // item_index -- see Command.ItemIndex). A known MuPiBox-started
            // Spotify album/playlist may supply its real title sequence via the
            // provider-neutral model below; arbitrary Spotify provider queues are
            // never fabricated. A single-track radio "queue" has nothing useful
            // to browse and therefore keeps the established long-press no-op.
            //
            // Owner refinement 2026-09-27: the queue follows the Classic
            // reference more closely -- artwork/current metadata form a calm
            // left column, the title list occupies the large right-hand area,
            // and the Player controls remain reachable in a footer below it.
            Rectangle {
                visible: root.playerQueueViewOpen
                x: root.portraitLayout ? root.playerSize(24) : root.playerSize(214); y: root.playerSize(12); width: parent.width - x - root.playerSize(24); height: Math.max(root.playerSize(150), parent.height - root.playerSize(136))
                radius: root.radiusFactor * root.playerSize(14)
                color: "transparent"
                border.color: "transparent"
                clip: true

                Text {
                    id: spotifyPartialQueueNotice
                    visible: root.showSpotifyBar
                             && root.spotifyActiveContentType === "playlist"
                             && !root.spotifyQueueComplete && root.spotifyQueueItems.length > 0
                    text: root.spotifyQueueIncompleteReason === "spotify_restricted"
                        ? root.trUi("spotify.track_limit")
                        : root.trUi("spotify.partial_tracklist")
                    anchors.top: parent.top
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.leftMargin: root.playerSize(9)
                    anchors.rightMargin: root.playerSize(13)
                    height: root.playerSize(38)
                    font.pixelSize: root.playerSize(12)
                    font.family: root.uiFont
                    color: root.mutedColor
                    wrapMode: Text.Wrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                }

                ListView {
                    id: playerQueueListView
                    objectName: "player-queue-list"
                    anchors.fill: parent
                    anchors.margins: root.playerSize(4)
                    anchors.topMargin: spotifyPartialQueueNotice.visible ? root.playerSize(40) : root.playerSize(4)
                    anchors.rightMargin: root.playerSize(18)
                    clip: true
                    // §4: provider-neutral title-list model -- the local
                    // queue as before, or (only while a known MuPiBox-
                    // started Spotify album/playlist context exists) that
                    // context's track list. Never Spotify's own arbitrary
                    // provider queue.
                    model: root.showSpotifyBar ? root.spotifyQueueItems : (root.playerState.queue || [])
                    cacheBuffer: root.playerSize(400)
                    ScrollBar.vertical: ScrollBar {
                        policy: playerQueueListView.contentHeight > playerQueueListView.height ? ScrollBar.AlwaysOn : ScrollBar.AlwaysOff
                        width: root.playerSize(26)
                        contentItem: Rectangle {
                            implicitWidth: root.playerSize(9)
                            radius: root.playerSize(4)
                            color: root.accentColor
                            opacity: parent.pressed ? 0.95 : 0.65
                        }
                        background: Rectangle { implicitWidth: root.playerSize(9); radius: root.playerSize(4); color: root.textColor; opacity: 0.08 }
                    }

                    delegate: Rectangle {
                        id: queueRowCard
                        // Reserve the full scrollbar touch zone plus a small
                        // visual gap so title cards never run into the slider.
                        width: ListView.view ? ListView.view.width - root.playerSize(40) : 0
                        height: root.playerSize(56)
                        radius: root.radiusFactor * root.playerSize(8)
                        // §4: current-item highlight -- by queue index for
                        // local (matches root.playerState.index exactly),
                        // by track URI for the known Spotify context
                        // (there is no meaningful "index" to compare
                        // against spotifyState's own report).
                        property bool isCurrent: root.showSpotifyBar
                            ? !!(root.spotifyActive && modelData.provider_uri && spotifyState.track && modelData.provider_uri === spotifyState.track.uri)
                            : (index === Number(root.playerState.index || -1))
                        property bool knownUnplayable: root.showSpotifyBar && modelData.is_playable === false
                        property string rowTitle: root.showSpotifyBar ? (modelData.name || root.trUi("media.untitled")) : (modelData.title || root.trUi("media.untitled"))
                        property var favoriteMedia: {
                            if (root.showSpotifyBar) {
                                var uri=String(modelData.provider_uri || modelData.uri || "")
                                if (uri.indexOf("spotify:track:")!==0) return null
                                return {id:uri.substring("spotify:track:".length),kind:"spotify-track",
                                    title:queueRowCard.rowTitle,cover:modelData.cover||"",
                                    provider:"spotify",playback_target:{provider:"spotify",type:"spotify-track",
                                        id:uri.substring("spotify:track:".length),uri:uri,restart:true}}
                            }
                            var folder=String(root.playerState.folder_id||"")
                            if (!folder) return null
                            return {id:folder+"#"+String(index),kind:"local-track",
                                title:queueRowCard.rowTitle,cover:root.playerState.cover||"",
                                provider:"local-library",playback_target:{provider:"local-library",
                                    type:"local-track",id:folder,item_index:index,track_id:modelData.id||"",restart:true}}
                        }
                        color: isCurrent ? root.playerQueueActiveColor : root.playerQueueCardColor
                        border.width: isCurrent ? 2 : 1
                        border.color: isCurrent ? root.playerQueueActiveColor : root.lineColor

                        Text {
                            x: root.playerSize(12)
                            anchors.verticalCenter: parent.verticalCenter
                            text: (index + 1) + ". " + queueRowCard.rowTitle + (queueRowCard.knownUnplayable ? root.trUi("player.track_unavailable") : "")
                            color: queueRowCard.knownUnplayable ? root.mutedColor : (queueRowCard.isCurrent ? root.playerQueueActiveTextColor : root.textColor)
                            font.pixelSize: root.playerSize(15)
                            font.bold: queueRowCard.isCurrent
                            font.family: root.uiFont
                            width: parent.width - root.playerSize(70)
                            elide: Text.ElideRight
                        }

                        // Favorite each Spotify song or a single local track
                        // independently of the surrounding album/queue.
                        FavoriteHeart {
                            anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
                            anchors.rightMargin: 3
                            visible: !queueRowCard.knownUnplayable && root.canFavorite(queueRowCard.favoriteMedia)
                            saved: root.isFavorite(queueRowCard.favoriteMedia)
                            onToggleRequested: root.toggleFavorite(queueRowCard.favoriteMedia)
                        }

                        // §15.8 touch-point feedback dot.
                        Rectangle {
                            x: queueTitleTouch.x + queueTitleTouch.mouseX - width / 2
                            y: queueTitleTouch.y + queueTitleTouch.mouseY - height / 2
                            width: root.playerSize(10) + root.playerSize(24) * Math.min(1, queueTitleHoldMs / 500)
                            height: width
                            radius: width / 2
                            color: root.accentColor
                            visible: queueTitleTouch.pressed
                            opacity: 0.6 * Math.min(1, queueTitleHoldMs / 500)
                        }
                        property int queueTitleHoldMs: 0
                        Timer {
                            interval: 30; running: queueTitleTouch.pressed; repeat: true
                            onTriggered: queueTitleHoldMs = Math.min(500, queueTitleHoldMs + interval)
                            onRunningChanged: if (!running) queueTitleHoldMs = 0
                        }

                        // §15.10/§15.7: short tap jumps to/plays that
                        // queue item (a Flickable-captured drag never
                        // reaches onClicked, so scrolling the list can't
                        // accidentally trigger a jump); long press speaks
                        // the visible title via the same TTS path every
                        // other card uses, and suppresses the jump
                        // afterward.
                        MouseArea {
                            id: queueTitleTouch
                            anchors.fill: parent
                            property bool longPressFired: false
                            pressAndHoldInterval: 500
                            enabled: !queueRowCard.isCurrent || root.ttsEnabled
                            onPressed: longPressFired = false
                            onPressAndHold: {
                                longPressFired = true
                                if (root.ttsEnabled && !root.pending) {
                                    if (root.showSpotifyBar)
                                        root.speakText(modelData.speech_source_type || "spotify-browse-track", modelData.speech_source_ref || modelData.provider_id || "", queueRowCard.rowTitle)
                                    else
                                        root.speakText("queue-item", String(index), queueRowCard.rowTitle)
                                }
                            }
                            onClicked: {
                                if (longPressFired) return
                                if (queueRowCard.knownUnplayable) {
                                    root.showMessage(root.trUi("spotify.track_blocked"))
                                    return
                                }
                                if (queueRowCard.isCurrent) return
                                if (root.showSpotifyBar) {
                                    var contextURI = "spotify:" + root.spotifyActiveContentType + ":" + root.spotifyActiveContentId
                                    root.spotifyCommand({"action": "play", "uri": contextURI, "skip_to_uri": modelData.provider_uri || ""})
                                } else {
                                    root.command({"action": "resume", "folder_id": root.playerState.folder_id, "item_index": index, "track_id": modelData.id || ""})
                                }
                            }
                        }
                    }

                    Text {
                        visible: root.showSpotifyBar && root.spotifyQueueLoading
                        anchors.centerIn: parent
                        text: root.trUi("common.loading")
                        color: root.mutedColor
                        font.pixelSize: root.playerSize(14)
                        font.family: root.uiFont
                    }
                    Text {
                        visible: root.showSpotifyBar
                            ? (!root.spotifyQueueLoading && root.spotifyQueueItems.length === 0)
                            : (root.playerState.queue || []).length === 0
                        anchors.centerIn: parent
                        width: Math.max(0, parent.width - root.playerSize(48))
                        horizontalAlignment: Text.AlignHCenter
                        wrapMode: Text.Wrap
                        text: root.showSpotifyBar && root.spotifyActiveContentType === ""
                            ? root.trUi("player.no_external_tracklist")
                            : (root.showSpotifyBar && root.spotifyQueueError ? root.spotifyQueueError : root.trUi("player.no_tracklist"))
                        color: root.mutedColor
                        font.pixelSize: root.playerSize(14)
                        font.family: root.uiFont
                    }
                }
            }

            // Queue footer: same Player session, not a Mini Player. The
            // Classic-inspired title list stays visible above while the
            // essential transport, seek and volume actions remain reachable.
            Item {
                visible: root.playerQueueViewOpen
                x: root.portraitLayout ? root.playerSize(24) : root.playerSize(214)
                anchors.bottom: parent.bottom
                anchors.bottomMargin: root.playerSize(10)
                width: parent.width - x - root.playerSize(24)
                height: root.playerSize(112)

                Item {
                    visible: root.currentDurationSeconds() > 0
                    x: 0; y: 0; width: parent.width; height: root.playerSize(32)
                    Text {
                        anchors.left: parent.left; anchors.verticalCenter: parent.verticalCenter
                        text: root.formatTime(root.interpolatedPositionSeconds())
                        color: root.mutedColor; font.pixelSize: root.playerSize(11); font.family: root.uiFont
                    }
                    Text {
                        anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
                        text: root.formatTime(root.currentDurationSeconds())
                        color: root.mutedColor; font.pixelSize: root.playerSize(11); font.family: root.uiFont
                    }
                    Rectangle {
                        id: queueSeekTrack
                        anchors.left: parent.left; anchors.leftMargin: root.playerSize(40)
                        anchors.right: parent.right; anchors.rightMargin: root.playerSize(40)
                        anchors.verticalCenter: parent.verticalCenter
                        height: root.playerSize(8); radius: root.radiusFactor * root.playerSize(4)
                        color: root.playerProgressTrackColor
                        Rectangle {
                            height: parent.height; radius: parent.radius
                            color: root.playerProgressFillColor
                            width: root.progressPixels(parent.width)
                        }
                        Rectangle {
                            width: root.playerSize(18); height: width; radius: root.radiusFactor * width / 2
                            anchors.verticalCenter: parent.verticalCenter
                            x: Math.max(0, Math.min(parent.width - width,
                               root.progressPixels(parent.width) - width / 2))
                            color: root.playerProgressThumbColor
                            border.width: 2; border.color: root.playerColor
                        }
                        MouseArea {
                            anchors.fill: parent; anchors.margins: -root.playerSize(10)
                            enabled: root.seekEnabled()
                            onReleased: function(mouse) {
                                var localX = Math.max(0, Math.min(queueSeekTrack.width, mouse.x + root.playerSize(10)))
                                root.onSeekTapped(localX, queueSeekTrack.width)
                            }
                        }
                    }
                }

                Row {
                    id: queueTransportRow
                    anchors.horizontalCenter: parent.horizontalCenter
                    y: root.playerSize(40); height: root.playerSize(58); spacing: root.playerSize(8)

                    Rectangle {
                        visible: root.previousNextSupported()
                        width: root.playerSize(48); height: width; radius: root.radiusFactor * width / 2
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((queuePreviousTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", 0)
                        border.color: root.visualBorderColor("player.transport", "transparent")
                        ThemeActionIcon {
                            anchors.fill: parent; ink: root.textColor
                            iconKind: "previous"
                            customSource: root.themeIconURL("player." + iconKind)
                            opacity: root.visualValue("icons", "opacity", 1)
                            onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                        }
                        MouseArea { id: queuePreviousTouch; anchors.fill: parent; onClicked: root.onPreviousTapped() }
                    }
                    Rectangle {
                        visible: root.seekStepButtonsVisible && root.seekStepSupported()
                        width: root.playerSize(48); height: width; radius: root.radiusFactor * width / 2
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((queueBackStepTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", 0)
                        border.color: root.visualBorderColor("player.transport", "transparent")
                        Text { anchors.centerIn: parent; text: "−" + root.seekStepSeconds; color: root.playerControlTextColor; font.pixelSize: root.playerSize(13); font.family: root.uiFont; font.bold: true }
                        MouseArea { id: queueBackStepTouch; anchors.fill: parent; onClicked: root.onSeekStepTapped(-root.seekStepSeconds) }
                    }
                    Rectangle {
                        width: root.playerSize(58); height: width; radius: root.radiusFactor * width / 2
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((queueToggleTouch.pressed ? root.accentPressedColor : root.accentColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", 0)
                        border.color: root.visualBorderColor("player.transport", "transparent")
                        ThemeActionIcon {
                            anchors.fill: parent
                            property bool playing: root.isCurrentlyPlaying()
                            ink: root.accentTextColor
                            iconKind: playing ? "pause" : "play"
                            customSource: root.themeIconURL("player." + iconKind)
                            opacity: root.visualValue("icons", "opacity", 1)
                            onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                        }
                        MouseArea { id: queueToggleTouch; anchors.fill: parent; onClicked: root.onToggleTapped() }
                    }
                    Rectangle {
                        visible: root.seekStepButtonsVisible && root.seekStepSupported()
                        width: root.playerSize(48); height: width; radius: root.radiusFactor * width / 2
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((queueForwardStepTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", 0)
                        border.color: root.visualBorderColor("player.transport", "transparent")
                        Text { anchors.centerIn: parent; text: "+" + root.seekStepSeconds; color: root.playerControlTextColor; font.pixelSize: root.playerSize(13); font.family: root.uiFont; font.bold: true }
                        MouseArea { id: queueForwardStepTouch; anchors.fill: parent; onClicked: root.onSeekStepTapped(root.seekStepSeconds) }
                    }
                    Rectangle {
                        visible: root.previousNextSupported()
                        width: root.playerSize(48); height: width; radius: root.radiusFactor * width / 2
                        topLeftRadius: root.visualCorner("player.transport", "topLeft", radius)
                        topRightRadius: root.visualCorner("player.transport", "topRight", radius)
                        bottomRightRadius: root.visualCorner("player.transport", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("player.transport", "bottomLeft", radius)
                        color: root.visualFill((queueNextTouch.pressed ? root.playerControlPressedColor : root.playerControlColor), "player.transport")
                        border.width: root.visualBorderWidth("player.transport", 0)
                        border.color: root.visualBorderColor("player.transport", "transparent")
                        ThemeActionIcon {
                            anchors.fill: parent; ink: root.textColor
                            iconKind: "next"
                            customSource: root.themeIconURL("player." + iconKind)
                            opacity: root.visualValue("icons", "opacity", 1)
                            onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                        }
                        MouseArea { id: queueNextTouch; anchors.fill: parent; onClicked: root.onNextTapped() }
                    }
                    Item {
                        // Separate transport from volume without splitting the
                        // volume pair itself. Row spacing adds 8 px on each side,
                        // so this produces a clear but still compact group break.
                        width: root.playerSize(12); height: root.playerSize(48)
                    }
                    Rectangle {
                        width: root.playerSize(48); height: width; radius: root.radiusFactor * width / 2
                        color: queueVolumeDownTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        Text { anchors.centerIn: parent; text: "−"; color: root.playerControlTextColor; font.pixelSize: root.playerSize(22); font.bold: true }
                        MouseArea { id: queueVolumeDownTouch; anchors.fill: parent; onClicked: root.onVolumeStepTapped(-1) }
                    }
                    Rectangle {
                        width: root.playerSize(48); height: width; radius: root.radiusFactor * width / 2
                        color: queueVolumeUpTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                        Text { anchors.centerIn: parent; text: "+"; color: root.playerControlTextColor; font.pixelSize: root.playerSize(20); font.bold: true }
                        MouseArea { id: queueVolumeUpTouch; anchors.fill: parent; onClicked: root.onVolumeStepTapped(1) }
                    }
                }
            }

            // KARAOKE-001 fullscreen sing-along layer. It deliberately lives
            // inside playerViewLayer, whose top edge is already below the
            // global status bar. That keeps the existing clock/battery/audio
            // bar and its Back action intact while giving the remaining
            // display to lyrics.
            Rectangle {
                id: karaokeLayer
                visible: root.karaokeViewOpen && root.karaokeLyrics && root.karaokeLyrics.available
                anchors.fill: parent
                z: 250
                color: root.backgroundColor

                MouseArea {
                    anchors.fill: parent
                    z: 1
                    onClicked: {
                        root.karaokeControlsVisible = !root.karaokeControlsVisible
                        if (root.karaokeControlsVisible) karaokeControlsTimer.restart()
                        else karaokeControlsTimer.stop()
                    }
                }

                Text {
                    id: karaokePreviousLine
                    visible: root.karaokeShowPrevious && text !== ""
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.bottom: karaokeCurrentLine.top
                    anchors.bottomMargin: 24
                    width: parent.width - 96
                    text: {
                        var line = root.karaokeLineAt(-1)
                        return line ? String(line.text || "") : ""
                    }
                    color: root.mutedColor
                    opacity: 0.58
                    font.pixelSize: 21
                    font.family: root.uiFont
                    horizontalAlignment: Text.AlignHCenter
                    wrapMode: Text.WordWrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                    z: 2
                }

                Text {
                    id: karaokeCurrentLine
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.verticalCenter: parent.verticalCenter
                    anchors.verticalCenterOffset: -18
                    width: parent.width - 96
                    text: {
                        var line = root.karaokeLineAt(0)
                        if (!line) return ""
                        return root.karaokeDisplay === "word"
                                ? root.karaokeRichLine(line)
                                : String(line.text || "")
                    }
                    textFormat: root.karaokeDisplay === "word" ? Text.RichText : Text.PlainText
                    color: {
                        var line = root.karaokeLineAt(0)
                        var lineFallback = root.karaokeDisplay === "ball" && !root.karaokeHasExactWordTiming(line)
                        return (root.karaokeDisplay === "line" || lineFallback) ? root.accentColor : root.textColor
                    }
                    font.pixelSize: 36
                    font.family: root.uiFont
                    font.bold: true
                    horizontalAlignment: Text.AlignHCenter
                    wrapMode: Text.WordWrap
                    maximumLineCount: 3
                    elide: Text.ElideRight
                    z: 2
                }

                Rectangle {
                    id: karaokeBall
                    visible: root.karaokeDisplay === "ball"
                             && karaokeCurrentLine.text !== ""
                             && root.karaokeHasExactWordTiming(line)
                    width: 18; height: 18; radius: 9
                    color: root.accentColor
                    border.width: 2
                    border.color: root.accentTextColor
                    property var line: root.karaokeLineAt(0)
                    // Only show/move the marker when exact word timings exist.
                    // With line-only LRC the active line is highlighted instead;
                    // MuPiBox never invents a word position.
                    property real progress: root.karaokeMarkerProgress(line)
                    x: karaokeCurrentLine.x
                       + Math.max(0, (karaokeCurrentLine.width - Math.min(karaokeCurrentLine.contentWidth, karaokeCurrentLine.width)) / 2)
                       + Math.max(0, Math.min(karaokeCurrentLine.width, karaokeCurrentLine.contentWidth) - width) * progress
                    // Timing-led marker: no permanent bounce and no trailing
                    // x animation. The position follows the lyric clock directly.
                    y: karaokeCurrentLine.y - 24
                    z: 3
                }

                Text {
                    id: karaokeNextLine
                    visible: root.karaokeShowNext && text !== ""
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.top: karaokeCurrentLine.bottom
                    anchors.topMargin: 28
                    width: parent.width - 96
                    text: {
                        var line = root.karaokeLineAt(1)
                        return line ? String(line.text || "") : ""
                    }
                    color: root.mutedColor
                    opacity: 0.72
                    font.pixelSize: 24
                    font.family: root.uiFont
                    horizontalAlignment: Text.AlignHCenter
                    wrapMode: Text.WordWrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                    z: 2
                }

                Rectangle {
                    visible: root.karaokeControlsVisible
                    anchors.horizontalCenter: parent.horizontalCenter
                    anchors.bottom: parent.bottom
                    anchors.bottomMargin: 14
                    width: 226; height: 62
                    radius: root.radiusFactor * 18
                    color: root.playerColor
                    border.width: 1
                    border.color: root.playerEdgeColor
                    opacity: 0.96
                    z: 4

                    Row {
                        anchors.centerIn: parent
                        spacing: 12
                        Rectangle {
                            width: 108; height: 48
                            radius: root.radiusFactor * 14
                            color: karaokeExitTouch.pressed ? root.playerControlPressedColor : root.playerControlColor
                            Text {
                                anchors.centerIn: parent
                                text: "Player"
                                color: root.textColor
                                font.pixelSize: 16
                                font.family: root.uiFont
                                font.bold: true
                            }
                            MouseArea {
                                id: karaokeExitTouch
                                anchors.fill: parent
                                onClicked: root.closeKaraoke()
                            }
                        }
                        Rectangle {
                            width: 58; height: 48
                            radius: root.radiusFactor * 14
                            color: karaokeToggleTouch.pressed ? root.accentPressedColor : root.accentColor
                            ThemeActionIcon {
                                anchors.fill: parent
                                property bool playing: root.isCurrentlyPlaying()
                                ink: root.accentTextColor
                                iconKind: playing ? "pause" : "play"
                                customSource: root.themeIconURL("player." + iconKind)
                                opacity: root.visualValue("icons", "opacity", 1)
                                onFallbackRequested: function(ctx,w,h,k,c) { root.paintPlayerIcon(ctx,w,h,k,c) }
                            }
                            MouseArea {
                                id: karaokeToggleTouch
                                anchors.fill: parent
                                onClicked: {
                                    root.onToggleTapped()
                                    root.karaokeControlsVisible = true
                                    karaokeControlsTimer.restart()
                                }
                            }
                        }
                    }
                }
            }

        }

        Rectangle {
            id: spotifyBrowseLayer
            // §4: matches contextBarActive's "spotify" condition exactly
            // -- the stack can now stay populated while the Player is
            // open (see spotifyBrowseItemTapped), so this overlay must
            // stay hidden whenever the Player is the frontmost layer.
            visible: root.spotifyBrowseActive && (!root.playerView || (root.coverLaunchRequested && !root.coverLaunchReveal))
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: statusBar.bottom
            // The layer sits above the mini player (z 65), so it ends at its
            // top edge. Unlike the scrolling home view this also applies to
            // the floating compact bar: Cover Flow and row cards fill the
            // full height and would otherwise cover it for good.
            anchors.bottom: root.miniPlayerVisible ? playerBar.top : parent.bottom
            color: "transparent"
            z: 65

            // Back button and title now live in the shared statusBar
            // context row (§15.6) -- see root.contextBarActive/-Title/
            // -Back above, which already covers the "spotify" case.

            Text {
                visible: root.spotifyBrowseLoading
                anchors.centerIn: parent
                text: root.trUi("common.loading")
                color: root.mutedColor
                font.pixelSize: 16
                font.family: root.uiFont
            }
            Text {
                visible: !root.spotifyBrowseLoading && root.spotifyBrowseError !== ""
                anchors.centerIn: parent
                text: root.spotifyBrowseError
                color: root.mutedColor
                font.pixelSize: 16
                font.family: root.uiFont
            }
            Text {
                visible: !root.spotifyBrowseLoading && root.spotifyBrowseError === "" && root.spotifyBrowseVisibleItems.length === 0
                anchors.centerIn: parent
                text: root.listeningFilter !== "all"
                    ? (root.trUi("media.no_audiobooks"))
                    : root.trUi("common.no_content")
                color: root.mutedColor
                font.pixelSize: 16
                font.family: root.uiFont
            }

            // A clear load-more action in every browse layout; never silently
            // consume Web API quota during scrolling or progress polling.
            Rectangle {
                id: spotifyBrowseMoreButton
                z: 90
                anchors.horizontalCenter: parent.horizontalCenter
                anchors.bottom: parent.bottom
                anchors.bottomMargin: 8
                width: Math.min(parent.width - 28, 270)
                height: 48
                radius: root.radiusFactor * 12
                visible: !root.spotifyBrowseLoading && !root.spotifyBrowseComplete
                    && root.spotifyBrowseStack.length > 0
                    && (root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1].type === "artist"
                        || root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1].type === "show")
                color: moreTouch.pressed ? root.panelColor : root.cardColor
                border.width: 2
                border.color: root.accentColor
                Text {
                    anchors.centerIn: parent
                    width: parent.width - 12
                    horizontalAlignment: Text.AlignHCenter
                    elide: Text.ElideRight
                    color: root.textColor
                    font.family: root.uiFont
                    font.pixelSize: 16
                    font.bold: true
                    text: root.spotifyBrowseLoadingMore ? root.trUi("common.loading")
                        : root.spotifyBrowseLoadMoreError !== "" ? root.spotifyBrowseLoadMoreError
                        : root.trUi("common.load_more")
                }
                MouseArea {
                    id: moreTouch
                    anchors.fill: parent
                    enabled: !root.spotifyBrowseLoadingMore
                    onClicked: root.loadMoreSpotifyChildren()
                }
            }

            // Was a Flickable > Column > Repeater, which -- like the old
            // Home layout before it -- instantiated every delegate
            // immediately regardless of visibility. An artist with 200+
            // albums (e.g. "LEGO Ninjago") made that hundreds of
            // simultaneously-live Rectangle/Image/MouseArea trees, observed
            // on real hardware as janky vertical scrolling (NAV10
            // acceptance finding #1). ListView only realizes delegates near
            // the viewport (cacheBuffer margin), exactly like homeListView
            // above. cacheBuffer is deliberately modest here (not the
            // largeUI-scaled 340-440 used for Home's small cover strip) --
            // this list can be many hundreds of rows deep, so a large
            // buffer would materialize a large fraction of it and defeat
            // the point of virtualizing at all.
            //
            // ROADMAP.md §15.2 (Phase 11): this is the one view with an
            // unambiguous single media type -- Spotify content browsing
            // only ever opens into an artist's album list (see
            // spotifyContentItemsForRow in internal/server/spotify_content.go,
            // SpotifyBrowse is only ever set for provider_type=="artist")
            // -- so the "artist_albums" override actually has a real
            // consumer here, unlike the mixed category view below.
            Row {
                id: listeningBrowseFilters
                anchors.top: parent.top
                anchors.horizontalCenter: parent.horizontalCenter
                height: 30
                spacing: 7
                z: 80
                Repeater {
                    model: ["all", "unheard", "started", "completed"]
                    delegate: Rectangle {
                        id: browseFilterChip
                        required property string modelData
                        property bool selected: root.listeningFilter === modelData
                        width: Math.max(72, browseFilterLabel.implicitWidth + 25)
                        height: 30
                        radius: 15
                        color: selected ? root.accentColor : root.panelColor
                        border.color: selected ? root.accentColor : root.mutedColor
                        border.width: 1
                        Text {
                            id: browseFilterLabel
                            anchors.centerIn: parent
                            text: root.listeningLabel(browseFilterChip.modelData) + (browseFilterChip.modelData === "all" ? "" :
                                " (" + root.listeningCount(root.spotifyBrowseItems, browseFilterChip.modelData) + ")")
                            font.family: root.uiFont
                            font.pixelSize: 12
                            font.bold: parent.selected
                            color: parent.selected ? root.accentTextColor : root.textColor
                        }
                        MouseArea {
                            anchors.fill: parent
                            onClicked: root.listeningFilter = browseFilterChip.modelData
                        }
                    }
                }
            }

            Item {
                id: spotifyBrowseArea
                objectName: "spotify-browse-area"
                visible: !root.spotifyBrowseLoading && root.spotifyBrowseError === "" && root.spotifyBrowseVisibleItems.length > 0
                anchors.top: parent.top
                anchors.topMargin: 40
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                anchors.bottomMargin: spotifyBrowseMoreButton.visible ? 64 : 0
                anchors.rightMargin: 14
                property string mode: {
                    var top = root.spotifyBrowseStack.length > 0 ? root.spotifyBrowseStack[root.spotifyBrowseStack.length - 1] : null
                    var mediumOverride = top ? (top.display_mode || "") : ""
                    if (top && top.type === "album-tracks") return "vertical"
                    return top && (top.provider || "spotify") === "podcast"
                            ? root.resolveDisplayMode("podcasts", mediumOverride)
                            : root.resolveDisplayMode("artist_albums", mediumOverride)
                }

                ListView {
                    id: spotifyBrowseListView
                    visible: spotifyBrowseArea.mode === "vertical"
                    anchors.fill: parent
                    leftMargin: 14
                    rightMargin: 14
                    clip: true
                    spacing: root.mediaListSpacing
                    boundsBehavior: Flickable.StopAtBounds
                    flickDeceleration: 1800
                    cacheBuffer: 240
                    model: root.spotifyBrowseVisibleItems

                    // Always-visible (not auto-fading): NAV10 acceptance
                    // explicitly asked for the user to be able to see their
                    // position in a 200+ item list, not just a transient
                    // scroll hint. QtQuick.Controls' ScrollBar works fine
                    // under EGLFS/KMS -- it is pure QML/software-rendered, no
                    // X11/Wayland dependency.
                    ScrollBar.vertical: ScrollBar {
                        policy: spotifyBrowseListView.contentHeight > spotifyBrowseListView.height ? ScrollBar.AlwaysOn : ScrollBar.AlwaysOff
                        width: 26
                        contentItem: Rectangle {
                            implicitWidth: 9
                            radius: 4
                            color: root.accentColor
                            opacity: parent.pressed ? 0.95 : 0.65
                        }
                        background: Rectangle { implicitWidth: 9; radius: 4; color: root.textColor; opacity: 0.08 }
                    }

                    delegate: Rectangle {
                        // Album browse rows use the same larger right gutter as
                        // category lists; the compact Player queue intentionally
                        // keeps its already accepted 40 px reserve.
                        width: ListView.view ? ListView.view.width - 56 : 0
                        height: root.mediaListRowHeight - 10
                        radius: root.radiusFactor * 12
                        topLeftRadius: root.visualCorner("media.list", "topLeft", radius)
                        topRightRadius: root.visualCorner("media.list", "topRight", radius)
                        bottomRightRadius: root.visualCorner("media.list", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("media.list", "bottomLeft", radius)
                        color: root.visualFill(browseItemTouch.pressed ? root.panelColor : root.cardColor, "media.list")
                        border.width: itemData.resume_here ? 2 : root.visualBorderWidth("media.list", 0)
                        border.color: itemData.resume_here ? root.accentColor : root.visualBorderColor("media.list", "transparent")
                        property var itemData: modelData
                        ProviderLockedOverlay {
                            anchors.fill: parent
                            locked: root.providerLocked(itemData)
                            onLockedTapped: root.showMessage(root.providerLockedHint(itemData), 9000)
                        }

                        Rectangle {
                            id: browseCoverBg
                            anchors.left: parent.left
                            anchors.verticalCenter: parent.verticalCenter
                            anchors.leftMargin: 8
                            width: 52; height: 52
                            radius: root.radiusFactor * 10
                            color: root.placeholderColor
                            clip: true
                            RetryCoverImage {
                                id: browseCoverBgImage
                                fallbackSource: root.coverPlaceholderSource
                                anchors.fill: parent
                                requestedSource: root.coverUrl(itemData.cover || "")
                                fillMode: Image.PreserveAspectCrop
                                asynchronous: true
                                cache: true
                                // Caps decode cost to the size actually
                                // displayed instead of decoding a full-resolution
                                // Spotify cover (often 300x300+) for a 52x52
                                // thumbnail -- meaningful at 200+ rows scrolling
                                // past.
                                sourceSize.width: 52
                                sourceSize.height: 52
                                // UI-002: never leave a failed-to-load cover as
                                // an empty area -- fall back to the placeholder.
                                // Qt-6.8 url-compare round: status, not source
                                // !== "", is the only reliable signal -- see
                                // tst_urlcompare.qml.
                                visible: status !== Image.Null && status !== Image.Error
                            }
                            SourceBadge {
                                z: 40
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                apiBase: root.apiBase
                                iconName: root.showSourceBadges ? root.mediaSourceBadge(itemData) : ""
                                visible: root.showSourceBadges && iconName !== ""
                            }
                            ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(itemData)
                                z: 41
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                listeningState: root.listeningState(itemData)
                                percent: root.listeningPercent(itemData)
                                editMode: root.canTrackListening(itemData)
                                fresh: !!(itemData && itemData.fresh)
                                onActivated: root.openListeningStatusMenu(itemData)
                            }

                            Text { anchors.centerIn: parent; visible: browseCoverBgImage.status === Image.Null || browseCoverBgImage.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: 20 }
                        }
                        Text {
                            anchors.left: browseCoverBg.right
                            anchors.leftMargin: 12
                            anchors.right: parent.right
                            anchors.rightMargin: 12
                            anchors.top: parent.top
                            anchors.topMargin: 10
                            text: itemData.name || itemData.title || ""
                            color: root.textColor
                            font.pixelSize: root.mediaListTitleSize
                            font.bold: true
                            font.family: root.uiFont
                            elide: Text.ElideRight
                        }
                        Text {
                            anchors.left: browseCoverBg.right
                            anchors.leftMargin: 12
                            anchors.right: parent.right
                            anchors.rightMargin: 12
                            anchors.bottom: parent.bottom
                            anchors.bottomMargin: 10
                            text: (itemData.resume_here ? "▶  " : "") + (itemData.subtitle || "")
                            color: itemData.resume_here ? root.accentColor : root.mutedColor
                            font.pixelSize: 11
                            font.family: root.uiFont
                            elide: Text.ElideRight
                        }
                        // §15.8 touch-point feedback dot.
                        Rectangle {
                            x: browseItemTouch.x + browseItemTouch.mouseX - width / 2
                            y: browseItemTouch.y + browseItemTouch.mouseY - height / 2
                            width: 10 + 24 * Math.min(1, browseHoldMs / 500)
                            height: width
                            radius: width / 2
                            color: root.accentColor
                            visible: browseItemTouch.pressed
                            opacity: 0.6 * Math.min(1, browseHoldMs / 500)
                        }
                        property int browseHoldMs: 0
                        Timer {
                            interval: 30; running: browseItemTouch.pressed; repeat: true
                            onTriggered: browseHoldMs = Math.min(500, browseHoldMs + interval)
                            onRunningChanged: if (!running) browseHoldMs = 0
                        }
                        // Short tap = open/play, long press = speak the
                        // name, no navigation/playback -- the same
                        // pattern used everywhere else (see homeCardTouch
                        // and mediaTouch above). itemData.speech_source_type
                        // now comes from the backend for browsed Spotify
                        // children too (see spotifyChild in
                        // internal/server/spotify_content.go); this was
                        // the missing piece, not a missing MouseArea
                        // capability.
                        FavoriteHeart {
                            anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                            visible: root.canFavorite(itemData) && !root.providerLocked(itemData)
                            saved: root.isFavorite(itemData)
                            onToggleRequested: root.toggleFavorite(itemData)
                        }
                        MouseArea {
                            id: browseItemTouch
                            anchors.fill: parent
                            property bool longPressFired: false
                            pressAndHoldInterval: 500
                            onPressed: longPressFired = false
                            onPressAndHold: {
                                longPressFired = true
                                if (root.ttsEnabled && !root.pending && !!(itemData.capabilities && itemData.capabilities.can_tts) && !!itemData.speech_source_type)
                                    root.speakText(itemData.speech_source_type, itemData.speech_source_ref, itemData.name || itemData.title || "")
                            }
                            onClicked: {
                                if (longPressFired) return
                                root.spotifyBrowseItemTapped(itemData, browseCoverBg)
                            }
                        }
                        Rectangle {
                            visible: root.podcastOfflineBadgeVisible(itemData)
                            anchors.right: parent.right
                            anchors.rightMargin: 9
                            anchors.verticalCenter: parent.verticalCenter
                            width: Math.max(36, offlineVerticalText.implicitWidth + 16)
                            height: 28
                            radius: root.radiusFactor * 8
                            color: root.panelColor
                            border.width: 2
                            border.color: root.podcastOfflineBadgeColor(itemData)
                            z: 40
                            Text {
                                id: offlineVerticalText
                                anchors.centerIn: parent
                                text: root.podcastOfflineBadgeText(itemData)
                                color: root.podcastOfflineBadgeColor(itemData)
                                font.pixelSize: 11
                                font.bold: true
                                font.family: root.uiFont
                            }
                            MouseArea {
                                anchors.fill: parent
                                enabled: !!itemData.offline_child_manage && itemData.offline_state !== "downloading" && itemData.offline_state !== "queued"
                                onClicked: root.podcastOfflineAction(itemData)
                            }
                        }
                    }
                }

                ListView {
                    id: spotifyBrowseHorizontalList
                    visible: spotifyBrowseArea.mode === "horizontal"
                    orientation: ListView.Horizontal
                    anchors.fill: parent
                    leftMargin: 14
                    rightMargin: 14
                    spacing: root.largeUI ? root.uiLarge(14) : 10
                    clip: true
                    boundsBehavior: Flickable.StopAtBounds
                    flickDeceleration: 1800
                    cacheBuffer: 240
                    model: root.spotifyBrowseVisibleItems
                    ScrollBar.horizontal: ScrollBar {
                        policy: spotifyBrowseHorizontalList.contentWidth > spotifyBrowseHorizontalList.width ? ScrollBar.AlwaysOn : ScrollBar.AlwaysOff
                        height: 26
                        contentItem: Rectangle {
                            implicitHeight: 9
                            radius: 4
                            color: root.accentColor
                            opacity: parent.pressed ? 0.95 : 0.65
                        }
                    }
                    delegate: Rectangle {
                        id: browseHorizCard
                        // Keep Spotify artist/album browse aligned with the
                        // accepted category-horizontal geometry: reserve a
                        // dedicated 58 px zone below the card for the 26 px
                        // scrollbar plus visible breathing room.
                        property real cardH: (ListView.view ? ListView.view.height : 200) - 58
                        property real coverH: cardH * (root.storybookChrome ? 0.82 : 0.87)
                        width: cardH * 0.8
                        height: cardH
                        radius: root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12)
                        color: browseHorizTouch.pressed ? root.panelColor : root.cardColor
                        clip: true
                        property var itemData: modelData
                        ProviderLockedOverlay {
                            anchors.fill: parent
                            locked: root.providerLocked(itemData)
                            onLockedTapped: root.showMessage(root.providerLockedHint(itemData), 9000)
                        }
                        Rectangle {
                            id: browseHorizCoverBox
                            anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                            height: browseHorizCard.coverH
                            color: root.storybookChrome ? "transparent" : root.placeholderColor
                            RetryCoverImage { id: browseHorizCover; fallbackSource: root.coverPlaceholderSource; anchors.fill: parent; requestedSource: root.coverUrl(itemData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: browseHorizCard.width; sourceSize.height: browseHorizCard.coverH; visible: status !== Image.Null && status !== Image.Error }
                            SourceBadge {
                                z: 40
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                apiBase: root.apiBase
                                iconName: root.showSourceBadges ? root.mediaSourceBadge(itemData) : ""
                                visible: root.showSourceBadges && iconName !== ""
                            }
                            ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(itemData)
                                z: 41
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                listeningState: root.listeningState(itemData)
                                percent: root.listeningPercent(itemData)
                                editMode: root.canTrackListening(itemData)
                                fresh: !!(itemData && itemData.fresh)
                                onActivated: root.openListeningStatusMenu(itemData)
                            }

                            Text { anchors.centerIn: parent; visible: browseHorizCover.status === Image.Null || browseHorizCover.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: Math.round(browseHorizCard.coverH * 0.3); font.family: root.uiFont }
Item {
    id: browseHorizCoverAlphaMask
    anchors.fill: parent
    visible: false
    Rectangle {
        anchors.fill: parent
        radius: Math.max(8, browseHorizCard.radius)
        color: "white"
    }
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: Math.max(8, browseHorizCard.radius)
        color: "white"
    }
}
                                            Loader {
                                                anchors.fill: parent
                                                z: 10
                                                active: root.storybookChrome && root.storybookCoverMaskAvailable
                                                visible: browseHorizCover.status !== Image.Null && browseHorizCover.status !== Image.Error
                                                source: "StorybookCoverMask.qml"
                                                onLoaded: { item.coverItem = browseHorizCover; item.alphaMask = browseHorizCoverAlphaMask }
                                            }
                                            Shape {
                                                id: browseHorizCoverMask
                                                anchors.fill: parent
                                                visible: false // replaced by real alpha mask for Storybook
                                                z: 10
                                                antialiasing: true
                                                property real r: Math.max(8, browseHorizCard.radius)
                                                property real k: 0.55228475
                                                ShapePath {
                                                    fillColor: browseHorizCard.color; strokeColor: "transparent"
                                                    startX: 0; startY: 0
                                                    PathLine { x: browseHorizCoverMask.r; y: 0 }
                                                    PathCubic { x: 0; y: browseHorizCoverMask.r; control1X: browseHorizCoverMask.r * (1 - browseHorizCoverMask.k); control1Y: 0; control2X: 0; control2Y: browseHorizCoverMask.r * (1 - browseHorizCoverMask.k) }
                                                    PathLine { x: 0; y: 0 }
                                                }
                                                ShapePath {
                                                    fillColor: browseHorizCard.color; strokeColor: "transparent"
                                                    startX: width; startY: 0
                                                    PathLine { x: width - browseHorizCoverMask.r; y: 0 }
                                                    PathCubic { x: width; y: browseHorizCoverMask.r; control1X: width - browseHorizCoverMask.r * (1 - browseHorizCoverMask.k); control1Y: 0; control2X: width; control2Y: browseHorizCoverMask.r * (1 - browseHorizCoverMask.k) }
                                                    PathLine { x: width; y: 0 }
                                                }
                                            }
                        }
                        property real textInset: root.cardTextInset(radius, height - (browseHorizCardSubtitle.y + browseHorizCardSubtitle.baselineOffset), 9)
                        property real textLift: root.cardTextLift(radius)
                        Text {
                            x: parent.textInset; y: browseHorizCard.coverH + 6 - Math.floor(parent.textLift / 2); width: parent.width - 2 * parent.textInset
                            text: itemData.name || itemData.title || ""; color: root.textColor
                            font.pixelSize: root.largeUI ? root.uiLarge(16) : 13; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                        }
                        Text {
                            id: browseHorizCardSubtitle; x: parent.textInset; y: browseHorizCard.coverH + (root.storybookChrome ? 24 : 26) - parent.textLift; width: parent.width - 2 * parent.textInset
                            text: itemData.subtitle || ""; color: root.mutedColor
                            font.pixelSize: root.largeUI ? root.uiLarge(11) : 9; font.family: root.uiFont; elide: Text.ElideRight
                        }
                        // §15.8 touch-point feedback dot.
                        Rectangle {
                            x: browseHorizTouch.x + browseHorizTouch.mouseX - width / 2; y: browseHorizTouch.y + browseHorizTouch.mouseY - height / 2
                            width: 10 + 24 * Math.min(1, browseHorizHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                            visible: browseHorizTouch.pressed
                            opacity: 0.6 * Math.min(1, browseHorizHoldMs / 500)
                        }
                        property int browseHorizHoldMs: 0
                        Timer {
                            interval: 30; running: browseHorizTouch.pressed; repeat: true
                            onTriggered: browseHorizHoldMs = Math.min(500, browseHorizHoldMs + interval)
                            onRunningChanged: if (!running) browseHorizHoldMs = 0
                        }
                        FavoriteHeart {
                            anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                            visible: root.canFavorite(itemData) && !root.providerLocked(itemData)
                            saved: root.isFavorite(itemData)
                            onToggleRequested: root.toggleFavorite(itemData)
                        }
                        MouseArea {
                            id: browseHorizTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                            anchors.fill: parent
                            property bool longPressFired: false
                            pressAndHoldInterval: 500
                            onPressed: longPressFired = false
                            onPressAndHold: {
                                longPressFired = true
                                if (root.ttsEnabled && !root.pending && !!(itemData.capabilities && itemData.capabilities.can_tts) && !!itemData.speech_source_type)
                                    root.speakText(itemData.speech_source_type, itemData.speech_source_ref, itemData.name || itemData.title || "")
                            }
                            onClicked: {
                                if (longPressFired) return
                                root.spotifyBrowseItemTapped(itemData, browseHorizCoverBox)
                            }
                        }
                        Rectangle {
                            visible: root.podcastOfflineBadgeVisible(itemData)
                            anchors.top: parent.top
                            anchors.right: parent.right
                            anchors.margins: 8
                            width: Math.max(36, offlineHorizText.implicitWidth + 14)
                            height: 27
                            radius: root.radiusFactor * 8
                            color: root.panelColor
                            border.width: 2
                            border.color: root.podcastOfflineBadgeColor(itemData)
                            z: 40
                            Text { id: offlineHorizText; anchors.centerIn: parent; text: root.podcastOfflineBadgeText(itemData); color: root.podcastOfflineBadgeColor(itemData); font.pixelSize: 10; font.bold: true; font.family: root.uiFont }
                            MouseArea { anchors.fill: parent; enabled: !!itemData.offline_child_manage && itemData.offline_state !== "downloading" && itemData.offline_state !== "queued"; onClicked: root.podcastOfflineAction(itemData) }
                        }
                    }
                }

                // Cover Flow, same §16 tiers/interaction as the category
                // view above (simple row <=3, shared carousel >=4).
                Row {
                    id: spotifyBrowseCoverflowSimple
                    visible: spotifyBrowseArea.mode === "coverflow" && root.spotifyBrowseVisibleItems.length <= 3 && root.spotifyBrowseVisibleItems.length > 0
                    anchors.centerIn: parent
                    spacing: 16
                    // Album/artist browse uses the same viewport-driven
                    // geometry as Horizontal for small Cover Flow sets.
                    // One to three items should fill the available screen
                    // instead of staying at the old fixed 176x144 size.
                    property int itemCount: root.spotifyBrowseVisibleItems.length
                    property real desiredCardH: Math.max(106, spotifyBrowseArea.height - 58)
                    property real maxCardW: Math.max(96, (spotifyBrowseArea.width - 28 - spacing * Math.max(0, itemCount - 1)) / Math.max(1, itemCount))
                    property real cardW: Math.min(desiredCardH * 0.8, maxCardW)
                    property real cardH: cardW / 0.8
                    // Title and subtitle need a fixed band below the cover: a
                    // share of a low card (above the mini player) clipped the
                    // subtitle.
                    property real textBand: root.largeUI ? root.uiLarge(52) : 44
                    property real coverH: Math.min(cardH * (root.storybookChrome ? 0.82 : 0.87), cardH - textBand)
                    Repeater {
                        model: spotifyBrowseCoverflowSimple.visible ? root.spotifyBrowseVisibleItems : []
                        delegate: Rectangle {
                            width: spotifyBrowseCoverflowSimple.cardW
                            height: spotifyBrowseCoverflowSimple.cardH
                            radius: root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12)
                            color: browseSimpleTouch.pressed ? root.panelColor : root.cardColor
                            clip: true
                            property var itemData: modelData
                            ProviderLockedOverlay {
                                anchors.fill: parent
                                locked: root.providerLocked(itemData)
                                onLockedTapped: root.showMessage(root.providerLockedHint(itemData), 9000)
                            }
                            Rectangle {
                                id: browseSimpleCoverBox
                                anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                                height: spotifyBrowseCoverflowSimple.coverH
                                color: root.storybookChrome ? "transparent" : root.placeholderColor
                                RetryCoverImage { id: browseSimpleCover; fallbackSource: root.coverPlaceholderSource; anchors.fill: parent; requestedSource: root.coverUrl(itemData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: spotifyBrowseCoverflowSimple.cardW; sourceSize.height: spotifyBrowseCoverflowSimple.coverH; visible: status !== Image.Null && status !== Image.Error }
                                SourceBadge {
                                    z: 40
                                    anchors.right: parent.right; anchors.bottom: parent.bottom
                                    anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                    anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                    badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                    apiBase: root.apiBase
                                    iconName: root.showSourceBadges ? root.mediaSourceBadge(itemData) : ""
                                    visible: root.showSourceBadges && iconName !== ""
                                }
                                ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(itemData)
                                    z: 41
                                    anchors.right: parent.right; anchors.bottom: parent.bottom
                                    anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                    anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                    badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                    listeningState: root.listeningState(itemData)
                                    percent: root.listeningPercent(itemData)
                                    editMode: root.canTrackListening(itemData)
                                    fresh: !!(itemData && itemData.fresh)
                                    onActivated: root.openListeningStatusMenu(itemData)
                                }

                                Text { anchors.centerIn: parent; visible: browseSimpleCover.status === Image.Null || browseSimpleCover.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: Math.round(spotifyBrowseCoverflowSimple.coverH * 0.3); font.family: root.uiFont }
Item {
    id: browseSimpleCoverAlphaMask
    anchors.fill: parent
    visible: false
    Rectangle {
        anchors.fill: parent
        radius: Math.max(8, browseSimpleCoverBox.parent.radius)
        color: "white"
    }
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: Math.max(8, browseSimpleCoverBox.parent.radius)
        color: "white"
    }
}
                                            Loader {
                                                anchors.fill: parent
                                                z: 10
                                                active: root.storybookChrome && root.storybookCoverMaskAvailable
                                                visible: browseSimpleCover.status !== Image.Null && browseSimpleCover.status !== Image.Error
                                                source: "StorybookCoverMask.qml"
                                                onLoaded: { item.coverItem = browseSimpleCover; item.alphaMask = browseSimpleCoverAlphaMask }
                                            }
                                            Shape {
                                                id: browseSimpleCoverMask
                                                anchors.fill: parent
                                                visible: false // replaced by real alpha mask for Storybook
                                                z: 10
                                                antialiasing: true
                                                property real r: Math.max(8, parent.parent.radius)
                                                property real k: 0.55228475
                                                ShapePath {
                                                    fillColor: browseSimpleCoverBox.parent.color; strokeColor: "transparent"
                                                    startX: 0; startY: 0
                                                    PathLine { x: browseSimpleCoverMask.r; y: 0 }
                                                    PathCubic { x: 0; y: browseSimpleCoverMask.r; control1X: browseSimpleCoverMask.r * (1 - browseSimpleCoverMask.k); control1Y: 0; control2X: 0; control2Y: browseSimpleCoverMask.r * (1 - browseSimpleCoverMask.k) }
                                                    PathLine { x: 0; y: 0 }
                                                }
                                                ShapePath {
                                                    fillColor: browseSimpleCoverBox.parent.color; strokeColor: "transparent"
                                                    startX: width; startY: 0
                                                    PathLine { x: width - browseSimpleCoverMask.r; y: 0 }
                                                    PathCubic { x: width; y: browseSimpleCoverMask.r; control1X: width - browseSimpleCoverMask.r * (1 - browseSimpleCoverMask.k); control1Y: 0; control2X: width; control2Y: browseSimpleCoverMask.r * (1 - browseSimpleCoverMask.k) }
                                                    PathLine { x: width; y: 0 }
                                                }
                                            }
                            }
                            property real textInset: root.cardTextInset(radius, height - (spotifyBrowseCoverflowSimpleSubtitle.y + spotifyBrowseCoverflowSimpleSubtitle.baselineOffset), 9)
                            property real textLift: root.cardTextLift(radius)
                            Text {
                                x: parent.textInset; y: spotifyBrowseCoverflowSimple.coverH + 6 - Math.floor(parent.textLift / 2); width: parent.width - 2 * parent.textInset
                                text: itemData.name || itemData.title || ""; color: root.textColor
                                font.pixelSize: root.largeUI ? root.uiLarge(16) : 13; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                            }
                            Text {
                                id: spotifyBrowseCoverflowSimpleSubtitle; x: parent.textInset; y: spotifyBrowseCoverflowSimple.coverH + (root.storybookChrome ? 24 : 26) - parent.textLift; width: parent.width - 2 * parent.textInset
                                text: itemData.subtitle || ""; color: root.mutedColor
                                font.pixelSize: root.largeUI ? root.uiLarge(11) : 9; font.family: root.uiFont; elide: Text.ElideRight
                            }
                            // §15.8 touch-point feedback dot.
                            Rectangle {
                                x: browseSimpleTouch.x + browseSimpleTouch.mouseX - width / 2; y: browseSimpleTouch.y + browseSimpleTouch.mouseY - height / 2
                                width: 10 + 24 * Math.min(1, browseSimpleHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                                visible: browseSimpleTouch.pressed
                                opacity: 0.6 * Math.min(1, browseSimpleHoldMs / 500)
                            }
                            property int browseSimpleHoldMs: 0
                            Timer {
                                interval: 30; running: browseSimpleTouch.pressed; repeat: true
                                onTriggered: browseSimpleHoldMs = Math.min(500, browseSimpleHoldMs + interval)
                                onRunningChanged: if (!running) browseSimpleHoldMs = 0
                            }
                            FavoriteHeart {
                                anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                                visible: root.canFavorite(itemData) && !root.providerLocked(itemData)
                                saved: root.isFavorite(itemData)
                                onToggleRequested: root.toggleFavorite(itemData)
                            }
                            MouseArea {
                                id: browseSimpleTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                                anchors.fill: parent
                                property bool longPressFired: false
                                pressAndHoldInterval: 500
                                onPressed: longPressFired = false
                                onPressAndHold: {
                                    longPressFired = true
                                    if (root.ttsEnabled && !root.pending && !!(itemData.capabilities && itemData.capabilities.can_tts) && !!itemData.speech_source_type)
                                        root.speakText(itemData.speech_source_type, itemData.speech_source_ref, itemData.name || itemData.title || "")
                                }
                                onClicked: {
                                    if (longPressFired) return
                                    root.spotifyBrowseItemTapped(itemData, browseSimpleCoverBox)
                                }
                            }
                            Rectangle {
                                visible: root.podcastOfflineBadgeVisible(itemData)
                                anchors.top: parent.top
                                anchors.right: parent.right
                                anchors.margins: 7
                                width: Math.max(34, offlineSimpleText.implicitWidth + 12)
                                height: 25
                                radius: root.radiusFactor * 7
                                color: root.panelColor
                                border.width: 2
                                border.color: root.podcastOfflineBadgeColor(itemData)
                                z: 40
                                Text { id: offlineSimpleText; anchors.centerIn: parent; text: root.podcastOfflineBadgeText(itemData); color: root.podcastOfflineBadgeColor(itemData); font.pixelSize: 9; font.bold: true; font.family: root.uiFont }
                                MouseArea { anchors.fill: parent; enabled: !!itemData.offline_child_manage && itemData.offline_state !== "downloading" && itemData.offline_state !== "queued"; onClicked: root.podcastOfflineAction(itemData) }
                            }
                        }
                    }
                }

                // §16.2 (4-9 items): fitted, non-scrolling row -- see the
                // matching categoryCoverflowRow block above for the full
                // rationale; only field names (itemData.name/.subtitle)
                // and the tap action (spotifyBrowseItemTapped) differ.
                Item {
                    id: spotifyBrowseCoverflowRow
                    // §8 PRODUCT OVERRIDE: superseded by
                    // spotifyBrowseCoverflowList below (now handles 4+
                    // items) -- kept in place rather than deleted, never
                    // shows again.
                    visible: false
                    anchors.fill: parent
                    property int selectedIndex: 0
                    onVisibleChanged: if (visible) selectedIndex = Math.max(0, Math.min(selectedIndex, root.spotifyBrowseVisibleItems.length - 1))

                    Row {
                        id: spotifyBrowseCoverflowRowLayout
                        anchors.centerIn: parent
                        spacing: 14
                        property real cardW: root.coverflowRowCardWidth(spotifyBrowseCoverflowRow.width - 20, root.spotifyBrowseVisibleItems.length, spacing, root.largeUI ? root.uiLarge(176) : 132)

                        Repeater {
                            // §8: matches categoryCoverflowRowLayout's fix
                            // -- avoids instantiating one delegate per
                            // Spotify artist item (potentially 200+) for a
                            // tier that's now permanently hidden.
                            model: spotifyBrowseCoverflowRow.visible ? root.spotifyBrowseItems : []
                            delegate: Rectangle {
                                id: browseRowCard
                                width: spotifyBrowseCoverflowRowLayout.cardW
                                height: (root.largeUI ? root.uiLarge(144) : 106) * (width / (root.largeUI ? root.uiLarge(176) : 132))
                                radius: root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12)
                                color: browseRowCardTouch.pressed ? root.panelColor : root.cardColor
                                clip: true
                                property var itemData: modelData
                                ProviderLockedOverlay {
                                    anchors.fill: parent
                                    locked: root.providerLocked(itemData)
                                    onLockedTapped: root.showMessage(root.providerLockedHint(itemData), 9000)
                                }
                                property bool isSelected: index === spotifyBrowseCoverflowRow.selectedIndex
                                scale: isSelected ? 1 : 0.82
                                opacity: isSelected ? 1 : 0.75
                                z: isSelected ? 10 : 0
                                transform: Rotation {
                                    origin.x: browseRowCard.width / 2
                                    origin.y: browseRowCard.height / 2
                                    axis { x: 0; y: 1; z: 0 }
                                    angle: root.coverflowTiltAngle(index, spotifyBrowseCoverflowRow.selectedIndex)
                                }
                                Behavior on scale { NumberAnimation { duration: 150 } }
                                Behavior on opacity { NumberAnimation { duration: 150 } }

                                Rectangle {
                                    id: browseRowCoverBox
                                    anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                                    height: parent.height * 0.72
                                    color: root.placeholderColor
                                    RetryCoverImage { id: browseRowCoverImage; fallbackSource: root.coverPlaceholderSource; anchors.fill: parent; requestedSource: root.coverUrl(itemData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: root.largeUI ? root.uiLarge(176) : 132; sourceSize.height: root.largeUI ? root.uiLarge(104) : 76; visible: status !== Image.Null && status !== Image.Error }
                                    SourceBadge {
                                        z: 40
                                        anchors.right: parent.right; anchors.bottom: parent.bottom
                                        anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                        anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                        badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                        apiBase: root.apiBase
                                        iconName: root.showSourceBadges ? root.mediaSourceBadge(itemData) : ""
                                        visible: root.showSourceBadges && iconName !== ""
                                    }
                                    ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(itemData)
                                        z: 41
                                        anchors.right: parent.right; anchors.bottom: parent.bottom
                                        anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                        anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                        badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                        listeningState: root.listeningState(itemData)
                                        percent: root.listeningPercent(itemData)
                                        editMode: root.canTrackListening(itemData)
                                        fresh: !!(itemData && itemData.fresh)
                                        onActivated: root.openListeningStatusMenu(itemData)
                                    }

                                    Text { anchors.centerIn: parent; visible: browseRowCoverImage.status === Image.Null || browseRowCoverImage.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: 28; font.family: root.uiFont }
                                }
                                Text {
                                    x: 7; y: parent.height * 0.72 + 4; width: parent.width - 14
                                    text: itemData.name || itemData.title || ""; color: root.textColor
                                    font.pixelSize: root.largeUI ? root.uiLarge(14) : 10; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                                }
                                // §15.8 touch-point feedback dot.
                                Rectangle {
                                    x: browseRowCardTouch.x + browseRowCardTouch.mouseX - width / 2; y: browseRowCardTouch.y + browseRowCardTouch.mouseY - height / 2
                                    width: 10 + 24 * Math.min(1, browseRowCardHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                                    visible: browseRowCardTouch.pressed
                                    opacity: 0.6 * Math.min(1, browseRowCardHoldMs / 500)
                                }
                                property int browseRowCardHoldMs: 0
                                Timer {
                                    interval: 30; running: browseRowCardTouch.pressed; repeat: true
                                    onTriggered: browseRowCardHoldMs = Math.min(500, browseRowCardHoldMs + interval)
                                    onRunningChanged: if (!running) browseRowCardHoldMs = 0
                                }
                                FavoriteHeart {
                                    anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                                    visible: root.canFavorite(itemData) && !root.providerLocked(itemData)
                                    saved: root.isFavorite(itemData)
                                    onToggleRequested: root.toggleFavorite(itemData)
                                }
                                MouseArea {
                                    id: browseRowCardTouch
                                    anchors.fill: parent
                                    property bool longPressFired: false
                                    property real pressStartX: 0
                                    pressAndHoldInterval: 500
                                    onPressed: function(mouse) { longPressFired = false; pressStartX = mouse.x }
                                    onPressAndHold: {
                                        longPressFired = true
                                        if (root.ttsEnabled && !root.pending && !!(itemData.capabilities && itemData.capabilities.can_tts) && !!itemData.speech_source_type)
                                            root.speakText(itemData.speech_source_type, itemData.speech_source_ref, itemData.name || itemData.title || "")
                                    }
                                    onReleased: function(mouse) {
                                        if (longPressFired) return
                                        var dx = mouse.x - pressStartX
                                        if (Math.abs(dx) > 8) {
                                            spotifyBrowseCoverflowRow.selectedIndex = root.coverflowDragSelect(dx, browseRowCard.width, spotifyBrowseCoverflowRow.selectedIndex, root.spotifyBrowseVisibleItems.length)
                                            return
                                        }
                                        if (!browseRowCard.isSelected) { spotifyBrowseCoverflowRow.selectedIndex = index; return }
                                        root.spotifyBrowseItemTapped(itemData, browseRowCoverBox)
                                    }
                                }
                            }
                        }
                    }
                }

                CoverflowFastScroll {
                    id: browseFastScroll
                    objectName: "browse-coverflow-fast-scroll"
                    view: spotifyBrowseCoverflowList
                    visible: root.extras.cover_hide_scrollbar !== true && view.visible && view.count >= minimumCount
                    accent: root.accentColor
                    trackColor: root.lineColor
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.bottom: parent.bottom
                    anchors.leftMargin: 14
                    anchors.rightMargin: 14
                    height: root.largeUI ? root.uiLarge(32) : 30
                    z: 100
                }

                ListView {
                    id: spotifyBrowseCoverflowList
                    onMovementStarted: root.coverMoving()
                    onMovementEnded: root.coverRested(this)
                    objectName: "spotify-coverflow-list"
                    // §8 PRODUCT OVERRIDE: 4+ (not just 10+), matches
                    // categoryCoverflowList's fix above.
                    visible: spotifyBrowseArea.mode === "coverflow" && root.spotifyBrowseVisibleItems.length >= 4
                    orientation: ListView.Horizontal
                    anchors.fill: parent
                    anchors.bottomMargin: browseFastScroll.visible ? browseFastScroll.height + 4 : 0
                    clip: false
                    boundsBehavior: root.extras.cover_loop ? Flickable.DragOverBounds : Flickable.StopAtBounds
                    onDragEnded: root.coverDragEnded(this)
                    flickDeceleration: 1800
                    cacheBuffer: 240
                    spacing: -(height * root.coverflowCardRatio) * root.coverflowOverlap
                    preferredHighlightBegin: width / 2 - (height * root.coverflowCardRatio) / 2
                    preferredHighlightEnd: width / 2 + (height * root.coverflowCardRatio) / 2
                    highlightRangeMode: ListView.StrictlyEnforceRange
                    // §7: matches categoryCoverflowList's fix.
                    highlightMoveDuration: browseFastScroll.pressed ? 0 : root.coverflowSnapMs
                    model: root.spotifyBrowseVisibleItems
                    delegate: Rectangle {
                        id: browseCoverflowCard
                        // FINAL POLISH round §1: matches
                        // categoryCoverflowList's fix.
                        property real cardH: ListView.view.height - 8
                        width: cardH * root.coverflowCardRatio
                        height: cardH
                        radius: root.radiusFactor * (root.largeUI ? root.uiLarge(14) : 12)
                        topLeftRadius: root.visualCorner("media.coverflow", "topLeft", radius)
                        topRightRadius: root.visualCorner("media.coverflow", "topRight", radius)
                        bottomRightRadius: root.visualCorner("media.coverflow", "bottomRight", radius)
                        bottomLeftRadius: root.visualCorner("media.coverflow", "bottomLeft", radius)
                        color: root.visualFill(browseCoverflowTouch.pressed ? root.panelColor : root.cardColor, "media.coverflow")
                        border.width: root.visualBorderWidth("media.coverflow", 0)
                        border.color: root.visualBorderColor("media.coverflow", "transparent")
                        clip: true
                        property var itemData: modelData
                        ProviderLockedOverlay {
                            anchors.fill: parent
                            locked: root.providerLocked(itemData)
                            onLockedTapped: root.showMessage(root.providerLockedHint(itemData), 9000)
                        }
                        property bool isCentered: ListView.isCurrentItem
                        // Keep the browse carousel in step with the category
                        // carousel: both use the same scroll-relative pose.
                        property real flowDistance: CoverflowMotion.distance(
                            browseCoverflowCard.x, browseCoverflowCard.width,
                            spotifyBrowseCoverflowList.contentX, spotifyBrowseCoverflowList.width,
                            spotifyBrowseCoverflowList.spacing)
                        scale: CoverflowMotion.cardScale(flowDistance, root.coverflowSideScale)
                        opacity: CoverflowMotion.cardOpacity(flowDistance, root.coverflowSideOpacity) * root.visualValue("media.coverflow", "opacity", 1)
                        z: CoverflowMotion.stacking(flowDistance)
                        transform: Rotation {
                            origin.x: browseCoverflowCard.width / 2
                            origin.y: browseCoverflowCard.height / 2
                            axis { x: 0; y: 1; z: 0 }
                            angle: CoverflowMotion.tilt(browseCoverflowCard.flowDistance, root.coverflowTiltDegrees)
                        }

                        Rectangle {
                            anchors.left: parent.left; anchors.right: parent.right; anchors.top: parent.top
                            height: browseCoverflowCard.cardH * 0.84
                            color: root.placeholderColor
                            RetryCoverImage { id: browseCoverflowCover; fallbackSource: root.coverPlaceholderSource; anchors.fill: parent; anchors.margins: root.lcarsChrome ? 4 : (root.glassChrome ? 3 : 0); requestedSource: root.coverUrl(itemData.cover || ""); fillMode: Image.PreserveAspectCrop; asynchronous: true; cache: true; sourceSize.width: browseCoverflowCard.width; sourceSize.height: browseCoverflowCard.cardH * 0.84; visible: status !== Image.Null && status !== Image.Error }
                            SourceBadge {
                                z: 40
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05))
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                apiBase: root.apiBase
                                iconName: root.showSourceBadges ? root.mediaSourceBadge(itemData) : ""
                                visible: root.showSourceBadges && iconName !== ""
                            }
                            ListeningBadge {
                                enabledBySettings: root.showListeningBadges && root.canTrackListening(itemData)
                                z: 41
                                anchors.right: parent.right; anchors.bottom: parent.bottom
                                anchors.rightMargin: Math.max(3, Math.min(7, parent.width * 0.05)) + Math.max(14, Math.min(34, parent.width * 0.17)) + 4
                                anchors.bottomMargin: Math.max(3, Math.min(7, parent.height * 0.05))
                                badgeSize: Math.max(14, Math.min(34, parent.width * 0.17))
                                listeningState: root.listeningState(itemData)
                                percent: root.listeningPercent(itemData)
                                editMode: root.canTrackListening(itemData)
                                fresh: !!(itemData && itemData.fresh)
                                onActivated: root.openListeningStatusMenu(itemData)
                            }

                            Text { anchors.centerIn: parent; visible: browseCoverflowCover.status === Image.Null || browseCoverflowCover.status === Image.Error; text: "♫"; color: root.accentColor; font.pixelSize: Math.round(browseCoverflowCard.cardH * 0.26); font.family: root.uiFont }
                        }
                        property real textInset: root.cardTextInset(radius, height - (browseCoverflowCardSubtitle.y + browseCoverflowCardSubtitle.baselineOffset), 9)
                        property real textLift: root.cardTextLift(radius)
                        Text {
                            x: parent.textInset; y: browseCoverflowCard.cardH * 0.84 + 4 - Math.floor(parent.textLift / 2); width: parent.width - 2 * parent.textInset
                            visible: root.extras.cover_hide_names !== true; text: itemData.name || itemData.title || ""; color: root.textColor
                            font.pixelSize: root.largeUI ? root.uiLarge(16) : 13; font.family: root.uiFont; font.bold: true; elide: Text.ElideRight
                        }
                        Text {
                            id: browseCoverflowCardSubtitle; opacity: root.extras.cover_hide_names === true ? 0 : 1; x: parent.textInset; y: browseCoverflowCard.cardH * 0.84 + 22 - parent.textLift; width: parent.width - 2 * parent.textInset
                            text: itemData.subtitle || ""; color: root.mutedColor
                            font.pixelSize: root.largeUI ? root.uiLarge(11) : 9; font.family: root.uiFont; elide: Text.ElideRight
                        }
                        // §15.8 touch-point feedback dot.
                        Rectangle {
                            x: browseCoverflowTouch.x + browseCoverflowTouch.mouseX - width / 2; y: browseCoverflowTouch.y + browseCoverflowTouch.mouseY - height / 2
                            width: 10 + 24 * Math.min(1, browseCoverflowHoldMs / 500); height: width; radius: width / 2; color: root.accentColor
                            visible: browseCoverflowTouch.pressed
                            opacity: 0.6 * Math.min(1, browseCoverflowHoldMs / 500)
                        }
                        property int browseCoverflowHoldMs: 0
                        Timer {
                            interval: 30; running: browseCoverflowTouch.pressed; repeat: true
                            onTriggered: browseCoverflowHoldMs = Math.min(500, browseCoverflowHoldMs + interval)
                            onRunningChanged: if (!running) browseCoverflowHoldMs = 0
                        }
                        FavoriteHeart {
                            anchors.right: parent.right; anchors.top: parent.top; anchors.margins: 3
                            visible: root.canFavorite(itemData) && !root.providerLocked(itemData)
                            saved: root.isFavorite(itemData)
                            onToggleRequested: root.toggleFavorite(itemData)
                        }
                        MouseArea {
                            id: browseCoverflowTouch
                            z: -1 // status badge can receive taps; ordinary cover taps still reach this area
                            objectName: "browse-coverflow-touch"
                            anchors.fill: parent
                            property bool longPressFired: false
                            pressAndHoldInterval: 500
                            onPressed: longPressFired = false
                            onPressAndHold: {
                                longPressFired = true
                                if (root.ttsEnabled && !root.pending && !!(itemData.capabilities && itemData.capabilities.can_tts) && !!itemData.speech_source_type)
                                    root.speakText(itemData.speech_source_type, itemData.speech_source_ref, itemData.name || itemData.title || "")
                            }
                            onClicked: {
                                if (longPressFired) return
                                if (!browseCoverflowCard.isCentered) { spotifyBrowseCoverflowList.currentIndex = index; return }
                                root.spotifyBrowseItemTapped(itemData, browseCoverflowCard)
                            }
                        }
                        Rectangle {
                            visible: root.podcastOfflineBadgeVisible(itemData)
                            anchors.top: parent.top
                            anchors.right: parent.right
                            anchors.margins: 8
                            width: Math.max(36, offlineCoverflowText.implicitWidth + 14)
                            height: 27
                            radius: root.radiusFactor * 8
                            color: root.panelColor
                            border.width: 2
                            border.color: root.podcastOfflineBadgeColor(itemData)
                            z: 140
                            Text { id: offlineCoverflowText; anchors.centerIn: parent; text: root.podcastOfflineBadgeText(itemData); color: root.podcastOfflineBadgeColor(itemData); font.pixelSize: 10; font.bold: true; font.family: root.uiFont }
                            MouseArea { anchors.fill: parent; enabled: !!itemData.offline_child_manage && itemData.offline_state !== "downloading" && itemData.offline_state !== "queued"; onClicked: root.podcastOfflineAction(itemData) }
                        }
                    }
                }
            }
        }
        Rectangle {
            objectName: "global-status-toast"
            visible: root.transientMessage !== "" &&
                     !(root.galleryView && root.galleryAlbumIndex >= 0 && root.gallerySlideshowRunning)
            anchors.left: parent.left
            anchors.leftMargin: 12
            anchors.right: parent.right
            anchors.rightMargin: 12
            anchors.bottom: playerBar.top
            anchors.bottomMargin: 10
            // Grows upwards, so a longer explanation is not cut off.
            height: Math.max(42, statusToastText.implicitHeight + 20)
            radius: root.radiusFactor * 10
            topLeftRadius: root.visualCorner("dialog", "topLeft", radius)
            topRightRadius: root.visualCorner("dialog", "topRight", radius)
            bottomRightRadius: root.visualCorner("dialog", "bottomRight", radius)
            bottomLeftRadius: root.visualCorner("dialog", "bottomLeft", radius)
            color: root.visualFill(Qt.rgba(104/255, 47/255, 69/255, 1), "dialog")
            border.width: root.visualBorderWidth("dialog", 1)
            border.color: root.visualBorderColor("dialog", "#ffacc9")
            z: 80
            Text {
                id: statusToastText
                objectName: "global-status-toast-text"
                anchors.fill: parent
                anchors.margins: 10
                text: root.transientMessage
                // This toast has a fixed dark-red background, so its text
                // must stay light in EVERY theme (including light/storybook).
                color: "#FFF5F8"
                font.pixelSize: 15
                font.bold: true
                font.family: root.uiFont
                verticalAlignment: Text.AlignVCenter
                wrapMode: Text.WordWrap
                maximumLineCount: 4
                elide: Text.ElideRight
            }
        }

        // Optional overlay owns the entire search UI. Remove this item
        // and MediaSearchOverlay.qml to revert the child-facing feature.
        UsbMediaOverlay {
            id: usbMediaOverlay
            objectName: "usb-media-overlay"
            anchors.fill: parent
            z: 900
            items: root.usbItems
            reading: root.usbReading
            readingText: root.trUi("usb.reading")
            colors: ({card: root.cardColor, panel: root.panelColor, line: root.lineColor, text: root.statusTextColor})
            onChosen: function(item) { root.activateHomeItem(item, null) }
        }

        MediaSearchOverlay {
            id: mediaSearchOverlay
            objectName: "media-search-overlay"
            usbAvailable: root.usbItems.length > 0
            anchors.fill: parent
            z: 110
            apiBase: root.apiBase
            enabledByAdmin: root.mediaSearchEnabled && !root.parentalLocked
            keyboard: mupiKeyboard
            labels: ({ title: root.trUi("search.title"), hint: root.trUi("search.hint"),
                        placeholder: root.trUi("search.placeholder"), empty: root.trUi("search.empty"),
                        more: root.trUi("search.more"), all: root.trUi("search.all"), loading: root.trUi("common.loading"),
                        error: root.trUi("search.error"), local: root.trUi("search.source_local"),
                        online: root.trUi("search.online"), catalogError: root.trUi("search.catalog_error"),
                        sources: root.trUi("search.sources"),
                        types: ({ all: root.trUi("search.type_all"), artist: root.trUi("search.type_artist"),
                                  album: root.trUi("search.type_album"), track: root.trUi("search.type_track"),
                                  playlist: root.trUi("search.type_playlist"), show: root.trUi("search.type_show"),
                                  audiobook: root.trUi("search.type_audiobook"), radio: root.trUi("search.type_radio") }) })
            backgroundColor: root.backgroundColor
            panelColor: root.panelColor
            cardColor: root.cardColor
            lineColor: root.lineColor
            textColor: root.textColor
            mutedColor: root.mutedColor
            accentColor: root.accentColor
            accentTextColor: root.accentTextColor
            fontFamily: root.uiFont
            radiusFactor: root.radiusFactor
            onChosen: function(item) { root.spotifyBrowseItemTapped(item, null) }
            isFavorite: function(item) { return root.isFavorite(item) }
            onFavoriteRequested: function(item) { root.toggleFavorite(item) }
        }
    }

    EffectEngine {
        id: seasonalEffects
        objectName: "seasonal-effects"
        anchors.fill: parent
        z: 150
        allowed: root.startupUIShown && root.backendOnline && !root.displayPanelMissing
                 && (root.displaySleepState === "awake" || root.displaySleepState === "dimmed")
                 && !root.standbyBlack && !root.idlePowerPending && !root.criticalBatteryScreenVisible
                 && !root.parentalLocked && !root.gamesView && !root.tonstudioView
                 && !root.galleryView && !root.coloringBookView && !root.displayPowerMenuOpen
                 && !root.wifiPanelVisible && !root.statusVolumePanelVisible && !root.outputPanelVisible
                 && !root.bluetoothPanelVisible && !root.karaokeViewOpen
        mode: root.seasonalEffectMode
        intensity: root.seasonalEffectIntensity
        calendarDate: root.seasonalEffectDate
        seasons: root.seasonalEffectSeasons
        birthdays: root.seasonalEffectBirthdays
    }

    Item {
        id: sleepTimerDialog
        objectName: "sleep-timer-dialog"
        anchors.fill: parent
        z: cancelOnly ? 930 : 840 // above the lock screen
        visible: opened
        property bool opened: false
        property bool busy: false
        property int selected: -1
        property string pin: ""
        property string errorText: ""
        // While the box is locked a timed power-off can be cancelled, nothing else.
        readonly property bool cancelOnly: root.parentalLocked
        property var actions: ["stop"]
        property string action: "stop"
        property bool ready: false // the box has told which actions it supports
        property int openings: 0
        function open() {
            selected = -1; pin = ""; errorText = ""; busy = false
            actions = ["stop"]; action = "stop"; ready = false; opened = true
            var opening = ++openings
            root.requestJson("GET", "/api/parental-control/touch-sleep", null, function(data) {
                if (opening !== openings) return
                if (data && Array.isArray(data.actions) && data.actions.length > 0) actions = data.actions
                var wanted = root.touchSleepRemaining > 0 ? root.touchSleepAction : String(data && data.action || "stop")
                action = actions.indexOf(wanted) >= 0 ? wanted : "stop"
                ready = true
            }, function() { if (opening === openings) ready = true })
        }
        function close() { opened = false; pin = ""; selected = -1; openings++ }
        function choose(minutes) {
            if (busy) return
            selected = minutes; pin = ""; errorText = ""
            if (!root.touchSleepPINRequired) submit()
        }
        function submit() {
            if (busy || selected < 0) return
            busy = true
            var code = pin
            pin = ""
            var cancelling = selected === 0
            var payload = {minutes:selected,pin:code}
            if (!cancelling) payload.action = action
            root.requestJson("POST", "/api/parental-control/touch-sleep", payload, function(data) {
                busy = false
                root.applyTouchSleepStatus(data)
                close()
                root.refreshInfo()
            }, function(status) {
                busy = false
                errorText = root.trUi(status === 429 ? "profile.locked" : status === 403 ? "profile.incorrect_pin"
                    : cancelling && status === 409 ? "sleep.too_late" : "power.failed")
                if (!root.touchSleepPINRequired) selected = -1
            })
        }
        onVisibleChanged: if (!visible) pin = ""
        Rectangle { anchors.fill: parent; color: "#b0000000"; MouseArea { anchors.fill: parent } }
        Rectangle {
            anchors.centerIn: parent
            width: Math.min(parent.width - 16, 440 * root.uiScale)
            height: Math.min(parent.height - 16, 410 * root.uiScale)
            color: root.panelColor
            border.color: root.lineColor
            radius: 16 * root.uiScale
            Column {
                anchors.fill: parent; anchors.margins: 12 * root.uiScale; spacing: 6 * root.uiScale
                Text {
                    width: parent.width; height: 32 * root.uiScale
                    color: root.statusTextColor; font.bold: true; font.pixelSize: 20 * root.uiScale
                    text: sleepTimerDialog.selected >= 0 ? root.trUi("profile.enter_pin") : root.trUi("sleep.title")
                    horizontalAlignment: Text.AlignHCenter
                    Button {
                        objectName: "alarm-setup-open"
                        anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
                        width: 110 * root.uiScale; height: 34 * root.uiScale
                        visible: root.touchAlarmSetup && !sleepTimerDialog.cancelOnly && sleepTimerDialog.selected < 0
                        text: root.trUi("alarm.title")
                        onClicked: { sleepTimerDialog.close(); root.alarmSetupOpen = true }
                    }
                }
                Text {
                    width: parent.width; height: 28 * root.uiScale
                    color: root.statusTextColor; font.pixelSize: 16 * root.uiScale
                    horizontalAlignment: Text.AlignHCenter
                    text: sleepTimerDialog.errorText || (sleepTimerDialog.selected >= 0 ? "●".repeat(sleepTimerDialog.pin.length) + "○".repeat(4-sleepTimerDialog.pin.length) : "")
                    Row {
                        objectName: "sleep-timer-running"
                        anchors.centerIn: parent
                        spacing: 18 * root.uiScale
                        visible: parent.text === ""
                        Repeater {
                            model: root.runningTimers
                            delegate: Row {
                                required property var modelData
                                spacing: 6 * root.uiScale
                                CategorySymbol { width: 20 * root.uiScale; height: width; anchors.verticalCenter: parent.verticalCenter; ink: root.statusTextColor; symbol: parent.modelData.action }
                                Text { color: root.statusTextColor; font.pixelSize: 16 * root.uiScale; text: Math.ceil(parent.modelData.seconds / 60) + " min" }
                            }
                        }
                    }
                }
                Row {
                    id: sleepActionRow
                    width: parent.width; spacing: 5 * root.uiScale
                    visible: sleepTimerDialog.selected < 0 && !sleepTimerDialog.cancelOnly && sleepTimerDialog.actions.length > 1
                    Repeater {
                        model: sleepTimerDialog.actions
                        delegate: Rectangle {
                            id: sleepActionButton
                            required property string modelData
                            readonly property bool chosen: sleepTimerDialog.action === modelData
                            objectName: "sleep-action-" + modelData
                            width: (sleepActionRow.width - (sleepTimerDialog.actions.length-1)*sleepActionRow.spacing)/sleepTimerDialog.actions.length
                            height: 54 * root.uiScale; radius: 10 * root.uiScale
                            color: chosen ? root.accentColor : root.cardColor
                            border.color: chosen ? root.statusTextColor : root.lineColor
                            border.width: chosen ? 2 : 1
                            Accessible.role: Accessible.RadioButton
                            Accessible.name: root.trUi("sleep.action_" + modelData)
                            Accessible.checked: chosen
                            CategorySymbol {
                                anchors.horizontalCenter: parent.horizontalCenter; y: 6 * root.uiScale
                                width: 22 * root.uiScale; height: width
                                ink: sleepActionLabel.color; symbol: sleepActionButton.modelData
                            }
                            Text {
                                id: sleepActionLabel
                                anchors.bottom: parent.bottom; anchors.bottomMargin: 5 * root.uiScale
                                width: parent.width; horizontalAlignment: Text.AlignHCenter; elide: Text.ElideRight
                                color: sleepActionButton.chosen ? root.accentTextColor : root.statusTextColor
                                font.pixelSize: 14 * root.uiScale
                                text: root.trUi("sleep.action_" + sleepActionButton.modelData)
                            }
                            MouseArea { anchors.fill: parent; enabled: !sleepTimerDialog.busy; onClicked: sleepTimerDialog.action = sleepActionButton.modelData }
                        }
                    }
                }
                Grid {
                    id: sleepPresetGrid
                    width: parent.width; columns: 3; spacing: 5 * root.uiScale
                    visible: sleepTimerDialog.selected < 0 && !sleepTimerDialog.cancelOnly
                    Repeater {
                        model: [15,30,45,60,90,120]
                        delegate: Button {
                            required property int modelData
                            width: (sleepPresetGrid.width - 2*sleepPresetGrid.spacing)/3; height: 46 * root.uiScale
                            text: modelData + " min"
                            enabled: sleepTimerDialog.ready && !sleepTimerDialog.busy
                            onClicked: sleepTimerDialog.choose(modelData)
                        }
                    }
                }
                Row {
                    width: parent.width; spacing: 5 * root.uiScale
                    visible: sleepTimerDialog.selected < 0 && !sleepTimerDialog.cancelOnly
                    SpinBox { id: customSleepMinutes; from: 1; to: 720; value: 30; stepSize: 5; editable: false; width: parent.width * 0.56; height: 44 * root.uiScale }
                    Button { width: parent.width * 0.4; height: 44 * root.uiScale; enabled: sleepTimerDialog.ready && !sleepTimerDialog.busy; text: root.trUi("sleep.start"); onClicked: sleepTimerDialog.choose(customSleepMinutes.value) }
                }
                Button {
                    width: parent.width; height: 44 * root.uiScale
                    objectName: "sleep-timer-cancel"
                    visible: sleepTimerDialog.selected < 0 && root.runningTimers.length > 0
                    enabled: !sleepTimerDialog.busy
                    text: root.trUi(root.touchSleepRemaining > 0 ? "sleep.cancel" : "sleep.cancel_poweroff"); onClicked: sleepTimerDialog.choose(0)
                }
                Grid {
                    id: sleepPINGrid
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: parent.width * 0.8; columns: 3; spacing: 5 * root.uiScale
                    visible: sleepTimerDialog.selected >= 0 && root.touchSleepPINRequired
                    Repeater {
                        model: ["1","2","3","4","5","6","7","8","9","←","0","×"]
                        delegate: Button {
                            required property string modelData
                            width: (sleepPINGrid.width-2*sleepPINGrid.spacing)/3; height: 44 * root.uiScale
                            text: modelData; enabled: !sleepTimerDialog.busy
                            onClicked: {
                                if (modelData === "←") sleepTimerDialog.pin = sleepTimerDialog.pin.slice(0,-1)
                                else if (modelData === "×") sleepTimerDialog.pin = ""
                                else if (sleepTimerDialog.pin.length < 4) {
                                    sleepTimerDialog.pin += modelData
                                    if (sleepTimerDialog.pin.length === 4) sleepTimerDialog.submit()
                                }
                            }
                        }
                    }
                }
                Button { width: parent.width; height: 44 * root.uiScale; enabled: !sleepTimerDialog.busy; text: root.trUi("common.back"); onClicked: sleepTimerDialog.close() }
            }
        }
    }

    // High-contrast central pairing panel, independent of transient toasts.
    Rectangle {
        id: haPairingPanel
        visible: root.haPairingCode !== "" || root.haPairingWaiting
        z: 850
        width: Math.min(root.width - 24 * root.uiScale, 620 * root.uiScale)
        height: 205 * root.uiScale
        anchors.centerIn: parent
        radius: 18 * root.uiScale
        color: "#101827"
        border.width: 3 * root.uiScale
        border.color: "#F5D45F"
        Column {
            anchors.fill: parent
            anchors.margins: 20 * root.uiScale
            spacing: 12 * root.uiScale
            Text { width: parent.width; text: "HOME ASSISTANT"; color: "#F5D45F"; font.bold: true; font.pixelSize: 23 * root.uiScale; font.family: "DejaVu Sans"; horizontalAlignment: Text.AlignHCenter }
            Text { width: parent.width; text: root.haPairingWaiting ? root.trUi("ha.waiting_pairing") : root.haPairingCode.slice(0, 3) + " " + root.haPairingCode.slice(3); color: "#FFFFFF"; font.bold: true; font.pixelSize: (root.haPairingWaiting ? 22 : 68) * root.uiScale; font.family: "DejaVu Sans"; horizontalAlignment: Text.AlignHCenter; elide: Text.ElideRight }
            Text { width: parent.width; text: root.haPairingWaiting ? root.trUi("ha.start") : root.trUi("ha.enter_code"); color: "#F5D45F"; font.pixelSize: 18 * root.uiScale; font.family: "DejaVu Sans"; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.WordWrap }
        }
    }

    Rectangle {
        id: familyPauseScreen
        anchors.fill: parent
        // Hearing quota expiry must not cover the entire box when a separate
        // game quota is active. Media starts still fail at the backend.
        visible: root.parentalControlEnabled && root.parentalLocked
                 && !(root.parentalReason === "daily_limit" && (root.parentalGameLimitsEnabled || (root.photoIndependent && root.photoPolicyAllowed)))
        z: 900
        readonly property bool illustrated: !!root.themeDef.mascotSleeping
        color: root.storybookChrome ? "#EAF7F8" : (illustrated ? root.themeDef.bg : "#111827")

        Row {
            visible: familyPauseScreen.illustrated
            anchors.centerIn: parent
            readonly property bool narrow: parent.width < 600
            readonly property real mascotSize: narrow ? 130 : 220
            width: Math.min(parent.width - (narrow ? 32 : 72), 690)
            height: 230
            spacing: narrow ? 16 : 34
            Image {
                width: parent.mascotSize; height: width
                anchors.verticalCenter: parent.verticalCenter
                source: familyPauseScreen.visible ? (root.themeDef.mascotSleeping || "") : ""
                fillMode: Image.PreserveAspectFit
                smooth: true
                cache: true
            }
            Column {
                width: parent.width - parent.mascotSize - parent.spacing
                anchors.verticalCenter: parent.verticalCenter
                spacing: 12
                Text {
                    width: parent.width
                    text: root.parentalLockTitle()
                    textFormat: Text.PlainText
                    maximumLineCount: 2
                    elide: Text.ElideRight
                    color: root.textColor
                    font.pixelSize: parent.parent.narrow ? 24 : root.largeUI ? root.uiLarge(34) : 30
                    font.bold: true
                    font.family: root.uiFont
                    wrapMode: Text.WordWrap
                }
                Text {
                    width: parent.width
                    text: root.parentalLockMessage()
                    textFormat: Text.PlainText
                    maximumLineCount: 4
                    elide: Text.ElideRight
                    color: root.mutedColor
                    font.pixelSize: parent.parent.narrow ? 15 : root.largeUI ? root.uiLarge(20) : 18
                    font.family: root.uiFont
                    wrapMode: Text.WordWrap
                }
                Rectangle {
                    visible: root.parentalNextText() !== ""
                    width: parent.width
                    height: visible ? 48 : 0
                    radius: height / 2
                    color: root.storybookChrome ? "#FFFFFF" : root.cardColor
                    border.width: 1
                    border.color: "#D6EDF1"
                    Text {
                        anchors.centerIn: parent
                        width: parent.width - 28
                        horizontalAlignment: Text.AlignHCenter
                        text: root.parentalNextText()
                        color: root.textColor
                        wrapMode: Text.WordWrap
                        maximumLineCount: 2
                        font.pixelSize: familyPauseScreen.width < 600 ? 13 : 16
                        font.bold: true
                        font.family: root.uiFont
                        elide: Text.ElideRight
                    }
                }
            }
        }

        Text {
            visible: !familyPauseScreen.illustrated
            anchors.centerIn: parent
            width: parent.width - 80
            height: parent.height - 40
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
            wrapMode: Text.WordWrap
            textFormat: Text.PlainText
            // Own words can be long; the smaller screens shrink them.
            fontSizeMode: Text.Fit
            minimumPixelSize: 13
            text: root.parentalLockTitle() + "\n\n" + root.parentalLockMessage() + (root.parentalNextText() !== "" ? "\n\n" + root.parentalNextText() : "")
            color: "#ffffff"
            font.pixelSize: root.largeUI ? root.uiLarge(28) : 24
            font.bold: true
            font.family: root.uiFont
        }
        MouseArea { anchors.fill: parent }

        // Parents: holding the top left corner shows where the admin page is.
        // Only the plain address; the page asks for the password as ever.
        MouseArea {
            objectName: "lock-qr-corner"
            width: 90; height: 90
            enabled: root.extras.lock_qr === true
            pressAndHoldInterval: root.parentHoldMs
            onPressAndHold: if (root.adminQRCodeUrl() !== "") lockQR.open()
        }

        Loader {
            anchors.fill: parent
            active: familyPauseScreen.visible && root.parentalFinishing !== ""
            sourceComponent: FinishingPanel {
                color: familyPauseScreen.color
                textColor: familyPauseScreen.illustrated ? root.textColor : "#ffffff"
                mutedColor: familyPauseScreen.illustrated ? root.mutedColor : "#cbd5e1"
                fontFamily: root.uiFont
                buttonColor: familyPauseScreen.illustrated ? root.playerControlColor : "#2b3648"
                buttonTextColor: familyPauseScreen.illustrated ? root.playerControlTextColor : "#ffffff"
                heading: root.trUi(root.parentalFinishing === "queue" ? "parental.finishing_album" : "parental.finishing_title")
                title: root.currentDisplayTitle()
                subtitle: root.currentDisplaySubtitle()
                pauseText: root.trUi("parental.stop_now")
                onPauseRequested: {
                    if (root.sendspinDisplayed) root.musicAssistantCommand("pause")
                    else if (root.showSpotifyBar) root.spotifyCommand({"action": "pause"})
                    else root.command({"action": "pause"})
                }
                onVolumeRequested: function(direction) { root.onVolumeStepTapped(direction) }
            }
        }
    }

    // Inside the canvas, not a Popup: the window overlay is neither rotated
    // nor scaled with the display.
    Rectangle {
        id: lockQR
        objectName: "lock-qr"
        anchors.fill: parent
        z: 930
        visible: false
        color: "#b0000000"
        function open() { visible = true; lockQRTimer.restart() }
        function close() { visible = false }
        MouseArea { anchors.fill: parent; onClicked: lockQR.close() }
        Timer { id: lockQRTimer; interval: 60000; onTriggered: lockQR.close() }
        // Unlocked meanwhile: the code leaves with the lock screen.
        Connections { target: familyPauseScreen; function onVisibleChanged() { if (!familyPauseScreen.visible) lockQR.close() } }
        Rectangle {
            anchors.centerIn: parent
            width: Math.min(parent.width - 24, 340); height: lockQRColumn.height + 36
            radius: 14; color: "#ffffff"
            MouseArea { anchors.fill: parent }
            Column {
                id: lockQRColumn
                x: 18; y: 18; width: parent.width - 36
                spacing: 8
                Text { width: parent.width; horizontalAlignment: Text.AlignHCenter; text: root.trUi("lock.parents_title"); color: "#111827"; font.pixelSize: 20; font.bold: true; font.family: root.uiFont }
                Image {
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: Math.max(96, Math.min(parent.width, lockQR.height - 190)); height: width
                    source: lockQR.visible ? root.adminQRCodeUrl() : ""
                    fillMode: Image.PreserveAspectFit; smooth: false; cache: false
                }
                Text { width: parent.width; horizontalAlignment: Text.AlignHCenter; wrapMode: Text.WrapAnywhere; textFormat: Text.PlainText; text: "http://" + root.activeNetworkIPv4() + ":8090/"; color: "#374151"; font.pixelSize: 13; font.family: root.uiFont }
                Button { anchors.horizontalCenter: parent.horizontalCenter; text: root.trUi("lock.close"); onClicked: lockQR.close() }
            }
        }
    }

    // The lock screen must not hide that the box is about to switch off.
    Button {
        objectName: "locked-cancel-poweroff"
        visible: familyPauseScreen.visible && root.touchSleepEnabled && root.timedPoweroffRemaining > 0
        z: 925
        height: 56; leftPadding: 24; rightPadding: 24
        font.pixelSize: root.largeUI ? root.uiLarge(20) : 18
        anchors.horizontalCenter: parent.horizontalCenter; anchors.bottom: parent.bottom; anchors.margins: 14
        text: root.trUi("sleep.cancel_poweroff") + " (" + Math.ceil(root.timedPoweroffRemaining / 60) + " min)"
        onClicked: sleepTimerDialog.open()
    }

    Rectangle {
        visible: familyPauseScreen.visible && root.profileSwitcherVisible
        z: 925
        width:44; height:44; radius:22
        anchors.right:parent.right; anchors.top:parent.top; anchors.margins:14
        color:root.profileColor(); border.color:"#ffffff"; border.width:2
        Text {anchors.centerIn:parent;text:"●";color:"#ffffff";font.pixelSize:20}
        MouseArea {
            anchors.fill:parent; pressAndHoldInterval:3000
            onClicked: if(root.touchProfiles.mode==="tap")profileSwitcher.open()
            onPressAndHold: if(root.touchProfiles.mode==="hold")profileSwitcher.open()
        }
    }
    ProfileSwitcher {
        id: statusPowerPin
        objectName: "status-power-pin"
        pinOnly: true
        z: 950
        language: root.boxLanguage
        backgroundColor: root.backgroundColor
        cardColor: root.cardColor
        textColor: root.textColor
        accentColor: root.accentColor
        onSubmitRequested: function(id, code) { root.checkStatusPowerPin(code) }
    }

    KeyLock {
        objectName: "key-lock"
        z: 946 // above cards and the lock screen, below PIN pads, standby and a ringing alarm
        locked: root.keyLocked
        hintText: root.trUi("keylock.hold")
        fontFamily: root.uiFont
        cardColor: root.cardColor
        textColor: root.textColor
        accentColor: root.accentColor
        onHeld: root.releaseKeys()
    }
    ProfileSwitcher {
        id: keyLockPin
        objectName: "key-lock-pin"
        pinOnly: true
        z: 950
        language: root.boxLanguage
        backgroundColor: root.backgroundColor
        cardColor: root.cardColor
        textColor: root.textColor
        accentColor: root.accentColor
        onSubmitRequested: function(id, code) { root.checkKeyLockPin(code) }
    }

    PhoneCard {
        objectName: "phone-card"
        anchors.fill: parent
        z: 800 // below the lock screen
        phone: root.standbyBlack ? null : root.phoneState
        boxPlaying: root.isCurrentlyPlaying()
        headingText: root.trUi("phone.from")
        pairingText: root.trUi("phone.pairing")
        refusedText: root.trUi("phone.refused")
        fontFamily: root.uiFont
        backgroundColor: root.backgroundColor
        textColor: root.textColor
        mutedColor: root.mutedColor
        buttonColor: root.cardColor
        accentColor: root.accentColor
        onKeyRequested: function(action) {
            root.requestJson("POST", "/api/transport", {"action": action}, function() {}, function() { root.showMessage(root.trUi("common.command_failed")) })
        }
        onVolumeRequested: function(direction) {
            var max = root.currentMaxVolume()
            root.command({"action": "volume", "value": root.volumeStepTarget(Number(root.playerState.volume || 0), max, direction)})
        }
    }

    AddressCard {
        id: addressCard
        objectName: "address-card"
        anchors.fill: parent
        z: 945
        fontFamily: root.uiFont
    }

    ProfileSwitcher {
        id:profileSwitcher
        z:950
        language:root.boxLanguage
        profiles:root.touchProfiles.profiles||[]
        activeId:root.touchProfiles.active||""
        backgroundColor:root.backgroundColor
        cardColor:root.cardColor
        textColor:root.textColor
        accentColor:root.accentColor
        onSubmitRequested: function(id,code) {root.selectTouchProfile(id,code)}
    }

    // Two fingers up or down; one finger keeps swiping and tapping as ever.
    DragHandler {
        objectName: "cover-fullscreen-swipe"
        enabled: root.extras.cover_fullscreen === true && !root.playerView && !root.parentalLocked
        target: null
        minimumPointCount: 2; maximumPointCount: 2
        property real moved: 0
        onActiveTranslationChanged: if (active) moved = activeTranslation.y
        onActiveChanged: if (active) moved = 0; else root.coverSwipe(moved)
    }
    // The second way out, for hands that do not manage two fingers.
    Button {
        objectName: "cover-fullscreen-exit"
        visible: root.coverFullscreen
        z: 800
        width: 44; height: 44
        anchors.top: parent.top; anchors.right: parent.right; anchors.margins: 6
        opacity: 0.75
        background: Rectangle { radius: 22; color: root.playerControlColor }
        contentItem: Label {
            text: "▾"; font.pixelSize: 22; color: root.playerControlTextColor
            horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
        }
        onClicked: root.coverFullscreenWanted = false
    }

    // Only with an own goodbye picture. It is loaded beforehand, so it is
    // there when the box goes down; nothing waits for it.
    Image {
        objectName: "goodbye-screen"
        anchors.fill: parent
        z: 999
        source: root.ownScreenSource("goodbye")
        fillMode: Image.PreserveAspectCrop
        asynchronous: true
        visible: root.poweringOff && status === Image.Ready
    }

    Item {
        id: criticalBatteryScreen
        anchors.fill: parent
        visible: root.criticalBatteryScreenVisible
        z: 1000

        Image {
            anchors.fill: parent
            source: root.ownScreenSource("battery") || "assets/mupi-battery-empty.png"
            fillMode: Image.PreserveAspectCrop
            smooth: true
            cache: true
        }

        MouseArea {
            anchors.fill: parent
            enabled: parent.visible
        }
    }

    MouseArea {
        anchors.fill: parent
        z: 199
        visible: mupiKeyboard.visible
        acceptedButtons: Qt.AllButtons
        onWheel: function(wheel) { wheel.accepted = true }
    }

    MupiKeyboard {
        id: mupiKeyboard
        objectName: "wifi-keyboard"
        z: 200
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        backgroundColor: root.panelColor
        keyColor: root.cardColor
        keyPressedColor: root.lineColor
        accentColor: root.accentColor
        accentPressedColor: root.accentPressedColor
        accentTextColor: root.accentTextColor
        textColor: root.textColor
        mutedColor: root.mutedColor
        uiFont: root.uiFont
        retroTheme: root.retroTheme
        radiusFactor: root.radiusFactor
        onAccepted: {
            if (target === wifiPasswordInput) root.connectSelectedWifi()
            target = null
        }
        onCancelled: {
            if (target === wifiPasswordInput && root.wifiSelectedSaved) {
                root.wifiChangePassword = false
                root.wifiPassword = ""
            }
            target = null
        }
    }

    Rectangle {
        id: screensaverOverlay
        anchors.fill: parent
        z: 4900
        visible: root.screensaverActive
        color: root.screensaverBackground

        onVisibleChanged: {
            if (visible) {
                if (root.screensaverStyle === "photo-gallery") {
                    root.releaseScreensaverWorm()
                    root.galleryScreensaverStart()
                } else {
                    root.resetScreensaverWorm()
                }
            } else {
                root.releaseGalleryScreensaver()
                root.releaseScreensaverWorm()
            }
        }

        // The worm is drawn with plain scene-graph rectangles that only move
        // and re-colour; a Canvas would repaint and re-upload all 800x480 pixels
        // on every step (the dominant cost on a Pi 4).
        Item {
            id: screensaverLayer
            anchors.fill: parent
            visible: !root.galleryScreensaverReady &&
                     (root.screensaverStyle !== "photo-gallery" || root.galleryScreensaverFallback)

            Rectangle {
                id: screensaverFood
                visible: root.screensaverTick >= 0 && root.screensaverWorm !== null && root.screensaverWorm.food >= 0
                color: "#FFFFFF"
                property int inset: Math.max(2, Math.floor(root.screensaverCellSize * 0.22))
                width: Math.max(2, root.screensaverCellSize - inset * 2)
                height: width
                x: root.screensaverTick >= 0 && root.screensaverWorm && root.screensaverWorm.food >= 0
                   ? ScreensaverWorm.cellX(root.screensaverWorm, root.screensaverWorm.food) * root.screensaverCellSize + inset : 0
                y: root.screensaverTick >= 0 && root.screensaverWorm && root.screensaverWorm.food >= 0
                   ? ScreensaverWorm.cellY(root.screensaverWorm, root.screensaverWorm.food) * root.screensaverCellSize + inset : 0
            }

            Repeater {
                // No worm delegates or bindings while photos are loading/shown.
                model: screensaverLayer.visible ? root.screensaverBodyLength : 0
                delegate: Rectangle {
                    // index 0 is the tail, the last delegate is the head.
                    readonly property int cell: root.screensaverTick >= 0 && root.screensaverWorm
                                                ? ScreensaverWorm.cellAt(root.screensaverWorm, index) : 0
                    width: Math.max(2, root.screensaverCellSize - 2)
                    height: width
                    x: root.screensaverWorm
                       ? ScreensaverWorm.cellX(root.screensaverWorm, cell) * root.screensaverCellSize + 1 : 0
                    y: root.screensaverWorm
                       ? ScreensaverWorm.cellY(root.screensaverWorm, cell) * root.screensaverCellSize + 1 : 0
                    opacity: Math.max(0.22, 1 - (root.screensaverBodyLength - 1 - index)
                                              / Math.max(2, root.screensaverBodyLength) * 0.72)
                    // Only rainbow mode reads screensaverHue, so the other colour
                    // modes never re-evaluate this binding while the worm moves.
                    color: root.screensaverSegmentColor(index, root.screensaverBodyLength)
                }
            }

            Rectangle {
                visible: root.screensaverGameOver
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                height: 84
                color: "#A3000000"
                Text {
                    anchors.centerIn: parent
                    color: "#FFFFFF"
                    font.bold: true
                    font.pixelSize: 28
                    font.family: "monospace"
                    text: "GAME OVER  ·  " + String(root.screensaverScore)
                }
            }
        }

        KenBurnsPhoto {
            id: galleryScreensaverImage
            anchors.fill: parent
            portraitZoom: root.galleryPortraitZoom
            visible: root.galleryScreensaverReady && root.screensaverActive
            photoSource: visible && root.galleryScreensaverIndex < root.galleryScreensaverPhotos.length
                ? root.coverUrl(root.galleryScreensaverPhotos[root.galleryScreensaverIndex].url) : ""
            nextPhotoSource: visible ? root.galleryScreensaverNextPhotoURL() : ""
            slideNumber: root.galleryScreensaverIndex
            durationMs: root.gallerySlideshowIntervalSeconds * 1000
            fadeDurationMs: root.gallerySlideshowFadeTenths * 100
            animate: visible && root.gallerySlideshowMotionEnabled && !root.galleryScreensaverLoading &&
                     !root.standbyBlack && root.displaySleepState === "screensaver"
            onPhotoError: {
                if (root.galleryScreensaverReady) root.galleryScreensaverImageError()
            }
        }
        Timer {
            id: galleryScreensaverTimer
            running: root.screensaverActive && root.screensaverStyle === "photo-gallery" &&
                     root.galleryScreensaverReady && !root.galleryScreensaverLoading &&
                     !galleryScreensaverImage.transitionPending &&
                     galleryScreensaverImage.status === Image.Ready
            interval: Math.max(5, root.gallerySlideshowIntervalSeconds) * 1000
            repeat: true
            onTriggered: root.galleryScreensaverNext()
        }
        // Keep the display neutral while the first photo is loading.
        Timer {
            id: galleryScreensaverLoadingTimeout
            interval: 12000
            repeat: false
            running: root.screensaverActive && root.screensaverStyle === "photo-gallery" &&
                     !root.galleryScreensaverReady && !root.galleryScreensaverFallback
            onTriggered: root.galleryScreensaverFail()
        }
        Timer {
            id: screensaverMoveTimer
            running: root.screensaverActive && screensaverLayer.visible
            repeat: true
            interval: root.screensaverTurboSteps > 0
                      ? Math.max(25, Math.round(root.screensaverSpeedMs * 0.28))
                      : root.screensaverSpeedMs
            onTriggered: root.screensaverStep()
        }

        MouseArea {
            anchors.fill: parent
            preventStealing: true
            onPressed: root.wakeDisplay()
        }
    }

    Rectangle {
        id: standbyOverlay
        anchors.fill: parent
        z: 6000
        color: "#000000"
        visible: root.standbyBlack
    }

    Loader {
        objectName: "update-wait-loader"
        anchors.fill: parent
        z: 4000 // above everything to touch, below display sleep, standby and a ringing alarm
        active: root.updateWait !== ""
        sourceComponent: UpdateWait {
            message: root.trUi(root.updateWait === "apps" ? "update.updating_apps" : "update.updating_system_packages")
            hint: root.trUi("update.please_wait")
            fontFamily: root.uiFont
        }
    }

    Rectangle {
        id: displaySleepOverlay
        anchors.fill: parent
        z: 5000
        color: "#000000"
        opacity: 0
        visible: opacity > 0.001
                || root.displaySleepState === "fading-out"
                || root.displaySleepState === "sleeping"
                || root.displaySleepState === "waking"

        Behavior on opacity {
            NumberAnimation {
                duration: root.displaySleepState === "fading-out" ? root.displayFadeOutMs : root.displayFadeInMs
                easing.type: root.displaySleepState === "fading-out" ? Easing.InOutQuad : Easing.OutQuad
            }
        }

        MouseArea {
            anchors.fill: parent
            enabled: parent.visible
            preventStealing: true
            onPressed: root.wakeDisplay()
        }
    }

    // Touch activity for the idle sequences. Covers, player controls, piano
    // keys, game pads and the coloring canvas are MouseAreas that accept
    // their presses, so a handler inside root never sees them (verified with
    // QtTest on Qt 6.8: a root TapHandler only got touches on empty areas).
    // A passive PointHandler in a full-screen item above everything sees
    // every press and drag first and never takes it away from the controls
    // underneath. Touch feedback sounds stay off: this only marks activity.
    Loader {
        anchors.fill: parent
        z: 935 // above the sleep timer, below a ringing alarm
        active: root.alarmSetupOpen && !root.parentalLocked && !root.standbyBlack
        sourceComponent: AlarmSetup { host: root; onClosed: root.alarmSetupOpen = false }
    }
    Loader {
        id: alarmOverlayLoader
        anchors.fill: parent
        z: 90000
        active: root.ringingAlarm !== null
        sourceComponent: AlarmOverlay { host: root; alarm: root.ringingAlarm || ({}) }
    }

    Item {
        id: touchActivityLayer
        anchors.fill: parent
        z: 100000
        PointHandler {
            id: touchActivityHandler
            onActiveChanged: if (active) root.noteTouchActivity()
            onPointChanged: if (active) root.noteTouchActivity()
        }
        Connections {
            target: touchActivityHandler
            function onActiveChanged() {
                if (touchActivityHandler.active) {
                    var p = touchActivityHandler.point.position
                    seasonalEffects.touch(p.x, p.y)
                }
            }
        }
    }

    // Shared cinematic transition. Rendered above all navigation layers,
    // with no frame-level screenshots or shaders (Pi 3 friendly). The art is
    // never parented to a virtualized delegate; layout and scrolling remain
    // untouched. Controls fade in while the cover settles into Player.
    Timer {
        id: coverLaunchTimeout
        interval: 8000
        repeat: false
        onTriggered: if (root.coverLaunchRequested && !root.coverLaunchActive) root.cancelCoverLaunch()
    }
    Item {
        id: coverLaunchLayer
        objectName: "cover-launch-layer"
        anchors.fill: parent
        z: 300
        clip: true
        visible: root.coverLaunchActive || root.coverHandoffVisible || root.coverHandoffFading
        Rectangle {
            anchors.fill: parent
            // Neutral dimming, never a theme-coloured full-screen flash.
            color: "#000000"
            opacity: root.coverLaunchActive && !root.coverLaunchReveal ? 0.17 : 0
            Behavior on opacity { NumberAnimation { duration: 230 } }
        }
        Rectangle {
            id: coverLaunchFlying
            objectName: "cover-launch-flying"
            color: "transparent"
            radius: Math.min(width, height) * 0.055
            clip: true
            opacity: root.coverHandoffFading ? 0 : 1
            Behavior on opacity {
                enabled: root.coverHandoffFading
                NumberAnimation { duration: 230; easing.type: Easing.OutCubic }
            }
            RetryCoverImage {
                id: coverLaunchFlyingImage
                objectName: "cover-launch-artwork"
                anchors.fill: parent
                fallbackSource: ""
                requestedSource: root.coverLaunchEnabled ? root.coverLaunchImage : ""
                asynchronous: true
                cache: true
                smooth: true
                fillMode: Image.PreserveAspectCrop
                onStatusChanged: {
                    if (status === Image.Ready && root.coverLaunchRequested && root.playerLayerShown)
                        Qt.callLater(root.startCoverLaunch)
                }
            }
        }
        // Do not block Player controls while waiting for its cover to load.
        MouseArea { anchors.fill: parent; enabled: root.coverLaunchActive }
    }
    // If the source URL has not decoded after the Player appears, omit
    // the cosmetic effect rather than exposing a coloured empty panel.
    Timer {
        id: coverLaunchArtworkWait
        interval: 450
        repeat: false
        onTriggered: if (root.coverLaunchRequested && !root.coverLaunchActive) root.cancelCoverLaunch()
    }
    // Retain the same texture over the target cover until decoded Player
    // artwork is ready; then fade that texture away before hiding its layer.
    Timer {
        id: coverHandoffFadeTimer
        interval: 260
        repeat: false
        onTriggered: {
            root.coverHandoffFading = false
            // Release the extra decoded artwork only after it has fully
            // faded away; clearing it earlier can expose a blank flash.
            root.coverLaunchImage = ""
        }
    }
    Timer {
        id: coverHandoffPoll
        interval: 80
        repeat: true
        running: root.coverHandoffVisible
        onTriggered: root.checkCoverHandoff()
    }
    SequentialAnimation {
        id: coverLaunchAnimation
        running: false
        ParallelAnimation {
            NumberAnimation { target: coverLaunchFlying; property: "x"; to: (root.width - root.coverLaunchZoomSide) / 2; duration: 320; easing.type: Easing.OutCubic }
            NumberAnimation { target: coverLaunchFlying; property: "y"; to: (root.height - root.coverLaunchZoomSide) / 2; duration: 320; easing.type: Easing.OutCubic }
            NumberAnimation { target: coverLaunchFlying; property: "width"; to: root.coverLaunchZoomSide; duration: 320; easing.type: Easing.OutCubic }
            NumberAnimation { target: coverLaunchFlying; property: "height"; to: root.coverLaunchZoomSide; duration: 320; easing.type: Easing.OutCubic }
        }
        ScriptAction { script: root.coverLaunchReveal = true }
        ParallelAnimation {
            NumberAnimation { target: coverLaunchFlying; property: "x"; to: root.coverLaunchEndX; duration: 410; easing.type: Easing.InOutCubic }
            NumberAnimation { target: coverLaunchFlying; property: "y"; to: root.coverLaunchEndY; duration: 410; easing.type: Easing.InOutCubic }
            NumberAnimation { target: coverLaunchFlying; property: "width"; to: root.coverLaunchEndSide; duration: 410; easing.type: Easing.InOutCubic }
            NumberAnimation { target: coverLaunchFlying; property: "height"; to: root.coverLaunchEndSide; duration: 410; easing.type: Easing.InOutCubic }
        }
        ScriptAction { script: root.settleCoverLaunch() }
    }

    Rectangle {
        id: listeningMenuOverlay
        anchors.fill: parent
        visible: root.listeningMenuItem !== null
        z: 1500
        color: "#A0000000"
        MouseArea {
            anchors.fill: parent
            onClicked: root.listeningMenuItem = null
        }
        Rectangle {
            width: Math.min(parent.width - 50, 390)
            height: 252
            radius: 16
            anchors.centerIn: parent
            color: root.panelColor
            border.color: root.accentColor
            border.width: 2
            Column {
                anchors.fill: parent
                anchors.margins: 14
                spacing: 8
                Text {
                    text: root.trUi("listening.change")
                    color: root.textColor
                    font.family: root.uiFont
                    font.pixelSize: 18
                    font.bold: true
                }
                Text {
                    text: root.listeningMenuItem ? (root.listeningMenuItem.title || root.listeningMenuItem.name || "") : ""
                    color: root.mutedColor
                    font.family: root.uiFont
                    font.pixelSize: 12
                    width: parent.width
                    elide: Text.ElideRight
                }
                Repeater {
                    model: ["completed", "unheard", ""]
                    delegate: Rectangle {
                        id: listeningMenuOption
                        required property string modelData
                        width: parent.width
                        height: 48
                        radius: 10
                        color: menuOptionTouch.pressed ? root.accentColor : root.cardColor
                        Text {
                            anchors.centerIn: parent
                            text: (root.listeningMenuSelection(root.listeningMenuItem) === listeningMenuOption.modelData ? "✓ " : "") +
                                (listeningMenuOption.modelData === "" ? (root.trUi("common.detect_auto")) :
                                (root.boxLanguage === "de" ? (listeningMenuOption.modelData === "completed" ? "Als gehört markieren" : "Als ungehört markieren") :
                                (listeningMenuOption.modelData === "completed" ? "Mark as heard" : "Mark as unheard")))
                            color: root.textColor
                            font.family: root.uiFont
                            font.pixelSize: 14
                        }
                        MouseArea {
                            id: menuOptionTouch
                            anchors.fill: parent
                            onClicked: {
                                var item=root.listeningMenuItem
                                root.listeningMenuItem=null
                                if (item) root.markListening(item, listeningMenuOption.modelData)
                            }
                        }
                    }
                }
            }
        }
    }
}
