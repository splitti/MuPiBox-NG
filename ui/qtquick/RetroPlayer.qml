import QtQuick

// The player drawn with an uploaded classic skin (.wsz). It only paints and
// forwards taps: every action goes through the same functions as the normal
// player, so locks, limits and volume ceilings apply unchanged.
// Sprite positions are those of the Winamp 2 main window (275 x 116).
Rectangle {
    id: retro
    property var app
    property var skin: ({})
    property string base: ""

    color: skin.playlist ? skin.playlist.background : "black"

    readonly property real zoom: Math.max(1, Math.min(width / 275, height * 0.74 / 116))
    readonly property bool playing: app.isCurrentlyPlaying()
    readonly property real duration: app.currentDurationSeconds()
    // The same interpolated clock as the normal seek bar.
    readonly property real position: app.interpolatedPositionSeconds()
    readonly property var modes: app.playModeState()
    readonly property bool localQueue: !app.showSpotifyBar && !app.sendspinDisplayed

    function has(name) { return !!(skin.files && skin.files[name]) }
    function source(name) { return has(name) ? base + name + "?v=" + skin.version : "" }

    // The box takes one command at a time, so the jump to the start waits
    // until the pause has been answered.
    property bool rewindAfterPause: false
    Connections {
        target: retro.app
        ignoreUnknownSignals: true
        function onPendingChanged() {
            if (retro.app.pending || !retro.rewindAfterPause) return
            retro.rewindAfterPause = false
            if (!retro.playing) retro.app.onSeekTapped(0, 1)
        }
    }

    // Taps between the controls must not reach the normal player underneath.
    MouseArea { anchors.fill: parent }

    // One picture per sheet, moved behind a clipping window: a new digit or a
    // pressed key then needs no further load or decode.
    component Sprite: Item {
        property string sheet: "main.bmp"
        property int sx: 0
        property int sy: 0
        property int sw: 1
        property int sh: 1
        width: sw
        height: sh
        visible: retro.has(sheet)
        Item {
            anchors.fill: parent
            clip: true
            Image {
                x: -parent.parent.sx
                y: -parent.parent.sy
                source: retro.source(parent.parent.sheet)
                smooth: false
            }
        }
    }

    component Key: Sprite {
        id: key
        property int pressedY: sh
        property alias pressed: touch.pressed
        property bool active: true
        signal tapped()
        sheet: "cbuttons.bmp"
        sy: touch.pressed ? pressedY : 0
        sh: 18
        y: 88
        MouseArea {
            id: touch
            anchors.fill: parent
            anchors.margins: -2
            enabled: key.active
            onClicked: key.tapped()
        }
    }

    Item {
        id: window
        objectName: "retro-main-window"
        width: 275
        height: 116
        scale: retro.zoom
        transformOrigin: Item.TopLeft
        x: Math.round((retro.width - width * retro.zoom) / 2)

        Sprite { sheet: "main.bmp"; sw: 275; sh: 116 }
        Sprite { sheet: "titlebar.bmp"; sx: 27; sw: 275; sh: 14 }

        Sprite {
            sheet: "playpaus.bmp"; x: 26; y: 28; sw: 9; sh: 9
            sx: retro.playing ? 0 : (retro.app.transportEnabled() ? 9 : 18)
        }

        // Minutes and seconds in the skin's digits.
        Repeater {
            model: 4
            Sprite {
                required property int index
                readonly property int seconds: Math.max(0, Math.floor(retro.position))
                readonly property int minutes: Math.min(99, Math.floor(seconds / 60))
                readonly property int digit: [Math.floor(minutes / 10), minutes % 10,
                                              Math.floor(seconds % 60 / 10), seconds % 10][index]
                sheet: retro.has("numbers.bmp") ? "numbers.bmp" : "nums_ex.bmp"
                x: [48, 60, 78, 90][index]
                y: 26
                sx: digit * 9
                sw: 9
                sh: 13
            }
        }

        Item {
            x: 111; y: 24; width: 154; height: 12; clip: true
            Text {
                id: title
                readonly property bool scrolls: width > parent.width
                text: {
                    var sub = retro.app.currentDisplaySubtitle()
                    return retro.app.currentDisplayTitle() + (sub ? " — " + sub : "")
                }
                color: retro.skin.playlist ? retro.skin.playlist.normal : "#00ff00"
                font.pixelSize: 9
                font.bold: true
                renderType: Text.QtRendering
                onTextChanged: x = 0
                NumberAnimation on x {
                    running: title.scrolls && retro.visible && retro.playing
                             && !retro.app.standbyBlack && !retro.app.screensaverActive
                    loops: Animation.Infinite
                    from: 154
                    to: -title.width
                    duration: (154 + title.width) * 40
                }
            }
        }

        // Position: drag, then jump on release.
        Sprite {
            id: posbar
            sheet: "posbar.bmp"; x: 16; y: 72; sw: 248; sh: 10
            visible: retro.has("posbar.bmp") && retro.duration > 0
            property real dragged: -1
            Sprite {
                sheet: "posbar.bmp"
                sx: seekTouch.pressed ? 278 : 248
                sw: 29; sh: 10
                visible: retro.has("posbar.bmp") && retro.skin.files["posbar.bmp"][0] >= 307
                x: posbar.dragged >= 0 ? posbar.dragged
                   : Math.round(Math.min(1, retro.position / Math.max(1, retro.duration)) * (248 - 29))
            }
            MouseArea {
                id: seekTouch
                anchors.fill: parent
                anchors.topMargin: -3
                anchors.bottomMargin: -3
                enabled: retro.app.seekEnabled()
                preventStealing: true
                function place(mouseX) { posbar.dragged = Math.max(0, Math.min(248 - 29, mouseX - 14)) }
                onPressed: function(mouse) { place(mouse.x) }
                onPositionChanged: function(mouse) { place(mouse.x) }
                onReleased: {
                    if (posbar.dragged >= 0) retro.app.onSeekTapped(posbar.dragged, 248 - 29)
                    posbar.dragged = -1
                }
                onCanceled: posbar.dragged = -1
            }
        }

        // Volume: 28 pictures of the slot, one per level.
        Sprite {
            id: volume
            property real dragged: -1
            readonly property real level: dragged >= 0 ? dragged : retro.app.currentVolumePercent() / 100
            sheet: "volume.bmp"; x: 107; y: 57; sw: 68; sh: 13
            sy: Math.round(level * 27) * 15
            Sprite {
                sheet: "volume.bmp"
                sx: volumeTouch.pressed ? 0 : 15
                sy: 422; sw: 14; sh: 11; y: 1
                visible: retro.has("volume.bmp") && retro.skin.files["volume.bmp"][1] >= 433
                x: Math.round(volume.level * (68 - 14))
            }
            MouseArea {
                id: volumeTouch
                anchors.fill: parent
                anchors.topMargin: -4
                anchors.bottomMargin: -4
                preventStealing: true
                function place(mouseX) { volume.dragged = Math.max(0, Math.min(1, (mouseX - 7) / (68 - 14))) }
                onPressed: function(mouse) { place(mouse.x) }
                onPositionChanged: function(mouse) { place(mouse.x) }
                onReleased: {
                    if (volume.dragged >= 0) retro.app.setStatusVolumePercent(Math.round(volume.dragged * 100))
                    volume.dragged = -1
                }
                onCanceled: volume.dragged = -1
            }
        }

        Key {
            x: 16; sx: 0; sw: 23
            visible: retro.has("cbuttons.bmp") && retro.app.previousNextSupported()
            active: retro.app.transportEnabled()
            onTapped: retro.app.onPreviousTapped()
        }
        Key { x: 39; sx: 23; sw: 23; active: retro.app.transportEnabled() && !retro.playing; onTapped: retro.app.onToggleTapped() }
        Key { x: 62; sx: 46; sw: 23; active: retro.app.transportEnabled() && retro.playing; onTapped: retro.app.onToggleTapped() }
        Key {
            x: 85; sx: 69; sw: 23
            active: retro.app.transportEnabled()
            // Music goes back to the start; audio books and podcasts only
            // pause and keep their place.
            onTapped: {
                var rewind = retro.localQueue && retro.app.playModesSupported() && retro.app.seekEnabled()
                if (retro.playing) {
                    retro.rewindAfterPause = rewind
                    retro.app.onToggleTapped()
                } else if (rewind) retro.app.onSeekTapped(0, 1)
            }
        }
        Key {
            x: 108; sx: 92; sw: 22
            visible: retro.has("cbuttons.bmp") && retro.app.previousNextSupported()
            active: retro.app.transportEnabled()
            onTapped: retro.app.onNextTapped()
        }

        Key {
            sheet: "shufrep.bmp"
            x: 164; y: 89; sx: 28; sw: 47; sh: 15
            visible: retro.has("shufrep.bmp") && retro.app.playModesSupported()
            sy: retro.modes.shuffle ? (pressed ? 45 : 30) : (pressed ? 15 : 0)
            active: retro.app.transportEnabled()
            onTapped: retro.app.playModeCommand({"action": "shuffle", "value": retro.modes.shuffle ? 0 : 1})
        }
        Key {
            sheet: "shufrep.bmp"
            readonly property string mode: retro.modes.repeat || "off"
            x: 210; y: 89; sx: 0; sw: 28; sh: 15
            visible: retro.has("shufrep.bmp") && retro.app.playModesSupported()
            sy: mode !== "off" ? (pressed ? 45 : 30) : (pressed ? 15 : 0)
            active: retro.app.transportEnabled()
            onTapped: retro.app.playModeCommand({"action": "repeat", "mode": mode === "off" ? "all" : (mode === "all" ? "one" : "off")})
            Text {
                visible: parent.mode === "one"
                anchors.right: parent.right; anchors.rightMargin: 2; anchors.top: parent.top
                text: "1"; font.pixelSize: 8; font.bold: true
                color: retro.skin.playlist ? retro.skin.playlist.current : "white"
            }
        }
    }

    // The queue in the skin's playlist colours; a tap plays that title.
    ListView {
        id: list
        objectName: "retro-playlist"
        anchors.left: window.left
        anchors.top: parent.top
        anchors.topMargin: 116 * retro.zoom + 4
        anchors.bottom: parent.bottom
        width: 275 * retro.zoom
        clip: true
        visible: retro.localQueue && height > 20
        model: retro.localQueue ? (retro.app.playerState.queue || []) : []
        currentIndex: Number(retro.app.playerState.index || 0)
        onCurrentIndexChanged: positionViewAtIndex(currentIndex, ListView.Contain)
        Component.onCompleted: positionViewAtIndex(currentIndex, ListView.Contain)
        delegate: Rectangle {
            required property var modelData
            required property int index
            readonly property bool current: index === list.currentIndex
            width: list.width
            height: Math.max(34, 13 * retro.zoom)
            color: current && retro.skin.playlist ? retro.skin.playlist.selected : "transparent"
            Text {
                anchors.fill: parent
                anchors.leftMargin: 8
                anchors.rightMargin: 8
                verticalAlignment: Text.AlignVCenter
                elide: Text.ElideRight
                text: (index + 1) + ". " + (modelData.title || "")
                color: !retro.skin.playlist ? "#00ff00"
                       : (parent.current ? retro.skin.playlist.current : retro.skin.playlist.normal)
                font.pixelSize: Math.max(15, 6 * retro.zoom)
            }
            MouseArea {
                anchors.fill: parent
                onClicked: if (!parent.current) retro.app.command({"action": "resume",
                               "folder_id": retro.app.playerState.folder_id, "item_index": index, "track_id": modelData.id || ""})
            }
        }
    }
}
