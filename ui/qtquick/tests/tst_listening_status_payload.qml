import QtQuick 2.15
import QtTest 1.2

TestCase {
    id: testCase
    name: "ListeningStatusPayload"
    visible: true
    width: 800
    height: 480
    when: windowShown

    function createApp() {
        var component=Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app=component.createObject(testCase,{width:800,height:480})
        verify(app!==null)
        return app
    }

    function test_provider_browse_items_are_serialized_as_home_items() {
        var app=createApp()
        var target={provider:"spotify",type:"spotify-album",id:"album-1",uri:"spotify:album:album-1"}
        var browseItem={
            provider:"spotify",type:"spotify-album",id:"album-1",
            provider_type:"album",provider_id:"album-1",parent_id:"artist-1",
            display_name:"Fabi Fuchs 01",name:"Fabi Fuchs 01",
            artwork:"https://example.invalid/cover.jpg",duration_ms:120000,
            playback_target:target
        }
        app.spotifyBrowseItems=[browseItem]
        app.categories=[]
        var payload=app.listeningStatusItems()
        compare(payload.length,1)
        compare(payload[0].title,"Fabi Fuchs 01")
        compare(payload[0].provider,"spotify")
        compare(payload[0].playback_target.uri,"spotify:album:album-1")
        verify(!payload[0].hasOwnProperty("provider_type"))
        verify(!payload[0].hasOwnProperty("parent_id"))
        verify(!payload[0].hasOwnProperty("display_name"))
        verify(!payload[0].hasOwnProperty("duration_ms"))
        app.destroy()
    }

    function test_duplicate_albums_and_browse_only_items_are_not_sent() {
        var app=createApp()
        var albumTarget={provider:"spotify",type:"spotify-album",uri:"spotify:album:album-1"}
        app.spotifyBrowseItems=[
            {provider:"spotify",provider_type:"album",provider_id:"album-1",
             display_name:"Album",playback_target:albumTarget},
            {provider:"spotify",provider_type:"artist",provider_id:"artist-1",
             display_name:"Artist",browse_target:{provider:"spotify",type:"artist",id:"artist-1"}}
        ]
        app.categories=[{rows:[{items:[
            {id:"album-1",title:"Album",provider:"spotify",kind:"spotify-album",playback_target:albumTarget},
            {id:"local-1",title:"Local",provider:"local-library",kind:"local-folder",
             playback_target:{provider:"local-library",type:"local-folder",id:"local-1"}}
        ]}]}]
        var payload=app.listeningStatusItems()
        compare(payload.length,2)
        compare(payload[0].playback_target.uri,"spotify:album:album-1")
        compare(payload[1].playback_target.type,"local-folder")
        app.destroy()
    }
}
