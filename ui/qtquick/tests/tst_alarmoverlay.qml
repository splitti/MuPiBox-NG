import QtQuick
import QtTest
import ".."

TestCase {
    id: test
    name: "AlarmOverlay"
    when: windowShown
    width: 800; height: 480; visible: true

    QtObject {
        id: host
        property var calls: []
        property int ended: 0
        function trUi(key) { return key }
        function requestJson(method, path, payload, done, failed) { calls = calls.concat([method + " " + path]); done({}) }
        function alarmEnded() { ended++ }
        property int wakes: 0
        function wakeDisplay() { wakes++ }
    }
    AlarmOverlay { id: overlay; anchors.fill: parent; host: host; alarm: ({id: "a", time: "07:00"}) }

    function test_keepsTheDisplayAwake() {
        tryVerify(function() { return host.wakes > 0 })
    }

    function test_buttons() {
        mouseClick(findChild(overlay, "alarmSnooze"))
        mouseClick(findChild(overlay, "alarmStop"))
        compare(host.calls, ["POST /api/alarms/snooze", "POST /api/alarms/stop"])
        compare(host.ended, 2)
    }
}
