import QtQuick
import QtQuick.Window
import ".." as Ui

Window {
    id:screen
    visible:true;width:800;height:480
    Ui.App {id:app;anchors.fill:parent}
    property int checks:0
    function assertTrue(value,description) {
        checks++
        if(!value) throw Error(description)
    }
    function near(a,b,description) {
        assertTrue(Math.abs(a-b)<1.3, description+" ("+a+" != "+b+")")
    }
    function findNamed(parent,name) {
        if(!parent) return null
        if(parent.objectName===name) return parent
        var children=parent.children||[]
        for(var i=0;i<children.length;i++) {
            var found=findNamed(children[i],name)
            if(found)return found
        }
        return null
    }
    function testResolution(w,h,mode) {
        screen.width=w;screen.height=h;app.layoutMode=mode
        var fg=findNamed(app,"mupibox-ui-canvas")
        var bg=findNamed(app,"mupibox-background-canvas")
        assertTrue(fg!==null,"foreground canvas is present")
        assertTrue(bg!==null,"background canvas is present")
        var portrait=mode==="portrait"
        var dw=portrait?600:800,dh=portrait?1000:480
        assertTrue(app.portraitLayout===portrait,"effective layout "+w+"x"+h)
        var scale=Math.min(w/dw,h/dh)
        var bw=h>w?600:800,bh=h>w?1000:480
        var cover=Math.max(w/bw,h/bh)
        near(app.uiScale,scale,"shared ui scale "+w+"x"+h)
        near(app.backgroundScale,cover,"background cover scale")
        near(app.logicalViewportWidth,dw*scale,"scaled viewport width")
        near(app.logicalViewportHeight,dh*scale,"scaled viewport height")
        near(fg.scale,scale,"foreground transform scale")
        near(bg.scale,cover,"background transform scale")
        var top=fg.mapToItem(app,0,0)
        var end=fg.mapToItem(app,dw,dh)
        near(top.x,(w-dw*scale)/2,"foreground left centered")
        near(top.y,(h-dh*scale)/2,"foreground top centered")
        near(end.x,(w+dw*scale)/2,"foreground right")
        near(end.y,(h+dh*scale)/2,"foreground bottom")
        assertTrue(top.x>=-1 && top.y>=-1 && end.x<=w+1 && end.y<=h+1,
                   "no clipped foreground controls")
        var bgTop=bg.mapToItem(app,0,0)
        var bgBottom=bg.mapToItem(app,bw,bh)
        assertTrue(bgTop.x<=1 && bgTop.y<=1 &&
                   bgBottom.x>=w-1 && bgBottom.y>=h-1,
                   "background covers the full physical screen")
        var physical=fg.mapToItem(app,dw-20,203)
        var logical=fg.mapFromItem(app,physical.x,physical.y)
        near(logical.x,dw-20,"touch inverse x")
        near(logical.y,203,"touch inverse y")
    }
    function testPortraitPlayer() {
        screen.width=480;screen.height=800;app.layoutMode="portrait"
        app.playerState={queue:[{title:"Track"}],index:0,position:20,duration:120,
                         volume:30,max_volume:60,state:"paused",folder:"Album",folder_id:"demo",cover:""}
        app.playerView=true
        var cover=findNamed(app,"player-cover-box")
        var header=findNamed(app,"player-header-column")
        var controls=findNamed(app,"player-transport-row")
        var volume=findNamed(app,"player-volume-buttons")
        for(var size of ["normal","large","xlarge"]) {
            app.uiSize=size
            assertTrue(cover.y+cover.height<header.y,"cover above controls: "+size)
            assertTrue(controls.x>=-1 && controls.x+controls.width<=header.width+1,"transport fits: "+size)
            assertTrue(volume.y+volume.height<=header.height+1,"volume fits: "+size)
        }
        app.playerQueueViewOpen=true
        var queue=findNamed(app,"player-queue-list")
        assertTrue(queue.visible && queue.width>400 && queue.height>500,"portrait queue uses the screen")
        app.playerQueueViewOpen=false;app.playerView=false
        app.layoutMode="landscape"
        assertTrue(!app.portraitLayout && app.designWidth===800,"legacy preference")
        app.layoutMode="portrait";app.gamesView=true
        assertTrue(!app.portraitLayout,"legacy games preserve landscape")
        app.activeTouchPlugin={runtime:"web",display:{orientation:"any"}}
        app.gamesScreen="plugin"
        assertTrue(app.portraitLayout,"declared responsive web app can use portrait")
        app.activeTouchPlugin={runtime:"web",display:{orientation:"landscape"}}
        assertTrue(!app.portraitLayout,"landscape web app keeps legacy canvas")
        app.gamesView=false
    }
    property var resolutions:[[800,480],[1280,720],[1280,800],
                              [1920,1080],[1024,600],[480,272],
                              [480,800],[600,1024],[720,1280],[800,1280],[272,480]]
    property int currentCase:0
    Timer {
        interval:160;running:true;repeat:true
        onTriggered:{
            var resolution=screen.resolutions[screen.currentCase]
            screen.testResolution(resolution[0],resolution[1],"landscape")
            screen.testResolution(resolution[0],resolution[1],"portrait")
            screen.currentCase++
            if(screen.currentCase>=screen.resolutions.length) {
                stop()
                screen.testPortraitPlayer()
                console.log("RESPONSIVE_UI_SMOKE_OK",screen.checks)
                Qt.quit()
            } else {
                var next=screen.resolutions[screen.currentCase]
                screen.width=next[0];screen.height=next[1]
            }
        }
    }
}
