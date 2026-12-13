import QtQuick
import QtQuick.Window
import QtWayland.Compositor
import QtWayland.Compositor.XdgShell

// Host-owned embedded display for one isolated game. The client supplies
// buffers over its own Wayland socket and never supplies QML to this engine.
Item {
    id: page
    required property string guestSocket
    required property var hostWindow
    signal firstBuffer()
    signal disconnected()
    property var guestToplevel: null
    clip: true

    function closeGuest() {
        if (!guestToplevel) return false
        guestToplevel.sendClose()
        return true
    }


    WaylandCompositor {
        id: compositor
        socketName: page.guestSocket
        WaylandOutput {
            id: output
            window: page.hostWindow
            sizeFollowsWindow: true
        }
        XdgShell {
            onToplevelCreated: function(toplevel, xdgSurface) {
                if (view.shellSurface) {
                    toplevel.sendClose()
                    return
                }
                page.guestToplevel = toplevel
                view.shellSurface = xdgSurface
                toplevel.sendFullscreen(Qt.size(page.width, page.height))
                view.takeFocus()
            }
        }
    }

    ShellSurfaceItem {
        id: view
        anchors.fill: parent
        onSurfaceDestroyed: {
            page.guestToplevel = null
            page.disconnected()
        }
    }
    Connections {
        target: view.surface
        function onHasContentChanged() {
            if (view.surface && view.surface.hasContent)
                page.firstBuffer()
        }
    }
}
