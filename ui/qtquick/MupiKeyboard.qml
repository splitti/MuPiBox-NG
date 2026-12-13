import QtQuick 2.15

// MuPiBox's own on-screen touch keyboard -- replaces Qt Quick Virtual
// Keyboard, which is GPLv3-only in the open-source Qt edition. This
// implementation does not depend on QtQuick.VirtualKeyboard or any
// GPL-only Qt module.
//
// Usage: a single instance lives at the root Item's top level (like the
// InputPanel it replaces). Any TextInput that wants keyboard support binds
// itself as the target on focus:
//
//   TextInput {
//       // open explicitly (e.g. on tap): mupiKeyboard.target = this
//   }
//
// The keyboard edits `target.text`/`target.cursorPosition` directly (via
// insert/remove, never by reading and re-logging the value anywhere) and
// emits `accepted`/`cancelled` so the caller can decide what "Enter"/
// "Cancel" means for that specific field (e.g. trigger a WLAN connect
// attempt) without the keyboard itself needing to know.
Item {
    id: keyboard

    property Item target: null
    // Local-AI DEEP review (Phase 11 licensing round): reset per-field
    // keyboard state whenever the target field changes, so a later field
    // never silently inherits an earlier field's shift/symbols state.
    // Harmless today (only one field exists), but this component is meant
    // to be reused by future fields.
    onTargetChanged: { page = "letters"; shiftActive = false }
    property bool active: target !== null
    property real panelHeight: 240

    // Theme colors, bound from the instantiating root so the keyboard
    // matches whichever theme (incl. retro) is currently active instead
    // of hardcoding its own palette.
    property color backgroundColor: "#1b1420"
    property color keyColor: "#3a2f47"
    property color keyPressedColor: "#57456b"
    property color accentColor: "#8b5cf6"
    property color accentPressedColor: "#7c3aed"
    property color accentTextColor: "#ffffff"
    property color textColor: "#f2eaf7"
    property color mutedColor: "#b8a9c4"
    property string uiFont: "sans-serif"
    property bool retroTheme: false
    property real radiusFactor: 1

    signal accepted()
    signal cancelled()

    // "letters" (QWERTY + shift) or "symbols" (punctuation for passwords).
    // Both pages have the same five-row geometry (digits stay reachable on
    // the letters page), so switching never makes the panel jump.
    property string page: "letters"
    property bool shiftActive: false

    readonly property var lettersRows: [
        ["1", "2", "3", "4", "5", "6", "7", "8", "9", "0"],
        ["q", "w", "e", "r", "t", "y", "u", "i", "o", "p"],
        ["a", "s", "d", "f", "g", "h", "j", "k", "l"],
        ["⇧", "z", "x", "c", "v", "b", "n", "m", "⌫"]
    ]
    readonly property var symbolsRows: [
        ["1", "2", "3", "4", "5", "6", "7", "8", "9", "0"],
        ["!", "@", "#", "$", "%", "&", "*", "(", ")", "?"],
        ["-", "_", "+", "=", "/", "\\", ":", ";", "'", "\""],
        [".", ",", "[", "]", "{", "}", "<", ">", "|", "⌫"]
    ]

    // Width-driven geometry: ten equal columns fill the panel width; wide
    // keys span 1.5 columns (plus the gap they swallow) so every row lines
    // up with the grid. Height is split evenly over the five rows.
    readonly property real gap: 5
    readonly property real margin: 6
    readonly property real unitW: (width - 2 * margin - 9 * gap) / 10
    readonly property real rowH: (height - 2 * margin - 4 * gap) / 5
    readonly property real keyFont: Math.max(14, Math.min(24, rowH * 0.5))

    function keyWidth(weight) { return weight * unitW + (weight - 1) * gap }
    function keyWeight(key) {
        if (key === "⇧" || (key === "⌫" && page === "letters")) return 1.5
        return 1
    }

    function setPage(newPage) {
        // One-shot Shift never leaks across pages.
        shiftActive = false
        page = newPage
    }

    function keyLabel(key) {
        if (page === "letters" && key.length === 1 && key !== "⇧" && key !== "⌫") {
            return shiftActive ? key.toUpperCase() : key
        }
        return key
    }

    function pressKey(key) {
        if (target === null) return
        if (key === "⌫") {
            if (target.selectedText !== "") target.remove(target.selectionStart, target.selectionEnd)
            else if (target.cursorPosition > 0) target.remove(target.cursorPosition - 1, target.cursorPosition)
            return
        }
        if (key === "⇧") {
            if (page === "letters") shiftActive = !shiftActive
            return
        }
        var toInsert = keyLabel(key)
        target.insert(target.cursorPosition, toInsert)
        // Shift is a one-shot modifier (mobile-keyboard convention), not a
        // caps-lock -- matches child-friendly, low-surprise input.
        if (shiftActive) shiftActive = false
    }

    visible: opacity > 0.01
    opacity: active ? 1 : 0
    Behavior on opacity { NumberAnimation { duration: 160 } }
    y: active ? parent.height - panelHeight : parent.height
    Behavior on y { NumberAnimation { duration: 160; easing.type: Easing.OutQuad } }
    width: parent ? parent.width : 800
    height: panelHeight

    Rectangle {
        anchors.fill: parent
        color: keyboard.backgroundColor
        radius: 0
        border.width: 1
        border.color: keyboard.retroTheme ? "transparent" : Qt.lighter(keyboard.backgroundColor, 1.4)

        // Consume taps in the spaces between keys, not just on keys.
        MouseArea { anchors.fill: parent; acceptedButtons: Qt.AllButtons; onWheel: function(wheel) { wheel.accepted = true } }

        Column {
            anchors.fill: parent
            anchors.margins: keyboard.margin
            spacing: keyboard.gap

            Repeater {
                model: keyboard.page === "letters" ? keyboard.lettersRows : keyboard.symbolsRows
                delegate: Row {
                    anchors.horizontalCenter: parent.horizontalCenter
                    spacing: keyboard.gap
                    Repeater {
                        model: modelData
                        delegate: Rectangle {
                            property string keyValue: modelData
                            width: keyboard.keyWidth(keyboard.keyWeight(keyValue))
                            height: keyboard.rowH
                            radius: keyboard.radiusFactor * 8
                            color: keyTouch.pressed ? keyboard.keyPressedColor : (keyValue === "⇧" && keyboard.shiftActive ? keyboard.accentColor : keyboard.keyColor)
                            Text {
                                anchors.centerIn: parent
                                text: keyboard.keyLabel(keyValue)
                                color: keyValue === "⇧" && keyboard.shiftActive ? keyboard.accentTextColor : keyboard.textColor
                                font.pixelSize: keyboard.keyFont
                                font.family: keyboard.uiFont
                                font.bold: true
                            }
                            MouseArea { id: keyTouch; anchors.fill: parent; onClicked: keyboard.pressKey(keyValue) }
                        }
                    }
                }
            }

            Row {
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: keyboard.gap
                Rectangle {
                    objectName: "modeKey"
                    width: keyboard.keyWidth(1.5); height: keyboard.rowH; radius: keyboard.radiusFactor * 8
                    color: modeTouch.pressed ? keyboard.keyPressedColor : keyboard.keyColor
                    Text { anchors.centerIn: parent; text: keyboard.page === "letters" ? "?123" : "ABC"; color: keyboard.textColor; font.pixelSize: keyboard.keyFont * 0.85; font.family: keyboard.uiFont; font.bold: true }
                    MouseArea { id: modeTouch; anchors.fill: parent; onClicked: keyboard.setPage(keyboard.page === "letters" ? "symbols" : "letters") }
                }
                Rectangle {
                    objectName: "spaceKey"
                    width: keyboard.keyWidth(5); height: keyboard.rowH; radius: keyboard.radiusFactor * 8
                    color: spaceTouch.pressed ? keyboard.keyPressedColor : keyboard.keyColor
                    MouseArea { id: spaceTouch; anchors.fill: parent; onClicked: keyboard.pressKey(" ") }
                }
                Rectangle {
                    objectName: "cancelKey"
                    width: keyboard.keyWidth(1.5); height: keyboard.rowH; radius: keyboard.radiusFactor * 8
                    color: cancelTouch.pressed ? keyboard.keyPressedColor : keyboard.keyColor
                    Text { anchors.centerIn: parent; text: "✕"; color: keyboard.mutedColor; font.pixelSize: keyboard.keyFont; font.family: keyboard.uiFont; font.bold: true }
                    MouseArea { id: cancelTouch; anchors.fill: parent; onClicked: keyboard.cancelled() }
                }
                Rectangle {
                    objectName: "okKey"
                    width: keyboard.keyWidth(2); height: keyboard.rowH; radius: keyboard.radiusFactor * 8
                    color: enterTouch.pressed ? keyboard.accentPressedColor : keyboard.accentColor
                    Text { anchors.centerIn: parent; text: "OK"; color: keyboard.accentTextColor; font.pixelSize: keyboard.keyFont * 0.85; font.family: keyboard.uiFont; font.bold: true }
                    MouseArea { id: enterTouch; anchors.fill: parent; onClicked: keyboard.accepted() }
                }
            }
        }
    }
}
