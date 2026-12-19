import QtQuick
import QtTest
import ".." as Ui

// The sleep timer dialog of the real app against recorded requests.
TestCase {
    id: screen
    name: "SleepTimer"
    width: 800
    height: 480
    visible: true
    when: windowShown

    property var requests: []
    property var offer: ({actions: ["stop", "standby", "poweroff"], action: "stop"})
    property int refuse: 0
    property bool holdOffer: false

    Ui.App {
        id: app
        anchors.fill: parent
        apiCandidates: ["http://127.0.0.1:1"]
        function requestJson(method, path, payload, done, failed) {
            if (path !== "/api/parental-control/touch-sleep") return
            screen.requests.push({method: method, payload: payload, done: done})
            if (method === "GET") { if (!screen.holdOffer) done(screen.offer) }
            else if (screen.refuse) failed(screen.refuse)
            else done(screen.status(payload.minutes * 60, payload.action, payload.action === "poweroff" ? payload.minutes * 60 : 0))
        }
    }

    function status(sleep, action, poweroff) {
        return {touch_sleep_enabled: true, touch_sleep_pin_required: false, sleep_timer_remaining_seconds: sleep, sleep_timer_action: action, poweroff_timer_remaining_seconds: poweroff}
    }
    function texts(item) {
        if (!item || !item.visible) return []
        var out = item.text !== undefined && String(item.text) !== "" ? [item] : []
        for (var i = 0; i < item.children.length; i++) out = out.concat(texts(item.children[i]))
        return out
    }
    function labelled(item, text) { return texts(item).find(function(t) { return String(t.text) === text }) }
    function tap(item) { verify(item); wait(30); mouseClick(item, item.width / 2, item.height / 2); wait(30) }
    function dialog() { return findChild(app, "sleep-timer-dialog") }
    function chip() { return findChild(app, "sleep-timer-chip") }
    function posted() { return requests.filter(function(r) { return r.method === "POST" }).map(function(r) { return r.payload }) }

    function init() {
        requests = []; refuse = 0; holdOffer = false
        offer = {actions: ["stop", "standby", "poweroff"], action: "stop"}
        app.startupUIShown = true; app.backendOnline = true; app.boxLanguage = "en"
        app.parentalControlEnabled = true; app.parentalLocked = false
        app.applyTouchSleepStatus(status(0, "", 0))
        dialog().close()
    }

    function test_offeredActionIsSent() {
        offer = {actions: ["stop", "poweroff"], action: "poweroff"}
        tap(chip())
        compare(dialog().action, "poweroff")
        verify(!findChild(app, "sleep-action-standby")) // nothing can wake this box
        tap(labelled(dialog(), "30 min"))
        compare(posted(), [{minutes: 30, pin: "", action: "poweroff"}])
        verify(!dialog().opened)
        tap(chip())
        tap(findChild(app, "sleep-action-stop"))
        tap(labelled(dialog(), "45 min"))
        compare(posted()[1], {minutes: 45, pin: "", action: "stop"})
    }

    function test_nothingStartsBeforeTheBoxHasAnswered() {
        holdOffer = true
        tap(chip())
        tap(labelled(dialog(), "30 min"))
        compare(posted(), [])
        // The late answer of a closed dialog must not change a new one.
        const late = requests[0]
        dialog().close()
        holdOffer = false
        tap(chip())
        tap(findChild(app, "sleep-action-standby"))
        late.done({actions: ["stop"], action: "stop"})
        compare(dialog().action, "standby")
    }

    function test_runningTimerAndHomeAssistantPoweroffAreShown() {
        app.applyTouchSleepStatus(status(1800, "poweroff", 1801))
        compare(app.runningTimers.length, 1) // the same power-off, not two
        compare(chip().timer.action, "poweroff")
        verify(labelled(chip(), "30m"))
        app.applyTouchSleepStatus(status(3600, "stop", 600))
        compare(app.runningTimers, [{action: "poweroff", seconds: 600}, {action: "stop", seconds: 3600}])
        verify(labelled(chip(), "10m"))
        tap(chip())
        verify(labelled(dialog(), "10 min") && labelled(dialog(), "60 min"))
        app.applyTouchSleepStatus(status(0, "", 600))
        compare(chip().timer.seconds, 600)
        verify(labelled(dialog(), "Cancel shutdown"))
        tap(findChild(app, "sleep-timer-cancel"))
        compare(posted(), [{minutes: 0, pin: ""}])
    }

    function test_lockScreenOffersOnlyTheCancel() {
        const button = findChild(app, "locked-cancel-poweroff")
        app.parentalLocked = true
        verify(!button.visible)
        app.applyTouchSleepStatus(status(0, "", 1))
        verify(button.visible)
        tap(button)
        verify(dialog().opened && dialog().cancelOnly)
        verify(!labelled(dialog(), "30 min") && !labelled(dialog(), "Start"))
        refuse = 409
        tap(findChild(app, "sleep-timer-cancel"))
        verify(labelled(dialog(), "The box is already shutting down."))
        refuse = 0
        tap(findChild(app, "sleep-timer-cancel"))
        verify(!dialog().opened && !button.visible && app.parentalLocked)
    }

    // All parts must fit on the smallest supported display.
    function test_dialogFitsWithEverythingShown() {
        app.applyTouchSleepStatus(status(3600, "stop", 600))
        tap(chip())
        waitForRendering(app)
        const back = labelled(dialog(), "Back")
        verify(back)
        const bottom = back.mapToItem(app, 0, back.height).y
        verify(bottom <= app.height - 8, "bottom edge at " + bottom)
        for (const language of ["de", "en", "fr", "es", "it", "nl", "sv"]) {
            app.boxLanguage = language
            for (const action of ["stop", "standby", "poweroff"]) {
                const name = app.trUi("sleep.action_" + action)
                verify(name.indexOf("sleep.") < 0, language + " " + action)
                verify(!labelled(findChild(app, "sleep-action-" + action), name).truncated, language + ": " + name)
            }
        }
    }
}
