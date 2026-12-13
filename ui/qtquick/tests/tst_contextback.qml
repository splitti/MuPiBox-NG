import QtQuick
import QtTest 1.2
import "../ThemeDefs.js" as Themes

TestCase {
    id: testCase
    name: "ContextBack"
    width: 800
    height: 480
    visible: true
    when: windowShown

    function test_flat_header_data() {
        var cases = []
        for (var i = 0; i < Themes.order.length; i++) {
            var theme = Themes.order[i]
            cases.push({tag: theme + "-games", theme: theme, player: false})
            cases.push({tag: theme + "-player", theme: theme, player: true})
        }
        return cases
    }

    function test_flat_header(data) {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480, themeName: data.theme, apiCandidates: ["http://127.0.0.1:1"]})
        verify(app !== null)
        if (data.player) {
            app.playerState = {queue: [{title: "Test", provider: "local-library"}], index: 0, state: "paused", duration: 100, position: 0, volume: 35}
            app.playerView = true
            compare(app.contextBarActive(), "player")
        } else {
            app.gamesView = true
            app.gamesScreen = "plugins"
        }
        var back = findChild(app, "context-back-button")
        var arrow = findChild(app, "context-back-arrow")
        verify(back !== null && arrow !== null)
        tryVerify(function() { return back.visible && arrow.visible })
        compare(back.color, Qt.rgba(0, 0, 0, 0))
        compare(back.border.width, 0)
        compare(arrow.ink, app.statusTextColor)
        verify(back.width > arrow.width && back.height > arrow.height)
        mousePress(back, back.width / 2, back.height / 2)
        compare(arrow.opacity, 0.65)
        mouseRelease(back, back.width / 2, back.height / 2)
        if (data.player) compare(app.playerView, false)
        else compare(app.gamesScreen, "menu")
        compare(arrow.opacity, 1)
        app.destroy()
    }

    function test_explicit_community_style() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {
            width: 800, height: 480,
            themeName: "community.test",
            communityThemeID: "community.test",
            apiCandidates: ["http://127.0.0.1:1"],
            communityThemeVisuals: {"status.bar": {"borderWidth": 0}, "navigation.back": {"opacity": 0.5, "borderWidth": 2}}
        })
        verify(app !== null)
        app.gamesView = true
        var back = findChild(app, "context-back-button")
        verify(back !== null)
        tryVerify(function() { return back.visible })
        verify(Math.abs(back.color.a - 0.05) < 0.01)
        compare(back.border.width, 2)
        app.communityThemeVisuals = ({"status.bar": {"borderWidth": 3}, "navigation.back": {"opacity": 0.5, "borderWidth": 2}})
        verify(back.framedHeader)
        compare(back.color, Qt.rgba(0, 0, 0, 0))
        compare(back.border.width, 0)
        app.communityThemeVisuals = ({})
        compare(back.color, Qt.rgba(0, 0, 0, 0))
        compare(back.border.width, 0)
        app.destroy()
    }

}
