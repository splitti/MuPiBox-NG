/* Graphical, local-first MuPiBox NG community theme designer.
 * No user-created QML/CSS/JS is executed; only host allowlisted tokens,
 * images and component settings can enter an exported package.
 */
(() => {
  'use strict';
  const C=window.MupiThemeDesignerCore;
  if(!C){document.body.textContent='Theme Designer kann nicht geladen werden.';return}
  const $=id=>document.getElementById(id);
  const LIST_KEY='mupibox-designer-draft-v1';
  const MAX_DRAFT_BYTES=13*1024*1024;
  let state=C.fresh(),selection='background',screen='home',layerIndex=-1;
  let past=[],future=[],locked=false,saveTimer=0,drag=null;
  let objectViewURL='';
  const storeDraft=()=>{
    try {
      const raw=JSON.stringify(state);
      if(raw.length<MAX_DRAFT_BYTES)localStorage.setItem(LIST_KEY,raw);
    }catch(e){status('Der Browser-Speicher ist voll. Entwurf bitte als Datei sichern.',true)}
  };
  const status=(message,error=false)=>{const el=$('td-status');el.textContent=message;el.style.color=error?'#ffbcbc':'#b8eadb'};
  const getComponent=(key)=>state.components[key]||{};
  const clamp=(num,min,max)=>Math.max(min,Math.min(max,Number(num)));
  const css=(el,key,value)=>el.style.setProperty(key,String(value));
  const labeled=(tag,text,cls='')=>{const e=document.createElement(tag);e.textContent=text;if(cls)e.className=cls;return e};
  function history(){
    if(locked)return;
    past.push(C.clone(state));if(past.length>45)past.shift();
    future=[];
  }
  function commit(render=true){
    if(render)refresh();
    clearTimeout(saveTimer);
    saveTimer=setTimeout(storeDraft,350);
    status('Entwurf geändert · nur lokal im Browser');
  }
  function update(fn){
    history();fn();commit();
  }
  function undo(){
    if(!past.length)return;
    future.push(C.clone(state));state=past.pop();refresh();storeDraft();status('Letzte Änderung zurückgenommen');
  }
  function redo(){
    if(!future.length)return;
    past.push(C.clone(state));state=future.pop();refresh();storeDraft();status('Änderung wiederhergestellt');
  }
  function setSelection(part,index=-1){
    selection=part;layerIndex=index;
    document.querySelectorAll('#td-component-list [data-select]').forEach(b=>b.classList.toggle('active',b.dataset.select===part));
    renderProperties();renderDecorations();$('td-screen-heading').textContent={
      home:'Startseite',list:'Medienliste',coverflow:'Coverflow',player:'Player',dialog:'Dialog'
    }[screen]||screen;
  }
  function setScreen(view){
    screen=view;
    $('td-display').dataset.view=view;
    document.querySelectorAll('#td-views [data-view]').forEach(b=>b.classList.toggle('active',b.dataset.view===view));
    const map={home:'home.card',list:'media.list',coverflow:'media.coverflow',player:'player.surface',dialog:'status.bar'};
    const allowed={
      home:['background','status.bar','navigation.bar','home.heading','home.card','decoration','icons'],
      list:['background','status.bar','navigation.bar','navigation.back','media.list','decoration','icons'],
      coverflow:['background','status.bar','navigation.bar','navigation.back','media.coverflow','decoration','icons'],
      player:['background','status.bar','navigation.bar','navigation.back','player.surface','player.cover','player.transport','decoration','icons'],
      dialog:['background','status.bar','decoration','icons']
    };
    if(!allowed[view].includes(selection))setSelection(map[view]); else refresh();
  }
  function getAsset(name){
    if(!name||!C.safePath(name))return '';
    const value=state.files[name];
    if(typeof value!=='string'||!value.length)return '';
    const ext=name.split('.').pop().toLowerCase();
    const mime=ext==='jpg'||ext==='jpeg'?'image/jpeg':ext==='webp'?'image/webp':'image/png';
    if(!/^[A-Za-z0-9+/]*={0,2}$/.test(value)||value.length>6*1024*1024)return '';
    return 'data:'+mime+';base64,'+value;
  }
  function refresh(){
    syncMetadata();
    paintPreview();
    renderProperties();
    renderDecorations();
  }
  function syncMetadata(){
    for(const [id,k] of [['td-name','name'],['td-id','id'],['td-version','version'],
      ['td-base','extends'],['td-author','author'],['td-description','description'],['td-license','license']]){
      const node=$(id);
      if(document.activeElement!==node)node.value=state[k];
    }
  }
  function colorToCSS(hex,opacity=1){
    if(!C.color(hex))return hex;
    if(opacity>=1)return hex;
    return 'rgba('+parseInt(hex.slice(1,3),16)+','+
      parseInt(hex.slice(3,5),16)+','+parseInt(hex.slice(5,7),16)+','+opacity+')';
  }
  const toCSSSize=(size,mult)=>size*mult+'px';
  function paintPreview(){
    const el=$('td-display'),t=state.tokens,c=state.components;
    const unit=el.clientWidth/800 || 1;
    const colors={bg:'--td-bg',status:'--td-status',panel:'--td-panel',
      card:'--td-card',text:'--td-text',muted:'--td-muted',
      heading:'--td-heading',accent:'--td-accent',accent2:'--td-accent2',
      line:'--td-line'};
    for(const [key,value] of Object.entries(colors))
      css(el,value,colorToCSS(t[key],state.colorAlphas[key]??1));
    css(el,'--td-font',JSON.stringify(t.font||'DejaVu Sans')+',system-ui,sans-serif');
    css(el,'--td-radius',(12*Number(t.radius||0))*unit+'px');
    css(el,'--td-heading-size',(c['home.heading'].size)*unit+'px');
    css(el,'--td-heading-gap',(c['home.heading'].gap)*unit+'px');
    css(el,'--td-card-gap',(c['home.card'].spacing)*unit+'px');
    css(el,'--td-cover-inset',(c['home.card'].coverInset)*unit+'px');
    const fit=c['home.card'].coverFit || 'crop', clip=c['home.card'].clipCover!==false;
    el.dataset.homeCoverFit=fit;
    el.dataset.homeCoverClip=clip?'true':'false';
    css(el,'--td-nav-gap',(c['navigation.bar'].gap)*unit+'px');
    css(el,'--td-nav-size',(c['navigation.bar'].titleSize)*unit+'px');
    css(el,'--td-back-radius',(12*c['navigation.back'].radius)*unit+'px');
    css(el,'--td-list-gap',(c['media.list'].spacing)*unit+'px');
    css(el,'--td-list-height',((c['media.list'].rowHeight-10)*unit)+'px');
    css(el,'--td-list-title',(c['media.list'].titleSize)*unit+'px');
    css(el,'--td-player-radius',(18*c['player.cover'].radius)*unit+'px');
    css(el,'--td-status-alpha',(c['status.bar'].opacity*100)+'%');
    const statusEl=el.querySelector('.td-status');
    statusEl.dataset.shape=c['status.bar'].shape;
    const img=getAsset(state.assets.background);
    el.querySelector('.td-wallpaper').style.backgroundImage=img?'url("'+img+'")':'none';
    const back=el.querySelector('#td-back-icon');
    const backImage=getAsset(state.icons['navigation.back']);
    back.replaceChildren();
    if(backImage){const image=document.createElement('img');image.src=backImage;image.alt='';back.append(image)}
    else back.textContent='‹';
    for(const icon of el.querySelectorAll('[data-icon]')){
      const slot=icon.dataset.icon;
      const url=getAsset(state.icons[slot]);
      icon.replaceChildren();
      if(url){const image=document.createElement('img');image.src=url;image.alt='';icon.append(image)}
      else icon.textContent=({'player.play':'▶','player.pause':'Ⅱ',
        'player.previous':'◀◀','player.next':'▶▶','player.volume':'♪'})[slot]||'♪';
    }
    renderVisualStyles();
    renderCoverflow();
  }
  function renderCoverflow(){
    const root=$('td-flow'),c=getComponent('media.coverflow');
    css(root,'--td-flow-speed',c.snapMs+'ms');
    const unit=$('td-display').clientWidth/800||1;
    const parentWidth=root.clientWidth||640;
    const height=root.clientHeight||270;
    const cardWidth=height*c.cardRatio*.85;
    css(root,'--td-flow-width',cardWidth+'px');
    for(const card of root.querySelectorAll('.td-flow-card')){
      const n=Number(card.dataset.step),abs=Math.abs(n);
      const geo=C.geometryForCoverflow(state.components,n);
      // Overlap dictates how much of the side card is visible.
      const delta=cardWidth*(1-c.overlap);
      const x=n*delta;
      card.style.left='calc(50% - '+cardWidth/2+'px)';
      card.style.transform='translateX('+x+'px) rotateY('+geo.rotate+'deg) scale('+
        (1-abs*(1-c.sideScale))+')';
      card.style.opacity=Math.max(.10,1-abs*(1-c.sideOpacity))*(state.visuals['media.coverflow']?.opacity??1);
      card.style.zIndex=String(10-abs);
    }
  }
  // Every editable visual maps to a corresponding fixed native surface.
  // Border/alpha are applied to the fill, so text and touch affordances stay
  // legible (a transparent card must not make its title disappear).
  function renderVisualStyles(){
    const display=$('td-display');
    const unit=display.clientWidth/800||1;
    const targetSelectors={
      'background':['.td-wallpaper'],
      'status.bar':['.td-status'],
      'navigation.bar':['.td-nav'],
      'navigation.back':['.td-back-icon'],
      'home.heading':['.td-heading'],
      'home.card':['.td-card','.td-mini-cards div'],
      'media.list':['.td-list-row'],
      'media.coverflow':['.td-flow-card'],
      'player.surface':['.td-player'],
      'player.cover':['.td-player-cover'],
      'player.transport':['.td-player-controls span'],
      'dialog':['.td-modal-preview'],
      'icons':['.td-back-icon img','.td-player-controls img']
    };
    const fillColors={
      'status.bar':'var(--td-status)',
      'navigation.back':'var(--td-card)',
      'home.card':'var(--td-card)',
      'media.list':'var(--td-card)',
      'media.coverflow':'var(--td-card)',
      'player.surface':'var(--td-panel)',
      'player.transport':'var(--td-card)',
      'dialog':'var(--td-panel)'
    };
    for(const [scope,selectors] of Object.entries(targetSelectors)){
      const st=state.visuals[scope]||{},corner=C.cornerDefaults[scope]||0;
      for(const sel of selectors){
        for(const el of display.querySelectorAll(sel)){
          if(scope==='home.card' && el.classList.contains('td-card')){
            el.style.overflow=state.components['home.card'].clipCover!==false?'hidden':'visible';
          }
          // Reset when a user deletes an explicit override.
          el.style.opacity='';
          el.style.borderRadius='';
          el.style.borderWidth='';
          el.style.borderColor='';
          el.style.backgroundColor='';
          if(scope==='background'){
            if(st.opacity!==undefined)el.style.opacity=st.opacity;
            continue;
          }
          if(scope==='icons'||scope==='home.heading'||scope==='navigation.bar'){
            if(st.opacity!==undefined)el.style.opacity=st.opacity;
            continue;
          }
          if(st.opacity!==undefined){
            // Compose with the status bar's pre-existing alpha.
            const opacity=(scope==='status.bar' ? state.components['status.bar'].opacity : 1)*st.opacity;
            const fill=fillColors[scope];
            if(fill)el.style.backgroundColor='color-mix(in srgb,'+fill+' '+(opacity*100)+'%,transparent)';
            else el.style.opacity=st.opacity;
          }
          if(C.cornerTargets.includes(scope)){
            if(Object.keys(C.cornerLabels).some(k=>st[k]!==undefined)){
              const radii=['topLeft','topRight','bottomRight','bottomLeft'].map(k=>
                ((st[k]??corner)*unit)+'px');
              el.style.borderRadius=radii.join(' ');
            }
            if(st.borderWidth!==undefined)el.style.borderWidth=(st.borderWidth*unit)+'px';
            if(st.borderColor!==undefined || st.borderOpacity!==undefined)
              el.style.borderColor=colorToCSS(st.borderColor||state.tokens.line,st.borderOpacity??1);
          }
          if(scope==='player.cover'&&st.opacity!==undefined)
            el.style.opacity=st.opacity;
          if(scope==='media.coverflow'&&st.opacity!==undefined)
            el.style.opacity=st.opacity;
        }
      }
    }
  }

  function renderDecorations(){
    const holder=$('td-decorations');
    const fragment=document.createDocumentFragment();
    for(let i=0;i<state.decorations.length;i++){
      const d=state.decorations[i],el=document.createElement('div');
      el.className='td-decoration'+(selection==='decoration'&&layerIndex===i?' active':'');
      el.dataset.index=String(i);el.dataset.type=d.type;
      el.style.left=(100*d.x/800)+'%';el.style.top=(100*d.y/480)+'%';
      el.style.width=(100*d.width/800)+'%';el.style.height=(100*d.height/480)+'%';
      el.style.transform='rotate('+d.rotation+'deg)';el.style.opacity=d.opacity;
      if(d.type==='image'){
        const data=getAsset(d.asset);
        if(data){const img=document.createElement('img');img.src=data;img.alt='Dekoration';el.append(img)}
      }else el.style.backgroundColor=colorToCSS(d.color,d.colorOpacity??1);
      el.title='Dekoration '+(i+1)+' – ziehen zum Verschieben';
      fragment.append(el);
    }
    holder.replaceChildren(fragment);
  }
  function group(title){
    const g=document.createElement('div');g.className='td-property-group';
    g.append(labeled('h3',title));$('td-properties').append(g);return g;
  }
  function controlLabel(text){return labeled('span',text)}
  function colorControl(host,key,label){
    const block=labeled('div','','td-color-control');
    const node=labeled('label','', 'td-color-field');
    const info=document.createElement('span');
    info.append(controlLabel(label),labeled('small',state.tokens[key]||''));
    const input=document.createElement('input');
    input.type='color';input.value=state.tokens[key]||'#ffffff';
    input.dataset.token=key;input.setAttribute('aria-label',label);
    input.addEventListener('pointerdown',()=>history(),{once:true});
    input.addEventListener('input',()=>{
      state.tokens[key]=input.value.toUpperCase();
      info.querySelector('small').textContent=state.tokens[key];paintPreview()
    });
    input.addEventListener('change',()=>{
      state.tokens[key]=input.value.toUpperCase();commit()
    });
    node.append(info,input);block.append(node);
    const range=labeled('div','','td-color-opacity');
    const title=labeled('div','','td-field-row');
    const output=labeled('output',Math.round((state.colorAlphas[key]??1)*100)+' %');
    title.append(labeled('span','Farbdeckkraft'),output);
    const slider=document.createElement('input');
    slider.type='range';slider.min=0;slider.max=100;slider.step=1;
    slider.value=Math.round((state.colorAlphas[key]??1)*100);
    slider.dataset.tokenAlpha=key;slider.setAttribute('aria-label',label+' – Farbdeckkraft');
    slider.addEventListener('pointerdown',()=>history(),{once:true});
    slider.addEventListener('keydown',()=>history(),{once:true});
    slider.addEventListener('input',()=>{
      state.colorAlphas[key]=Number(slider.value)/100;
      output.textContent=slider.value+' %';paintPreview();storeDraft()
    });
    slider.addEventListener('change',()=>commit());
    range.append(title,slider);block.append(range);
    host.append(block);
  }
  function numericControl(host,component,field){
    const wrapper=labeled('div','','td-field');
    const line=labeled('div','','td-field-row');
    const label=labeled('label',field.label);
    const output=labeled('output',String(getComponent(component)[field.key])+field.unit);
    line.append(label,output);
    const input=document.createElement('input');input.type='range';
    input.min=String(field.min);input.max=String(field.max);input.step=String(field.step);
    input.value=String(getComponent(component)[field.key]);
    input.setAttribute('aria-label',field.label);
    input.addEventListener('pointerdown',()=>history(),{once:true});
    input.addEventListener('keydown',()=>history(),{once:true});
    input.addEventListener('input',()=>{
      state.components[component][field.key]=Number(input.value);
      output.textContent=input.value+field.unit;
      paintPreview();
      storeDraft();
    });
    input.addEventListener('change',()=>{commit();});
    wrapper.append(line,input);host.append(wrapper);
  }
  function selectControl(host,component,field){
    const label=labeled('label',field.label);
    const select=document.createElement('select');
    for(const [value,text] of Object.entries(field.options)){
      const opt=document.createElement('option');opt.value=value;opt.textContent=text;select.append(opt)
    }
    select.value=String(getComponent(component)[field.key]);
    select.addEventListener('change',()=>update(()=>
      state.components[component][field.key]=field.key==='clipCover' ? select.value==='true' : select.value));
    label.append(select);host.append(label);
  }
  function fontControl(host){
    const label=labeled('label','Schriftfamilie');
    const select=document.createElement('select');
    for(const name of Object.keys(C.legalFonts)){
      const option=document.createElement('option');option.value=name;option.textContent=name;select.append(option);
    }
    select.value=state.tokens.font;
    select.addEventListener('change',()=>update(()=>state.tokens.font=select.value));
    label.append(select);host.append(label);
    const sample=labeled('div','Aa Bb 123 – Eine kleine Sternenreise','td-font-sample');
    sample.style.fontFamily='"'+state.tokens.font+'", "DejaVu Sans", sans-serif';
    host.append(sample);
    const loading=labeled('p','Verwendet die bereits in NG enthaltenen Schriften.','td-muted');
    host.append(loading);
    if(document.fonts && state.tokens.font!=='DejaVu Sans')
      document.fonts.load('18px "'+state.tokens.font+'"').then(loaded=>{
        if(sample.isConnected && select.value===state.tokens.font)
          loading.textContent=loaded.length?'Webschrift geladen.':'Webschrift nicht verfügbar – Standardschrift wird angezeigt.';
      }).catch(()=>{
        if(sample.isConnected)loading.textContent='Webschrift nicht verfügbar – Standardschrift wird angezeigt.';
      });
  }
  function radiusControl(host){
    const field={key:'radius',label:'Allgemeine Rundungen',min:0,max:2,step:.05,default:1,unit:' ×'};
    const wrapper=labeled('div','','td-field');
    wrapper.append(labeled('span',field.label));
    const range=document.createElement('input');range.type='range';range.min=0;range.max=2;range.step=.05;range.value=state.tokens.radius;
    const output=labeled('output',state.tokens.radius+' ×');
    range.addEventListener('pointerdown',()=>history(),{once:true});
    range.addEventListener('input',()=>{state.tokens.radius=Number(range.value);output.textContent=range.value+' ×';paintPreview();storeDraft()});
    range.addEventListener('change',()=>commit());
    wrapper.append(range,output);host.append(wrapper);
  }
  function addLayer(type,file=null){
    if(state.decorations.length>=32){status('Maximal 32 Dekorationen erlaubt.',true);return}
    if(type==='image'&&state.decorations.filter(x=>x.type==='image').length>=6){
      status('Maximal sechs Bilddekorationen erlaubt.',true);return
    }
    let d={type,x:210,y:125,width:220,height:150,color:state.tokens.accent,
      opacity:.36,rotation:0};
    if(type==='ellipse'){d.width=180;d.height=180}
    if(type==='image'){d.width=135;d.height=135;delete d.color;d.asset=file}
    update(()=>state.decorations.push(d));
    setSelection('decoration',state.decorations.length-1);
  }
  function layerProperty(host,key,label,min,max,step=1){
    const wrapper=labeled('div','','td-field');
    wrapper.append(labeled('span',label));
    const input=document.createElement('input');input.type='number';input.min=min;input.max=max;input.step=step;
    input.value=state.decorations[layerIndex][key];
    input.addEventListener('change',()=>update(()=>{
      const v=Number(input.value);
      state.decorations[layerIndex][key]=clamp(v,min,max);
    }));
    wrapper.append(input);host.append(wrapper);
  }
  function drawLayerControls(){
    const list=group('Dekorationen');
    if(!state.decorations.length)list.append(labeled('p','Noch keine Dekorationen. Unten „Rechteck“, „Ellipse“ oder „Bild“ wählen.','td-muted'));
    state.decorations.forEach((d,i)=>{
      const row=labeled('div','','td-layer-item'+(layerIndex===i?' active':''));
      const select=labeled('button',(i+1)+'. '+({rect:'Rechteck',ellipse:'Ellipse',image:'Bild'})[d.type]);select.type='button';select.addEventListener('click',()=>setSelection('decoration',i));
      row.append(select);
      const deleteButton=labeled('button','×');deleteButton.type='button';deleteButton.title='Dekoration entfernen';
      deleteButton.addEventListener('click',()=>{update(()=>state.decorations.splice(i,1));layerIndex=Math.min(layerIndex,state.decorations.length-1)});
      row.append(deleteButton);list.append(row);
    });
    const d=state.decorations[layerIndex];
    if(!d)return;
    const g=group('Element '+(layerIndex+1));
    for(const [key,label,min,max,step] of [['x','Position X',-200,800,1],['y','Position Y',-200,480,1],
      ['width','Breite',4,800,1],['height','Höhe',4,480,1],
      ['opacity','Element-Deckkraft',0,1,.05],['rotation','Drehung',-180,180,1]])
      layerProperty(g,key,label,min,max,step);
    if(d.type!=='image'){
      const label=labeled('label','Füllfarbe');
      const inp=document.createElement('input');inp.type='color';inp.value=d.color;
      inp.addEventListener('change',()=>update(()=>state.decorations[layerIndex].color=inp.value.toUpperCase()));
      label.append(inp);g.append(label);
      const opacity=labeled('div','','td-color-opacity');
      const title=labeled('div','','td-field-row');
      const pct=labeled('output',Math.round((d.colorOpacity??1)*100)+' %');
      title.append(labeled('span','Füllfarben-Deckkraft'),pct);
      const slider=document.createElement('input');
      slider.type='range';slider.min=0;slider.max=100;slider.step=1;
      slider.value=Math.round((d.colorOpacity??1)*100);
      slider.dataset.layerColorAlpha=String(layerIndex);
      slider.addEventListener('pointerdown',()=>history(),{once:true});
      slider.addEventListener('input',()=>{
        state.decorations[layerIndex].colorOpacity=Number(slider.value)/100;
        pct.textContent=slider.value+' %';renderDecorations();storeDraft();
      });
      slider.addEventListener('change',()=>commit());
      opacity.append(title,slider);g.append(opacity);
    }else{
      g.append(labeled('p','Bild: '+d.asset,'td-muted'));
      const change=labeled('label','Bild ersetzen');
      const file=document.createElement('input');file.type='file';file.accept='image/png,image/jpeg,image/webp';
      file.addEventListener('change',()=>{const chosen=file.files[0];if(chosen)loadImage(chosen,'layer-replace')});
      change.append(file);g.append(change);
    }
    const actions=group('Reihenfolge');
    const buttons=labeled('div','','td-inline-options');
    const up=labeled('button','Nach vorne');up.type='button';up.disabled=layerIndex===state.decorations.length-1;
    up.addEventListener('click',()=>update(()=>{const i=layerIndex;[state.decorations[i],state.decorations[i+1]]=[state.decorations[i+1],state.decorations[i]];layerIndex++}));
    const down=labeled('button','Nach hinten');down.type='button';down.disabled=layerIndex===0;
    down.addEventListener('click',()=>update(()=>{const i=layerIndex;[state.decorations[i],state.decorations[i-1]]=[state.decorations[i-1],state.decorations[i]];layerIndex--}));
    buttons.append(up,down);actions.append(buttons);
  }
  function drawImageControls(){
    const g=group('Hintergrundbild');
    const label=labeled('label','Eigenes Bild laden');
    const input=document.createElement('input');input.type='file';input.accept='image/png,image/jpeg,image/webp';
    input.addEventListener('change',()=>{if(input.files?.[0])loadImage(input.files[0],'background')});
    label.append(input);g.append(label);
    if(state.assets.background){
      g.append(labeled('p',state.assets.background,'td-muted'));
      const remove=labeled('button','Hintergrundbild entfernen');
      remove.addEventListener('click',()=>update(()=>{delete state.assets.background}));
      g.append(remove);
    }
    g.append(labeled('p','Die persönliche Bildbibliothek einer Box bleibt davon unabhängig.','td-muted'));
  }
  function drawIconControls(){
    const g=group('Aktion-Icons');
    g.append(labeled('p','PNG oder WebP, jeweils maximal 512 KiB. Fehlt eine Datei, bleibt das native Vektorsymbol erhalten.','td-muted'));
    for(const [slot,label] of Object.entries(C.iconLabels)){
      const row=labeled('div','','td-asset-item');
      const text=labeled('label',label);
      const preview=getAsset(state.icons[slot]);
      if(preview){const img=document.createElement('img');img.src=preview;img.alt='';text.prepend(img)}
      const file=document.createElement('input');file.type='file';file.accept='image/png,image/webp';
      file.title='Icon hochladen';file.style.maxWidth='126px';file.style.fontSize='10px';
      file.addEventListener('change',()=>{if(file.files?.[0])loadImage(file.files[0],'icon',slot)});
      row.append(text,file);
      if(state.icons[slot]){
        const remove=labeled('button','×');remove.title='Icon entfernen';remove.addEventListener('click',()=>update(()=>delete state.icons[slot]));
        row.append(remove);
      }
      g.append(row);
    }
  }
  function visualSetting(host,key,label,min,max,step,unit,defaultValue){
    const container=labeled('div','','td-field');
    const caption=labeled('div','','td-field-row');
    const text=labeled('label',label);
    const value=state.visuals[selection]?.[key] ?? defaultValue;
    const out=labeled('output',String(value)+unit);
    caption.append(text,out);
    const slider=document.createElement('input');
    slider.type='range';slider.min=min;slider.max=max;slider.step=step;
    slider.value=value;slider.setAttribute('aria-label',label);
    slider.addEventListener('pointerdown',()=>history(),{once:true});
    slider.addEventListener('keydown',()=>history(),{once:true});
    slider.addEventListener('input',()=>{
      const n=Number(slider.value);
      if(!state.visuals[selection])state.visuals[selection]={};
      state.visuals[selection][key]=n;
      out.textContent=slider.value+unit;
      renderVisualStyles();
      storeDraft();
    });
    slider.addEventListener('change',()=>commit());
    container.append(caption,slider);host.append(container);
  }
  function visualPreset(mode){
    const size=C.cornerDefaults[selection]||12;
    const corners={
      topLeft:size,topRight:size,bottomRight:size,bottomLeft:size
    };
    if(mode==='none')for(const key of Object.keys(corners))corners[key]=0;
    else if(mode==='top') {corners.bottomRight=0;corners.bottomLeft=0}
    else if(mode==='bottom') {corners.topLeft=0;corners.topRight=0}
    else if(mode==='left') {corners.topRight=0;corners.bottomRight=0}
    else if(mode==='right') {corners.topLeft=0;corners.bottomLeft=0}
    else if(mode==='topLeft'){corners.topRight=0;corners.bottomRight=0;corners.bottomLeft=0}
    else if(mode==='topRight'){corners.topLeft=0;corners.bottomRight=0;corners.bottomLeft=0}
    update(()=>Object.assign(state.visuals[selection]??(state.visuals[selection]={}),corners));
  }
  function drawVisualControls(){
    if(!C.visualTargets.includes(selection))return;
    const g=group('Transparenz & Feinheiten');
    g.append(labeled('p',selection==='background'?
      'Deckkraft des eigenen Hintergrundmotivs (Bild), unabhängig vom eigentlichen Hintergrundfarbton.':
      selection==='home.heading'||selection==='navigation.bar'||selection==='icons'?
        'Deckkraft von Text und Symbolen in diesem Bereich.':
        'Deckkraft der Fläche – Texte und Schaltflächen bleiben sichtbar.','td-muted'));
    visualSetting(g,'opacity','Deckkraft',0,1,.05,' ×',1);
    if(!C.cornerTargets.includes(selection))return;
    const corners=group('Ecken einzeln einstellen');
    corners.append(labeled('p','Jede der vier Ecken ist separat einstellbar (0 = eckig). Werte in Pixeln auf dem 800 × 480-Display.','td-muted'));
    const presets=labeled('div','','td-preset-list');
    for(const [mode,label] of Object.entries({
      all:'Alle rund',none:'Alle eckig',top:'Nur oben',bottom:'Nur unten',
      left:'Nur links',right:'Nur rechts',topLeft:'Nur oben links',topRight:'Nur oben rechts'
    })){
      const b=labeled('button',label);b.type='button';
      b.addEventListener('click',()=>visualPreset(mode));presets.append(b);
    }
    corners.append(presets);
    for(const [key,label] of Object.entries(C.cornerLabels))
      visualSetting(corners,key,label,0,80,1,' px',C.cornerDefaults[selection]||12);
    const frame=group('Rahmen');
    visualSetting(frame,'borderWidth','Rahmenstärke',0,8,.5,' px',1);
    const row=labeled('label','Rahmenfarbe');
    const color=document.createElement('input');color.type='color';
    color.value=state.visuals[selection]?.borderColor||state.tokens.line;
    color.addEventListener('change',()=>update(()=>{
      if(!state.visuals[selection])state.visuals[selection]={};
      state.visuals[selection].borderColor=color.value.toUpperCase();
    }));
    row.append(color);frame.append(row);
    visualSetting(frame,'borderOpacity','Rahmenfarben-Deckkraft',0,1,.01,' ×',1);
    const reset=labeled('button','Alle zusätzlichen Eigenschaften dieses Elements zurücksetzen');
    reset.type='button';reset.addEventListener('click',()=>update(()=>delete state.visuals[selection]));
    frame.append(reset);
  }
  function renderProperties(){
    $('td-property-heading').textContent=C.componentNames[selection]||selection;
    $('td-property-hint').textContent=selection==='decoration'?'Bildelemente anklicken oder auf dem Display verschieben.':
      selection==='icons'?'Eigene PNG-/WebP-Symbole für die sichere Aktionsauswahl.':
      'Eigenschaften ändern und das Ergebnis unmittelbar beobachten.';
    $('td-properties').replaceChildren();
    if(selection==='decoration'){drawLayerControls();return}
    if(selection==='icons'){drawIconControls();drawVisualControls();return}
    const colorKeys=C.compColorKeys[selection]||[];
    if(colorKeys.length){
      const g=group('Farben');
      for(const key of colorKeys)colorControl(g,key,C.tokenLabels[key]||key);
    }
    if(selection==='background'){drawImageControls();const g=group('Schrift & Formen');fontControl(g);radiusControl(g)}
    const fields=C.componentFields[selection]||[];
    if(fields.length){
      const g=group('Darstellung & Größe');
      fields.forEach(field=>field.options?selectControl(g,selection,field):numericControl(g,selection,field));
    }
    drawVisualControls();
    if(selection==='player.surface'||selection==='player.transport'){
      const g=group('Weitere Optionen');
      g.append(labeled('p','Die Sicherheitszustände sowie die Player-Steuerung bleiben fest im NG-Host. Eigenständige Aktionssymbole unter „Eigene Icons“ festlegen.','td-muted'));
    }
  }
  async function fileToBase64(file){
    const mime=file.type;
    if(!['image/png','image/jpeg','image/webp'].includes(mime))throw Error('Nur PNG, JPEG und WebP sind erlaubt.');
    if(file.size>3*1024*1024)throw Error('Die Bilddatei darf höchstens 3 MiB groß sein.');
    const data=await new Promise((resolve,reject)=>{
      const fr=new FileReader();fr.onerror=()=>reject(Error('Datei nicht lesbar.'));
      fr.onload=()=>resolve(fr.result);fr.readAsDataURL(file);
    });
    const b64=String(data).split(',')[1]||'';
    if(!/^[A-Za-z0-9+/]*={0,2}$/.test(b64))throw Error('Die Bilddatei enthält ungültige Daten.');
    // CSP of the NG Admin deliberately allows data: but not blob: images.
    // Previously img.src=URL.createObjectURL(file) failed before decoding
    // every valid PNG, including overlays and background uploads.
    // The FileReader result is already loaded and uses an allowed data: URL.
    const image=await new Promise((resolve,reject)=>{
      const img=new Image();
      img.onload=()=>resolve(img);
      img.onerror=()=>reject(Error('Bild konnte nicht dekodiert werden (Datei beschädigt oder Format nicht unterstützt).'));
      img.src=data;
    });
    if(image.naturalWidth>4096||image.naturalHeight>4096||image.naturalWidth<1||image.naturalHeight<1)
      throw Error('Bildauflösung muss zwischen 1 und 4096 px liegen.');
    return b64;
  }
  async function loadImage(file,role,slot=''){
    try{
      if(role==='icon'&&file.size>512*1024)throw Error('Icons dürfen maximal 512 KiB groß sein.');
      if(role==='icon'&&!['image/png','image/webp'].includes(file.type))throw Error('Icons müssen PNG oder WebP sein.');
      const base64=await fileToBase64(file);
      const ext=({'image/png':'png','image/jpeg':'jpg','image/webp':'webp'})[file.type];
      let filename;
      if(role==='background')filename='assets/designer/background.'+ext;
      else if(role==='icon')filename='assets/designer/icon-'+slot.replace(/[.]/g,'-')+'.'+ext;
      else filename='assets/designer/layer-'+Date.now().toString(36)+'.'+ext;
      update(()=>{
        state.files[filename]=base64;
        if(role==='background')state.assets.background=filename;
        else if(role==='icon')state.icons[slot]=filename;
        else if(role==='layer-replace')state.decorations[layerIndex].asset=filename;
        else{
          state.decorations.push({type:'image',x:210,y:125,width:160,height:160,
            opacity:.6,rotation:0,asset:filename});layerIndex=state.decorations.length-1;
        }
      });
      if(role.startsWith('layer'))setSelection('decoration',layerIndex);
      status('Bild geladen: '+file.name);
    }catch(error){status(error.message,true)}
  }
  function readMetadata(){
    state.name=$('td-name').value;
    state.id=$('td-id').value;
    state.version=$('td-version').value;
    state.author=$('td-author').value;
    state.description=$('td-description').value;
    state.license=$('td-license').value;
    state.extends=$('td-base').value;
  }
  function saveJSON(){
    readMetadata();
    const blob=new Blob([JSON.stringify(state,null,2)],{type:'application/json'});
    downloadBlob(blob,'mupibox-theme-entwurf.json');
    storeDraft();status('Entwurf als lokale JSON-Datei gesichert.');
  }
  function downloadBlob(blob,name){
    if(objectViewURL)URL.revokeObjectURL(objectViewURL);
    const url=URL.createObjectURL(blob);objectViewURL=url;
    const link=document.createElement('a');link.href=url;link.download=name;
    document.body.append(link);link.click();link.remove();
    setTimeout(()=>{if(objectViewURL===url){URL.revokeObjectURL(url);objectViewURL=''}},60000);
  }
  function drawPreviewToCanvas(){
    // Raster thumbnail is deliberately omitted from the export initially;
    // the editor's CSS preview remains clearly labelled a simulation.
    return '';
  }
  async function exportTheme(){
    readMetadata();
    let payload;
    try{payload=C.prepareExport(state,drawPreviewToCanvas())}
    catch(error){status(error.message,true);return}
    const btn=$('td-export');btn.disabled=true;status('Erstelle und prüfe Theme-Paket …');
    try{
      const res=await fetch('/api/admin/themes/designer/export',{
        method:'POST',headers:{'Content-Type':'application/json'},credentials:'same-origin',cache:'no-store',
        body:JSON.stringify(payload)
      });
      if(!res.ok){
        const result=await res.json().catch(()=>({}));
        if(res.status===401)throw Error('Bitte zuerst in der MuPiBox-Administration anmelden.');
        throw Error(result.error||'HTTP '+res.status);
      }
      const content=await res.blob();
      if(content.size<100||content.size>24*1024*1024)throw Error('Ungültige Paketgröße.');
      downloadBlob(content,state.id+'.mupitheme');
      storeDraft();
      status('Theme-Paket erfolgreich erzeugt. Jetzt über Community-Themes installieren.');
    }catch(error){status('Export fehlgeschlagen: '+error.message,true)}
    finally{btn.disabled=false}
  }
  async function loadJSON(file){
    try{
      if(file.size>MAX_DRAFT_BYTES)throw Error('Entwurfsdatei ist zu groß.');
      const draft=JSON.parse(await file.text());
      if(!draft || draft.schema!==1)throw Error('Kein unterstützter MuPiBox-Designer-Entwurf.');
      history();state=C.sanitizeState(draft);commit();setSelection('background');
      status('Entwurf aus '+file.name+' geladen.');
    }catch(error){status('Import fehlgeschlagen: '+error.message,true)}
  }
  function attachEvents(){
    $('td-views').addEventListener('click',e=>{const b=e.target.closest('[data-view]');if(b)setScreen(b.dataset.view)});
    $('td-component-list').addEventListener('click',e=>{const b=e.target.closest('[data-select]');if(b)setSelection(b.dataset.select)});
    $('td-display').addEventListener('click',e=>{
      const target=e.target.closest('[data-inspect]');
      if(!target)return;
      e.stopPropagation();
      setSelection(target.dataset.inspect);
    });
    $('td-decorations').addEventListener('pointerdown',e=>{
      const node=e.target.closest('.td-decoration');
      if(!node)return;
      const i=Number(node.dataset.index);if(!Number.isInteger(i))return;
      layerIndex=i;setSelection('decoration',i);
      const item=state.decorations[i];const bounds=$('td-display').getBoundingClientRect();
      drag={pointer:e.pointerId,index:i,startX:e.clientX,startY:e.clientY,
        x:item.x,y:item.y,unit:800/bounds.width};
      node.setPointerCapture?.(e.pointerId);
      history();e.preventDefault();
    });
    $('td-decorations').addEventListener('pointermove',e=>{
      if(!drag || e.pointerId!==drag.pointer)return;
      const d=state.decorations[drag.index];
      d.x=Math.round(clamp(drag.x+(e.clientX-drag.startX)*drag.unit,-200,800));
      d.y=Math.round(clamp(drag.y+(e.clientY-drag.startY)*drag.unit,-200,480));
      const elem=$('td-decorations').querySelector('[data-index="'+drag.index+'"]');
      if(elem){elem.style.left=(d.x/8)+'%';elem.style.top=(d.y/4.8)+'%'}
      e.preventDefault();
    });
    const endDrag=e=>{
      if(!drag || e.pointerId!==drag.pointer)return;
      drag=null;commit();
    };
    $('td-decorations').addEventListener('pointerup',endDrag);
    $('td-decorations').addEventListener('pointercancel',endDrag);
    const metaFields=['td-name','td-id','td-version','td-author','td-description','td-license'];
    for(const key of metaFields){
      $(key).addEventListener('focus',()=>history());
      $(key).addEventListener('change',()=>{readMetadata();commit(false)});
    }
    $('td-base').addEventListener('change',()=>{
      const newBase=$('td-base').value;
      update(()=>state.extends=newBase);
      status('Basis geändert. Vorhandene Farben bleiben erhalten, bis „Farben der Basis übernehmen“ gewählt wird.');
    });
    // Support every shipped NG base without falsely claiming palette previews
    // exist for the whole set. Existing extended theme tokens stay intact.
    const baseSelector=$('td-base');
    for(const name of C.supportedBases){
      if(!Array.from(baseSelector.options).some(o=>o.value===name)){
        const option=document.createElement('option');option.value=name;
        option.textContent=name.replace(/-/g,' ').replace(/\b\w/g,k=>k.toUpperCase());
        baseSelector.append(option);
      }
    }
    $('td-apply-preset').addEventListener('click',()=>{
      if(!confirm('Aktuelle Farben durch die Farben der gewählten Basis ersetzen? Icons und Layout bleiben erhalten.'))return;
      if(!C.presets[state.extends]){status('Für diese Basis ist noch keine Web-Palette hinterlegt. Das bestehende Theme bleibt unverändert.',true);return}
      update(()=>{Object.assign(state.tokens,C.presets[state.extends]);state.tokens.focus=state.tokens.accent;state.tokens.statusAccent=state.tokens.accent});
    });
    $('td-undo').addEventListener('click',undo);$('td-redo').addEventListener('click',redo);
    $('td-add-rect').addEventListener('click',()=>addLayer('rect'));
    $('td-add-ellipse').addEventListener('click',()=>addLayer('ellipse'));
    $('td-add-image').addEventListener('change',e=>{if(e.target.files?.[0])loadImage(e.target.files[0],'layer');e.target.value=''});
    $('td-export').addEventListener('click',exportTheme);
    $('td-save-local').addEventListener('click',saveJSON);
    $('td-load-package').addEventListener('click',()=>{
      const input=document.createElement('input');input.type='file';input.accept='.mupitheme,application/zip';
      input.addEventListener('change',()=>{if(input.files?.[0])importPackage(input.files[0])});
      input.click();
    });
    $('td-load-local').addEventListener('click',()=>{
      const input=document.createElement('input');input.type='file';input.accept='.json,application/json';
      input.addEventListener('change',()=>{if(input.files?.[0])loadJSON(input.files[0])});
      input.click();
    });
    $('td-reset').addEventListener('click',()=>{
      if(!confirm('Gesamten lokalen Theme-Entwurf zurücksetzen?'))return;
      history();state=C.fresh();layerIndex=-1;commit();setSelection('background')
    });
    document.addEventListener('keydown',e=>{
      if((e.ctrlKey||e.metaKey)&&!e.altKey&&(e.key.toLowerCase()==='z'||e.key.toLowerCase()==='y')){
        if(e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement)return;
        e.preventDefault();if(e.key.toLowerCase()==='y'||e.shiftKey)redo();else undo();
      }
    });
    new ResizeObserver(()=>{paintPreview();renderDecorations()}).observe($('td-display'));
  }
  async function importPackage(file){
    try{
      if(file.size>24*1024*1024 || !file.name.toLowerCase().endsWith('.mupitheme'))
        throw Error('Bitte eine .mupitheme-Datei bis 24 MiB auswählen.');
      const body=await file.arrayBuffer();
      const res=await fetch('/api/admin/themes/designer/import',{
        method:'POST',credentials:'same-origin',cache:'no-store',
        headers:{'Content-Type':'application/octet-stream'},body
      });
      if(!res.ok){
        const result=await res.json().catch(()=>({}));
        throw Error(result.error||(res.status===401?'Bitte zunächst in der Administration anmelden.':'HTTP '+res.status));
      }
      const imported=await res.json();
      if(!imported || !imported.id || !imported.extends || typeof imported.tokens !== 'object')throw Error('Ungültiges Paket.');
      history();
      state=C.sanitizeState({...imported,schema:1});
      commit();
      setSelection('background');
      status('Theme "'+state.name+'" zur Bearbeitung geöffnet. Es wurde nicht installiert oder aktiviert.');
    }catch(error){status('Paket konnte nicht geöffnet werden: '+error.message,true)}
  }
  function boot(){
    try{
      const raw=localStorage.getItem(LIST_KEY);
      if(raw && raw.length<MAX_DRAFT_BYTES){
        const stored=JSON.parse(raw);
        if(stored.schema===1)state=C.sanitizeState(stored);
      }
    }catch(e){status('Lokaler Entwurf konnte nicht geladen werden.',true)}
    // Never implicitly upload a draft or change box settings.
    attachEvents();setScreen('home');setSelection('background');
  }
  boot();
})();
