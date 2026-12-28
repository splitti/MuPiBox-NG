// One clip of the photo gallery, played without sound (there is no audio
// output). In its own file: it needs the video module, which is only installed
// when a parent switches videos on, and is only loaded for a clip.
import QtQuick
import QtMultimedia

Rectangle {
    id: clip
    color: "#000000"
    property url source
    signal finished()
    signal failed()

    function start() {
        player.stop()
        player.source = clip.source
        if (String(clip.source) !== "") { player.play(); longest.restart() }
    }
    onSourceChanged: clip.start()
    Component.onCompleted: clip.start()

    MediaPlayer {
        id: player
        videoOutput: screen
        onMediaStatusChanged: if (mediaStatus === MediaPlayer.EndOfMedia) { longest.stop(); clip.finished() }
        onErrorOccurred: { longest.stop(); clip.failed() }
    }
    VideoOutput {
        id: screen
        anchors.fill: parent
        fillMode: VideoOutput.PreserveAspectFit
    }
    // A slideshow moves on after three minutes of one clip at the latest.
    Timer {
        id: longest
        interval: 180000
        onTriggered: { player.pause(); clip.finished() }
    }
}
