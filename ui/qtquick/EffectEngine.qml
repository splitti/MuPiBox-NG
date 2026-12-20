pragma ComponentBehavior: Bound
import QtQuick 2.15
import "EffectCalendar.js" as Calendar

// One loader, one effective effect, bounded reusable particles. No pointer
// handlers: App forwards presses from its existing passive activity layer.
Item {
    id: engine
    property string mode: "off"
    property string intensity: "low"
    property bool allowed: false
    property var calendarDate: new Date()
    property var seasons: null
    property var birthdays: []
    readonly property string effectiveEffect: allowed ? Calendar.resolve(mode, calendarDate, seasons, birthdays) : "off"
    readonly property int particleLimit: intensity === "high" ? 40 : intensity === "normal" ? 32 : 24
    readonly property bool touchEffect: effectiveEffect === "confetti" || effectiveEffect === "fireworks"
    readonly property int activeParticleCount: layer.item && touchEffect && typeof layer.item.liveCount === "number" ? layer.item.liveCount : 0
    readonly property bool effectLoaded: layer.status === Loader.Ready
    clip: true
    visible: effectiveEffect !== "off"
    function touch(x,y) {
        if (layer.item && typeof layer.item.interact === "function" && (touchEffect || effectiveEffect === "bubbles")) layer.item.interact(x,y)
    }
    Loader {
        id: layer
        anchors.fill: parent
        active: engine.effectiveEffect !== "off"
        // A mode change unloads the old effect before instantiating the new one.
        sourceComponent: {
            switch (engine.effectiveEffect) {
            case "snow": return snowComponent
            case "bubbles": return bubblesComponent
            case "leaves": return leavesComponent
            case "fireflies": return lightsComponent
            case "confetti": return confettiComponent
            case "fireworks": return fireworksComponent
            case "halloween": case "ghosts": case "birthday": return seasonalComponent
            default: return null
            }
        }
    }
    Component {
        id: snowComponent
        SnowEffect { mode: "always"; allowed: true; flakeCount: engine.particleLimit }
    }
    Component { id: bubblesComponent; Ambient { kind: "bubbles" } }
    Component { id: leavesComponent; Ambient { kind: "leaves" } }
    Component { id: lightsComponent; Ambient { kind: "fireflies" } }
    Component { id: confettiComponent; Burst { kind: "confetti" } }
    Component { id: fireworksComponent; Burst { kind: "fireworks" } }
    Component { id: seasonalComponent; SeasonalDrift {} }
    component SeasonalDrift: Item {
        EffectClock {
            interval: 33
            onStep: function(elapsed) {
                for (let i = 0; i < figures.count; i++) {
                    const figure = figures.itemAt(i)
                    if (figure) figure.advance(elapsed)
                }
            }
        }
        Repeater {
            id: figures
            model: engine.intensity === "high" ? 9 : engine.intensity === "normal" ? 6 : 3
            delegate: Item {
                id: figure
                required property int index
                objectName: "seasonal-figure-" + index
                property real progress: 0
                property real lane: 0
                property real phase: 0
                property bool reverse: false
                property int duration: 12000
                property string shape: "ghost"
                width: 36 + (index % 3)*10
                height: width
                x: reverse ? parent.width+width-(parent.width+2*width)*progress : -width+(parent.width+2*width)*progress
                y: lane*Math.max(0,parent.height-height)+Math.sin(progress*8+phase)*18
                opacity: (shape==="ghost" ? 0.35 : 0.72)*Math.min(1,progress*8,(1-progress)*8)
                function recycle(initial) {
                    lane=Math.random(); phase=Math.random()*6.28; reverse=Math.random()<0.5
                    shape=engine.effectiveEffect==="ghosts"?"ghost":engine.effectiveEffect==="birthday"?"gift":Math.random()<0.5?"bat":"pumpkin"
                    duration=8000+Math.floor(Math.random()*12000)
                    progress=initial?(index+Math.random())/Math.max(1,figures.model):0
                }
                function advance(elapsed) {
                    const next=progress+elapsed/duration
                    if (next>=1) recycle(false)
                    else progress=next
                }
                Image {
                    anchors.fill: parent
                    source: "effect-art/"+figure.shape+".svg"
                    fillMode: Image.PreserveAspectFit
                    sourceSize.width: 64; sourceSize.height: 64
                    rotation: Math.sin(figure.progress*10+figure.phase)*12
                }
                Component.onCompleted: recycle(true)
                Connections { target: engine; function onEffectiveEffectChanged() { figure.recycle(true) } }
            }
        }
    }
    component Ambient: Item {
            id: ambient
            property string kind: ""
            function interact(x,y) {
                for (var i=0;i<drift.count;i++) {
                    var p=drift.itemAt(i)
                    if (p && Math.pow(p.x+p.width/2-x,2)+Math.pow(p.y+p.height/2-y,2)<Math.pow(p.width/2+12,2)) {
                        p.pop(); break
                    }
                }
            }
            EffectClock {
                interval: 50
                onStep: function(elapsed) {
                    for (let i = 0; i < drift.count; i++) {
                        const particle = drift.itemAt(i)
                        if (particle && particle.drifting) particle.advance(elapsed)
                    }
                }
            }
            Repeater {
                id: drift
                model: engine.intensity === "high" ? 24 : engine.intensity === "normal" ? 18 : 12
                delegate: Rectangle {
                    id: particle
                    required property int index
                    objectName: "ambient-" + ambient.kind + "-" + index
                    property bool popping: popAnimation.running
                    property bool drifting: false
                    property real popScale: 1
                    property real popAlpha: 1
                    property real phase: 0
                    property real progress: 0
                    property real seed: 0
                    property real diameter: 10
                    property int travel: 18000
                    property color tint: "#f0ca55"
                    readonly property bool bubble: ambient.kind === "bubbles"
                    readonly property bool light: ambient.kind === "fireflies"
                    width: diameter
                    height: light || bubble ? width : width*0.62
                    radius: bubble || light ? width/2 : height/2
                    // Brightness of a firefly. It is part of the colours, so that
                    // all particles keep one opacity and are drawn in one call.
                    readonly property real glow: (0.25+0.40*(1+Math.sin(progress*12+phase))/2)*Math.min(1,progress*8,(1-progress)*8)
                    color: bubble ? "#166ed9ff" : light ? Qt.rgba(tint.r,tint.g,tint.b,glow) : tint
                    border.width: bubble ? 1 : 0
                    border.color: "#99e0f7ff"
                    Rectangle {
                        visible: particle.bubble
                        x: parent.width*0.23; y: parent.height*0.16
                        width: parent.width*0.21; height: width*0.52; radius: height/2
                        color: "#b3ffffff"; rotation: -32
                    }
                    Rectangle {
                        visible: !particle.bubble && !particle.light
                        anchors.centerIn: parent
                        width: parent.width*0.75; height: 1
                        color: "#775c391c"; rotation: -12
                        antialiasing: true // drawn together with the leaves
                    }
                    Rectangle {
                        visible: particle.light
                        anchors.centerIn: parent
                        width: parent.width*2.2; height: width; radius: width/2
                        color: Qt.rgba(particle.tint.r,particle.tint.g,particle.tint.b,0.14*particle.glow)
                    }
                    opacity: light ? 1 : 0.65*popAlpha
                    scale: popScale
                    rotation: bubble || light ? 0 : progress*300+phase*50
                    x: seed*Math.max(0,parent.width-width)+Math.sin(progress*8+phase)*(bubble?15:light?28:35)
                    y: light ? (0.15+0.7*progress)*parent.height+Math.cos(progress*8+phase)*18 :
                       bubble ? parent.height-(parent.height+height)*progress : -height+(parent.height+height)*progress
                    function pop() {
                        if (!bubble || popping) return
                        drifting=false
                        popAnimation.start()
                    }
                    SequentialAnimation {
                        id: popAnimation
                        ParallelAnimation {
                            NumberAnimation { target: particle; property: "popScale"; to: 1.65; duration: 180 }
                            NumberAnimation { target: particle; property: "popAlpha"; to: 0; duration: 180 }
                        }
                        ScriptAction { script: particle.recycle(false) }
                    }
                    function recycle(initial) {
                        popScale=1; popAlpha=1
                        seed=Math.random(); phase=Math.random()*6.28
                        diameter=bubble?14+Math.random()*24:light?3+Math.random()*5:8+Math.random()*13
                        var colors=light?["#ffdf76","#f5f7ad","#e5ff9b"]:["#d89532","#bc5c35","#d1ae45","#a8452e"]
                        tint=colors[Math.floor(Math.random()*colors.length)]
                        travel=16000+Math.floor(Math.random()*16000)
                        progress=initial?(index+Math.random())/Math.max(1,drift.model):0
                        drifting=true
                    }
                    function advance(elapsed) {
                        const next=progress+elapsed/travel
                        if (next>=1) recycle(false)
                        else progress=next
                    }
                    Component.onCompleted: recycle(true)
                    onBubbleChanged: if (drifting) recycle(true)
                    onLightChanged: if (drifting) recycle(true)
                }
            }
    }
    component Burst: Item {
            id: burst
            property int liveCount: 0
            property double lastTouch: 0
            property string kind: ""
            onKindChanged: clear()
            Connections { target: engine; function onParticleLimitChanged() { burst.clear() } }
            function clear() {
                for (var i=0;i<pool.count;i++) if(pool.itemAt(i)) pool.itemAt(i).alive=false
                liveCount=0; lastTouch=0
            }
            function interact(x,y) {
                var now=Date.now()
                if (now-lastTouch<110 || x<0 || y<0 || x>width || y>height) return
                lastTouch=now
                var count=engine.intensity==="high"?18:engine.intensity==="normal"?14:10
                var colors=["#e8a94b","#d96991","#67c8d4","#a4d36a","#c6a4ef","#fff1a1"]
                for(var i=0;i<Math.min(pool.count,engine.particleLimit) && count>0;i++) {
                    var p=pool.itemAt(i)
                    if (!p || p.alive) continue
                    var angle=Math.random()*Math.PI*2
                    var speed=kind==="fireworks"?35+Math.random()*55:20+Math.random()*65
                    p.x=x; p.y=y; p.vx=Math.cos(angle)*speed; p.vy=Math.sin(angle)*speed-(kind==="confetti"?45:0)
                    p.tint=colors[Math.floor(Math.random()*colors.length)]
                    p.width=kind==="fireworks"?3+Math.random()*3:4+Math.random()*5
                    p.age=0; p.lifetime=kind==="fireworks"?0.8+Math.random()*0.7:1.6+Math.random()*1.1
                    p.rotation=Math.random()*360; p.spin=40+Math.random()*150
                    p.alive=true; liveCount++; count--
                }
            }
            Timer {
                interval: 40; repeat: true; running: burst.liveCount>0
                onTriggered: {
                    var remaining=0
                    for(var i=0;i<pool.count;i++) {
                        var p=pool.itemAt(i)
                        if (!p || !p.alive) continue
                        p.age+=0.04
                        p.x+=p.vx*0.04; p.y+=p.vy*0.04; p.vy+= (burst.kind==="confetti"?55:18)*0.04
                        p.rotation+=p.spin*0.04
                        if(p.age>=p.lifetime || p.y>burst.height+15) p.alive=false
                        else remaining++
                    }
                    burst.liveCount=remaining
                }
            }
            Repeater {
                id: pool
                // Fixed pool; intensity changes clear live particles without reallocating.
                model: 40
                delegate: Rectangle {
                    property bool alive: false
                    property real vx: 0
                    property real vy: 0
                    property real age: 0
                    property real lifetime: 1
                    property real spin: 0
                    property color tint: "white"
                    visible: alive
                    color: tint
                    opacity: Math.max(0,0.8*(1-age/lifetime))
                    height: burst.kind==="fireworks"?width:width*0.55
                    radius: burst.kind==="fireworks"?width/2:1
                }
            }
    }
}
