/* Pictures of themes and apps in the store, and their pop-up. */
(function () {
  'use strict';
  const VIEWS=[['home','Media'],['player','Playback'],['night','Night']];
  const tx=(key,fallback)=>typeof t==='function'?t(key,fallback):fallback;
  const el=(tag,css,text)=>{const node=document.createElement(tag);if(css)node.className=css;if(text!=null)node.textContent=String(text);return node};

  // Where a picture may come from, best one first. Only addresses built from a
  // checked theme ID are used; a catalog entry never supplies its own address.
  // The box loads and keeps the pictures of the catalog, so the browser needs
  // no connection to GitHub.
  function sources(id,view,pack){
    id=String(id||'');
    if(!/^[a-z][a-z0-9.-]{0,99}$/.test(id)||id==='custom'||!VIEWS.some(([name])=>name===view))return [];
    const own='/admin/theme-previews/'+id+'-'+view+'.webp';
    if(!id.includes('.'))return view==='night'?[]:[own];
    const urls=[];
    if(view==='night'&&id==='community.mupi-tagundnacht')urls.push(own);
    if(view==='player'&&pack?.preview)urls.push('/api/themes/'+encodeURIComponent(id)+'/assets/'+pack.preview);
    urls.push('/api/admin/themes/catalog/'+encodeURIComponent(id)+'/pictures/'+view);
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
  // The pop-up of both: name, pictures, description and what can be done.
  function popup(name,description,actions,parts){
    dialog?.remove();
    dialog=el('dialog','theme-preview-dialog');
    const current=dialog,close=()=>{current.close();current.remove()};
    const title=el('h2',null,name);title.id='theme-preview-dialog-title';
    current.setAttribute('aria-labelledby',title.id);
    const bar=el('div','toolbar');
    for(const action of actions||[]){
      const button=el('button',action.primary?'primary':'',action.label);button.type='button';
      button.addEventListener('click',()=>{close();void action.run()});bar.append(button);
    }
    const cancel=el('button',null,tx('close','Close'));cancel.type='button';cancel.addEventListener('click',close);bar.append(cancel);
    current.append(title,...parts);
    if(description)current.append(el('p','hint',description));
    current.append(bar);
    current.addEventListener('click',event=>{if(event.target===current)close()});
    current.addEventListener('close',()=>current.remove());
    document.body.append(current);current.showModal();
    return current;
  }
  function open(theme,view='home',actions=[]){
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
    popup(theme.name||theme.id,theme.description,actions,[stage,none,tabs]);
  }
  // Where the pictures from inside an app come from: the box, by number.
  function appPictures(app){
    const id=String(app.id||'');
    if(!/^[a-z][a-z0-9.-]{0,99}$/.test(id)||!Array.isArray(app.previews))return [];
    return app.previews.slice(0,8).filter(sum=>/^[0-9a-f]{16}$/.test(sum)).map((sum,i)=>
      '/api/admin/community-plugin-catalog/'+encodeURIComponent(id)+'/pictures/'+(i+1)+'?v='+sum);
  }
  // The cover of an app and pictures from inside it, to page through.
  function openApp(app,covers,actions=[]){
    const name=String(app.name||app.id);
    let slides=[covers,...appPictures(app).map(url=>[url])].filter(urls=>urls.length).map(urls=>({urls}));
    const stage=el('div','theme-preview-stage app-preview-stage'),strip=el('div','app-preview-strip');
    const back=el('button','app-preview-step','‹'),next=el('button','app-preview-step','›');
    const counter=el('p','hint app-preview-counter');counter.setAttribute('aria-live','polite');
    const none=el('p','hint',tx('app_preview_none','There is no picture of this app yet.'));
    let at=0;
    const label=i=>tx('app_preview_position','Picture {number} of {count}').replace('{number}',i+1).replace('{count}',slides.length);
    const show=i=>{
      at=slides.length?(i+slides.length)%slides.length:0; // the last one leads back to the first
      slides.forEach((slide,n)=>{
        slide.img.hidden=n!==at;slide.img.alt=name+' – '+label(n);
        slide.tab.setAttribute('aria-label',label(n));slide.tab.setAttribute('aria-pressed',String(n===at));
      });
      const several=slides.length>1;
      strip.hidden=counter.hidden=back.hidden=next.hidden=!several;
      none.hidden=slides.length>0;stage.hidden=!slides.length;
      counter.textContent=several?label(at):'';
      const tab=slides[at]?.tab;
      if(several&&tab)strip.scrollLeft=tab.offsetLeft-(strip.clientWidth-tab.offsetWidth)/2;
    };
    const drop=slide=>{
      if(!slides.includes(slide))return;
      const place=slides.indexOf(slide);
      slides=slides.filter(item=>item!==slide);slide.img.remove();slide.tab.remove();
      show(place<at?at-1:at);
    };
    for(const slide of slides){
      slide.tab=el('button','app-preview-pick');slide.tab.type='button';
      slide.tab.addEventListener('click',()=>show(slides.indexOf(slide)));
      slide.tab.append(picture(slide.urls,{lazy:false}));
    }
    for(const slide of slides)slide.img=picture(slide.urls,{lazy:false,missing:()=>{if(slide.img)drop(slide)}});
    for(const [button,step,text] of [[back,-1,tx('app_preview_back','Previous picture')],[next,1,tx('app_preview_next','Next picture')]]){
      button.type='button';button.setAttribute('aria-label',text);button.title=text;
      button.addEventListener('click',()=>show(at+step));
    }
    stage.append(...slides.map(slide=>slide.img),back,next);strip.append(...slides.map(slide=>slide.tab));
    // Swiping on a phone or tablet turns the page, too.
    let start=null;
    stage.addEventListener('pointerdown',event=>{start=event.isPrimary?{x:event.clientX,y:event.clientY}:null});
    stage.addEventListener('pointerup',event=>{
      if(!start)return;
      const x=event.clientX-start.x,y=event.clientY-start.y;start=null;
      if(Math.abs(x)>40&&Math.abs(x)>Math.abs(y)*1.5)show(at+(x<0?1:-1));
    });
    stage.addEventListener('pointercancel',()=>{start=null});
    show(0);
    const current=popup(name,app.description,actions,[stage,none,counter,strip]);
    current.addEventListener('keydown',event=>{
      const step={ArrowLeft:-1,ArrowRight:1}[event.key];
      if(step){event.preventDefault();show(at+step)}
    });
    show(0);
  }
  window.mupiThemePreview={sources,thumb,open,appPictures,openApp};
})();
