import QtQuick
import QtQuick.Window
import "NotesLaunchErrors.js" as LaunchErrors

Item {
    id: page
    property string apiBase
    property var guestRequest: null
    property bool receivedImage: false
    property bool closing: false
    property bool requested: false
    property bool showBackButton: true
    property string language: "de"
    property string socketID: ""
    property string failureCode: ""
    property bool displayEnabled: false
    readonly property bool german: language.toLowerCase().startsWith("de")
    signal exitRequested(string reason)

    function makeSocketID() {
        var id = ""
        for (var i = 0; i < 4; i++)
            id += ("00000000" + Math.floor(Math.random() * 4294967296).toString(16)).slice(-8)
        return id
    }
    function stop() {
        startDelay.stop()
        startTimeout.stop()
        closeTimeout.stop()
        closing = false
        var session = guestRequest
        guestRequest = null
        receivedImage = false
        if (session)
            session.abort()
        displayEnabled = false
    }
    function begin() {
        stop()
        failureCode = ""
        socketID = makeSocketID()
        displayEnabled = true
        startDelay.restart()
    }
    function fail(code) {
        if (!requested || failureCode) return
        stop()
        failureCode = code
        errorScroll.contentY = 0
        console.warn("MUPIBOX_NOTES_LAUNCH: code=" + code)
    }
    function leave(reason) {
        stop()
        exitRequested(reason)
    }
    function back() {
        if (closing) return
        if (failureCode || !receivedImage || !display.item || !display.item.closeGuest()) {
            leave("qt_guest_back")
            return
        }
        closing = true
        closeTimeout.restart()
    }
    function launch() {
        if (!requested || failureCode || guestRequest)
            return
        if (!apiBase || !display.item) {
            fail("display_unavailable")
            return
        }
        var session = new XMLHttpRequest()
        guestRequest = session
        session.onreadystatechange = function() {
            if (session.readyState !== XMLHttpRequest.DONE || page.guestRequest !== session)
                return
            page.guestRequest = null
            if (page.closing)
                page.leave("qt_guest_back")
            else if (session.status === 204 && page.receivedImage)
                page.leave("qt_guest_closed")
            else
                page.fail(LaunchErrors.responseCode(session.status, session.responseText))
        }
        startTimeout.restart()
        try {
            session.open("POST", apiBase + "/api/plugin-apps/touch/official.mupi-lost-notes/qt-guest")
            session.setRequestHeader("Content-Type", "application/json")
            session.send(JSON.stringify({socket: socketID}))
        } catch (e) {
            page.fail("launcher_unavailable")
        }
    }
    onRequestedChanged: {
        if (requested) begin()
        else { stop(); failureCode = "" }
    }
    Component.onCompleted: {
        if (requested && !displayEnabled) begin()
    }
    Component.onDestruction: stop()
    Timer { id: startDelay; interval: 180; onTriggered: page.launch() }
    Timer { id: startTimeout; interval: 20000; onTriggered: page.fail("startup_timeout") }
    Timer { id: closeTimeout; interval: 3000; onTriggered: page.leave("qt_guest_back") }

    Rectangle { anchors.fill: parent; color: "#15263f" }
    Text {
        anchors.centerIn: parent
        visible: !page.receivedImage && !page.failureCode
        text: page.german ? "Spiel startet …" : "Starting game …"
        color: "white"; font.pixelSize: 24
    }
    Loader {
        id: display
        anchors.fill: parent
        active: page.displayEnabled && page.Window.window !== null && page.Window.window !== undefined
        visible: page.receivedImage
        sourceComponent: GuestDisplay {
            hostWindow: page.Window.window
            guestSocket: "/run/mupibox-qt/notes-" + page.socketID
            onFirstBuffer: {
                if (!page.requested || !page.displayEnabled || !page.guestRequest) return
                page.receivedImage = true
                startTimeout.stop()
            }
            onDisconnected: {
                if (page.requested && page.receivedImage) {
                    var disconnectedSocket = page.socketID
                    Qt.callLater(function() {
                        if (page.requested && page.displayEnabled && page.socketID === disconnectedSocket)
                            page.leave(page.closing ? "qt_guest_back" : "qt_guest_disconnected")
                    })
                }
            }
        }
    }
    Flickable {
        id: errorScroll
        visible: page.failureCode !== ""
        anchors.fill: parent
        anchors.margins: 12
        clip: true
        contentWidth: width
        contentHeight: Math.max(height, failurePanel.height)
        boundsBehavior: Flickable.StopAtBounds
        Column {
            id: failurePanel
            width: Math.min(parent.width, 620)
            x: (parent.width - width) / 2
            y: Math.max(0, (parent.height - height) / 2)
            spacing: 10
            Text {
                width: parent.width
                text: page.german ? "Spiel konnte nicht gestartet werden" : "Game could not start"
                color: "white"; font.bold: true; font.pixelSize: 22
                wrapMode: Text.WordWrap; horizontalAlignment: Text.AlignHCenter
            }
            Text {
                width: parent.width
                text: LaunchErrors.message(page.failureCode, page.german)
                color: "white"; font.pixelSize: 17
                wrapMode: Text.WordWrap; horizontalAlignment: Text.AlignHCenter
            }
            Text {
                width: parent.width
                text: (page.german ? "Fehlercode: " : "Error code: ") + page.failureCode
                color: "#b9c9de"; font.pixelSize: 13
                wrapMode: Text.WrapAnywhere; horizontalAlignment: Text.AlignHCenter
            }
            Repeater {
                model: [page.german ? "Erneut versuchen" : "Try again", page.german ? "Zurück" : "Back"]
                Rectangle {
                    required property int index
                    required property string modelData
                    objectName: index === 0 ? "notesRetryButton" : "notesErrorBackButton"
                    anchors.horizontalCenter: parent.horizontalCenter
                    width: Math.min(parent.width, 290); height: 44; radius: 8
                    color: "#294767"; border.color: "#b9c9de"
                    Accessible.role: Accessible.Button
                    Accessible.name: modelData
                    Accessible.onPressAction: index === 0 ? page.begin() : page.back()
                    Text { anchors.centerIn: parent; text: parent.modelData; color: "white"; font.pixelSize: 17 }
                    MouseArea { anchors.fill: parent; onClicked: parent.index === 0 ? page.begin() : page.back() }
                }
            }
        }
    }
    Rectangle {
        visible: page.showBackButton && !page.failureCode
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.margins: 10
        width: 54; height: 45; radius: 11
        color: "#ed332c29"; border.width: 2; border.color: "#dfbf89"
        Accessible.role: Accessible.Button
        Accessible.name: page.german ? "Zurück" : "Back"
        Text {
            anchors.centerIn: parent
            text: "‹"; color: "#fff2cc"; font.bold: true; font.pixelSize: 32
        }
        MouseArea { anchors.fill: parent; onClicked: page.back() }
    }
}
