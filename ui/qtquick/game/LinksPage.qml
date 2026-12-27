import QtQuick
import QtQuick.Window
import ".."

// The links app on the touchscreen: approved pages as large tiles. A page runs
// in its own isolated browser; this interface only shows its window and keeps
// the way back, which no page can cover or switch off.
Item {
    id: links
    objectName: "mupibox-links"
    property string apiBase: ""
    property string title: ""
    property var tr: function(key) { return key }
    property bool requested: false
    property var entries: []
    property bool loaded: false
    property string failure: ""
    property var listRequest: null
    // One open page.
    property string socketID: ""
    property var session: null
    property bool displayEnabled: false
    property bool pageVisible: false
    // The browser has been told to go, its window is still connected.
    property bool closing: false
    property string pendingLink: ""
    property string displaySource: "guest/GuestDisplay.qml"
    readonly property bool pageOpen: (displayEnabled && !closing) || pendingLink !== ""
    readonly property int barHeight: 48
    readonly property var tileColors: ["#2f6fb3", "#b3562f", "#2f8f5b", "#8a4fb0", "#a88418", "#b03f6a"]
    signal exitRequested(string reason)

    function failureText(code) {
        switch (code) {
        case "blocked": return links.tr("links.blocked")
        case "memory": return links.tr("links.memory")
        case "page_memory": return links.tr("links.page_memory")
        case "app_unavailable":
        case "permission_required":
        case "not_approved":
        case "runtime_unavailable": return links.tr("links.unavailable")
        }
        return links.tr("links.failed")
    }
    function responseCode(text) {
        try { return String(JSON.parse(text).code || "failed") } catch (error) { return "failed" }
    }
    function load() {
        if (links.listRequest) links.listRequest.abort()
        var request = new XMLHttpRequest()
        links.listRequest = request
        request.onreadystatechange = function() {
            if (request.readyState !== XMLHttpRequest.DONE || links.listRequest !== request) return
            links.listRequest = null
            if (request.status === 200) {
                try { links.entries = JSON.parse(request.responseText).links || [] } catch (error) { links.entries = [] }
                links.loaded = true
            } else {
                links.failure = links.responseCode(request.responseText)
            }
        }
        request.open("GET", links.apiBase + "/api/plugin-apps/touch/links")
        request.send()
    }
    function openPage(id) {
        if (links.pageOpen) return
        links.failure = ""
        if (links.closing) { links.pendingLink = id; return }
        var name = ""
        for (var i = 0; i < 4; i++)
            name += ("00000000" + Math.floor(Math.random() * 4294967296).toString(16)).slice(-8)
        links.socketID = name
        links.displayEnabled = true
        // Loaded on demand: a box without the compositor module still shows
        // the list and can say what is missing.
        display.setSource(links.displaySource, {hostWindow: links.Window.window, guestSocket: "/run/mupibox-qt/links-" + name})
        if (display.status !== Loader.Ready) {
            links.removeDisplay()
            links.failure = "runtime_unavailable"
            return
        }
        startDelay.link = id
        startDelay.restart()
    }
    function startSession(id) {
        if (!links.pageOpen || links.session) return
        var request = new XMLHttpRequest()
        links.session = request
        request.onreadystatechange = function() {
            if (request.readyState !== XMLHttpRequest.DONE || links.session !== request) return
            links.session = null
            var code = request.status === 204 ? "" : links.responseCode(request.responseText)
            links.closePage()
            links.failure = code
        }
        startTimeout.restart()
        request.open("POST", links.apiBase + "/api/plugin-apps/touch/links/open")
        request.setRequestHeader("Content-Type", "application/json")
        request.send(JSON.stringify({socket: links.socketID, link: id}))
    }
    // Closing the request ends the browser, whatever the page is doing. The
    // display must outlive it: removing the compositor below a connected
    // window takes the whole interface down.
    function closePage() {
        links.pendingLink = ""
        startDelay.stop()
        startTimeout.stop()
        links.pageVisible = false
        var request = links.session
        links.session = null
        if (links.displayEnabled && !links.closing) {
            links.closing = true
            if (display.item && display.item.guestToplevel) closeTimeout.restart()
            else removeDelay.restart()
        }
        if (request) {
            // Aborting alone keeps the connection open and the browser alive.
            var end = new XMLHttpRequest()
            end.open("POST", links.apiBase + "/api/plugin-apps/touch/guests/close")
            end.setRequestHeader("Content-Type", "application/json")
            end.send(JSON.stringify({socket: links.socketID}))
            request.abort()
        }
    }
    function removeDisplay() {
        closeTimeout.stop()
        removeDelay.stop()
        display.source = ""
        links.displayEnabled = false
        links.closing = false
        var next = links.pendingLink
        links.pendingLink = ""
        if (next) links.openPage(next)
    }
    function back() {
        if (links.pageOpen) { links.closePage(); return }
        if (links.failure && links.loaded) { links.failure = ""; return }
        links.exitRequested("links_back")
    }
    onRequestedChanged: {
        links.closePage()
        links.failure = ""
        links.entries = []
        links.loaded = false
        if (requested) links.load()
        else if (links.listRequest) { var request = links.listRequest; links.listRequest = null; request.abort() }
    }
    Component.onDestruction: if (links.session) links.session.abort()
    Timer { id: startDelay; property string link: ""; interval: 180; onTriggered: links.startSession(link) }
    Timer {
        id: startTimeout
        interval: 30000
        onTriggered: { links.closePage(); links.failure = "failed" }
    }
    // Some frames for the renderer to let go of the last picture.
    Timer { id: removeDelay; interval: 300; onTriggered: links.removeDisplay() }
    // The agent kills a browser that does not stop after two seconds.
    Timer { id: closeTimeout; interval: 10000; onTriggered: links.removeDisplay() }

    Rectangle { anchors.fill: parent; color: "#101e36" }

    GridView {
        id: grid
        objectName: "linksGrid"
        anchors { fill: parent; topMargin: links.barHeight + 14; leftMargin: 20; rightMargin: 8 }
        visible: !links.pageOpen && !links.failure
        clip: true
        cellWidth: Math.floor(width / 4)
        cellHeight: 180
        model: links.entries
        delegate: Item {
            id: cell
            required property int index
            required property var modelData
            width: grid.cellWidth
            height: grid.cellHeight
            Rectangle {
                anchors { fill: parent; rightMargin: 12; bottomMargin: 12 }
                radius: 16
                color: links.tileColors[cell.index % links.tileColors.length]
                border.color: tap.pressed ? "white" : "transparent"
                border.width: 3
                Accessible.role: Accessible.Button
                Accessible.name: cell.modelData.title
                Accessible.onPressAction: links.openPage(cell.modelData.id)
                CategorySymbol {
                    anchors { top: parent.top; topMargin: 16; horizontalCenter: parent.horizontalCenter }
                    width: 72; height: 72
                    symbol: cell.modelData.symbol || "globe"
                }
                Text {
                    anchors { left: parent.left; right: parent.right; bottom: parent.bottom; margins: 10 }
                    height: 52
                    text: cell.modelData.title
                    textFormat: Text.PlainText
                    color: "white"
                    font.pixelSize: 19
                    font.bold: true
                    wrapMode: Text.Wrap
                    maximumLineCount: 2
                    elide: Text.ElideRight
                    horizontalAlignment: Text.AlignHCenter
                    verticalAlignment: Text.AlignVCenter
                }
                MouseArea { id: tap; anchors.fill: parent; onClicked: links.openPage(cell.modelData.id) }
            }
        }
    }

    Loader {
        id: display
        objectName: "linksDisplay"
        anchors.fill: parent
        // Covered instead of hidden: a hidden item keeps its last picture.
        z: links.pageVisible ? 0 : -1
        enabled: links.pageVisible
    }
    Connections {
        target: display.item
        function onFirstBuffer() {
            if (!links.session) return
            links.pageVisible = true
            startTimeout.stop()
        }
        function onDisconnected() { if (links.closing) removeDelay.restart() }
    }

    Text {
        objectName: "linksMessage"
        anchors.centerIn: parent
        width: Math.min(parent.width - 60, 620)
        visible: text !== ""
        text: links.pageVisible ? "" : links.failure ? links.failureText(links.failure)
              : links.pageOpen ? links.tr("links.opening")
              : links.loaded && links.entries.length === 0 ? links.tr("links.empty") : ""
        color: "white"
        font.pixelSize: 21
        wrapMode: Text.WordWrap
        horizontalAlignment: Text.AlignHCenter
    }

    // The browser window leaves this corner free, see LinksBrowser.qml.
    Rectangle {
        visible: !links.pageVisible
        width: parent.width
        height: links.barHeight
        color: "#1e2d44"
        Text {
            anchors { fill: parent; leftMargin: 170; rightMargin: 170 }
            text: links.title
            textFormat: Text.PlainText
            color: "white"
            font { pixelSize: 21; bold: true }
            elide: Text.ElideRight
            horizontalAlignment: Text.AlignHCenter
            verticalAlignment: Text.AlignVCenter
        }
    }
    Rectangle {
        objectName: "linksBackButton"
        z: 5
        width: 160
        height: links.barHeight
        color: leave.pressed ? "#4d8cff" : "#33507a"
        Accessible.role: Accessible.Button
        Accessible.name: backLabel.text
        Accessible.onPressAction: links.back()
        BackArrow { x: 10; anchors.verticalCenter: parent.verticalCenter; width: 28; height: 28 }
        Text {
            id: backLabel
            anchors { fill: parent; leftMargin: 44; rightMargin: 6 }
            text: links.pageOpen ? links.tr("links.overview") : links.tr("links.back")
            color: "white"
            font { pixelSize: 18; bold: true }
            fontSizeMode: Text.HorizontalFit
            minimumPixelSize: 12
            verticalAlignment: Text.AlignVCenter
        }
        MouseArea { id: leave; anchors.fill: parent; onClicked: links.back() }
    }
}
