import QtQuick 2.15
import QtQuick.Window 2.15
import "UiStrings.js" as UiStrings

Window {
    id: root
    visible: true
    visibility: Window.FullScreen
    width: 800
    height: 480
    // Standalone updater runs outside App.qml. Keep its status/rollback
    // controls on the SAME responsive logical grid as the entire box.
    readonly property real updateScale: Math.max(0.01,Math.min(orientedScene.width/800,orientedScene.height/480))
    color: c64 ? "#17155f" : "#160a24"
    flags: Qt.FramelessWindowHint
    property bool c64: false
    property int contentRotation: 0
    function loadOrientation() {
        var req = new XMLHttpRequest()
        req.onreadystatechange = function() {
            if (req.readyState !== XMLHttpRequest.DONE || req.status !== 200) return
            try {
                var angle = Number(JSON.parse(req.responseText).rotation || 0)
                root.contentRotation = (angle === 90 || angle === 180 || angle === 270) ? angle : 0
            } catch (e) {}
        }
        req.open("GET", "file:///var/lib/mupibox-ng/updates/display-orientation.json")
        req.send()
    }
    property string language: "en"
    property string mode: "update"
    property string state: "running"
    property string stage: "preparing"
    property int progress: -1
    property string targetVersion: ""
    property string detailMessage: ""
    property string errorText: ""

    function trUi(key) { return UiStrings.text(language,key) }
    function stageText(value) {
        if (root.mode === "dietpi") {
            if (root.state === "failed" || root.state === "interrupted")
                return trUi("update.dietpi_update_failed")
            if (root.state === "completed")
                return root.targetVersion === ""
                    ? trUi("update.dietpi_check_complete")
                    : trUi("update.dietpi_update_complete")
            return root.targetVersion === ""
                ? trUi("update.checking_dietpi_update")
                : trUi("update.updating_dietpi")
        }
        if (root.mode === "os") {
            if (root.state === "failed") return trUi("update.package_update_failed")
            if (root.state === "ready") return trUi("update.package_check_completed")
            if (root.state === "completed") return trUi("update.packages_updated")
            return root.targetVersion === "check"
                ? trUi("update.checking_system_packages")
                : trUi("update.updating_system_packages")
        }
        if (value === "downloading") return trUi("update.downloading_release")
        if (value === "verifying") return trUi("update.verifying_checksum")
        if (value === "backing_up") return trUi("update.creating_safety_backup")
        if (value === "staging") return trUi("update.preparing_release")
        if (value === "installing") return root.mode === "install"
                ? trUi("update.installing_mupibox")
                : trUi("update.activating_new_version")
        if (value === "migrating") return trUi("update.migrating_data")
        if (value === "restarting") return trUi("update.restarting_services")
        if (value === "health_check") return root.mode === "install"
                ? trUi("update.checking_installation")
                : trUi("update.checking_new_version")
        if (value === "rollback") return trUi("update.restoring_previous_version")
        if (value === "complete") return root.mode === "install"
                ? trUi("update.installation_complete")
                : trUi("update.update_complete")
        if (value === "failed") return root.mode === "install"
                ? trUi("update.installation_failed")
                : trUi("update.update_failed")
        return trUi("update.preparing_mupibox")
    }

    function loadMeta() {
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE || xhr.status !== 200) return
            try {
                var data = JSON.parse(xhr.responseText)
                root.c64 = data.theme === "arcade-8bit"
                if (data.language) root.language = data.language
                if (data.mode) root.mode = data.mode
            } catch (e) {}
        }
        xhr.open("GET", "file:///var/lib/mupibox-ng/updates/display-meta.json")
        xhr.send()
    }

    function loadStatus() {
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE || xhr.status !== 200) return
            try {
                var data = JSON.parse(xhr.responseText)
                root.state = data.state || "running"
                root.stage = data.stage || "preparing"
                root.progress = (typeof data.progress === "number") ? data.progress : -1
                root.targetVersion = root.mode === "os" ? "" : (data.target_version || "")
                root.detailMessage = (root.mode === "os" || root.mode === "dietpi") ? (data.step || "") : (data.message || "")
                root.errorText = data.error || ""
            } catch (e) {}
        }
        xhr.open("GET", root.mode === "dietpi"
            ? "file:///var/lib/mupibox-dietpi-updates/status.json"
            : root.mode === "os"
            ? "file:///var/lib/mupibox-os-updates/status.json"
            : "file:///var/lib/mupibox-ng/updates/status.json")
        xhr.send()
    }

    Component.onCompleted: { loadOrientation(); loadMeta(); loadStatus() }
    Timer { interval: 350; running: true; repeat: true; onTriggered: root.loadStatus() }

    Item {
        id: orientedScene
        anchors.centerIn: parent
        width: root.contentRotation === 90 || root.contentRotation === 270 ? root.height : root.width
        height: root.contentRotation === 90 || root.contentRotation === 270 ? root.width : root.height
        rotation: root.contentRotation

    Image {
        anchors.fill: parent
        // The parents' own picture, if there is one.
        property bool fallback: false
        source: fallback ? "assets/mupi-install.jpg" : "file:///var/lib/mupibox-ng/own-update.jpg"
        cache: false
        onStatusChanged: if (status === Image.Error && !fallback) fallback = true
        fillMode: Image.PreserveAspectCrop
        opacity: status === Image.Ready ? 1 : 0
    }

    Rectangle {
        anchors.fill: parent
        color: root.c64 ? "#18165c" : "#120818"
        opacity: root.c64 ? 0.08 : 0.05
    }

    Item {
        id: updateCanvas
        objectName:"mupibox-update-canvas"
        width:800;height:480
        anchors.centerIn:parent
        scale:root.updateScale
        Rectangle {
            x: 42; width: parent.width - 84
            y: parent.height - 116; height: 84
            radius: root.c64 ? 0 : 16
            color: root.c64 ? "#282477" : "#b0101a24"
            border.width: 2
            border.color: root.c64 ? "#9994ff" : "#66ffffff"

            Text {
                id: statusText
                anchors.left: parent.left
                anchors.right: waitDots.left
                anchors.top: parent.top
                anchors.topMargin: 10
                anchors.leftMargin: 18
                anchors.rightMargin: 10
                text: root.stageText(root.stage) + (root.targetVersion ? "  ·  " + root.targetVersion : "")
                color: (root.state === "failed" || root.state === "interrupted") ? "#ffb3bd"
                      : (root.state === "ready" || root.state === "completed") ? "#a3f2bf" : "white"
                font.pixelSize: root.c64 ? 15 : 18
                font.family: root.c64 ? "monospace" : "sans-serif"
                font.bold: true
                elide: Text.ElideRight
            }

            // A long package can hold the same percentage for minutes.
            WaitDots {
                id: waitDots
                anchors.right: progressText.left
                anchors.rightMargin: progressText.text === "" ? 0 : 12
                anchors.verticalCenter: statusText.verticalCenter
                size: 7
                color: root.c64 ? "#ffcf4a" : "#ff5cb7"
                visible: root.state === "running"
            }

            Text {
                id: progressText
                anchors.right: parent.right
                anchors.rightMargin: 18
                anchors.verticalCenter: statusText.verticalCenter
                text: root.progress >= 0 ? Math.max(0, Math.min(100, root.progress)) + "%" : ""
                color: "white"
                font.pixelSize: root.c64 ? 14 : 17
                font.family: root.c64 ? "monospace" : "sans-serif"
                font.bold: true
            }

            Text {
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: statusText.bottom
                anchors.topMargin: 2
                anchors.leftMargin: 18
                anchors.rightMargin: 18
                text: (root.state === "running" ? trUi("update.please_wait") : "")
                      + (root.state === "running" && root.detailMessage !== "" ? "  ·  " : "") + root.detailMessage
                visible: text !== ""
                color: "#ddffffff"
                font.pixelSize: root.c64 ? 10 : 12
                font.family: root.c64 ? "monospace" : "sans-serif"
                elide: Text.ElideRight
            }

            Rectangle {
                id: track
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.bottom: parent.bottom
                anchors.margins: 18
                height: 12
                radius: root.c64 ? 0 : 6
                color: "#55000000"
                border.width: 1
                border.color: "#88ffffff"
                clip: true

                Rectangle {
                    height: parent.height
                    width: root.progress >= 0 ? parent.width * Math.max(0, Math.min(100, root.progress)) / 100
                                              : parent.width * 0.28
                    x: root.progress >= 0 ? 0 : ((anim.value * (parent.width + width)) - width)
                    radius: root.c64 ? 0 : 6
                    color: root.c64 ? "#ffcf4a" : "#ff5cb7"
                }
                NumberAnimation {
                    id: anim
                    target: anim
                    property: "value"
                    property real value: 0
                    from: 0; to: 1; duration: 1250
                    loops: Animation.Infinite
                    running: root.progress < 0 && root.state === "running"
                }
            }
        }

        Text {
            visible: root.state === "failed" && root.errorText !== ""
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.bottomMargin: 8
            horizontalAlignment: Text.AlignHCenter
            text: root.errorText
            color: "#ffd0d0"
            font.pixelSize: 11
            elide: Text.ElideRight
        }
    }

    }

}
