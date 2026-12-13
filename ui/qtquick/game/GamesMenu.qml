import QtQuick
import "../CoverflowMotion.js" as CoverflowMotion
import "GamesCoverflowModel.js" as GamesCoverflowModel

Item {
    id: menu
    property bool memoryAllowed: true
    property bool coverAllowed: true
    property var communityApps: []
    property string language: "de"
    property string apiBase: "http://127.0.0.1:8090"
    readonly property int cardWidth: 224
    readonly property int cardHeight: 307
    readonly property int cardSpacing: -60
    readonly property var cards: GamesCoverflowModel.buildCards(
        menu.memoryAllowed, menu.coverAllowed, menu.communityApps)
    readonly property int totalCount: cards.length
    signal launch(string game)
    signal launchPlugin(var app)

    // No fixed game artwork here: show the user's chosen MuPiBox wallpaper
    // (or ThemeBackdrop) painted by App.qml under the transparent games layer.
    // The album-like negative spacing overlaps neighbouring covers without
    // shrinking the central tappable tile.
    // The same coverflow motion used by the library: one horizontal strip
    // containing native and installed community games, never a second row.
    ListView {
        id: gamesCarousel
        objectName: "community-games-coverflow"
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.topMargin: 91
        anchors.bottomMargin: 76
        clip: true
        orientation: ListView.Horizontal
        spacing: menu.cardSpacing
        model: menu.cards
        interactive: menu.totalCount > 1
        boundsBehavior: Flickable.StopAtBounds
        flickDeceleration: 3000
        maximumFlickVelocity: 1700
        snapMode: ListView.SnapOneItem
        highlightRangeMode: ListView.StrictlyEnforceRange
        preferredHighlightBegin: Math.max(0, (width - menu.cardWidth) / 2)
        preferredHighlightEnd: preferredHighlightBegin + menu.cardWidth
        cacheBuffer: menu.cardWidth * 3

        // Spacers let the first and the last cover reach the actual centre.
        header: Item {
            width: Math.max(0, (gamesCarousel.width - menu.cardWidth) / 2)
            height: 1
        }
        footer: Item {
            width: Math.max(0, (gamesCarousel.width - menu.cardWidth) / 2)
            height: 1
        }

        delegate: Item {
            id: cardFrame
            width: menu.cardWidth
            height: menu.cardHeight
            readonly property var gameEntry: modelData
            readonly property int cardIndex: index
            readonly property real flowDistance: CoverflowMotion.distance(
                x, width, gamesCarousel.contentX, gamesCarousel.width, gamesCarousel.spacing)
            scale: 1 - 0.12 * Math.abs(CoverflowMotion.boundedDistance(flowDistance))
            opacity: 1 - 0.16 * Math.abs(CoverflowMotion.boundedDistance(flowDistance))
            z: CoverflowMotion.stacking(flowDistance)
            transform: Rotation {
                origin.x: cardFrame.width / 2
                origin.y: cardFrame.height / 2
                axis { x: 0; y: 1; z: 0 }
                angle: CoverflowMotion.tilt(cardFrame.flowDistance) * 0.76
            }

            function chooseNative(game) {
                if (gamesCarousel.currentIndex !== cardIndex)
                    gamesCarousel.currentIndex = cardIndex
                else
                    menu.launch(game)
            }
            function choosePlugin(app) {
                if (gamesCarousel.currentIndex !== cardIndex)
                    gamesCarousel.currentIndex = cardIndex
                else
                    menu.launchPlugin(app)
            }

            GameTile {
                visible: cardFrame.gameEntry.kind === "native"
                gameId: cardFrame.gameEntry.kind === "native" ? cardFrame.gameEntry.id : ""
                language: menu.language
                x: 0
                y: 0
                onLaunch: function(game) { cardFrame.chooseNative(game) }
            }

            CommunityGameTile {
                visible: cardFrame.gameEntry.kind === "community"
                app: cardFrame.gameEntry.kind === "community" ? cardFrame.gameEntry.app : ({})
                apiBase: menu.apiBase
                language: menu.language
                x: 0
                y: 0
                onLaunch: function(app) { cardFrame.choosePlugin(app) }
            }
        }
    }

    Rectangle {
        id: previousArrow
        objectName: "community-games-previous"
        visible: menu.totalCount > 1 && gamesCarousel.currentIndex > 0
        x: 12
        anchors.verticalCenter: gamesCarousel.verticalCenter
        width: 46
        height: 62
        radius: 16
        color: previousTouch.pressed ? "#315F80" : "#173B58"
        border.color: "#A0D5F2"
        border.width: 2
        z: 120
        Text {
            anchors.centerIn: parent
            text: "‹"
            font.pixelSize: 47
            font.bold: true
            color: "white"
        }
        MouseArea {
            id: previousTouch
            anchors.fill: parent
            onClicked: gamesCarousel.currentIndex = Math.max(0, gamesCarousel.currentIndex - 1)
        }
    }
    Rectangle {
        id: nextArrow
        objectName: "community-games-next"
        visible: menu.totalCount > 1 && gamesCarousel.currentIndex < menu.totalCount - 1
        anchors.right: parent.right
        anchors.rightMargin: 12
        anchors.verticalCenter: gamesCarousel.verticalCenter
        width: 46
        height: 62
        radius: 16
        color: nextTouch.pressed ? "#315F80" : "#173B58"
        border.color: "#A0D5F2"
        border.width: 2
        z: 120
        Text {
            anchors.centerIn: parent
            text: "›"
            font.pixelSize: 47
            font.bold: true
            color: "white"
        }
        MouseArea {
            id: nextTouch
            anchors.fill: parent
            onClicked: gamesCarousel.currentIndex = Math.min(menu.totalCount - 1, gamesCarousel.currentIndex + 1)
        }
    }

    Text {
        objectName: "community-games-scroll-hint"
        visible: menu.totalCount > 1
        anchors.horizontalCenter: parent.horizontalCenter
        y: 424
        text: (menu.language === "de" ? "‹  Wischen  ›" : "‹  Swipe  ›")
              + "    " + (gamesCarousel.currentIndex + 1) + " / " + menu.totalCount
        font.pixelSize: 16
        font.bold: true
        color: "white"
        style: Text.Outline
        styleColor: "#122d49"
    }
}
