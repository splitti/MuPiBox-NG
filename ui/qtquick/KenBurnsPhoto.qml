import QtQuick

// Two bounded-size image buffers. Decode the upcoming image in the hidden
// buffer and keep the current image visible until Qt reports Image.Ready.
// The only transition is a short scene-graph opacity fade: no Canvas,
// CPU-frame rendering, large originals, or black loading gap.
Item {
    id: buffer
    clip: true

    property url photoSource: ""
    property url nextPhotoSource: ""
    property bool animate: false
    property int durationMs: 10000
    property int fadeDurationMs: 200 // 0..5000: fade applies equally to screensaver and gallery
    property int slideNumber: 0
    property string portraitZoom: "medium"

    property int activeSlot: -1
    property int pendingSlot: -1
    readonly property bool transitionPending: pendingSlot >= 0 || fadeDone.running
    readonly property int status: activeSlot < 0 ? Image.Loading
                                : frame(activeSlot).imageStatus
    signal photoError()

    function frame(index) { return index === 0 ? photoA : photoB }

    function restartMotion() {
        if (activeSlot >= 0) frame(activeSlot).restartMotion()
    }

    function clearImages() {
        fadeDone.stop()
        pendingSlot = -1
        activeSlot = -1
        photoA.opacity = 0
        photoB.opacity = 0
        photoA.imageSource = ""
        photoB.imageSource = ""
    }

    function requestPhoto() {
        var requested = String(photoSource || "")
        if (!requested) { clearImages(); return }
        if (activeSlot >= 0 && String(frame(activeSlot).imageSource) === requested) {
            pendingSlot = -1
            prepareUpcoming()
            return
        }
        var index = activeSlot === 0 ? 1 : 0
        var target = frame(index)
        pendingSlot = index
        if (String(target.imageSource) === requested) {
            if (target.imageStatus === Image.Ready) promote(index)
            else if (target.imageStatus === Image.Error) imageFailed(index)
        } else {
            target.imageSource = requested
            // Source binding and decoded image status settle in the next
            // Qt binding turn (and may already be cached synchronously).
            Qt.callLater(buffer.imageLoaded, index)
        }
    }

    function promote(index) {
        if (pendingSlot !== index ||
            String(frame(index).imageSource) !== String(photoSource || "")) return
        fadeDone.stop()
        var previous = activeSlot
        activeSlot = index
        pendingSlot = -1
        var selected = frame(index)
        selected.frameNumber = slideNumber
        selected.z = 1
        selected.opacity = 1
        selected.motionEnabled = animate
        if (previous >= 0 && previous !== index) {
            var old = frame(previous)
            old.motionEnabled = false
            old.z = 0
            // Keep the outgoing image fully opaque behind the incoming
            // frame until its 170 ms fade has finished: no dark dip.
            fadeDone.start()
        } else {
            prepareUpcoming()
        }
    }

    function prepareUpcoming() {
        if (pendingSlot >= 0 || activeSlot < 0 || fadeDone.running) return
        if (String(photoSource || "") !== String(frame(activeSlot).imageSource)) return
        var upcoming = String(nextPhotoSource || "")
        var active = frame(activeSlot)
        if (!upcoming || upcoming === String(active.imageSource)) return
        var other = frame(1 - activeSlot)
        other.motionEnabled = false
        other.opacity = 0
        if (String(other.imageSource) !== upcoming) other.imageSource = upcoming
    }

    function imageLoaded(index) {
        if (index === pendingSlot) {
            if (frame(index).imageStatus === Image.Ready) promote(index)
            else if (frame(index).imageStatus === Image.Error) imageFailed(index)
        }
    }

    function imageFailed(index) {
        if (index !== pendingSlot) return // prefetched failure is not fatal
        pendingSlot = -1
        if (activeSlot < 0) photoError()
        // With an old frame available, keep it on screen instead of black.
    }

    onPhotoSourceChanged: requestPhoto()
    // Wait for the corresponding current-URL binding to settle first.
    // Otherwise a changed next URL could evict the very image just prefetched.
    onNextPhotoSourceChanged: Qt.callLater(buffer.prepareUpcoming)
    onSlideNumberChanged: restartMotion()
    onAnimateChanged: {
        if (activeSlot >= 0) frame(activeSlot).motionEnabled = animate
    }
    onDurationMsChanged: restartMotion()

    Timer {
        id: fadeDone
        interval: buffer.fadeDurationMs + 50
        repeat: false
        onTriggered: {
            if (buffer.activeSlot >= 0)
                buffer.frame(1 - buffer.activeSlot).opacity = 0
            buffer.prepareUpcoming()
        }
    }

    component BufferedFrame: Item {
        id: slide
        // Inline components have an independent QML ID scope. Pass the
        // controller explicitly instead of referring to an outer ID.
        property var owner: null
        property url imageSource: ""
        property bool motionEnabled: false
        property int frameNumber: 0
        property int frameIndex: 0
        property int imageStatus: image.status
        readonly property bool portrait: image.status === Image.Ready &&
                                         image.paintedHeight > image.paintedWidth * 1.03
        property real initialScale: !portrait || (slide.owner && slide.owner.portraitZoom === "off") ? 1.0
                                    : (slide.owner && slide.owner.portraitZoom === "strong" ? 1.40 : 1.25)

        function restartMotion() {
            zoomAndPan.stop()
            image.scale = initialScale
            pan.x = 0
            pan.y = 0
            if (motionEnabled && image.status === Image.Ready)
                zoomAndPan.start()
        }
        onMotionEnabledChanged: restartMotion()
        onFrameNumberChanged: restartMotion()
        onImageStatusChanged: { if (owner) owner.imageLoaded(frameIndex) }
        onImageSourceChanged: {
            // Avoid moving a half-decoded image.
            zoomAndPan.stop()
        }

        Image {
            id: image
            anchors.fill: parent
            source: slide.imageSource
            // Respect EXIF orientation for iPhone photos, and never crop the
            // base photo merely to fill the landscape screen. Ken Burns
            // motion/optional portrait zoom can still crop its edges.
            autoTransform: true
            fillMode: Image.PreserveAspectFit
            sourceSize.width: 1280
            sourceSize.height: 1440
            asynchronous: true
            smooth: true
            cache: true
            transformOrigin: Item.Center
            transform: Translate { id: pan; x: 0; y: 0 }
            onStatusChanged: {
                if (status === Image.Ready) slide.restartMotion()
                if (slide.owner) slide.owner.imageLoaded(slide.frameIndex)
            }
        }
        onInitialScaleChanged: restartMotion()
        ParallelAnimation {
            id: zoomAndPan
            NumberAnimation {
                target: image
                property: "scale"
                from: slide.initialScale
                to: slide.initialScale * 1.14
                duration: slide.owner ? slide.owner.durationMs : 10000
                easing.type: Easing.Linear
            }
            NumberAnimation {
                target: pan; property: "x"
                from: slide.frameNumber % 2 === 0 ? -6 : 6
                to: slide.frameNumber % 2 === 0 ? 6 : -6
                duration: slide.owner ? slide.owner.durationMs : 10000
                easing.type: Easing.Linear
            }
            NumberAnimation {
                target: pan; property: "y"
                from: slide.frameNumber % 3 === 0 ? 4 : -4
                to: slide.frameNumber % 3 === 0 ? -4 : 4
                duration: slide.owner ? slide.owner.durationMs : 10000
                easing.type: Easing.Linear
            }
        }
    }

    BufferedFrame {
        id: photoA
        owner: buffer
        anchors.fill: parent
        frameIndex: 0
        opacity: 0
        Behavior on opacity { NumberAnimation { duration: buffer.fadeDurationMs; easing.type: Easing.Linear } }
    }
    BufferedFrame {
        id: photoB
        owner: buffer
        anchors.fill: parent
        frameIndex: 1
        opacity: 0
        Behavior on opacity { NumberAnimation { duration: buffer.fadeDurationMs; easing.type: Easing.Linear } }
    }
}
