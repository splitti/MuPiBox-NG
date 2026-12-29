'use strict';
// A library of its own for each child, a colour, podcasts to keep and the
// bin of removed children. The profile list above chooses the child.
(()=>{
 const $=id=>document.getElementById('children-'+id);
 const panel=$('panel');if(!panel)return;
 const path='/api/admin/parental/children';
 const PODCAST=['off','1','3','5','10','all'];
 let data=null,navigation=null,items=[],cards=[],selected='',busy=false,opened=false,generation=0;
 const tr=(key,fallback,values)=>{let s=t('children_'+key,fallback);for(const [k,v] of Object.entries(values||{}))s=s.replace('{'+k+'}',v);return s};
 const notice=value=>{$('message').textContent=value};
 function el(tag,props={},children=[]){const node=Object.assign(document.createElement(tag),props);node.append(...children.filter(Boolean));return node}
 const label=labels=>labels?.[document.documentElement.lang]||labels?.de||labels?.en||Object.values(labels||{})[0]||'';
 const child=()=>data?.children.find(c=>c.id===selected);
 const rows=()=>(navigation?.categories||[]).flatMap(c=>(c.rows||[]).map(r=>({id:r.id,provider:r.provider,name:label(c.labels)+' › '+(label(r.labels)||r.id)})));
 const itemKey=entry=>'spotify-'+entry.replace(':','-');
 function toggle(text,checked,change,disabled){
  const box=el('input',{type:'checkbox',checked,disabled:!!disabled||busy});box.onchange=()=>change(box.checked);
  return el('label',{className:'toggle'},[box,el('span',{textContent:text})]);
 }
 const problemText=error=>{
  const text=error.message||String(error);
  if(text==='duplicate profile name')return tr('error_name','Diesen Namen hat schon ein Kind.');
  if(text==='profile limit reached')return tr('error_limit','Mehr Profile sind nicht möglich.');
  if(text==='another child has this colour')return tr('error_color','Diese Farbe hat schon ein anderes Kind.');
  return t(text,text);
 };
 async function load(){
  const mine=++generation;
  try{
   const [next,nav,spotify,subs]=await Promise.all([request(path,{skipLoginOn401:true}),request('/api/admin/navigation'),
    request('/api/admin/parental/spotify-items',{skipLoginOn401:true}).catch(()=>({items:[]})),
    request('/api/admin/spotify/smart-sync/subscriptions',{skipLoginOn401:true}).catch(()=>({cards:[]}))]);
   if(!opened||mine!==generation)return;
   data=next;navigation=nav;items=spotify.items||[];cards=(subs.cards||[]).filter(s=>s.id!=='prefix'||s.name||s.entries?.length);render();
  }catch(error){if(opened&&mine===generation){data=null;render();notice(problemText(error))}}
 }
 // One change; the answer is the whole list again.
 async function change(body){
  if(busy)return false;busy=true;render();notice('');
  let ok=false;
  try{
   const next=await request(path,{method:'POST',body:JSON.stringify(body)});
   if(opened){data=next;ok=true;notice(tr('saved','Gespeichert.'))}
  }catch(error){if(opened)notice(problemText(error))}
  finally{busy=false;if(opened)render()}
  return ok;
 }
 function assign(c,key,on,onlyThese){
  // Private only for what no child has yet: everything else stays as it is.
  const fresh=on&&onlyThese&&!data.private.includes(key)&&!data.children.some(o=>(o.rows.map(v=>'row:'+v).concat(o.items.map(v=>'item:'+v),o.subscriptions.map(v=>'sub:'+v))).includes(key));
  return change({action:'assign',id:c.id,add:on?[key]:[],remove:on?[]:[key],private:!!fresh});
 }
 function colours(c){
  const taken=new Set(data.children.filter(o=>o.id!==c.id).map(o=>o.color));
  return el('div',{className:'toolbar'},data.colors.map(color=>{
   const button=el('button',{type:'button',disabled:busy||taken.has(color),title:color,textContent:color===c.color?'✓':' '});
   button.setAttribute('aria-label',tr('colour','Farbe')+' '+color);button.setAttribute('aria-pressed',String(color===c.color));
   button.style.background=color;button.style.minWidth='2.4em';
   button.onclick=()=>change({action:'color',id:c.id,color});
   return button;
  }));
 }
 function group(title,open,children){
  const details=el('details',{open},[el('summary',{textContent:title}),...children]);
  details.ontoggle=()=>{opened&&(openGroups[title]=details.open)};
  return details;
 }
 const openGroups={},scrolled={};
 let onlyThese=false,filterText='';
 function library(c){
  const has=new Set(c.rows),subs=new Set(c.subscriptions),hidden=new Set(c.hidden),chosen=new Set(c.items);
  const delivered=new Set(cards.filter(s=>subs.has(s.id)).flatMap(s=>(s.entries||[]).map(e=>itemKey(e.id))));
  const out=[];
  const only=el('input',{type:'checkbox',checked:onlyThese});only.onchange=()=>{onlyThese=only.checked};
  out.push(el('label',{className:'toggle'},[only,el('span',{textContent:tr('private','Neu Angehaktes nur für dieses Kind – Kinder ohne eigene Bibliothek sehen es dann nicht')})]));
  out.push(group(tr('rows','Kacheln aus „Medien & Kategorien“'),openGroups[tr('rows','Kacheln aus „Medien & Kategorien“')]??true,rows().flatMap(r=>{
   const line=toggle(r.name,has.has(r.id),on=>assign(c,'row:'+r.id,on,onlyThese));
   if(r.provider!=='podcast'||!has.has(r.id))return[line];
   const mode=el('select',{disabled:busy});
   mode.append(el('option',{value:'',textContent:tr('podcast_box','Folgen wie für die Box')}));
   for(const m of PODCAST)mode.append(el('option',{value:m,textContent:m==='off'?tr('podcast_off','Nichts speichern'):m==='all'?tr('podcast_all','Alle Folgen speichern'):tr('podcast_n','Die neuesten {n} Folgen speichern',{n:m})}));
   mode.value=c.podcasts?.[r.id]||'';mode.onchange=()=>change({action:'podcast',id:c.id,row_id:r.id,mode:mode.value});
   return[line,el('label',{},[el('span',{textContent:tr('podcast','Offline für dieses Kind')}),mode])];
  })));
  if(cards.length)out.push(group(tr('subs','Spotify-Abos'),openGroups[tr('subs','Spotify-Abos')]??false,cards.flatMap(s=>{
   const line=toggle(s.name||s.id,subs.has(s.id),on=>assign(c,'sub:'+s.id,on,onlyThese));
   if(!subs.has(s.id)||!(s.entries||[]).length)return[line];
   const title=tr('sub_entries','Einträge aus „{name}“ ausblenden',{name:s.name||s.id});
   return[line,group(title,openGroups[title]??false,s.entries.map(e=>toggle(e.title||e.id,!hidden.has(e.id),
    on=>change({action:'assign',id:c.id,add:on?[]:['hide:'+e.id],remove:on?['hide:'+e.id]:[]}))))];
  })));
  if(items.length){
   const title=tr('items','Einzelne Spotify-Einträge');
   const filter=el('input',{type:'search',placeholder:t('parent_spotify_filter','Titel filtern')});
   const list=el('div',{},items.map(i=>{
    const viaSub=delivered.has(i.id)&&!chosen.has(i.id);
    return toggle((i.title||i.id)+(viaSub?' – '+tr('via_sub','kommt aus einem Abo'):''),chosen.has(i.id)||viaSub,on=>assign(c,'item:'+i.id,on,onlyThese),viaSub);
   }));
   list.style.maxHeight='22rem';list.style.overflow='auto';
   // Every change draws the list again: keep what was filtered and where it stood.
   const apply=()=>{const q=filterText.toLowerCase();for(const node of list.children)node.hidden=!node.textContent.toLowerCase().includes(q)};
   filter.value=filterText;filter.oninput=()=>{filterText=filter.value;apply()};apply();
   list.onscroll=()=>{scrolled[title]=list.scrollTop};
   setTimeout(()=>{list.scrollTop=scrolled[title]||0},0);
   out.push(group(title,openGroups[title]??false,[filter,list]));
  }
  return out;
 }
 function bin(){
  if(!data.bin.length)return null;
  return el('div',{},[el('h3',{textContent:tr('bin','Papierkorb')}),el('p',{className:'hint',textContent:tr('bin_hint','Entfernte Kinder bleiben {days} Tage mit Bibliothek und Fortschritt erhalten.',{days:data.bin_days})}),
   ...data.bin.map(b=>{
    const back=el('button',{type:'button',disabled:busy,textContent:tr('restore','Zurückholen')});
    back.onclick=async()=>{
     const taken=data.children.some(c=>c.name.toLowerCase()===b.name.toLowerCase());
     const name=taken?window.prompt(tr('restore_name','Es gibt schon ein Kind mit diesem Namen. Neuer Name:'),b.name+' 2'):b.name;
     if(name&&await change({action:'restore',id:b.id,name}))globalThis.loadParentProfiles?.();
    };
    const gone=el('button',{type:'button',className:'danger',disabled:busy,textContent:tr('purge','Endgültig löschen')});
    gone.onclick=()=>{if(window.confirm(tr('purge_confirm','„{name}“ mit Bibliothek und Fortschritt endgültig löschen? Das lässt sich nicht rückgängig machen.',{name:b.name})))change({action:'purge',id:b.id})};
    return el('div',{className:'toolbar'},[el('span',{textContent:b.name+' · '+String(b.removed).slice(0,10)}),back,gone]);
   })]);
 }
 function unused(){
  if(!data.unused.length)return null;
  const names=data.unused.map(key=>{const [kind,...rest]=key.split(':'),ref=rest.join(':');
   return kind==='row'?rows().find(r=>r.id===ref)?.name||ref:kind==='item'?items.find(i=>i.id===ref)?.title||ref:cards.find(s=>s.id===ref)?.name||ref});
  return el('p',{className:'warning-inline',textContent:tr('unused','Nur für einzelne Kinder hinzugefügt und jetzt bei keinem mehr: {names}. Bei Bedarf unter „Medien & Kategorien“ entfernen.',{names:names.join(', ')})});
 }
 // The older two lists change the same data; with a library of its own only
 // this one is shown.
 function older(own){
  for(const id of ['parent-profile-library','parent-spotify-library']){const node=document.getElementById(id);if(node)node.classList.toggle('children-replaced',own)}
 }
 function render(){
  const c=child();
  older(!!c?.own);
  panel.hidden=!data||!c&&!data.bin.length&&!data.unused.length;
  if(!data){$('body').replaceChildren();return}
  const out=[];
  if(c){
   out.push(el('p',{},[el('strong',{textContent:tr('colour','Farbe')})]),colours(c));
   out.push(toggle(tr('own','Eigene Bibliothek für dieses Kind'),c.own,on=>{
    if(!on&&!window.confirm(tr('own_off_confirm','Das Kind sieht dann alles, was auf der Box ist (außer Dingen, die nur für andere Kinder sind). Fortfahren?'))){render();return}
    // The older lists below show the profile as it was loaded before.
    change({action:'own',id:c.id,own:on}).then(ok=>{if(ok)globalThis.loadParentProfiles?.()});
   }));
   if(c.own)out.push(...library(c));
  }
  out.push(unused(),bin());
  $('body').replaceChildren(...out.filter(Boolean));
 }
 function enter(){if(opened)return;opened=true;selected=document.getElementById('parent-profile-select')?.value||'';load()}
 function leave(){opened=false;generation++;data=null}
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='profiles')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!document.getElementById('profiles-view').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',leave);
 // The profile list was drawn again: another child, or one more or less.
 document.addEventListener('mupibox-profile-selected',event=>{
  const known=data?.children.map(c=>c.id).join()===event.detail.ids.join();
  selected=event.detail.id;
  if(!opened)return;
  if(known)render();else load();
 });

 // A new row with own files: a child with a library of its own would not see
 // it by itself.
 globalThis.mupiboxNewRows=async rowIDs=>{
  try{
   const view=await request(path,{skipLoginOn401:true});
   const own=view.children.filter(c=>c.own);
   if(!own.length||!window.confirm(tr('new_rows_confirm','Neue Kachel mit eigenen Dateien auch den Kindern mit eigener Bibliothek zeigen? ({names})',{names:own.map(c=>c.name).join(', ')})))return;
   for(const c of own)await request(path,{method:'POST',body:JSON.stringify({action:'assign',id:c.id,add:rowIDs.map(id=>'row:'+id)})});
  }catch(error){message(problemText(error),true)}
 };

 // Creating a child: what its library starts with.
 globalThis.mupiboxCreateChild=async(name,copyFrom)=>{
  try{
   const next=await request(path,{method:'POST',body:JSON.stringify({action:'create',name,copy_from:copyFrom==='empty'?'':copyFrom})});
   return next.id;
  }catch(error){throw new Error(problemText(error))}
 };
})();
