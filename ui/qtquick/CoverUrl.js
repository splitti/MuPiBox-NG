.pragma library

// Resolves media artwork paths from the API for Qt Quick Image elements.
//
// The box runtime ships no Qt SVG image plugin. The library's generic
// default cover "/mupibox-logo.svg" is meant for browsers; on the touch
// display every card retried it six times (about 25 s of requests and
// "Unsupported image format" log lines) before showing its placeholder.
// An SVG therefore counts as "no cover", so the placeholder appears at once.
function resolve(apiBase, path, nowMs) {
    var value = String(path || "")
    if (value === "")
        return ""
    if (/\.svg($|[?#])/i.test(value))
        return ""
    var url = value
    if (value.indexOf("http://") !== 0 && value.indexOf("https://") !== 0 && value.indexOf("file:") !== 0)
        url = apiBase + (value.charAt(0) === "/" ? "" : "/") + value
    return isBroken(url, nowMs) ? "" : url
}

// Covers that failed for good (see isPermanentFailure), shared by every card
// because this is a .pragma library. Home and category views recreate their
// card delegates; without this memory each new card requested the broken
// cover again. Entries expire so a repaired file shows up without a restart.
var brokenUntil = ({})
var brokenCount = 0
var brokenTtlMs = 10 * 60 * 1000

function markBroken(url, nowMs) {
    var now = nowMs === undefined ? Date.now() : nowMs
    if (brokenCount >= 500) {
        brokenUntil = ({})
        brokenCount = 0
    }
    if (brokenUntil[url] === undefined)
        brokenCount++
    brokenUntil[url] = now + brokenTtlMs
}

function isBroken(url, nowMs) {
    var until = brokenUntil[url]
    if (until === undefined)
        return false
    if ((nowMs === undefined ? Date.now() : nowMs) < until)
        return true
    delete brokenUntil[url]
    brokenCount--
    return false
}

// A failed cover is only worth retrying while the failure may be temporary
// (backend still starting, NAS waking up). A 404 or the SVG default cover,
// which the server redirects to when an embedded picture is unreadable,
// is final: retrying it only repeats requests and decode errors. QML's
// XMLHttpRequest does not follow that redirect, so its Location header
// counts as well.
function isPermanentFailure(status, contentType, location) {
    var type = String(contentType || "").toLowerCase()
    return status === 404 || status === 410
        || (status === 200 && type.indexOf("image/svg") === 0)
        || /\.svg($|[?#])/i.test(String(location || ""))
}
