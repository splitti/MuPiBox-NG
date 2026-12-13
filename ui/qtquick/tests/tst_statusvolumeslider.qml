import QtQuick 2.15
import QtTest 1.2

// Percent-to-backend-unit conversion used by the status bar slider.
// The backend limit (max_volume) is the ceiling, not always 100.
TestCase {
    name: "StatusVolumeSlider"

    QtObject {
        id: subject
        function volumePercentTarget(percent, maxVolume) {
            var maximum = Math.max(1, Number(maxVolume || 0))
            var clamped = Math.max(0, Math.min(100, Number(percent) || 0))
            return Math.round(maximum * clamped / 100)
        }
    }

    function test_local_volume_safety_ceiling() {
        compare(subject.volumePercentTarget(0, 60), 0)
        compare(subject.volumePercentTarget(50, 60), 30)
        compare(subject.volumePercentTarget(100, 60), 60)
    }

    function test_spotify_or_full_range() {
        compare(subject.volumePercentTarget(25, 100), 25)
        compare(subject.volumePercentTarget(75, 100), 75)
    }

    function test_clamps_invalid_percentages() {
        compare(subject.volumePercentTarget(-10, 60), 0)
        compare(subject.volumePercentTarget(140, 60), 60)
        compare(subject.volumePercentTarget("invalid", 60), 0)
    }

    function test_small_ceiling() {
        compare(subject.volumePercentTarget(50, 5), 3)
        compare(subject.volumePercentTarget(100, 5), 5)
    }
}
