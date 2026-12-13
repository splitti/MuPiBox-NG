import QtQuick
import QtTest
import ".." as Ui

TestCase {
    id: test
    name: "PlayerCoverMask"
    width: 800
    height: 480
    visible: true
    when: windowShown

    Ui.App {
        id: app
        anchors.fill: parent
    }

    function findNamed(item, name) {
        if (item.objectName === name) return item
        for (var child of item.children || []) {
            var result = findNamed(child, name)
            if (result) return result
        }
        return null
    }

    function test_themeContour_data() {
        return [
            { tag: "uniform-radius", corners: [30, 30, 30, 30] },
            { tag: "asymmetric-radius", corners: [5, 40, 24, 0] },
            { tag: "square", corners: [0, 0, 0, 0] }
        ]
    }

    function test_themeContour(data) {
        app.communityThemeID = app.themeName
        app.communityThemeVisuals = ({
            "player.cover": {
                topLeft: data.corners[0], topRight: data.corners[1],
                bottomRight: data.corners[2], bottomLeft: data.corners[3],
                borderWidth: 2, borderColor: "#ee88cc"
            }
        })
        app.playerView = true
        var frame = findNamed(app, "player-cover-box")
        var mask = findNamed(app, "player-cover-alpha-mask")
        var loader = findNamed(app, "player-cover-corner-mask")
        verify(frame && mask && loader)
        compare(frame.frameBorderWidth, 2)
        compare(frame.topLeftRadius, data.corners[0])
        compare(frame.topRightRadius, data.corners[1])
        compare(frame.bottomRightRadius, data.corners[2])
        compare(frame.bottomLeftRadius, data.corners[3])
        compare(mask.topLeftRadius, Math.max(0, data.corners[0] - frame.coverInset))
        compare(mask.topRightRadius, Math.max(0, data.corners[1] - frame.coverInset))
        compare(mask.bottomRightRadius, Math.max(0, data.corners[2] - frame.coverInset))
        compare(mask.bottomLeftRadius, Math.max(0, data.corners[3] - frame.coverInset))
        compare(loader.active, frame.roundedMaskSupported && frame.maxCornerRadius > frame.coverInset)
        if (!frame.roundedMaskSupported)
            verify(frame.coverInset >= Math.ceil(frame.maxCornerRadius * (1 - Math.SQRT1_2)))
        app.playerQueueViewOpen = true
        compare(loader.active, false)
        app.playerQueueViewOpen = false
        app.playerView = false
        compare(loader.active, false)
    }
}
