# MuPiBox-NG – Entwicklungsstatus

Automatisch aus öffentlichen GitHub-Daten erzeugt. Ein Testrelease ist keine Stable-Freigabe. Fehlende oder veraltete Bewertungen werden ausdrücklich markiert.

**Offene Issues: 10 · Offene PRs: 4**

## Offene Vorgänge

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#64](https://github.com/splitti/MuPiBox-NG/issues/64) | HiFiBerry MiniAmp: automatische Audioerkennung schlägt fehl, Kopfhörerausgang fehlt nach manueller Einrichtung | Bug | Wartet auf Anwender | Anwender | NG-, DietPi- und Kernel-Version, betroffene Pi-Modelle und Sichtbarkeit des Kopfhörerausgangs klären. | – | – |
| [#61](https://github.com/splitti/MuPiBox-NG/issues/61) | &#91;Bug&#93;: Anzeige am HDMI Touch Monitor ist Pixelig | Bug | PR – Entwurf | Maintainer | CI des Testkandidaten grün. Schärfe und Touch auf Pi 4 mit 1024 × 600 prüfen. | [#62](https://github.com/splitti/MuPiBox-NG/pull/62), [#63](https://github.com/splitti/MuPiBox-NG/pull/63) | – |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | PR – Entwurf | Maintainer | CI des Testkandidaten grün. Touch, PIN, Ausblenden und Lautstärke-Wiederherstellung am Gerät prüfen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59), [#63](https://github.com/splitti/MuPiBox-NG/pull/63) | – |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Pi 4: Hänger erneut prüfen; letzte Antwort betraf anderes Issue. Ursache nicht bestätigt. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49) | 1.1.2-test.5 |
| [#36](https://github.com/splitti/MuPiBox-NG/issues/36) | Validate Sendspin protocol state compatibility before updating the Go receiver | Technik | Praxistest offen | Maintainer | Music Assistant-Kompatibilitätsmatrix am Gerät; Receiver unverändert. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | 1.1.2-test.5 (Regressionstests) |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | In Analyse | Entwicklung | Dauerhafte App-Kopplung für ausdrücklich registrierte Browser mit einzelnem Widerruf entwerfen. | – | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Im Testrelease | Maintainer | Neustart/Alarmton testen; SDK-Umfang freigeben, öffentliche SDK-Doku ergänzen. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Bugs

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#64](https://github.com/splitti/MuPiBox-NG/issues/64) | HiFiBerry MiniAmp: automatische Audioerkennung schlägt fehl, Kopfhörerausgang fehlt nach manueller Einrichtung | Bug | Wartet auf Anwender | Anwender | NG-, DietPi- und Kernel-Version, betroffene Pi-Modelle und Sichtbarkeit des Kopfhörerausgangs klären. | – | – |
| [#61](https://github.com/splitti/MuPiBox-NG/issues/61) | &#91;Bug&#93;: Anzeige am HDMI Touch Monitor ist Pixelig | Bug | PR – Entwurf | Maintainer | CI des Testkandidaten grün. Schärfe und Touch auf Pi 4 mit 1024 × 600 prüfen. | [#62](https://github.com/splitti/MuPiBox-NG/pull/62), [#63](https://github.com/splitti/MuPiBox-NG/pull/63) | – |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Pi 4: Hänger erneut prüfen; letzte Antwort betraf anderes Issue. Ursache nicht bestätigt. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49) | 1.1.2-test.5 |

## Feature Requests

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | PR – Entwurf | Maintainer | CI des Testkandidaten grün. Touch, PIN, Ausblenden und Lautstärke-Wiederherstellung am Gerät prüfen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59), [#63](https://github.com/splitti/MuPiBox-NG/pull/63) | – |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | In Analyse | Entwicklung | Dauerhafte App-Kopplung für ausdrücklich registrierte Browser mit einzelnem Widerruf entwerfen. | – | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Im Testrelease | Maintainer | Neustart/Alarmton testen; SDK-Umfang freigeben, öffentliche SDK-Doku ergänzen. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Offene Pull Requests

| PR | Thema | Status | Wartet auf | Nächster Schritt | Zuordnung |
| --- | --- | --- | --- | --- | --- |
| [#63](https://github.com/splitti/MuPiBox-NG/pull/63) | Prepare Test 1.1.2-test.7 for HDMI app rendering and the touchscreen sleep timer | PR – Entwurf | Maintainer | PR und Tests prüfen; keine automatische Freigabe | Mit Issue verknüpft |
| [#62](https://github.com/splitti/MuPiBox-NG/pull/62) | Render touchscreen community apps at the scaled viewport size (#61) | PR – Entwurf | Maintainer | PR und Tests prüfen; keine automatische Freigabe | Mit Issue verknüpft |
| [#60](https://github.com/splitti/MuPiBox-NG/pull/60) | Organize Community App Store and add guarded bulk updates | PR – Review | Maintainer | Kategorien und Sammelupdate: Geräteprüfung und Maintainer-Review, danach Testrelease nach Freigabe. | Eigenständiger PR / Zuordnung prüfen |
| [#59](https://github.com/splitti/MuPiBox-NG/pull/59) | Native touchscreen sleep timer with optional parental PIN (#58) | PR – Entwurf | Maintainer | PR und Tests prüfen; keine automatische Freigabe | Mit Issue verknüpft |

## Zuletzt geschlossene Issues (max. 20)

Geschlossen bedeutet nicht automatisch veröffentlicht oder praktisch abgenommen.

| Issue | Thema | Schließgrund | Datum |
| --- | --- | --- | --- |
| [#38](https://github.com/splitti/MuPiBox-NG/issues/38) | &#91;Feature&#93;: Qrcode für Community apps Webansicht | completed | 2026-12-15 |
| [#26](https://github.com/splitti/MuPiBox-NG/issues/26) | &#91;Bug&#93;: Error Message :invalid or expired touch session | completed | 2026-12-15 |
