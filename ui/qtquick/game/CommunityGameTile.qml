import QtQuick

// Cover and icon paths originate in the host-validated installed manifest.
// Images are loaded only from MuPiBox's local per-app asset endpoint.
Rectangle {
    id: tile
    property var app: ({})
    property string language: "de"
    property string apiBase: "http://127.0.0.1:8090"
    readonly property string appId: String(app.id || "")
    readonly property string appName: String(app.name || "Community-Spiel")
    readonly property string candidateCover: String(app.cover || "")
    readonly property string candidateIcon: String(app.icon || "")
    readonly property string art: /\.(png|jpe?g|webp)$/i.test(candidateCover) ? candidateCover
                              : (/\.(png|jpe?g|webp)$/i.test(candidateIcon) ? candidateIcon : "")
    readonly property string artUrl: art && appId
          ? apiBase + "/api/plugin-apps/assets/" + encodeURIComponent(appId)
             + "/" + art.split("/").map(encodeURIComponent).join("/") : ""
    signal launch(var selectedApp)

    objectName: "community-game-card-" + appId
    width: 224
    height: 307
    radius: 21
    color: "#E8F6F4"
    border.color: "#CBEAEC"
    border.width: 3
    clip: true

    MouseArea {
        anchors.fill: parent
        onClicked: tile.launch(tile.app)
    }
    Rectangle {
        x: 9; y: 9; width: 206; height: 161; radius: 14
        color: "#286C84"
        clip: true
        Text {
            anchors.centerIn: parent
            text: "◯   ×"
            font.bold: true
            font.pixelSize: 44
            color: "#B3EDFA"
            visible: coverImage.status !== Image.Ready
        }
        // Square app covers previously had their titles/subjects cropped by
        // PreserveAspectCrop in this landscape slot (206x161). Keep the full
        // artwork, with a subtle bleed using the same local cached image
        // behind it. Landscape art still fills the slot naturally.
        Image {
            anchors.fill: parent
            source: tile.artUrl
            sourceSize.width: 400
            sourceSize.height: 400
            fillMode: Image.PreserveAspectCrop
            opacity: coverImage.status === Image.Ready ? 0.30 : 0
            asynchronous: true
            cache: true
            smooth: true
        }
        Image {
            id: coverImage
            objectName: "community-game-cover"
            anchors.fill: parent
            anchors.margins: 3
            source: tile.artUrl
            sourceSize.width: 400
            sourceSize.height: 400
            fillMode: Image.PreserveAspectFit
            asynchronous: true
            cache: true
            smooth: true
        }
    }
    Text {
        x: 8; y: 178; width: 208; height: 35
        text: tile.appName
        font.pixelSize: 19
        font.bold: true
        color: "#394B68"
        horizontalAlignment: Text.AlignHCenter
        verticalAlignment: Text.AlignVCenter
        elide: Text.ElideRight
    }
    Text {
        x: 9; y: 213; width: 206; height: 28
        text: tile.language === "de" ? "Community-Spiel" : "Community game"
        color: "#547384"
        font.pixelSize: 13
        font.bold: true
        horizontalAlignment: Text.AlignHCenter
        elide: Text.ElideRight
    }
    Rectangle {
        x: 11; y: 253; width: 202; height: 43; radius: 13
        color: playTouch.pressed ? "#28728C" : "#3B92CA"
        border.color: "#C9F1F8"
        border.width: 2
        Text {
            anchors.centerIn: parent
            text: tile.language === "de" ? "Spielen" : "Play"
            color: "white"
            font.pixelSize: 20
            font.bold: true
        }
        MouseArea {
            id: playTouch
            anchors.fill: parent
            onClicked: tile.launch(tile.app)
        }
    }
}
