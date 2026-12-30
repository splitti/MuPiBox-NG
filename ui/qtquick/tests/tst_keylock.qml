import QtQuick 2.15
import QtTest 1.2
import ".." as UI

TestCase {
    id: test
    name: "KeyLock"
    when: windowShown
    visible: true
    width: 800; height: 480
    property int below: 0
    property var asked: null
    UI.App {
        id: app
        anchors.fill: parent
        function requestJson(method, path, body, done, failed) { if (path === "/api/parental-control/touch-pin") test.asked = {pin: body.pin, done: done, failed: failed} }
    }
    MultiPointTouchArea { id: probe; parent: app; anchors.fill: parent; z: 940; enabled: false; visible: enabled; onPressed: function(p) { test.below += p.length } }
    function named(item, name) {
        if (item.objectName === name) return item
        var list = item.children || []
        for (var i = 0; i < list.length; i++) { var found = named(list[i], name); if (found) return found }
        return null
    }
    function hold(ms) {
        var b = named(app, "key-lock-release")
        mousePress(b); wait(ms); mouseRelease(b)
    }
    function init() {
        app.parentalLocked = false; app.touchPINSet = false
        app.extras = {}; app.unlockKeys(); below = 0; asked = null
    }
    function cleanup() { probe.enabled = false }

    function test_off_by_default() {
        verify(!named(app, "status-key-lock").visible)
        app.lockKeys()
        verify(!app.keyLocked)
    }
    function test_takes_every_finger() {
        app.extras = {key_lock: "hold"}
        probe.enabled = true
        var t = touchEvent(app)
        t.press(1, app, 200, 200).commit(); t.release(1, app, 200, 200).commit()
        verify(below > 0, "the probe sees touches while unlocked")
        verify(named(app, "status-key-lock").visible)
        app.lockKeys()
        verify(app.keyLocked)
        below = 0
        t = touchEvent(app)
        t.press(1, app, 200, 200).press(2, app, 400, 200).commit()
        t.release(1, app, 200, 200).release(2, app, 400, 200).commit()
        mouseClick(app, 300, 300)
        compare(below, 0)
        tryCompare(named(app, "key-lock-hint"), "opacity", 1)
    }
    function test_hold_unlocks() {
        app.extras = {key_lock: "hold"}
        app.lockKeys()
        hold(400)
        verify(app.keyLocked, "a short press does nothing")
        hold(3200)
        verify(!app.keyLocked)
    }
    function test_pin() {
        app.extras = {key_lock: "pin"}
        app.touchPINSet = true
        app.lockKeys()
        var pad = named(app, "key-lock-pin")
        hold(3200)
        verify(app.keyLocked); verify(pad.opened)
        for (var i = 0; i < 4; i++) pad.enterDigit("1")
        compare(asked.pin, "1111")
        asked.failed(403)
        verify(app.keyLocked); verify(pad.opened); verify(pad.errorText !== "")
        for (i = 0; i < 4; i++) pad.enterDigit("2")
        asked.done()
        verify(!app.keyLocked); verify(!pad.opened)
    }
    function test_never_locked_out() {
        app.extras = {key_lock: "pin"} // no PIN on the box
        app.lockKeys(); app.releaseKeys()
        verify(!app.keyLocked)
        app.lockKeys(); app.extras = {}
        verify(!app.keyLocked, "switched off in Admin")
        app.extras = {key_lock: "hold"}
        app.lockKeys(); app.parentalLocked = true
        verify(!app.keyLocked, "the lock screen has its own rules")
    }
}
