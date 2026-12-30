import QtQuick
import QtTest
import ".." as Ui
import "../ThemeDefs.js" as Themes

TestCase {
    name: "ThemeVariants"
    width: 800
    height: 480
    visible: true
    when: windowShown

    Ui.App {
        id: app
        anchors.fill: parent
        apiCandidates: ["http://127.0.0.1:1"]
    }

    function test_clockBoundaries() {
        const night = {from:"18:00", until:"07:00", duringQuietTime:true}
        for (const [minute, expected] of [[359,true],[419,true],[420,false],
                                          [1079,false],[1080,true],[1439,true],[0,true]]) {
            compare(Themes.isNight(night,minute,false), expected)
        }
        compare(Themes.isNight(night,720,true),true)
        const afternoon = {from:"12:00", until:"14:00"}
        compare(Themes.isNight(afternoon,719,true),false)
        compare(Themes.isNight(afternoon,720,false),true)
        compare(Themes.isNight(afternoon,840,false),false)
    }

    function test_bothLayoutsAndThemeSwitch() {
        app.themeName = "classic.test"
        app.communityThemeID = app.themeName
        app.communityThemeTokens = {bg:"#AABBCC"}
        app.communityNight = {from:"18:00", until:"07:00", duringQuietTime:true,
                              tokens:{bg:"#112233"}, assets:{}}
        for (const classic of [true,false]) {
            app.classicHome = classic
            app.localMinute = 660
            app.parentalControlEnabled = true
            app.parentalQuietTime = false
            compare(app.themeDef.bg,"#AABBCC")
            app.parentalQuietTime = true
            compare(app.themeDef.bg,"#112233")
            app.parentalQuietTime = false
            compare(app.themeDef.bg,"#AABBCC")
            app.localMinute = 1110
            compare(app.themeDef.bg,"#112233")
        }
        app.themeNightOverrides = {"classic.test":{mode:"day",from:"20:00",until:"08:00",duringQuietTime:true}}
        compare(app.nightThemeActive,false)
        app.themeNightOverrides = {"classic.test":{mode:"night",from:"20:00",until:"08:00",duringQuietTime:false}}
        compare(app.nightThemeActive,true)
        app.themeNightOverrides = {"classic.test":{mode:"auto",from:"20:00",until:"08:00",duringQuietTime:false}}
        app.localMinute = 1110
        compare(app.nightThemeActive,false)
        app.localMinute = 1200
        compare(app.nightThemeActive,true)
        app.themeName = "ocean"
        app.loadCommunityTheme("ocean")
        compare(app.nightThemeActive,false)
        compare(app.themeDef.bg,Themes.resolve("ocean",{}).bg)
    }
    function test_independentDayAndNightThemes() {
        app.configuredThemeName = ""
        app.themeNightOverrides = {"classic.test":{mode:"auto",from:"20:00",until:"08:00",duringQuietTime:true,day_theme:"ark-storybook",night_theme:"modern-dark"}}
        app.localMinute = 720
        app.parentalQuietTime = false
        app.parentalControlEnabled = true
        app.configuredThemeName = "classic.test"
        compare(app.themeName,"ark-storybook")
        app.localMinute = 1200
        compare(app.themeName,"modern-dark")
        app.localMinute = 480
        compare(app.themeName,"ark-storybook")
        app.parentalQuietTime = true
        compare(app.themeName,"modern-dark")
        app.parentalQuietTime = false
        compare(app.themeName,"ark-storybook")
        app.themeNightOverrides = {"classic.test":{mode:"night",from:"20:00",until:"08:00",day_theme:"ark-storybook",night_theme:"ocean"}}
        compare(app.themeName,"ocean")
        app.themeNightOverrides = {}
        compare(app.themeName,"classic.test")
        app.configuredThemeName = ""
    }

    function test_everyThemeCanHaveANightTheme() {
        app.configuredThemeName = ""
        app.communityThemeID = ""
        app.communityNight = null
        app.parentalControlEnabled = true
        app.parentalQuietTime = false
        const rule = {mode:"auto",from:"20:00",until:"08:00",duringQuietTime:true,night_theme:"ocean"}
        app.themeNightOverrides = {"community.castle":rule, "builtin.dino":rule}
        for (const id of ["community.castle","dino"]) {
            app.localMinute = 720
            app.configuredThemeName = id
            compare(app.themeName,id)
            app.localMinute = 1200
            compare(app.themeName,"ocean")
            app.parentalQuietTime = true
            app.localMinute = 720
            compare(app.themeName,"ocean")
            app.parentalQuietTime = false
            compare(app.themeName,id)
        }
        app.configuredThemeName = ""
        app.themeNightOverrides = {}
    }

    function test_pairedThemeAsNightThemeShowsItsNightVariant() {
        app.configuredThemeName = ""
        app.parentalQuietTime = false
        const rule = {mode:"auto",from:"20:00",until:"08:00",duringQuietTime:false,night_theme:"classic.pair"}
        app.themeNightOverrides = {"community.castle":rule, "community.second":Object.assign({},rule,{day_theme:"classic.pair",night_theme:"ocean"})}
        app.localMinute = 1200
        app.configuredThemeName = "community.castle"
        compare(app.themeName,"classic.pair")
        app.communityThemeID = "classic.pair"
        app.communityThemeTokens = {bg:"#AABBCC"}
        // The own times of the pair say "day" at 20:00; the choice decides.
        app.communityNight = {from:"22:00",until:"06:00",tokens:{bg:"#112233"},assets:{}}
        compare(app.themeDef.bg,"#112233")
        app.localMinute = 720
        app.configuredThemeName = "community.second"
        compare(app.themeName,"classic.pair")
        app.communityThemeID = "classic.pair"
        compare(app.themeDef.bg,"#AABBCC")
        app.configuredThemeName = ""
        app.themeNightOverrides = {}
    }
}
