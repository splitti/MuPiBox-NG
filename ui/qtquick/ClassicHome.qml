import QtQuick
import QtQuick.Controls

Item {
    id: home
    required property var host
    required property var categories
    required property var symbols
    property var hiddenCategories: null
    property string layout: "stage"
    property Item headerSlot
    property string railPosition: "left"
    property bool allowHeader: true
    readonly property int tabSize: 48
    readonly property int tabGap: 4
    readonly property int railInset: 6
    // Size from the real gap between the parent gesture and the status controls.
    readonly property int headerTabWidth: headerSlot && tabs.length
        ? Math.min(tabSize, Math.floor((headerSlot.width - (tabs.length - 1) * tabGap) / tabs.length)) : 0
    readonly property bool inHeader: allowHeader && tabs.length > 0 && tabs.length <= 8 && headerSlot !== null
                                     && headerSlot.visible && headerSlot.height >= tabSize && headerTabWidth >= 44
    readonly property int tabWidth: inHeader ? headerTabWidth : tabSize
    readonly property bool sideRail: !inHeader && (railPosition === "left" || railPosition === "right")
    readonly property int titleSpace: 22
    readonly property int coverInset: 10
    property string selectedId: ""
    readonly property var tabs: {
        if (hiddenCategories !== null)
            return categories.filter(c => !Object.prototype.hasOwnProperty.call(hiddenCategories, c.id))
        const filtered = Object.keys(symbols).length > 0
        return categories.filter(c => !filtered || Object.prototype.hasOwnProperty.call(symbols, c.id))
    }
    readonly property var currentCategory: tabs.find(c => c.id === selectedId)
        || tabs.find(c => host.extras && c.id === host.extras.start_category) || tabs[0] || null
    readonly property var items: currentCategory ? host.categoryItems(currentCategory) : []
    onCurrentCategoryChanged: Qt.callLater(resetCoverPosition)
    function resetCoverPosition() {
        covers.positionViewAtBeginning()
        if (!strip.count) return
        strip.currentIndex = 0
        if (home.layout === "stage")
            strip.positionViewAtIndex(0, ListView.Center)
        else
            strip.positionViewAtBeginning()
    }

    function symbolFor(category) {
        if (Object.prototype.hasOwnProperty.call(symbols, category.id)) return symbols[category.id]
        const row = (category.rows || [])[0] || {}
        if (row.provider === "radio") return "radio"
        if (row.provider === "audible" || row.provider === "audiobookshelf") return "book"
        if (row.provider === "spotify" || row.provider === "piano") return "music"
        if (category.id === "community-games") return "game"
        // Keep fallback symbols stable when another category disappears or moves.
        const id = String(category.id)
        let hash = 0
        for (let i = 0; i < id.length; ++i) hash = (31 * hash + id.charCodeAt(i)) >>> 0
        return ["book","music","radio","star","heart","game","moon","animal"][hash % 8]
    }

    ListView {
        id: bar
        objectName: "classic-symbol-bar"
        parent: home.inHeader ? home.headerSlot : home
        visible: home.visible && count > 0
        readonly property real extent: count * home.tabWidth + Math.max(0, count - 1) * home.tabGap
        width: home.sideRail ? home.tabSize : Math.min(extent, Math.max(0, parent.width - (home.inHeader ? 0 : 2 * home.railInset)))
        height: home.sideRail ? Math.min(extent, Math.max(0, parent.height - 2 * home.railInset)) : home.tabSize
        x: home.inHeader ? 0 : (home.sideRail ? (home.railPosition === "right" ? parent.width - width - home.railInset : home.railInset) : (parent.width - width) / 2)
        y: home.inHeader || home.sideRail ? (parent.height - height) / 2 : (home.railPosition === "below" ? parent.height - height - home.railInset : home.railInset)
        orientation: home.sideRail ? ListView.Vertical : ListView.Horizontal
        spacing: home.tabGap
        clip: true
        model: home.tabs
        boundsBehavior: Flickable.StopAtBounds
        ScrollIndicator.horizontal: ScrollIndicator { visible: !home.sideRail && bar.contentWidth > bar.width }
        ScrollIndicator.vertical: ScrollIndicator { visible: home.sideRail && bar.contentHeight > bar.height }
        delegate: Rectangle {
            id: tabButton
            required property var modelData
            width: home.tabWidth
            height: home.tabSize
            radius: 11
            readonly property bool selected: home.currentCategory?.id === modelData.id
            color: home.inHeader && !selected ? "transparent" : home.host.cardColor
            border.width: selected ? 2 : 0
            border.color: home.host.accentColor
            Accessible.selected: selected
            Accessible.role: Accessible.PageTab
            Accessible.name: home.host.localized(modelData.labels, modelData.id)
            Accessible.onPressAction: home.selectedId = modelData.id
            CategorySymbol {
                anchors.centerIn: parent
                width: 36; height: width
                ink: home.inHeader && !tabButton.selected ? home.host.statusTextColor : home.host.textColor
                symbol: home.symbolFor(modelData)
            }
            MouseArea {
                anchors.fill: parent
                onClicked: home.selectedId = modelData.id
            }
        }
    }

    GridView {
        id: covers
        objectName: "classic-covers"
        anchors.fill: parent
        readonly property real railSpace: !home.inHeader && bar.count > 0 ? home.tabSize + home.railInset : 0
        anchors.leftMargin: home.railInset + (home.railPosition === "left" ? railSpace : 0)
        anchors.rightMargin: home.railInset + (home.railPosition === "right" ? railSpace : 0)
        anchors.topMargin: home.railInset + (home.railPosition === "above" ? railSpace : 0)
        anchors.bottomMargin: home.railInset + (home.railPosition === "below" ? railSpace : 0)
        clip: true
        cellWidth: width / Math.max(1, Math.floor(width / 156))
        cellHeight: cellWidth + 18
        model: visible ? home.items : null
        boundsBehavior: Flickable.StopAtBounds
        visible: home.layout === "grid"
        delegate: card
    }

    ListView {
        id: strip
        objectName: "classic-cover-strip"
        onMovementStarted: if (home.layout === "stage") home.host.coverMoving()
        onMovementEnded: if (home.layout === "stage") home.host.coverRested(strip)
        anchors.fill: covers
        visible: home.layout !== "grid"
        clip: true
        orientation: ListView.Horizontal
        // The stage grows to the usable height while leaving both neighbours reachable.
        readonly property real tileHeight: Math.max(0, height - 24) // Leave room for the scrollbar.
        readonly property real cardWidth: home.layout === "stage"
            ? Math.max(1, Math.min(width * 0.56, tileHeight - home.titleSpace + home.coverInset)) : width / 3
        model: visible ? home.items : null
        delegate: card
        boundsBehavior: home.host.extras?.cover_loop ? Flickable.DragOverBounds : Flickable.StopAtBounds
        onDragEnded: home.host.coverDragEnded?.(strip)
        snapMode: ListView.SnapToItem
        highlightRangeMode: home.layout === "stage" ? ListView.StrictlyEnforceRange : ListView.NoHighlightRange
        preferredHighlightBegin: (width - cardWidth) / 2
        preferredHighlightEnd: preferredHighlightBegin + cardWidth
        highlightMoveDuration: 160
        ScrollBar.horizontal: ScrollBar {
            policy: home.host.extras?.cover_hide_scrollbar !== true && strip.count > (home.layout === "stage" ? 1 : 3) ? ScrollBar.AlwaysOn : ScrollBar.AlwaysOff
            interactive: true
        }
    }

    Component {
        id: card
        Item {
            id: tile
            required property var modelData
            required property int index
            width: home.layout === "grid" ? covers.cellWidth : strip.cardWidth
            height: home.layout === "grid" ? covers.cellHeight : strip.tileHeight
            scale: home.layout === "stage" && strip.currentIndex !== index ? 0.75 : 1
            Behavior on scale { NumberAnimation { duration: 130 } }
            Accessible.role: Accessible.Button
            Accessible.name: title.text
            function activate() {
                if (home.layout === "stage" && strip.currentIndex !== index) {
                    strip.currentIndex = index
                    home.host.coverRested(strip)
                    return
                }
                if (!home.host.backendOnline || home.host.pending) return
                if (home.host.providerLocked(modelData)) home.host.showMessage(home.host.providerLockedHint(modelData))
                else if (home.host.itemAvailable(modelData)) home.host.activateHomeItem(modelData, art)
            }
            Accessible.onPressAction: activate()
            RetryCoverImage {
                id: art
                anchors.horizontalCenter: parent.horizontalCenter
                anchors.top: parent.top
                anchors.topMargin: Math.max(0, (parent.height - home.titleSpace - height) / 2)
                width: Math.max(1, Math.min(parent.width - home.coverInset, parent.height - home.titleSpace))
                height: width
                requestedSource: home.host.coverUrl(tile.modelData.cover || "")
                fallbackSource: home.host.coverPlaceholderSource
                asynchronous: true
                sourceSize.width: Math.ceil(width * home.host.uiScale)
                fillMode: Image.PreserveAspectFit
                opacity: home.host.providerLocked(tile.modelData) ? 0.45 : 1
            }
            Text {
                id: title
                anchors { left: parent.left; right: parent.right; top: art.bottom; margins: 2 }
                text: tile.modelData.title || home.host.trUi("media.untitled")
                visible: home.host.extras?.cover_hide_names !== true
                color: home.host.textColor
                font.pixelSize: 15
                horizontalAlignment: Text.AlignHCenter
                elide: Text.ElideRight
            }
            MouseArea {
                anchors.fill: parent
                onClicked: tile.activate()
                onPressAndHold: {
                    const m = tile.modelData
                    if (home.host.ttsEnabled && m.capabilities?.can_tts && m.speech_source_type)
                        home.host.speakText(m.speech_source_type, m.speech_source_ref, m.title)
                }
            }
        }
    }

    Column {
        anchors.centerIn: parent
        visible: home.tabs.length === 0 || home.items.length === 0
        spacing: 8
        Image {
            anchors.horizontalCenter: parent.horizontalCenter
            readonly property string mascot: home.host.themeDef?.mascotAwake || ""
            visible: mascot !== ""
            width: visible ? 92 : 0
            height: width
            source: parent.visible ? mascot : ""
            fillMode: Image.PreserveAspectFit
        }
        Text {
            anchors.horizontalCenter: parent.horizontalCenter
            color: home.host.textColor
            text: home.host.trUi(home.host.backendOnline ? "media.no_content" : "home.connecting")
        }
    }
}
