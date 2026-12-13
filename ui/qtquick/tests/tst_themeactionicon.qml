import QtQuick 2.15
import QtTest 1.2
import ".."

TestCase {
    id: testRoot
    name: "ThemeActionIcon"
    when: windowShown

    Component {
        id: iconFixture
        ThemeActionIcon {
            width: 48
            height: 48
            iconKind: "play"
            ink: "#FFFFFF"
            property int paintCalls: 0
            onFallbackRequested: function(ctx,w,h,k,c) {
                paintCalls++
                compare(w,48)
                compare(h,48)
                compare(k,"play")
            }
        }
    }

    function test_packaged_png_displays_without_replacing_touch_control() {
        var icon=iconFixture.createObject(testRoot)
        verify(icon !== null)
        icon.customSource=Qt.resolvedUrl("assets/community-play.png")
        tryCompare(icon,"packagedIconReady",true,3000)
        compare(icon.iconKind,"play")
        compare(icon.enabled,false)
        compare(icon.width,48)
        icon.destroy()
    }

    function test_missing_asset_uses_safe_fallback() {
        var icon=iconFixture.createObject(testRoot)
        verify(icon !== null)
        compare(icon.enabled,false)
        compare(icon.packagedIconReady,false)
        tryVerify(function(){return icon.paintCalls > 0}, 3000)
        var count=icon.paintCalls
        icon.customSource=Qt.resolvedUrl("non-existent-community-icon.png")
        wait(100)
        compare(icon.packagedIconReady,false)
        verify(icon.paintCalls >= count)
        icon.destroy()
    }
}
