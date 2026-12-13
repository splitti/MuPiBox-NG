import QtQuick
import QtTest
import ".." as UI
import "../UiStrings.js" as Strings

TestCase {
    name: "Localization"
    Item {
        width: 800
        height: 480
        UI.App {
            id: app
            apiCandidates: ["http://127.0.0.1:9"]
            visible: false
        }
        UI.ProfileSwitcher { id: profiles }
        UI.Tonstudio { id: studio; visible: false; apiBase: "http://127.0.0.1:9" }
    }
    function test_catalog() {
        var languages = ["de","en","fr","es","it","nl","sv"]
        for (var key in Strings.strings) {
            for (var i=0; i<languages.length; ++i) {
                var lang = languages[i]
                verify(typeof Strings.strings[key][lang] === "string" && Strings.strings[key][lang].trim().length>0, key + "/" + lang)
            }
        }
        compare(Strings.text("en-GB","player.paused"),"Paused")
        compare(Strings.text("fr","player.paused"),"En pause")
        compare(Strings.text("xx","player.paused"),"Paused")
    }
    function test_real_player() {
        app.activeSource = "local"
        app.playerState = {state:"paused",index:0,queue:[{title:"Demo track"}],folder:"Demo album"}
        app.boxLanguage="en"
        compare(app.currentDisplayStatusLine(),"1 / 1 · Paused")
        app.boxLanguage="sv"
        compare(app.currentDisplayStatusLine(),"1 / 1 · Pausad")
        app.boxLanguage="de"
        compare(app.currentDisplayStatusLine(),"1 / 1 · Pausiert")
    }
    function test_context_titles() {
        app.activeSource = "local"
        app.playerState = {state:"paused",index:0,queue:[{title:"Demo track"}],folder:"Demo album"}
        app.playerView = true
        app.playerQueueViewOpen = true
        var langs=["de","en","fr","es","it","nl","sv"]
        var titles=["Titelliste","Track list","Liste des pistes","Lista de pistas","Elenco brani","Tracklijst","Spårlista"]
        for (var i=0;i<langs.length;i++) {
            app.boxLanguage=langs[i]
            compare(app.contextBarTitle(),titles[i])
        }
        app.playerQueueViewOpen=false
        app.playerView=false
        app.tonstudioView=true
        app.boxLanguage="en"
        compare(app.contextBarTitle(),"Recording studio")
        app.tonstudioView=false
    }
    function test_profile_and_studio() {
        profiles.language="fr"
        compare(profiles.trUi("profile.enter_pin"),"Saisir le code PIN")
        studio.language="es"
        compare(studio.trUi("studio.microphone"),"Micrófono")
    }
}
