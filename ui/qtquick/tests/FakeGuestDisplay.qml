import QtQuick

// Stands in for guest/GuestDisplay.qml where QtWayland is not installed.
Item {
    property var hostWindow
    property string guestSocket
    property var guestToplevel: null
    signal firstBuffer()
    signal disconnected()
}
