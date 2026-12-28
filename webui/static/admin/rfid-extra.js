'use strict';
// A card's own picture, the flex card and the card table.
(()=>{
 const $=id=>document.getElementById(id);
 const tr=(key,fallback,values)=>{let s=t('rfid_extra_'+key,fallback);for(const [k,v] of Object.entries(values||{}))s=s.replace('{'+k+'}',v);return s};
 const cardPath=id=>'/api/admin/rfid/cards/'+encodeURIComponent(id);
 const button=(text,onclick)=>{const b=document.createElement('button');b.type='button';b.textContent=text;b.onclick=onclick;return b};
 const run=async(action)=>{try{await action();await loadRFIDBindings()}catch(e){message(e.message,true)}};

 // The picture is cut square and made small before it goes to the box.
 async function thumbnail(file){
  const bitmap=await createImageBitmap(file);
  const side=Math.min(bitmap.width,bitmap.height),canvas=document.createElement('canvas');
  canvas.width=canvas.height=400;
  canvas.getContext('2d').drawImage(bitmap,(bitmap.width-side)/2,(bitmap.height-side)/2,side,side,0,0,400,400);
  bitmap.close?.();
  return new Promise((resolve,reject)=>canvas.toBlob(blob=>blob?resolve(blob):reject(new Error(tr('picture_failed','Das Bild lässt sich nicht lesen.'))),'image/jpeg',0.82));
 }

 // Pictures from the cover services for a card: only the typed words are
 // sent; the chosen one is cut and uploaded like a file of one's own.
 function pictureSearch(card,info){
  const box=document.createElement('div'),words=document.createElement('input'),grid=document.createElement('ul');
  box.className='rfid-picture-search';grid.className='coversearch-grid';
  words.type='search';words.maxLength=200;words.value=card.target_label||'';
  words.setAttribute('aria-label',tr('picture_words','Suchworte'));
  const note=document.createElement('small');note.textContent=tr('picture_search_hint','Die Suchworte gehen an Apple (iTunes), Deezer und Open Library.');
  const search=button(tr('picture_search_go','Suchen'),async()=>{
   search.disabled=true;
   try{
    const data=await request('/api/admin/cover-search/offers?q='+encodeURIComponent(words.value));
    if(!data.offers.length)message(t('coversearch_no_offers','Keine Bilder gefunden.'),true);
    grid.replaceChildren(...data.offers.map(offer=>{
     const item=document.createElement('li'),pick=document.createElement('button'),img=document.createElement('img'),text=document.createElement('span');
     const address='/api/admin/artwork/preview?key='+encodeURIComponent(offer.image)+'&url='+encodeURIComponent(offer.image);
     img.src=address;img.alt='';img.loading='lazy';text.textContent=[offer.title,offer.artist,offer.source].filter(Boolean).join(' · ');
     pick.type='button';pick.append(img,text);
     pick.onclick=()=>run(async()=>{
      const answer=await fetch(address);
      if(!answer.ok)throw new Error(tr('picture_failed','Das Bild lässt sich nicht lesen.'));
      const form=new FormData();form.append('cover',await thumbnail(await answer.blob()),'card.jpg');
      await request(cardPath(card.id)+'/image',{method:'POST',body:form});
     });
     item.append(pick);return item;
    }));
   }catch(e){message(t(e.message,e.message),true)}
   search.disabled=false;
  });
  box.append(words,search,note,grid);info.append(box);
 }

 globalThis.mupiboxCardExtras=(card,buttons,info)=>{
  if(card.albums){
   const label=document.createElement('label'),name=document.createElement('span'),select=document.createElement('select');
   name.textContent=tr('album','Album beim Auflegen');
   for(const album of card.albums){const option=document.createElement('option');option.value=album.id;option.textContent=album.name;select.append(option)}
   select.value=card.album;
   select.onchange=()=>run(()=>request(cardPath(card.id)+'/album',{method:'PUT',body:JSON.stringify({album:select.value})}));
   label.append(name,select);info.append(label);
  }
  if(card.flex){const mark=document.createElement('small');mark.textContent=tr('flex','Flex-Karte');info.append(mark)}
  if(card.has_image){
   const img=document.createElement('img');img.className='rfid-card-picture';img.alt='';img.width=56;img.height=56;
   img.src=cardPath(card.id)+'/image?v='+Date.now();info.prepend(img);
  }
  const file=document.createElement('input');file.type='file';file.accept='image/png,image/jpeg,image/gif';file.hidden=true;
  file.onchange=()=>{if(!file.files[0])return;run(async()=>{
   const form=new FormData();form.append('cover',await thumbnail(file.files[0]),'card.jpg');
   await request(cardPath(card.id)+'/image',{method:'POST',body:form});
  })};
  buttons.append(file,button(tr('picture','Bild wählen'),()=>file.click()));
  buttons.append(button(tr('picture_search','Bild online suchen'),()=>{
   const open=info.querySelector('.rfid-picture-search');
   if(open)open.remove();else pictureSearch(card,info);
  }));
  if(card.has_image)buttons.append(button(tr('picture_remove','Bild entfernen'),()=>run(()=>request(cardPath(card.id)+'/image',{method:'DELETE'}))));
  if(!['reward-daily-time','player-action','community-app'].includes(card.target_type)){
   // The small black and white picture for the OLED display.
   const dots=document.createElement('input');dots.type='file';dots.accept='image/png,image/jpeg';dots.hidden=true;
   dots.onchange=()=>{if(!dots.files[0])return;run(async()=>{
    const form=new FormData();form.append('image',dots.files[0]);
    await request(cardPath(card.id)+'/oled-image',{method:'POST',body:form});
   })};
   buttons.append(dots,button(tr('oled_picture','OLED-Bild wählen'),()=>dots.click()));
   if(card.has_oled_image){
    const img=document.createElement('img');img.className='rfid-card-dots';img.alt='';img.width=128;img.height=50;
    img.src=cardPath(card.id)+'/oled-image?v='+Date.now();info.append(img);
    buttons.append(button(tr('oled_picture_remove','OLED-Bild entfernen'),()=>run(()=>request(cardPath(card.id)+'/oled-image',{method:'DELETE'}))));
   }
  }
  if(!['reward-daily-time','player-action','community-app'].includes(card.target_type))buttons.append(button(card.flex?tr('flex_end','Flex-Karte aufheben'):tr('flex_set','Als Flex-Karte'),
   ()=>run(()=>request('/api/admin/rfid/flex',{method:'PUT',body:JSON.stringify({id:card.flex?'':card.id})}))));
 };

 // Spoken notes: one switch and sentence each.
 const notes=$('rfid-notes-list'),save=$('rfid-notes-save');
 async function loadNotes(){
  if(!notes)return;
  const data=await request('/api/admin/announcements',{skipLoginOn401:true});
  $('rfid-notes-speech').hidden=data.speech_ready;
  notes.replaceChildren(...data.items.map(item=>{
   const row=document.createElement('div'),label=document.createElement('label'),box=document.createElement('input'),name=document.createElement('span'),text=document.createElement('input');
   label.className='toggle';box.type='checkbox';box.checked=item.enabled;name.textContent=tr('note_'+item.key,item.key);label.append(box,name);
   text.type='text';text.maxLength=300;text.value=item.text;text.placeholder=item.default_text;text.setAttribute('aria-label',name.textContent);
   row.dataset.key=item.key;row.append(label,text);return row;
  }));
  save.disabled=false;
 }
 if(save)save.onclick=async()=>{
  const items={};
  for(const row of notes.children){const [label,text]=row.children;items[row.dataset.key]={enabled:label.children[0].checked,text:text.value}}
  try{await request('/api/admin/announcements',{method:'PUT',body:JSON.stringify({items})});message(tr('notes_saved','Ansagen gespeichert.'));await loadNotes()}
  catch(e){message(e.message,true)}
 };
 const seconds=$('rfid-album-window');
 if(seconds)seconds.onchange=async()=>{
  try{await request('/api/admin/rfid/album-window',{method:'PUT',body:JSON.stringify({seconds:Number(seconds.value)})});message(tr('window_saved','Zeit gespeichert.'))}
  catch(e){message(e.message,true)}
 };
 document.addEventListener('mupibox-admin-route',event=>{
  if(event.detail.view!=='rfid-cards')return;
  loadNotes().catch(()=>{});
  if(seconds)request('/api/admin/rfid/album-window',{skipLoginOn401:true}).then(data=>{seconds.value=data.seconds}).catch(()=>{});
 });

 const panel=$('rfid-table');if(!panel)return;
 const input=$('rfid-table-file'),result=$('rfid-table-result'),apply=$('rfid-table-apply');
 let text='';
 const send=async(write)=>{
  const report=await request('/api/admin/rfid/import'+(write?'?apply=1':''),{method:'POST',headers:{'Content-Type':'text/csv'},body:text});
  let line=tr(write?'imported':'preview',write?'{added} neu, {changed} geändert, {unchanged} unverändert.':'Die Tabelle bringt {added} neue Karten, ändert {changed} und lässt {unchanged} wie sie sind.',report);
  if(report.rejected_lines?.length)line+=' '+tr('rejected','Nicht übernommen (Zeilen): {lines}',{lines:report.rejected_lines.join(', ')});
  result.textContent=line;
  apply.hidden=write||!(report.added||report.changed);
  if(write)await loadRFIDBindings();
 };
 const fail=error=>{
  apply.hidden=true;
  const known={'the table is empty':'bad_table','the table cannot be read':'bad_table','the table is not UTF-8':'bad_table',
   'the columns UID, Art and Adresse are needed':'columns','the table has more than 500 cards':'too_large','the table is too large':'too_large'};
  const key=known[error.message];
  result.textContent=key?tr(key,{bad_table:'Die Tabelle lässt sich nicht lesen.',columns:'Es fehlen die Spalten UID, Art und Adresse.',too_large:'Die Tabelle ist zu groß.'}[key]):error.message;
 };
 $('rfid-table-export').onclick=()=>{location.href='/api/admin/rfid/export'};
 $('rfid-table-import').onclick=()=>input.click();
 input.onchange=async()=>{
  const chosen=input.files[0];if(!chosen)return;
  try{if(chosen.size>256*1024)throw new Error(tr('too_large','Die Tabelle ist zu groß.'));text=await chosen.text();await send(false)}catch(e){fail(e)}
  input.value='';
 };
 apply.onclick=async()=>{apply.disabled=true;try{await send(true)}catch(e){fail(e)}apply.disabled=false};
})();
