import QtQuick 2.15

// Entirely optional child-facing search overlay. Only the small launcher
// and enabledByAdmin binding live in App.qml. No provider logic is duplicated:
// GET /api/library/search supplies the same playback/browse targets as Home.
// The own collection answers first. Catalogues parents approved follow one by
// one and are only appended, so nothing moves under a child's finger.
Item {
    id: searchPanel
    property bool usbAvailable: false
    property bool opened: false
    property bool enabledByAdmin: false
    // function(item) -> bool, supplied by App.qml together with the signal.
    property var isFavorite: null
    property var catalogs: []
    property var catalogRequests: []
    property var failedCatalogs: []
    property int pendingCatalogs: 0
    property var collectionRequest: null
    property string typeFilter: "all"
    property var chooser: null
    readonly property var visibleResults: results.filter(function(entry) {
        if (typeFilter !== "all" && kindOf(entry) !== typeFilter) return false
        if (source === "all") return true
        return entry.sources.some(function(item) { return item.provider === source })
    })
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
    signal favoriteRequested(var item)

    visible: opened && enabledByAdmin
    onEnabledByAdminChanged: if (!enabledByAdmin && opened) closeSearch()

    function openSearch() {
        if (!enabledByAdmin) return
        opened = true
        loadCatalogs()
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
        cancelRequests()
        chooser = null
        typeFilter = "all"
        dismissKeyboard()
        opened = false
        searchInput.text = ""
        results = []
        total = 0
        source = "all"
        loading = false
        errorMessage = ""
    }
    function queueSearch() {
        requestSerial += 1 // also invalidate any older in-flight response
        debounce.stop()
        cancelRequests()
        chooser = null
        results = []
        total = 0
        errorMessage = ""
        loading = false
        if (opened && enabledByAdmin && searchInput.text.trim().length >= 2) {
            loading = true
            debounce.restart()
        }
    }
    // Outdated requests stop at the backend too, which stops asking the provider.
    function cancelRequests() {
        catalogDebounce.stop()
        var open = catalogRequests.slice()
        if (collectionRequest) open.push(collectionRequest)
        catalogRequests = []
        collectionRequest = null
        pendingCatalogs = 0
        failedCatalogs = []
        for (var i = 0; i < open.length; i++) open[i].abort()
    }
    function loadCatalogs() {
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE) return
            var list = []
            try { if (xhr.status === 200) list = JSON.parse(xhr.responseText).catalogs || [] } catch (error) {}
            searchPanel.catalogs = list
            if (list.indexOf(searchPanel.source) < 0 &&
                ["all", "local-library", "nas-library", "usb-library", "spotify"].indexOf(searchPanel.source) < 0)
                searchPanel.source = "all"
        }
        xhr.open("GET", apiBase + "/api/library/search/catalogs", true)
        xhr.send()
    }
    function request(url, done) {
        var serial = requestSerial
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE ||
                serial !== searchPanel.requestSerial ||
                !searchPanel.opened || !searchPanel.enabledByAdmin) return
            var data = null
            try { if (xhr.status === 200) data = JSON.parse(xhr.responseText) } catch (error) {}
            done(data)
        }
        xhr.open("GET", url, true)
        xhr.send()
        return xhr
    }
    function fetchResults() {
        if (!opened || !enabledByAdmin) return
        var text = searchInput.text.trim()
        if (text.length < 2) return
        collectionRequest = request(apiBase + "/api/library/search?q=" + encodeURIComponent(text) +
                                    "&source=" + encodeURIComponent(source), function(data) {
            searchPanel.collectionRequest = null
            searchPanel.loading = false
            if (!data) {
                searchPanel.errorMessage = searchPanel.labels.error || "Search unavailable"
                return
            }
            searchPanel.errorMessage = ""
            searchPanel.total = Number(data.total || 0)
            // The own collection belongs on top, even if a catalogue was faster.
            var catalogHits = searchPanel.results
            searchPanel.results = []
            searchPanel.addResults(data.items || [])
            searchPanel.addResults(catalogHits.reduce(function(all, entry) { return all.concat(entry.sources) }, []))
        })
        if (text.length >= 3) catalogDebounce.restart()
    }
    function fetchCatalogs() {
        if (!opened || !enabledByAdmin) return
        var text = searchInput.text.trim()
        if (text.length < 3) return
        var wanted = catalogs.filter(function(id) { return source === "all" || source === id })
        var requests = []
        failedCatalogs = []
        pendingCatalogs = wanted.length
        wanted.forEach(function(id) {
            requests.push(request(apiBase + "/api/library/search?scope=catalog&source=" +
                                  encodeURIComponent(id) + "&q=" + encodeURIComponent(text), function(data) {
                searchPanel.pendingCatalogs = Math.max(0, searchPanel.pendingCatalogs - 1)
                if (data) searchPanel.addResults(data.items || [])
                else searchPanel.failedCatalogs = searchPanel.failedCatalogs.concat([id])
            }))
        })
        catalogRequests = requests
    }
    // search_key is one medium at one provider, group_key the same work at
    // several providers. Existing rows keep their place.
    function addResults(items) {
        if (!items.length) return
        var position = resultList.contentY
        var entries = results.slice()
        items.forEach(function(item) {
            var key = item.search_key || (item.provider + ":" + item.type + ":" + item.id)
            for (var i = 0; i < entries.length; i++) {
                var known = entries[i].sources
                if (known.some(function(other) { return (other.search_key || (other.provider + ":" + other.type + ":" + other.id)) === key })) return
                if (item.group_key && entries[i].group_key === item.group_key) {
                    entries[i] = Object.assign({}, entries[i], {sources: known.concat([item])})
                    return
                }
            }
            entries.push(Object.assign({}, item, {sources: [item]}))
        })
        results = entries
        resultList.contentY = position
    }
    function select(entry) {
        if (entry.sources.length > 1) {
            dismissKeyboard()
            chooser = entry
            return
        }
        pick(entry.sources[0])
    }
    function pick(item) {
        closeSearch()
        chosen(item)
    }
    // Every provider names its types differently; the chips know eight kinds.
    function kindOf(item) {
        var kind = String(item.provider_type || item.type || "").replace(
            /^(spotify|local-metadata|local|nas|podcast|ard-sounds|audiobookshelf|audible|tidal|radio-browser|radio)-/, "")
        if (kind === "feed" || kind === "podcast") return "show"
        if (kind === "station") return "radio"
        if (kind === "folder" || kind === "directory" || kind === "series") return "album"
        if (kind === "book") return "audiobook"
        if (kind === "episode") return "track"
        return kind
    }
    function catalogNames(ids) {
        return ids.map(function(id) { return sourceLabel(id) }).join(", ")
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
        case "local-library": return labels.local || "Local"
        case "nas-library": return "NAS"
        case "usb-library": return "USB"
        case "spotify": return "Spotify"
        case "tidal": return "TIDAL"
        case "podcast": case "podcasts": return "Podcast"
        case "radio": case "web-radio": return "Radio"
        case "ard-sounds": return "ARD"
        case "audible": return "Audible"
        case "music-assistant": return "Music Assistant"
        case "jellyfin": return "Jellyfin"
        case "audiobookshelf": return "Audiobookshelf"
        default: return provider || ""
        }
    }

    Timer {
        id: debounce
        interval: 280
        repeat: false
        onTriggered: searchPanel.fetchResults()
    }
    // Catalogues cost provider requests: wait until typing has stopped.
    Timer {
        id: catalogDebounce
        interval: 450
        repeat: false
        onTriggered: searchPanel.fetchCatalogs()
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

    component Chip: Rectangle {
        property alias text: chipText.text
        property bool selected: false
        signal clicked()
        width: Math.max(68, chipText.implicitWidth + 25)
        height: 32
        radius: 16
        color: selected ? searchPanel.accentColor : searchPanel.cardColor
        border.color: selected ? searchPanel.accentColor : searchPanel.lineColor
        Text {
            id: chipText
            anchors.centerIn: parent
            color: parent.selected ? searchPanel.accentTextColor : searchPanel.textColor
            font.pixelSize: 15
            font.bold: parent.selected
            font.family: searchPanel.fontFamily
        }
        MouseArea { anchors.fill: parent; onClicked: parent.clicked() }
    }

    Flickable {
        id: filters
        anchors.top: searchHeader.bottom
        anchors.topMargin: 8
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: 12; anchors.rightMargin: 12
        height: 32
        contentWidth: sourceRow.width
        flickableDirection: Flickable.HorizontalFlick
        clip: true
        Row {
            id: sourceRow
            spacing: 7
            Repeater {
                model: ["all", "local-library", "nas-library"].concat(searchPanel.usbAvailable ? ["usb-library"] : [], ["spotify"]).concat(
                           searchPanel.catalogs.filter(function(id) { return id !== "spotify" }))
                delegate: Chip {
                    required property var modelData
                    text: modelData === "all" ? (searchPanel.labels.all || "All") : searchPanel.sourceLabel(modelData)
                    selected: searchPanel.source === modelData
                    onClicked: {
                        if (searchPanel.source === modelData) return
                        searchPanel.source = modelData
                        searchPanel.queueSearch()
                    }
                }
            }
        }
    }

    Flickable {
        id: typeFilters
        anchors.top: filters.bottom
        anchors.topMargin: 6
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: 12; anchors.rightMargin: 12
        height: visible ? 32 : 0
        visible: searchPanel.results.length > 0
        contentWidth: typeRow.width
        flickableDirection: Flickable.HorizontalFlick
        clip: true
        Row {
            id: typeRow
            spacing: 7
            Repeater {
                model: ["all", "artist", "album", "track", "playlist", "show", "audiobook", "radio"].filter(function(kind) {
                    return kind === "all" || kind === searchPanel.typeFilter ||
                           searchPanel.results.some(function(entry) { return searchPanel.kindOf(entry) === kind })
                })
                delegate: Chip {
                    required property var modelData
                    text: (searchPanel.labels.types || {})[modelData] || modelData
                    selected: searchPanel.typeFilter === modelData
                    onClicked: searchPanel.typeFilter = modelData
                }
            }
        }
    }

    Text {
        id: catalogStatus
        anchors.top: typeFilters.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: 14; anchors.rightMargin: 14
        height: visible ? implicitHeight + 4 : 0
        verticalAlignment: Text.AlignBottom
        elide: Text.ElideRight
        text: searchPanel.pendingCatalogs > 0 ? (searchPanel.labels.online || "") :
              searchPanel.failedCatalogs.length ?
                  (searchPanel.labels.catalogError || "") + " " + searchPanel.catalogNames(searchPanel.failedCatalogs) : ""
        visible: text !== ""
        color: searchPanel.mutedColor
        font.pixelSize: 13
        font.family: searchPanel.fontFamily
    }

    ListView {
        id: resultList
        objectName: "mediaSearchResults"
        anchors.top: catalogStatus.bottom
        anchors.topMargin: 6
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.bottomMargin: searchPanel.keyboard && searchPanel.keyboard.active
                              && searchPanel.keyboard.target === searchInput ? 240 : 0
        clip: true
        spacing: 5
        model: searchPanel.visibleResults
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
                width: resultRow.width - (favoriteButton.visible ? 140 : 90)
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
                    text: (resultRow.modelData.sources.length > 1
                               ? resultRow.modelData.sources.map(function(item) { return searchPanel.sourceLabel(item.provider) }).join(" / ")
                               : searchPanel.sourceLabel(resultRow.modelData.provider)) +
                          (resultRow.modelData.subtitle ? " · " + resultRow.modelData.subtitle : "")
                    font.pixelSize: 14
                    font.family: searchPanel.fontFamily
                    elide: Text.ElideRight
                }
            }
            MouseArea {
                id: resultTouch
                anchors.fill: parent
                onClicked: searchPanel.select(resultRow.modelData)
            }
            Rectangle {
                id: favoriteButton
                visible: searchPanel.isFavorite !== null && resultRow.modelData.sources.length === 1
                anchors.right: parent.right
                anchors.rightMargin: 8
                anchors.verticalCenter: parent.verticalCenter
                width: 46; height: 46
                radius: 12 * searchPanel.radiusFactor
                color: favoriteTouch.pressed ? searchPanel.lineColor : "transparent"
                Text {
                    id: favoriteMark
                    property bool saved: false
                    function refresh() { saved = searchPanel.isFavorite !== null && !!searchPanel.isFavorite(resultRow.modelData.sources[0]) }
                    Component.onCompleted: refresh()
                    anchors.centerIn: parent
                    text: saved ? "★" : "☆"
                    font.pixelSize: 26
                    color: saved ? searchPanel.accentColor : searchPanel.mutedColor
                }
                MouseArea {
                    id: favoriteTouch
                    anchors.fill: parent
                    onClicked: {
                        favoriteMark.saved = !favoriteMark.saved
                        searchPanel.favoriteRequested(resultRow.modelData.sources[0])
                    }
                }
            }
        }
        footer: Item {
            width: resultList.width
            height: searchPanel.source === "all" && searchPanel.total > searchPanel.results.length ? 35 : 0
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
              searchPanel.visibleResults.length === 0 && searchPanel.pendingCatalogs === 0 ?
                  (searchPanel.labels.empty || "") : ""
        visible: text !== ""
        color: searchPanel.mutedColor
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
        font.pixelSize: 18
        font.family: searchPanel.fontFamily
    }

    // One hit that several providers offer: the child picks the source.
    Rectangle {
        objectName: "search-source-chooser"
        anchors.fill: parent
        visible: searchPanel.chooser !== null
        color: searchPanel.backgroundColor
        MouseArea { anchors.fill: parent; onClicked: searchPanel.chooser = null }
        Column {
            anchors.centerIn: parent
            width: Math.min(520, parent.width - 32)
            spacing: 8
            Text {
                width: parent.width
                text: searchPanel.chooser ? searchPanel.chooser.display_name : ""
                color: searchPanel.textColor
                horizontalAlignment: Text.AlignHCenter
                elide: Text.ElideRight
                font.pixelSize: 21
                font.bold: true
                font.family: searchPanel.fontFamily
            }
            Text {
                width: parent.width
                text: searchPanel.labels.sources || ""
                color: searchPanel.mutedColor
                horizontalAlignment: Text.AlignHCenter
                font.pixelSize: 15
                font.family: searchPanel.fontFamily
            }
            Repeater {
                model: searchPanel.chooser ? searchPanel.chooser.sources.slice(0, 5) : []
                delegate: Rectangle {
                    required property var modelData
                    width: parent.width
                    height: 52
                    radius: 12 * searchPanel.radiusFactor
                    color: sourceTouch.pressed ? searchPanel.panelColor : searchPanel.cardColor
                    border.width: 1
                    border.color: searchPanel.lineColor
                    Text {
                        anchors.fill: parent
                        anchors.leftMargin: 16; anchors.rightMargin: 16
                        verticalAlignment: Text.AlignVCenter
                        elide: Text.ElideRight
                        text: searchPanel.sourceLabel(modelData.provider) +
                              (modelData.subtitle ? " · " + modelData.subtitle : "")
                        color: searchPanel.textColor
                        font.pixelSize: 18
                        font.family: searchPanel.fontFamily
                    }
                    MouseArea { id: sourceTouch; anchors.fill: parent; onClicked: searchPanel.pick(modelData) }
                }
            }
        }
    }
}
