(function () {
  'use strict';
  const byId = id => document.getElementById(id);
  const lang = () => (document.documentElement.lang || navigator.language || 'de').toLowerCase().split('-')[0];
  const labels = {
    de: {empty:'Noch keine Community-Apps installiert.', start:'Im Browser starten', remove:'Deinstallieren', disable:'Sperren', enable:'Freigeben', blocked:'Gesperrt', loading:'Lade Apps …', choose:'Bitte eine .mupiapp-Datei auswählen.', inspect:'Paket überprüfen …', installed:'App installiert.', deleted:'App deinstalliert.', removeConfirm:'Diese App wirklich deinstallieren? Gespeicherte Spielstände bleiben erhalten.', approve:'Diese App installieren? Angeforderte Berechtigungen:', noPerm:'keine', refresh:'Aktualisieren', error:'Fehler', status:'Version', author:'Entwickler', runtime:'Laufzeit', notVisible:'Die Installation konnte nicht bestätigt werden: Die App erscheint nicht in der installierten App-Liste. Bitte Paket und Serverprotokoll prüfen.', mismatch:'Die Installationsantwort stimmt nicht mit dem geprüften Paket überein.'},
    en: {empty:'No community apps installed.',start:'Open in browser',remove:'Uninstall', disable:'Disable', enable:'Enable', blocked:'Blocked',loading:'Loading apps …',choose:'Select a .mupiapp file first.',inspect:'Inspecting package …',installed:'App installed.',deleted:'App uninstalled.',removeConfirm:'Uninstall this app? Saved data is retained.',approve:'Install this app? Requested permissions:',noPerm:'none',refresh:'Refresh',error:'Error',status:'Version',author:'Developer',runtime:'Runtime', notVisible:'Installation could not be confirmed: the app is missing from the installed app list. Check the package and server logs.', mismatch:'Install response does not match the inspected package.'}
  };
  // Only app-specific README.md files verified in the community repository.
  // Do not infer paths from IDs: repository folder names can differ.
  const appReadmes = {
    "community.five-buttons": "examples/five-buttons/README.md",
    "community.buecherkiste": "examples/Buecherkiste/README.md",
    "community.mupi-chess": "examples/chess/README.md",
    "community.mupi-kruemelwurm": "examples/crumbworm/README.md",
    "community.fotospass": "examples/fotospass/README.md",
    "community.mupi-four-in-a-row": "examples/four-in-a-row/README.md",
    "official.klang-memory": "examples/klang-memory/README.md",
    "official.cover-memory": "examples/cover-memory/README.md",
    "official.mupi-malbuch": "examples/mupi-malbuch/README.md",
    "official.mupi-lost-notes": "examples/lost-notes/README.md",
    "community.mupi-klavier": "examples/mupi-klavier/README.md",
    "official.photo-library-demo": "examples/photo-library-demo/README.md",
    "community.tictactoe": "examples/tic-tac-toe/README.md",
    "official.webcam-preview": "examples/webcam-preview/README.md"
};
  function appendManual(host, app) {
    const path = appReadmes[app.id];
    if (!path) return;
    const label = lang() === 'de' ? 'Bedienungsanleitung öffnen' : 'Open user guide';
    const link = element('a', null, 'plugin-app-manual');
    // Fixed, inline book icon: the card layout never depends on a README.
    link.innerHTML = '<svg viewBox="0 0 24 24" width="19" height="19" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M12 7.5C9 5.8 6.5 5.4 3 6v13c3.5-.6 6-.2 9 1.5 3-1.7 5.5-2.1 9-1.5V6c-3.5-.6-6-.2-9 1.5Z"/><path d="M12 7.5v13"/></svg>';
    link.href = 'https://github.com/splitti/MuPiBox-NG-Plugins/blob/main/' + path;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    link.title = label;
    link.setAttribute('aria-label', label);
    host.append(link);
  }
  const tr = key => (labels[lang()] || labels.en)[key] || labels.en[key] || key;
  const status = (message, isError) => {
    const el = byId('plugin-apps-status');
    if (!el) return;
    el.textContent = message;
    el.classList.toggle('error', Boolean(isError));
  };
  const req = async (url, options = {}) => {
    const response = await fetch(url, {credentials:'same-origin', cache:'no-store',...options});
    if (response.status === 204) return {};
    const data = await response.json().catch(() => ({}));
    if (data.code === 'incompatible' && data.min_ng) throw new Error(ct('needsNG').replace('{version}', () => data.min_ng));
    if (!response.ok) throw new Error(data.error || 'HTTP ' + response.status);
    return data;
  };

  // Prerequisites are evaluated by the backend process that actually runs
  // ffmpeg. The remote Admin preview never receives camera capture access.
  let prerequisites = null;
  const prereqLabels = {
    de:{checking:'Systemvoraussetzungen prüfen …',ready:'bereit',missing:'fehlt',webengine:'Qt6 WebEngine (Touch-Apps)',ffmpeg:'FFmpeg (Kameraaufnahme)',camera:'USB-/V4L2-Kameras',none:'Keine Kamera angeschlossen.',access:'Zugriff',denied:'Kein Zugriff',group:'MuPiBox-Dienstgruppe video',configured:'zugewiesen',inactive:'Neustart erforderlich',groupMissing:'nicht zugewiesen',install:'Qt6 WebEngine installieren',repair:'Kameraberechtigung reparieren',installConfirm:'Qt6 WebEngine benötigt zusätzlichen Speicherplatz (etwa 265 MB). Nur für Community-Apps installieren und danach die Touchoberfläche neu starten?',repairConfirm:'Den Dienstbenutzer mupibox zur Gruppe video hinzufügen und den Backend-Dienst neu starten? Laufende Wiedergabe kann unterbrochen werden.',started:'Vorgang gestartet. Status wird automatisch geprüft.',installError:'Reparatur fehlgeschlagen',noSystem:'Systemvoraussetzungen konnten nicht gelesen werden.',touchMissing:'Touch-Start: Qt6 WebEngine fehlt',cameraMissing:'Kamera: keine USB-Webcam verfügbar',cameraDenied:'Kamera: Zugriff verweigert',ffmpegMissing:'Kamera: FFmpeg fehlt',cameraGroup:'Kamerazugriff: Der Dienstbenutzer benötigt die Gruppe video.',fixManually:'Falls der Zugriff danach noch fehlt: Rechte von /dev/video* und das V4L2-Gerät prüfen.'},
    en:{checking:'Checking system prerequisites …',ready:'ready',missing:'missing',webengine:'Qt6 WebEngine (touch apps)',ffmpeg:'FFmpeg (camera capture)',camera:'USB/V4L2 cameras',none:'No camera connected.',access:'Access',denied:'No access',group:'MuPiBox service video group',configured:'assigned',inactive:'restart required',groupMissing:'not assigned',install:'Install Qt6 WebEngine',repair:'Repair camera permissions',installConfirm:'Qt6 WebEngine requires additional storage (~265 MB). Install it for community apps and restart the touch UI afterwards?',repairConfirm:'Add the mupibox service user to the video group and restart the backend? Active playback may be interrupted.',started:'Operation started. Checking status automatically.',installError:'Repair failed',noSystem:'Could not read system prerequisites.',touchMissing:'Touch launch: Qt6 WebEngine missing',cameraMissing:'Camera: no USB webcam connected',cameraDenied:'Camera: permission denied',ffmpegMissing:'Camera: FFmpeg missing',cameraGroup:'Camera access: service user requires the video group.',fixManually:'If access still fails: inspect /dev/video* permissions and V4L2 device.'},
    es:{checking:'Comprobando requisitos …',ready:'listo',missing:'falta',webengine:'Qt6 WebEngine (apps táctiles)',ffmpeg:'FFmpeg (cámara)',camera:'Cámaras USB/V4L2',none:'No hay cámara conectada.',access:'Acceso',denied:'Sin acceso',group:'Grupo video del servicio MuPiBox',configured:'asignado',inactive:'requiere reinicio',groupMissing:'sin asignar',install:'Instalar Qt6 WebEngine',repair:'Reparar permisos de cámara',installConfirm:'Qt6 WebEngine requiere unos 265 MB adicionales. ¿Instalar y reiniciar la interfaz táctil?',repairConfirm:'¿Añadir mupibox al grupo video y reiniciar el servicio? Puede interrumpir la reproducción.',started:'Operación iniciada. Comprobando estado.',installError:'Error de reparación',noSystem:'No se pudieron comprobar los requisitos.',touchMissing:'Pantalla: falta Qt6 WebEngine',cameraMissing:'Cámara: ninguna conectada',cameraDenied:'Cámara: acceso denegado',ffmpegMissing:'Cámara: falta FFmpeg',cameraGroup:'La cuenta de servicio necesita el grupo video.',fixManually:'Si persiste: comprobar permisos de /dev/video* y V4L2.'},
    fr:{checking:'Vérification des prérequis …',ready:'prêt',missing:'absent',webengine:'Qt6 WebEngine (apps tactiles)',ffmpeg:'FFmpeg (caméra)',camera:'Caméras USB/V4L2',none:'Aucune caméra connectée.',access:'Accès',denied:'Accès refusé',group:'Groupe video du service MuPiBox',configured:'attribué',inactive:'redémarrage nécessaire',groupMissing:'non attribué',install:'Installer Qt6 WebEngine',repair:'Réparer les permissions caméra',installConfirm:'Qt6 WebEngine nécessite environ 265 Mo supplémentaires. Installer et redémarrer l’interface tactile ?',repairConfirm:'Ajouter mupibox au groupe video et redémarrer le service ? La lecture peut être interrompue.',started:'Opération lancée. Vérification automatique.',installError:'Échec de la réparation',noSystem:'Impossible de lire les prérequis.',touchMissing:'Écran : Qt6 WebEngine absent',cameraMissing:'Caméra : aucune connectée',cameraDenied:'Caméra : accès refusé',ffmpegMissing:'Caméra : FFmpeg absent',cameraGroup:'Le compte de service doit appartenir au groupe video.',fixManually:'Si besoin, vérifier /dev/video* et le périphérique V4L2.'},
    it:{checking:'Controllo requisiti …',ready:'pronto',missing:'mancante',webengine:'Qt6 WebEngine (app touch)',ffmpeg:'FFmpeg (fotocamera)',camera:'Fotocamere USB/V4L2',none:'Nessuna fotocamera collegata.',access:'Accesso',denied:'Accesso negato',group:'Gruppo video del servizio MuPiBox',configured:'assegnato',inactive:'riavvio necessario',groupMissing:'non assegnato',install:'Installa Qt6 WebEngine',repair:'Ripara permessi fotocamera',installConfirm:'Qt6 WebEngine richiede circa 265 MB aggiuntivi. Installare e riavviare l’interfaccia touch?',repairConfirm:'Aggiungere mupibox al gruppo video e riavviare il servizio? La riproduzione può interrompersi.',started:'Operazione avviata. Controllo automatico.',installError:'Riparazione non riuscita',noSystem:'Impossibile controllare i requisiti.',touchMissing:'Touch: manca Qt6 WebEngine',cameraMissing:'Fotocamera: nessuna collegata',cameraDenied:'Fotocamera: accesso negato',ffmpegMissing:'Fotocamera: manca FFmpeg',cameraGroup:'L’utente di servizio richiede il gruppo video.',fixManually:'Se necessario controllare /dev/video* e il dispositivo V4L2.'},
    nl:{checking:'Systeemvereisten controleren …',ready:'gereed',missing:'ontbreekt',webengine:'Qt6 WebEngine (touch-apps)',ffmpeg:'FFmpeg (camera)',camera:'USB/V4L2-camera’s',none:'Geen camera aangesloten.',access:'Toegang',denied:'Geen toegang',group:'MuPiBox-dienstgroep video',configured:'ingesteld',inactive:'herstart nodig',groupMissing:'niet ingesteld',install:'Qt6 WebEngine installeren',repair:'Camerarechten herstellen',installConfirm:'Qt6 WebEngine vraagt ongeveer 265 MB extra. Installeren en de touch-UI herstarten?',repairConfirm:'mupibox aan de groep video toevoegen en de backend herstarten? Afspelen kan worden onderbroken.',started:'Actie gestart. Status wordt gecontroleerd.',installError:'Herstel mislukt',noSystem:'Systeemvereisten niet beschikbaar.',touchMissing:'Touch: Qt6 WebEngine ontbreekt',cameraMissing:'Camera: geen aangesloten',cameraDenied:'Camera: toegang geweigerd',ffmpegMissing:'Camera: FFmpeg ontbreekt',cameraGroup:'Dienstgebruiker moet lid zijn van video.',fixManually:'Controleer eventueel /dev/video* en het V4L2-apparaat.'},
    sv:{checking:'Kontrollerar systemkrav …',ready:'klar',missing:'saknas',webengine:'Qt6 WebEngine (pekappar)',ffmpeg:'FFmpeg (kamera)',camera:'USB/V4L2-kameror',none:'Ingen kamera ansluten.',access:'Åtkomst',denied:'Ingen åtkomst',group:'MuPiBox-tjänstens video-grupp',configured:'tilldelad',inactive:'omstart krävs',groupMissing:'inte tilldelad',install:'Installera Qt6 WebEngine',repair:'Reparera kamerabehörighet',installConfirm:'Qt6 WebEngine kräver cirka 265 MB extra. Installera och starta om pekskärmsgränssnittet?',repairConfirm:'Lägg till mupibox i video-gruppen och starta om tjänsten? Uppspelningen kan avbrytas.',started:'Åtgärden startad. Status kontrolleras.',installError:'Reparationen misslyckades',noSystem:'Kunde inte läsa systemkrav.',touchMissing:'Pekskärm: Qt6 WebEngine saknas',cameraMissing:'Kamera: ingen ansluten',cameraDenied:'Kamera: åtkomst nekad',ffmpegMissing:'Kamera: FFmpeg saknas',cameraGroup:'Tjänsteanvändaren behöver video-gruppen.',fixManually:'Kontrollera vid behov /dev/video* och V4L2-enheten.'}
  };
  const pt = key => (prereqLabels[lang()] || prereqLabels.en)[key] || prereqLabels.en[key] || key;
  function readiness(app) {
    if (!prerequisites) return '';
    const issues=[];
    if (app.runtime!=='qtquick-scene' && app.runtime!=='qtquick' && !prerequisites.webengine.installed) issues.push(pt('touchMissing'));
    if (Array.isArray(app.permissions) && app.permissions.includes('camera')) {
      const c=prerequisites.camera;
      if (!c.ffmpeg_installed) issues.push(pt('ffmpegMissing'));
      if (!c.devices.length) issues.push(pt('cameraMissing'));
      else if (!c.devices.some(device=>device.accessible)) issues.push(pt('cameraDenied'));
      if (!c.active_video_group) issues.push(pt('cameraGroup'));
    }
    return issues.join(' · ');
  }
  async function refreshPrerequisites() {
    const host=byId('plugin-apps-prerequisites-status');
    if (!host) return;
    try {
      const data=await req('/api/admin/plugin-apps/prerequisites');
      prerequisites=data;
      host.replaceChildren();
      const line=txt=>host.append(element('p',txt,'hint'));
      const c=data.camera, w=data.webengine;
      line(pt('webengine')+': '+(w.installed?pt('ready'):pt('missing')));
      if (!w.installed && w.install_state==='failed') {
        line(pt('installError')+': journalctl -u mupibox-plugin-webengine.service');
        line('APT: sudo apt clean; sudo rm -rf /var/lib/apt/lists/*; sudo apt update');
      } else if (!w.installed && w.install_state==='activating') line(pt('started'));

      line(pt('ffmpeg')+': '+(c.ffmpeg_installed?pt('ready'):pt('missing')));
      line(pt('camera')+': '+c.devices.length);
      if (!c.devices.length) line(pt('none'));
      c.devices.forEach(device=>line(device.name+' ('+device.id+') · '+(device.accessible?pt('access'):pt('denied'))));
      line(pt('group')+' ('+c.service_user+'): '+(c.active_video_group?pt('ready'):c.configured_video_group?pt('inactive'):pt('groupMissing')));
      if (c.repair_state==='failed' && !c.active_video_group)
        line(pt('installError')+': journalctl -u mupibox-plugin-camera-permissions.service');

      if (c.devices.some(device=>!device.accessible)) line(pt('fixManually'));
      const webButton=byId('plugin-apps-install-webengine');
      const cameraButton=byId('plugin-apps-repair-camera');
      if (webButton){webButton.hidden=!!w.installed;webButton.disabled=false;webButton.textContent=pt('install')}
      if (cameraButton){cameraButton.hidden=!!c.configured_video_group&&!!c.active_video_group;cameraButton.disabled=false;cameraButton.textContent=pt('repair')}
    }catch(error) {
      prerequisites=null;
      host.textContent=pt('noSystem')+' '+error.message;
    }
  }
  async function repairPrerequisite(type) {
    const web=type==='webengine';
    if (!window.confirm(pt(web?'installConfirm':'repairConfirm'))) return;
    const button=byId(web?'plugin-apps-install-webengine':'plugin-apps-repair-camera');
    if (button) button.disabled=true;
    try {
      await req(web?'/api/admin/plugin-apps/prerequisites/webengine/install':'/api/admin/plugin-apps/prerequisites/camera/permissions',{method:'POST'});
      const host=byId('plugin-apps-prerequisites-status');
      if(host)host.append(element('p',pt('started'),'hint'));
      let count=0;
      const poll=async()=>{
        count++;
        await refreshPrerequisites();
        const done=prerequisites && (web?prerequisites.webengine.installed:prerequisites.camera.active_video_group);
        if(done){await refresh();return}
        const failed=prerequisites && (web?prerequisites.webengine.install_state:prerequisites.camera.repair_state)==='failed';
        if(failed){status(pt('installError'),true);return}
        if(count<48)window.setTimeout(poll,5000);
      };
      window.setTimeout(poll,5000);
    }catch(error){
      status(pt('installError')+': '+error.message,true);
      if (button) button.disabled=false;
    }
  }

  let busy = false;
  let refreshInFlight = null;
  let catalogPageActive = false;
  const catalogText = {
    de:{setupFirst:'Installiert, aber noch aus. Bitte zuerst einrichten und dann aktivieren.',needsSetup:'Noch nicht eingerichtet',needsNG:'Benötigt MuPiBox NG {version} oder neuer.',loading:'Offiziellen App-Katalog laden …',empty:'Der Katalog enthält derzeit keine Apps.',unavailable:'Katalog nicht erreichbar. Installierte Apps bleiben nutzbar; für Entwickler steht der Datei-Upload bereit.',installed:'Installiert',install:'Installieren',update:'Aktualisieren',newer:'Neuere lokale Version',approve:'aus dem offiziellen Katalog installieren?',updateConfirm:'auf diese Version aktualisieren?',permissions:'Angeforderte Berechtigungen',trusted:'Offizieller GitHub-Release · SHA-256 geprüft',success:'App aus dem Katalog installiert.',category:'Kategorie',like:'Gefällt mir',unlike:'Like zurücknehmen',likeHint:'Öffentliche Community-Bewertung (ein Like pro Installation)',likeError:'Onlinebewertungen derzeit nicht verfügbar.',ratingConsent:'Freiwillige Onlinebewertung: Für den Schutz gegen Doppelstimmen erzeugt diese MuPiBox eine zufällige Installationskennung und überträgt sie per HTTPS an stat.mupibox.de. Gespeichert wird nur ein verschlüsselungsähnlich geschütztes, pseudonymes Prüfkennzeichen pro App oder Theme. Keine MAC-Adresse oder Hardware-Seriennummer. Die Teilnahme ist freiwillig und jederzeit löschbar. Details: https://stat.mupibox.de/datenschutz/\n\nBewertung jetzt bestätigen?',ratingErase:'Alle deine Onlinebewertungen dieser MuPiBox vom Server löschen und die lokale Bewertungskennung entfernen? Diese Aktion kann nicht rückgängig gemacht werden.',ratingEraseSuccess:'Alle Onlinebewertungen wurden gelöscht.',noCategoryApps:'Keine Apps in dieser Kategorie.'},
    en:{setupFirst:'Installed, but still off. Please set it up first, then enable it.',needsSetup:'Not set up yet',needsNG:'Needs MuPiBox NG {version} or newer.',loading:'Loading official app catalog …',empty:'There are no apps in this catalog.',unavailable:'Catalog unavailable. Installed apps still work; manual file upload is available for developers.',installed:'Installed',install:'Install',update:'Update',newer:'Newer local version',approve:'Install from the official catalog?',updateConfirm:'Update to this version?',permissions:'Requested permissions',trusted:'Official GitHub release · SHA-256 verified',success:'App installed from catalog.',category:'Category',like:'Like',unlike:'Unlike',likeHint:'Public community rating (one vote per installation)',likeError:'Online ratings currently unavailable.',ratingConsent:'Voluntary online rating: this MuPiBox generates a random installation token and sends it securely to stat.mupibox.de to prevent duplicate votes. Only a pseudonymous keyed fingerprint per app or theme is stored on the server, never a MAC address or hardware serial. You can delete your votes at any time. Details: https://stat.mupibox.de/datenschutz/\n\nConfirm this rating?',ratingErase:'Delete all online ratings from this MuPiBox and erase the local rating identity?',ratingEraseSuccess:'All online ratings were deleted.',noCategoryApps:'No apps in this category.'},
    es:{setupFirst:'Instalada, pero todavía desactivada. Configúrala primero y actívala después.',needsSetup:'Aún sin configurar',needsNG:'Requiere MuPiBox NG {version} o posterior.',loading:'Cargando catálogo oficial …',empty:'El catálogo está vacío.',unavailable:'Catálogo no disponible. Las aplicaciones instaladas siguen funcionando.',installed:'Instalada',install:'Instalar',update:'Actualizar',newer:'Versión local más reciente',approve:'¿Instalar desde el catálogo oficial?',updateConfirm:'¿Actualizar a esta versión?',permissions:'Permisos solicitados',trusted:'GitHub oficial · SHA-256 verificado',success:'Aplicación instalada.',category:'Categoría'},
    fr:{setupFirst:'Installée, mais encore désactivée. Configurez-la d’abord, puis activez-la.',needsSetup:'Pas encore configurée',needsNG:'Nécessite MuPiBox NG {version} ou plus récent.',loading:'Chargement du catalogue officiel …',empty:'Le catalogue est vide.',unavailable:'Catalogue indisponible. Les applications installées restent utilisables.',installed:'Installée',install:'Installer',update:'Mettre à jour',newer:'Version locale plus récente',approve:'Installer depuis le catalogue officiel ?',updateConfirm:'Mettre à jour vers cette version ?',permissions:'Autorisations demandées',trusted:'GitHub officiel · SHA-256 vérifié',success:'Application installée.',category:'Catégorie'},
    it:{setupFirst:'Installata, ma ancora disattivata. Configurala prima, poi attivala.',needsSetup:'Non ancora configurata',needsNG:'Richiede MuPiBox NG {version} o successivo.',loading:'Caricamento catalogo ufficiale …',empty:'Il catalogo è vuoto.',unavailable:'Catalogo non disponibile. Le app installate continuano a funzionare.',installed:'Installata',install:'Installa',update:'Aggiorna',newer:'Versione locale più recente',approve:'Installare dal catalogo ufficiale?',updateConfirm:'Aggiornare a questa versione?',permissions:'Permessi richiesti',trusted:'GitHub ufficiale · SHA-256 verificato',success:'App installata.',category:'Categoria'},
    nl:{setupFirst:'Geïnstalleerd, maar nog uitgeschakeld. Stel de app eerst in en schakel die daarna in.',needsSetup:'Nog niet ingesteld',needsNG:'Vereist MuPiBox NG {version} of nieuwer.',loading:'Officiële catalogus laden …',empty:'De catalogus is leeg.',unavailable:'Catalogus niet beschikbaar. Geïnstalleerde apps blijven werken.',installed:'Geïnstalleerd',install:'Installeren',update:'Bijwerken',newer:'Nieuwere lokale versie',approve:'Installeren uit de officiële catalogus?',updateConfirm:'Naar deze versie bijwerken?',permissions:'Aangevraagde rechten',trusted:'Officiële GitHub-release · SHA-256 gecontroleerd',success:'App geïnstalleerd.',category:'Categorie'},
    sv:{setupFirst:'Installerad men fortfarande av. Ställ in appen först och aktivera den sedan.',needsSetup:'Inte inställd ännu',needsNG:'Kräver MuPiBox NG {version} eller nyare.',loading:'Läser in officiell katalog …',empty:'Katalogen är tom.',unavailable:'Katalogen är inte tillgänglig. Installerade appar fungerar fortfarande.',installed:'Installerad',install:'Installera',update:'Uppdatera',newer:'Nyare lokal version',approve:'Installera från officiella katalogen?',updateConfirm:'Uppdatera till den här versionen?',permissions:'Begärda behörigheter',trusted:'Officiell GitHub-version · SHA-256 verifierad',success:'App installerad.',category:'Kategori'}
  };
  const ct = key => (catalogText[lang()] || catalogText.en)[key] || catalogText.en[key] || key;
  const catalogStatus = (message, isError) => {
    const el=byId('plugin-apps-catalog-status');
    if(!el)return;
    el.textContent=message;
    el.classList.toggle('error',Boolean(isError));
  };
  function versionCompare(a,b){
    const parse=v=>String(v||'').split('-',2);
    const [ac,ap]=parse(a),[bc,bp]=parse(b);
    const aa=ac.split('.'),bb=bc.split('.');
    for(let i=0;i<3;i++){
      const delta=Number(aa[i]||0)-Number(bb[i]||0);
      if(delta)return Math.sign(delta);
    }
    if(ap===bp)return 0;
    if(!ap)return 1;
    if(!bp)return -1;
    const av=ap.split('.'),bv=bp.split('.');
    for(let i=0;i<Math.min(av.length,bv.length);i++){
      if(av[i]===bv[i])continue;
      const an=/^\d+$/.test(av[i]),bn=/^\d+$/.test(bv[i]);
      if(an&&bn)return Math.sign(Number(av[i])-Number(bv[i]));
      if(an!==bn)return an?-1:1;
      return av[i]<bv[i]?-1:1;
    }
    return Math.sign(av.length-bv.length);
  }
  let catalogEntries=[], catalogInstalled=[], catalogLikes={}, catalogCounts={}, catalogLikesReady=true;
  let catalogSort='likes', catalogCategory='all', catalogView='all', catalogQuery='', catalogSession=0;
  let catalogThemes={catalog:[],installed:[]}, catalogJob=null, jobTimer=null;
  const openCards=new Set();
  const catalogCollator=new Intl.Collator(undefined,{numeric:true,sensitivity:'base'});
  // Store grouping is independent of the child's existing main-menu categories.
  const store=window.mupiStore;
  const tx=(key,fallback)=>typeof t==='function'?t(key,fallback):fallback;
  const groupNames={streaming:'Streaming & media',games:'Games',learning:'Learning',audiobooks:'Audio dramas','smart-home':'Smart home',tools:'Tools',themes:'Themes',creative:'Creative',other:'Other'};
  const categoryName=value=>tx('store_group_'+value.replace('-','_'),groupNames[value]||value);
  // An app has a main group and may have two more; the main one sorts it.
  const storeCategoriesOf=app=>app.theme?['themes']:store.groupsOf(app,catalogInstalled.find(item=>item.id===app.id));
  function updateCandidates(entries, installed){
    const local=new Map(installed.map(app=>[app.id,app]));
    return entries.filter(app=>!app.incompatible&&local.has(app.id)&&versionCompare(local.get(app.id).version,app.version)<0);
  }
  function matchesCatalog(app,local,official){
    if(catalogCategory!=='all'&&!storeCategoriesOf(app).includes(catalogCategory))return false;
    if(catalogView==='installed'&&!local)return false;
    if(catalogView==='updates'&&(app.theme||!official||!local||app.incompatible||versionCompare(local.version,app.version)>=0))return false;
    const query=catalogQuery.trim().toLocaleLowerCase();
    return !query||[app.name,app.description,app.author,app.id].some(value=>String(value||'').toLocaleLowerCase().includes(query));
  }
  // The page "Theme" opens the store with only the themes in it.
  window.mupiStoreView=group=>{catalogCategory=group;catalogView='all';catalogQuery='';const search=byId('plugin-apps-search');if(search)search.value=''};
  // Themes are offered here; which one the box shows is chosen under Appearance.
  const themeEntries=()=>catalogThemes.catalog.map(pack=>({...pack,theme:true}));
  const localOf=app=>app.theme?catalogThemes.installed.find(item=>item.id===app.id):catalogInstalled.find(item=>item.id===app.id);
  function renderStoreControls(entries,installed){
    const ids=new Set(entries.map(app=>app.id));
    const all=[...entries,...installed.filter(app=>!ids.has(app.id)),...themeEntries()];
    const chips=byId('plugin-apps-category-tiles');
    if(chips){
      chips.replaceChildren();
      ['all',...store.GROUPS].forEach(value=>{
        // Empty groups are not offered; the chosen one stays visible.
        if(value!=='all'&&value!==catalogCategory&&!all.some(app=>storeCategoriesOf(app).includes(value)))return;
        const button=element('button',value==='all'?tx('store_all','All'):categoryName(value));
        button.type='button';button.setAttribute('aria-pressed',String(catalogCategory===value));
        button.addEventListener('click',()=>{catalogCategory=value;renderCatalog(catalogEntries,catalogInstalled)});
        chips.append(button);
      });
    }
    const count=updateCandidates(entries,installed).length;
    const view=byId('plugin-apps-view');
    if(view){
      const labels=[['all',tx('store_view_all','All apps')],['installed',tx('store_view_installed','Installed')],
        ['updates',tx('store_view_updates','Updates')+(count?' ('+count+')':'')]];
      view.replaceChildren(...labels.map(([value,label])=>{const option=element('option',label);option.value=value;return option}));
      view.value=catalogView;view.setAttribute('aria-label',tx('store_view_label','Show'));
    }
    const search=byId('plugin-apps-search');
    if(search){const label=tx('store_search','Search apps');search.placeholder=label;search.setAttribute('aria-label',label)}
    const button=byId('plugin-apps-update-all');
    if(button){
      button.textContent=tx('store_update_all','Update all')+' ('+count+')';
      button.hidden=!count;button.disabled=busy||!count;
    }
  }
  // Progress, approvals and results are in one place: System > Updates.
  function showUpdates(){
    navigateAdmin('maintenance','updates');
    byId('app-updates-panel')?.scrollIntoView({block:'start'});
  }
  const categoryRank=value=>{
    const idx=store.GROUPS.indexOf(String(value||''));
    return idx<0?store.GROUPS.length:idx;
  };
  function catalogSorted(entries,publishedIds){
    // Updates first, then installed/current (including newer local
    // versions), then not installed. Date sorts are newest first, with
    // missing metadata last; no date values are displayed in the cards.
    const statusRank=app=>{
      const local=localOf(app);
      if(!local)return 2;
      return versionCompare(local.version,app.version)<0?0:1;
    };
    return entries.filter(app=>matchesCatalog(app,localOf(app),app.theme||publishedIds.has(app.id))).sort((a,b)=>{
      const names=catalogCollator.compare(String(a.name||a.id),String(b.name||b.id));
      if(catalogSort==='likes'){
        const votes=Number(catalogCounts[b.id]||0)-Number(catalogCounts[a.id]||0);
        if(votes!==0)return votes;
      }
      if(catalogSort==='category'){
        const diff=categoryRank(storeCategoriesOf(a)[0])-categoryRank(storeCategoriesOf(b)[0]);
        if(diff!==0)return diff;
      }
      if(catalogSort==='status'){
        const diff=statusRank(a)-statusRank(b);
        if(diff!==0)return diff;
      }
      if(catalogSort==='published'||catalogSort==='updated'){
        const field=catalogSort==='published'?'publishedAt':'updatedAt';
        const diff=String(b[field]||'').localeCompare(String(a[field]||''));
        if(diff!==0)return diff;
      }
      return names || String(a.id).localeCompare(String(b.id));
    });
  }
  // Local thumbnails keep the catalog fast and functional even if individual
  // GitHub image requests are unavailable. Unknown future apps can opt into
  // a vetted icon path in their catalog metadata after client rollout.
  const packagedCatalogIcons=new Set([
    'community.tictactoe','community.mupi-four-in-a-row','community.mupi-kruemelwurm',
    'community.mupi-chess','official.klang-memory','official.webcam-preview',
    'community.fotospass','community.buecherkiste','community.mupi-beatbox',
    'community.mupi-soundquiz','community.mupi-rhythm','community.mupi-muehle',
    'community.mupi-reversi','community.mupi-dame','community.mupi-wuerfelrennen',
    'community.mupi-hnefatafl','community.mupi-klavier','community.mupi-wasserschlacht',
    'community.funny-mupi','community.mupi-run-native'
  ]);
  function catalogArtwork(app,actions){
    const preview=window.mupiThemePreview;
    const artwork=element(preview?.openApp?'button':'span',null,'plugin-catalog-artwork');
    const id=String(app.id||'');
    const installed=app.cover?app:catalogInstalled.find(local=>local.id===id);
    const cover=String(installed?.cover||'');
    const icon=String(app.icon||'');
    const urls=[];
    // Installed cards and catalog cards MUST show the same manifest.cover
    // that the games coverflow uses, rather than independently made icons.
    // Only local package paths are allowed; never use arbitrary URLs here.
    if(/^[A-Za-z0-9_-]+(?:\/[A-Za-z0-9_-]+){0,5}\.(?:png|jpg|jpeg|webp)$/i.test(cover)){
      // This path also answers for apps that are switched off or locked.
      urls.push('/api/admin/plugin-apps/'+encodeURIComponent(id)+'/cover');
    }
    // Before installation, the box loads the curated cover from our fixed
    // official repository; the built-in thumbnail is the fallback.
    if(/^examples\/[A-Za-z0-9_-]+\/(?:[A-Za-z0-9_-]+\/){0,3}[A-Za-z0-9_.-]+\.(?:png|jpg|jpeg|webp)$/i.test(icon))
      urls.push('/api/admin/community-plugin-catalog/'+encodeURIComponent(id)+'/icon');
    if(packagedCatalogIcons.has(id))
      urls.push('/admin/icons/community-apps/'+id+'.webp');
    if(preview?.openApp){
      const pictures=preview.appPictures(app).length;
      const label=tx('app_preview_open','Show pictures of {name}').replace('{name}',()=>String(app.name||id));
      artwork.type='button';artwork.title=label;artwork.setAttribute('aria-label',label);
      if(pictures)artwork.setAttribute('data-pictures',String(pictures));
      artwork.addEventListener('click',()=>preview.openApp(app,urls,actions?.()||[]));
    }
    if(!urls.length){artwork.textContent=String(app.name||id).slice(0,1).toUpperCase();return artwork}
    const img=element('img');img.alt='';img.loading='lazy';img.decoding='async';img.referrerPolicy='no-referrer';
    let next=0;
    img.addEventListener('error',()=>{
      next++;
      if(next<urls.length){img.src=urls[next];return}
      img.hidden=true;artwork.textContent=String(app.name||id).slice(0,1).toUpperCase();
    });
    img.src=urls[0];artwork.append(img);return artwork;
  }
  const switchText = {
    de:{on:'Aktiv',off:'Deaktiviert',install:'Installieren & aktivieren',local:'Lokal installiert'},
    en:{on:'Enabled',off:'Disabled',install:'Install & enable',local:'Installed locally'},
    es:{on:'Activa',off:'Desactivada',install:'Instalar y activar',local:'Instalada localmente'},
    fr:{on:'Activée',off:'Désactivée',install:'Installer et activer',local:'Installée localement'},
    it:{on:'Attiva',off:'Disattivata',install:'Installa e attiva',local:'Installata localmente'},
    nl:{on:'Actief',off:'Uitgeschakeld',install:'Installeren en activeren',local:'Lokaal geïnstalleerd'},
    sv:{on:'Aktiv',off:'Inaktiverad',install:'Installera och aktivera',local:'Installerad lokalt'}
  };
  const st = key => (switchText[lang()] || switchText.en)[key] || switchText.en[key] || key;

  const permissionFriendlyNames={
    de:{storage:'App-Datenspeicher',controller:'Gamepad / Controller',audio:'Audio und Sprachausgabe',
      camera:'Kamera', 'photo-save':'Fotos speichern', 'photo-import':'Fotoalbum lesen und Fotos importieren', 'shared-assets':'Freigegebene Medienordner',
      timers:'Zeitgesteuerter App-Start (kann Wiedergabe unterbrechen)',weather:'Lokale Wettervorhersage (Open-Meteo)',football:'Fußballergebnisse aus dem Internet (OpenLigaDB)',links:'Externe Links',homeassistant:'Home Assistant',wled:'WLED-Licht steuern',audiobookshelf:'Audiobookshelf-Hörbücher abspielen',tidal:'TIDAL abspielen (inoffiziell, eigenes Konto)','device-status':'Gerätestatus',
      playback:'Player-Informationen','playback-control':'Wiedergabe steuern', 'media-library':'Lokale und NAS-Medienbibliothek lesen', 'media-library-control':'Lokale und NAS-Medien starten',
      'optical-media':'USB-CD-Laufwerk', 'cover-art':'Lokale Mediencover (Vorschaubilder)', 'coloring-pages':'Lokale Ausmalbilder',
      'admin.settings.read':'Admin · Einstellungen lesen',
      'admin.settings.write':'Admin · Einstellungen bearbeiten',
      'admin.files.list':'Admin · Dateien auflisten',
      'admin.files.read':'Admin · Dateien lesen',
      'admin.files.write':'Admin · Medien hochladen und ändern',
      'admin.audio.record':'Admin · Mikrofon und Audioaufnahme',
      'admin.library.read':'Admin · Lokale und NAS-Medienbibliothek lesen',
      'admin.files.trash':'Admin · Dateien in den Papierkorb verschieben'},
    en:{storage:'Application storage',controller:'Game controller',audio:'Audio & speech',
      camera:'Camera','photo-save':'Save photos','photo-import':'Read and import gallery photos','shared-assets':'Shared media folders',
      timers:'Scheduled app launch (may interrupt playback)',weather:'Local weather forecast (Open-Meteo)',football:'Football results from the internet (OpenLigaDB)',links:'External links',homeassistant:'Home Assistant',wled:'Control WLED lights',audiobookshelf:'Play Audiobookshelf books',tidal:'Play TIDAL (unofficial, own account)','device-status':'Device status',
      playback:'Now playing data','playback-control':'Playback control', 'media-library':'Read local and NAS media library', 'media-library-control':'Start local and NAS media',
      'optical-media':'USB CD drive', 'cover-art':'Local media cover thumbnails', 'coloring-pages':'Local coloring pages',
      'admin.settings.read':'Admin · Read settings',
      'admin.settings.write':'Admin · Edit settings',
      'admin.files.list':'Admin · List files',
      'admin.files.read':'Admin · Read files',
      'admin.files.write':'Admin · Upload and change media',
      'admin.audio.record':'Admin · Microphone and audio recording',
      'admin.library.read':'Admin · Read local and NAS media library',
      'admin.files.trash':'Admin · Move files to trash'}
  };
  const libraryPermissionNames={
    es:{tidal:'Reproducir TIDAL (no oficial, cuenta propia)','admin.library.read':'Admin · Leer biblioteca multimedia local y NAS','media-library':'Leer biblioteca multimedia local y NAS','media-library-control':'Iniciar medios locales y NAS'},
    fr:{tidal:'Lire TIDAL (non officiel, votre compte)','admin.library.read':'Admin · Lire la médiathèque locale et NAS','media-library':'Lire la médiathèque locale et NAS','media-library-control':'Lire les médias locaux et NAS'},
    it:{tidal:'Riprodurre TIDAL (non ufficiale, account proprio)','admin.library.read':'Admin · Leggere la libreria multimediale locale e NAS','media-library':'Leggere la libreria multimediale locale e NAS','media-library-control':'Avviare contenuti locali e NAS'},
    nl:{tidal:'TIDAL afspelen (onofficieel, eigen account)','admin.library.read':'Admin · Lokale en NAS-mediabibliotheek lezen','media-library':'Lokale en NAS-mediabibliotheek lezen','media-library-control':'Lokale en NAS-media starten'},
    sv:{tidal:'Spela TIDAL (inofficiellt, eget konto)','admin.library.read':'Admin · Läsa lokalt mediebibliotek och NAS','media-library':'Läsa lokalt mediebibliotek och NAS','media-library-control':'Starta lokala medier och NAS'}
  };
  const prettyPermission=name=>((libraryPermissionNames[lang()]||{})[name]||(permissionFriendlyNames[lang()]||permissionFriendlyNames.en)[name]||name);
  window.mupiPermissionName=prettyPermission;
  const permissionConsentDetails=app=>{
    const perms=Array.isArray(app.permissions)?app.permissions:[];
    const why=app.permissionReasons||{};
    const result=perms.map(p=>'• '+prettyPermission(p)+' ('+p+')'+
      (why[p]?'\n  '+why[p]:'')).join('\n')||tr('noPerm');
    const admin=app.admin;
    if(!admin || !Array.isArray(admin.capabilities))return result;
    return result+'\n\n'+(lang()==='de'?'Zusätzliche Funktionen in der Admin-Verwaltung:':'Additional Admin-only capabilities:')+
      '\n'+admin.capabilities.map(cap=>'• '+prettyPermission('admin.'+cap)+(why['admin.'+cap]?'\n  '+why['admin.'+cap]:'')).join('\n')+
      (admin.directories&&admin.directories.length?'\n'+
        (lang()==='de'?'Beschränkte App-Ordner: ':'Scoped directories: ')+admin.directories.join(', '):'');
  };
  function appendQtPermissions(contents, app, security, msg) {
    const phrase=(de,en)=>lang()==='de'?de:en;
    const installed=security.apps?.find(item=>item.id===app.id);
    if(installed?.version!==app.version) {
      msg.textContent=phrase('Die App wurde geändert. Bitte aktualisieren.','The app changed. Please refresh.');
      return;
    }

    const consent=element('input');
    const approval=element('input');
    const hint=element('small',null,'hint');
    const versionLabel=phrase('Qt-Freigabe für Version ','Qt approval for version ')+app.version;
    function row(name,title,description,input) {
      const label=element('label',null,'plugin-app-presentation-flag');
      label.setAttribute('data-permission',name);
      const body=element('span',null,'plugin-app-permission-copy');
      body.append(element('strong',title),element('br'),description);
      input.type='checkbox';
      input.setAttribute('aria-label',title);
      label.append(input,body);
      return label;
    }

    let enabled=security.qt_opt_in===true;
    let approved=installed.qt_approved===true;
    const available=security.qt_signed_notes_available===true;
    contents.append(
      row('qt-consent',phrase('Native Qt-Laufzeit auf der Box','Native Qt runtime on this box'),
        element('small',phrase(
          'Das Spiel zeichnet seine Grafik mit Qt Quick. Diese Zustimmung erlaubt der Box, dafür die isolierte Laufzeit zu starten.',
          'The game draws its graphics with Qt Quick. This setting allows the box to start the isolated runtime.'),'hint'),consent),
      row('qt-runtime-approval',versionLabel,hint,approval)
    );

    function render(pending=false) {
      consent.checked=enabled;
      consent.disabled=pending||(!available&&!enabled);
      approval.checked=approved;
      approval.disabled=pending||(!approved&&(!available||!enabled));
      const stateHint=!available
        ?phrase('Die isolierte Qt-Laufzeit ist auf dieser Box nicht verfügbar.','The isolated Qt runtime is unavailable on this box.')
        :!enabled
          ?phrase('Erst die boxweite Qt-Laufzeit hier freigeben.','First enable the box-wide Qt runtime here.')
          :phrase('Ein App-Update erfordert eine neue Freigabe.','An app update requires renewed approval.');
      hint.textContent=phrase('Damit erlaubst du genau dieses signierte Spielpaket in der Sandbox.',
        'This lets this exact signed game package run in the sandbox.')+' '+stateHint;
    }

    function bind(input,path,body,confirm,apply) {
      input.addEventListener('change',async()=>{
        const wanted=input.checked;
        if(wanted&&!window.confirm(confirm)){
          render();
          return;
        }
        render(true);
        try{
          const data=await req(path,{
            method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(body(wanted))
          });
          apply(data);
          msg.textContent=phrase('Qt-Freigabe gespeichert.','Qt permission saved.');
        }catch(error){
          msg.textContent=phrase('Nicht gespeichert: ','Not saved: ')+error.message;
        }finally{render()}
      });
    }
    bind(consent,'/api/admin/plugin-apps/qt-consent',
      wanted=>({enabled:wanted}),
      phrase('Die isolierte native Qt-Laufzeit auf dieser Box erlauben?',
        'Allow the isolated native Qt runtime on this box?'),
      data=>{enabled=data.qt_opt_in===true;approved=false;});
    bind(approval,'/api/admin/plugin-apps/'+encodeURIComponent(app.id)+'/qt-runtime-approval',
      wanted=>({approved:wanted,version:app.version}),
      phrase('Die isolierte Qt-Laufzeit für diese App freigeben?',
        'Allow the isolated Qt runtime for this app?')+'\n'+app.name+' · '+app.version,
      data=>{approved=data.approval?.approved===true;});
    render();
  }

  // Owner-controlled capability switches. The displayed explanations come
  // from the signed-off package manifest, never from executable app HTML.
  function permissionEditor(app) {
    const german=lang()==='de';
    const area=element('details',null,'plugin-app-presentation');
    area.setAttribute('data-panel','permissions');
    const label=element('summary',german?'Berechtigungen & Freigaben':'Permissions & grants');
    const contents=element('div',null,'plugin-app-presentation-grid');
    const info=element('small',german
      ?'Berechtigungen können jederzeit entzogen werden. Eine Begründung stammt vom Entwickler, nicht von der MuPiBox. Änderungen gelten sofort; laufende Touch-Sitzungen werden beendet.'
      :'Permissions can be revoked at any time. Reasons are provided by the developer. Changes take effect immediately.','hint');
    contents.append(info);
    const msg=element('small','','hint');
    msg.setAttribute('role','status');
    area.append(label,contents,msg);
    const names=[...(Array.isArray(app.permissions)?app.permissions:[]),
      ...(Array.isArray(app.admin?.capabilities)
        ?app.admin.capabilities.map(name=>'admin.'+name):[])];
    const reasons=app.permissionReasons||{};
    let loaded=false;
    label.addEventListener('click',async()=>{
      if(loaded)return;
      loaded=true;
      try{
        const url='/api/admin/plugin-apps/'+encodeURIComponent(app.id)+'/permissions';
        const nativeQt=app.id==='official.mupi-lost-notes'&&app.runtime==='qtquick';
        const [data,security]=await Promise.all([
          req(url),
          nativeQt?req('/api/admin/plugin-apps/security'):null
        ]);
        const grants=data.permissions||{};
        if(!names.length)contents.append(element('p',german?'Keine Berechtigungen benötigt.':'No permissions requested.'));
        names.forEach(name=>{
          const row=element('label',null,'plugin-app-presentation-flag');
          row.setAttribute('data-permission',name);
          const checkbox=element('input');checkbox.type='checkbox';
          checkbox.checked=grants[name]===true;
          const title=element('strong',prettyPermission(name));
          const folderNames=Array.isArray(app.admin?.directories)?app.admin.directories:[];
          const defaultReason=name.startsWith('admin.')
            ?(german?'Nur für angemeldete Administratoren; auf die App beschränkt':
                'For signed-in administrators only; restricted to this application')+
              (folderNames.length?' · '+(german?'Ordner: ':'Folders: ')+folderNames.join(', '):'')
            :(german?'Keine zusätzliche Entwicklerbegründung angegeben.':
                'No developer explanation supplied.');
          const text=element('small',typeof reasons[name]==='string'?reasons[name]:defaultReason,'hint');
          const body=element('span',null,'plugin-app-permission-copy');
          body.append(title,element('small',' ('+name+')','hint'),element('br'),text);
          row.append(checkbox,body);
          contents.append(row);
          checkbox.addEventListener('change',async()=>{
            checkbox.disabled=true;
            try{
              const result=await req(url,{
                method:'PUT',headers:{'Content-Type':'application/json'},
                body:JSON.stringify({permission:name,enabled:checkbox.checked})
              });
              checkbox.checked=result.permissions[name]===true;
              msg.textContent=german?'Freigabe aktualisiert.':'Permission updated.';
            }catch(error){
              checkbox.checked=!checkbox.checked;
              msg.textContent=(german?'Nicht gespeichert: ':'Not saved: ')+error.message;
            }finally{checkbox.disabled=false}
          });
        });
        if(security)appendQtPermissions(contents,app,security,msg);
      }catch(error){msg.textContent=error.message;loaded=false}
    });
    return area;
  }

  async function installFromCatalog(app,local){
    const session=catalogSession;
    // A catalog description alone is not an authorization source. Inspect
    // the checksum-validated archive before showing permission details.
    const reviewed=await req('/api/admin/community-plugin-catalog/'+encodeURIComponent(app.id)+'/details');
    if(reviewed.id!==app.id||reviewed.version!==app.version||reviewed.sha256!==app.sha256)
      throw Error(lang()==='de'?'Katalog geändert. Bitte aktualisieren.':'Catalog changed. Please refresh.');
    const perms=Array.isArray(reviewed.permissions)?reviewed.permissions:[];
    const prompt=app.name+' ('+app.id+')\n'+tr('status')+': '+app.version+'\n'+ct('permissions')+':\n'+
      permissionConsentDetails(reviewed)+'\n\n'+(local?ct('updateConfirm'):ct('approve'));
    if(session!==catalogSession||!window.confirm(prompt)||session!==catalogSession)return false;
    const result=await req('/api/admin/plugin-apps/catalog/'+encodeURIComponent(app.id)+'/install',{
      method:'POST',headers:{'Content-Type':'application/json'},
      body:JSON.stringify({version:app.version,sha256:app.sha256,approved_permissions:perms,...(local?{update_only:true}:{})})
    });
    if(local&&(result.id!==app.id||result.version!==app.version))throw Error(tr('mismatch'));
    // Package manager preserves a disabled flag across updates.
    return result;
  }

  const shareLabels = {
    de: ['QR-Code anzeigen', 'Webzugriffe widerrufen', 'Einmalig scannen. Der Code ist zwei Minuten gültig.', 'Webansicht öffnen', 'Webzugriffe widerrufen.'],
    en: ['Show QR code', 'Revoke web access', 'Scan once. This code expires in two minutes.', 'Open web view', 'Web access revoked.'],
    es: ['Mostrar código QR', 'Revocar acceso web', 'Escanea una vez. El código caduca en dos minutos.', 'Abrir vista web', 'Acceso web revocado.'],
    fr: ['Afficher le code QR', 'Révoquer les accès web', 'Scannez une fois. Le code expire dans deux minutes.', 'Ouvrir la vue web', 'Accès web révoqués.'],
    it: ['Mostra codice QR', 'Revoca accessi web', 'Scansiona una volta. Il codice scade tra due minuti.', 'Apri vista web', 'Accessi web revocati.'],
    nl: ['QR-code tonen', 'Webtoegang intrekken', 'Scan één keer. De code verloopt na twee minuten.', 'Webweergave openen', 'Webtoegang ingetrokken.'],
    sv: ['Visa QR-kod', 'Återkalla webbåtkomst', 'Skanna en gång. Koden upphör att gälla efter två minuter.', 'Öppna webbvy', 'Webbåtkomst återkallad.']
  };

  const shareFilesLabels = {
    de:'Freigegebene App-Medienordner auch im gekoppelten Browser lesbar machen',
    en:'Allow the paired browser to read approved app media folders',
    es:'Permitir al navegador vinculado leer las carpetas multimedia autorizadas',
    fr:'Autoriser le navigateur associé à lire les dossiers multimédias approuvés',
    it:'Consenti al browser associato di leggere le cartelle multimediali approvate',
    nl:'De gekoppelde browser toegang geven tot goedgekeurde mediamappen',
    sv:'Tillåt den parkopplade webbläsaren att läsa godkända mediemappar'
  };

  // permanent, name, hint, list title, none, folders, no folders, last used, ends, revoke, confirm, unnamed
  const webDeviceLabels = {
    de: ['Diesen Browser dauerhaft registrieren','Name des Geräts (zum Beispiel Küchen-Tablet)','Nur für ein eigenes, fest genutztes Gerät. Jeder, der es benutzt, kann diese App ohne neuen QR-Code öffnen. Die Registrierung endet durch Widerruf oder nach 180 Tagen ohne Nutzung.','Registrierte Browser','Für diese App ist kein Browser registriert.','Ordner','keine Ordner','Zuletzt genutzt','Endet ohne Nutzung am','Registrierung widerrufen','Diesem Browser den Zugriff auf die App entziehen?','Ohne Namen'],
    en: ['Register this browser permanently','Device name (for example kitchen tablet)','Only for a device of your own that stays in place. Anyone who uses it can open this app without a new QR code. The registration ends when you revoke it or after 180 days without use.','Registered browsers','No browser is registered for this app.','Folders','no folders','Last used','Ends without use on','Revoke registration','Remove this browser’s access to the app?','Unnamed'],
    es: ['Registrar este navegador de forma permanente','Nombre del dispositivo (por ejemplo, tableta de la cocina)','Solo para un dispositivo propio de uso fijo. Cualquiera que lo use puede abrir esta aplicación sin un nuevo código QR. El registro termina al revocarlo o tras 180 días sin uso.','Navegadores registrados','No hay ningún navegador registrado para esta aplicación.','Carpetas','sin carpetas','Último uso','Termina sin uso el','Revocar registro','¿Retirar a este navegador el acceso a la aplicación?','Sin nombre'],
    fr: ['Enregistrer ce navigateur durablement','Nom de l’appareil (par exemple tablette de la cuisine)','Uniquement pour un appareil personnel à usage fixe. Toute personne qui l’utilise peut ouvrir cette application sans nouveau code QR. L’enregistrement prend fin par révocation ou après 180 jours sans utilisation.','Navigateurs enregistrés','Aucun navigateur n’est enregistré pour cette application.','Dossiers','aucun dossier','Dernière utilisation','Expire sans utilisation le','Révoquer l’enregistrement','Retirer à ce navigateur l’accès à l’application ?','Sans nom'],
    it: ['Registra questo browser in modo permanente','Nome del dispositivo (ad esempio tablet della cucina)','Solo per un dispositivo proprio a uso fisso. Chiunque lo usi può aprire questa app senza un nuovo codice QR. La registrazione termina con la revoca o dopo 180 giorni senza utilizzo.','Browser registrati','Nessun browser è registrato per questa app.','Cartelle','nessuna cartella','Ultimo utilizzo','Termina senza utilizzo il','Revoca registrazione','Rimuovere l’accesso di questo browser all’app?','Senza nome'],
    nl: ['Deze browser permanent registreren','Naam van het apparaat (bijvoorbeeld keukentablet)','Alleen voor een eigen apparaat met een vaste plek. Iedereen die het gebruikt, kan deze app zonder nieuwe QR-code openen. De registratie eindigt door intrekken of na 180 dagen zonder gebruik.','Geregistreerde browsers','Voor deze app is geen browser geregistreerd.','Mappen','geen mappen','Laatst gebruikt','Eindigt zonder gebruik op','Registratie intrekken','Deze browser de toegang tot de app ontnemen?','Zonder naam'],
    sv: ['Registrera den här webbläsaren permanent','Enhetens namn (till exempel köksplatta)','Endast för en egen enhet med fast plats. Alla som använder den kan öppna appen utan ny QR-kod. Registreringen upphör när du återkallar den eller efter 180 dagar utan användning.','Registrerade webbläsare','Ingen webbläsare är registrerad för den här appen.','Mappar','inga mappar','Senast använd','Upphör utan användning','Återkalla registrering','Ta bort den här webbläsarens åtkomst till appen?','Utan namn']
  };

  // The list loads when it is opened, so the catalog needs no extra requests.
  function webDeviceList(app){
    const [, , , title, none, folders, noFolders, lastUsed, ends, revokeOne, confirmOne, unnamed] = webDeviceLabels[lang()] || webDeviceLabels.en;
    const route = '/api/admin/plugin-apps/'+encodeURIComponent(app.id)+'/web-devices';
    const area = element('details',null,'plugin-app-presentation');
    area.setAttribute('data-panel','web-devices');
    const list = element('div');
    const day = value => new Date(value+'T00:00:00Z').toLocaleDateString(lang(),{timeZone:'UTC'});
    area.append(element('summary',title),list);
    const load = async()=>{
      try{
        const data = await req(route);
        const rows = (data.devices||[]).map(device=>{
          const row = element('div',null,'plugin-app-web-device');
          const text = element('div');
          text.append(element('strong',device.label||unnamed),
            element('small',folders+': '+((device.folders||[]).join(', ')||noFolders)+' · '+lastUsed+': '+day(device.last_used_on)+' · '+ends+' '+day(device.expires_on),'hint'));
          const button = element('button',revokeOne,'danger');
          button.type = 'button';
          button.setAttribute('aria-label',revokeOne+': '+(device.label||unnamed));
          button.addEventListener('click',async()=>{
            if(!window.confirm((device.label||unnamed)+'\n'+confirmOne))return;
            button.disabled = true;
            try{await req(route+'/'+encodeURIComponent(device.id),{method:'DELETE'});await load()}
            catch(error){button.disabled = false;status(tr('error')+': '+error.message,true)}
          });
          row.append(text,button);
          return row;
        });
        list.replaceChildren(...(rows.length?rows:[element('p',none,'hint')]));
      }catch(error){status(tr('error')+': '+error.message,true)}
    };
    area.addEventListener('toggle',()=>{if(area.open)void load()});
    return {area,refresh:()=>{if(area.open)void load()}};
  }

  function appendAppWebShare(panel, actions, app){
    const [showLabel, revokeLabel, hint, linkLabel, revoked] = shareLabels[lang()] || shareLabels.en;
    const id = encodeURIComponent(app.id);
    const route = '/api/admin/plugin-apps/'+id+'/web-share';
    const result = element('div',null,'plugin-app-management');
    const show = element('button',showLabel);
    const revoke = element('button',revokeLabel);
    show.type = revoke.type = 'button';
    const files = element('input');
    files.type = 'checkbox';
    const mayShareFiles = Array.isArray(app.permissions) && app.permissions.includes('shared-assets') &&
      ((Array.isArray(app.sharedDirectories) && app.sharedDirectories.length>0) ||
       ['community.buecherkiste','community.fotospass'].includes(app.id));
    if(mayShareFiles){
      const label = element('label');
      label.append(files,document.createTextNode(' '+(shareFilesLabels[lang()] || shareFilesLabels.en)));
      panel.append(label);
    }
    const [permanentLabel, nameLabel, permanentHint] = webDeviceLabels[lang()] || webDeviceLabels.en;
    const permanent = element('input');
    permanent.type = 'checkbox';
    const permanentRow = element('label');
    permanentRow.append(permanent,element('span',' '+permanentLabel));
    const name = element('input');
    name.type = 'text';
    name.maxLength = 60;
    const nameRow = element('label',nameLabel);
    nameRow.append(name);
    const permanentDetails = element('div');
    permanentDetails.hidden = true;
    permanentDetails.append(element('p',permanentHint,'hint'),nameRow);
    permanent.addEventListener('change',()=>{permanentDetails.hidden = !permanent.checked});
    const devices = webDeviceList(app);
    panel.append(permanentRow,permanentDetails);
    show.addEventListener('click',async()=>{
      show.disabled = revoke.disabled = true;
      result.replaceChildren();
      try{
        const data = await req(route,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({includeSharedAssets:mayShareFiles&&files.checked,...(permanent.checked?{permanent:true,label:name.value.trim()}:{})})});
        // Never carry a wider access over to the next code by accident.
        files.checked=permanent.checked=false;
        name.value='';
        permanentDetails.hidden=true;
        const url = new URL(data.url);
        if(url.origin!==window.location.origin || url.pathname!=='/plugin-apps/share/'+id+'/join' ||
           url.search || !/^#[a-f0-9]{64}$/.test(url.hash) || typeof data.png!=='string')throw new Error(linkLabel);
        const image = element('img');
        image.src = 'data:image/png;base64,'+data.png;
        image.alt = showLabel+' · '+String(app.name||app.id);
        image.width = image.height = 192;
        const link = element('a',linkLabel);
        link.href = url.href;
        link.target = '_blank';
        link.rel = 'noopener noreferrer';
        result.append(element('p',hint,'hint'), image, element('p'));
        result.lastChild.append(link);
        link.focus();
      }catch(error){status(tr('error')+': '+error.message,true)}
      finally{show.disabled = revoke.disabled = false}
    });
    revoke.addEventListener('click',async()=>{
      show.disabled = revoke.disabled = true;
      try{
        await req(route,{method:'DELETE'});
        result.replaceChildren();
        devices.refresh();
        status(revoked);
      }catch(error){status(tr('error')+': '+error.message,true)}
      finally{show.disabled = revoke.disabled = false}
    });
    actions.append(show,revoke);
    panel.append(result);
    return devices.area;
  }

  function installedControls(app,offerOpen){
    const panel=element('div',null,'plugin-app-installed-settings');
    const details=element('small',
      app.id+' · '+tr('runtime')+': '+String(app.runtime||'web'),'hint');
    panel.append(details);
    // Some apps are set up in the box's own pages, not inside the app.
    const pages={links:'admin_subnav_links',audiobookshelf:'admin_subnav_audiobookshelf',tidal:'tidal_title'};
    for(const use of new Set((app.integrations||[]).map(item=>item.use).filter(use=>pages[use]))){
      const hint=element('div',null,'plugin-app-setup-hint');
      const open=element('button',tx('integration_setup_open','Open settings'));open.type='button';
      open.addEventListener('click',()=>navigateAdmin('providers',use));
      hint.append(element('span',fill(tx('integration_setup_where','Set it up under Providers & Services > {page}.'),{page:tx(pages[use],{links:'Links',audiobookshelf:'Audiobookshelf',tidal:'TIDAL'}[use])})),open);
      panel.append(hint);
    }
    if(Array.isArray(app.permissions)&&app.permissions.includes('shared-assets')){
      const paths=Array.isArray(app.sharedDirectories)&&app.sharedDirectories.length
        ?app.sharedDirectories:app.id==='community.buecherkiste'?['books']
        :app.id==='community.fotospass'?['accessoires']:[];
      panel.append(element('small',paths.length
        ?(lang()==='de'?'SMB (nur lesbar für die App): ':'SMB (read-only to app): ')+
          paths.map(name=>'CommunityApps/'+app.id+'/'+name+'/').join(' · ')
        :(lang()==='de'?'SMB: Keine Unterordner freigegeben.':'SMB: No subfolders approved.'),'hint'));
    }
    const actions=element('div',null,'plugin-app-installed-actions');
    const nativeScene=app.runtime==='qtquick-scene'||app.runtime==='qtquick';
    const remove=element('button',tr('remove'),'danger');
    remove.type='button';
    remove.addEventListener('click',async()=>{
      // Asked once: with the settings question where only this app uses them.
      const kept=await keptSettings(app.id);
      let choice='keep';
      if(kept?.length)choice=await askUninstall(app,kept);
      else if(!window.confirm(tr('removeConfirm')+(kept?'':'\n'+tx('store_uninstall_unchecked','Stored settings could not be checked. They are kept.'))))choice='';
      if(!choice)return;
      if(busy)return;
      busy=true;remove.disabled=true;
      let message='',failed=false;
      try{
        await req('/api/admin/plugin-apps/'+encodeURIComponent(app.id),{method:'DELETE'});
        message=tr('deleted');
        if(choice==='delete')try{
          for(const name of kept)await req('/api/admin/integrations/'+name,{method:'DELETE'});
        }catch(error){
          message=fill(tx('store_uninstall_left','{name} was uninstalled, but its settings could not be deleted: {error}'),{name:app.name||app.id,error:error.message});
          failed=true;
        }
      }catch(error){message=tr('error')+': '+error.message;failed=true}
      // The page shows what is installed now, whatever happened.
      finally{busy=false;remove.disabled=false;await refresh();status(message,failed)}
    });
    if(offerOpen&&app.enabled&&!nativeScene){
      const open=element('button',tr('start'));open.type='button';
      open.addEventListener('click',()=>openApp(app));
      actions.append(open);
    }
    if(app.admin&&typeof app.admin.entry==='string'&&app.enabled){
      const manage=element('button',lang()==='de'?'App-Verwaltung öffnen':'Open app management','primary plugin-app-admin-launch');
      manage.type='button';
      manage.title=lang()==='de'?'Eigene Einstellungs- und Verwaltungsseite dieser App öffnen':'Open this app’s own settings and management page';
      manage.addEventListener('click',()=>{
        window.location.href='/plugin-apps/admin?id='+encodeURIComponent(app.id);
      });
      actions.append(manage);
    }
    actions.append(remove);
    const management=element('details',null,'plugin-app-management');
    management.append(element('summary',lang()==='de'
      ?'App verwalten · Berechtigungen, Einstellungen & Darstellung'
      :'Manage app · permissions, settings & appearance'));
    management.append(permissionEditor(app),adminSettingsEditor(app),presentationEditor(app));
    panel.append(actions);
    if(app.enabled && app.runtime==='web')management.append(appendAppWebShare(panel,actions,app));
    panel.append(management);
    if(app.enabled&&typeof renderRFIDAssignControl==='function'&&typeof rfidIsEnabled==='function'){
      const slot=element('div',null,'plugin-app-installed-actions');
      panel.append(slot);
      void rfidIsEnabled().then(enabled=>renderRFIDAssignControl(slot,'community-app',app.id,enabled,true));
    }
    return panel;
  }

  const integrationLabels={wled:'WLED',audiobookshelf:'Audiobookshelf',tidal:'TIDAL',homeassistant:'Home Assistant',links:'Links'};
  // Settings the box keeps that no other installed app uses; null if unknown.
  async function keptSettings(id){
    try{
      const data=await req('/api/admin/integrations');
      return Object.entries(data.integrations||{})
        .filter(([,state])=>state.stored&&state.apps?.length===1&&state.apps[0]===id)
        .map(([name])=>name);
    }catch{return null}
  }
  // Resolves to 'keep', 'delete' or '' when cancelled. Keeping is preselected.
  function askUninstall(app,names){
    return new Promise(done=>{
      const dialog=element('dialog',null,'store-dialog');
      const what=names.map(name=>integrationLabels[name]||name).join(', ');
      dialog.append(element('h3',fill(tx('store_uninstall_title','Uninstall {name}?'),{name:app.name||app.id})),
        element('p',fill(tx('store_uninstall_data','The box keeps settings for {what}.'),{what})));
      const choices=[['keep',tx('store_uninstall_keep','Keep address, access and approvals')],
        ['delete',tx('store_uninstall_delete','Delete address, access and approvals')]].map(([value,label])=>{
        const row=element('label',null,'toggle'),input=element('input');
        input.type='radio';input.name='store-uninstall';input.value=value;input.checked=value==='keep';
        row.append(input,element('span',label));dialog.append(row);
        return input;
      });
      if(names.includes('audiobookshelf'))dialog.append(element('p',tx('store_uninstall_positions','Listening positions are kept.'),'hint'));
      const actions=element('div',null,'toolbar');
      const close=value=>{dialog.close();dialog.remove();done(value)};
      const cancel=element('button',tx('cancel','Cancel'));cancel.type='button';
      cancel.addEventListener('click',()=>close(''));
      const confirm=element('button',tr('remove'),'danger');confirm.type='button';
      confirm.addEventListener('click',()=>close(choices.find(input=>input.checked)?.value||'keep'));
      dialog.addEventListener('cancel',()=>close(''));
      actions.append(cancel,confirm);dialog.append(actions);
      document.body.append(dialog);dialog.showModal();
    });
  }
  const openApp=app=>window.open('/plugin-apps/play?id='+encodeURIComponent(app.id),'_blank','noopener,noreferrer');
  const setEnabled=(id,enabled)=>req('/api/admin/plugin-apps/'+encodeURIComponent(id)+'/enabled',{
    method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({enabled})
  });
  // One action at a time; the page is loaded again, then its result is shown.
  async function runAction(control,action){
    if(busy)return;
    busy=true;control.disabled=true;
    let message='',failed=false;
    try{message=await action()||''}
    catch(error){message=tr('error')+': '+error.message;failed=true}
    finally{busy=false;await refresh();if(message)catalogStatus(message,failed)}
  }
  async function installAndSay(app,local){
    const result=await installFromCatalog(app,local);
    return result?ct(!local&&result.enabled===false?'setupFirst':'success'):'';
  }
  function enabledSwitch(local){
    const wrapper=element('label',null,'plugin-app-switch');
    const input=element('input');
    input.type='checkbox';input.checked=!!local.enabled;
    input.setAttribute('role','switch');
    input.setAttribute('aria-label',(local.enabled?st('on'):st('off'))+': '+String(local.name||local.id));
    const track=element('span',null,'plugin-app-switch-track');
    track.setAttribute('aria-hidden','true');
    wrapper.append(input,track,element('span',local.enabled?st('on'):st('off'),'plugin-app-switch-label'));
    input.addEventListener('change',()=>{
      if(busy){input.checked=!!local.enabled;return}
      const enabled=input.checked;
      void runAction(input,async()=>{await setEnabled(local.id,enabled)});
    });
    return wrapper;
  }
  function likeButton(app){
    const liked=!!catalogLikes[app.id];
    const like=element('button','👍 '+(catalogLikesReady?Number(catalogCounts[app.id]||0):'–'),'plugin-catalog-like');
    like.type='button';like.disabled=!catalogLikesReady;
    like.title=ct('likeHint');
    like.setAttribute('aria-pressed',String(liked));
    like.setAttribute('aria-label',(liked?ct('unlike'):ct('like'))+': '+app.name);
    if(liked)like.classList.add('is-liked');
    like.addEventListener('click',async()=>{
      if(!catalogLikesReady)return;
      if(!window.confirm(ct('ratingConsent')))return;
      like.disabled=true;
      try{
        const result=await req('/api/admin/plugin-apps/catalog/'+encodeURIComponent(app.id)+'/rating',{
          method:'POST',headers:{'Content-Type':'application/json'},
          body:JSON.stringify({liked:!liked,accept_processing:true})
        });
        catalogLikes=result.likes||{};
        catalogCounts[app.id]=Number(result.count||0);
        renderCatalog(catalogEntries,catalogInstalled);
        catalogStatus('');
      }catch(error){catalogStatus(ct('likeError')+' '+error.message,true);like.disabled=false}
    });
    return like;
  }
  const fill=(text,values)=>String(text).replace(/\{(\w+)\}/g,(all,key)=>key in values?String(values[key]):all);
  function stateText(state,app,local){
    switch(state){
      case 'incompatible': return ct('needsNG').replace('{version}',()=>String(app.minNg||''));
      case 'updating': return tx('store_state_updating','Updating …');
      case 'error': return tx('store_state_error','Update failed. See System > Updates.');
      case 'update': return fill(tx('store_state_update','Update available: {from} → {to}'),{from:local.version,to:app.version});
      case 'setup': return ct('needsSetup');
      case 'disabled': return tx('store_state_disabled','Disabled');
      case 'enabled': return local.runtime==='qtquick-scene'||local.runtime==='qtquick'
        ?tx('store_state_touch','Active · on the touchscreen only'):tx('store_state_enabled','Active');
    }
    return '';
  }
  // The job of System > Updates, as far as it concerns this app.
  function jobItem(app){
    const item=catalogJob?.apps?.find(entry=>entry.id===app.id);
    if(!item)return null;
    if(catalogJob.state==='running')return item;
    return item.state==='failed'&&item.to===app.version?item:null;
  }
  function primaryButton(action,app,local){
    const labels={install:ct('install'),update:ct('update'),setup:tx('store_action_setup','Set up'),
      enable:tx('store_action_enable','Enable'),open:tx('store_action_open','Open')};
    const button=element('button',labels[action],'primary store-primary');button.type='button';
    button.setAttribute('aria-label',labels[action]+': '+String(app.name||app.id));
    button.addEventListener('click',()=>{
      if(action==='open'){openApp(local);return}
      if(action==='setup'){
        const route=store.setupRoute(local);
        if(route)navigateAdmin(...route);
        return;
      }
      void runAction(button,async()=>{
        if(action==='enable'){await setEnabled(local.id,true);return}
        return installAndSay(app,action==='update'?local:null);
      });
    });
    return button;
  }
  function detailsOf(key){
    const details=element('details',null,'store-card-details');
    details.open=openCards.has(key);
    details.addEventListener('toggle',()=>details.open?openCards.add(key):openCards.delete(key));
    details.append(element('summary',tx('store_details','Details')));
    return details;
  }
  function cardShell(app,cover,actions){
    const card=element('article',null,'plugin-app-card plugin-catalog-card store-card');
    const info=element('div',null,'plugin-app-details');
    info.append(element('strong',String(app.name||app.id)));
    if(app.description)info.append(element('p',String(app.description),'store-summary'));
    card.append(catalogArtwork(cover?{...app,cover}:app,actions),info);
    return {card,info};
  }
  function themeCard(pack){
    const local=localOf(pack);
    const {card,info}=cardShell(pack);
    const preview=window.mupiThemePreview;
    if(preview)card.querySelector('.plugin-catalog-artwork')?.replaceWith(preview.thumb(
      {id:pack.id,name:pack.name,pack:local,description:pack.description},'player',
      ()=>[{label:action.textContent,primary:true,run:()=>action.click()}]));
    const outdated=local&&versionCompare(local.version,pack.version)<0;
    info.append(element('small',local&&!outdated?tx('store_theme_installed','Installed'):'','store-state'));
    const actions=element('div',null,'plugin-app-actions');
    const action=element('button',!local?ct('install'):outdated?ct('update'):tx('store_theme_choose','Use theme'),'primary store-primary');
    action.type='button';
    action.addEventListener('click',()=>{
      if(local&&!outdated){window.mupiThemes.choose(pack.id);navigateAdmin('box','theme');return}
      void runAction(action,async()=>{
        await window.mupiThemes.install(pack);
      });
    });
    actions.append(action,likeButton(pack));card.append(actions);
    const details=detailsOf('theme:'+pack.id);
    details.append(element('small',[tr('status')+': '+pack.version,String(pack.author||'Community')].join(' · ')));
    card.append(details);
    return card;
  }
  function appCard(app,local,official){
    let primary;
    const {card,info}=cardShell(app,official?local?.cover:'',
      ()=>primary?[{label:primary.textContent,primary:true,run:()=>primary.click()}]:[]);
    const {state,action}=store.cardState({entry:app,local,official,job:jobItem(app),newer:versionCompare});
    const line=element('small',stateText(state,app,local),'store-state');
    line.setAttribute('data-state',state);
    info.append(line);
    if(app.incompatible&&local&&versionCompare(local.version,app.version)<0)
      info.append(element('small',tx('store_update_needs_ng','The update needs MuPiBox NG {version} or newer.').replace('{version}',()=>String(app.minNg||'')),'hint'));
    const warning=readiness(local||app);if(warning)info.append(element('small',warning,'warning-inline'));
    const actions=element('div',null,'plugin-app-actions');
    if(action){primary=primaryButton(action,app,local);actions.append(primary)}
    if(official)actions.append(likeButton(app));
    card.append(actions);

    const details=detailsOf(app.id);
    const metadata=element('div',null,'plugin-catalog-meta');
    metadata.append(element('span',storeCategoriesOf(app).map(categoryName).join(' · '),'plugin-catalog-category'));
    // Only the validated installed manifest is authoritative. Do not infer
    // portrait support from a title or a catalog entry without metadata.
    if(local||!official){
      const manifest=local||app,mode=manifest.display?.orientation;
      const responsive=manifest.runtime!=='qtquick-scene'&&
        Number(manifest.display?.minWidth||0)<=600&&Number(manifest.display?.minHeight||0)<=1000;
      const label=responsive&&mode==='any'?(lang()==='de'?'Hoch- & Querformat':'Portrait & landscape'):
        responsive&&mode==='portrait'?(lang()==='de'?'Hochformat':'Portrait'):
        (lang()==='de'?'Querformat (kompatibel)':'Landscape (compatibility)');
      metadata.append(element('span',label,'plugin-catalog-category'));
    }
    const available=official?String(app.version||''):String(local?.version||'');
    metadata.append(element('small',[tr('status')+': '+available,String(app.author||'')].filter(Boolean).join(' · ')));
    details.append(metadata,element('small',official?ct('trusted'):st('local'),'plugin-catalog-trust'));
    if(official&&local&&versionCompare(local.version,app.version)>0)details.append(element('small',ct('newer'),'hint'));
    if(local){
      const extra=element('div',null,'plugin-app-actions');
      extra.append(enabledSwitch(local));
      details.append(extra,installedControls(local,action!=='open'));
    }
    card.append(details);
    appendManual(card,app);
    return card;
  }
  function renderCatalog(entries,installed){
    catalogEntries=entries;catalogInstalled=installed;
    const host=byId('plugin-apps-catalog');if(!host)return;
    host.replaceChildren();
    renderStoreControls(entries,installed);
    const existing=new Map(installed.map(app=>[app.id,app]));
    const publishedIds=new Set(entries.map(app=>app.id));
    // Apps installed from a file must remain manageable even without network.
    const localOnly=installed.filter(app=>!publishedIds.has(app.id));
    const visible=catalogSorted([...entries,...localOnly,...themeEntries()],publishedIds);
    if(!visible.length){
      host.append(element('p',entries.length||installed.length?ct('noCategoryApps'):ct('empty'),'hint'));
      return;
    }
    visible.forEach(app=>host.append(app.theme?themeCard(app):appCard(app,existing.get(app.id),publishedIds.has(app.id))));
  }
  async function refreshJob(){
    try{catalogJob=(await req('/api/admin/plugin-apps/updates/job')).job||null}
    catch{catalogJob=null}
  }
  // Only while the box is updating apps.
  function watchJob(){
    if(jobTimer||catalogJob?.state!=='running'||!catalogPageActive)return;
    jobTimer=window.setTimeout(async()=>{
      jobTimer=null;
      if(!catalogPageActive)return;
      const before=JSON.stringify(catalogJob);
      await refreshJob();
      if(catalogJob?.state!=='running'){await refresh();return}
      // Redrawing closes open editors: only when something happened.
      if(JSON.stringify(catalogJob)!==before)renderCatalog(catalogEntries,catalogInstalled);
      watchJob();
    },2000);
  }
  async function refreshThemes(){
    catalogThemes={catalog:[],installed:[]};
    if(!window.mupiThemes)return;
    try{catalogThemes=await window.mupiThemes.load()}
    catch{catalogThemes={catalog:[],installed:[]}}
  }
  function element(tag, text, className) {
    const e = document.createElement(tag);
    if (typeof text === 'string') e.textContent = text;
    if (className) e.className = className;
    return e;
  }
  const presentationLabels = {
    de:{title:'Darstellung & Integration',category:'Bereich im Hauptmenü',back:'Zurück-Schaltfläche',system:'Systeminfos oben rechts',fullscreen:'Vollbild (App bis zum Bildschirmrand)',background:'Hintergrund',systemBackground:'MuPiBox-Hintergrund',appBackground:'Hintergrund aus der App (HTML/CSS)',gallery:'Gespeicherte Fotos in Galerie anzeigen (öffentlich auf der Box)',galleryHint:'Nur mit photo-save-Berechtigung. Freigabe gilt für die von der App registrierten Fotoordner.',save:'Einstellungen speichern',saved:'App-Darstellung gespeichert.',games:'Spiele',creative:'Kreativ',learning:'Lernen',tools:'Werkzeuge',other:'Sonstige'},
    en:{title:'Appearance & integration',category:'Main menu section',back:'Back button',system:'System info top right',fullscreen:'Fullscreen (edge-to-edge)',background:'Background',systemBackground:'MuPiBox background',appBackground:'Background defined by the app (HTML/CSS)',gallery:'Show saved photos in gallery (shared on box)',galleryHint:'Requires photo-save. Only registered photo directories are shared.',save:'Save settings',saved:'App settings saved.',games:'Games',creative:'Creative',learning:'Learning',tools:'Tools',other:'Other'}
  };
  const it = key => (presentationLabels[lang()] || presentationLabels.en)[key] || presentationLabels.en[key] || key;
  function presentationEditor(app) {
    const current=app.settings||{category:app.category||'games',showBackButton:true,showSystemInfo:true,fullScreen:false,background:'system',galleryPhotos:false};
    const area=element('details',null,'plugin-app-presentation');
    area.setAttribute('data-panel','appearance');
    area.append(element('summary',it('title')));
    area.append(element('p',lang()==='de'
      ?'Lege fest, wo die App erscheint und wie sie auf dem Display dargestellt wird.'
      :'Choose where the app appears and how it is shown on the display.','hint'));
    const form=element('form',null,'plugin-app-presentation-grid');
    const choice=(name,label,options,value)=>{
      const wrapper=element('label',label);
      wrapper.setAttribute('data-setting',name);
      const control=element('select');
      control.name=name;
      options.forEach(([key,text])=>{const option=element('option',text);option.value=key;option.selected=key===value;control.append(option)});
      wrapper.append(control);form.append(wrapper);return control;
    };
    const flag=(name,label,value)=>{
      const wrapper=element('label',null,'plugin-app-presentation-flag');
      wrapper.setAttribute('data-setting',name);
      const input=element('input');input.type='checkbox';input.name=name;input.checked=!!value;
      wrapper.append(input,element('span',' '+label));form.append(wrapper);return input;
    };
    const cat=choice('category',it('category'),['games','creative','learning','tools','other'].map(k=>[k,it(k)]),current.category);
    // The catalog groups apps differently from the box menu; show both.
    // Without a catalog entry or a declared group nothing is known.
    const listing=catalogEntries.find(item=>item.id===app.id)||(app.storeCategory?app:null);
    if(listing){
      const group=element('p',tx('store_listing_group','Group in the app catalog')+': '+storeCategoriesOf(listing).map(categoryName).join(' · '),'hint');
      group.setAttribute('data-setting','storeGroup');
      form.append(group);
    }
    const back=flag('showBackButton',it('back'),current.showBackButton);
    const sys=flag('showSystemInfo',it('system'),current.showSystemInfo);
    const full=flag('fullScreen',it('fullscreen'),current.fullScreen);
    const background=choice('background',it('background'),[['system',it('systemBackground')],['app',it('appBackground')]],current.background);
    const backgroundHint=element('small',
      lang()==='de'
      ? 'App-Hintergrund: Bilddatei im .mupiapp-Paket ablegen (z. B. assets/background.jpg) und in der App per CSS background-image einbinden. Nur innerhalb der geöffneten App, nicht auf den Startseiten-Kacheln. Für ein eigenes Kachelbild: manifest.cover (PNG/JPEG/WebP).'
      : 'App background: bundle an image with your .mupiapp (e.g. assets/background.jpg) and reference it from the app CSS. Visible inside the opened app, not on home tiles. For custom tile art use manifest.cover (PNG/JPEG/WebP).',
      'hint');
    backgroundHint.classList.add('plugin-app-info-box');
    form.append(backgroundHint);
    const gallery=flag('galleryPhotos',it('gallery'),current.galleryPhotos);
    const canShare=Array.isArray(app.permissions)&&app.permissions.includes('photo-save');
    gallery.disabled=!canShare;
    if(!canShare)gallery.checked=false;
    const galleryHint=element('small',it('galleryHint'),'hint');
    galleryHint.classList.add('plugin-app-gallery-hint');
    form.append(galleryHint);
    const save=element('button',it('save'),'primary');
    save.type='submit';form.append(save);
    form.addEventListener('submit',async event=>{
      event.preventDefault();save.disabled=true;
      try {
        await req('/api/admin/plugin-apps/'+encodeURIComponent(app.id)+'/presentation',{
          method:'PUT',headers:{'Content-Type':'application/json'},
          body:JSON.stringify({category:cat.value,showBackButton:back.checked,
            showSystemInfo:sys.checked,fullScreen:full.checked,background:background.value,
            galleryPhotos:gallery.checked})
        });
        status(it('saved'));
        await refresh();
      }catch(error){status(it('title')+': '+error.message,true);save.disabled=false}
    });
    area.append(form);
    return area;
  }
  // Host-owned per-app Admin settings. No app-owned JS is loaded into this
  // privileged document; no capability is exposed to the child/player SDK.
  function declarativeAdminSettingsEditor(app) {
    const german=lang()==='de';
    const spec=app.adminSettings;
    const area=element('details',null,'plugin-app-presentation');
    area.setAttribute('data-panel','settings');
    const heading=spec.title||(german?'App-Einstellungen':'App settings');
    const title=element('summary',heading);
    const hint=element('p',spec.description||
      (german?'Einstellungen dieser Community-App. Kein zusätzliches Login nötig. Keine Passwörter oder Zugangstoken speichern.':
        'Settings for this community app. No additional sign-in. Never store passwords or tokens.'),'hint');
    const form=element('form',null,'plugin-app-presentation-grid');
    const note=element('small','','hint');
    const button=element('button',german?'Speichern':'Save','primary');
    button.type='submit';
    const controls=new Map();
    const fields=Array.isArray(spec.fields)?spec.fields:[];
    let lastGroup=null,revision='',loaded=false;
    const url='/api/admin/plugin-apps/'+encodeURIComponent(app.id)+'/admin-settings';

    fields.forEach(field=>{
      if(field.group&&field.group!==lastGroup) {
        form.append(element('h4',field.group));
        lastGroup=field.group;
      }
      const wrap=element('label',null,'plugin-app-admin-field');
      const checkbox=field.type==='boolean';
      const input=element(field.type==='select'?'select':'input');
      input.name=field.key;
      if(checkbox) {
        input.type='checkbox';
        wrap.append(input,element('span',' '+field.label));
      } else {
        wrap.append(element('span',field.label));
        if(field.type==='integer') {
          input.type='number';
          input.step='1';
          input.min=String(Number.isSafeInteger(field.min)?field.min:-1000000);
          input.max=String(Number.isSafeInteger(field.max)?field.max:1000000);
        } else if(field.type==='string') {
          input.type='text';
          input.maxLength=Number.isSafeInteger(field.maxLength)?field.maxLength:200;
          if(Number.isSafeInteger(field.minLength))input.minLength=field.minLength;
        } else if(field.type==='select') {
          (field.options||[]).forEach(option=>{
            const opt=element('option',option.label);
            opt.value=option.value;
            input.append(opt);
          });
        }
        wrap.append(input);
      }
      if(field.help)wrap.append(element('small',field.help,'hint'));
      form.append(wrap);
      controls.set(field.key,input);
    });
    function setValues(values) {
      fields.forEach(field=>{
        const input=controls.get(field.key);
        const value=Object.prototype.hasOwnProperty.call(values,field.key)?
          values[field.key]:field.default;
        if(field.type==='boolean') input.checked=value===true;
        else input.value=String(value??'');
      });
    }
    title.addEventListener('click',async()=>{
      if(loaded)return;
      loaded=true;
      try {
        const data=await req(url);
        revision=String(data.revision||'');
        setValues(data.value||{});
        button.disabled=false;
        note.textContent='';
      }catch(error) {
        note.textContent=error.message;
        loaded=false;
      }
    });
    form.addEventListener('submit',async event=>{
      event.preventDefault();
      if(!loaded)return;
      if(!form.reportValidity())return;
      button.disabled=true;
      try {
        const value={};
        fields.forEach(field=>{
          const input=controls.get(field.key);
          if(field.type==='boolean')value[field.key]=input.checked;
          else if(field.type==='integer') {
            const n=Number(input.value);
            if(!Number.isSafeInteger(n)||input.value.trim()==='')throw Error(field.label+': '+(german?'Ganzzahl erforderlich':'Integer required'));
            value[field.key]=n;
          } else value[field.key]=input.value;
        });
        const result=await req(url,{method:'PUT',headers:{'Content-Type':'application/json'},
          body:JSON.stringify({value,expectedRevision:revision})});
        revision=String(result.revision||'');
        note.textContent=german?'Einstellungen gespeichert.':'Settings saved.';
      }catch(error) {
        note.textContent=(german?'Nicht gespeichert: ':'Not saved: ')+error.message+
          (error.message.includes('409')?(german?' · Seite neu öffnen und erneut prüfen.':' · Reload before retrying.'):'');
      }finally{button.disabled=false}
    });
    button.disabled=true;
    form.append(button,note);
    area.append(title,hint,form);
    return area;
  }
  // Host-owned per-app Admin settings. No app-owned JS is loaded into this
  // privileged document; no capability is exposed to the child/player SDK.
  function adminSettingsEditor(app) {
    if(app.adminSettings&&Array.isArray(app.adminSettings.fields)&&app.adminSettings.fields.length)
      return declarativeAdminSettingsEditor(app);
    const german=lang()==='de';
    const area=element('details',null,'plugin-app-presentation');
    area.setAttribute('data-panel','json');
    const title=element('summary',german?'Weitere Einstellungen (JSON · Erweitert)':'Additional settings (JSON · advanced)');
    const intro=element('p',german
      ?'Geschützte App-Einstellungen (JSON). Nur Administratoren können sie bearbeiten. Keine Passwörter oder Zugangstoken speichern. Für Bücher und Medien folgt eine getrennte sichere Dateiverwaltung.'
      :'Protected app settings (JSON), editable by admins only. Do not store passwords or tokens. Media/file management requires a separate secure feature.','hint');
    const editor=element('textarea');
    editor.rows=8;editor.spellcheck=false;
    editor.className='plugin-app-json-editor';
    editor.setAttribute('aria-label',german?'App-Einstellungen JSON':'App settings JSON');
    const note=element('small','','hint');
    const save=element('button',german?'Einstellungen speichern':'Save settings','primary');
    save.type='button';save.disabled=true;
    let revision='',loaded=false;
    const url='/api/admin/plugin-apps/'+encodeURIComponent(app.id)+'/admin-settings';
    note.setAttribute('role','status');
    area.append(title,intro,editor,save,note);
    title.addEventListener('click',async()=>{
      if(loaded)return;
      loaded=true;
      try {
        const data=await req(url);
        revision=String(data.revision||'');
        editor.value=JSON.stringify(data.value||{},null,2);
        save.disabled=false;
        note.textContent='';
      } catch(error) {
        note.textContent=error.message;loaded=false;
      }
    });
    save.addEventListener('click',async()=>{
      save.disabled=true;
      try {
        const value=JSON.parse(editor.value);
        if(!value||typeof value!=='object'||Array.isArray(value))throw Error(german?'JSON-Objekt erforderlich':'JSON object required');
        const result=await req(url,{method:'PUT',headers:{'Content-Type':'application/json'},
          body:JSON.stringify({value,expectedRevision:revision})});
        revision=String(result.revision||'');
        note.textContent=german?'Einstellungen gespeichert.':'Settings saved.';
      }catch(error){
        note.textContent=(german?'Nicht gespeichert: ':'Not saved: ')+error.message+
          (error.message.includes('409')?(german?' · Bitte neu öffnen.':' · Reload before retrying.'):'');
      }finally{save.disabled=false}
    });
    return area;
  }
  let autostartSaved = '', autostartReady = false, autostartBusy = false;
  function autostartMessage(text,error=false) {
    const host=byId('plugin-autostart-status');
    if(host){host.textContent=text;host.classList.toggle('error',error)}
  }
  function autostartControls() {
    const select=byId('plugin-autostart-select'),save=byId('plugin-autostart-save');
    if(!select||!save)return;
    select.disabled=!autostartReady||autostartBusy;
    save.disabled=select.disabled||select.value===autostartSaved;
  }
  async function refreshAutostart(apps) {
    const select=byId('plugin-autostart-select');
    if(!select||autostartBusy)return;
    autostartReady=false;autostartControls();
    try{
      const data=await req('/api/admin/plugin-apps/autostart');
      select.replaceChildren(new Option(lang()==='de'?'Keine – Hauptmenü':'None – Home',''));
      for(const app of apps.filter(app=>app.enabled))select.add(new Option(app.name,app.id));
      autostartSaved=String(data.app_id||'');
      select.value=autostartSaved;
      if(select.selectedIndex<0)select.value='';
      autostartReady=true;autostartMessage('');
    }catch(error){autostartMessage(tr('error')+': '+error.message,true)}
    finally{autostartControls()}
  }
  async function saveAutostart() {
    const select=byId('plugin-autostart-select');
    if(!select||!autostartReady||autostartBusy)return;
    autostartBusy=true;autostartControls();
    try{
      const data=await req('/api/admin/plugin-apps/autostart',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({app_id:select.value})});
      autostartSaved=String(data.app_id||'');select.value=autostartSaved;
      autostartMessage(lang()==='de'?'Gespeichert. Gilt ab dem nächsten Start der Touchoberfläche.':'Saved. Takes effect the next time the touch UI starts.');
    }catch(error){autostartMessage(tr('error')+': '+error.message,true)}
    finally{autostartBusy=false;autostartControls()}
  }
  // fresh: ask GitHub again instead of the copy the box keeps for minutes.
  function refresh(fresh=false) {
    if(busy || !byId('plugin-apps-catalog'))return Promise.resolve(null);
    if(refreshInFlight)return refreshInFlight;
    refreshInFlight=refreshCatalog(fresh).finally(()=>{refreshInFlight=null});
    return refreshInFlight;
  }
  async function refreshCatalog(fresh) {
    try{
      status(tr('loading'));
      await refreshPrerequisites();
      const data=await req('/api/admin/plugin-apps');
      const apps=Array.isArray(data.apps)?data.apps:[];
      await refreshAutostart(apps);
      if(typeof CustomEvent==='function')document.dispatchEvent(new CustomEvent('community-apps-list-updated',{detail:apps}));
      status(apps.length+' '+(lang()==='de'?'Apps installiert.':'apps installed.'));
      catalogStatus(ct('loading'));
      await Promise.all([refreshThemes(),refreshJob()]);
      try{
        const catalog=await req('/api/admin/plugin-apps/catalog'+(fresh?'?fresh=1':''));
        const entries=Array.isArray(catalog.apps)?catalog.apps:[];
        try{
          const ratings=await req('/api/admin/plugin-apps/catalog/ratings');
          catalogLikes=ratings.likes||{};
          catalogCounts=ratings.counts||{};
          catalogLikesReady=true;
          catalogStatus('');
        }catch(error){
          catalogLikes={};catalogCounts={};catalogLikesReady=false;
          catalogStatus(ct('likeError')+' '+error.message,true);
        }
        renderCatalog(entries,apps);
        watchJob();
      }catch(error){
        renderCatalog([],apps);
        catalogStatus(ct('unavailable')+' ('+error.message+')',true);
      }
      return apps;
    }catch(error){renderCatalog([],[]);status(tr('error')+': '+error.message,true);return null}
  }
  async function install(){
    const input = byId('plugin-apps-upload');
    const file = input && input.files && input.files[0];
    if(!file){status(tr('choose'),true);return;}
    if(!file.name.toLowerCase().endsWith('.mupiapp')){status(tr('choose'),true);return;}
    if(file.size>25*1024*1024){status('Maximum: 25 MiB',true);return;}
    const button=byId('plugin-apps-install');
    if(busy)return;
    busy=true;button.disabled=true;
    let installed=null;
    try{
      // The server validates the manifest before any installation takes place.
      status(tr('inspect'));
      const info=await req('/api/admin/plugin-apps/inspect',{method:'POST',body:file,headers:{'Content-Type':'application/octet-stream'}});
      const permissions=Array.isArray(info.permissions)?info.permissions:[];
      const details=info.name+' ('+info.id+')\n'+tr('status')+': '+info.version+'\n'+tr('approve')+'\n'+permissionConsentDetails(info);
      if(!window.confirm(details)){status('');return;}
      const form=new FormData();
      form.append('package',file,file.name);
      form.append('approved_permissions',JSON.stringify(permissions));
      // Re-validation by the server closes the gap if the uploaded file
      // changed between the preliminary inspection and the actual install.
      const result=await req('/api/admin/plugin-apps/install',{method:'POST',body:form});
      if(!result || result.id!==info.id || result.version!==info.version) throw new Error(tr('mismatch'));
      installed=result;
    }catch(err){
      // Never overwrite a failed upload with the generic "N apps installed"
      // message from refresh(), nor accidentally announce success.
      status(tr('error')+': '+err.message,true);
    }finally{busy=false;button.disabled=false;}
    if(!installed)return;
    const apps=await refresh();
    if(!apps)return; // refresh() already displays its own error
    const current=apps.find(app=>app.id===installed.id && app.version===installed.version);
    if(!current){
      status(tr('notVisible'),true);
      return;
    }
    input.value='';
    status(current.needs_setup&&!current.enabled?ct('setupFirst'):tr('installed'));
  }
  document.addEventListener('DOMContentLoaded',()=>{
    if(!byId('plugin-apps-catalog'))return;
    byId('plugin-apps-refresh')?.addEventListener('click',()=>refresh(true));
    byId('plugin-autostart-select')?.addEventListener('change',autostartControls);
    byId('plugin-autostart-save')?.addEventListener('click',saveAutostart);
    byId('plugin-apps-rating-erase')?.addEventListener('click',async()=>{
      if(!window.confirm(ct('ratingErase')))return;
      try{
        await req('/api/admin/plugin-apps/catalog/ratings/erase',{
          method:'POST',headers:{'Content-Type':'application/json'},
          body:JSON.stringify({confirm_delete:true})
        });
        await refresh();
        catalogStatus(ct('ratingEraseSuccess'));
      }catch(error){catalogStatus(ct('likeError')+' '+error.message,true)}
    });

    byId('plugin-apps-sort')?.addEventListener('change',event=>{
      catalogSort=['name','likes','category','status','published','updated'].includes(event.target.value)?event.target.value:'likes';
      renderCatalog(catalogEntries,catalogInstalled);
    });
    byId('plugin-apps-search')?.addEventListener('input',event=>{
      catalogQuery=event.target.value;renderCatalog(catalogEntries,catalogInstalled);
    });
    byId('plugin-apps-view')?.addEventListener('change',event=>{
      catalogView=['all','installed','updates'].includes(event.target.value)?event.target.value:'all';
      renderCatalog(catalogEntries,catalogInstalled);
    });
    byId('plugin-apps-update-all')?.addEventListener('click',showUpdates);
    byId('plugin-apps-install-webengine')?.addEventListener('click',()=>void repairPrerequisite('webengine'));
    byId('plugin-apps-repair-camera')?.addEventListener('click',()=>void repairPrerequisite('camera'));
    byId('plugin-apps-install')?.addEventListener('click',install);
    // Actual rendered route, after authentication and dirty-form guards.
    // Hash changes alone miss initial login and same-page navigation.
    document.addEventListener('mupibox-admin-route',event=>{
      const active=event.detail?.view==='providers'&&event.detail?.subview==='plugins';
      if(active&&!catalogPageActive)void refresh();
      catalogPageActive=active;
    });
    document.addEventListener('mupibox-admin-logout',()=>{catalogPageActive=false;catalogSession++;catalogEntries=[];catalogInstalled=[];catalogThemes={catalog:[],installed:[]};catalogJob=null;openCards.clear();renderStoreControls([],[])});
    // A direct link is handled by the authenticated route event, not here.

  });
})();