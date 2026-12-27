import QtQuick

// Test-only stand-in for the Wayland compositor; never staged in releases.
Item {
    objectName: "guestDisplayStub"
    property var guestToplevel: null
    required property string guestSocket
    required property var hostWindow
    signal firstBuffer()
    signal disconnected()
    function closeGuest() { return false }
}
