import QtQuick
import "runner" as Runner

// This component and its logic are shipped by NG. The package supplies only media.
Item {
    id: panel
    objectName: "mupibox-runner-sdk"
    required property var page
    property int musicLevel: 100
    property int effectLevel: 100
    property bool restored: false
    property bool musicPlaying: false
    property bool musicPending: false
    property int musicRetries: 0
    Timer {id:retryMusic;interval:150;onTriggered:panel.syncMusic()}
    property bool closed: false
    property int prepared: 0
    property bool preparing: false
    property var keysDown: ({})
    readonly property var sampleNames: ["jump", "slide", "collect"].concat(page.scene.optionalSounds || [])
    readonly property var levels: ({jump:62, slide:62, collect:90, run:26, kilometer:52})
    property var unavailableSamples: []
    property var queuedEffects: []
    property double nextPlay: 0
    property bool effectPending: false
    property bool held: false
    property int settingsRow: 0
    property bool savingLevels: false
    property bool levelsDirty: false
    property int savingBest: 0
    property string exitReason: ""

    function finishExit() {
        exitTimeout.stop()
        closed=true
        page.finishLeave(exitReason)
    }
    function finishWhenSaved() {
        if(exitReason && !savingLevels && !levelsDirty && savingBest===0) finishExit()
    }
    function requestExit(reason) {
        if(exitReason) return
        exitReason=reason
        exitTimeout.start()
        finishWhenSaved()
    }
    Timer {id:exitTimeout;interval:350;onTriggered:panel.finishExit()}
    readonly property bool audioReady: restored && prepared === sampleNames.length && !preparing

    function persistLevels() {
        if (closed || savingLevels || !levelsDirty) return
        savingLevels=true
        levelsDirty=false
        page.bridge("storage.set",{key:"volumeLevels",value:{music:musicLevel,effects:effectLevel}},function() {
            savingLevels=false
            persistLevels()
            finishWhenSaved()
        })
    }

    // Optional data-only HUD update from the installed package. The Go
    // installer validates runner-hud.json before serving it. A missing or
    // invalid response leaves the trusted built-in HUD unchanged.
    function loadRunnerHUD() {
        if(!page || !page.appID) return
        const xhr=new XMLHttpRequest()
        xhr.onreadystatechange=function() {
            if(xhr.readyState!==XMLHttpRequest.DONE || panel.closed || !game) return
            if(xhr.status===404) return // Legacy media packages are compatible.
            if(xhr.status!==200 || xhr.responseText.length>4096) {
                console.warn("MUPI_RUN_HUD_FETCH_FAILED",xhr.status)
                return
            }
            try {
                const cfg=JSON.parse(xhr.responseText)
                if(cfg.version!==1 || !Array.isArray(cfg.cards) || cfg.cards.length!==3) return
                const kinds=cfg.cards.map(card=>card.kind)
                if(kinds.slice().sort().join(",")!=="meters,notes,record") return
                // No dynamic QML evaluation, scripts, file paths or actions.
                game.hudCards=cfg.cards
                game.hudSource="package"
            } catch(e) { console.warn("MUPI_RUN_HUD_INVALID") }
        }
        xhr.open("GET",page.assetURL("runner-hud.json"),true)
        xhr.timeout=2000
        xhr.send()
    }
    function level(value, fallback) {
        return typeof value === "number" && isFinite(value)
                ? Math.max(0,Math.min(100,Math.round(value))) : fallback
    }
    function saveBest(value) {
        savingBest++
        page.bridge("storage.set",{key:"bestMeters",value:value},function(){
            savingBest--
            finishWhenSaved()
        })
    }
    function changeLevel(music, delta) {
        if (music) musicLevel=level(musicLevel+delta,100)
        else effectLevel=level(effectLevel+delta,100)
        levelsDirty=true
        persistLevels()
        if (music) syncMusic()
        else page.bridge("audio.sample.volume",{volume:Math.round(.90*effectLevel),relative:true})
    }
    function syncMusic() {
        if (closed || exitReason || !restored || musicPending || retryMusic.running || !page.sessionToken) return
        let volume=Math.round(.34*musicLevel)
        if (musicPlaying) {
            let shouldHold=game.phase==="paused"
            if (held!==shouldHold) {
                held=shouldHold
                page.bridge(held?"audio.music.pause":"audio.music.resume",{})
            }
            page.bridge("audio.music.volume",{volume:volume,relative:true})
        } else if (volume>0 && game.phase!=="paused") {
            musicPending=true
            nextPlay=Date.now()+90
            page.bridge("audio.music.play",{asset:"assets/audio/music.wav",volume:volume,relative:true},function(result,status) {
                nextPlay=Date.now()+90
                musicPending=false
                if (closed || exitReason) return
                if (status===429 && musicRetries<3) {musicRetries++;retryMusic.restart();return}
                if (!result || !result.playing) return
                musicRetries=0
                musicPlaying=true
                syncMusic()
            })
        }
    }
    function recordSampleError(name, status) {
        if ((status !== 400 && status !== 404) || unavailableSamples.includes(name)) return
        unavailableSamples.push(name)
        queuedEffects = queuedEffects.filter(queued => queued !== name)
    }
    function effect(name) {
        if (closed || !restored || !effectLevel || !sampleNames.includes(name) || unavailableSamples.includes(name)) return
        if (queuedEffects.indexOf(name)<0) queuedEffects=queuedEffects.concat([name])
        sendEffect()
    }
    function sendEffect() {
        if (closed || preparing || musicPending || effectPending || !queuedEffects.length) return
        if (Date.now()<nextPlay) {
            pendingEffect.interval=Math.max(1,nextPlay-Date.now())
            pendingEffect.restart()
            return
        }
        if (!effectLevel) { queuedEffects=[]; return }
        let name=queuedEffects[0]
        queuedEffects=queuedEffects.slice(1)
        nextPlay=Date.now()+90
        effectPending=true
        page.bridge("audio.sample.play",{asset:"assets/audio/"+name+".wav",
            volume:Math.round(levels[name]*effectLevel/100),relative:true},function(result,status) {
                recordSampleError(name,status)
                nextPlay=Date.now()+90
                effectPending=false
                sendEffect()
            })
    }
    Timer {id:pendingEffect;onTriggered:panel.sendEffect()}
    function pad(snapshot) {
        let down=snapshot.connected ? {
            left:snapshot.left||snapshot.leftShoulder,right:snapshot.right||snapshot.sprint,jump:snapshot.jump||snapshot.mute||snapshot.up,
            duck:snapshot.music||snapshot.west||snapshot.down,start:snapshot.start,exit:snapshot.select,up:snapshot.up,down:snapshot.down,
            confirm:snapshot.jump||snapshot.mute,menu:snapshot.music||snapshot.west
        } : {}
        if (down.exit && !keysDown.exit) {page.leave("runner_controller_back"); return}
        if (game.settingsOpen) {
            if ((down.start && !keysDown.start) || (down.confirm && !keysDown.confirm) || (down.menu && !keysDown.menu)) game.settingsOpen=false
            else if (down.up && !keysDown.up) settingsRow=0
            else if (down.down && !keysDown.down) settingsRow=1
            else if (down.left && !keysDown.left) changeLevel(settingsRow===0,-5)
            else if (down.right && !keysDown.right) changeLevel(settingsRow===0,5)
            keysDown=down; return
        }
        if (game.phase!=="running" && down.menu && !keysDown.menu) {
            game.settingsOpen=true; keysDown=down; return
        }
        for (let key of ["start","left","right","jump","duck"]) {
            if (!down[key] || keysDown[key]) continue
            if (key==="start" || (key==="jump" && game.phase!=="running" && !game.settingsOpen)) {
                if (game.phase==="over") game.restart()
                else game.act(game.phase==="ready"?"start":"pause")
            } else if (!game.settingsOpen && game.phase==="running") game.act(key)
        }
        keysDown=down
    }
    Component.onCompleted: {
        loadRunnerHUD()
        page.bridge("storage.get",{key:"bestMeters"},function(result) {
            if(result && typeof result.value==="number" && isFinite(result.value))
                game.best=Math.max(game.best,Math.floor(result.value))
        })
        page.bridge("storage.get",{key:"volumeLevels"},function(result) {
            let settings=result && result.value || {}
            musicLevel=level(settings.music,100)
            effectLevel=level(settings.effects,100)
            restored=true
            syncMusic()
        })
    }
    Component.onDestruction: closed=true
    Timer {
        interval:110
        repeat:true
        running:panel.restored && !panel.closed && panel.prepared<panel.sampleNames.length
        onTriggered: {
            if (panel.preparing || panel.musicPending || panel.effectPending || Date.now()<panel.nextPlay) return
            panel.nextPlay=Date.now()+90
            let name=panel.sampleNames[panel.prepared++]
            panel.preparing=true
            panel.page.bridge("audio.sample.prepare",{asset:"assets/audio/"+name+".wav"},function(result,status) {
                panel.recordSampleError(name,status)
                panel.nextPlay=Date.now()+90
                panel.preparing=false
                panel.sendEffect()
            })
        }
    }
    Runner.MuPiRunNative {
        id:game
        anchors.fill:parent
        assetsBase:panel.page.assetURL("assets/")
        host:panel
        soundEnabled:true
        onPhaseChanged: {
            if(phase==="paused" || phase==="over")panel.queuedEffects=[]
            if(panel.restored)panel.syncMusic()
        }
        onLoadErrorChanged: if(loadError && !panel.closed && panel.page.sessionToken) {
            panel.closed=true
            panel.page.bridge("audio.music.stop",{})
            panel.page.bridge("audio.sample.stop",{})
        }
        onExitRequested: function(reason) {panel.page.leave(reason)}
    }
}
