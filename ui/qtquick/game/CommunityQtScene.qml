import QtQuick

// Native GPU scene driven by strictly validated JSON, NEVER by third-party QML.
// Executing downloaded QML in the privileged UI process is forbidden.
Item {
    id: page
    objectName: "mupibox-community-qtquick-scene"
    property string apiBase: "http://127.0.0.1:8090"
    property string appID: ""
    property string entry: ""
    property string appTitle: ""
    property string language: "de"
    property real chromeInset: 0
    property string backgroundMode: "app"
    property color hostBackgroundColor: "#102539"
    property string wallpaperURL: ""
    property int wallpaperAdjustment: 0
    property var scene: ({sceneVersion:1,background:"#102539",elements:[]})
    property int score: 0
    property int musicVolume: 35
    property int soundVolume: 65
    property string sessionToken: ""
    property string sessionAppID: ""
    property var runnerConnection: null
    property var grantedPermissions: []
    property bool previousJump: false
    property bool previousStart: false
    property bool controllerPending: false
    property double controllerRequestedAt: 0
    property string errorMessage: ""
    property bool sceneReady: false
    readonly property real fit: Math.max(0.01,Math.min(width/800,Math.max(1,height-chromeInset)/480))
    signal exitRequested(string reason)
    focus: true
    Keys.onEscapePressed: page.leave("qtquick_escape")
    Keys.onBackPressed: page.leave("qtquick_back")

    function assetURL(relative) {
        return apiBase + "/api/plugin-apps/assets/" + encodeURIComponent(appID) + "/" +
            String(relative||"").split("/").map(encodeURIComponent).join("/")
    }
    function loadScene() {
        if (!appID || !entry) return
        score=0
        sceneReady=false
        errorMessage=""
        scene=({sceneVersion:1,background:"#102539",elements:[]})
        var requested=appID
        var xhr=new XMLHttpRequest()
        xhr.onreadystatechange=function() {
            if(xhr.readyState!==XMLHttpRequest.DONE || page.appID!==requested) return
            if(xhr.status!==200) {
                page.errorMessage="Qt-Quick-Szene konnte nicht geladen werden (HTTP "+xhr.status+")."
                return
            }
            try {
                var data=JSON.parse(xhr.responseText)
                if(data.sceneVersion!==1 || !Array.isArray(data.elements) || data.elements.length>48)
                    throw Error("unsupported scene")
                page.scene=data
                page.sceneReady=true
                console.log("MUPIBOX_PLUGIN_QTSCENE_READY: "+requested)
            } catch(e) {page.errorMessage="Ungültige Qt-Quick-Szene: "+String(e)}
        }
        xhr.open("GET",assetURL(entry),true)
        xhr.send()
    }
    function hasPermission(name) {
        return grantedPermissions.indexOf(name) >= 0
    }
    // Only trusted static QML calls the restricted touch bridge. Never give a
    // capability token or JavaScript callback to the scene JSON itself.
    function beginSession() {
        if (!appID) return
        var requested=appID
        var xhr=new XMLHttpRequest()
        var streaming=requested==="community.mupi-run-native"
        var opened=false
        if(streaming) runnerConnection=xhr
        xhr.onreadystatechange=function() {
            if(!page || page.appID!==requested || (streaming && page.runnerConnection!==xhr)) return
            let done=xhr.readyState===XMLHttpRequest.DONE
            if(streaming && opened) {
                if(done && page.sessionToken) page.leave("runner_connection_closed")
                return
            }
            if(!(done || (streaming && xhr.readyState===XMLHttpRequest.LOADING))) return
            if(xhr.status!==200 || (streaming && done)) {
                page.errorMessage="Native SDK-Sitzung nicht verfügbar (HTTP "+xhr.status+")"
                return
            }
            let raw=xhr.responseText
            if(streaming && raw.indexOf("\n")<0) return
            try {
                var result=JSON.parse(raw)
                opened=true
                page.grantedPermissions=result.permissions||[]
                page.sessionAppID=requested
                page.sessionToken=String(result.token||"")
            } catch(e) {page.errorMessage="SDK-Antwort ungültig"}
        }
        xhr.open("POST",apiBase+"/api/plugin-apps/touch/"+encodeURIComponent(appID)+"/native-session",true)
        xhr.setRequestHeader("Content-Type","application/json")
        xhr.send("{}")
    }
    function bridge(method,payload,done) {
        if (!appID || !sessionToken) return
        var token=sessionToken
        var xhr=new XMLHttpRequest()
        xhr.onreadystatechange=function() {
            if(xhr.readyState!==XMLHttpRequest.DONE || !page || page.sessionToken!==token) return
            if (xhr.status!==200) {
                console.warn("MUPIBOX_PLUGIN_QTSDK_ERROR: "+method+" HTTP "+xhr.status)
                if(typeof done==="function") done(null,xhr.status)
                return
            }
            if (typeof done==="function") {
                try {done(JSON.parse(xhr.responseText))} catch(e) {}
            }
        }
        xhr.open("POST",apiBase+"/api/plugin-apps/touch/"+encodeURIComponent(appID)+"/bridge",true)
        xhr.setRequestHeader("Content-Type","application/json")
        xhr.setRequestHeader("X-MuPiBox-Touch-Session",sessionToken)
        xhr.send(JSON.stringify({method:method,payload:payload||{}}))
    }
    function endSession() {
        let stream=runnerConnection
        runnerConnection=null
        if (!sessionAppID || !sessionToken) {
            if(stream)stream.abort()
            return
        }
        var xhr=new XMLHttpRequest()
        if(stream) xhr.onreadystatechange=function(){
            if(xhr.readyState===XMLHttpRequest.DONE)stream.abort()
        }
        xhr.open("POST",apiBase+"/api/plugin-apps/touch/"+encodeURIComponent(sessionAppID)+"/exit",true)
        xhr.setRequestHeader("X-MuPiBox-Touch-Session",sessionToken)
        xhr.send("")
        sessionAppID=""
        sessionToken=""
        grantedPermissions=[]
    }
    function leave(reason) {
        if(runner.item) runner.item.requestExit(reason)
        else finishLeave(reason)
    }
    function finishLeave(reason) {
        endSession()
        exitRequested(reason)
    }
    function updateVolume(which,delta) {
        if (!hasPermission("audio")) return
        if(which==="music") {
            musicVolume=Math.max(0,Math.min(100,musicVolume+delta))
            bridge("audio.music.volume",{volume:musicVolume,relative:true})
        } else {
            soundVolume=Math.max(0,Math.min(100,soundVolume+delta))
            bridge("audio.sample.volume",{volume:soundVolume,relative:true})
        }
    }
    function activate(action,asset) {
        if(action==="increment") score=Math.min(999999,score+1)
        else if(action==="reset") score=0
        else if(action==="exit") leave("qtquick_app_exit")
        else if(action==="saveScore" && hasPermission("storage"))
            bridge("storage.set",{key:"qtquick-score",value:score})
        else if(action==="loadScore" && hasPermission("storage"))
            bridge("storage.get",{key:"qtquick-score"},function(value) {
                if(value && typeof value.value==="number" && value.value>=0 && value.value<=999999)
                    page.score=Math.floor(value.value)
            })
        else if(action==="playSample" && hasPermission("audio"))
            bridge("audio.sample.play",{asset:asset,volume:soundVolume,relative:true})
        else if(action==="playMusic" && hasPermission("audio"))
            bridge("audio.music.play",{asset:asset,volume:musicVolume,relative:true})
        else if(action==="stopMusic" && hasPermission("audio"))
            bridge("audio.music.stop",{})
        else if(action==="musicLouder") updateVolume("music",10)
        else if(action==="musicQuieter") updateVolume("music",-10)
        else if(action==="soundLouder") updateVolume("sound",10)
        else if(action==="soundQuieter") updateVolume("sound",-10)
    }
    function pollController() {
        if(!hasPermission("controller") || !sessionToken || !appID) return
        // Never flood the box with parallel evdev polls if the backend stalls.
        if(controllerPending && Date.now()-controllerRequestedAt<1000) return
        controllerPending=true
        controllerRequestedAt=Date.now()
        var token=sessionToken
        var xhr=new XMLHttpRequest()
        xhr.onreadystatechange=function() {
            if(xhr.readyState!==XMLHttpRequest.DONE || !page || page.sessionToken!==token) return
            page.controllerPending=false
            if(xhr.status===403 || xhr.status===404) {
                if(runner.item) page.leave("runner_session_revoked")
                return
            }
            if(xhr.status!==200) return
            try {
                var pad=JSON.parse(xhr.responseText)
                // Demonstration mapping. More complex games consume their
                // controller state inside the future isolated QML runtime.
                if (runner.item) { runner.item.pad(pad); return }
                if(pad.jump && !page.previousJump) page.activate("increment","")
                if(pad.start && !page.previousStart) page.activate("reset","")
                page.previousJump=!!pad.jump
                page.previousStart=!!pad.start
            } catch(e) {}
        }
        xhr.open("GET",apiBase+"/api/plugin-apps/touch/"+encodeURIComponent(appID)+"/controller",true)
        xhr.setRequestHeader("X-MuPiBox-Touch-Session",sessionToken)
        xhr.send()
    }
    Timer {
        interval:50
        repeat:true
        running:page.visible && !!page.sessionToken && page.hasPermission("controller")
        onTriggered:page.pollController()
    }
    onAppIDChanged: {
        if(runnerConnection || sessionToken)endSession()
        sessionToken=""
        grantedPermissions=[]
        previousJump=false
        previousStart=false
        controllerPending=false
        loadScene()
        beginSession()
    }
    onEntryChanged: loadScene()
    Component.onDestruction: endSession()

    Item {
        id: viewport
        readonly property var hostPage: page
        width:800;height:480
        x:(page.width-800*page.fit)/2
        y:page.chromeInset+(page.height-page.chromeInset-480*page.fit)/2
        transform: Scale {xScale:page.fit;yScale:page.fit;origin.x:0;origin.y:0}
        clip:true
        Rectangle {
            anchors.fill:parent
            color:page.backgroundMode==="system" ? "transparent" :
                (page.scene.background||page.hostBackgroundColor)
        }
        Loader {
            id: runner
            anchors.fill:parent
            active:page.appID==="community.mupi-run-native" && page.scene.engine==="mupi-run-v1" && !!page.sessionToken
            sourceComponent:Component {RunnerGame {page:viewport.hostPage}}
            onLoaded:item.forceActiveFocus()
        }
        Repeater {
            model:page.scene.engine === "mupi-run-v1" ? [] : (page.scene.elements || [])
            delegate: Item {
                id:sprite
                objectName:"qt-scene-"+String(index)
                readonly property var spec:modelData
                x:Number(spec.x||0);y:Number(spec.y||0)
                width:Number(spec.width||1);height:Number(spec.height||1)
                NumberAnimation on y {
                    running:!!sprite.spec.animateY && page.visible
                    loops:Animation.Infinite
                    from:sprite.spec.animateY?Number(sprite.spec.animateY.from):sprite.y
                    to:sprite.spec.animateY?Number(sprite.spec.animateY.to):sprite.y
                    duration:sprite.spec.animateY?Number(sprite.spec.animateY.durationMs):1000
                    easing.type:Easing.InOutSine
                }
                Rectangle {
                    anchors.fill:parent
                    visible:sprite.spec.type==="rectangle"||sprite.spec.type==="button"
                    color:sprite.spec.color||"#275d77"
                    radius:sprite.spec.type==="button"?14:4
                    border.width:sprite.spec.type==="button"?2:0
                    border.color:"#c7e8f0"
                }
                Image {
                    anchors.fill:parent
                    visible:sprite.spec.type==="image"
                    source:visible?page.assetURL(sprite.spec.asset):""
                    fillMode:Image.PreserveAspectFit
                    // Decode near the target size, not the full original image.
                    // This matters on 1 GiB Pi 4s, especially with many sprites.
                    sourceSize.width:Math.min(1024,Math.ceil(sprite.width*2))
                    sourceSize.height:Math.min(1024,Math.ceil(sprite.height*2))
                    asynchronous:true;cache:true
                }
                Text {
                    anchors.fill:parent
                    visible:sprite.spec.type==="text"||sprite.spec.type==="counter"||sprite.spec.type==="button"
                    textFormat:Text.PlainText
                    text:sprite.spec.type==="counter"?String(sprite.spec.text||"")+page.score:String(sprite.spec.text||"")
                    color:sprite.spec.type==="button"?"#ffffff":(sprite.spec.color||"#ffffff")
                    font.pixelSize:sprite.spec.fontSize||24
                    font.bold:sprite.spec.type==="button"||sprite.spec.type==="counter"
                    horizontalAlignment:Text.AlignHCenter;verticalAlignment:Text.AlignVCenter
                    elide:Text.ElideRight
                }
                MouseArea {
                    anchors.fill:parent
                    enabled:sprite.spec.type==="button"
                    onClicked:page.activate(String(sprite.spec.action||""), String(sprite.spec.asset||""))
                }
            }
        }
    }
    Rectangle {
        visible:page.errorMessage!==""
        anchors.centerIn:parent
        width:Math.min(page.width-40,600);height:150
        color:"#182f46";radius:14;border.color:"#ebaa85"
        Text {
            anchors.fill:parent;anchors.margins:14
            color:"white";font.pixelSize:19;wrapMode:Text.WordWrap
            verticalAlignment:Text.AlignVCenter;horizontalAlignment:Text.AlignHCenter
            text:page.errorMessage
        }
        MouseArea {anchors.fill:parent;onClicked:page.exitRequested("qtquick_load_failed")}
    }
}
