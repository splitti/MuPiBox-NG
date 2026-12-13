import QtQuick
import QtQuick.Controls
import "UiStrings.js" as UiStrings

// Single touch surface over the shared box-local Tonstudio API. RFID and
// controller integrations can use the same API without creating parallel audio
// sessions. Every destructive action is explicit; closing stops the microphone.
Item {
    id: studio
    property string apiBase: "http://127.0.0.1:8090"
    property string language: "en"
    property color foreground: "#ffffff"
    property color panel: "#243445"
    property color accent: "#ed7caa"
    property var inputs: []
    property var outputs: []
    property var recordings: []
    property string mode: "record"
    property bool active: false
    property bool liveEnabled: false
    property string activeMode: ""
    property string errorText: ""
    property bool busy: false

    function trUi(key) { return UiStrings.text(language,key) }
    function request(method, url, payload, callback) {
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            var data = null
            try { data = JSON.parse(xhr.responseText || "null") } catch (e) {}
            if (xhr.status >= 200 && xhr.status < 300) {
                if (callback) callback(data)
            } else {
                errorText = data && (data.error || data.message)
                    ? String(data.error || data.message)
                    : trUi("studio.audio_unavailable") + xhr.status + ")"
                busy = false
            }
        }
        xhr.open(method, apiBase + url)
        if (payload !== null) xhr.setRequestHeader("Content-Type", "application/json")
        xhr.send(payload === null ? null : JSON.stringify(payload))
    }
    function refresh() {
        request("GET", "/api/tonstudio/devices", null, function(data) {
            inputs = data.inputs || []
            outputs = data.outputs || []
        })
        refreshStatus()
        refreshRecordings()
    }
    function refreshStatus() {
        request("GET", "/api/tonstudio/status", null, function(data) {
            var wasActive = active
            liveEnabled = !!data.live_enabled
            active = !!data.active
            activeMode = data.mode || ""
            busy = false
            if (wasActive && !active) refreshRecordings()
        })
    }
    function refreshRecordings() {
        request("GET", "/api/tonstudio/recordings", null, function(data) {
            recordings = data || []
        })
    }
    function startMode() {
        if (busy || active) return
        var source = inputs[microphone.currentIndex]
        var sink = outputs[speaker.currentIndex]
        if (!source) { errorText = trUi("studio.please_connect_a_microphone"); return }
        if (mode !== "record" && !sink) { errorText = trUi("studio.please_select_a_speaker"); return }
        busy = true
        errorText = ""
        request("POST", "/api/tonstudio/start",
                {mode:mode,input:source.id,output:sink ? sink.id : ""}, function(data) {
            active = !!data.active
            activeMode = data.mode || mode
            busy = false
            if (!studio.visible && active) stopMode()
        })
    }
    function stopMode() {
        if (!active) return
        busy = true
        request("POST", "/api/tonstudio/stop", null, function() {
            active = false
            activeMode = ""
            busy = false
            refreshRecordings()
        })
    }
    onVisibleChanged: {
        if (visible) refresh()
        else if (active) stopMode()
    }
    Component.onCompleted: if (visible) refresh()
    Dialog {
        id: deleteConfirmation
        modal: true
        anchors.centerIn: parent
        title: studio.trUi("studio.delete_recording")
        standardButtons: Dialog.Yes | Dialog.No
        property string recordingID: ""
        onAccepted: studio.request("DELETE", "/api/tonstudio/recordings/" + encodeURIComponent(recordingID),
                                    null, function() { studio.refreshRecordings() })
    }
    Timer {
        interval: 2000
        repeat: true
        running: studio.visible
        onTriggered: studio.refreshStatus()
    }

    Rectangle { anchors.fill: parent; color: studio.panel }
    Column {
        x: 24
        y: 96
        width: parent.width - 48
        spacing: 10

        Row {
            spacing: 10
            Repeater {
                model: [
                    {id:"record",label:studio.trUi("studio.mode_record")},
                    {id:"stage",label:studio.trUi("studio.mode_stage")},
                    {id:"karaoke",label:studio.trUi("studio.mode_karaoke")}
                ]
                delegate: Button {
                    width: (studio.width - 68) / 3
                    height: 48
                    enabled: !studio.active && !studio.busy && (modelData.id === "record" || studio.liveEnabled)
                    text: modelData.label
                    highlighted: studio.mode === modelData.id
                    onClicked: studio.mode = modelData.id
                }
            }
        }
        Row {
            spacing: 12
            Column {
                spacing: 3
                Text {
                    text: studio.trUi("studio.microphone")
                    color: studio.foreground
                    font.pixelSize: 14
                }
                ComboBox {
                    id: microphone
                    width: (studio.width - 60) / 2
                    height: 46
                    model: studio.inputs.map(function(d) { return d.name })
                    enabled: !studio.active
                }
            }
            Column {
                spacing: 3
                Text {
                    text: studio.trUi("studio.speaker")
                    color: studio.foreground
                    font.pixelSize: 14
                }
                ComboBox {
                    id: speaker
                    width: (studio.width - 60) / 2
                    height: 46
                    enabled: studio.mode !== "record" && !studio.active
                    model: studio.outputs.map(function(d) { return d.name })
                    Component.onCompleted: chooseSpeaker()
                    function chooseSpeaker() {
                        for (var i=0; i<studio.outputs.length; ++i)
                            if (!studio.outputs[i].bluetooth) { currentIndex=i; return }
                    }
                    onModelChanged: chooseSpeaker()
                }
            }
        }
        Row {
            width: parent.width
            spacing: 12
            Button {
                width: 210
                height: 51
                text: studio.active
                      ? studio.trUi("studio.stop")
                      : studio.trUi("studio.start")
                enabled: !studio.busy && (studio.active || (studio.inputs.length > 0 && (studio.mode === "record" || studio.liveEnabled)))
                highlighted: true
                onClicked: studio.active ? studio.stopMode() : studio.startMode()
            }
            Text {
                width: parent.width - 230
                anchors.verticalCenter: parent.verticalCenter
                color: studio.foreground
                font.pixelSize: 13
                wrapMode: Text.WordWrap
                text: studio.active
                      ? studio.trUi("studio.microphone_active") + studio.trUi("studio.mode_" + studio.activeMode)
                      : studio.mode === "record"
                        ? studio.trUi("studio.maximum_5_minutes_per_recording")
                        : !studio.liveEnabled && studio.mode !== "record"
                          ? studio.trUi("studio.parents_must_enable_live_audio_first")
                        : studio.mode === "karaoke"
                          ? studio.trUi("studio.start_local_music_first_no_spotify_mixing")
                          : studio.trUi("studio.caution_feedback_and_latency_possible")
            }
        }
        Text {
            visible: studio.errorText.length > 0
            width: parent.width
            color: "#ffad98"
            font.pixelSize: 13
            elide: Text.ElideRight
            text: studio.errorText
        }
        Text {
            text: studio.trUi("studio.my_recordings")
            color: studio.foreground
            font.pixelSize: 17
            font.bold: true
        }
        ListView {
            width: parent.width
            height: 118
            clip: true
            model: studio.recordings
            spacing: 5
            delegate: Rectangle {
                width: ListView.view.width
                height: 50
                radius: 7
                color: Qt.darker(studio.panel, 1.18)
                Row {
                    anchors.fill: parent
                    anchors.margins: 4
                    spacing: 7
                    Text {
                        width: parent.width - 184
                        anchors.verticalCenter: parent.verticalCenter
                        color: studio.foreground
                        text: modelData.id.replace("aufnahme-", "").replace(".wav", "")
                        elide: Text.ElideRight
                        font.pixelSize: 13
                    }
                    Button {
                        text: studio.trUi("studio.play")
                        height: 42
                        width: 95
                        onClicked: studio.request("POST", "/api/tonstudio/play", {id:modelData.id}, null)
                    }
                    Button {
                        text: studio.trUi("studio.delete")
                        height: 42
                        width: 75
                        enabled: !studio.active
                        onClicked: {
                            deleteConfirmation.recordingID = modelData.id
                            deleteConfirmation.open()
                        }
                    }
                }
            }
        }
    }
}
