import QtQuick

// Test-only stand-in for the Wayland compositor; never staged in releases.
Item {
    required property string guestSocket
    required property var hostWindow
    signal firstBuffer()
    signal disconnected()
    function closeGuest() { return false }
}
