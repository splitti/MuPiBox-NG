import QtQuick 2.15

// Moves decorations in steps of real time. Nothing is redrawn between two
// steps, so the interval bounds the frame rate of the whole effect.
Timer {
    id: clock
    signal step(int elapsed)
    property double last: Date.now()
    repeat: true
    running: true
    onTriggered: {
        const now = Date.now()
        // A clock change or a busy moment must not make everything jump.
        const elapsed = Math.max(0, Math.min(4 * interval, now - last))
        last = now
        step(elapsed)
    }
}
