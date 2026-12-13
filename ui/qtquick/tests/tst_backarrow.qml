import QtQuick
import QtTest 1.2
import ".."

// Smoke test: the font-independent navigation glyph must load and resize
// in Qt Quick itself (without any theme fonts or backend).
TestCase {
    name: "BackArrow"
    when: windowShown
    width: 180
    height: 110
    visible: true

    BackArrow {
        id: arrow
        width: 32
        height: 32
        x: 40
        y: 30
        ink: "#FFFFFF"
        lineThickness: 3.4
    }

    function test_arrowRendersAtBothTouchSizes() {
        verify(arrow.visible)
        compare(arrow.width, 32)
        compare(arrow.height, 32)
        compare(arrow.lineThickness, 3.4)
        arrow.width = 40
        arrow.height = 40
        arrow.lineThickness = 3.8
        compare(arrow.width, 40)
        compare(arrow.height, 40)
        compare(arrow.lineThickness, 3.8)
    }
}
