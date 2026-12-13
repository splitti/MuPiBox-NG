import QtQuick 2.15
import QtTest 1.2
import "../CoverLaunch.js" as CoverLaunch

TestCase {
    name: "CoverLaunch"

    function test_direct_play_and_browse_do_not_confuse_each_other() {
        verify(CoverLaunch.homeIsPlayable({playback_target:{provider:"spotify",type:"track"}}))
        verify(CoverLaunch.homeIsPlayable({resume_target:{id:"x"}}))
        verify(CoverLaunch.homeIsPlayable({command:{action:"radio"}}))
        verify(CoverLaunch.homeIsPlayable({spotify_play_uri:"spotify:album:1"}))
        verify(!CoverLaunch.homeIsPlayable({browse_target:{provider:"spotify",type:"artist"}}))
        verify(!CoverLaunch.homeIsPlayable({spotify_browse:{provider_type:"artist"}}))
        verify(!CoverLaunch.homeIsPlayable({command:{action:"volume"}}))
        verify(!CoverLaunch.homeIsPlayable({kind:"games-app"}))
        verify(!CoverLaunch.homeIsPlayable(null))
    }

    function test_nested_browse_play_selection() {
        verify(CoverLaunch.browseIsPlayable({provider_type:"track",provider_uri:"spotify:track:1"}))
        verify(CoverLaunch.browseIsPlayable({provider_type:"audible-book",provider_id:"asin"}))
        verify(CoverLaunch.browseIsPlayable({provider_type:"podcast-episode",provider_id:"ep"}))
        verify(CoverLaunch.browseIsPlayable({provider_type:"local-folder",command:{action:"folder"}}))
        verify(CoverLaunch.browseIsPlayable({playback_target:{type:"episode"}}))
        verify(!CoverLaunch.browseIsPlayable({provider_type:"artist",provider_id:"a"}))
        verify(!CoverLaunch.browseIsPlayable({provider_type:"show",provider_id:"s"}))
        verify(!CoverLaunch.browseIsPlayable({provider_type:"nas-folder",provider_id:"folder"}))
        verify(!CoverLaunch.browseIsPlayable({external_provider:"jellyfin",provider_id:"f",capabilities:{can_browse:true}}))
        verify(!CoverLaunch.browseIsPlayable({browse_target:{type:"folder"}}))
        verify(!CoverLaunch.browseIsPlayable(null))
    }

    function test_destination_must_have_fresh_decoded_artwork() {
        // Exact sequence observed in the submitted screencast: old cover,
        // incoming new episode, delayed Player metadata/decoder update.
        var oldCover = "file:///media/old-gold.png"
        var selected = "file:///media/new-raven.png"
        verify(!CoverLaunch.playerArtworkReady(oldCover, oldCover, selected, true),
               "old Player artwork must remain covered")
        verify(!CoverLaunch.playerArtworkReady(selected, oldCover, selected, false),
               "a not-yet-decoded new image must not be revealed")
        verify(CoverLaunch.playerArtworkReady(selected, oldCover, selected, true))
        verify(CoverLaunch.playerArtworkReady("file:///media/episode.png", oldCover, selected, true),
               "an episode can legitimately have its own different artwork")
        verify(!CoverLaunch.playerArtworkReady("", oldCover, selected, true))
        verify(CoverLaunch.playerArtworkReady(oldCover, oldCover, oldCover, true),
               "replaying identical artwork must not hold the handoff forever")
    }

    function test_cover_rectangle_validation_and_screen_width_zoom() {
        verify(CoverLaunch.usableRectangle(22,55,132,180))
        verify(CoverLaunch.usableRectangle(-18,-9,52,52))
        verify(!CoverLaunch.usableRectangle(10,0,0,100))
        verify(!CoverLaunch.usableRectangle(10,0,NaN,100))
        verify(!CoverLaunch.usableRectangle(10,0,100,Infinity))
        verify(Math.abs(CoverLaunch.zoomSide(800) - 849.76) < 0.001)
        verify(CoverLaunch.zoomSide(800) > 800, "cover should zoom beyond display width")
        verify(Math.abs(CoverLaunch.zoomSide(480)-509.856) < 0.001)
    }
}
