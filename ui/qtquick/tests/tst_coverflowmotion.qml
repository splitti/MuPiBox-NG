import QtQuick 2.15
import QtTest 1.2
import "../CoverflowMotion.js" as CoverflowMotion

// Deterministic tests for the scroll-relative Cover Flow pose shared by
// category and provider browse ListViews.
TestCase {
    name: "CoverflowMotion"

    function near(value, target, tolerance) {
        verify(Math.abs(value - target) <= tolerance,
               "expected " + target + " +/- " + tolerance + ", got " + value)
    }

    function test_center_is_frontal_full_size() {
        near(CoverflowMotion.distance(100, 200, -100, 600, -110), 0, 0.000001)
        compare(CoverflowMotion.tilt(0), 0)
        compare(CoverflowMotion.cardScale(0), 1)
        compare(CoverflowMotion.cardOpacity(0), 1)
        compare(CoverflowMotion.stacking(0), 100)
    }

    function test_neighbours_face_center_symmetrically() {
        compare(CoverflowMotion.tilt(-1), 60)
        compare(CoverflowMotion.tilt(1), -60)
        near(CoverflowMotion.cardScale(-1), 0.82, 0.000001)
        near(CoverflowMotion.cardScale(1), 0.82, 0.000001)
        near(CoverflowMotion.cardOpacity(-1), 0.70, 0.000001)
        near(CoverflowMotion.cardOpacity(1), 0.70, 0.000001)
    }

    function test_rotate_gradually_before_selected_index_changes() {
        // Cover centre is moved from one stride to the right, toward centre,
        // while ListView.currentIndex can still refer to the previous cover.
        var angles = []
        for (var offset = 1; offset >= 0; offset -= 0.1)
            angles.push(CoverflowMotion.tilt(offset))
        for (var i = 1; i < angles.length; ++i)
            verify(angles[i] > angles[i - 1], "step " + i + ": " + angles[i])
        near(angles[0], -60, 0.000001)
        near(angles[angles.length - 1], 0, 0.000001)
    }

    function test_swipe_motion_uses_viewport_not_integer_selection() {
        var cardWidth = 200, spacing = -110, stride = cardWidth + spacing
        var viewport = 600
        var itemX = 100
        var centerScroll = itemX + cardWidth / 2 - viewport / 2
        var rightNeighbourX = itemX + stride
        near(CoverflowMotion.distance(rightNeighbourX, cardWidth, centerScroll, viewport, spacing), 1, 0.000001)
        var halfway = centerScroll + stride / 2
        var d = CoverflowMotion.distance(rightNeighbourX, cardWidth, halfway, viewport, spacing)
        near(d, 0.5, 0.000001)
        near(CoverflowMotion.tilt(d), -30, 0.000001)
        near(CoverflowMotion.cardScale(d), 0.91, 0.000001)
        near(CoverflowMotion.cardOpacity(d), 0.85, 0.000001)
    }

    function test_community_theme_motion_parameters() {
        near(CoverflowMotion.tilt(-1, 48), 48, 0.000001)
        near(CoverflowMotion.tilt(0.5, 48), -24, 0.000001)
        near(CoverflowMotion.cardScale(1, 0.88), 0.88, 0.000001)
        near(CoverflowMotion.cardScale(0.5, 0.88), 0.94, 0.000001)
        near(CoverflowMotion.cardOpacity(-1, 0.82), 0.82, 0.000001)
        near(CoverflowMotion.cardOpacity(-0.5, 0.82), 0.91, 0.000001)
    }

    function test_angles_and_scale_never_exceed_limits() {
        for (var d = -6; d <= 6; d += 0.25) {
            verify(Math.abs(CoverflowMotion.tilt(d)) <= 60)
            verify(CoverflowMotion.cardScale(d) >= 0.82 && CoverflowMotion.cardScale(d) <= 1)
            verify(CoverflowMotion.cardOpacity(d) >= 0.7 && CoverflowMotion.cardOpacity(d) <= 1)
        }
        compare(CoverflowMotion.tilt(Infinity), 0)
        compare(CoverflowMotion.distance(0, 0, 0, 800, 0), 0)
    }
}
