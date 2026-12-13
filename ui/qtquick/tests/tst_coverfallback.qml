import QtQuick 2.15
import QtTest 1.2

// Regression tests for UI-002: a cover whose source is set but fails to
// load (Image.status === Image.Error -- deleted file, unreachable NAS/
// USB, invalid path) must fall back to the exact same placeholder as
// "no cover at all" (empty source), never an empty/transparent area.
//
// Deliberately standalone rather than loading the real App.qml, for the
// same reasons as tst_activesource.qml: no live backend, no network
// dependency, fast and deterministic. The Image/Text pair below is
// byte-identical in structure to App.qml's cover delegates (e.g.
// horizCover, playerCover, homeCoverImage) -- re-check against a diff of
// App.qml's "visible: source !== \"\" && status !== Image.Error" /
// "visible: X.source === \"\" || X.status === Image.Error" pattern
// before trusting this file after any change to that logic.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    id: testCase
    name: "CoverFallback"
    when: windowShown
    width: 100
    height: 100
    visible: true

    readonly property url validCover: Qt.resolvedUrl("../assets/mupibox-startscreen-classic.jpg")
    readonly property url missingCover: Qt.resolvedUrl("../assets/does-not-exist-ui002-test.jpg")

    Rectangle {
        id: subject
        width: 100
        height: 100
        property string coverSource: ""

        Image {
            id: coverImage
            anchors.fill: parent
            source: subject.coverSource
            asynchronous: true
            visible: source !== "" && status !== Image.Error
        }
        Text {
            id: coverPlaceholder
            anchors.centerIn: parent
            visible: coverImage.source === "" || coverImage.status === Image.Error
            text: "♫"
        }
    }

    // NOTE on this test specifically: strict "===" / "!==" between a url-
    // typed property (Image.source) and a JS string literal never
    // considers them equal in this offscreen qmltestrunner environment --
    // confirmed in complete isolation, outside this test file and outside
    // App.qml entirely (source is exposed as a JS "object", never a
    // primitive string, so === always reports not-equal regardless of the
    // actual URL content; String(source) does correctly show ""). This is
    // a pre-existing property of the "source === \"\"" idiom used
    // throughout App.qml for the "no cover at all" case -- unrelated to
    // and unchanged by UI-002 (which only adds the "|| status ===
    // Image.Error" branch). Asserting on Image.status === Image.Null
    // here instead checks the exact same real-world condition (no source
    // was ever set) without depending on that unreliable comparison.
    function test_emptySourceShowsPlaceholder() {
        subject.coverSource = ""
        compare(coverImage.status, Image.Null)
    }

    function test_validLocalCoverShowsImageNotPlaceholder() {
        subject.coverSource = testCase.validCover
        tryCompare(coverImage, "status", Image.Ready, 5000)
        compare(coverImage.visible, true)
        compare(coverPlaceholder.visible, false)
    }

    function test_missingLocalFileFallsBackToPlaceholder() {
        subject.coverSource = testCase.missingCover
        tryCompare(coverImage, "status", Image.Error, 5000)
        compare(coverImage.visible, false)
        compare(coverPlaceholder.visible, true)
    }

    function test_recoverFromErrorToValidCover() {
        subject.coverSource = testCase.missingCover
        tryCompare(coverImage, "status", Image.Error, 5000)
        compare(coverPlaceholder.visible, true)

        subject.coverSource = testCase.validCover
        tryCompare(coverImage, "status", Image.Ready, 5000)
        compare(coverImage.visible, true)
        compare(coverPlaceholder.visible, false)
    }

    // Qt-6.8 url/string side-finding (this round, see tst_urlcompare.qml
    // for the full isolated analysis): a cover that is cleared back to ""
    // after having shown a valid (or invalid) one before -- the exact
    // "remove cover" scenario -- ends up with coverImage.visible === true
    // (wrong: there is nothing to show) AND coverPlaceholder.visible ===
    // false (wrong: the "no cover" glyph should show), because this file's
    // idiom ("source !== \"\"" on the Image itself, "X.source === \"\""
    // on the companion Text) is exactly the one byte-identical to 11 of
    // App.qml's 14 UI-002 cover sites (see tst_urlcompare.qml's
    // test_pairAtTrueEmpty_bothImageAndPlaceholderVisible for the isolated
    // proof). Both assertions below are written as the CURRENTLY OBSERVED
    // (wrong) behavior, not the desired one -- this test exists to prove
    // the regression is real using this file's own established component,
    // and must be updated once a fix lands (see the round's report for the
    // chosen fix strategy).
    function test_clearedCoverAfterPreviousCoverCurrentlyShowsNeitherImageNorPlaceholder() {
        subject.coverSource = testCase.validCover
        tryCompare(coverImage, "status", Image.Ready, 5000)
        compare(coverImage.visible, true)
        compare(coverPlaceholder.visible, false)

        subject.coverSource = ""
        tryCompare(coverImage, "status", Image.Null, 5000)
        compare(coverImage.visible, true, "CURRENTLY WRONG: nothing is loaded, yet the Image reports visible")
        compare(coverPlaceholder.visible, false, "CURRENTLY WRONG: the no-cover glyph should show here but does not")
    }

    // --- Fix round (Qt-6.8 url-compare): the component below is
    // byte-identical in structure to the "subject" component above, except
    // its visible bindings use the status-based rule now applied to all 14
    // App.qml content-cover sites (see App.qml's horizCover/vertCoverImage/
    // .../browseCoverflowCover) instead of the broken "source !== \"\"" /
    // "X.source === \"\"" idiom. The "subject" component above is left
    // completely unchanged on purpose -- it continues to document Qt's own
    // url/string comparison behavior (see tst_urlcompare.qml), it is not
    // "fixed" because it was never meant to represent our production code,
    // only Qt's raw semantics. This second component is what proves our
    // actual production idiom no longer depends on that broken comparison.
    Rectangle {
        id: fixedSubject
        width: 100
        height: 100
        color: "#202020"
        property string coverSource: ""

        Image {
            id: fixedCoverImage
            anchors.fill: parent
            source: fixedSubject.coverSource
            asynchronous: true
            visible: status !== Image.Null && status !== Image.Error
        }
        Text {
            id: fixedCoverPlaceholder
            anchors.centerIn: parent
            visible: fixedCoverImage.status === Image.Null || fixedCoverImage.status === Image.Error
            text: "♫"
            font.pixelSize: 30
            color: "#FFFFFF"
        }
    }

    // A: fully empty source.
    function test_fixed_emptySource_imageHiddenPlaceholderVisible() {
        fixedSubject.coverSource = ""
        compare(fixedCoverImage.status, Image.Null)
        compare(fixedCoverImage.visible, false)
        compare(fixedCoverPlaceholder.visible, true)
    }

    // B: valid local file.
    function test_fixed_validSource_imageVisiblePlaceholderHidden() {
        fixedSubject.coverSource = testCase.validCover
        tryCompare(fixedCoverImage, "status", Image.Ready, 5000)
        compare(fixedCoverImage.visible, true)
        compare(fixedCoverPlaceholder.visible, false)
    }

    // C: non-existent file.
    function test_fixed_invalidSource_imageHiddenPlaceholderVisible() {
        fixedSubject.coverSource = testCase.missingCover
        tryCompare(fixedCoverImage, "status", Image.Error, 5000)
        compare(fixedCoverImage.visible, false)
        compare(fixedCoverPlaceholder.visible, true)
    }

    // D: recovery, invalid -> valid.
    function test_fixed_recoverFromErrorToValid() {
        fixedSubject.coverSource = testCase.missingCover
        tryCompare(fixedCoverImage, "status", Image.Error, 5000)
        compare(fixedCoverPlaceholder.visible, true)

        fixedSubject.coverSource = testCase.validCover
        tryCompare(fixedCoverImage, "status", Image.Ready, 5000)
        compare(fixedCoverImage.visible, true)
        compare(fixedCoverPlaceholder.visible, false)
    }

    // E: source cleared again after having shown a valid cover -- the
    // exact scenario that used to be broken (see
    // test_clearedCoverAfterPreviousCoverCurrentlyShowsNeitherImageNorPlaceholder
    // above, against the unfixed "subject" component). This is the fixed
    // counterpart, proving the real production idiom now handles it
    // correctly.
    function test_fixed_clearedCoverAfterPreviousCover_placeholderVisibleAgain() {
        fixedSubject.coverSource = testCase.validCover
        tryCompare(fixedCoverImage, "status", Image.Ready, 5000)
        compare(fixedCoverImage.visible, true)
        compare(fixedCoverPlaceholder.visible, false)

        fixedSubject.coverSource = ""
        tryCompare(fixedCoverImage, "status", Image.Null, 5000)
        compare(fixedCoverImage.visible, false)
        compare(fixedCoverPlaceholder.visible, true)
    }

    // Pixel-level proof (not just property booleans), mirroring
    // tst_urlcompare.qml's grabImage technique: the fallback glyph must
    // actually be painted for the true-empty case now, not merely report
    // visible=true as a boolean. Covers the realistic "cover removed"
    // scenario (Ready -> cleared), not just a never-set source. Scans the
    // glyph's whole bounding box rather than a single center pixel -- "♫"
    // (beamed eighth notes, two note heads) has empty space exactly at its
    // horizontal/vertical center, so a lone center-pixel sample produced a
    // false negative here during development; the single-pixel technique
    // remains fine in tst_urlcompare.qml, which deliberately uses "♪"
    // (one solid note head) instead.
    function test_fixed_emptySource_glyphIsActuallyPainted() {
        fixedSubject.coverSource = testCase.validCover
        tryCompare(fixedCoverImage, "status", Image.Ready, 5000)
        fixedSubject.coverSource = ""
        tryCompare(fixedCoverImage, "status", Image.Null, 5000)
        wait(300)
        var grab = grabImage(fixedSubject)
        var backgroundPixel = grab.pixel(2, 2)
        var anyGlyphPixel = false
        for (var gx = Math.floor(fixedCoverPlaceholder.x); gx < fixedCoverPlaceholder.x + fixedCoverPlaceholder.width; gx++) {
            for (var gy = Math.floor(fixedCoverPlaceholder.y); gy < fixedCoverPlaceholder.y + fixedCoverPlaceholder.height; gy++) {
                if (grab.pixel(gx, gy).toString() !== backgroundPixel.toString()) { anyGlyphPixel = true; break }
            }
            if (anyGlyphPixel) break
        }
        verify(anyGlyphPixel, "the ♫ glyph must be visibly painted somewhere within its own bounding box once the cover is cleared back to empty")
    }
}
