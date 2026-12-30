import QtQuick 2.15
import QtTest 1.2

TestCase {
    id: testCase
    name: "GalleryControls"
    visible: true
    width: 800
    height: 480
    when: windowShown

    function test_slideshow_toggle_clear_of_status_and_clickable() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null)
        app.statusHiddenIcons = []
        // This layout test has no server; do not start a live accounting request.
        app.photoActivityPending = true
        app.photoActivityAuthorized = true
        app.galleryAlbums = [{name: "Test", count: 1, photos: [{title: "Test photo", url: ""}]}]
        app.galleryView = true
        app.galleryAlbumIndex = 0
        app.galleryControlsVisible = true
        var toggle = findChild(app, "gallery-slideshow-toggle")
        var status = findChild(app, "global-status-bar")
        verify(toggle !== null && status !== null)
        tryVerify(function() { return toggle.visible && status.visible })
        verify(toggle.mapToItem(app, 0, 0).y > status.mapToItem(app, 0, status.height).y)
        mouseClick(toggle, toggle.width / 2, toggle.height / 2)
        verify(app.gallerySlideshowRunning)
        verify(!status.visible)
        mouseClick(toggle, toggle.width / 2, toggle.height / 2)
        verify(!app.gallerySlideshowRunning)
        verify(status.visible)
        app.destroy()
    }
    function test_photo_budget_policy_closes_viewer() {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null)
        app.photoActivityPending = true
        app.galleryAlbums = [{name: "Test", count: 1, photos: [{title: "Test photo", url: ""}]}]
        app.galleryView = true
        app.galleryAlbumIndex = 0
        app.photoActivityAuthorized = true
        app.gallerySlideshowRunning = true
        app.closePhotoForPolicy("Photo time is over.")
        compare(app.galleryAlbumIndex, -1)
        compare(app.photoActivityAuthorized, false)
        compare(app.gallerySlideshowRunning, false)
        compare(app.photoActivityWanted, false)
        app.destroy()
    }
    // #167: an app without a status bar opened behind the gallery.
    function test_status_bar_app_opens_above_gallery_data() {
        return [{tag: "albums", album: -1, slideshow: false},
                {tag: "photo", album: 0, slideshow: false},
                {tag: "slideshow", album: 0, slideshow: true}]
    }
    function test_status_bar_app_opens_above_gallery(row) {
        var component = Qt.createComponent("../App.qml")
        compare(component.status, Component.Ready, component.errorString())
        var app = component.createObject(testCase, {width: 800, height: 480})
        verify(app !== null)
        app.photoActivityPending = true
        app.photoActivityAuthorized = true
        app.backendOnline = true
        app.touchPlugins = [{id: "community.lamp", name: "Lamp", runtime: "web",
            presentation: {showBackButton: false, showSystemInfo: false}}]
        app.galleryAlbums = [{name: "Test", count: 2, photos: [{title: "a", url: ""}, {title: "b", url: ""}]}]
        app.navPush()
        app.galleryView = true
        app.galleryAlbumIndex = row.album
        app.galleryPhotoIndex = 1
        app.gallerySlideshowRunning = row.slideshow
        app.openStatusBarApp("community.lamp")
        verify(app.pluginActive())
        verify(!app.galleryView)
        verify(!app.photoActivityWanted)
        app.exitTouchPlugin("test")
        verify(!app.pluginActive())
        verify(app.galleryView)
        compare(app.galleryAlbumIndex, row.album)
        compare(app.galleryPhotoIndex, 1)
        verify(findChild(app, "global-status-bar").visible)
        if (row.album >= 0) app.contextBarBack()
        app.contextBarBack()
        verify(!app.galleryView)
        app.destroy()
    }

}
