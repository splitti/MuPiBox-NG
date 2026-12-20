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
    function test_noEffectWithoutADisplay() {
        app.classicHome=true
        app.startupUIShown=true
        app.backendOnline=true
        app.parentalLocked=false
        app.displaySleepState="awake"
        app.seasonalEffectMode="snow"
        const effects=findChild(app,"seasonal-effects")
        tryCompare(effects,"effectLoaded",true)
        for(const answer of [null,undefined,{responseText:""},{responseText:"[]"},{responseText:'{"error":"x"}'},{responseText:'{"panel_missing":false}'}])
            verify(!app.panelReportedMissing(answer))
        app.displayTouched=false
        app.displayPanelSilent=app.panelReportedMissing({responseText:'{"error":"x","panel_missing":true}'})
        // Checked right after setting it: the test backend is unreachable and
        // would switch the effects off on its own a moment later.
        app.backendOnline=true
        verify(app.displayPanelMissing)
        compare(effects.allowed,false)
        compare(app.visible,true)
        mouseClick(app,400,240)
        app.backendOnline=true
        verify(!app.displayPanelMissing)
        compare(effects.allowed,true)
        app.displayPanelSilent=false
    }
}
