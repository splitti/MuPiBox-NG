import QtQuick
import QtTest
import ".." as Ui
import "../ThemeDefs.js" as ThemeDefs
import "../UiStrings.js" as UiStrings
// A message that tells people what to do must be readable to its end, in every
// language and with the wide fonts of some themes.
TestCase {
    id: screen
    name: "StatusToast"
    width: 800
    height: 480
    visible: true
    when: windowShown
    Ui.App {
        id: app
        anchors.fill: parent
        apiCandidates: ["http://127.0.0.1:1"]
    }
    function test_wholeMessageIsVisible_data() {
        const rows = []
        for (const theme of Object.keys(ThemeDefs.themes))
            for (const language of ["de", "en", "fr", "es", "it", "nl", "sv"])
                for (const key of ["playback.autoplay_refused", "playback.title_outdated"])
                    rows.push({tag: theme + " " + language + " " + key, theme: theme, text: UiStrings.text(language, key)})
        return rows
    }
    function test_wholeMessageIsVisible(data) {
        app.themeName = data.theme
        tryVerify(() => app.uiFont === app.themeDef.font || app.uiFont.indexOf(app.themeDef.font) >= 0 || app.themeDef.font.indexOf(app.uiFont) >= 0, 2000, app.uiFont)
        app.showMessage(data.text, 10000)
        const toast = findChild(app, "global-status-toast"), label = findChild(app, "global-status-toast-text")
        compare(label.text, data.text)
        verify(!label.truncated, label.lineCount + " lines")
        verify(label.contentHeight <= label.height && label.contentWidth <= label.width)
        verify(toast.mapToItem(app, 0, 0).y >= 0)
    }
    function test_shortMessageKeepsItsSize() {
        app.themeName = "modern-dark"
        app.showMessage("Wiedergabe gestartet.")
        compare(findChild(app, "global-status-toast").height, 42)
    }
}
