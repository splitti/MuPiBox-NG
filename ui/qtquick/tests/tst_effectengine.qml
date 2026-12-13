import QtQuick 2.15
import QtTest 1.2
import ".." as Ui
import "../EffectCalendar.js" as Calendar

TestCase {
    id: screen
    name: "EffectEngine"
    width: 800
    height: 480
    visible: true
    when: windowShown
    property int taps: 0
    MouseArea { anchors.fill: parent; onClicked: screen.taps++ }
    Ui.EffectEngine { id: engine; anchors.fill: parent; z: 5 }
    Item {
        anchors.fill: parent; z: 100
        PointHandler { onActiveChanged: if(active) engine.touch(point.position.x,point.position.y) }
    }
    function init() {
        engine.mode="off"; engine.allowed=true; engine.intensity="low"
    }
    function test_calendar() {
        const d=(y,m,day,h=12)=>new Date(y,m-1,day,h)
        compare(Calendar.resolve("auto",d(2026,2,12)),"confetti")
        compare(Calendar.resolve("auto",d(2026,2,18)),"confetti")
        compare(Calendar.resolve("auto",d(2026,2,19)),"off")
        compare(Calendar.resolve("auto",d(2027,2,4)),"confetti")
        compare(Calendar.resolve("auto",d(2027,2,10)),"confetti")
        compare(Calendar.resolve("auto",d(2027,2,11)),"off")
        compare(Calendar.resolve("auto",d(2026,6,12,12)),"bubbles")
        compare(Calendar.resolve("auto",d(2026,6,12,21)),"fireflies")
        compare(Calendar.resolve("auto",d(2026,9,12)),"leaves")
        compare(Calendar.resolve("auto",d(2026,12,30)),"snow")
        compare(Calendar.resolve("auto",d(2026,12,31)),"fireworks")
        compare(Calendar.resolve("auto",d(2027,1,1)),"fireworks")
        compare(Calendar.resolve("snow-december",d(2026,6,12)),"off")
        compare(Calendar.resolve("snow-december",d(2026,12,31)),"snow")
        compare(Calendar.resolve("unknown",d(2026,12,31)),"off")
    }
    function test_selectiveCalendar() {
        engine.mode="auto"; engine.seasons=["ghosts","newyear","birthday"]; engine.birthdays=["10-31"]
        engine.calendarDate=new Date(2026,9,30)
        tryCompare(engine,"effectiveEffect","ghosts")
        tryCompare(engine,"effectLoaded",true)
        engine.calendarDate=new Date(2026,9,31)
        tryCompare(engine,"effectiveEffect","birthday")
        engine.calendarDate=new Date(2026,11,25)
        tryCompare(engine,"effectLoaded",false)
        engine.calendarDate=new Date(2026,11,31)
        tryCompare(engine,"effectiveEffect","fireworks")
        engine.mode="snow"
        tryCompare(engine,"effectiveEffect","snow")
        engine.seasons=null; engine.birthdays=[]
    }
    function test_exclusiveAndTouch() {
        engine.mode="snow"
        tryCompare(engine,"effectLoaded",true)
        verify(findChild(engine,"snow-flake-0"))
        engine.mode="confetti"
        tryCompare(engine,"effectiveEffect","confetti")
        compare(findChild(engine,"snow-flake-0"),null)
        const before=taps
        mouseClick(screen,400,240)
        compare(taps,before+1)
        tryVerify(()=>engine.activeParticleCount>0)
        verify(engine.activeParticleCount<=engine.particleLimit)
        engine.mode="fireworks"
        tryCompare(engine,"activeParticleCount",0)
        mouseClick(screen,400,240)
        tryVerify(()=>engine.activeParticleCount>0)
        engine.allowed=false
        tryCompare(engine,"effectLoaded",false)
        compare(engine.activeParticleCount,0)
        engine.allowed=true
        tryCompare(engine,"effectLoaded",true)
        compare(engine.activeParticleCount,0)
        for(const mode of ["bubbles","leaves","fireflies","snow","off"]) {
            engine.mode=mode
            tryCompare(engine,"effectLoaded",mode!=="off")
            compare(engine.effectiveEffect,mode)
        }
    }
    function test_bubblePopAndLimit() {
        engine.mode="bubbles"
        tryCompare(engine,"effectLoaded",true)
        const bubble=findChild(engine,"ambient-bubbles-5")
        verify(bubble)
        engine.touch(bubble.x+bubble.width/2,bubble.y+bubble.height/2)
        // A nearby bubble can also be selected; at least one must pop.
        tryVerify(()=>{
            for(let i=0;i<12;i++) {
                const b=findChild(engine,"ambient-bubbles-"+i)
                if(b && b.popping) return true
            }
            return false
        })
        engine.mode="confetti"
        engine.intensity="low"
        for(let i=0;i<6;i++) {
            engine.touch(300,200)
            wait(115)
        }
        verify(engine.activeParticleCount>0)
        verify(engine.activeParticleCount<=24)
        engine.intensity="normal"
        tryCompare(engine,"activeParticleCount",0)
        engine.mode="off"
        tryCompare(engine,"effectLoaded",false)
    }
    function test_automaticTransition() {
        engine.calendarDate=new Date(2026,11,30,23,59)
        engine.mode="auto"
        tryCompare(engine,"effectiveEffect","snow")
        engine.calendarDate=new Date(2026,11,31,0,0)
        tryCompare(engine,"effectiveEffect","fireworks")
        compare(findChild(engine,"snow-flake-0"),null)
        engine.calendarDate=new Date(2027,0,2,0,0)
        tryCompare(engine,"effectLoaded",false)
    }
}
