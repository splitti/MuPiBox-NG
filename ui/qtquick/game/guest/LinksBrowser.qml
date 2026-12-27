import QtQuick
import QtQuick.Window
import QtWebEngine

// Runs inside the isolated browser service, never inside the touch interface.
// The network filter outside decides what can be reached at all; this page
// keeps a child on the approved site and refuses everything a page may ask for.
Window {
    id: window
    objectName: "mupibox-links-browser"
    property string startUrl: ""
    property var pageHosts: []
    property string language: "de"
    visible: true
    width: 800
    height: 480
    color: "white"

    function mayVisit(address) {
        var match = /^https:\/\/([^\/?#@:]+)(?::443)?(?:[\/?#]|$)/.exec(String(address).toLowerCase())
        return !!match && window.pageHosts.indexOf(match[1]) >= 0
    }

    WebEngineProfile {
        id: privateProfile
        offTheRecord: true
        httpCacheType: WebEngineProfile.MemoryHttpCache
        httpCacheMaximumSize: 16 * 1024 * 1024
        httpAcceptLanguage: window.language
        onDownloadRequested: function(download) { download.cancel() }
        onPresentNotification: function(notification) { notification.close() }
    }
    // The left part belongs to the touch interface: its way back lies there.
    Rectangle {
        id: bar
        width: parent.width
        height: 48
        color: "#1e2d44"
        Text {
            anchors { fill: parent; leftMargin: 176; rightMargin: 128 }
            text: page.title
            textFormat: Text.PlainText
            color: "white"
            font.pixelSize: 17
            elide: Text.ElideRight
            verticalAlignment: Text.AlignVCenter
        }
        Repeater {
            model: 2
            Rectangle {
                id: step
                required property int index
                readonly property bool possible: index === 0 ? page.canGoBack : page.canGoForward
                x: bar.width - (index === 0 ? 116 : 58)
                y: 4
                width: 54
                height: 40
                radius: 10
                color: stepTap.pressed ? "#4d8cff" : "#33507a"
                opacity: possible ? 1 : 0.35
                // Drawn, because a small system may not have a font for arrows.
                Canvas {
                    anchors.centerIn: parent
                    width: 20
                    height: 22
                    onPaint: {
                        var pen = getContext("2d")
                        pen.strokeStyle = "white"
                        pen.lineWidth = 4
                        pen.lineCap = "round"
                        pen.lineJoin = "round"
                        pen.beginPath()
                        pen.moveTo(step.index === 0 ? 14 : 6, 3)
                        pen.lineTo(step.index === 0 ? 6 : 14, 11)
                        pen.lineTo(step.index === 0 ? 14 : 6, 19)
                        pen.stroke()
                    }
                }
                MouseArea {
                    id: stepTap
                    anchors.fill: parent
                    enabled: step.possible
                    onClicked: step.index === 0 ? page.goBack() : page.goForward()
                }
            }
        }
        Rectangle {
            anchors.bottom: parent.bottom
            visible: page.loading
            width: parent.width * page.loadProgress / 100
            height: 3
            color: "#4d8cff"
        }
    }
    WebEngineView {
        id: page
        anchors { fill: parent; topMargin: bar.height }
        profile: privateProfile
        url: window.startUrl
        focus: true
        // Without a route into the box's sound path a page would play past
        // the volume limits. Pages therefore stay silent.
        audioMuted: true
        settings.pluginsEnabled: false
        settings.webGLEnabled: false
        settings.localContentCanAccessRemoteUrls: false
        settings.localContentCanAccessFileUrls: false
        settings.javascriptCanOpenWindows: false
        settings.javascriptCanAccessClipboard: false
        settings.fullScreenSupportEnabled: false
        settings.screenCaptureEnabled: false
        settings.dnsPrefetchEnabled: false
        settings.playbackRequiresUserGesture: true

        // Qt's own selection handles can crash the embedded window.
        touchHandleDelegate: Component {
            Rectangle { width: 18; height: 18; radius: 9; color: "#3b82f6"; border.color: "white"; border.width: 1 }
        }
        onContextMenuRequested: function(request) { request.accepted = true }
        onTouchSelectionMenuRequested: function(request) { request.accepted = true }
        onNavigationRequested: function(request) {
            if (request.isMainFrame && !window.mayVisit(request.url)) request.reject()
        }
        // Links that open a new window stay in this one if they may.
        onNewWindowRequested: function(request) {
            if (window.mayVisit(request.requestedUrl)) page.url = request.requestedUrl
        }
        onPermissionRequested: function(permission) { permission.deny() }
        onCertificateError: function(error) { error.rejectCertificate() }
        onAuthenticationDialogRequested: function(request) { request.accepted = true; request.dialogReject() }
        onJavaScriptDialogRequested: function(request) { request.accepted = true; request.dialogReject() }
        onFileDialogRequested: function(request) { request.accepted = true; request.dialogReject() }
        onColorDialogRequested: function(request) { request.accepted = true; request.dialogReject() }
        onRegisterProtocolHandlerRequested: function(request) { request.reject() }
        onRenderProcessTerminated: function(status, code) { Qt.exit(3) }
        onJavaScriptConsoleMessage: function(level, message, line, source) {}
    }
}
