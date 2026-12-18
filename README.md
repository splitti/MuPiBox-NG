# MuPiBox-NG – Entwicklungsstatus

Automatisch aus öffentlichen GitHub-Daten erzeugt. Ein Testrelease ist keine Stable-Freigabe. Fehlende oder veraltete Bewertungen werden ausdrücklich markiert.

**Offene Issues: 10 · Offene PRs: 21**

## Offene Vorgänge

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#69](https://github.com/splitti/MuPiBox-NG/issues/69) | &#91;FR&#93; Automatic wired headphone detection via GPIO with quick manual override | Feature | Im Testrelease | Anwender / Maintainer | Einstecken, Abziehen und Vorrang der manuellen Umschaltung mit geeignetem Buchsenkontakt am Gerät prüfen. | [#71](https://github.com/splitti/MuPiBox-NG/pull/71), [#72](https://github.com/splitti/MuPiBox-NG/pull/72) | 1.1.2-test.8 |
| [#64](https://github.com/splitti/MuPiBox-NG/issues/64) | HiFiBerry MiniAmp: automatische Audioerkennung schlägt fehl, Kopfhörerausgang fehlt nach manueller Einrichtung | Bug | Wartet auf Anwender | Anwender | NG-, DietPi- und Kernel-Version, betroffene Pi-Modelle und Sichtbarkeit des Kopfhörerausgangs klären. | – | – |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | Im Testrelease | Anwender / Maintainer | Touch, PIN, Ausblenden und Lautstärke-Wiederherstellung am Gerät prüfen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59), [#68](https://github.com/splitti/MuPiBox-NG/pull/68) | 1.1.2-test.7 |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Hänger auf Pi 4 erneut prüfen. Draft #81 senkt den Speicherbedarf für große Hintergründe im amd64-Test. Pi-Messung und Zusammenhang mit den Hängern offen. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49), [#81](https://github.com/splitti/MuPiBox-NG/pull/81) | 1.1.2-test.5 |
| [#36](https://github.com/splitti/MuPiBox-NG/issues/36) | Validate Sendspin protocol state compatibility before updating the Go receiver | Technik | Praxistest offen | Maintainer | Music Assistant-Kompatibilitätsmatrix am Gerät; Receiver unverändert. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | 1.1.2-test.5 (Regressionstests) |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | In Analyse | Entwicklung | Dauerhafte, je App widerrufbare Browserregistrierung entschieden; Implementierung noch nicht in test.8. Befristete Kopplung bleibt Standard. | [#41](https://github.com/splitti/MuPiBox-NG/pull/41) | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Anwender bestätigt | Maintainer | Zwei Timer, Alarmton, App-Wechsel und Neustart bestätigt. Laufende Timer verwenden UTC. Umfang für öffentliche Plugin-SDK-Doku freigeben. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Bugs

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#64](https://github.com/splitti/MuPiBox-NG/issues/64) | HiFiBerry MiniAmp: automatische Audioerkennung schlägt fehl, Kopfhörerausgang fehlt nach manueller Einrichtung | Bug | Wartet auf Anwender | Anwender | NG-, DietPi- und Kernel-Version, betroffene Pi-Modelle und Sichtbarkeit des Kopfhörerausgangs klären. | – | – |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Hänger auf Pi 4 erneut prüfen. Draft #81 senkt den Speicherbedarf für große Hintergründe im amd64-Test. Pi-Messung und Zusammenhang mit den Hängern offen. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49), [#81](https://github.com/splitti/MuPiBox-NG/pull/81) | 1.1.2-test.5 |

## Feature Requests

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#69](https://github.com/splitti/MuPiBox-NG/issues/69) | &#91;FR&#93; Automatic wired headphone detection via GPIO with quick manual override | Feature | Im Testrelease | Anwender / Maintainer | Einstecken, Abziehen und Vorrang der manuellen Umschaltung mit geeignetem Buchsenkontakt am Gerät prüfen. | [#71](https://github.com/splitti/MuPiBox-NG/pull/71), [#72](https://github.com/splitti/MuPiBox-NG/pull/72) | 1.1.2-test.8 |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | Im Testrelease | Anwender / Maintainer | Touch, PIN, Ausblenden und Lautstärke-Wiederherstellung am Gerät prüfen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59), [#68](https://github.com/splitti/MuPiBox-NG/pull/68) | 1.1.2-test.7 |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | In Analyse | Entwicklung | Dauerhafte, je App widerrufbare Browserregistrierung entschieden; Implementierung noch nicht in test.8. Befristete Kopplung bleibt Standard. | [#41](https://github.com/splitti/MuPiBox-NG/pull/41) | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Anwender bestätigt | Maintainer | Zwei Timer, Alarmton, App-Wechsel und Neustart bestätigt. Laufende Timer verwenden UTC. Umfang für öffentliche Plugin-SDK-Doku freigeben. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Offene Pull Requests

| PR | Thema | Status | Wartet auf | Nächster Schritt | Zuordnung |
| --- | --- | --- | --- | --- | --- |
| [#88](https://github.com/splitti/MuPiBox-NG/pull/88) | Run the CLA gate without pull&#95;request&#95;target | PR – Entwurf | Maintainer | Umstellung der CLA-Auslösung im Maintainer-Review prüfen. Automatisierte Codeprüfungen erfolgreich, CLA-Status offen. | Eigenständiger PR / Zuordnung prüfen |
| [#87](https://github.com/splitti/MuPiBox-NG/pull/87) | Accept disclosed AI assistance in the project owner's pull requests | PR – Entwurf | Maintainer | Maintainer-Prüfung der CLA-Regel für offengelegte KI-Unterstützung bei Beiträgen des Projektinhabers. Änderung noch im Entwurf. | Eigenständiger PR / Zuordnung prüfen |
| [#86](https://github.com/splitti/MuPiBox-NG/pull/86) | Run the Sendspin watchdog timer only while Sendspin runs | PR – Entwurf | Maintainer | Codeprüfungen grün. Bei Rollback mit gescheitertem Neustart bleibt der alte Watchdog bis zum nächsten Boot inaktiv. Diesen Pfad auf ARM64 abnehmen und CLA-Rechte prüfen. | Eigenständiger PR / Zuordnung prüfen |
| [#85](https://github.com/splitti/MuPiBox-NG/pull/85) | Bound the lyrics memory cache and the embedded-cover failure map | PR – Entwurf | Maintainer | Fehler-Cache für Cover ist nun zusätzlich größenbegrenzt; Codeprüfungen grün. CLA-Rechteprüfung und Review von Ablauf und Verdrängung offen. | Eigenständiger PR / Zuordnung prüfen |
| [#84](https://github.com/splitti/MuPiBox-NG/pull/84) | Undo standby service freeze and Bluetooth block after a backend restart | PR – Entwurf | Maintainer | Standby-Entwurf gibt gezielt die selbst eingefrorenen Dienste wieder frei. Codeprüfungen grün; CLA-Rechteprüfung und ARM64-Abnahme offen. | Eigenständiger PR / Zuordnung prüfen |
| [#83](https://github.com/splitti/MuPiBox-NG/pull/83) | Let boot services wait for a UI-ready file instead of polling the journal | PR – Entwurf | Maintainer | Wartezeit auf UI-Bereitschaft ist begrenzt. Kaltstart, verspätete UI und Betrieb ohne Display auf ARM64 abnehmen; CLA-Rechteprüfung offen. | Eigenständiger PR / Zuordnung prüfen |
| [#82](https://github.com/splitti/MuPiBox-NG/pull/82) | Back off backend restarts when a start failure persists | PR – Entwurf | Maintainer | Verzögerte Backend-Neustarts auf ARM64 abnehmen. Der Zähler bleibt auch nach einer fehlerfreien Laufphase erhöht. Codeprüfungen grün; CLA-Rechteprüfung offen. | Eigenständiger PR / Zuordnung prüfen |
| [#81](https://github.com/splitti/MuPiBox-NG/pull/81) | Decode the custom app background at its displayed size | PR – Entwurf | Maintainer | Für einen 8K-Hintergrund sinkt der UI-Speicherbedarf im amd64-Test. CLA-Rechteprüfung und Pi-4-Messung mit GPU offen; Zusammenhang mit #48 weiterhin ungeklärt. | Mit Issue verknüpft |
| [#80](https://github.com/splitti/MuPiBox-NG/pull/80) | Persist the parental runtime state only when it changed | PR – Entwurf | Maintainer | Fehlgeschlagene Schreibvorgänge werden erneut versucht und je Fehlerphase einmal protokolliert. Codeprüfungen grün; CLA-Rechteprüfung und Geräteabnahme offen. | Eigenständiger PR / Zuordnung prüfen |
| [#79](https://github.com/splitti/MuPiBox-NG/pull/79) | Make update rollback and boot recovery durable, verified and bounded | PR – Entwurf | Maintainer | Codeprüfungen für den erweiterten Rollback grün. CLA-Rechteprüfung, ARM64-Abnahme mit fehlerhaftem Update und Freigabe der Zeitbudgets offen. | Eigenständiger PR / Zuordnung prüfen |
| [#78](https://github.com/splitti/MuPiBox-NG/pull/78) | Bind the Home Assistant poweroff timer to its boot and count it down on the boot clock | PR – Entwurf | Maintainer | Abschalt-Timer nutzt die Boot-Uhr. Codeprüfungen grün. CLA-Rechteprüfung und ARM64-Tests für Kaltstart ohne Uhr, Zeitsprung und Backend-Neustart offen. | Eigenständiger PR / Zuordnung prüfen |
| [#77](https://github.com/splitti/MuPiBox-NG/pull/77) | Repair stale web admin and Soloist script tests | PR – Entwurf | Maintainer | WebUI-Tests decken den Hörverlauf mit Profilen ab. Codeprüfungen grün, CLA-Rechteprüfung offen. Aufnahme in Source CI mit #76 abstimmen. | Eigenständiger PR / Zuordnung prüfen |
| [#76](https://github.com/splitti/MuPiBox-NG/pull/76) | Repair stale Qt Quick JavaScript tests outside CI | PR – Entwurf | Maintainer | Präzisierter Qt-Quick-Test. Codeprüfungen grün. CLA-Rechteprüfung offen; Aufnahme in Source CI nach Integration von #76 und #77 gesondert klären. | Eigenständiger PR / Zuordnung prüfen |
| [#75](https://github.com/splitti/MuPiBox-NG/pull/75) | Prepare Test 1.1.2-test.9 with the Community WebView long-press fix | PR – Review | Maintainer | Langdruck-Fix für Test 9 vorbereitet. PR-Prüfungen bestanden; manueller Merge, Release-CI und Geräteabnahme stehen aus. | Eigenständiger PR / Zuordnung prüfen |
| [#71](https://github.com/splitti/MuPiBox-NG/pull/71) | feat(audio): automatic GPIO headphone jack detection with manual override (#69) | PR – Review | Maintainer | GPIO-Kopfhörerumschaltung ist über PR #72 in 1.1.2-test.8 verfügbar. Prüfung am Gerät steht aus. | Mit Issue verknüpft |
| [#67](https://github.com/splitti/MuPiBox-NG/pull/67) | Prepare cumulative Test 1.1.2-test.7: HDMI, sleep timer, Community Store and HA profiles | PR – Entwurf | Maintainer | Entwurf durch PR #68 ersetzt. Der dort gemergte Commit ist als 1.1.2-test.7 im Testkanal. | Eigenständiger PR / Zuordnung prüfen |
| [#66](https://github.com/splitti/MuPiBox-NG/pull/66) | Fix #65: implement secure Home Assistant user profile selection | PR – Review | Maintainer | Änderung für Issue #65 ist über PR #68 in 1.1.2-test.7 verfügbar. | Eigenständiger PR / Zuordnung prüfen |
| [#63](https://github.com/splitti/MuPiBox-NG/pull/63) | Prepare Test 1.1.2-test.7 for HDMI app rendering and the touchscreen sleep timer | PR – Entwurf | Maintainer | HDMI- und Timer-Änderungen sind über den kumulierten PR #68 in 1.1.2-test.7 verfügbar. | Eigenständiger PR / Zuordnung prüfen |
| [#62](https://github.com/splitti/MuPiBox-NG/pull/62) | Render touchscreen community apps at the scaled viewport size (#61) | PR – Entwurf | Maintainer | In kumuliertem test.7 enthalten; Anwender bestätigte die Anzeige in #61. Überholten Entwurf nach Prüfung bereinigen. | Eigenständiger PR / Zuordnung prüfen |
| [#60](https://github.com/splitti/MuPiBox-NG/pull/60) | Organize Community App Store and add guarded bulk updates | PR – Review | Maintainer | Kategorien und Sammelupdate sind in 1.1.2-test.7. Verhalten am Gerät prüfen. | Eigenständiger PR / Zuordnung prüfen |
| [#59](https://github.com/splitti/MuPiBox-NG/pull/59) | Native touchscreen sleep timer with optional parental PIN (#58) | PR – Entwurf | Maintainer | In test.7 über PR #68 enthalten; physische PIN-/Fade-/Lautstärkeprüfung offen. Überholten Entwurf nach Prüfung bereinigen. | Mit Issue verknüpft |

## Zuletzt geschlossene Issues (max. 20)

Geschlossen bedeutet nicht automatisch veröffentlicht oder praktisch abgenommen.

| Issue | Thema | Schließgrund | Datum |
| --- | --- | --- | --- |
| [#73](https://github.com/splitti/MuPiBox-NG/issues/73) | &#91;Feature&#93;:  Finger Zoom mit Schalter optional machen | completed | 2026-12-17 |
| [#61](https://github.com/splitti/MuPiBox-NG/issues/61) | &#91;Bug&#93;: Anzeige am HDMI Touch Monitor ist Pixelig | completed | 2026-12-17 |
| [#65](https://github.com/splitti/MuPiBox-NG/issues/65) | Secure Home Assistant profile selection fails during pairing and is not implemented in NG | completed | 2026-12-16 |
| [#38](https://github.com/splitti/MuPiBox-NG/issues/38) | &#91;Feature&#93;: Qrcode für Community apps Webansicht | completed | 2026-12-15 |
| [#26](https://github.com/splitti/MuPiBox-NG/issues/26) | &#91;Bug&#93;: Error Message :invalid or expired touch session | completed | 2026-12-15 |
