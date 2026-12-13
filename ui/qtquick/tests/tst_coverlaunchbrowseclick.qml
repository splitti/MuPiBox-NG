import QtQuick 2.15
import QtTest 1.2

TestCase {
    id: testCase
    name: "CoverLaunchBrowseClick"
    visible: true
    width: 800
    height: 480
    when: windowShown

    function test_real_coverflow_tap_enters_playback_handler() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null, component.errorString())
        app.spotifyBrowseStack = [{provider:"spotify",type:"artist",id:"x",title:"Test",display_mode:"coverflow"}]
        var artwork = String(Qt.resolvedUrl("../assets/mupi-install.jpg"))
        app.spotifyBrowseItems = [
            {name:"A",cover:artwork,provider_type:"album",provider_uri:"spotify:album:1"},
            {name:"B",cover:artwork,provider_type:"album",provider_uri:"spotify:album:2"},
            {name:"C",cover:artwork,provider_type:"album",provider_uri:"spotify:album:3"},
            {name:"D",cover:artwork,provider_type:"album",provider_uri:"spotify:album:4"}
        ]
        app.spotifyBrowseLoading = false
        app.backendOnline = true
        tryVerify(function() {return !!findChild(app,"browse-coverflow-touch")},1500)
        var touch = findChild(app,"browse-coverflow-touch")
        verify(touch !== null)
        // The named delegate may not be centred; select it first. The
        // second tap must reach spotifyBrowseItemTapped, never ReferenceError.
        verify(touch.visible, "actual Coverflow touch target must be visible")
        mouseClick(touch, touch.width/2, touch.height/2)
        // The click must enter the provider playback request BEFORE any
        // cosmetic animation is permitted to hide the current list.
        verify(app.spotifyPending, "Spotify command not issued from Coverflow click")
        verify(app.coverLaunchW > 0, "selected cover was not captured")
        verify(app.coverLaunchRequested, "cover launch must only be prepared for playback")
        app.cancelCoverLaunch()
        app.destroy()
    }
}
