import QtQuick
import QtWebEngine

// Lazily loaded by App.qml only while an installed community app is in use.
// The Chromium/WebEngine subprocess is never required for the normal player,
// the classic QML games or the initial touch-screen boot.
Item {
    id: browser
    objectName: "mupibox-community-webview"
    property string apiBase: "http://127.0.0.1:8090"
    property string appID: ""
    property string appTitle: ""
    property string language: "de"
    readonly property bool german: language.toLowerCase().startsWith("de")
    property string loadError: ""
    property bool loadedSuccessfully: false
    // Names this page towards the core. Taking the page down can cut off its
    // own goodbye; without one the app would count as open for two hours.
    readonly property string viewName: Date.now().toString(36) + Math.random().toString(36).slice(2, 12)
    Component.onDestruction: {
        if (!appID) return
        var xhr = new XMLHttpRequest()
        xhr.open("POST", apiBase + "/api/plugin-apps/touch/" + encodeURIComponent(appID) + "/closed?view=" + viewName, true)
        xhr.send("")
    }
    property double sessionStartedAt: 0
    property double loadStartedMs: 0
    property bool rendererFailed: false
    // Diagnostic only: a late Qt timer can indicate event-loop pressure,
    // but does not prove that the Chromium renderer itself stalled.
    Timer {
        interval: 1000
        repeat: true
        running: browser.visible && browser.appID !== ""
        property double previousTickMs: 0
        property double lastReportMs: 0
        onRunningChanged: {
            previousTickMs = running ? Date.now() : 0
            lastReportMs = 0
        }
        onTriggered: {
            var now = Date.now()
            var gap = now - previousTickMs
            previousTickMs = now
            if (gap >= 1500 && gap <= 60000 &&
                    (lastReportMs === 0 || now - lastReportMs >= 30000 || now < lastReportMs)) {
                lastReportMs = now
                console.warn("MUPIBOX_PLUGIN_UI_TIMER_GAP: app=" + browser.appID + " gap_ms=" + gap)
            }
        }
    }
    // Reserve the native chrome only if the host/user enables it. Apps can
    // choose full screen with their own touch-sized Back button.
    property real chromeInset: 74
    property real renderScale: 1
    property string backgroundMode: "system"
    property color hostBackgroundColor: "#09182b"
    property string wallpaperURL: ""
    property int wallpaperAdjustment: 0
    signal exitRequested(string reason)
    function notifyTimer(slot) {
        if (!loadedSuccessfully || (slot !== 1 && slot !== 2)) return
        // A scheduled launch may arrive after the host token has expired.
        // The freshly opened app discovers the due slot through timer.list.
        if (Date.now() - sessionStartedAt >= 2 * 60 * 60 * 1000) { page.reload(); return }
        page.runJavaScript("window.dispatchEvent(new CustomEvent('mupi-timer-due',{detail:" + String(slot) + "}))")
    }
    Keys.onEscapePressed: browser.exitRequested("qt_escape")
    Keys.onBackPressed: browser.exitRequested("qt_back")

    // In system mode the root App.qml already paints the selected theme,
    // including its wallpaper and brightness adjustment, underneath this
    // WebEngine item. An opaque host-color rectangle here used to cover it.
    // Keep a neutral fill only for apps explicitly opting into app mode.
    Rectangle {
        anchors.fill: parent
        visible: browser.backgroundMode === "app"
        color: "#101e36"
    }
    WebEngineView {
        id: page
        objectName: "mupibox-community-webengine"
        // The parent canvas is scaled for layout. Give Chromium a larger
        // viewport before compositing, then compensate inside that canvas.
        // Match the browser zoom to keep the app's logical viewport and
        // touch-target sizes the same.
        y: browser.chromeInset
        width: browser.width * browser.renderScale
        height: Math.max(0, browser.height - browser.chromeInset) * browser.renderScale
        transformOrigin: Item.TopLeft
        scale: 1 / browser.renderScale
        zoomFactor: browser.renderScale
        focus: true
        backgroundColor: browser.backgroundMode === "system" ? "transparent" : "#101e36"
        url: browser.appID
             ? (browser.apiBase + "/plugin-apps/touch?id=" + encodeURIComponent(browser.appID)
                + "&view=" + browser.viewName
                + (browser.backgroundMode === "system" && browser.wallpaperURL
                    ? "&wallpaper=" + encodeURIComponent(browser.wallpaperURL)
                        + "&adjust=" + encodeURIComponent(browser.wallpaperAdjustment)
                    : ""))
             : "about:blank"
        // App sound goes through the host bridge (audio.note, audio.sample.*,
        // audio.music.*), which applies the box limits. Chromium itself has
        // no route into the box's PipeWire bus: without one it falls back to
        // the ALSA default device, which on many boxes is the sound card
        // itself. HTML audio and WebAudio would then play past the box
        // volume, the maximum volume and the headphone limit. Mute it.
        audioMuted: true
        settings.javascriptEnabled: true
        settings.webGLEnabled: false
        settings.localContentCanAccessRemoteUrls: false
        settings.fullScreenSupportEnabled: false

        // Qt 6.8 WebEngine's default native selection handles can crash
        // the embedded EGLFS UI on a long press, before the menu signal.
        // Use an ordinary in-scene handle and suppress browser chrome;
        // the app still receives its normal touch/pointer events.
        touchHandleDelegate: Component {
            Rectangle {
                width: 18
                height: 18
                radius: 9
                color: "#3b82f6"
                border.color: "white"
                border.width: 1
            }
        }
        onContextMenuRequested: function(request) {
            request.accepted = true
        }
        onTouchSelectionMenuRequested: function(request) {
            request.accepted = true
        }

        onNavigationRequested: function(request) {
            // The top-level browser is the trusted *local* runner. The
            // app itself is sandboxed in an opaque-origin child iframe.
            var raw = request.url.toString()
            var home = browser.apiBase + "/plugin-apps/touch?id="
            if (raw === "about:blank") return
            if (raw.indexOf(browser.apiBase + "/plugin-apps/touch-exit") === 0) {
                request.action = WebEngineNavigationRequest.IgnoreRequest
                browser.exitRequested("web_app_exit")
                return
            }
            if (raw.indexOf(home) !== 0 &&
                    raw.indexOf(browser.apiBase + "/api/plugin-apps/assets/") !== 0 &&
                    raw.indexOf(browser.apiBase + "/api/plugin-apps/touch/") !== 0) {
                console.warn("MUPIBOX_PLUGIN_NAV_BLOCKED: " + raw.substring(0, 120))
                request.action = WebEngineNavigationRequest.IgnoreRequest
            }
        }
        onRenderProcessTerminated: function(terminationStatus, exitCode) {
            if (!browser.appID) return
            browser.loadedSuccessfully = false
            browser.rendererFailed = true
            browser.loadError = browser.german
                ? "App-Darstellung beendet. Tippen, um zum Menü zurückzukehren."
                : "App renderer stopped. Tap to return to the menu."
            console.warn("MUPIBOX_PLUGIN_RENDER_TERMINATED: app=" + browser.appID
                         + " status=" + Number(terminationStatus) + " exit=" + Number(exitCode))
            // Do not automatically reload an app and discard unsaved state or
            // create an endless crash/reload loop. Offer a way back instead.
        }
        onLoadingChanged: function(info) {
            if (browser.rendererFailed) return
            if (info.status === WebEngineView.LoadStartedStatus) {
                browser.loadedSuccessfully = false
                browser.loadStartedMs = Date.now()
            }
            if (info.status === WebEngineView.LoadFailedStatus) {
                browser.loadedSuccessfully = false
                browser.loadError = browser.german
                    ? "App konnte nicht geladen werden. Bitte im Admin prüfen."
                    : "The app could not be loaded. Check the Admin panel."
                console.warn("MUPIBOX_PLUGIN_LOAD_FAILED: " + String(info.errorString))
            } else if (info.status === WebEngineView.LoadSucceededStatus) {
                browser.loadError = ""
                browser.loadedSuccessfully = !!browser.appID && String(info.url).indexOf(browser.apiBase + "/plugin-apps/touch?id=") === 0
                browser.sessionStartedAt = Date.now()
                page.forceActiveFocus()
                if (browser.loadedSuccessfully) {
                    var elapsed = browser.loadStartedMs > 0 ? Math.max(0, Date.now() - browser.loadStartedMs) : -1
                    console.log("MUPIBOX_PLUGIN_WEB_READY: " + browser.appID)
                    console.log("MUPIBOX_PLUGIN_LOAD_TIMING: app=" + browser.appID + " load_ms=" + elapsed)
                }
            }
        }
    }

    Rectangle {
        visible: browser.loadError !== ""
        anchors.centerIn: parent
        width: Math.min(parent.width - 60, 590)
        height: 170
        z: 4
        color: "#1e2d44"
        radius: 16
        border.color: "#c7745f"
        MouseArea {
            anchors.fill: parent
            enabled: browser.rendererFailed
            onClicked: browser.exitRequested("renderer_terminated")
        }
        Text {
            anchors.fill: parent
            anchors.margins: 15
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
            wrapMode: Text.WordWrap
            color: "white"
            font.pixelSize: 20
            text: browser.loadError
        }
    }
}
