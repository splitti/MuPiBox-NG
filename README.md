# MuPiBox-NG – Entwicklungsstatus

Automatisch aus öffentlichen GitHub-Daten erzeugt. Ein Testrelease ist keine Stable-Freigabe. Fehlende oder veraltete Bewertungen werden ausdrücklich markiert.

**Offene Issues: 11 · Offene PRs: 8**

## Offene Vorgänge

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#69](https://github.com/splitti/MuPiBox-NG/issues/69) | &#91;FR&#93; Automatic wired headphone detection via GPIO with quick manual override | Feature | Im Testrelease | Anwender / Maintainer | Einstecken, Abziehen und Vorrang der manuellen Umschaltung mit geeignetem Buchsenkontakt am Gerät prüfen. | [#71](https://github.com/splitti/MuPiBox-NG/pull/71), [#72](https://github.com/splitti/MuPiBox-NG/pull/72) | 1.1.2-test.8 |
| [#64](https://github.com/splitti/MuPiBox-NG/issues/64) | HiFiBerry MiniAmp: automatische Audioerkennung schlägt fehl, Kopfhörerausgang fehlt nach manueller Einrichtung | Bug | Wartet auf Anwender | Anwender | NG-, DietPi- und Kernel-Version, betroffene Pi-Modelle und Sichtbarkeit des Kopfhörerausgangs klären. | – | – |
| [#61](https://github.com/splitti/MuPiBox-NG/issues/61) | &#91;Bug&#93;: Anzeige am HDMI Touch Monitor ist Pixelig | Bug | Im Testrelease | Anwender | Auf Pi 4 mit 1024 × 600 Schärfe und Touch-Ziele in derselben Community-App prüfen. | [#62](https://github.com/splitti/MuPiBox-NG/pull/62), [#68](https://github.com/splitti/MuPiBox-NG/pull/68) | 1.1.2-test.7 |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | Im Testrelease | Anwender / Maintainer | Touch, PIN, Ausblenden und Lautstärke-Wiederherstellung am Gerät prüfen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59), [#68](https://github.com/splitti/MuPiBox-NG/pull/68) | 1.1.2-test.7 |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Pi 4: Hänger erneut prüfen; letzte Antwort betraf anderes Issue. Ursache nicht bestätigt. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49) | 1.1.2-test.5 |
| [#36](https://github.com/splitti/MuPiBox-NG/issues/36) | Validate Sendspin protocol state compatibility before updating the Go receiver | Technik | Praxistest offen | Maintainer | Music Assistant-Kompatibilitätsmatrix am Gerät; Receiver unverändert. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | 1.1.2-test.5 (Regressionstests) |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | Entscheidung nötig | Maintainer | Dauerhafte, einzeln widerrufbare Browserregistrierung je App zur Freigabe prüfen. Die befristete Kopplung bleibt der Standard. | [#41](https://github.com/splitti/MuPiBox-NG/pull/41) | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Im Testrelease | Maintainer | Neustart/Alarmton testen; SDK-Umfang freigeben, öffentliche SDK-Doku ergänzen. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Bugs

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#64](https://github.com/splitti/MuPiBox-NG/issues/64) | HiFiBerry MiniAmp: automatische Audioerkennung schlägt fehl, Kopfhörerausgang fehlt nach manueller Einrichtung | Bug | Wartet auf Anwender | Anwender | NG-, DietPi- und Kernel-Version, betroffene Pi-Modelle und Sichtbarkeit des Kopfhörerausgangs klären. | – | – |
| [#61](https://github.com/splitti/MuPiBox-NG/issues/61) | &#91;Bug&#93;: Anzeige am HDMI Touch Monitor ist Pixelig | Bug | Im Testrelease | Anwender | Auf Pi 4 mit 1024 × 600 Schärfe und Touch-Ziele in derselben Community-App prüfen. | [#62](https://github.com/splitti/MuPiBox-NG/pull/62), [#68](https://github.com/splitti/MuPiBox-NG/pull/68) | 1.1.2-test.7 |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Pi 4: Hänger erneut prüfen; letzte Antwort betraf anderes Issue. Ursache nicht bestätigt. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49) | 1.1.2-test.5 |

## Feature Requests

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#69](https://github.com/splitti/MuPiBox-NG/issues/69) | &#91;FR&#93; Automatic wired headphone detection via GPIO with quick manual override | Feature | Im Testrelease | Anwender / Maintainer | Einstecken, Abziehen und Vorrang der manuellen Umschaltung mit geeignetem Buchsenkontakt am Gerät prüfen. | [#71](https://github.com/splitti/MuPiBox-NG/pull/71), [#72](https://github.com/splitti/MuPiBox-NG/pull/72) | 1.1.2-test.8 |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | Im Testrelease | Anwender / Maintainer | Touch, PIN, Ausblenden und Lautstärke-Wiederherstellung am Gerät prüfen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59), [#68](https://github.com/splitti/MuPiBox-NG/pull/68) | 1.1.2-test.7 |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | Entscheidung nötig | Maintainer | Dauerhafte, einzeln widerrufbare Browserregistrierung je App zur Freigabe prüfen. Die befristete Kopplung bleibt der Standard. | [#41](https://github.com/splitti/MuPiBox-NG/pull/41) | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Im Testrelease | Maintainer | Neustart/Alarmton testen; SDK-Umfang freigeben, öffentliche SDK-Doku ergänzen. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Offene Pull Requests

| PR | Thema | Status | Wartet auf | Nächster Schritt | Zuordnung |
| --- | --- | --- | --- | --- | --- |
| [#71](https://github.com/splitti/MuPiBox-NG/pull/71) | feat(audio): automatic GPIO headphone jack detection with manual override (#69) | PR – Review | Maintainer | GPIO-Kopfhörerumschaltung ist über PR #72 in 1.1.2-test.8 verfügbar. Prüfung am Gerät steht aus. | Mit Issue verknüpft |
| [#70](https://github.com/splitti/MuPiBox-NG/pull/70) | Prepare Stable 1.1.2 from the cumulative Test 1.1.2-test.7 | PR – Entwurf | Maintainer | Stable-Kandidat zur manuellen Prüfung. Geräteprüfungen für Display und Timer sowie Freigabe offen. | Eigenständiger PR / Zuordnung prüfen |
| [#67](https://github.com/splitti/MuPiBox-NG/pull/67) | Prepare cumulative Test 1.1.2-test.7: HDMI, sleep timer, Community Store and HA profiles | PR – Entwurf | Maintainer | Entwurf durch PR #68 ersetzt. Der dort gemergte Commit ist als 1.1.2-test.7 im Testkanal. | Eigenständiger PR / Zuordnung prüfen |
| [#66](https://github.com/splitti/MuPiBox-NG/pull/66) | Fix #65: implement secure Home Assistant user profile selection | PR – Review | Maintainer | Änderung für Issue #65 ist über PR #68 in 1.1.2-test.7 verfügbar. | Eigenständiger PR / Zuordnung prüfen |
| [#63](https://github.com/splitti/MuPiBox-NG/pull/63) | Prepare Test 1.1.2-test.7 for HDMI app rendering and the touchscreen sleep timer | PR – Entwurf | Maintainer | HDMI- und Timer-Änderungen sind über den kumulierten PR #68 in 1.1.2-test.7 verfügbar. | Eigenständiger PR / Zuordnung prüfen |
| [#62](https://github.com/splitti/MuPiBox-NG/pull/62) | Render touchscreen community apps at the scaled viewport size (#61) | PR – Entwurf | Maintainer | PR und Tests prüfen; keine automatische Freigabe | Mit Issue verknüpft |
| [#60](https://github.com/splitti/MuPiBox-NG/pull/60) | Organize Community App Store and add guarded bulk updates | PR – Review | Maintainer | Kategorien und Sammelupdate sind in 1.1.2-test.7. Verhalten am Gerät prüfen. | Eigenständiger PR / Zuordnung prüfen |
| [#59](https://github.com/splitti/MuPiBox-NG/pull/59) | Native touchscreen sleep timer with optional parental PIN (#58) | PR – Entwurf | Maintainer | PR und Tests prüfen; keine automatische Freigabe | Mit Issue verknüpft |

## Zuletzt geschlossene Issues (max. 20)

Geschlossen bedeutet nicht automatisch veröffentlicht oder praktisch abgenommen.

| Issue | Thema | Schließgrund | Datum |
| --- | --- | --- | --- |
| [#65](https://github.com/splitti/MuPiBox-NG/issues/65) | Secure Home Assistant profile selection fails during pairing and is not implemented in NG | completed | 2026-12-16 |
| [#38](https://github.com/splitti/MuPiBox-NG/issues/38) | &#91;Feature&#93;: Qrcode für Community apps Webansicht | completed | 2026-12-15 |
| [#26](https://github.com/splitti/MuPiBox-NG/issues/26) | &#91;Bug&#93;: Error Message :invalid or expired touch session | completed | 2026-12-15 |
