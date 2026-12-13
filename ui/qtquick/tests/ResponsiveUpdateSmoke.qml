import QtQuick
import QtQuick.Window
import ".." as Ui

Ui.Update {
    id:screen
    visible:true
    visibility:Window.Windowed
    width:800;height:480
    property int checks:0
    property int currentCase:0
    property var sizes:[[800,480],[1280,720],[1280,800],[1920,1080]]
    function check(ok,text) {
        checks++
        if(!ok) throw Error(text)
    }
    function near(a,b,text) {check(Math.abs(a-b)<1.1,text+" "+a+" != "+b)}
    function findCanvas() {
        for(var i=0;i<contentItem.children.length;i++)
            if(contentItem.children[i].objectName==="mupibox-update-canvas")
                return contentItem.children[i]
        return null
    }
    Timer {
        interval:180;repeat:true;running:true
        onTriggered:{
            var canvas=screen.findCanvas()
            screen.check(canvas!==null,"standalone update canvas exists")
            var size=screen.sizes[screen.currentCase]
            var scale=Math.min(size[0]/800,size[1]/480)
            screen.near(screen.updateScale,scale,"standalone screen scale")
            screen.near(canvas.scale,scale,"standalone canvas scale")
            var top=canvas.mapToItem(screen.contentItem,0,0)
            screen.near(top.x,(size[0]-800*scale)/2,"standalone x center")
            screen.near(top.y,(size[1]-480*scale)/2,"standalone y center")
            screen.currentCase++
            if(screen.currentCase>=screen.sizes.length) {
                stop()
                console.log("RESPONSIVE_UPDATE_SMOKE_OK",screen.checks)
                Qt.quit()
            } else {
                var next=screen.sizes[screen.currentCase]
                screen.width=next[0];screen.height=next[1]
            }
        }
    }
}
