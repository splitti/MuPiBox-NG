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
    property double sessionStartedAt: 0
    // Reserve the native chrome only if the host/user enables it. Apps can
    // choose full screen with their own touch-sized Back button.
    property real chromeInset: 74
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
        anchors.fill: parent
        anchors.topMargin: browser.chromeInset
        focus: true
        backgroundColor: browser.backgroundMode === "system" ? "transparent" : "#101e36"
        url: browser.appID
             ? (browser.apiBase + "/plugin-apps/touch?id=" + encodeURIComponent(browser.appID)
                + (browser.backgroundMode === "system" && browser.wallpaperURL
                    ? "&wallpaper=" + encodeURIComponent(browser.wallpaperURL)
                        + "&adjust=" + encodeURIComponent(browser.wallpaperAdjustment)
                    : ""))
             : "about:blank"
        settings.javascriptEnabled: true
        settings.webGLEnabled: false
        settings.localContentCanAccessRemoteUrls: false
        settings.fullScreenSupportEnabled: false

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
        onLoadingChanged: function(info) {
            if (info.status === WebEngineView.LoadStartedStatus) browser.loadedSuccessfully = false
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
                if (browser.appID)
                    console.log("MUPIBOX_PLUGIN_WEB_READY: " + browser.appID)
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
