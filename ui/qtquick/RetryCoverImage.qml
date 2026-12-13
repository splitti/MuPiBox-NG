import QtQuick 2.15
import "CoverUrl.js" as CoverUrl

// Image wrapper for media artwork that may be requested during early boot
// while the local API, a USB/NAS mount or the network is still settling.
// QtQuick Image keeps an Error state for an unchanged URL; previously the
// card only retried when its delegate was destroyed/recreated by a tap.
// This wrapper retries automatically with a URL variant and bounded backoff.
Image {
    id: image

    property url requestedSource: ""
    // Optional local/theme-specific fallback. Empty keeps the established
    // generic placeholder behavior in the caller.
    property url fallbackSource: ""
    property bool fallbackActive: false
    property int retryAttempt: 0
    property int maxRetryAttempts: 6
    property int retryBaseDelayMs: 900
    // Set when the server answered 404 or with the SVG default cover.
    property bool failedPermanently: false

    function retryUrl(raw, attempt) {
        var value = String(raw || "")
        if (value === "" || attempt <= 0)
            return value

        // A fragment changes the QUrl identity used by Qt's image cache
        // but is never sent as part of an HTTP request and does not alter a
        // local filesystem path. This is important for signed/CDN artwork
        // URLs where adding an arbitrary query parameter could invalidate
        // the original URL.
        return value + (value.indexOf("#") >= 0 ? "&" : "#") + "mupi_retry=" + attempt
    }

    source: {
        var requested = String(requestedSource || "")
        var fallback = String(fallbackSource || "")
        if (fallbackActive || requested === "")
            return fallback
        return retryUrl(requestedSource, retryAttempt)
    }

    onRequestedSourceChanged: {
        retryTimer.stop()
        retryAttempt = 0
        fallbackActive = false
        failedPermanently = false
    }

    onStatusChanged: {
        if (status === Image.Ready) {
            // Keep the successful retry URL active. Resetting retryAttempt
            // here would switch source back to the original URL and could
            // immediately resurrect Qt's cached Error for that URL.
            retryTimer.stop()
        } else if (status === Image.Error && !fallbackActive && String(requestedSource) !== "") {
            if (failedPermanently) {
                if (String(fallbackSource) !== "")
                    fallbackActive = true
            } else if (retryAttempt === 0 && /^https?:/i.test(String(requestedSource))) {
                // Ask once whether the failure is final before retrying.
                probeFailure()
            } else if (retryAttempt < maxRetryAttempts) {
                retryTimer.restart()
            } else if (String(fallbackSource) !== "") {
                // Only switch after all real-cover retries were exhausted.
                // Empty requested sources use the fallback immediately via
                // the source binding above.
                retryTimer.stop()
                fallbackActive = true
            }
        }
    }

    function probeFailure() {
        var url = String(requestedSource)
        var xhr = new XMLHttpRequest()
        xhr.onreadystatechange = function() {
            if (xhr.readyState !== XMLHttpRequest.DONE || String(image.requestedSource) !== url)
                return
            if (CoverUrl.isPermanentFailure(xhr.status, xhr.getResponseHeader("Content-Type"),
                                            xhr.getResponseHeader("Location"))) {
                retryTimer.stop()
                image.failedPermanently = true
                CoverUrl.markBroken(url)
                if (String(image.fallbackSource) !== "")
                    image.fallbackActive = true
            } else if (image.status === Image.Error && !image.fallbackActive) {
                retryTimer.restart()
            }
        }
        xhr.open("GET", url)
        xhr.send()
    }

    Timer {
        id: retryTimer
        repeat: false
        interval: Math.min(8000, image.retryBaseDelayMs * Math.pow(1.7, image.retryAttempt))
        onTriggered: {
            if (image.status === Image.Error && !image.fallbackActive && !image.failedPermanently
                    && image.retryAttempt < image.maxRetryAttempts)
                image.retryAttempt += 1
        }
    }
}