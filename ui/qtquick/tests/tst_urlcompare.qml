import QtQuick 2.15
import QtTest 1.2

// Qt-6.8 url/string comparison side-finding from UI-002 (see that round's
// tst_coverfallback.qml comment on test_emptySourceShowsPlaceholder).
// Analysis-only round: isolates and exactly documents how a QML url-typed
// property (Image.source) behaves against "===", "!==", "==", "!=",
// String()/.toString() and Image.status, for every lifecycle state a cover
// Image goes through in App.qml (empty -> valid -> invalid -> empty again).
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "UrlCompare"
    when: windowShown
    width: 100
    height: 100
    visible: true

    readonly property url validCover: Qt.resolvedUrl("../assets/mupibox-startscreen-classic.jpg")
    readonly property url invalidCover: Qt.resolvedUrl("../assets/does-not-exist-urlcompare-test.jpg")

    Image {
        id: image
        width: 10
        height: 10
    }

    // Section 4: initial state (never assigned a source at all).
    function test_initialState() {
        compare(image.status, Image.Null, "initial status must be Null")
        compare(image.source === "", false, "=== against url never reports equal, even for the true-empty initial source")
        compare(image.source !== "", true, "!== is therefore always true here too -- cannot detect emptiness")
        compare(image.source == "", true, "loose == DOES coerce the url to string and correctly reports equal")
        compare(image.source != "", false, "loose != correctly reports not-unequal (i.e. they ARE equal)")
        compare(String(image.source) === "", true, "String(source) correctly yields the empty string")
        compare(image.source.toString() === "", true, ".toString() correctly yields the empty string")
    }

    // Section 4 (continued): explicitly assigning "" reaches the exact same
    // state as never having assigned anything.
    function test_explicitEmptyAssignment() {
        image.source = "nonsense-placeholder-to-change-state"
        image.source = ""
        compare(image.status, Image.Null, "status after assigning \"\" must be Null, same as initial")
        compare(image.source === "", false)
        compare(image.source !== "", true)
        compare(image.source == "", true)
        compare(String(image.source) === "", true)
    }

    // Section 5: a valid, existing local file.
    function test_validLocalSource() {
        image.source = testCase.validCover
        tryCompare(image, "status", Image.Ready, 5000)
        compare(image.source === "", false, "correctly not-equal for a real URL (both === and the bug agree here)")
        compare(image.source !== "", true)
        compare(image.source == "", false, "loose == also correctly reports not-equal for a real URL")
        compare(String(image.source) === "", false)
        compare(String(image.source).length > 0, true)
    }

    // Section 6: a non-empty but invalid/unreachable URL. The critical
    // UI-002 case -- must never be confused with "no source at all".
    function test_invalidSourceIsNeverEmpty() {
        image.source = testCase.invalidCover
        tryCompare(image, "status", Image.Error, 5000)
        // The URL itself is real, non-empty text; only loading it failed.
        compare(image.source === "", false, "an invalid-but-present URL must not compare equal to empty")
        compare(image.source !== "", true)
        compare(image.source == "", false, "loose == also correctly distinguishes invalid-but-present from truly empty")
        compare(String(image.source) === "", false)
        compare(String(image.source).indexOf("does-not-exist-urlcompare-test") >= 0, true)
        // The actual, reliable way to tell "failed to load" apart from
        // "nothing was ever asked for" is status, not the source value.
        compare(image.status !== Image.Null, true, "status must not still read Null once a load was attempted")
    }

    // Section 7: full lifecycle empty -> valid -> invalid -> empty again,
    // the exact sequence a cover Image goes through when a user clears a
    // cover after having had a working one (and the real App.qml scenario
    // behind SRV-/UI-002's "cover removed" case).
    function test_fullLifecycleReturnsToDetectableEmpty() {
        compare(image.status, Image.Null)

        image.source = testCase.validCover
        tryCompare(image, "status", Image.Ready, 5000)
        compare(image.source === "", false)

        image.source = testCase.invalidCover
        tryCompare(image, "status", Image.Error, 5000)
        compare(image.source === "", false, "still not empty -- must not be confused with the cleared state below")

        image.source = ""
        tryCompare(image, "status", Image.Null, 5000)
        compare(image.source === "", false, "=== still cannot detect this, even though the source genuinely is empty again")
        compare(image.source !== "", true, "!== still (wrongly) reports non-empty")
        compare(image.source == "", true, "loose == still correctly detects it")
        compare(String(image.source) === "", true, "String() still correctly detects it")
        compare(image.status, Image.Null, "status is therefore the only reliable signal that this is the cleared/empty state, not Image.Error from the previous invalid load lingering")
    }

    // Section 8/9: the exact companion-Text idiom used throughout App.qml's
    // 14 UI-002 cover sites, reproduced standalone so the actual effect of
    // the broken "===" on the VISIBLE outcome (not just the raw boolean) is
    // demonstrated directly, for all three real lifecycle states.
    Rectangle {
        id: pairHost
        width: 50
        height: 50
        color: "#202020"
        property string coverSource: ""

        Image {
            id: pairImage
            anchors.fill: parent
            source: pairHost.coverSource
            asynchronous: true
            visible: source !== "" && status !== Image.Error
        }
        Text {
            id: pairPlaceholder
            anchors.centerIn: parent
            visible: pairImage.source === "" || pairImage.status === Image.Error
            text: "♪"
            font.pixelSize: 30
            color: "#FFFFFF"
        }
    }

    function test_pairAtTrueEmpty_bothImageAndPlaceholderVisible() {
        pairHost.coverSource = ""
        compare(pairImage.status, Image.Null)
        // This is the actual bug surfaced by the broken "===": with a
        // truly empty source, the Image's own guard (source !== "") is
        // always true (see test_initialState), so status !== Image.Error
        // alone decides it -- Null !== Error is true, so the Image reports
        // visible even though it has and renders nothing. The companion
        // Text's guard (source === "" || status === Image.Error) is
        // (always-false || false) = false, so the placeholder glyph does
        // NOT show either. Both conditions end up true/false exactly
        // backwards from the intended "exactly one of the two is visible".
        compare(pairImage.visible, true, "Image incorrectly reports visible for a source that was never set")
        compare(pairPlaceholder.visible, false, "placeholder incorrectly stays hidden for the true-empty case -- this is the blank-area risk")
    }

    // Pixel-level evidence (not just property booleans), rendered through
    // Qt's real scene graph via QtTest's grabImage -- this runs under
    // QT_QPA_PLATFORM=offscreen, which still uses Qt Quick's normal
    // renderer (software/GL scene graph), only the windowing/compositor
    // integration differs from eglfs; the QML url/string type coercion
    // under test here is implemented in the QML value-type/JS engine
    // layer, not the platform plugin, so this is not expected to differ on
    // the real eglfs/Pi target (same libqt6qml6 6.8.2 package confirmed on
    // both). Proves the center of the host, where the "no cover" glyph
    // should be, is genuinely just flat background color -- not merely
    // that a boolean was wrong, but that nothing is actually drawn there.
    function test_pairAtTrueEmpty_centerPixelIsBareBackgroundNotGlyph() {
        pairHost.coverSource = ""
        compare(pairImage.status, Image.Null)
        wait(50)
        var grab = grabImage(pairHost)
        var backgroundPixel = grab.pixel(2, 2)
        var centerPixel = grab.pixel(pairHost.width / 2, pairHost.height / 2)
        compare(centerPixel, backgroundPixel, "the glyph's own color (#FFFFFF) must differ from the background (#202020) if it were actually drawn -- equal pixels prove nothing was rendered where the fallback glyph belongs")
    }

    // Methodology sanity check for the pixel test above: when the
    // placeholder genuinely IS visible (the already-correct invalid-source
    // case), the center pixel must differ from the background -- proving
    // the grabImage/pixel technique actually detects the glyph when it is
    // there, so the "equal" result above is meaningful, not a testing
    // artifact (e.g. font/anti-aliasing failing to render at all here).
    function test_pairAtInvalidSource_centerPixelDiffersFromBackground() {
        pairHost.coverSource = testCase.invalidCover
        tryCompare(pairImage, "status", Image.Error, 5000)
        wait(50)
        var grab = grabImage(pairHost)
        var backgroundPixel = grab.pixel(2, 2)
        var centerPixel = grab.pixel(pairHost.width / 2, pairHost.height / 2)
        verify(centerPixel.toString() !== backgroundPixel.toString(), "the glyph must actually change the center pixel when the placeholder is genuinely visible")
    }

    function test_pairAtValidSource_imageVisiblePlaceholderHidden() {
        pairHost.coverSource = testCase.validCover
        tryCompare(pairImage, "status", Image.Ready, 5000)
        compare(pairImage.visible, true)
        compare(pairPlaceholder.visible, false)
    }

    function test_pairAtInvalidSource_imageHiddenPlaceholderVisible() {
        pairHost.coverSource = testCase.invalidCover
        tryCompare(pairImage, "status", Image.Error, 5000)
        // Here the bug is harmless: status !== Image.Error is false
        // regardless of the broken source !== "" always being true, so
        // the Image correctly hides and the placeholder correctly shows
        // -- this is exactly what UI-002 added and verified.
        compare(pairImage.visible, false)
        compare(pairPlaceholder.visible, true)
    }
}
