import QtQuick 2.15
import QtTest 1.2
import ".."

TestCase {
    id: testCase
    name: "CoverRetry"
    when: windowShown
    width: 120
    height: 120
    visible: true

    readonly property url validCover: Qt.resolvedUrl("../assets/mupibox-startscreen-classic.jpg")
    readonly property url missingCover: Qt.resolvedUrl("../assets/does-not-exist-cover-retry.jpg")

    RetryCoverImage {
        id: image
        width: 100
        height: 100
        asynchronous: false
        cache: false
        retryBaseDelayMs: 20
        maxRetryAttempts: 2
    }

    function cleanup() {
        image.requestedSource = ""
        image.retryAttempt = 0
        wait(30)
    }

    function test_errorRetriesWithoutDelegateRecreation() {
        image.requestedSource = missingCover
        tryCompare(image, "status", Image.Error, 2000)
        tryCompare(image, "retryAttempt", 2, 2000)
        verify(String(image.source).indexOf("mupi_retry=2") >= 0,
               "retry must change the source URL so Qt performs a new image request")
    }

    function test_validReplacementRecoversAndResetsRetryState() {
        image.requestedSource = missingCover
        tryCompare(image, "retryAttempt", 2, 2000)
        image.requestedSource = validCover
        tryCompare(image, "status", Image.Ready, 2000)
        compare(image.retryAttempt, 0)
    }
}
