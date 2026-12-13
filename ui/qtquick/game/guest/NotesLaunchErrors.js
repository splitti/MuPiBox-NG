// Fixed host-owned messages. Never display raw guest or HTTP response text.
var messages = {
    blocked: ["Das Spiel ist gesperrt. Bitte die App- und Kinderschutz-Einstellungen prüfen.", "The game is blocked. Check app and parental control settings."],
    app_unavailable: ["Das Spiel ist nicht verfügbar. Bitte die Installation im Web-Admin prüfen.", "The game is unavailable. Check its installation in Web Admin."],
    qt_consent_required: ["Bitte die native Qt-Laufzeit im Web-Admin unter App verwalten → Berechtigungen & Freigaben freigeben.", "Enable the native Qt runtime in Web Admin under Manage app → Permissions & approvals."],
    qt_approval_required: ["Bitte die installierte Spielversion im Web-Admin unter Berechtigungen & Freigaben bestätigen.", "Approve the installed game version in Web Admin under Permissions & approvals."],
    permissions_required: ["Bitte im Web-Admin Controller, Audio und App-Datenspeicher freigeben.", "Grant controller, audio and app storage permissions in Web Admin."],
    runtime_unavailable: ["Die Qt-Laufzeit ist nicht verfügbar. Bitte das System-Diagnoseprotokoll prüfen.", "The Qt runtime is unavailable. Check the system diagnostic log."],
    launcher_unavailable: ["Der Spielstarter ist nicht erreichbar. Bitte erneut versuchen.", "The game launcher is unavailable. Try again."],
    launcher_rejected: ["Der isolierte Spielstarter konnte das Spiel nicht öffnen. Bitte das Diagnoseprotokoll prüfen.", "The isolated launcher could not open the game. Check the diagnostic log."],
    installation_changed: ["Die Installation wurde geändert. Bitte erneut versuchen.", "The installation changed. Try again."],
    session_failed: ["Die Spielsitzung wurde beendet. Bitte das Diagnoseprotokoll prüfen.", "The game session ended. Check the diagnostic log."],
    startup_timeout: ["Das Spiel hat kein Bild geliefert. Bitte erneut versuchen und gegebenenfalls das Diagnoseprotokoll prüfen.", "The game did not display a frame. Try again and check the diagnostic log if needed."],
    display_unavailable: ["Die Spielanzeige konnte nicht vorbereitet werden.", "The game display could not be prepared."],
    early_exit: ["Das Spiel wurde vor dem ersten Bild beendet. Bitte das Diagnoseprotokoll prüfen.", "The game exited before its first frame. Check the diagnostic log."],
    local_host_required: ["Das Spiel benötigt die lokale MuPiBox-Oberfläche.", "The game requires the local MuPiBox interface."],
    invalid_request: ["Der Spielstart konnte nicht vorbereitet werden.", "The game launch could not be prepared."],
    unknown: ["Bitte erneut versuchen oder das System-Diagnoseprotokoll prüfen.", "Try again or check the system diagnostic log."]
}
function known(code) {
    return typeof code === "string" && Object.prototype.hasOwnProperty.call(messages, code)
}
function responseCode(status, body) {
    if (status === 204) return "early_exit"
    if (status === 0) return "launcher_unavailable"
    try {
        var parsed = JSON.parse(body)
        if (parsed && known(parsed.code)) return parsed.code
    } catch (e) {}
    return "unknown"
}
function message(code, german) {
    return (known(code) ? messages[code] : messages.unknown)[german ? 0 : 1]
}
