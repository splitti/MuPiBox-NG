import QtQuick 2.15
import QtTest 1.2
import ".."

TestCase {
    name: "CommunityThemeDecor"

    Component {
        id: fixture
        CommunityThemeDecor {
            width: 800
            height: 480
            assetPrefix: "http://127.0.0.1:8090/api/themes/community.test/assets/"
            decorations: [
                {"type": "ellipse", "x": 45, "y": 30, "width": 100, "height": 100, "color": "#88CCEE", "opacity": 0.25},
                {"type": "rect", "x": 120, "y": 150, "width": 230, "height": 8, "color": "#EECC88", "opacity": 0.5, "rotation": -4}
            ]
        }
    }

    function test_geometry_and_noninteractive_layers() {
        var obj = fixture.createObject(null)
        verify(obj !== null)
        compare(obj.enabled, false)
        compare(obj.width, 800)
        compare(obj.decorations.length, 2)
        compare(obj.children.length, 3)
        var first = null, second = null
        for (var i = 0; i < obj.children.length; i++) {
            if (obj.children[i].x === 45) first = obj.children[i]
            if (obj.children[i].x === 120) second = obj.children[i]
        }
        verify(first !== null && second !== null)
        compare(first.x, 45)
        compare(first.opacity, 0.25)
        compare(second.width, 230)
        compare(second.rotation, -4)
        obj.destroy()
    }
}
