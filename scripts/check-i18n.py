#!/usr/bin/env python3
"""Static translation coverage guard for MuPiBox NG text catalogs."""
import json
from collections import Counter
import re
import sys
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
errors = []

def check(condition, message):
    if not condition:
        errors.append(message)

qml = "\n".join(p.read_text() for p in (ROOT / "ui/qtquick").rglob("*.qml") if not {"tests", "tools"}.intersection(p.parts))
catalog_source = (ROOT / "ui/qtquick/UiStrings.js").read_text()
match = re.search(r'var strings = (\{.*?\});\nfunction text\(', catalog_source, re.S)
check(bool(match), "UiStrings.js: missing translation catalog")
if match:
    catalog = json.loads(match.group(1))
    used = set(re.findall(r'\b(?:root\.)?trUi\("([^"]+)"\)', qml))
    check(bool(used), "QML: no translated strings found")
    for key in sorted(used):
        check(key in catalog, f"QML: undefined key {key}")
    for key, item in catalog.items():
        for lang in "de en fr es it nl sv cs da el fi nb pl pt ru tr uk".split():
            check(bool(item.get(lang, "").strip()), f"QML: {key} missing {lang}")
    print(f"Touch: {len(used)} referenced keys, {len(catalog)} translated entries")

def unique_object(pairs):
    result = {}
    for key, value in pairs:
        check(key not in result, f"Duplicate JSON key: {key}")
        result[key] = value
    return result

locales = {}
for path in sorted((ROOT / "webui/static/admin/locales").glob("*.json")):
    locales[path.stem] = json.loads(path.read_text(), object_pairs_hook=unique_object)
expected_languages = {"de", "en", "es", "fr", "it", "nl", "sv"}
check(set(locales) == expected_languages, "Admin: language inventory mismatch")
reference = set(locales["en"])
placeholder = lambda text: Counter(re.findall(r"\{[A-Za-z0-9_]+\}", text))
# Shared product names, technical terms and units are deliberately identical.
shared_values = {
    "Spotify", "Piano", "Audible", "Bluetooth", "LRCLIB", "Radio", "IPv4",
    "{days} d {hours} h", "{hours} h {minutes} min", "{minutes} min",
    "I2C1", "GPIO", "PN532 SPI", "PN532 I²C", "PN5180 SPI", "PN532 GPIO UART", "PN532 USB/UART",
    "RC522 SPI", "MuPiHAT / IC", "Ethernet", "MuPiHAT", "OnOff SHIM",
    "Adafruit I²S", "TIDAL", "NAS", "Debian", "MuPiHAT+", "Offline",
    "LAN", "VPN", "Internet", "DHCP", "Home Assistant", "MQTT", "Telegram", "Port", "Streaming", "Audiobookshelf",
    "Music Assistant", "Jellyfin", "Sendspin", "ARD Sounds (Audiothek)", "aplay", "mpv",
    "USB HID", "I2C ARM", "CLK / A GPIO", "Pull", "Active Low", "LED Active Low",
    "Swap", "Token", "Cover Flow", "Wait-online",
}
# Names of products and services stay as they are: a translated name sends
# people looking for something that does not exist. Short labels only, longer
# texts may paraphrase.
product_names = (
    "Music Assistant", "Jellyfin", "Sendspin", "Soloist", "Audible", "ARD Sounds",
    "Audiobookshelf", "PhotoPrism", "Nextcloud", "Immich", "WireGuard", "TIDAL",
    "Home Assistant", "SMB", "mpv", "HID", "WLED",
)
for key, value in locales["en"].items():
    if len(value) > 60:
        continue
    for name in product_names:
        if re.search(rf"(?<![A-Za-z]){re.escape(name)}(?![A-Za-z])", value) and name in locales["de"].get(key, ""):
            for lang in ("es", "fr", "it", "nl", "sv"):
                check(name in locales[lang].get(key, ""), f"Admin {lang}: product name {name} translated in {key}")
for key, value in locales["en"].items():
    if all(locales.get(lang, {}).get(key) == value for lang in ("es", "fr", "it", "nl", "sv")):
        check(value in shared_values, f"Admin: suspicious shared English fallback {key}")
for lang, entries in locales.items():
    check(set(entries) == reference, f"Admin {lang}: key parity mismatch")
    for key, value in entries.items():
        check(isinstance(value, str) and bool(value.strip()), f"Admin {lang}: empty {key}")
        if isinstance(value, str) and key in reference:
            check(placeholder(value) == placeholder(locales["en"][key]), f"Admin {lang}: placeholders differ for {key}")
print(f"Admin: {len(reference)} keys, {len(locales)} languages")

# A matching key count does not prove that every used key exists.
# Literal calls and HTML data-i18n attributes must resolve in English and
# German; trailing underscores are intentionally dynamic key prefixes.
admin_dir = ROOT / "webui/static/admin"
admin_used = set()
for path in admin_dir.glob("*.js"):
    admin_used.update(re.findall(r"\bt\(\s*['\"]([^'\"]+)['\"]", path.read_text()))
html = "\n".join(path.read_text() for path in admin_dir.glob("*.html"))
admin_used.update(re.findall(r'data-i18n(?:-placeholder|-title|-aria-label|-alt)?="([^"]+)"', html))
for key in sorted(admin_used):
    if key.endswith('_'):
        continue
    check(key in reference, f"Admin: undefined visible translation {key}")
print(f"Admin static references: {len(admin_used)} keys")

# This deliberately narrow guard catches unlocalized German literals newly
# inserted directly into QML Text/Tooltip/placeholder bindings. Dynamic and
# provider-generated messages still need runtime tests.
for match in re.finditer(r'(?:\btext|\bToolTip\.text|\bplaceholderText)\s*:\s*"([^"]+)"', qml):
    literal = match.group(1)
    if re.search(r'[äöüÄÖÜß]|\b(?:Keine|Kein|Bitte|Zurück|Speichern|Abbrechen|Löschen|Wiedergabe|Netzwerk|Passwort|Verbinden)\b', literal):
        check(False, f"Touch: hardcoded German UI text {literal!r}")


lib_source = (ROOT / "webui/static/library/browser.js").read_text()
match = re.search(r'const LIBRARY_EN = (\{.*?\});\nconst MupiLibraryI18n', lib_source, re.S)
check(bool(match), "Library: missing English translation catalog")
if match:
    translations = json.loads(match.group(1))
    library_files = [
        lib_source,
        (ROOT / "webui/static/library/player.js").read_text(),
    ]
    for file, content in zip(("browser.js", "player.js"), library_files):
        for key in set(re.findall(r'LIB_T\("([^"]+)"\)', content)):
            check(key in translations, f"Library {file}: untranslated {key}")
    html = (ROOT / "webui/static/library/index.html").read_text()
    for key in re.findall(r'data-library-i18n(?:-aria|-title)?="([^"]+)"', html):
        check(key in translations, f"Library HTML: untranslated {key}")
    print(f"Library: {len(translations)} English translations")

# The embedded companion app currently offers English and German.
# Evaluate only the static catalog literal, not the application startup.
app = (ROOT / "webapp/app.js").read_text()
app_html = (ROOT / "webapp/index.html").read_text()
match = re.search(r'const I18N=(\{.*?\n\});', app, re.S)
check(bool(match), "App: translation catalog not found")
if match:
    result = subprocess.run(["node", "-e",
        "const fs=require('fs'),vm=require('vm');const src=fs.readFileSync(0,'utf8');process.stdout.write(JSON.stringify(vm.runInNewContext('('+src+')',{}, {timeout:1000})))"],
        input=match.group(1), text=True, capture_output=True, check=True)
    catalogs = json.loads(result.stdout)
    check(set(catalogs) == {"de","en"}, "App: language inventory mismatch")
    ref = set(catalogs["en"])
    for lang, entries in catalogs.items():
        check(set(entries) == ref, f"App {lang}: key parity mismatch")
        for key, value in entries.items():
            check(isinstance(value,str) and bool(value.strip()), f"App {lang}: empty {key}")
    refs = set(re.findall(r"\bt\(\s*['\"]([^'\"]+)['\"]", app))
    refs.update(re.findall(r'data-i18n(?:-[\w-]+)?="([^"]+)"', app_html))
    for key in refs:
        check(key in ref, f"App: undefined translation {key}")
    print(f"App: {len(ref)} keys, {len(catalogs)} languages")

if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print("i18n: static coverage OK")
