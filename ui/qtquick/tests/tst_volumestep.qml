import QtQuick 2.15
import QtTest 1.2

// Regression tests for the Classic-inspired volume +/- interaction.
// Mirrors App.qml's volumeStepTarget() exactly.
TestCase {
    name: "VolumeStep"

    QtObject {
        id: subject
        property int volumeStepPercent: 5

        function volumeStepTarget(current, max, direction) {
            max = Math.max(1, Number(max || 0))
            var step = Math.max(1, Math.round(max * volumeStepPercent / 100))
            return Math.max(0, Math.min(max, Math.round(Number(current || 0)) + direction * step))
        }
    }

    function test_local_range_moves_by_five_percent() {
        compare(subject.volumeStepTarget(30, 60, 1), 33)
        compare(subject.volumeStepTarget(30, 60, -1), 27)
    }

    function test_spotify_range_moves_by_five_percent() {
        compare(subject.volumeStepTarget(40, 100, 1), 45)
        compare(subject.volumeStepTarget(40, 100, -1), 35)
    }

    function test_clamps_at_range_boundaries() {
        compare(subject.volumeStepTarget(2, 60, -1), 0)
        compare(subject.volumeStepTarget(58, 60, 1), 60)
        compare(subject.volumeStepTarget(95, 100, 1), 100)
    }

    function test_small_range_still_moves() {
        compare(subject.volumeStepTarget(2, 5, 1), 3)
        compare(subject.volumeStepTarget(2, 5, -1), 1)
    }

    function test_configurable_ten_percent() {
        subject.volumeStepPercent = 10
        compare(subject.volumeStepTarget(30, 60, 1), 36)
        compare(subject.volumeStepTarget(40, 100, -1), 30)
        subject.volumeStepPercent = 5
    }
    function test_fine_one_and_two_percent() {
        subject.volumeStepPercent = 1
        compare(subject.volumeStepTarget(30, 100, 1), 31)
        subject.volumeStepPercent = 2
        compare(subject.volumeStepTarget(30, 100, -1), 28)
        subject.volumeStepPercent = 5
    }
    function test_invalid_max_uses_safe_minimum() {
        compare(subject.volumeStepTarget(0, 0, 1), 1)
        compare(subject.volumeStepTarget(1, 0, -1), 0)
    }
}
