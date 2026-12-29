import QtQuick
import QtTest
import ".."

TestCase {
    id: test
    name: "PhoneCard"
    width: 480; height: 320
    when: windowShown
    visible: true

    PhoneCard { id: card; anchors.fill: parent; headingText: "{name}"; pairingText: "Pair ({s} s)"; refusedText: "Not now" }
    SignalSpy { id: keys; target: card; signalName: "keyRequested" }

    function phone(extra) {
        var v = {connected: true, state: "playing", controls: true, name: "Phone", title: "Song", position_ms: 1000, duration_ms: 2000, pairing_seconds: 0}
        for (var k in extra) v[k] = extra[k]
        return v
    }
    function init() { card.phone = null; card.boxPlaying = false; card.dismissed = false; keys.clear() }

    function test_hidden_without_anything_to_say() {
        verify(!card.visible)
        card.phone = phone({state: "idle"})
        verify(!card.visible)
    }
    function test_keys_fit_and_only_show_when_the_phone_takes_them() {
        card.phone = phone({})
        verify(card.visible)
        waitForRendering(card)
        for (var name of ["phone-quieter", "phone-previous", "phone-toggle", "phone-next", "phone-louder", "phone-close"]) {
            var button = findChild(card, name)
            var place = button.mapToItem(card, 0, 0)
            verify(place.x >= 0 && place.x + button.width <= card.width, name + " is on the display")
        }
        mouseClick(findChild(card, "phone-toggle"))
        compare(keys.signalArguments[0][0], "play_pause")
        card.phone = phone({controls: false})
        verify(!findChild(card, "phone-toggle").visible)
        verify(findChild(card, "phone-louder").visible)
    }
    function test_put_away_until_the_phone_starts_again() {
        card.phone = phone({})
        mouseClick(findChild(card, "phone-close"))
        verify(!card.visible)
        card.phone = phone({position_ms: 1500})
        verify(!card.visible, "the next poll does not bring it back")
        card.phone = phone({state: "paused"})
        card.phone = phone({})
        verify(card.visible)
    }
    function test_the_box_player_is_not_covered() {
        card.phone = phone({})
        card.phone = phone({state: "paused"})
        verify(card.visible)
        card.boxPlaying = true
        verify(!card.visible, "a card or button started the box")
        card.boxPlaying = false
        verify(!card.visible, "and it stays away when the box stops")
        card.phone = phone({})
        verify(card.visible)
    }
    function test_pairing_and_refusal() {
        card.phone = {pairing_seconds: 42, connected: false, state: "idle"}
        compare(findChild(card, "phone-heading").text, "Pair (42 s)")
        card.phone = phone({refused: true, state: "idle"})
        verify(card.visible)
        verify(findChild(card, "phone-refused").visible)
    }
}
