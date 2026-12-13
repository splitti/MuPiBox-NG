import QtQuick
import QtTest
import ".." as Ui
TestCase {
    id: screen
    name: "EffectEngineApp"
    width: 800
    height: 480
    visible: true
    when: windowShown
    Ui.App {
        id: app
        anchors.fill: parent
        apiCandidates: ["http://127.0.0.1:1"]
    }
    function test_realAppTouchAndGate() {
        app.classicHome=true
        app.categories=[{id:"music",labels:{de:"Musik"},rows:[{id:"row",items:[{id:"one",title:"Test",offline_available:true}]}]}]
        app.refreshHomeVisibleCategories(true)
        app.startupUIShown=true
        app.backendOnline=true
        app.seasonalEffectMode="confetti"
        const effects=findChild(app,"seasonal-effects")
        verify(effects)
        tryCompare(effects,"effectiveEffect","confetti")
        mouseClick(app,400,240)
        tryVerify(()=>effects.activeParticleCount>0,1000)
        app.displaySleepState="sleeping"
        tryCompare(effects,"effectLoaded",false)
        compare(effects.activeParticleCount,0)
        app.displaySleepState="awake"
        app.backendOnline=true
        tryCompare(effects,"effectLoaded",true)
        app.parentalLocked=true
        tryCompare(effects,"effectLoaded",false)
    }
}
