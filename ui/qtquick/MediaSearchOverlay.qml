import QtQuick 2.15

// Entirely optional child-facing search overlay. Only the small launcher
// and enabledByAdmin binding live in App.qml. No provider logic is duplicated:
// GET /api/library/search supplies the same playback/browse targets as Home.
Item {
    id: searchPanel
    property bool opened: false
    property bool enabledByAdmin: false
    property bool tidalAvailable: false
    property string apiBase: ""
    property var keyboard: null
    property var labels: ({})
    property color backgroundColor: "#101827"
    property color panelColor: "#253044"
    property color cardColor: "#1c2735"
    property color lineColor: "#506070"
    property color textColor: "white"
    property color mutedColor: "#aab4c4"
    property color accentColor: "#8b5cf6"
    property color accentTextColor: "#101827"
    property string fontFamily: "DejaVu Sans"
    property real radiusFactor: 1
    property var results: []
    property int total: 0
    property bool loading: false
    property string errorMessage: ""
    property string source: "all"
    property int requestSerial: 0

    signal chosen(var item)

    visible: opened && enabledByAdmin
    onEnabledByAdminChanged: if (!enabledByAdmin && opened) closeSearch()

    function openSearch() {
        if (!enabledByAdmin) return
        opened = true
        focusInput()
    }
    function focusInput() {
        if (!opened || !keyboard) return
        searchInput.forceActiveFocus()
        keyboard.target = searchInput
    }
    function dismissKeyboard() {
        if (keyboard && keyboard.target === searchInput) keyboard.target = null
    }
    function closeSearch() {
        requestSerial += 1
        debounce.stop()
        dismissKeyboard()
        opened = false
        searchInput.text = ""
        results = []
        total = 0
        source = "all"
        loading = false
        errorMessage = ""
    }
    function chooseResult(item) {
        // Closing clears the model and can destroy the clicked delegate.
        closeSearch()
        chosen(item)
    }
    function queueSearch() {
        requestSerial += 1 // also invalidate any older in-flight response
        debounce.stop()
        results = []
        total = 0
        errorMessage = ""
        loading = false
        if (opened && enabledByAdmin && searchInput.text.trim().length >= 2) {
            loading = true
            debounce.restart()
        }
    }
    function fetchResults() {
        if (!opened || !enabledByAdmin) return
        var text = searchInput.text.trim()
        if (text.length < 2) return
        var serial = requestSerial
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE ||
                serial !== searchPanel.requestSerial ||
                !searchPanel.opened || !searchPanel.enabledByAdmin) return
            searchPanel.loading = false
            if (xhr.status !== 200) {
                searchPanel.errorMessage = searchPanel.labels.error || "Search unavailable"
                searchPanel.results = []
                return
            }
            try {
                var data = JSON.parse(xhr.responseText)
                searchPanel.results = data.items || []
                searchPanel.total = Number(data.total || 0)
                searchPanel.errorMessage = ""
            } catch (error) {
                searchPanel.errorMessage = searchPanel.labels.error || "Search unavailable"
                searchPanel.results = []
            }
        }
        xhr.open("GET", apiBase + "/api/library/search?q=" + encodeURIComponent(text) +
                 "&source=" + encodeURIComponent(source), true)
        xhr.send()
    }
    function coverURL(value) {
        if (!value) return ""
        if (/^https?:\/\//i.test(value) || value.indexOf("image:") === 0 ||
            value.indexOf("file:") === 0 || value.indexOf("qrc:") === 0)
            return value
        if (value.charAt(0) === "/") return apiBase + value
        return ""
    }
    function sourceLabel(provider) {
        switch (provider) {
        case "local-library": return "Lokal"
        case "nas-library": return "NAS"
        case "spotify": return "Spotify"
        case "tidal": return "TIDAL"
        case "podcast": case "podcasts": return "Podcast"
        case "radio": case "web-radio": return "Radio"
        case "ard-sounds": return "ARD"
        case "audible": return "Audible"
        case "music-assistant": return "Music Assistant"
        case "jellyfin": return "Jellyfin"
        default: return provider || ""
        }
    }

    Timer {
        id: debounce
        interval: 280
        repeat: false
        onTriggered: searchPanel.fetchResults()
    }

    Rectangle {
        anchors.fill: parent
        color: searchPanel.backgroundColor
    }
    // Prevent taps through the overlay from activating Home/Player cards.
    MouseArea {
        anchors.fill: parent
        onClicked: searchPanel.dismissKeyboard()
    }

    // Top row stays usable while the native keyboard covers the lower half
    // of a small 800x480 display.
    Rectangle {
        id: searchHeader
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        height: 66
        color: searchPanel.panelColor

        Rectangle {
            x: 12; y: 10; width: 48; height: 46
            radius: 12 * searchPanel.radiusFactor
            color: backTouch.pressed ? searchPanel.lineColor : searchPanel.cardColor
            Text {
                anchors.centerIn: parent
                text: "‹"
                font.pixelSize: 37
                font.family: searchPanel.fontFamily
                color: searchPanel.textColor
            }
            MouseArea { id: backTouch; anchors.fill: parent; onClicked: searchPanel.closeSearch() }
        }

        Rectangle {
            x: 70; y: 10; width: parent.width - 136; height: 46
            radius: 12 * searchPanel.radiusFactor
            color: searchPanel.backgroundColor
            border.color: searchInput.activeFocus ? searchPanel.accentColor : searchPanel.lineColor
            border.width: 1
            TextInput {
                id: searchInput
                anchors.fill: parent
                anchors.leftMargin: 15; anchors.rightMargin: 12
                verticalAlignment: TextInput.AlignVCenter
                color: searchPanel.textColor
                selectionColor: searchPanel.accentColor
                selectedTextColor: searchPanel.textColor
                font.pixelSize: 20
                font.family: searchPanel.fontFamily
                maximumLength: 120
                clip: true
                onTextChanged: searchPanel.queueSearch()
                Keys.onReturnPressed: searchPanel.dismissKeyboard()
                TapHandler { onTapped: searchPanel.focusInput() }
            }
            Text {
                anchors.fill: searchInput
                verticalAlignment: Text.AlignVCenter
                text: searchPanel.labels.placeholder || "Search ..."
                color: searchPanel.mutedColor
                font.pixelSize: 18
                font.family: searchPanel.fontFamily
                visible: searchInput.text === ""
            }
        }
        Rectangle {
            anchors.right: parent.right
            anchors.rightMargin: 12
            y: 10
            width: 48; height: 46
            radius: 12 * searchPanel.radiusFactor
            color: doneTouch.pressed ? searchPanel.lineColor : searchPanel.cardColor
            Text {
                anchors.centerIn: parent
                text: searchInput.text ? "×" : "⌕"
                font.pixelSize: 28
                font.family: searchPanel.fontFamily
                color: searchPanel.textColor
            }
            MouseArea {
                id: doneTouch
                anchors.fill: parent
                onClicked: {
                    if (searchInput.text) searchInput.text = ""
                    else searchPanel.focusInput()
                }
            }
        }
    }

    Row {
        id: filters
        anchors.top: searchHeader.bottom
        anchors.topMargin: 10
        anchors.horizontalCenter: parent.horizontalCenter
        spacing: 7
        Repeater {
            model: [
                {value:"all",label:searchPanel.labels.all || "All"},
                {value:"local-library",label:"Lokal"},
                {value:"nas-library",label:"NAS"},
                {value:"spotify",label:"Spotify"},

            ]
            delegate: Rectangle {
                required property var modelData
                visible: modelData.value !== "tidal" || searchPanel.tidalAvailable
                width: visible ? Math.max(80, filterTitle.implicitWidth + 25) : 0
                height: 32
                radius: 16
                color: searchPanel.source === modelData.value ? searchPanel.accentColor : searchPanel.cardColor
                border.color: searchPanel.source === modelData.value ? searchPanel.accentColor : searchPanel.lineColor
                Text {
                    id: filterTitle
                    anchors.centerIn: parent
                    text: modelData.label
                    color: searchPanel.source === modelData.value ? searchPanel.accentTextColor : searchPanel.textColor
                    font.pixelSize: 15
                    font.bold: searchPanel.source === modelData.value
                    font.family: searchPanel.fontFamily
                }
                MouseArea {
                    anchors.fill: parent
                    onClicked: {
                        if (searchPanel.source === modelData.value) return
                        searchPanel.source = modelData.value
                        searchPanel.queueSearch()
                    }
                }
            }
        }
    }

    ListView {
        id: resultList
        objectName: "mediaSearchResults"
        anchors.top: filters.bottom
        anchors.topMargin: 10
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.bottomMargin: searchPanel.keyboard && searchPanel.keyboard.active
                              && searchPanel.keyboard.target === searchInput ? 240 : 0
        clip: true
        spacing: 5
        model: searchPanel.results
        cacheBuffer: 150
        delegate: Rectangle {
            id: resultRow
            required property var modelData
            width: ListView.view.width - 24
            x: 12
            height: 68
            radius: 12 * searchPanel.radiusFactor
            color: resultTouch.pressed ? searchPanel.panelColor : searchPanel.cardColor
            border.width: 1
            border.color: searchPanel.lineColor
            Image {
                id: resultCover
                x: 7; y: 6
                width: 56; height: 56
                source: searchPanel.coverURL(resultRow.modelData.cover || resultRow.modelData.artwork || "")
                fillMode: Image.PreserveAspectCrop
                asynchronous: true
                cache: true
            }
            Text {
                visible: resultCover.status === Image.Null || resultCover.status === Image.Error
                x: 7; y: 6; width: 56; height: 56
                horizontalAlignment: Text.AlignHCenter
                verticalAlignment: Text.AlignVCenter
                text: "♫"
                font.pixelSize: 25
                color: searchPanel.mutedColor
            }
            Column {
                x: 74; y: 8
                width: resultRow.width - 90
                spacing: 5
                Text {
                    width: parent.width
                    color: searchPanel.textColor
                    text: resultRow.modelData.display_name || resultRow.modelData.name || ""
                    font.pixelSize: 18
                    font.bold: true
                    font.family: searchPanel.fontFamily
                    elide: Text.ElideRight
                }
                Text {
                    width: parent.width
                    color: searchPanel.mutedColor
                    text: searchPanel.sourceLabel(resultRow.modelData.provider) +
                          (resultRow.modelData.subtitle ? " · " + resultRow.modelData.subtitle : "")
                    font.pixelSize: 14
                    font.family: searchPanel.fontFamily
                    elide: Text.ElideRight
                }
            }
            MouseArea {
                id: resultTouch
                anchors.fill: parent
                onClicked: searchPanel.chooseResult(resultRow.modelData)
            }
        }
        footer: Item {
            width: resultList.width
            height: searchPanel.total > searchPanel.results.length ? 35 : 0
            Text {
                anchors.centerIn: parent
                text: searchPanel.labels.more || "More results"
                color: searchPanel.mutedColor
                font.pixelSize: 14
                font.family: searchPanel.fontFamily
                visible: parent.height > 0
            }
        }
    }

    Text {
        anchors.centerIn: resultList
        width: resultList.width - 48
        text: searchPanel.loading ? (searchPanel.labels.loading || "Loading ...") :
              searchPanel.errorMessage ? searchPanel.errorMessage :
              searchInput.text.trim().length < 2 ? (searchPanel.labels.hint || "") :
              searchPanel.results.length === 0 ? (searchPanel.labels.empty || "") : ""
        visible: text !== ""
        color: searchPanel.mutedColor
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
        font.pixelSize: 18
        font.family: searchPanel.fontFamily
    }
}
