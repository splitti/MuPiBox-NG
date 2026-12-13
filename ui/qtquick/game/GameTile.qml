import QtQuick

Rectangle {
    id: tile
    property string gameId: ""
    property string language: "de"
    property int slot: 0
    property int gameCount: 3
    property bool scrollLayout: false
    property real stripStartX: 20
    signal launch(string game)
    readonly property bool german: language === "de"
    objectName: "games-" + gameId + "-card"
    x: scrollLayout ? stripStartX + slot*242 : (800 - gameCount*224-(gameCount-1)*18)/2 + slot*242
    y: 91
    width: 224; height: 307; radius: 21
    color: gameId==="memory"?"#F2E5FA":"#E2F1FB"
    border.width: 3
    border.color: gameId==="memory"?"#F6E9FF":"#B9E0F4"
    clip: true
    // The whole cover is tappable in Coverflow; the play button stays usable.
    MouseArea { anchors.fill: parent; onClicked: tile.launch(tile.gameId) }
    Rectangle {
        x:9;y:9;width:206;height:161;radius:14
        color:tile.gameId==="memory"?"#29327C":"#286C84"
        clip:true
        Image {
            anchors.fill:parent
            source:"assets/memory-cover.png"
            fillMode:Image.PreserveAspectFit
            sourceSize.width:300;sourceSize.height:210
            smooth:true
        }
        Rectangle {
            anchors.fill:parent
            visible:tile.gameId==="cover-memory"
            color:"#143A56";opacity:.42
        }
        Text {
            visible:tile.gameId==="cover-memory"
            anchors.centerIn:parent
            text:"?   ?";color:"#FFF5BE";font.pixelSize:52;font.bold:true
        }

    }
    Text {
        x:6;y:179;width:212;height:33
        text:tile.gameId==="memory"?(tile.german?"Klang-Memory":"Sound Memory"):
             (tile.german?"Bilder-Memory":"Picture Memory")
        font.pixelSize:21;font.bold:true
        color:"#394B68";horizontalAlignment:Text.AlignHCenter;elide:Text.ElideRight
    }
    Text {
        x:10;y:215
        width:204;height:28
        horizontalAlignment:Text.AlignHCenter
        text:tile.gameId==="memory"?(tile.german?"Hör genau hin!":"Listen and repeat!"):
             (tile.german?"Cover oder Symbole":"Covers or symbols")
        color:"#547384";font.pixelSize:14;font.bold:true
    }
    Rectangle {
        objectName:"games-"+tile.gameId+"-play"
        x:11;y:253;width:202;height:43;radius:13
        color:playTouch.pressed?"#AB5A61"
             :(tile.gameId==="memory"?"#DE4C99":"#3B92CA")
        border.width:2;border.color:"#F7D7D3"
        Text {anchors.centerIn:parent;text:tile.german?"Spielen":"Play";color:"white";font.bold:true;font.pixelSize:20}
        MouseArea {id:playTouch;anchors.fill:parent;onClicked:tile.launch(tile.gameId)}
    }
}
