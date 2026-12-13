import QtQuick 2.15
import QtTest 1.2
import "../ThemeDefs.js" as ThemeDefs

// Theme table invariants: stable ids, complete palettes, and the contrast
// floor that keeps every theme readable. Run with:
//   qmltestrunner -input ui/qtquick/tests
TestCase {
    name: "Themes"

    readonly property var expectedIds: ["modern-dark", "pulse", "arcade-8bit", "block-world", "mupi-kids", "ark-storybook", "space", "magic", "dino",
                                        "neon-arcade", "neon-grid", "neon-grid-red", "lcars", "dreamy-pastel", "kawaii-pop", "fairy-garden", "moonwalk", "web-hero", "night-guardian", "classic", "football", "ocean", "vinyl", "rainbow"]
    readonly property var colorKeys: ["bg", "status", "panel", "card", "text", "muted", "accent", "accentPressed", "accentText",
                                      "accent2", "line", "focus", "success", "warning", "error", "heading", "player",
                                      "statusEdge", "statusAccent", "playerEdge"]

    function test_ids_are_stable() {
        compare(JSON.stringify(ThemeDefs.order), JSON.stringify(expectedIds))
    }

    function test_unknown_theme_falls_back() {
        compare(ThemeDefs.resolve("unknown-theme").bg, ThemeDefs.resolve("modern-dark").bg)
        compare(ThemeDefs.resolve("").bg, ThemeDefs.resolve("modern-dark").bg)
    }

    function test_existing_themes_keep_their_palette() {
        compare(ThemeDefs.resolve("modern-dark").accent, "#F59ACA")
        compare(ThemeDefs.resolve("modern-dark").bg, "#0B0D11")
        compare(ThemeDefs.resolve("arcade-8bit").bg, "#1A1666")
        compare(ThemeDefs.resolve("arcade-8bit").accent, "#8B7DDB")
        compare(ThemeDefs.resolve("arcade-8bit").radius, 0)
        compare(ThemeDefs.resolve("arcade-8bit").pixel, true)
    }

    function test_palettes_complete() {
        for (var i = 0; i < expectedIds.length; i++) {
            var t = ThemeDefs.resolve(expectedIds[i])
            for (var k = 0; k < colorKeys.length; k++) {
                verify(/^#[0-9A-Fa-f]{6}$/.test(t[colorKeys[k]]), expectedIds[i] + "." + colorKeys[k])
            }
            verify(t.radius >= 0 && t.radius <= 2, expectedIds[i] + " radius")
            verify(t.fallback !== "", expectedIds[i] + " fallback font")
            verify(t.cardBorderStyle === "line" || t.cardBorderStyle === "alternating", expectedIds[i] + " cardBorderStyle")
            verify(["none", "soft", "deep", "glow"].indexOf(t.statusShadow) >= 0, expectedIds[i] + " statusShadow")
            if (t.statusShape !== undefined)
                verify(["floating", "icons", "storybook", "lcars"].indexOf(t.statusShape) >= 0, expectedIds[i] + " statusShape")
        }
    }

    function test_custom_status_bar_tokens() {
        var t = ThemeDefs.resolve("custom", {status_accent: "#33CCAA", status_shape: "floating", status_shadow: "glow", status_border_width: 4})
        compare(t.statusAccent, "#33CCAA")
        compare(t.statusShape, "floating")
        compare(t.statusShadow, "glow")
        compare(t.statusBorderWidth, 4)
        var icons = ThemeDefs.resolve("custom", {status_shape: "icons"})
        compare(icons.statusShape, "icons")
    }

    function test_player_style_uses_each_theme_palette() {
        for (var i = 0; i < expectedIds.length; i++) {
            var t = ThemeDefs.resolve(expectedIds[i])
            var p = ThemeDefs.playerStyle(t)
            compare(p.control, t.control || t.player)
            compare(p.controlPressed, t.controlPressed || t.line)
            compare(p.progressTrack, t.line)
            compare(p.progressFill, t.progressFill || t.accent)
            compare(p.progressThumb, t.progressThumb || t.playerEdge || t.accent)
            compare(p.queueCard, t.queueCard || t.player)
            compare(p.queueActive, t.queueActive || t.accent)
            compare(p.queueActiveText, t.queueActiveText || t.accentText)
        }
    }

    function test_contrast_floor() {
        for (var i = 0; i < expectedIds.length; i++) {
            var id = expectedIds[i]
            var t = ThemeDefs.resolve(id)
            var checks = [["text", "bg", 7], ["text", "status", 7], ["text", "card", 7], ["text", "panel", 4.5],
                          ["muted", "bg", 4.5], ["muted", "panel", 4.5], ["muted", "card", 4.5],
                          ["accentText", "accent", 4.5], ["accentText", "accentPressed", 4.5],
                          ["accent", "bg", 3], ["accent", "card", 3], ["focus", "bg", 3], ["focus", "panel", 2.9],
                          ["success", "card", 3], ["warning", "card", 3], ["error", "card", 3],
                          ["heading", "bg", 4.5], ["text", "player", 4.5], ["muted", "player", 4.5]]
            for (var c = 0; c < checks.length; c++) {
                var ratio = ThemeDefs.contrast(t[checks[c][0]], t[checks[c][1]])
                verify(ratio >= checks[c][2], id + ": " + checks[c][0] + "/" + checks[c][1] + " " + ratio.toFixed(2))
            }
        }
    }
}