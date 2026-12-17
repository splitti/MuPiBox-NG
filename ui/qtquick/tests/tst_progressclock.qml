import QtQuick 2.15
import QtTest 1.2
import "../ProgressClock.js" as ProgressClock

// Tests the same clock math imported by App.qml. All timestamps are simulated,
// so tests are deterministic and do not depend on real audio or wall-clock time.
TestCase {
    id: testCase
    name: "ProgressClock"

    function nearly(actual, expected, tolerance) {
        verify(Math.abs(actual - expected) <= tolerance,
               "expected " + expected + " +/- " + tolerance + ", got " + actual)
    }

    function test_stale_sample_does_not_move_thumb_backwards() {
        var clock = ProgressClock.reconcile(null, 10, 0, true, "track:a", 200, false)
        var ahead = ProgressClock.positionAt(clock, 750, 200)
        clock = ProgressClock.reconcile(clock, 10.5, 750, true, "track:a", 200, false)
        verify(clock.position >= ahead)
        verify(clock.rate < 1)
        verify(ProgressClock.positionAt(clock, 850, 200) > ahead)
    }

    function test_repeated_quantized_backend_samples_stay_monotonic() {
        var clock = ProgressClock.reconcile(null, 10, 0, true, "track:a", 200, false)
        var previous = 10
        for (var i = 1; i <= 40; ++i) {
            var now = i * 750
            // The Go backend samples at 500ms granularity, not every UI poll.
            var rawPosition = 10 + Math.floor(now / 500) * 0.5
            clock = ProgressClock.reconcile(clock, rawPosition, now, true, "track:a", 200, false)
            var displayed = ProgressClock.positionAt(clock, now, 200)
            verify(displayed >= previous - 0.000001, "backwards at poll " + i)
            verify(Math.abs(displayed - rawPosition) < 1.2, "drift at poll " + i)
            previous = displayed
        }
    }

    function test_short_explicit_backward_seek_is_immediate() {
        var clock = ProgressClock.reconcile(null, 20, 0, true, "track:a", 200, false)
        clock = ProgressClock.reconcile(clock, 19.5, 400, true, "track:a", 200, true)
        nearly(ProgressClock.positionAt(clock, 400, 200), 19.5, 0.00001)
        compare(clock.rate, 1)
    }

    function test_explicit_forward_seek_is_immediate() {
        var clock = ProgressClock.reconcile(null, 20, 0, true, "track:a", 200, false)
        clock = ProgressClock.reconcile(clock, 90, 500, true, "track:a", 200, true)
        nearly(ProgressClock.positionAt(clock, 500, 200), 90, 0.00001)
    }

    function test_external_large_seeks_are_not_filtered() {
        var clock = ProgressClock.reconcile(null, 20, 0, true, "track:a", 200, false)
        clock = ProgressClock.reconcile(clock, 4, 750, true, "track:a", 200, false)
        nearly(clock.position, 4, 0.00001)
        clock = ProgressClock.reconcile(clock, 55, 1500, true, "track:a", 200, false)
        nearly(clock.position, 55, 0.00001)
    }

    function test_track_change_resets_without_carrying_old_progress() {
        var clock = ProgressClock.reconcile(null, 150, 0, true, "track:a", 200, false)
        clock = ProgressClock.reconcile(clock, 1, 750, true, "track:b", 100, false)
        nearly(clock.position, 1, 0.00001)
    }

    function test_pause_and_resume_do_not_drift() {
        var clock = ProgressClock.reconcile(null, 40, 0, true, "track:a", 200, false)
        clock = ProgressClock.reconcile(clock, 40.5, 750, false, "track:a", 200, false)
        compare(ProgressClock.positionAt(clock, 4000, 200), 40.5)
        clock = ProgressClock.reconcile(clock, 40.5, 4000, true, "track:a", 200, false)
        nearly(clock.position, 40.5, 0.00001)
        nearly(ProgressClock.positionAt(clock, 5000, 200), 41.5, 0.00001)
    }

    function test_spotify_millisecond_sample_and_new_uri() {
        var clock = ProgressClock.reconcile(null, 25120 / 1000, 0, true,
                                           "spotify:track:one", 300, false)
        clock = ProgressClock.reconcile(clock, 25600 / 1000, 700, true,
                                        "spotify:track:one", 300, false)
        verify(clock.position >= 25.82)
        clock = ProgressClock.reconcile(clock, 900 / 1000, 1000, true,
                                        "spotify:track:two", 180, false)
        nearly(clock.position, 0.9, 0.00001)
    }

    function test_sendspin_buffering_freezes_old_track_then_new_track_resets() {
        var clock = ProgressClock.reconcile(null, 50, 0, true, "ma:one", 200, false)
        clock = ProgressClock.reconcile(clock, 51, 1000, false, "ma:one", 200, false)
        compare(ProgressClock.positionAt(clock, 4000, 200), 51)
        clock = ProgressClock.reconcile(clock, 0, 4000, true, "ma:two", 180, false)
        compare(ProgressClock.positionAt(clock, 5000, 180), 1)
    }

    function test_clamps_to_duration_and_handles_invalid_samples() {
        var clock = ProgressClock.reconcile(null, NaN, 0, true, "track:a", 12, false)
        compare(clock.position, 0)
        clock = ProgressClock.reconcile(clock, 14, 750, true, "track:a", 12, true)
        compare(clock.position, 12)
        compare(ProgressClock.positionAt(clock, 10000, 12), 12)
    }
}
