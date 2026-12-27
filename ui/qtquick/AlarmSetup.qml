import QtQuick
import QtQuick.Controls 2.15

// Alarms on the display, for parents: every change is saved with the sleep
// timer PIN. Sound and media are chosen in the Admin and kept as they are.
Item {
    id: setup
    property var host
    property var alarms: []
    property bool ready: false
    property bool busy: false
    property bool askPIN: false
    property string pin: ""
    property string errorText: ""
    signal closed()

    readonly property var dayOrder: ["mon","tue","wed","thu","fri","sat","sun"]
    readonly property var presets: [[], ["mon","tue","wed","thu","fri","sat","sun"], ["mon","tue","wed","thu","fri"], ["sat","sun"]]
    readonly property var presetKeys: ["alarm.once", "alarm.daily", "alarm.weekdays", "alarm.weekend"]

    function presetOf(days) {
        var key = dayOrder.filter(function(d) { return (days || []).indexOf(d) >= 0 }).join(",")
        for (var i = 0; i < presets.length; ++i) if (presets[i].join(",") === key) return i
        return -1 // chosen day by day in the Admin
    }
    function change(index, patch) {
        var list = alarms.slice()
        list[index] = Object.assign({}, list[index], patch)
        alarms = list
    }
    function shift(index, minutes) {
        var parts = alarms[index].time.split(":")
        var total = (Number(parts[0]) * 60 + Number(parts[1]) + minutes + 1440) % 1440
        change(index, {time: ("0" + Math.floor(total / 60)).slice(-2) + ":" + ("0" + total % 60).slice(-2)})
    }
    function add() {
        if (alarms.length >= 10) return
        alarms = alarms.concat([{id: "box-" + Date.now().toString(36), time: "07:00", days: presets[2], enabled: true}])
    }
    function remove(index) { alarms = alarms.filter(function(_, i) { return i !== index }) }
    function load() {
        host.requestJson("GET", "/api/alarms", null, function(data) {
            alarms = data && data.alarms ? data.alarms : []
            ready = true
        }, function() { errorText = host.trUi("power.failed") })
    }
    function press(key) {
        if (key === "←") pin = pin.slice(0, -1)
        else if (key === "×") { askPIN = false; pin = ""; errorText = "" }
        else if (pin.length < 4) pin += key
        if (pin.length === 4) save()
    }
    function save() {
        if (busy) return
        busy = true
        var code = pin
        pin = ""
        host.requestJson("PUT", "/api/alarms", {alarms: alarms, pin: code}, function() {
            busy = false
            setup.closed()
        }, function(status) {
            busy = false
            errorText = host.trUi(status === 429 ? "profile.locked" : status === 403 ? "profile.incorrect_pin" : "power.failed")
        })
    }
    Component.onCompleted: load()

    Rectangle { anchors.fill: parent; color: "#b0000000"; MouseArea { anchors.fill: parent } }
    Rectangle {
        anchors.centerIn: parent
        width: Math.min(parent.width - 16, 640 * setup.host.uiScale)
        height: Math.min(parent.height - 16, 440 * setup.host.uiScale)
        color: setup.host.panelColor
        border.color: setup.host.lineColor
        radius: 16 * setup.host.uiScale
        Column {
            anchors.fill: parent; anchors.margins: 12 * setup.host.uiScale; spacing: 8 * setup.host.uiScale
            Text {
                width: parent.width; horizontalAlignment: Text.AlignHCenter
                color: setup.host.statusTextColor; font.bold: true; font.pixelSize: 20 * setup.host.uiScale
                text: setup.askPIN ? setup.host.trUi("profile.enter_pin") : setup.host.trUi("alarm.title")
            }
            Text {
                width: parent.width; horizontalAlignment: Text.AlignHCenter
                visible: setup.askPIN || setup.errorText !== ""
                color: setup.host.statusTextColor; font.pixelSize: 16 * setup.host.uiScale
                text: setup.errorText || "●".repeat(setup.pin.length) + "○".repeat(4 - setup.pin.length)
            }
            ListView {
                width: parent.width
                height: parent.height - 110 * setup.host.uiScale
                visible: !setup.askPIN
                clip: true; spacing: 6 * setup.host.uiScale
                model: setup.alarms
                delegate: Row {
                    required property var modelData
                    required property int index
                    width: ListView.view.width; height: 44 * setup.host.uiScale; spacing: 4 * setup.host.uiScale
                    readonly property real unit: (width - 6 * spacing) / 20
                    Switch { width: parent.unit * 3; height: parent.height; checked: !!parent.modelData.enabled; onToggled: setup.change(parent.index, {enabled: checked}) }
                    Button { width: parent.unit * 2; height: parent.height; text: "−"; autoRepeat: true; onClicked: setup.shift(parent.index, -5) }
                    Text {
                        width: parent.unit * 4; height: parent.height
                        horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter
                        textFormat: Text.PlainText
                        color: setup.host.statusTextColor; font.pixelSize: 22 * setup.host.uiScale; text: parent.modelData.time
                    }
                    Button { width: parent.unit * 2; height: parent.height; text: "+"; autoRepeat: true; onClicked: setup.shift(parent.index, 5) }
                    Button { width: parent.unit * 2; height: parent.height; text: "+1h"; onClicked: setup.shift(parent.index, 60) }
                    Button {
                        readonly property int preset: setup.presetOf(parent.modelData.days)
                        width: parent.unit * 5; height: parent.height
                        text: setup.host.trUi(preset < 0 ? "alarm.custom_days" : setup.presetKeys[preset])
                        onClicked: setup.change(parent.index, {days: setup.presets[(preset + 1) % setup.presets.length]})
                    }
                    Button { width: parent.unit * 2; height: parent.height; text: "×"; onClicked: setup.remove(parent.index) }
                }
            }
            Row {
                width: parent.width; spacing: 8 * setup.host.uiScale
                visible: !setup.askPIN
                Button { width: (parent.width - 2 * parent.spacing) / 3; height: 44 * setup.host.uiScale; text: "+"; enabled: setup.ready && setup.alarms.length < 10; onClicked: setup.add() }
                Button { width: (parent.width - 2 * parent.spacing) / 3; height: 44 * setup.host.uiScale; text: setup.host.trUi("alarm.save"); enabled: setup.ready; onClicked: { setup.errorText = ""; setup.pin = ""; setup.askPIN = true } }
                Button { width: (parent.width - 2 * parent.spacing) / 3; height: 44 * setup.host.uiScale; text: setup.host.trUi("alarm.close"); onClicked: setup.closed() }
            }
            Grid {
                id: pad
                anchors.horizontalCenter: parent.horizontalCenter
                width: parent.width * 0.6; columns: 3; spacing: 5 * setup.host.uiScale
                visible: setup.askPIN
                Repeater {
                    model: ["1","2","3","4","5","6","7","8","9","←","0","×"]
                    delegate: Button {
                        required property string modelData
                        width: (pad.width - 2 * pad.spacing) / 3; height: 44 * setup.host.uiScale
                        text: modelData; enabled: !setup.busy
                        onClicked: setup.press(modelData)
                    }
                }
            }
        }
    }
}
