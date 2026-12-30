/* Pictures of themes, taken from the real touch display, and their pop-up. */
(function () {
  'use strict';
  const REPOSITORY='https://raw.githubusercontent.com/splitti/MuPiBox-NG-Plugins/main/';
  const VIEWS=[['home','Media'],['player','Playback'],['night','Night']];
  const tx=(key,fallback)=>typeof t==='function'?t(key,fallback):fallback;
  const el=(tag,css,text)=>{const node=document.createElement(tag);if(css)node.className=css;if(text!=null)node.textContent=String(text);return node};

  // Where a picture may come from, best one first. Only addresses built from a
  // checked theme ID are used; a catalog entry never supplies its own address.
  function sources(id,view,pack){
    id=String(id||'');
    if(!/^[a-z][a-z0-9.-]{0,99}$/.test(id)||id==='custom'||!VIEWS.some(([name])=>name===view))return [];
    const own='/admin/theme-previews/'+id+'-'+view+'.webp';
    if(!id.includes('.'))return view==='night'?[]:[own];
    const urls=[];
    if(view==='night'&&id==='community.mupi-tagundnacht')urls.push(own);
    if(view==='player'&&pack?.preview)urls.push('/api/themes/'+encodeURIComponent(id)+'/assets/'+pack.preview);
    urls.push(REPOSITORY+'catalog/theme-previews/'+id+'-'+view+'.webp');
    if(view==='player')urls.push(REPOSITORY+'themes/'+id+'/assets/preview.jpg');
    return urls;
  }
  function picture(urls,{alt='',lazy=true,found,missing}={}){
    const img=el('img');img.alt=alt;img.decoding='async';img.referrerPolicy='no-referrer';
    if(lazy)img.loading='lazy';
    let next=0;
    img.addEventListener('load',()=>found?.(img));
    img.addEventListener('error',()=>{if(++next<urls.length)img.src=urls[next];else{img.hidden=true;missing?.(img)}});
    if(urls.length)img.src=urls[0];else{img.hidden=true;missing?.(img)}
    return img;
  }
  // A small picture that opens the pop-up.
  function thumb(theme,view='player',actions){
    const button=el('button','theme-thumb');button.type='button';
    const label=tx('theme_preview_open','Show a preview of {name}').replace('{name}',()=>String(theme.name||theme.id));
    button.setAttribute('aria-label',label);button.title=label;
    button.append(picture(sources(theme.id,view,theme.pack),{missing:()=>{
      button.classList.add('is-empty');button.append(el('span',null,String(theme.name||theme.id).slice(0,1).toUpperCase()));
    }}));
    button.addEventListener('click',()=>open(theme,view,typeof actions==='function'?actions():actions));
    return button;
  }
  let dialog;
  function open(theme,view='home',actions=[]){
    dialog?.remove();
    dialog=el('dialog','theme-preview-dialog');
    const current=dialog,close=()=>{current.close();current.remove()};
    const title=el('h2',null,theme.name||theme.id);title.id='theme-preview-dialog-title';
    current.setAttribute('aria-labelledby',title.id);
    const stage=el('div','theme-preview-stage'),tabs=el('div','toolbar theme-preview-tabs');
    const none=el('p','hint',tx('theme_preview_none','There is no picture of this theme yet.'));none.hidden=true;
    let pending=VIEWS.length,shown='';
    const show=name=>{
      shown=name;
      stage.querySelectorAll('img').forEach(img=>{img.hidden=img.dataset.view!==name});
      tabs.querySelectorAll('button').forEach(b=>b.setAttribute('aria-pressed',String(b.dataset.view===name)));
    };
    const settle=()=>{
      pending--;
      const ready=[...tabs.querySelectorAll('button')].filter(b=>!b.hidden);
      if(!pending){tabs.hidden=ready.length<2;none.hidden=ready.length>0}
    };
    for(const [name,fallback] of VIEWS){
      const label=tx('theme_preview_'+name,fallback);
      const tab=el('button',null,label);tab.type='button';tab.dataset.view=name;tab.hidden=true;
      tab.addEventListener('click',()=>show(name));tabs.append(tab);
      const img=picture(sources(theme.id,name,theme.pack),{lazy:false,alt:String(theme.name||theme.id)+' – '+label,
        found:()=>{tab.hidden=false;if(!shown||name===view)show(name);settle()},missing:settle});
      img.dataset.view=name;img.hidden=true;stage.append(img);
    }
    const bar=el('div','toolbar');
    for(const action of actions||[]){
      const button=el('button',action.primary?'primary':'',action.label);button.type='button';
      button.addEventListener('click',()=>{close();void action.run()});bar.append(button);
    }
    const cancel=el('button',null,tx('close','Close'));cancel.type='button';cancel.addEventListener('click',close);bar.append(cancel);
    current.append(title,stage,none,tabs);
    if(theme.description)current.append(el('p','hint',theme.description));
    current.append(bar);
    current.addEventListener('click',event=>{if(event.target===current)close()});
    current.addEventListener('close',()=>current.remove());
    document.body.append(current);current.showModal();
  }
  window.mupiThemePreview={sources,thumb,open};
})();
