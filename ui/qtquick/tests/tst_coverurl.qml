import QtQuick 2.15
import QtTest 1.2
import "../CoverUrl.js" as CoverUrl

// The touch runtime cannot decode SVG; the library default cover must not
// be requested at all, real artwork must resolve unchanged.
TestCase {
    name: "CoverUrl"

    function test_svgDefaultCoverMeansNoCover() {
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "/mupibox-logo.svg"), "")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "/icons/x.SVG?v=2"), "")
    }

    function test_apiPathsAndAbsoluteUrls() {
        compare(CoverUrl.resolve("http://127.0.0.1:8090", ""), "")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", undefined), "")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "/api/cover/abc.jpg"), "http://127.0.0.1:8090/api/cover/abc.jpg")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "games-cover.png"), "http://127.0.0.1:8090/games-cover.png")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "https://i.scdn.co/image/ab67"), "https://i.scdn.co/image/ab67")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "file:///srv/a.png"), "file:///srv/a.png")
    }

    function test_permanentFailures() {
        verify(CoverUrl.isPermanentFailure(404, "text/plain"))
        verify(CoverUrl.isPermanentFailure(200, "image/svg+xml"))
        verify(!CoverUrl.isPermanentFailure(503, "text/plain"), "backend still busy: retry")
        verify(!CoverUrl.isPermanentFailure(0, ""), "network not up yet: retry")
        verify(!CoverUrl.isPermanentFailure(200, "image/jpeg"), "a real image that failed to load may be retried")
        // What QML's XMLHttpRequest reports for the server's redirect to the
        // default cover (measured against the backend).
        verify(CoverUrl.isPermanentFailure(200, "text/html; charset=utf-8", "/mupibox-logo.svg"))
        verify(!CoverUrl.isPermanentFailure(302, "text/html", "/api/cover/next.jpg"))
    }

    function test_brokenCoversAreRememberedAndExpire() {
        var url = "http://127.0.0.1:8090/api/cover/broken-test"
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "/api/cover/broken-test", 1000), url)
        CoverUrl.markBroken(url, 1000)
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "/api/cover/broken-test", 2000), "",
                "new cards must not request a cover that failed for good")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "/api/cover/other", 2000), "http://127.0.0.1:8090/api/cover/other")
        compare(CoverUrl.resolve("http://127.0.0.1:8090", "/api/cover/broken-test", 1000 + CoverUrl.brokenTtlMs + 1), url,
                "after the time-out a repaired cover is tried again")
    }
}
