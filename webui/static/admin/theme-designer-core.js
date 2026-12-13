/* MuPiBox Theme Designer core. Shared unchanged by browser and node tests.
 * No executable content from a community package is ever evaluated.
 */
(function (global, factory) {
  const api = factory();
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  else global.MupiThemeDesignerCore = api;
})(typeof globalThis !== 'undefined' ? globalThis : this, function () {
  'use strict';
  const version = 1;
  const presets = Object.freeze({
    'modern-dark': {bg:'#0B0D11',status:'#0A0C10',panel:'#202632',card:'#141820',text:'#F7F7FA',muted:'#9AA3B2',heading:'#F7F7FA',accent:'#F59ACA',accent2:'#FFB8D8',line:'#2A313D'},
    pulse: {bg:'#07090E',status:'#0D121B',panel:'#141C29',card:'#0B1018',text:'#F5F8FF',muted:'#AAB6C8',heading:'#F5F8FF',accent:'#4DE1FF',accent2:'#A88BFF',line:'#2D3A50'},
    'mupi-kids': {bg:'#1B2F83',status:'#173B9A',panel:'#5532A8',card:'#213C93',text:'#FFFFFF',muted:'#DCE7FF',heading:'#FFF3A8',accent:'#FFD447',accent2:'#FF69B4',line:'#8FB8FF'},
    space: {bg:'#030817',status:'#071128',panel:'#111B46',card:'#09122E',text:'#EFFAFF',muted:'#A7BCEB',heading:'#76F0F6',accent:'#42E8F4',accent2:'#A06CFF',line:'#31478D'},
    ocean: {bg:'#04182A',status:'#06233A',panel:'#0B3352',card:'#072640',text:'#EAFBFF',muted:'#A6CFDE',heading:'#7DF2E6',accent:'#2FD9C9',accent2:'#FF8A6B',line:'#1F5C7E'},
    'arcade-8bit': {bg:'#1A1666',status:'#25207A',panel:'#40318D',card:'#302878',text:'#FFFFFF',muted:'#C7C2FF',heading:'#FFFFFF',accent:'#8B7DDB',accent2:'#FFCF4A',line:'#B8AFFF'},
    rainbow: {bg:'#FFFBF2',status:'#FFFFFF',panel:'#FFF0D6',card:'#FFFFFF',text:'#2B2240',muted:'#5A5068',heading:'#5B36C9',accent:'#C2255C',accent2:'#1C6FC4',line:'#F4B860'},
    classic: {bg:'#054B61',status:'#054B61',panel:'#054B61',card:'#054B61',text:'#FFFFFF',muted:'#FFFFFF',heading:'#FFFFFF',accent:'#44AFE2',accent2:'#FFFFFF',line:'#44AFE2'}
  });
  const supportedBases=Object.freeze(["modern-dark", "pulse", "arcade-8bit", "block-world", "mupi-kids", "ark-storybook", "space", "magic", "dino", "neon-arcade", "neon-grid", "neon-grid-red", "lcars", "dreamy-pastel", "kawaii-pop", "fairy-garden", "moonwalk", "web-hero", "night-guardian", "classic", "football", "ocean", "vinyl", "rainbow"]);
  const tokenLabels = Object.freeze({
    bg:'Hintergrund', status:'Statusleiste', panel:'Player & Flächen',
    card:'Karten', text:'Text', muted:'Sekundärtext',
    heading:'Überschriften', accent:'Akzent', accent2:'Zweiter Akzent',
    line:'Rahmen & Linien', focus:'Fokusring', statusAccent:'Aktive Statussymbole'
  });
  // These are exactly the Go tokenTypes entries whose value type is color.
  const allColorTokens = Object.freeze([
    'bg','status','panel','card','text','muted','accent','accentPressed',
    'accentText','accent2','line','focus','success','warning','error',
    'heading','player','playerEdge','statusEdge','statusAccent','statusText',
    'statusMuted','control','controlPressed','controlText',
    'playAccent','playAccentPressed','playAccentText','progressTrack',
    'progressFill','progressThumb','queueCard','queueActive','queueActiveText'
  ]);
  const componentFields = Object.freeze({
    'status.bar': [
      {key:'opacity',label:'Deckkraft',min:0,max:1,step:0.05,default:0.82,unit:''},
      {key:'borderWidth',label:'Rahmen',min:0,max:4,step:1,default:1,unit:' px'},
      {key:'shape',label:'Statusleistenform',options:{edge:'Durchgehend',floating:'Schwebend',icons:'Nur Symbole'}},
      {key:'shadow',label:'Schatten',options:{none:'Keiner',soft:'Dezent',deep:'Tief',glow:'Leuchten'}}
    ],
    'navigation.bar': [
      {key:'gap',label:'Abstand zum Zurück-Button',min:4,max:18,step:1,default:8,unit:' px'},
      {key:'titleSize',label:'Titelgröße',min:14,max:29,step:1,default:18,unit:' px'}
    ],
    'navigation.back': [{key:'radius',label:'Rundung',min:0,max:2,step:0.05,default:1,unit:' ×'}],
    'home.heading': [
      {key:'size',label:'Überschrift',min:16,max:30,step:1,default:19,unit:' px'},
      {key:'gap',label:'Abstand zu Kacheln',min:4,max:20,step:1,default:8,unit:' px'}
    ],
    'home.card': [
      {key:'spacing',label:'Abstand der Karten',min:8,max:32,step:1,default:14,unit:' px'},
      {key:'coverInset',label:'Cover-Abstand zum Rahmen',min:0,max:16,step:1,default:0,unit:' px'},
      {key:'coverFit',label:'Cover-Anpassung',options:{crop:'Fläche füllen (zuschneiden)',contain:'Ganzes Cover einpassen'}},
      {key:'clipCover',label:'Cover an Kartenform abschneiden',options:{true:'Ja, Rundungen übernehmen',false:'Nein, eckiges Cover'}}
    ],
    'media.coverflow': [
      {key:'tiltDegrees',label:'Perspektivwinkel',min:0,max:70,step:1,default:60,unit:'°'},
      {key:'overlap',label:'Überlappung',min:0,max:0.65,step:0.01,default:0.55,unit:''},
      {key:'sideScale',label:'Größe seitlicher Karten',min:0.7,max:1,step:0.01,default:0.82,unit:' ×'},
      {key:'sideOpacity',label:'Deckkraft seitlicher Karten',min:0.55,max:1,step:0.01,default:0.70,unit:''},
      {key:'snapMs',label:'Übergangszeit',min:50,max:450,step:10,default:180,unit:' ms'},
      {key:'cardRatio',label:'Kartenbreite',min:0.65,max:1,step:0.01,default:0.8,unit:' ×'}
    ],
    'media.list': [
      {key:'spacing',label:'Abstand der Listeneinträge',min:4,max:24,step:1,default:8,unit:' px'},
      {key:'rowHeight',label:'Zeilenhöhe',min:78,max:125,step:1,default:78,unit:' px'},
      {key:'titleSize',label:'Schriftgröße',min:12,max:26,step:1,default:15,unit:' px'}
    ],
    'player.cover': [{key:'radius',label:'Cover-Rundung',min:0,max:2,step:0.05,default:1,unit:' ×'}]
  });
  const visualTargets = Object.freeze([
    'background','status.bar','navigation.bar','navigation.back','home.heading',
    'home.card','media.list','media.coverflow','player.surface',
    'player.cover','player.transport','dialog','icons'
  ]);
  const cornerTargets = Object.freeze([
    'status.bar','navigation.back','home.card','media.list','media.coverflow',
    'player.surface','player.cover','player.transport','dialog'
  ]);
  const cornerDefaults = Object.freeze({
    'status.bar':0,'navigation.back':10,'home.card':12,'media.list':12,
    'media.coverflow':12,'player.surface':18,'player.cover':18,
    'player.transport':15,'dialog':18
  });
  const cornerLabels = Object.freeze({
    topLeft:'Oben links',topRight:'Oben rechts',
    bottomRight:'Unten rechts',bottomLeft:'Unten links'
  });
  const componentNames = Object.freeze({
    background:'Hintergrund', 'status.bar':'Statusleiste', 'navigation.bar':'Navigation',
    'navigation.back':'Zurück', 'home.heading':'Überschriften','home.card':'Startkacheln',
    'media.coverflow':'Coverflow','media.list':'Medienlisten',
    'player.surface':'Player','player.cover':'Player-Cover',
    'player.transport':'Player-Steuerung',dialog:'Dialoge',decoration:'Dekorationen',icons:'Eigene Icons'
  });
  // Alias map mirrors the host's semantic component-to-token contract.
  // Needed when loading an existing .mupitheme that placed a setting in
  // tokens rather than components. One setting must never be encoded twice.
  const componentAliases = Object.freeze({
    'status.bar':{background:'status',border:'statusEdge',text:'statusText',
      muted:'statusMuted',accent:'statusAccent',opacity:'statusAlpha',
      borderWidth:'statusBorderWidth',shape:'statusShape',shadow:'statusShadow'},
    'media.card':{background:'card',borderWidth:'cardBorder',borderStyle:'cardBorderStyle'},
    'player.surface':{background:'player',border:'playerEdge',heading:'heading'},
    'player.progress':{track:'progressTrack',fill:'progressFill',thumb:'progressThumb'},
    'player.transport':{background:'control',pressed:'controlPressed',
      text:'controlText',primary:'playAccent',primaryPressed:'playAccentPressed',
      primaryText:'playAccentText'},
    'player.queue':{background:'queueCard',active:'queueActive',activeText:'queueActiveText'},
    'navigation.bar':{gap:'navigationBarGap',titleSize:'navigationTitleSize'},
    'navigation.back':{radius:'navigationBackRadius'},
    'media.list':{spacing:'mediaListSpacing',rowHeight:'mediaListRowHeight',titleSize:'mediaListTitleSize'},
    'player.cover':{radius:'playerCoverRadius'},
    'home.heading':{size:'homeHeadingSize',gap:'homeHeadingGap'},
    'home.card':{spacing:'homeCardSpacing'},
    'media.coverflow':{tiltDegrees:'coverflowTiltDegrees',overlap:'coverflowOverlap',
      sideScale:'coverflowSideScale',sideOpacity:'coverflowSideOpacity',
      snapMs:'coverflowSnapMs',cardRatio:'coverflowCardRatio'}
  });
  const iconLabels = Object.freeze({
    'navigation.back':'Zurück-Pfeil','player.play':'Wiedergabe',
    'player.pause':'Pause','player.previous':'Vorheriger Titel','player.next':'Nächster Titel',
    'player.volume':'Lautstärke','player.microphone':'Mikrofon'
  });
  const imagePath = Object.freeze({
    'background':'assets/designer/background.png',
    'navigation.back':'assets/designer/back.png',
    'player.play':'assets/designer/play.png','player.pause':'assets/designer/pause.png',
    'player.previous':'assets/designer/previous.png','player.next':'assets/designer/next.png',
    'player.volume':'assets/designer/volume.png','player.microphone':'assets/designer/microphone.png'
  });
  const legalFonts = Object.freeze({
    'DejaVu Sans':'DejaVu Sans',Fredoka:'Fredoka',Sniglet:'Sniglet', 'Comic Neue':'Comic Neue',
    'Bubblegum Sans':'Bubblegum Sans','Patrick Hand':'Patrick Hand',
    Kalam:'Kalam',Rajdhani:'Rajdhani','Chakra Petch':'Chakra Petch',
    Audiowide:'Audiowide',Silkscreen:'Silkscreen'
  });
  const selectFields = Object.freeze({
    'status.bar.shape':'statusShape', 'status.bar.shadow':'statusShadow',
    'status.bar.opacity':'statusAlpha', 'status.bar.borderWidth':'statusBorderWidth'
  });
  const compColorKeys = Object.freeze({
    'background':['bg','panel','card'],
    'status.bar':['status','statusAccent','text','line'],
    'navigation.bar':['heading','text','line'],
    'home.heading':['heading','accent','text'],
    'home.card':['card','line','text','muted'],
    'media.coverflow':['card','line','text','accent'],
    'media.list':['card','panel','text','muted','line','accent'],
    'player.surface':['panel','text','muted','accent','line'],
    'player.cover':['panel','line'],
    'player.transport':['accent','accent2','text','card','line'],
    'decoration':['bg','accent'],
    'icons':['text','accent']
  });
  const fresh = () => ({
    schema:version,id:'community.mein-theme',name:'Mein MuPiBox Theme',
    version:'1.0.0',extends:'modern-dark',author:'',description:'',license:'',
    tokens:{...presets['modern-dark'],focus:'#F59ACA',statusAccent:'#F59ACA',radius:1,font:'DejaVu Sans'},
    components:{
      'status.bar':{opacity:0.82,borderWidth:1,shape:'edge',shadow:'soft'},
      'navigation.bar':{gap:8,titleSize:18},
      'navigation.back':{radius:1},
      'home.heading':{size:19,gap:8},
      'home.card':{spacing:14,coverInset:0,coverFit:'crop',clipCover:true},
      'media.coverflow':{tiltDegrees:60,overlap:0.55,sideScale:0.82,sideOpacity:0.7,snapMs:180,cardRatio:0.8},
      'media.list':{spacing:8,rowHeight:78,titleSize:15},
      'player.cover':{radius:1}
    },icons:{},assets:{},decorations:[],visuals:{},colorAlphas:{},files:{}
  });
  const clone = value => JSON.parse(JSON.stringify(value));
  function numberInRange(value,min,max) {
    return typeof value==='number' && Number.isFinite(value) && value>=min && value<=max;
  }
  function color(value) {return typeof value==='string' && /^#[0-9a-fA-F]{6}$/.test(value)}
  function safePath(value){return typeof value==='string' && /^assets\/[a-zA-Z0-9_/-]+\.(?:png|jpg|jpeg|webp)$/i.test(value) && !value.includes('..') && !value.includes('//')}
  function sanitizeState(raw) {
    if (!raw || typeof raw !== 'object') return fresh();
    const state=fresh();
    for(const name of ['id','name','version','extends','author','description','license'])
      if(typeof raw[name]==='string')state[name]=raw[name].slice(0,name==='description'?500:100);
    if(!supportedBases.includes(state.extends))state.extends='modern-dark';
    for(const [key,value] of Object.entries(raw.tokens||{})) {
      if(/^[a-zA-Z][A-Za-z0-9]{0,60}$/.test(key) &&
         ((typeof value==='string'&&value.length<=80)||
          (typeof value==='number'&&Number.isFinite(value)&&Math.abs(value)<=500)||
          typeof value==='boolean'))state.tokens[key]=value;
      if(Object.prototype.hasOwnProperty.call(tokenLabels,key)&&color(value))state.tokens[key]=value;
      else if(key==='radius'&&numberInRange(value,0,2))state.tokens.radius=value;
      else if(key==='font'&&Object.prototype.hasOwnProperty.call(legalFonts,value))state.tokens.font=value;
    }
    for(const [key,alpha] of Object.entries(raw.colorAlphas||{})){
      if(allColorTokens.includes(key)&&numberInRange(alpha,0,1))state.colorAlphas[key]=alpha;
    }
    for(const [comp,values] of Object.entries(raw.components||{})){
      if(!/^[a-z]+(?:\.[a-z]+)+$/.test(comp)||!values||typeof values!=='object'||Array.isArray(values))continue;
      for(const [key,value] of Object.entries(values)){
        if(!/^[a-zA-Z][A-Za-z0-9]{0,40}$/.test(key))continue;
        if(!((typeof value==='number'&&Number.isFinite(value)&&Math.abs(value)<=500)||
             (typeof value==='string'&&value.length<=100)||
              typeof value==='boolean'))continue;
        if(!state.components[comp])state.components[comp]={};
        state.components[comp][key]=value;
      }
    }
    // Promote flat legacy values to the new editor component when absent in
    // the source components, before fallback defaults are applied.
    for(const [comp,mapping] of Object.entries(componentAliases)){
      for(const [field,token] of Object.entries(mapping)){
        if(raw.tokens?.[token] === undefined ||
          raw.components?.[comp]?.[field] !== undefined)continue;
        if(!state.components[comp])state.components[comp]={};
        state.components[comp][field]=raw.tokens[token];
      }
    }
    for(const [comp,fields] of Object.entries(componentFields)) {
      for(const field of fields) {
        const v=raw.components?.[comp]?.[field.key];
        if(field.options&&Object.prototype.hasOwnProperty.call(field.options,v) &&
           (field.key!=='clipCover'||typeof v==='boolean'))state.components[comp][field.key]=v;
        else if(field.min!==undefined&&numberInRange(v,field.min,field.max))state.components[comp][field.key]=v;
      }
    }
    const decorations=Array.isArray(raw.decorations)?raw.decorations.slice(0,32):[];
    for(const d of decorations) {
      if(!d||!['rect','ellipse','image'].includes(d.type))continue;
      if(!numberInRange(d.x,-200,800)||!numberInRange(d.y,-200,480)||
         !numberInRange(d.width,4,800)||!numberInRange(d.height,4,480)||
         !numberInRange(d.opacity,0,1)||!numberInRange(d.rotation,-180,180))continue;
      if(d.type!=='image'&&!color(d.color))continue;
      if(d.type==='image'&&!safePath(d.asset))continue;
      const item=clone(d);
      if(item.type==='image')delete item.colorOpacity;
      else if(!numberInRange(item.colorOpacity,0,1))delete item.colorOpacity;
      state.decorations.push(item);
    }
    for(const [target,visual] of Object.entries(raw.visuals||{})){
      if(!visualTargets.includes(target)||!visual||typeof visual!=='object'||Array.isArray(visual))continue;
      const normalized={};
      if(numberInRange(visual.opacity,0,1))normalized.opacity=visual.opacity;
      if(cornerTargets.includes(target)){
        for(const key of Object.keys(cornerLabels))
          if(numberInRange(visual[key],0,80))normalized[key]=visual[key];
        if(numberInRange(visual.borderWidth,0,8))normalized.borderWidth=visual.borderWidth;
        if(color(visual.borderColor))normalized.borderColor=visual.borderColor;
        if(numberInRange(visual.borderOpacity,0,1))normalized.borderOpacity=visual.borderOpacity;
      }
      if(Object.keys(normalized).length)state.visuals[target]=normalized;
    }
    for(const [slot,file] of Object.entries(raw.icons||{}))
      if(iconLabels[slot]&&safePath(file)&&/\.(?:png|webp)$/i.test(file))state.icons[slot]=file;
    for(const key of ['background','coverPlaceholder','mascotAwake','mascotSleeping'])
      if(safePath(raw.assets?.[key]))state.assets[key]=raw.assets[key];
    // Preserve imported night variants through the editor. The package validator
    // checks the schedule, palette and referenced assets again on export.
    if(raw.night && typeof raw.night==='object')state.night=clone(raw.night);
    if(safePath(raw.assets?.splash))state.assets.splash=raw.assets.splash;
    for(const [path,content] of Object.entries(raw.files||{}))
      if(safePath(path)&&typeof content==='string'&&content.length<6*1024*1024)state.files[path]=content;
    return state;
  }
  function validateForExport(state) {
    if(!/^[a-z][a-z0-9-]*(?:\.[a-z0-9-]+)+$/.test(state.id)||state.id.length>100)
      throw Error('Die Theme-ID muss wie „community.mein-theme“ aussehen.');
    if(!state.name.trim()||state.name.length>100)throw Error('Bitte einen Theme-Namen angeben.');
    if(!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(state.version))
      throw Error('Die Version muss beispielsweise „1.0.0“ lauten.');
    if(!supportedBases.includes(state.extends))throw Error('Unbekanntes Basis-Theme.');
    for(const [key,alpha] of Object.entries(state.colorAlphas||{}))
      if(!allColorTokens.includes(key)||!numberInRange(alpha,0,1))
        throw Error('Ungültige Farbtransparenz für '+key);
    for(const layer of state.decorations)
      if(layer.colorOpacity!==undefined && (layer.type==='image'||!numberInRange(layer.colorOpacity,0,1)))
        throw Error('Ungültige Füllfarben-Transparenz');
    for(const [target,visual] of Object.entries(state.visuals||{})){
      if(!visualTargets.includes(target)||!visual||typeof visual!=='object')
        throw Error('Ungültiger Darstellungsbereich: '+target);
      const allowed=['opacity'];
      if(cornerTargets.includes(target))
        allowed.push(...Object.keys(cornerLabels),'borderWidth','borderColor','borderOpacity');
      for(const [key,value] of Object.entries(visual)){
        if(!allowed.includes(key))throw Error('Unbekannte Darstellungseigenschaft: '+key);
        if(key==='borderColor'&&!color(value))throw Error('Ungültige Rahmenfarbe');
        if((key==='opacity'||key==='borderOpacity')&&!numberInRange(value,0,1))throw Error('Ungültige Deckkraft');
        if(Object.hasOwn(cornerLabels,key)&&!numberInRange(value,0,80))throw Error('Ungültige Eckrundung');
        if(key==='borderWidth'&&!numberInRange(value,0,8))throw Error('Ungültige Rahmenbreite');
      }
    }
    if(state.decorations.length>32)throw Error('Maximal 32 Dekorationen erlaubt.');
    if(state.decorations.filter(d=>d.type==='image').length>6)throw Error('Maximal sechs Bilddekorationen erlaubt.');
    if(Object.keys(state.icons).length>7)throw Error('Maximal sieben Icons erlaubt.');
    if(state.description.length>500||state.author.length>100||state.license.length>100)throw Error('Die Metadaten sind zu lang.');
    if(!legalFonts[state.tokens.font])throw Error('Unbekannte Schriftfamilie.');
    for(const [component,fields] of Object.entries(componentFields))
      for(const field of fields) {
        const value=state.components[component][field.key];
        if(field.options ? (!Object.prototype.hasOwnProperty.call(field.options,value) ||
            (field.key==='clipCover'&&typeof value!=='boolean')) : !numberInRange(value,field.min,field.max))
          throw Error('Ungültiger Wert: '+component+'.'+field.key);
      }
    return true;
  }
  function prepareExport(state, previewBase64='') {
    validateForExport(state);
    const files={}, referenced=new Set();
    const assets={...state.assets};
    const icons={...state.icons};
    for(const name of Object.values(icons))referenced.add(name);
    for(const name of Object.values(assets))if(name)referenced.add(name);
    for(const name of Object.values(state.night?.assets||{}))if(name)referenced.add(name);
    for(const d of state.decorations)if(d.type==='image')referenced.add(d.asset);
    for(const name of referenced){
      if(!safePath(name)||typeof state.files[name]!=='string')
        throw Error('Es fehlt eine Bilddatei für: '+name);
      files[name]=state.files[name];
    }
    if(previewBase64) files['assets/designer/preview.png']=previewBase64;
    const tokens=clone(state.tokens),components=clone(state.components);
    // Component-specific values have precedence over flat aliases.
    // Remove duplicates to satisfy Go's strict package validator.
    for(const [component,aliases] of Object.entries(componentAliases))
      for(const [field,token] of Object.entries(aliases))
        if(components[component]?.[field]!==undefined)delete tokens[token];
    return {
      id:state.id.trim(),name:state.name.trim(),version:state.version,
      extends:state.extends,author:state.author,description:state.description,license:state.license,
      tokens,components,
      icons,assets,decorations:clone(state.decorations),visuals:clone(state.visuals),
      ...(state.night ? {night:clone(state.night)} : {}),colorAlphas:clone(state.colorAlphas),files
    };
  }
  function geometryForCoverflow(tokens, distance){
    const c=tokens['media.coverflow']||{};
    const angle=Number(c.tiltDegrees??60),side=Number(c.sideScale??.82),fade=Number(c.sideOpacity??.70);
    const d=Math.max(-1,Math.min(1,distance));
    return {rotate:-angle*d,scale:1-(1-side)*Math.abs(d),opacity:1-(1-fade)*Math.abs(d)};
  }
  return {fresh,clone,sanitizeState,validateForExport,prepareExport,geometryForCoverflow,
    presets,componentFields,componentNames,tokenLabels,compColorKeys,iconLabels,
    imagePath,legalFonts,allColorTokens,supportedBases,componentAliases,visualTargets,cornerTargets,cornerDefaults,cornerLabels,safePath,color};
});
