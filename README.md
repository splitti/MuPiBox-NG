# MuPiBox-NG – Entwicklungsstatus

Automatisch aus öffentlichen GitHub-Daten erzeugt. Ein Testrelease ist keine Stable-Freigabe. Fehlende oder veraltete Bewertungen werden ausdrücklich markiert.

**Offene Issues: 9 · Offene PRs: 3**

## Offene Vorgänge

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#61](https://github.com/splitti/MuPiBox-NG/issues/61) | &#91;Bug&#93;: Anzeige am HDMI Touch Monitor ist Pixelig | Bug | PR – Entwurf | Maintainer | Pi 4 / 1024×600: Schärfe und Touch prüfen; CI bestanden. | [#62](https://github.com/splitti/MuPiBox-NG/pull/62) | – |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | PR – Entwurf | Maintainer | PIN, Touch und Audio-Fade am Gerät abnehmen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59) | – |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Pi 4: Hänger erneut prüfen; letzte Antwort betraf anderes Issue. Ursache nicht bestätigt. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49) | 1.1.2-test.5 |
| [#36](https://github.com/splitti/MuPiBox-NG/issues/36) | Validate Sendspin protocol state compatibility before updating the Go receiver | Technik | Praxistest offen | Maintainer | Music Assistant-Kompatibilitätsmatrix am Gerät; Receiver unverändert. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | 1.1.2-test.5 (Regressionstests) |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | Entscheidung nötig | Maintainer | Längere Sitzung oder widerrufbar registriertes Gerät für App-Webzugriff entscheiden. | – | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Im Testrelease | Maintainer | Neustart/Alarmton testen; SDK-Umfang freigeben, öffentliche SDK-Doku ergänzen. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Bugs

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#61](https://github.com/splitti/MuPiBox-NG/issues/61) | &#91;Bug&#93;: Anzeige am HDMI Touch Monitor ist Pixelig | Bug | PR – Entwurf | Maintainer | Pi 4 / 1024×600: Schärfe und Touch prüfen; CI bestanden. | [#62](https://github.com/splitti/MuPiBox-NG/pull/62) | – |
| [#48](https://github.com/splitti/MuPiBox-NG/issues/48) | &#91;Bug&#93; Intermittent touchscreen WebEngine app stalls on Raspberry Pi 4 | Bug | Im Testrelease | Anwender | Pi 4: Hänger erneut prüfen; letzte Antwort betraf anderes Issue. Ursache nicht bestätigt. | [#49](https://github.com/splitti/MuPiBox-NG/pull/49) | 1.1.2-test.5 |

## Feature Requests

| Issue | Thema | Typ | Status | Wartet auf | Nächster Schritt | PR | Bestätigte Testversion |
| --- | --- | --- | --- | --- | --- | --- | --- |
| [#58](https://github.com/splitti/MuPiBox-NG/issues/58) | &#91;Feature&#93; Sleep timer on the box display with optional parental PIN | Feature | PR – Entwurf | Maintainer | PIN, Touch und Audio-Fade am Gerät abnehmen. | [#59](https://github.com/splitti/MuPiBox-NG/pull/59) | – |
| [#35](https://github.com/splitti/MuPiBox-NG/issues/35) | Explicit per-profile choice of Audible progress ownership | Feature | Im Testrelease | Maintainer | Audible-Synchronisierung praktisch abnehmen. | [#46](https://github.com/splitti/MuPiBox-NG/pull/46) | 1.1.2-test.4 |
| [#34](https://github.com/splitti/MuPiBox-NG/issues/34) | Portable backup and restore for individual user profiles | Feature | Im Testrelease | Maintainer | Profilarchiv auf zwei Boxen prüfen. | [#52](https://github.com/splitti/MuPiBox-NG/pull/52) | 1.1.2-test.5 |
| [#31](https://github.com/splitti/MuPiBox-NG/issues/31) | &#91;Feature&#93;: Zugriff der Webansicht auf  CommunityApps/community.............. | Feature | Entscheidung nötig | Maintainer | Längere Sitzung oder widerrufbar registriertes Gerät für App-Webzugriff entscheiden. | – | – |
| [#30](https://github.com/splitti/MuPiBox-NG/issues/30) | &#91;Feature&#93;: Wecker oder Timerfunktion welche über die Community App sdk gesteuert werden kann | Feature | Im Testrelease | Maintainer | Neustart/Alarmton testen; SDK-Umfang freigeben, öffentliche SDK-Doku ergänzen. | [#50](https://github.com/splitti/MuPiBox-NG/pull/50) | 1.1.2-test.5 |
| [#27](https://github.com/splitti/MuPiBox-NG/issues/27) | &#91;Feature&#93;: 2. Monitor möglich? | Feature | In Analyse | Entwicklung | DSI + HDMI: Ausgabewahl und separate Karaoke-Ansicht untersuchen. | [#53](https://github.com/splitti/MuPiBox-NG/pull/53) | – |

## Offene Pull Requests

| PR | Thema | Status | Wartet auf | Nächster Schritt | Zuordnung |
| --- | --- | --- | --- | --- | --- |
| [#62](https://github.com/splitti/MuPiBox-NG/pull/62) | Render touchscreen community apps at the scaled viewport size (#61) | PR – Entwurf | Maintainer | PR und Tests prüfen; keine automatische Freigabe | Mit Issue verknüpft |
| [#60](https://github.com/splitti/MuPiBox-NG/pull/60) | Organize Community App Store and add guarded bulk updates | PR – Review | Maintainer | Kategorien und Sammelupdate: Geräteprüfung und Maintainer-Review, danach Testrelease nach Freigabe. | Eigenständiger PR / Zuordnung prüfen |
| [#59](https://github.com/splitti/MuPiBox-NG/pull/59) | Native touchscreen sleep timer with optional parental PIN (#58) | PR – Entwurf | Maintainer | PR und Tests prüfen; keine automatische Freigabe | Mit Issue verknüpft |

## Zuletzt geschlossene Issues (max. 20)

Geschlossen bedeutet nicht automatisch veröffentlicht oder praktisch abgenommen.

| Issue | Thema | Schließgrund | Datum |
| --- | --- | --- | --- |
| [#38](https://github.com/splitti/MuPiBox-NG/issues/38) | &#91;Feature&#93;: Qrcode für Community apps Webansicht | completed | 2026-12-15 |
| [#26](https://github.com/splitti/MuPiBox-NG/issues/26) | &#91;Bug&#93;: Error Message :invalid or expired touch session | completed | 2026-12-15 |
