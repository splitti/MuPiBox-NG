import QtQuick 2.15
import QtTest 1.2
import ".." as MupiUi

// Regression tests for MuPiBox's own on-screen keyboard (Phase 11 licensing
// audit: replaces Qt Quick Virtual Keyboard, which is GPLv3-only in the
// open-source Qt edition -- see ROADMAP.md / docs/claude/local-ai.md).
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "MupiKeyboard"
    when: windowShown
    width: 800; height: 480
    visible: true

    TextInput { id: field; text: "" }

    MupiUi.MupiKeyboard { id: keyboard }

    function init() {
        field.text = ""
        field.cursorPosition = 0
        keyboard.target = field
        keyboard.page = "letters"
        keyboard.shiftActive = false
    }

    function test_lowercase_letters_by_default() {
        keyboard.pressKey("h")
        keyboard.pressKey("i")
        compare(field.text, "hi")
    }

    function test_shift_uppercases_next_letter_only() {
        keyboard.pressKey("⇧")
        keyboard.pressKey("h")
        keyboard.pressKey("i")
        compare(field.text, "Hi")
    }

    function test_backspace_removes_last_character() {
        field.text = "hello"
        field.cursorPosition = field.text.length
        keyboard.pressKey("⌫")
        compare(field.text, "hell")
    }

    function test_backspace_on_empty_field_is_a_no_op() {
        keyboard.pressKey("⌫")
        compare(field.text, "")
    }

    function test_space_inserts_a_space() {
        keyboard.pressKey("h")
        keyboard.pressKey(" ")
        keyboard.pressKey("i")
        compare(field.text, "h i")
    }

    function test_symbols_page_toggle_inserts_digits() {
        keyboard.setPage("symbols")
        compare(keyboard.page, "symbols")
        keyboard.pressKey("1")
        keyboard.pressKey("2")
        compare(field.text, "12")
    }

    function test_mode_toggle_back_to_letters_restores_lowercase() {
        keyboard.page = "symbols"
        keyboard.page = "letters"
        keyboard.pressKey("a")
        compare(field.text, "a")
    }

    function test_no_target_is_a_safe_no_op() {
        keyboard.target = null
        keyboard.pressKey("a")
        compare(field.text, "")
    }

    function test_accepted_and_cancelled_signals_fire() {
        var acceptedSpy = createTemporaryObject(spyComponent, testCase, {"target": keyboard, "signalName": "accepted"})
        var cancelledSpy = createTemporaryObject(spyComponent, testCase, {"target": keyboard, "signalName": "cancelled"})
        keyboard.accepted()
        keyboard.cancelled()
        compare(acceptedSpy.count, 1)
        compare(cancelledSpy.count, 1)
    }

    // Lifecycle regression (hardware crash round): the keyboard is opened and
    // closed by assigning `target`; reopening the same still-focused field must
    // work, must reset per-field state, and a destroyed target must be safe.
    function test_open_cancel_reopen_resets_state_and_keeps_field() {
        keyboard.pressKey("a")
        keyboard.pressKey("⇧")
        keyboard.setPage("symbols")
        verify(keyboard.active)
        keyboard.target = null          // Cancel
        verify(!keyboard.active)
        keyboard.target = field         // reopen the same (still focused) field
        verify(keyboard.active)
        compare(keyboard.page, "letters")
        compare(keyboard.shiftActive, false)
        keyboard.pressKey("b")
        compare(field.text, "ab")
    }

    function test_repeated_open_close_is_stable() {
        for (var i = 0; i < 50; ++i) {
            keyboard.target = null
            keyboard.target = field
        }
        keyboard.pressKey("z")
        compare(field.text, "z")
    }

    function test_destroyed_target_does_not_crash_or_stay_bound() {
        var temp = createTemporaryObject(tempFieldComponent, testCase)
        keyboard.target = temp
        keyboard.pressKey("q")
        compare(temp.text, "q")
        temp.destroy()
        wait(50)
        compare(keyboard.target, null)
        keyboard.pressKey("x")          // must be a safe no-op
        verify(!keyboard.active)
    }

    function test_password_target_stays_masked() {
        var pw = createTemporaryObject(tempFieldComponent, testCase, {"echoMode": TextInput.Password})
        keyboard.target = pw
        keyboard.pressKey("s")
        compare(pw.text, "s")
        compare(pw.echoMode, TextInput.Password)
        compare(pw.displayText === "s", false)
    }

    function test_keyboard_gap_does_not_activate_background() {
        var host = createTemporaryObject(gapHostComponent, testCase)
        tryCompare(host.kb, "opacity", 1)
        wait(180)
        // The panel's upper-left margin is deliberately outside every key.
        mouseClick(host.kb, 1, 1)
        compare(host.backgroundClicks, 0)
    }

    Component {
        id: gapHostComponent
        Item {
            width: 800; height: 480
            property alias kb: gapKeyboard
            property int backgroundClicks: 0
            MouseArea { anchors.fill: parent; onClicked: parent.backgroundClicks++ }
            TextInput { id: gapField }
            MupiUi.MupiKeyboard { id: gapKeyboard; target: gapField }
        }
    }

    // ---- symbols / geometry (hardware round: '#' was not typeable) ----

    // A real 800x480 host so width-driven geometry and real touches are exercised.
    Component {
        id: hostComponent
        Item {
            width: 800; height: 480
            property alias kb: hostKb
            property alias input: hostField
            TextInput { id: hostField; text: "" }
            MupiUi.MupiKeyboard { id: hostKb; target: hostField }
        }
    }

    function findKey(root, name) { return findChild(root, name) }

    function test_symbols_button_click_switches_layout_and_types_hash() {
        var host = createTemporaryObject(hostComponent, testCase)
        var kb = host.kb
        wait(250)
        compare(kb.page, "letters")
        mouseClick(findKey(kb, "modeKey"))      // real touch on the "?123" key
        compare(kb.page, "symbols")
        var flat = []
        for (var r = 0; r < kb.symbolsRows.length; ++r) flat = flat.concat(kb.symbolsRows[r])
        verify(flat.indexOf("#") >= 0, "# must exist on the symbols page")
        kb.pressKey("#")
        compare(host.input.text, "#")
        mouseClick(findKey(kb, "modeKey"))      // "ABC" -> back
        compare(kb.page, "letters")
        kb.pressKey("a")
        compare(host.input.text, "#a")
    }

    function test_symbols_page_has_all_wifi_password_characters() {
        var wanted = "#@!?$%&*()-_+=/\\.,:;'\"[]{}<>|".split("")
        var flat = []
        for (var r = 0; r < keyboard.symbolsRows.length; ++r) flat = flat.concat(keyboard.symbolsRows[r])
        for (var i = 0; i < wanted.length; ++i) verify(flat.indexOf(wanted[i]) >= 0, "missing symbol " + wanted[i])
        for (var d = 0; d <= 9; ++d) verify(flat.indexOf(String(d)) >= 0, "missing digit " + d)
    }

    function test_every_symbol_key_inserts_itself() {
        keyboard.setPage("symbols")
        var flat = []
        for (var r = 0; r < keyboard.symbolsRows.length; ++r) flat = flat.concat(keyboard.symbolsRows[r])
        var expected = ""
        for (var i = 0; i < flat.length; ++i) {
            if (flat[i] === "⌫") continue
            keyboard.pressKey(flat[i]); expected += flat[i]
        }
        compare(field.text, expected)
    }

    function test_shift_then_symbols_does_not_leak_shift() {
        keyboard.pressKey("⇧")
        verify(keyboard.shiftActive)
        keyboard.setPage("symbols")
        compare(keyboard.shiftActive, false)
        keyboard.pressKey("⇧")                 // Shift is meaningless on the symbols page
        compare(keyboard.shiftActive, false)
        keyboard.setPage("letters")
        keyboard.pressKey("a")
        compare(field.text, "a")               // lowercase, no stale Shift
    }

    function test_reopen_resets_to_lowercase_letters() {
        keyboard.setPage("symbols")
        keyboard.target = null
        keyboard.target = field
        compare(keyboard.page, "letters")
        compare(keyboard.shiftActive, false)
    }

    function test_repeated_mode_switching_is_stable() {
        for (var i = 0; i < 100; ++i) keyboard.setPage(i % 2 === 0 ? "symbols" : "letters")
        compare(keyboard.page, "letters")
        keyboard.pressKey("k")
        compare(field.text, "k")
    }

    function test_geometry_uses_the_available_width() {
        var widths = [480, 800, 1024]
        for (var i = 0; i < widths.length; ++i) {
            var host = createTemporaryObject(hostComponent, testCase, {"width": widths[i]})
            var kb = host.kb
            compare(kb.width, widths[i])
            // ten columns + nine gaps fill the panel except the outer margins
            fuzzyCompare(kb.unitW * 10 + kb.gap * 9, widths[i] - 2 * kb.margin, 0.01)
            // a full 10-key row and the wide-key rows all span the same width
            fuzzyCompare(10 * kb.keyWidth(1) + 9 * kb.gap, widths[i] - 2 * kb.margin, 0.01)
            fuzzyCompare(kb.keyWidth(1.5) * 2 + 7 * kb.keyWidth(1) + 8 * kb.gap, widths[i] - 2 * kb.margin, 0.01)
            fuzzyCompare(kb.keyWidth(1.5) * 2 + kb.keyWidth(5) + kb.keyWidth(2) + 3 * kb.gap, widths[i] - 2 * kb.margin, 0.01)
        }
        var hw = createTemporaryObject(hostComponent, testCase)
        verify(hw.kb.unitW >= 70, "keys on 800px must be wide: " + hw.kb.unitW)
        verify(hw.kb.rowH >= 38, "rows must stay touchable: " + hw.kb.rowH)
        verify(hw.kb.keyWidth(1.5) >= 100)      // Backspace / mode / cancel
    }

    Component {
        id: tempFieldComponent
        TextInput { text: "" }
    }

    Component {
        id: spyComponent
        SignalSpy {}
    }
}
