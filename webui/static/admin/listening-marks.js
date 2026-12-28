'use strict';
// Parents mark albums of the box's own music as heard or not heard.
(()=>{
 const $=id=>document.getElementById('marks-'+id);
 const panel=$('panel');if(!panel)return;
 const path='/api/admin/listening/albums';
 const tr=(key,fallback,values)=>{let s=t('marks_'+key,fallback);for(const [k,v] of Object.entries(values||{}))s=s.replace('{'+k+'}',v);return s};
 let shown=[],generation=0;

 function render(data){
  shown=data.albums;
  const select=$('profile'),chosen=select.value;
  select.replaceChildren(new Option(tr('box','Ohne gewähltes Kind'),''),...Object.entries(data.profiles||{}).map(([id,name])=>new Option(name,id)));
  select.value=chosen in (data.profiles||{})?chosen:'';
  select.closest('label').hidden=!Object.keys(data.profiles||{}).length;
  $('list').replaceChildren(...shown.map(album=>{
   const item=document.createElement('li'),name=document.createElement('span'),state=document.createElement('button');
   name.textContent=album.name+({'nas-library':' · NAS','usb-library':' · USB',spotify:' · Spotify'}[album.source]||'');
   state.type='button';
   const next={'':'completed',completed:'unheard',unheard:''}[album.status];
   state.textContent={'':tr('auto','Automatisch'),completed:'✓ '+tr('heard','Gehört'),unheard:tr('unheard','Ungehört')}[album.status];
   state.title=tr('cycle','Antippen wechselt: automatisch, gehört, ungehört');
   state.onclick=()=>mark([album.id],next);
   item.append(name,state);return item;
  }));
  $('count').textContent=data.total>shown.length?tr('more','{shown} von {total} Alben. Bitte suchen.',{shown:shown.length,total:data.total}):tr('count','Alben: {total}',{total:data.total});
  for(const id of ['all-heard','all-unheard','all-auto'])$(id).disabled=!shown.length;
 }
 async function load(){
  const mine=++generation;
  try{
   const data=await request(path+'?profile='+encodeURIComponent($('profile').value)+'&q='+encodeURIComponent($('search').value),{skipLoginOn401:true});
   if(mine===generation)render(data);
  }catch(e){message(t(e.message,e.message),true)}
 }
 async function mark(ids,status){
  const mine=++generation;
  try{
   const data=await request(path,{method:'PUT',body:JSON.stringify({profile:$('profile').value,q:$('search').value,ids,status})});
   if(mine===generation)render(data);
  }catch(e){message(t(e.message,e.message),true)}
 }
 const all=status=>()=>{if(confirm(tr('confirm','Alle {count} angezeigten Alben ändern?',{count:shown.length})))void mark(shown.map(a=>a.id),status)};
 $('all-heard').onclick=all('completed');$('all-unheard').onclick=all('unheard');$('all-auto').onclick=all('');
 $('profile').onchange=load;
 let timer;$('search').oninput=()=>{clearTimeout(timer);timer=setTimeout(load,300)};
 $('open').addEventListener('toggle',()=>{if($('open').open)void load()});
 document.addEventListener('mupibox-admin-logout',()=>{$('open').open=false;$('list').replaceChildren();shown=[]});
})();
