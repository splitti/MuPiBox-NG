import QtQuick
import QtTest
import ".."

Item {
    width: 800; height: 480

    Item {
        id: host
        property real uiScale: 1
        property color panelColor: "black"
        property color lineColor: "gray"
        property color statusTextColor: "white"
        property var calls: []
        property int status: 0
        function trUi(key) { return key }
        function requestJson(method, path, body, ok, fail) {
            calls.push({method: method, path: path, body: body})
            if (method === "GET") ok({alarms: [{id: "a", time: "23:55", days: ["mon","fri"], enabled: true, folder: "songs"}]})
            else if (status) fail(status)
            else ok({})
        }
    }

    AlarmSetup { id: setup; anchors.fill: parent; host: host }
    SignalSpy { id: closes; target: setup; signalName: "closed" }

    TestCase {
        name: "AlarmSetup"
        when: windowShown

        function test_editAndSaveWithPIN() {
            compare(setup.alarms.length, 1)
            compare(setup.presetOf(setup.alarms[0].days), -1)
            setup.shift(0, 5)
            compare(setup.alarms[0].time, "00:00")
            setup.shift(0, -5)
            compare(setup.alarms[0].time, "23:55")
            host.status = 403
            setup.askPIN = true
            var keys = ["1","2","3","4"]
            for (var i = 0; i < keys.length; ++i) setup.press(keys[i])
            compare(setup.errorText, "profile.incorrect_pin")
            compare(closes.count, 0)
            host.status = 0
            for (var j = 0; j < keys.length; ++j) setup.press(keys[j])
            compare(closes.count, 1)
            var put = host.calls[host.calls.length - 1]
            compare(put.method, "PUT")
            compare(put.body.pin, "1234")
            compare(put.body.alarms[0].folder, "songs") // kept as chosen in the Admin
        }
    }
}
