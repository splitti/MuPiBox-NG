import QtQuick 2.15
import QtTest 1.2

// Regression tests for the title/metadata inset under media covers: with a
// strongly rounded card (Dreamy Pastel, radius factor 1.8) the bottom corner
// and its outline cut into the subtitle line ("1 Medium", "Spielen &
// lernen"). Like the other tests here this does not load App.qml; the two
// functions below must stay byte-identical to cardTextInset/cardTextLift in
// App.qml.
//
// Run with: qmltestrunner -input ui/qtquick/tests
TestCase {
    name: "CardTextInset"

    QtObject {
        id: subject
        property var themeDef: ({ cardBorder: 0 })
        function cardTextInset(radius, baselineGap, minimum) {
            var r = Math.max(0, radius)
            var d = Math.max(0, Math.min(r, baselineGap))
            var curve = r - Math.sqrt(r * r - (r - d) * (r - d))
            var outline = Math.max(1, themeDef.cardBorder + 1)
            return Math.max(minimum, Math.ceil(curve + outline + 2))
        }
        function cardTextLift(radius) {
            return Math.max(0, Math.min(4, Math.round((radius - 16) / 3)))
        }
    }

    // Inner edge of the rounded outline at height d above the bottom.
    function cornerEdge(r, d, outline) {
        var dd = Math.min(r, d)
        return r - Math.sqrt(r * r - (r - dd) * (r - dd)) + outline
    }

    function test_regularThemesKeepTheirMargin() {
        subject.themeDef = { cardBorder: 0 }
        compare(subject.cardTextInset(16, 7, 10), 10)
        compare(subject.cardTextInset(14, 6, 9), 9)
        compare(subject.cardTextInset(0, 0, 9), 9)
        compare(subject.cardTextLift(16), 0)
        compare(subject.cardTextLift(12), 0)
    }

    function test_roundCardsClearTheCorner() {
        subject.themeDef = { cardBorder: 2 }
        // Dreamy Pastel, large UI: radius 1.8 x 16.
        var inset = subject.cardTextInset(28.8, 7, 10)
        compare(inset, 15)
        verify(inset > cornerEdge(28.8, 7, 3))
        compare(subject.cardTextLift(28.8), 4)
        // Custom theme at 200 % rounding; lift is capped.
        verify(subject.cardTextInset(32, 6, 9) > cornerEdge(32, 6, 3))
        compare(subject.cardTextLift(40), 4)
    }

    function test_textAboveTheCornerNeedsNoExtraInset() {
        subject.themeDef = { cardBorder: 2 }
        // Baseline higher than the radius: only outline and padding remain.
        compare(subject.cardTextInset(20, 30, 9), 9)
    }
}
