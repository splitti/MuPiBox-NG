'use strict';
// Which episodes of a podcast come to the box.
(()=>{
 const tr=(key,fallback,values)=>{let s=t('podcast_pick_'+key,fallback);for(const [k,v] of Object.entries(values||{}))s=s.replace('{'+k+'}',v);return s};
 const path='/api/admin/podcast/selection';

 function number(labelText,value,min){
  const label=document.createElement('label'),name=document.createElement('span'),input=document.createElement('input');
  name.textContent=labelText;input.type='number';input.min=min;input.max=10000;input.step=1;input.value=value;label.append(name,input);
  return {label,input};
 }

 // Marker for new episodes and how long a position is kept: for all podcasts.
 const fresh=document.getElementById('podcast-new-days'),keep=document.getElementById('podcast-keep-months');
 if(fresh&&keep){
  const save=async()=>{
   try{await request('/api/admin/podcast/marks',{method:'PUT',body:JSON.stringify({new_days:Number(fresh.value),keep_months:Number(keep.value)})});message(tr('saved','Auswahl gespeichert.'))}
   catch(e){message(e.message,true)}
  };
  fresh.onchange=keep.onchange=save;
  document.addEventListener('mupibox-admin-route',event=>{
   if(event.detail.view!=='box'||event.detail.subview!=='player')return;
   request('/api/admin/podcast/marks',{skipLoginOn401:true}).then(data=>{fresh.value=String(data.new_days);keep.value=String(data.keep_months)}).catch(()=>{});
  });
 }

 globalThis.mupiboxPodcastSelection=(container,row)=>{
  const box=document.createElement('details');box.setAttribute('data-admin-no-dirty','');
  const summary=document.createElement('summary');summary.textContent=tr('title','Welche Folgen auf die Box');
  const body=document.createElement('div');box.append(summary,body);container.append(box);
  let loaded=false;
  box.addEventListener('toggle',async()=>{
   if(!box.open||loaded)return;loaded=true;
   const url=String(row.source_ref||'').trim();
   const result=document.createElement('p');result.className='hint';result.setAttribute('role','status');result.textContent=tr('loading','Lade Folgen …');
   body.replaceChildren(result);
   let data;
   try{data=await request(path+'?url='+encodeURIComponent(url))}catch(e){result.textContent=t(e.message,e.message);loaded=false;return}
   const sel=data.selection||{};
   const mode=document.createElement('select');
   for(const [value,text] of [['all',tr('all','Alle Folgen')],['newest',tr('newest','Die neuesten')],['oldest',tr('oldest','Die ältesten')],['range',tr('range','Eigener Bereich')]]){
    const option=document.createElement('option');option.value=value;option.textContent=text;mode.append(option);
   }
   mode.value=sel.mode||'all';mode.setAttribute('aria-label',summary.textContent);
   const count=number(tr('count','Anzahl'),sel.count||10,1),from=number(tr('from','Von Folge (0 = neueste)'),sel.from||0,0),to=number(tr('to','Bis Folge'),sel.to||9,0);
   const list=document.createElement('ol');list.className='podcast-preview';
   const save=document.createElement('button');save.type='button';save.textContent=tr('save','Auswahl speichern');
   const fields=()=>{count.label.hidden=mode.value!=='newest'&&mode.value!=='oldest';from.label.hidden=to.label.hidden=mode.value!=='range'};
   const show=answer=>{
    if(!answer.titles){result.textContent=tr('no_preview','Gespeichert. Der Podcast lässt sich gerade nicht lesen.');list.replaceChildren();return}
    result.textContent=tr('result','{selected} von {total} Folgen kommen auf die Box.',answer);
    list.replaceChildren(...answer.titles.map(title=>{const li=document.createElement('li');li.textContent=title;return li}));
   };
   const chosen=()=>{
    const selection={mode:mode.value};
    if(selection.mode==='newest'||selection.mode==='oldest')selection.count=Number(count.input.value);
    if(selection.mode==='range'){selection.from=Number(from.input.value);selection.to=Number(to.input.value)}
    return selection;
   };
   // The preview follows the fields before anything is saved.
   let asked=0;
   const look=async()=>{
    const mine=++asked;
    try{const answer=await request(path+'?'+new URLSearchParams({url,...chosen()}));if(mine===asked)show(answer)}catch(e){if(mine===asked)result.textContent=t(e.message,e.message)}
   };
   mode.onchange=()=>{fields();void look()};
   for(const input of [count.input,from.input,to.input])input.onchange=look;
   save.onclick=async()=>{
    save.disabled=true;
    const selection=chosen();
    try{show(await request(path,{method:'PUT',body:JSON.stringify({url,selection})}));message(tr('saved','Auswahl gespeichert.'))}
    catch(e){message(t(e.message,e.message),true)}
    save.disabled=false;
   };
   fields();body.replaceChildren(mode,count.label,from.label,to.label,save,result,list);show(data);
  });
 };
})();
