import QtQuick 2.15
import QtTest 1.2

TestCase {
    id: testCase
    name: "CoverLaunchIntegration"
    visible: true
    width: 800
    height: 480
    when: windowShown

    Rectangle {
        id: selectedCover
        x: 104; y: 152
        width: 140; height: 112
        color: "steelblue"
    }

    function test_old_player_art_remains_covered_until_new_art_is_decoded() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null)
        var flying = findChild(app, "cover-launch-flying")
        var artwork = findChild(app, "cover-launch-artwork")
        var layer = findChild(app, "cover-launch-layer")
        verify(flying !== null && artwork !== null && layer !== null)
        var oldCover = String(Qt.resolvedUrl("../assets/mupibox-startscreen-moonwalk.jpg"))
        var chosenCover = String(Qt.resolvedUrl("../assets/mupi-install.jpg"))
        var actualNewCover = String(Qt.resolvedUrl("../assets/mupibox-startscreen-fairy-garden.jpg"))
        var oldPlayerState = {state:"playing", queue:[{id:"old",title:"Old"}],
                              cover:oldCover, index:0, position:0, duration:100,
                              volume:15, max_volume:60}
        app.playerState = oldPlayerState
        app.activeSource = "local"
        app.prepareCoverLaunch(selectedCover, chosenCover)
        verify(app.coverLaunchRequested)
        compare(app.coverLaunchPreviousCover, oldCover.toString())
        app.playerView = true
        tryVerify(function() {return app.coverLaunchActive}, 1000)
        tryVerify(function() {return !app.coverLaunchActive}, 1500)
        verify(app.coverHandoffVisible, "new cover must mask the previous song")
        verify(layer.visible && flying.opacity > 0.99,
               "same already-loaded image must mask previous Player artwork")
        compare(artwork.status, Image.Ready)
        // With the previous implementation, ending the flight made old
        // artwork visible here until the next Player state update.
        compare(app.currentCoverUrl(), oldCover.toString())
        // The new metadata arrives asynchronously, like on the real Pi.
        app.playerState = {state:"playing",queue:[{id:"new",title:"New"}],
                           cover:actualNewCover, index:0, position:0,
                           duration:100, volume:15,max_volume:60}
        tryVerify(function() {return !app.coverHandoffVisible}, 2200)
        tryVerify(function() {return !layer.visible}, 1100)
        verify(app.playerView && app.playerLayerShown)
        app.destroy()
    }

    function test_replay_with_unchanged_player_art_releases_handoff_mask() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null)
        var layer = findChild(app, "cover-launch-layer")
        // Track artwork stays identical (same album replayed), while the
        // card artwork URL differs: playerArtworkReady() never becomes true.
        var trackCover = String(Qt.resolvedUrl("../assets/mupibox-startscreen-moonwalk.jpg"))
        var cardCover = String(Qt.resolvedUrl("../assets/mupi-install.jpg"))
        app.playerState = {state:"playing", queue:[{id:"song",title:"Song"}],
                           cover:trackCover, index:0, position:0, duration:100,
                           volume:15, max_volume:60}
        app.activeSource = "local"
        app.prepareCoverLaunch(selectedCover, cardCover)
        app.playerView = true
        tryVerify(function() {return app.coverHandoffVisible}, 2000)
        // Bounded: mask and its poll timer must be released.
        tryVerify(function() {return !app.coverHandoffVisible}, app.coverHandoffMaxMs + 1000)
        tryVerify(function() {return !layer.visible}, 1100)
        compare(app.coverLaunchImage, "")
        verify(app.playerLayerShown)
        app.destroy()
    }

    function test_disabled_cover_zoom_opens_player_without_animation_or_image_decode() {
        var component=Qt.createComponent("../App.qml")
        compare(component.status,Component.Ready,component.errorString())
        var app=component.createObject(testCase,{width:800,height:480})
        verify(app!==null)
        var layer=findChild(app,"cover-launch-layer")
        var artwork=findChild(app,"cover-launch-artwork")
        verify(layer!==null && artwork!==null)
        app.coverLaunchEnabled=false
        var selectedArtwork=String(Qt.resolvedUrl("../assets/mupi-install.jpg"))
        app.prepareCoverLaunch(selectedCover,selectedArtwork)
        verify(!app.coverLaunchRequested)
        verify(!app.coverLaunchActive)
        compare(app.coverLaunchImage,"")
        compare(artwork.status,Image.Null)
        app.playerState={state:"playing",queue:[{id:"song",title:"Song"}],
                         index:0,position:0,duration:12,volume:15,max_volume:60}
        app.activeSource="local"
        app.playerView=true
        tryVerify(function(){return app.playerLayerShown},1000)
        verify(app.coverLaunchReveal)
        verify(!layer.visible)
        app.destroy()
    }

    function test_switching_off_during_zoom_unblocks_player_and_clears_image() {
        var component=Qt.createComponent("../App.qml")
        compare(component.status,Component.Ready,component.errorString())
        var app=component.createObject(testCase,{width:800,height:480})
        verify(app!==null)
        var cover=String(Qt.resolvedUrl("../assets/mupi-install.jpg"))
        app.prepareCoverLaunch(selectedCover,cover)
        verify(app.coverLaunchRequested)
        app.playerState={state:"playing",queue:[{id:"song",title:"Song"}],
                         index:0,position:0,duration:12,volume:15,max_volume:60}
        app.activeSource="local"
        app.playerView=true
        tryVerify(function(){return app.coverLaunchActive},1000)
        app.coverLaunchEnabled=false
        verify(!app.coverLaunchActive)
        verify(!app.coverLaunchRequested)
        verify(!app.coverHandoffVisible)
        verify(!app.coverHandoffFading)
        verify(app.coverLaunchReveal)
        compare(app.coverLaunchImage,"")
        verify(!findChild(app,"cover-launch-layer").visible)
        verify(app.playerLayerShown)
        app.destroy()
    }

    function test_missing_artwork_skips_animation_but_does_not_block_player() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null)
        var flying = findChild(app, "cover-launch-flying")
        var artwork = findChild(app, "cover-launch-artwork")
        verify(flying !== null && artwork !== null)
        app.prepareCoverLaunch(selectedCover, "file:///nonexistent/mupibox-no-art.png")
        verify(app.coverLaunchRequested)
        app.playerState = {state:"playing", queue:[{id:"song"}],index:0,
                           position:0,duration:10,volume:15,max_volume:60}
        app.activeSource = "local"
        app.playerView = true
        tryVerify(function() {return !app.coverLaunchRequested}, 1800)
        verify(!app.coverLaunchActive)
        verify(!app.coverHandoffVisible)
        verify(!app.coverHandoffFading)
        verify(app.coverLaunchReveal, "missing art must never hide Player")
        verify(!findChild(app, "cover-launch-layer").visible)
        app.destroy()
    }

    function test_morph_finishes_at_player_cover_and_reveals_controls() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null, component.errorString())
        var flying = findChild(app, "cover-launch-flying")
        var player = findChild(app, "player-view-layer")
        var artwork = findChild(app, "cover-launch-artwork")
        var layer = findChild(app, "cover-launch-layer")
        verify(artwork !== null && layer !== null, "single loaded cover is required")
        verify(flying !== null, "flying overlay missing")
        verify(player !== null, "player shell missing")
        // Playback rejection must never leave the Player hidden.
        app.prepareCoverLaunch(selectedCover, "")
        verify(!app.coverLaunchRequested, "no artwork means no cosmetic animation")
        var selectedArtwork = String(Qt.resolvedUrl("../assets/mupi-install.jpg"))
        app.prepareCoverLaunch(selectedCover, selectedArtwork)
        verify(app.coverLaunchRequested)
        verify(!app.coverLaunchReveal)
        app.cancelCoverLaunch()
        verify(!app.coverLaunchRequested)
        verify(!app.coverLaunchActive)
        verify(app.coverLaunchReveal)
        // A subsequent valid selection must still animate normally.
        app.prepareCoverLaunch(selectedCover, selectedArtwork)
        // Simulate successful playback without a real provider/backend.
        app.playerState = {state: "playing", queue: [{id:"song", title:"Song"}],
                           index: 0, position: 0, duration: 180, volume: 15, max_volume: 60}
        app.activeSource = "local"
        app.playerView = true
        tryVerify(function() {return app.coverLaunchActive}, 1000)
        verify(app.playerLayerShown)
        wait(370)
        verify(app.coverLaunchReveal, "player controls should fade in on zoom out")
        verify(flying.width > app.width,
               "cover must zoom beyond display width before shrinking into Player")
        wait(560)
        verify(!app.coverLaunchActive, "animation must release overlay")
        verify(!app.coverLaunchRequested, "no stale pending selection")
        // The active Player in this test has not delivered cover metadata
        // yet. The selected artwork must continue to conceal stale Player
        // content instead of leaving the placeholder colour exposed.
        verify(app.coverHandoffVisible, "selected artwork should remain in Player")
        verify(layer.visible && flying.opacity > 0.99,
               "same loaded cover must be opaque throughout landing")
        compare(artwork.status, Image.Ready)
        verify(app.coverLaunchReveal, "controls must remain visible")
        compare(Math.round(player.opacity), 1)
        app.cancelCoverLaunch()
        verify(!app.coverHandoffVisible)
        verify(!layer.visible)
        app.destroy()
    }
}
