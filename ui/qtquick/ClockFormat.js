.pragma library
// Display clock only. Playback times and spoken time remain unchanged.
function formatClock(date, format) {
    var hours = date.getHours()
    var minutes = String(date.getMinutes())
    if (minutes.length < 2) minutes = "0" + minutes
    if (format === "12h") {
        var hour12 = hours % 12 || 12
        return hour12 + ":" + minutes + (hours < 12 ? " AM" : " PM")
    }
    return (hours < 10 ? "0" : "") + hours + ":" + minutes
}
