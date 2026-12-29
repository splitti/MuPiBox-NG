import QtQuick 2.15
import QtQuick.Window 2.15

Window {
    id: bootRoot
    visible: true
    visibility: Window.FullScreen
    color: "#250735"
    title: "MuPiBox"

    property bool appReady: appLoader.status === Loader.Ready
                            && appLoader.item
                            && appLoader.item.startupUIShown === true

    // The Raspberry Pi Touch Display 2 has a native 720x1280 portrait mode.
    // DietPi rotates the boot console, not this EGLFS/Qt Quick scene. Rotate
    // the *scene* so visuals and QML touch hit-testing share one transform.
    property int contentRotation: 0
    // A mirrored panel ("x" or "y"). The whole window content is flipped, so
    // popups and touch follow the picture.
    readonly property string mirror: appLoader.item && appLoader.item.extras ? appLoader.item.extras.mirror || "" : ""
    property Scale mirrorScale: Scale {
        origin.x: bootRoot.width / 2
        origin.y: bootRoot.height / 2
        xScale: bootRoot.mirror === "x" ? -1 : 1
        yScale: bootRoot.mirror === "y" ? -1 : 1
    }
    property bool orientationReady: false
    property bool orientationConfirmed: false
    property int orientationAttempt: 0
    property int orientationRequestId: 0

    // The native UI often starts before the backend on a Pi 4. A failed
    // connection must not permanently turn a saved 180-degree setting into 0.
    // Retry both supported backend ports, and keep recovering even if the
    // startup timeout has allowed the UI to show its offline fallback.
    function loadOrientation() {
        if (bootRoot.orientationConfirmed)
            return

        var requestId = ++bootRoot.orientationRequestId
        var port = (bootRoot.orientationAttempt++ % 2 === 0) ? 8090 : 8080
        var req = new XMLHttpRequest()
        req.onreadystatechange = function() {
            if (req.readyState !== XMLHttpRequest.DONE
                    || requestId !== bootRoot.orientationRequestId
                    || bootRoot.orientationConfirmed)
                return
            orientationRequestTimeout.stop()
            if (req.status === 200) {
                try {
                    var degrees = Number(JSON.parse(req.responseText).rotation)
                    if (degrees === 0 || degrees === 90 || degrees === 180 || degrees === 270) {
                        bootRoot.contentRotation = degrees
                        bootRoot.orientationConfirmed = true
                        bootRoot.orientationReady = true
                        orientationRetryTimer.stop()
                        // Log every confirmed choice, not only retries. Admin
                        // shows the saved choice, while this records what the
                        // running Qt scene actually received and applied.
                        console.log("MUPIBOX_DISPLAY_ORIENTATION_APPLIED: " + degrees
                                    + " degrees via port " + port
                                    + " after " + bootRoot.orientationAttempt + " attempt(s)")
                        if (bootRoot.orientationAttempt > 1)
                            console.log("MUPIBOX_DISPLAY_ORIENTATION_RECOVERED: " + degrees + " degrees")
                        return
                    }
                    console.warn("MUPIBOX_DISPLAY_ORIENTATION_INVALID: " + degrees)
                } catch (err) {
                    console.warn("MUPIBOX_DISPLAY_ORIENTATION_PARSE_FAILED", err)
                }
            }
            orientationRetryTimer.restart()
        }
        orientationRequestTimeout.restart()
        try {
            req.open("GET", "http://127.0.0.1:" + port + "/api/ui/display-orientation")
            req.send()
        } catch (err) {
            orientationRequestTimeout.stop()
            orientationRetryTimer.restart()
        }
    }
    Component.onCompleted: {
        contentItem.transform = [mirrorScale]
        loadOrientation()
    }
    Timer {
        id: orientationRequestTimeout
        interval: 2000
        repeat: false
        onTriggered: {
            // Ignore a late response from this particular request.
            bootRoot.orientationRequestId++
            orientationRetryTimer.restart()
        }
    }
    Timer {
        id: orientationRetryTimer
        interval: bootRoot.orientationReady ? 3000 : 400
        repeat: false
        onTriggered: bootRoot.loadOrientation()
    }
    Timer {
        id: orientationStartupTimeout
        interval: 15000
        running: !bootRoot.orientationReady
        repeat: false
        onTriggered: {
            console.warn("MUPIBOX_DISPLAY_ORIENTATION_TIMEOUT: UI fallback, retrying in background")
            bootRoot.orientationReady = true
        }
    }
    Item {
        id: orientedScene
        anchors.centerIn: parent
        width: bootRoot.contentRotation === 90 || bootRoot.contentRotation === 270
               ? bootRoot.height : bootRoot.width
        height: bootRoot.contentRotation === 90 || bootRoot.contentRotation === 270
                ? bootRoot.width : bootRoot.height
        rotation: bootRoot.contentRotation
        Loader {
            id: appLoader
            anchors.fill: parent
            active: bootRoot.orientationReady
            asynchronous: true
            source: "App.qml"
            // Without this the box silently stays on the splash below; the
            // engine has already printed the QML errors that explain why.
            onStatusChanged: if (status === Loader.Error) console.error("MUPIBOX_UI_LOAD_FAILED: App.qml could not be loaded, staying on the boot splash")
        }

        Rectangle {
            id: bootstrapSplash
            anchors.fill: parent
            z: 1000
            color: "#250735"
            opacity: bootRoot.appReady ? 0 : 1
            visible: opacity > 0.01
            Image {
                id: bootSplashImage
                anchors.fill: parent
                // Do not display orientation-sensitive artwork while the saved
                // scene rotation is still being resolved. Keep the solid splash
                // background until the normal orientation/fallback gate opens.
                visible: bootRoot.orientationReady
                property bool fallbackUsed: false
                source: fallbackUsed ? "assets/mupibox-startscreen.jpg" : "file:///var/lib/mupibox-ng/boot-splash.jpg"
                fillMode: orientedScene.height > orientedScene.width ? Image.PreserveAspectFit : Image.PreserveAspectCrop
                smooth: true
                asynchronous: false
                cache: true
                onStatusChanged: {
                    if (status === Image.Error && !fallbackUsed)
                        fallbackUsed = true
                }
            }

            // Branded loading temporarily disabled on Touch UI.
            // The existing splash artwork remains visible until App.qml is ready.
            // Reusable animation and images stay in MupiLoading.qml for later.

            Behavior on opacity {
                NumberAnimation { duration: 100 }
            }
        }
    }
}