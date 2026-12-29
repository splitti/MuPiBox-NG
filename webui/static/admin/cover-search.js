'use strict';
// Online covers for album folders without a picture: off until switched on.
(()=>{
 const $=id=>document.getElementById('coversearch-'+id);
 if(!$('panel'))return;
 const path='/api/admin/cover-search';
 const tr=(key,fallback,values)=>{let s=t('coversearch_'+key,fallback);for(const [k,v] of Object.entries(values||{}))s=s.replace('{'+k+'}',v);return s};
 let timer;

 function render(data){
  $('enabled').checked=data.enabled;$('file').checked=data.save_file;
  for(const id of ['now','none','rejected'])$(id).disabled=!data.enabled||data.running;
  $('status').textContent=(data.running?tr('running','Die Suche läuft …')+' ':'')+tr('summary','{found} gefunden, {none} ohne Treffer, {rejected} verworfen.',{found:data.found.length,none:data.none,rejected:data.rejected});
  $('list').replaceChildren(...data.found.map(album=>{
   const item=document.createElement('li'),img=document.createElement('img'),name=document.createElement('span'),drop=document.createElement('button');
   img.src=album.cover;img.alt='';img.loading='lazy';name.textContent=album.name;
   drop.type='button';drop.textContent=tr('discard','Verwerfen');drop.setAttribute('aria-label',drop.textContent+': '+album.name);
   drop.onclick=()=>send(path+'/'+encodeURIComponent(album.id),{method:'DELETE'});
   item.append(img,name,drop);return item;
  }));
  clearTimeout(timer);
  if(data.running&&$('open').open)timer=setTimeout(load,5000);
 }
 async function send(url,options){
  try{render(await request(url,options))}catch(e){message(t(e.message,e.message),true)}
 }
 const load=()=>send(path,{skipLoginOn401:true});
 const save=()=>send(path,{method:'PUT',body:JSON.stringify({enabled:$('enabled').checked,save_file:$('file').checked})});
 $('enabled').onchange=save;$('file').onchange=save;
 for(const [id,retry] of [['now',''],['none','none'],['rejected','rejected']])$(id).onclick=()=>send(path,{method:'POST',body:JSON.stringify({retry})});
 $('open').addEventListener('toggle',()=>{if($('open').open)void load();else clearTimeout(timer)});

 // Choosing by hand: an album of the box, search words, then one of the pictures.
 let findTimer,found=[];
 const words=()=>{$('words').value=found.find(a=>a.id===$('target').value)?.name||'';$('grid').replaceChildren()};
 $('album').oninput=()=>{clearTimeout(findTimer);findTimer=setTimeout(async()=>{
  try{
   found=(await request('/api/admin/listening/albums?q='+encodeURIComponent($('album').value))).albums.filter(a=>(a.source==='local-library'||a.source==='nas-library'));
   $('target').replaceChildren(...found.map(a=>new Option(a.name+(a.source==='nas-library'?' · NAS':''),a.id)));words();
  }catch(e){message(t(e.message,e.message),true)}
 },300)};
 $('target').onchange=words;
 $('offers').onclick=async()=>{
  const id=$('target').value;if(!id){message(tr('no_album','Zuerst ein Album wählen.'),true);return}
  $('offers').disabled=true;
  try{
   const data=await request(path+'/offers?q='+encodeURIComponent($('words').value));
   if(!data.offers.length)message(tr('no_offers','Keine Bilder gefunden.'),true);
   $('grid').replaceChildren(...data.offers.map(offer=>{
    const item=document.createElement('li'),button=document.createElement('button'),img=document.createElement('img'),text=document.createElement('span');
    img.src='/api/admin/artwork/preview?key='+encodeURIComponent(offer.image)+'&url='+encodeURIComponent(offer.image);img.alt='';img.loading='lazy';
    text.textContent=[offer.title,offer.artist,offer.source].filter(Boolean).join(' · ');
    button.type='button';button.append(img,text);
    button.onclick=async()=>{
     try{await request(path+'/'+encodeURIComponent(id),{method:'PUT',body:JSON.stringify({image:offer.image})});$('grid').replaceChildren();message(tr('chosen','Cover übernommen.'));void load()}
     catch(e){message(t(e.message,e.message),true)}
    };
    item.append(button);return item;
   }));
  }catch(e){message(t(e.message,e.message),true)}
  $('offers').disabled=false;
 };
 document.addEventListener('mupibox-admin-logout',()=>{clearTimeout(timer);$('open').open=false;$('list').replaceChildren()});
})();
