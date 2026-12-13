'use strict';
// Expert-only bulk editor for the existing /api/admin/navigation document.
// All edits stay in a private draft until explicitly confirmed and saved.
(function(){
 const KEYS=['kind','category_id','id','label_de','label_en','provider','source_type','source_ref','sort_mode','display_mode','collection','flatten_children','offline_cache_mode','child_offline_downloads'];
 const PROVIDER_TYPES={
  'local-library':['library','path'],'nas-library':['path'],'mixed-collection':['rows'],
  'resume-list':['limit'],audible:['book','collection'],spotify:[],
  'music-assistant':[],piano:[],tonstudio:[],games:[],
  'coloring-book':[],gallery:[],'random-playback':[],jellyfin:[],
  stream:['url'],podcast:['feed'],'ard-sounds':['show'],radio:[]
 };
 const PROVIDER_LABEL_KEYS={
  'local-library':'source_local','nas-library':'source_nas',
  'mixed-collection':'source_mixed_collection','resume-list':'source_resume',
  audible:'source_audible',spotify:'source_spotify',
  'music-assistant':'source_music_assistant',piano:'source_piano',
  tonstudio:'source_tonstudio',games:'source_games',
  'coloring-book':'source_coloring_book',gallery:'source_gallery',
  'random-playback':'random_playback_title',jellyfin:'source_jellyfin',
  stream:'source_stream',podcast:'source_podcast','ard-sounds':'source_ard_sounds',
  radio:'source_radio'
 };
 const SOURCE_TYPE_LABEL_KEYS={library:'type_library',path:'type_path',
  limit:'type_limit',book:'type_audible_book',collection:'audible_mode_collection',
  artist:'type_artist',playlist:'type_playlist',album:'type_album',
  show:'type_show',track:'type_track',url:'type_url',feed:'type_feed',rows:'source_mixed_collection'};
 const DISPLAY_MODES=['inherit','vertical','horizontal','coverflow'];
 const OFFLINE_MODES=['off','1','3','5','10','all'];
 const UNUSED_SOURCES=new Set(['spotify','radio','music-assistant','jellyfin','piano','tonstudio','games','coloring-book','gallery','random-playback']);
 const NON_COLLECTION_PROVIDERS=new Set(['piano','tonstudio','games','coloring-book','gallery','random-playback']);
 const BOOLEAN_KEYS=new Set(['collection','flatten_children','child_offline_downloads']);
 const CATEGORY_SORT_MODES=['manual','alpha_asc','alpha_desc'];
 const MEDIA_SORT_MODES=['manual','alpha_asc','alpha_desc','natural_asc','natural_desc','numeric_asc','numeric_desc','date_asc','date_desc'];
 // Keep the select, CSV/JSON import validator and the server's accepted modes aligned.
 function sortOptions(record){
  const category=record.kind==='category';
  const dateIsRelease=record.provider==='spotify';
  const labels={
   manual:t('sort_manual','Manuell (Reihenfolge wie hinzugefügt)'),
   alpha_asc:t('sort_alpha_asc','Alphabetisch A → Z'),
   alpha_desc:t('sort_alpha_desc','Alphabetisch Z → A'),
   natural_asc:t('sort_natural_asc','Alphanumerisch A → Z (2 vor 10)'),
   natural_desc:t('sort_natural_desc','Alphanumerisch Z → A (10 vor 2)'),
   numeric_asc:t('sort_numeric_asc','Folgenummer aufsteigend'),
   numeric_desc:t('sort_numeric_desc','Folgenummer absteigend'),
   date_asc:dateIsRelease?t('sort_release_asc','Erscheinungsdatum: älteste zuerst'):t('sort_date_asc','Hinzugefügt: älteste zuerst'),
   date_desc:dateIsRelease?t('sort_release_desc','Erscheinungsdatum: neueste zuerst'):t('sort_date_desc','Hinzugefügt: neueste zuerst')
  };
  return (category?CATEGORY_SORT_MODES:MEDIA_SORT_MODES).map(value=>({value,label:labels[value]}));
 }
 const COLUMN_LABELS={
  kind:['Typ','Type'],category_id:['Kategorie-ID','Category ID'],id:['ID','ID'],
  label_de:['Name DE','Name DE'],label_en:['Name EN','Name EN'],
  provider:['Provider','Provider'],source_type:['Quelltyp','Source type'],
  source_ref:['Quelle / Pfad / URL','Source / path / URL'],sort_mode:['Sortierung','Sorting'],
  display_mode:['Darstellung','Display'],collection:['Sammlung','Collection'],
  flatten_children:['Direktanzeige','Flatten'],offline_cache_mode:['Offline-Cache','Offline cache'],
  child_offline_downloads:['Downloads','Downloads']
 };
 const state={open:false,mode:'table',rows:[],base:null,dirty:false,busy:false,draggingID:''};
 const byId=id=>document.getElementById(id);
 const tr=(key,de,en)=>t('bulk_'+key,locale==='de'?de:en);
 const copy=o=>JSON.parse(JSON.stringify(o));
 const bool=v=>v===true||String(v).toLowerCase()==='true'||String(v)==='1'||String(v).toLowerCase()==='ja';
 const fieldLabel=key=>(COLUMN_LABELS[key]||[key,key])[locale==='de'?0:1];
 const isId=v=>/^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(v);
 const quoteCSV=(s,delimiter)=>{s=String(s??'');return /["\r\n]/.test(s)||s.includes(delimiter)?'"'+s.replace(/"/g,'""')+'"':s};
 function asRecords(doc){
  const result=[];
  for(const cat of doc.categories||[]){
   result.push({kind:'category',category_id:'',id:cat.id,label_de:cat.labels?.de||'',label_en:cat.labels?.en||'',
    provider:'',source_type:'',source_ref:'',sort_mode:cat.sort_mode||'',display_mode:'',
    collection:false,flatten_children:!!cat.flatten_children,offline_cache_mode:'',child_offline_downloads:false,
    source:copy(cat)});
   for(const row of cat.rows||[]){
    result.push({kind:'media',category_id:cat.id,id:row.id,label_de:row.labels?.de||'',label_en:row.labels?.en||'',
     provider:row.provider||'',source_type:row.source_type||'',source_ref:row.source_ref||'',
     sort_mode:row.sort_mode||'',display_mode:row.display_mode||'',collection:!!row.collection,
     flatten_children:false,offline_cache_mode:row.offline_cache_mode||'',child_offline_downloads:!!row.child_offline_downloads,
     source:copy(row)});
   }
  }
  return result;
 }
 function fromRecords(records){
  const categories=[],lookup=new Map(),ids=new Set();
  for(const rec of records){
   const id=String(rec.id||'').trim();
   if(!isId(id))throw Error(tr('invalid_id','Ungültige ID: ','Invalid ID: ')+id);
   if(ids.has(id))throw Error(tr('duplicate_id','Doppelte ID: ','Duplicate ID: ')+id);
   ids.add(id);
   if(rec.kind!=='category'&&rec.kind!=='media')throw Error(tr('invalid_kind','Ungültiger Zeilentyp','Invalid row type'));
   if(rec.kind==='category'){
    const c=copy(rec.source||{});
    c.id=id;c.rows=[];
    c.labels=changedLabels(c.labels,rec);
    c.sort_mode=String(rec.sort_mode||'');
    c.flatten_children=bool(rec.flatten_children);
    if(!Object.keys(c.labels).length)throw Error(tr('missing_label','Name fehlt bei ','Missing name for ')+id);
    if(c.sort_mode&&!CATEGORY_SORT_MODES.includes(c.sort_mode))throw Error('sort_mode: '+id);
    categories.push(c);lookup.set(id,c);
   }
  }
  for(const rec of records){
   if(rec.kind!=='media')continue;
   const parent=lookup.get(String(rec.category_id||'').trim());
   if(!parent)throw Error(tr('missing_category','Kategorie nicht vorhanden für ','Missing category for ')+rec.id);
   const row=copy(rec.source||{});
   row.id=String(rec.id||'').trim();
   row.labels=changedLabels(row.labels,rec);
   row.provider=String(rec.provider||'').trim();
   row.source_type=String(rec.source_type||'').trim();
   row.source_ref=String(rec.source_ref||'');
   row.sort_mode=String(rec.sort_mode||'');
   row.display_mode=String(rec.display_mode||'');
   row.collection=bool(rec.collection);
   row.offline_cache_mode=String(rec.offline_cache_mode||'');
   row.child_offline_downloads=bool(rec.child_offline_downloads);
   if(!row.provider)throw Error(tr('missing_provider','Provider fehlt bei ','Missing provider for ')+row.id);
   if(row.collection&&!Object.keys(row.labels).length)throw Error(tr('missing_label','Name fehlt bei ','Missing name for ')+row.id);
   if(row.source_type&&!isId(row.source_type))throw Error('source_type: '+row.id);
   if(row.source_ref.length>2048)throw Error('source_ref: '+row.id);
   if(row.sort_mode&&!MEDIA_SORT_MODES.includes(row.sort_mode)){
    // The backend is authoritative; keep the full JSON editor available for newer values.
    throw Error('sort_mode: '+row.id);
   }
   if(row.display_mode&&!['inherit','vertical','horizontal','coverflow'].includes(row.display_mode))throw Error('display_mode: '+row.id);
   parent.rows.push(row);
  }
  return {categories};
 }
 function changedLabels(labels,rec){
  const result={...(labels||{})};
  for(const lang of ['de','en']){
   const value=String(rec['label_'+lang]||'').trim();
   if(value){if(value.length>160)throw Error('label_'+lang+': '+rec.id);result[lang]=value}
   else delete result[lang];
  }
  return result;
 }
 function validateDocument(doc){
  if(!doc||!Array.isArray(doc.categories))throw Error(tr('invalid_json','JSON muss categories als Array enthalten.','JSON must have a categories array.'));
  // Validate every JSON edit against the same common constraints as table/CSV.
  return fromRecords(asRecords(doc));
 }
 function toCSV(rows,delimiter=';'){
  return '\uFEFF'+KEYS.join(delimiter)+'\r\n'+rows.map(row=>KEYS.map(key=>quoteCSV(BOOLEAN_KEYS.has(key)?!!row[key]:row[key],delimiter)).join(delimiter)).join('\r\n')+'\r\n';
 }
 function parseDelimited(text,delimiter){
  const records=[];let record=[],value='',quoted=false;
  text=String(text||'').replace(/^\uFEFF/,'');
  for(let i=0;i<text.length;i++){
   const c=text[i];
   if(quoted){
    if(c==='"'&&text[i+1]==='"'){value+='"';i++}
    else if(c==='"')quoted=false;
    else value+=c;
   }else if(c==='"'&&value==='')quoted=true;
   else if(c===delimiter){record.push(value);value=''}
   else if(c==='\n'){record.push(value);records.push(record);record=[];value=''}
   else if(c==='\r'&&text[i+1]==='\n'){}
   else value+=c;
  }
  if(quoted)throw Error(tr('unclosed_quote','Nicht geschlossenes CSV-Anführungszeichen.','Unclosed CSV quote.'));
  if(value!==''||record.length){record.push(value);records.push(record)}
  return records.filter(row=>row.some(v=>v!==''));
 }
 function parseCSV(text){
  const firstLine=String(text).split(/\r?\n/,1)[0];
  const delimiter=firstLine.includes('\t')?'\t':firstLine.includes(';')?';':',';
  const data=parseDelimited(text,delimiter),header=(data.shift()||[]).map(s=>s.trim());
  if(!header.includes('kind')||!header.includes('id')||!header.includes('category_id'))throw Error(tr('invalid_header','CSV benötigt kind, category_id und id.','CSV requires kind, category_id and id.'));
  const ids=new Set(),existing=new Map(state.rows.map(row=>[row.kind+':'+row.id,row]));
  return data.map((cols,index)=>{
   const obj={};header.forEach((key,i)=>{if(KEYS.includes(key))obj[key]=cols[i]??''});
   obj.kind=String(obj.kind||'').toLowerCase().trim();
   obj.id=String(obj.id||'').trim();
   if(ids.has(obj.id))throw Error(tr('duplicate_id','Doppelte ID: ','Duplicate ID: ')+obj.id);
   ids.add(obj.id);
   const previous=existing.get(obj.kind+':'+obj.id);
   if(!previous&&!header.includes('provider')&&obj.kind==='media')throw Error(tr('invalid_header','Provider-Spalte fehlt.','Provider column missing.'));
   for(const key of KEYS)if(!(key in obj))obj[key]=previous?.[key]??'';
   for(const key of BOOLEAN_KEYS)obj[key]=bool(obj[key]);
   obj.source=copy(previous?.source||{});
   return obj;
  });
 }
 function error(message){
  const el=byId('bulk-edit-status');
  el.textContent=message;el.dataset.state='error';
 }
 function info(message){
  const el=byId('bulk-edit-status');
  el.textContent=message;el.dataset.state='ok';
 }
 function markDirty(){state.dirty=true;info(tr('unsaved','Entwurf geändert – noch nicht gespeichert.','Draft changed – not saved.'))}
 function getCandidate(){
  if(state.mode==='json')return validateDocument(JSON.parse(byId('bulk-edit-text').value));
  if(state.mode==='csv')return fromRecords(parseCSV(byId('bulk-edit-text').value));
  return fromRecords(state.rows);
 }
 function counts(doc){
  const before=state.base?.categories||[],after=doc.categories||[];
  const beforeRows=before.flatMap(c=>(c.rows||[]).map((r,order)=>({...r,parent_id:c.id,order})));
  const afterRows=after.flatMap(c=>(c.rows||[]).map((r,order)=>({...r,parent_id:c.id,order})));
  const categoriesWithoutChildren=items=>items.map((c,order)=>({...c,rows:[],order}));
  const n=(oldRows,newRows)=>{
   const oldMap=new Map(oldRows.map(r=>[r.id,r])),newMap=new Map(newRows.map(r=>[r.id,r]));
   return {added:newRows.filter(r=>!oldMap.has(r.id)).length,
    removed:oldRows.filter(r=>!newMap.has(r.id)).length,
    modified:newRows.filter(r=>oldMap.has(r.id)&&JSON.stringify(r)!==JSON.stringify(oldMap.get(r.id))).length};
  };
  return {categories:n(categoriesWithoutChildren(before),categoriesWithoutChildren(after)),media:n(beforeRows,afterRows)};
 }
 function formatCounts(c){
  const str=(label,x)=>label+': +'+x.added+' / -'+x.removed+' / '+x.modified+' '+tr('modified','geändert','modified');
  return str(tr('categories','Kategorien','Categories'),c.categories)+'; '+str(tr('media','Medien','Media'),c.media);
 }
 function preview(){
  try{
   const doc=getCandidate(),c=counts(doc);
   const before=JSON.stringify(fromRecords(asRecords(state.base))),after=JSON.stringify(doc);
   info(tr('preview_ok','Prüfung OK. ','Validation OK. ')+formatCounts(c)+(before===after?' · '+tr('no_changes','Keine Änderungen','No changes'):''));
   return doc;
  }catch(e){error(e.message);return null}
 }
 function makeElement(tag,cls,txt){
  const el=document.createElement(tag);
  if(cls)el.className=cls;
  if(txt!==undefined)el.textContent=txt;
  return el;
 }
 // The backend stores manual order as the order of each category's rows. The
 // spreadsheet's arrows and category picker operate on the draft, never the DB.
 function categoryRows(records,categoryID){
  return records.filter(item=>item.kind==='media'&&item.category_id===categoryID);
 }
 function mediaReferences(records,record){
  return categoryRows(records,record.category_id).filter(other=>{
   if(other.id===record.id||other.provider!=='mixed-collection')return false;
   try{return JSON.parse(other.source_ref||'[]').includes(record.id)}
   catch(_){return false}
  });
 }
 function assertCanRelocate(records,record,toCategory){
  if(record.category_id===toCategory)return;
  if(mediaReferences(records,record).length){
   throw Error(tr('linked','Medium ist noch Teil einer gemischten Sammlung. Dort zuerst lösen.','Media is used in a mixed collection. Unlink it there first.'));
  }
  if(record.provider==='mixed-collection'){
   let members=[];
   try{members=JSON.parse(record.source_ref||'[]')}catch(_){members=['invalid']}
   if(members.length)throw Error(tr('linked_collection','Gemischte Sammlung mit Mitgliedern kann nicht allein verschoben werden.','Mixed collection with members cannot move by itself.'));
  }
 }
 function moveRecord(records,id,direction){
  const rec=records.find(item=>item.kind==='media'&&item.id===id);
  if(!rec)return false;
  const siblings=categoryRows(records,rec.category_id);
  const at=siblings.indexOf(rec),neighbor=siblings[at+direction];
  if(!neighbor)return false;
  const a=records.indexOf(rec),b=records.indexOf(neighbor);
  [records[a],records[b]]=[records[b],records[a]];
  const parent=records.find(item=>item.kind==='category'&&item.id===rec.category_id);
  if(parent)parent.sort_mode='manual';
  return true;
 }
 function moveCategory(records,id,direction){
  const categories=records.filter(item=>item.kind==='category');
  const cat=categories.find(item=>item.id===id),neighbor=categories[categories.indexOf(cat)+direction];
  if(!cat||!neighbor)return false;
  const order=categories.map(item=>item.id);
  const index=order.indexOf(id);
  [order[index],order[index+direction]]=[order[index+direction],order[index]];
  const old=records.slice();
  records.splice(0,records.length,...order.flatMap(cid=>old.filter(item=>
   (item.kind==='category'&&item.id===cid)||(item.kind==='media'&&item.category_id===cid))));
  return true;
 }
 function moveToCategory(records,id,targetID){
  const record=records.find(item=>item.kind==='media'&&item.id===id);
  const target=records.find(item=>item.kind==='category'&&item.id===targetID);
  if(!record||!target)throw Error(tr('missing_category','Kategorie nicht vorhanden für ','Missing category for ')+id);
  if(record.category_id===targetID)return false;
  assertCanRelocate(records,record,targetID);
  const index=records.indexOf(record);
  records.splice(index,1);
  record.category_id=targetID;
  const group=records.filter(item=>item.kind==='media'&&item.category_id===targetID);
  const after=group.length?records.indexOf(group[group.length-1]):records.indexOf(target);
  records.splice(after+1,0,record);
  target.sort_mode='manual';
  return true;
 }
 function placeMedia(records,id,targetID,after=false){
  const rec=records.find(item=>item.kind==='media'&&item.id===id);
  const target=records.find(item=>item.kind==='media'&&item.id===targetID);
  if(!rec||!target||rec===target)return false;
  const original=records.map(item=>item.kind==='media'?item.id+':'+item.category_id:item.id).join('|');
  const parentBefore=records.find(item=>item.kind==='category'&&item.id===target.category_id)?.sort_mode;
  if(rec.category_id!==target.category_id)moveToCategory(records,id,target.category_id);
  const index=records.indexOf(rec);
  records.splice(index,1);
  records.splice(records.indexOf(target)+(after?1:0),0,rec);
  const parent=records.find(item=>item.kind==='category'&&item.id===target.category_id);
  if(parent)parent.sort_mode='manual';
  return records.map(item=>item.kind==='media'?item.id+':'+item.category_id:item.id).join('|')!==original||parentBefore!=='manual';
 }
 function providerOptions(rec){
  const enabled=typeof providerEnabledForContent==='function'?providerEnabledForContent:null;
  const values=Object.keys(PROVIDER_TYPES)
   .filter(value=>value===rec.provider||!enabled||enabled(value))
   .map(value=>({value,label:t(PROVIDER_LABEL_KEYS[value],value)}))
   .sort((a,b)=>a.label.localeCompare(b.label,locale,{sensitivity:'base'}));
  return values;
 }
 function selectOptions(rec,key,records=state.rows){
  const make=(values,labelFn)=>values.map(value=>({value,label:labelFn(value)}));
  if(key==='category_id')return records.filter(r=>r.kind==='category')
   .map(cat=>({value:cat.id,label:(cat.label_de||cat.label_en||cat.id)+' ('+cat.id+')'}));
  if(key==='provider')return providerOptions(rec);
  if(key==='source_type'){
   if(UNUSED_SOURCES.has(rec.provider))return null;
   return make(PROVIDER_TYPES[rec.provider]||[],value=>t(SOURCE_TYPE_LABEL_KEYS[value],value));
  }
  if(key==='sort_mode')return sortOptions(rec);
  if(key==='display_mode')return make(DISPLAY_MODES,value=>t({
   inherit:'content_display_inherit',vertical:'content_display_vertical',
   horizontal:'content_display_horizontal',coverflow:'content_display_coverflow'
  }[value],value));
  if(key==='offline_cache_mode'&&rec.provider==='podcast')return make(OFFLINE_MODES,value=>t({
   off:'podcast_cache_off','1':'podcast_cache_last_1','3':'podcast_cache_last_3',
   '5':'podcast_cache_last_5','10':'podcast_cache_last_10',all:'podcast_cache_all'
  }[value],value));
  if(key==='source_ref'&&rec.provider==='local-library'&&rec.source_type==='path'&&typeof localDirectories!=='undefined'){
   const dirs=(localDirectories||[]).map(item=>item.path).filter(Boolean);
   return dirs.length?make(dirs,value=>value):null;
  }
  if(key==='source_ref'&&rec.provider==='nas-library'&&typeof nasSources!=='undefined'){
   const sources=(nasSources||[]).filter(item=>item.ref).map(item=>({value:item.ref,label:item.label||item.ref}));
   return sources.length?sources:null;
  }
  return null;
 }
 function isApplicable(rec,key){
  if(rec.kind==='category')
   return !['category_id','provider','source_type','source_ref','display_mode','collection','offline_cache_mode','child_offline_downloads'].includes(key);
  if(key==='flatten_children')return false;
  if(key==='source_type'&&UNUSED_SOURCES.has(rec.provider))return false;
  if(key==='source_ref'&&UNUSED_SOURCES.has(rec.provider))return false;
  if(key==='offline_cache_mode'||key==='child_offline_downloads')return rec.provider==='podcast';
  if(key==='collection'&&NON_COLLECTION_PROVIDERS.has(rec.provider))return false;
  if(key==='sort_mode'&&['audible','ard-sounds'].includes(rec.provider))return false;
  return true;
 }
 function chooseProvider(rec,value){
  if(value===rec.provider)return false;
  if(rec.source?.provider===rec.provider&&
   !window.confirm(tr('provider_warning','Provider wechseln? Quelltyp, Quelle und Offline-Einstellungen dieses Mediums werden zurückgesetzt.','Change provider? Source type, source and offline settings for this medium will be reset.')))return false;
  rec.provider=value;
  const types=PROVIDER_TYPES[value]||[];
  rec.source_type=types[0]||'';
  rec.source_ref=value==='mixed-collection'?'[]':value==='resume-list'?'10':value==='audible'?'':'';
  rec.collection=value==='mixed-collection';
  rec.offline_cache_mode='off';
  rec.child_offline_downloads=false;
  rec.sort_mode='manual';
  rec.display_mode='inherit';
  return true;
 }
 function assignField(rec,key,value){
  if(key==='category_id')return moveToCategory(state.rows,rec.id,value);
  if(key==='provider')return chooseProvider(rec,value);
  if(key==='source_type'){
   if(rec.source_type===value)return false;
   rec.source_type=value;
   rec.source_ref=value==='rows'?'[]':value==='limit'?'10':value==='collection'?'[]':'';
   return true;
  }
  const next=BOOLEAN_KEYS.has(key)?bool(value):value;
  if(rec[key]===next)return false;
  rec[key]=next;return true;
 }
 function renderTable(){
  const root=byId('bulk-edit-table');root.replaceChildren();
  const table=makeElement('table','bulk-table');
  const head=document.createElement('thead'),header=document.createElement('tr');
  for(const key of KEYS)header.append(makeElement('th','',fieldLabel(key)));
  header.append(makeElement('th','',tr('actions','Aktionen','Actions')));
  head.append(header);table.append(head);
  const tbody=document.createElement('tbody');
  state.rows.forEach((record,ri)=>{
   const trEl=makeElement('tr',record.kind==='category'?'bulk-category-row':'');
   trEl.dataset.index=ri;
   trEl.ondragover=event=>{
    if(!state.draggingID||state.draggingID===record.id)return;
    event.preventDefault();
    event.dataTransfer.dropEffect='move';trEl.classList.add('bulk-drop-target');
   };
   trEl.ondragleave=()=>trEl.classList.remove('bulk-drop-target');
   trEl.ondrop=event=>{
    event.preventDefault();trEl.classList.remove('bulk-drop-target');
    const moving=state.draggingID;state.draggingID='';
    if(!moving)return;
    try{
     const done=record.kind==='category'
      ?moveToCategory(state.rows,moving,record.id)
      :placeMedia(state.rows,moving,record.id,
       event.clientY>trEl.getBoundingClientRect().top+trEl.getBoundingClientRect().height/2);
     if(done){markDirty();renderTable()}
    }catch(e){error(e.message);renderTable();error(e.message)}
   };
   for(let ci=0;ci<KEYS.length;ci++){
    const key=KEYS[ci],td=document.createElement('td');
    if(key==='kind'){
     td.append(makeElement('strong','',record.kind==='category'?tr('category','Kategorie','Category'):tr('medium','Medium','Media')));
    }else if(!isApplicable(record,key)){
     td.textContent='—';
    }else if(key==='sort_mode'){
     const select=document.createElement('select');
     select.dataset.key=key;select.dataset.row=ri;select.dataset.col=ci;
     select.classList.add('bulk-sort-select');
     select.setAttribute('aria-label',fieldLabel(key)+' '+(ri+1));
     const choices=sortOptions(record);
     // Preserve the original empty value on older navigation documents.
     if(!record.sort_mode)choices.unshift({value:'',label:'—'});
     for(const choice of choices){
      const option=document.createElement('option');option.value=choice.value;option.textContent=choice.label;
      select.append(option);
     }
     select.value=String(record.sort_mode||'');
     select.onchange=()=>{record.sort_mode=select.value;markDirty()};
     td.append(select);
    }else{
     const choices=selectOptions(record,key);
     const isBool=BOOLEAN_KEYS.has(key);
     if(choices||isBool){
      const select=document.createElement('select');
      select.dataset.key=key;select.dataset.row=ri;select.dataset.col=ci;
      const options=isBool?[{value:'false',label:tr('no','Nein','No')},{value:'true',label:tr('yes','Ja','Yes')}]:choices.slice();
      const current=String(isBool?!!record[key]:record[key]??'');
      if(!options.some(item=>item.value===current))options.unshift({value:current,
       label:current?tr('previous','Gespeichert: ','Saved: ')+current:tr('empty_option','— Nicht festgelegt —','— Not set —')});
      for(const item of options){
       const option=document.createElement('option');option.value=item.value;option.textContent=item.label;select.append(option);
      }
      select.value=current;
      select.setAttribute('aria-label',fieldLabel(key)+' '+(ri+1));
      select.onchange=()=>{
       try{
        if(assignField(record,key,select.value)){markDirty();renderTable()}
        else select.value=current;
       }catch(e){error(e.message);select.value=current}
      };
      td.append(select);
     }else{
      const input=document.createElement('input');input.type=key==='source_ref'&&record.provider==='resume-list'?'number':'text';
      if(input.type==='number'){input.min='1';input.max='100'}
      input.value=String(record[key]??'');
      input.setAttribute('aria-label',fieldLabel(key)+' '+(ri+1));
      input.dataset.key=key;input.dataset.row=ri;input.dataset.col=ci;
      if(key==='source_ref')input.classList.add('bulk-source-input');
      input.oninput=()=>{record[key]=input.value;markDirty()};
      input.onpaste=event=>{
       const text=event.clipboardData?.getData('text/plain');
       if(!text||(!text.includes('\t')&&!text.includes('\n')))return;
       event.preventDefault();
       try{
        const grid=parseDelimited(text,'\t'),changes=[];
        grid.forEach((values,r)=>values.forEach((value,c)=>{
         const target=state.rows[ri+r],field=KEYS[ci+c];
         if(!target||!field||field==='kind'||field==='category_id'||field==='provider'||!isApplicable(target,field))return;
         if(field==='sort_mode'){
          const option=sortOptions(target).find(option=>option.value===value||option.label===value);
          if(value&&!option)throw Error(tr('invalid_sort','Ungültige Sortierung: ','Invalid sort mode: ')+value);
          value=option?.value||'';
         }
         changes.push({target,field,value});
        }));
        changes.forEach(change=>{assignField(change.target,change.field,change.value)});
        markDirty();renderTable();
       }catch(e){error(e.message)}
      };
      td.append(input);
     }
    }
    trEl.append(td);
   }
   const cell=document.createElement('td');
   if(record.kind==='media'){
    const handle=makeElement('span','bulk-drag-handle','⋮⋮');
    handle.draggable=true;handle.tabIndex=0;
    handle.title=tr('drag','Ziehen, um die Position oder Kategorie zu ändern','Drag to change order or category');
    handle.setAttribute('aria-label',handle.title+' '+record.id);
    handle.ondragstart=event=>{
     state.draggingID=record.id;
     event.dataTransfer.effectAllowed='move';
     event.dataTransfer.setData('text/plain',record.id);
    };
    handle.ondragend=()=>{state.draggingID='';document.querySelectorAll('.bulk-drop-target').forEach(el=>el.classList.remove('bulk-drop-target'))};
    cell.append(handle);
   }
   const records=record.kind==='category'?state.rows.filter(item=>item.kind==='category'):categoryRows(state.rows,record.category_id);
   const pos=records.indexOf(record);
   for(const [symbol,direction,title] of [['↑',-1,tr('move_up','Nach oben','Move up')],['↓',1,tr('move_down','Nach unten','Move down')]]){
    const btn=makeElement('button','bulk-move',symbol);
    btn.type='button';btn.title=title;btn.setAttribute('aria-label',title+' '+record.id);
    btn.disabled=pos+direction<0||pos+direction>=records.length;
    btn.onclick=()=>{
     const done=record.kind==='category'?moveCategory(state.rows,record.id,direction):moveRecord(state.rows,record.id,direction);
     if(done){markDirty();renderTable()}
    };
    cell.append(btn);
   }
   const remove=makeElement('button','bulk-remove',tr('remove','Entfernen','Remove'));
   remove.type='button';remove.onclick=()=>{
    if(record.kind==='category'&&categoryRows(state.rows,record.id).length){
     return error(tr('category_not_empty','Kategorie enthält noch Medien. Bitte diese zuerst verschieben oder entfernen.','Category still has media. Move or remove them first.'));
    }
    if(record.kind==='media'&&mediaReferences(state.rows,record).length){
     return error(tr('linked','Medium ist noch Teil einer gemischten Sammlung. Dort zuerst lösen.','Media is used in a mixed collection. Unlink it there first.'));
    }
    state.rows.splice(ri,1);markDirty();renderTable()
   };
   cell.append(remove);trEl.append(cell);tbody.append(trEl);
  });
  table.append(tbody);root.append(table);
  byId('bulk-edit-count').textContent=state.rows.length+' '+tr('rows','Zeilen','rows');
 }
 function setMode(next){
  if(next===state.mode)return;
  try{
   if(state.mode==='json')state.rows=asRecords(validateDocument(JSON.parse(byId('bulk-edit-text').value)));
   else if(state.mode==='csv')state.rows=parseCSV(byId('bulk-edit-text').value);
   if(next==='csv')byId('bulk-edit-text').value=toCSV(state.rows);
   if(next==='json')byId('bulk-edit-text').value=JSON.stringify(fromRecords(state.rows),null,2);
   state.mode=next;
   byId('bulk-edit-table').hidden=next!=='table';
   byId('bulk-edit-text').hidden=next==='table';
   byId('bulk-edit-text').setAttribute('aria-label',next.toUpperCase());
   document.querySelectorAll('[data-bulk-mode]').forEach(btn=>btn.setAttribute('aria-pressed',String(btn.dataset.bulkMode===next)));
   if(next==='table')renderTable();
   info(tr('editing_mode','Bearbeitungsmodus: ','Editing mode: ')+next.toUpperCase());
  }catch(e){error(e.message)}
 }
 function download(file,text,type){
  const url=URL.createObjectURL(new Blob([text],{type}));
  const anchor=document.createElement('a');anchor.href=url;anchor.download=file;document.body.append(anchor);anchor.click();anchor.remove();
  setTimeout(()=>URL.revokeObjectURL(url),1000);
 }
 function nextID(prefix){
  let i=1;const existing=new Set(state.rows.map(r=>r.id));
  while(existing.has(prefix+'-'+i))i++;
  return prefix+'-'+i;
 }
 function add(kind){
  if(state.mode!=='table')setMode('table');
  if(state.mode!=='table')return;
  if(kind==='category'){
   state.rows.push({kind,category_id:'',id:nextID('category'),label_de:tr('new_category','Neue Kategorie','New category'),label_en:'',provider:'',source_type:'',source_ref:'',sort_mode:'alpha_asc',display_mode:'',collection:false,flatten_children:false,offline_cache_mode:'',child_offline_downloads:false,source:{}});
  }else{
   const categories=state.rows.filter(r=>r.kind==='category');
   if(!categories.length)return error(tr('add_category_first','Bitte zuerst eine Kategorie anlegen.','Create a category first.'));
   state.rows.push({kind:'media',category_id:categories.at(-1).id,id:nextID('medium'),label_de:'',label_en:'',provider:'local-library',source_type:'path',source_ref:'',sort_mode:'manual',display_mode:'inherit',collection:false,flatten_children:false,offline_cache_mode:'',child_offline_downloads:false,source:{}});
  }
  markDirty();renderTable();
 }
 async function apply(){
  if(state.busy||!adminExpertMode())return;
  const candidate=preview();if(!candidate)return;
  const previous=JSON.stringify(state.base),next=JSON.stringify(candidate);
  if(JSON.stringify(fromRecords(asRecords(state.base)))===next){info(tr('no_changes','Keine Änderungen','No changes'));return}
  if(JSON.stringify(navigation)!==previous)return error(tr('conflict','Die normale Inhaltsverwaltung wurde inzwischen geändert. Entwurf sichern und neu laden.','The regular content editor has changed. Export your draft and reload.'));
  const delta=counts(candidate);
  const confirmText=tr('confirm','Alle Änderungen jetzt auf der MuPiBox speichern?\n','Save all changes to MuPiBox now?\n')+
   formatCounts(delta)+'\n'+tr('confirm_extra','Änderungen an vorhandenen Zeilen werden ebenfalls übernommen.','Edits to existing entries will also be applied.');
  if(!window.confirm(confirmText))return;
  state.busy=true;byId('bulk-edit-apply').disabled=true;
  try{
   clearTimeout(navSaveTimer);navSaveTimer=null;
   if(navSaveInFlight)await navSaveInFlight;
   if(JSON.stringify(navigation)!==previous)throw Error(tr('conflict','Inhalte inzwischen geändert – bitte neu laden.','Content changed in the meantime – reload.'));
   await request('/api/admin/navigation',{method:'PUT',body:next});
   navigation=candidate;navLastSavedJSON=next;navSaveStatus('saved');renderNavigation();
   state.base=copy(candidate);state.rows=asRecords(candidate);state.dirty=false;
   if(state.mode==='json')byId('bulk-edit-text').value=JSON.stringify(candidate,null,2);
   if(state.mode==='csv')byId('bulk-edit-text').value=toCSV(state.rows);
   renderTable();info(tr('saved','Inhalte erfolgreich gespeichert.','Content saved successfully.'));
  }catch(e){error(tr('save_failed','Speichern fehlgeschlagen: ','Save failed: ')+e.message)}
  finally{state.busy=false;byId('bulk-edit-apply').disabled=false}
 }
 function resetDraft(){
  if(state.dirty&&!window.confirm(tr('discard','Ungespeicherte Änderungen verwerfen?','Discard unsaved changes?')))return;
  if(!navigation||!Array.isArray(navigation.categories))return error(tr('not_loaded','Inhalte noch nicht geladen.','Content not loaded.'));
  state.base=copy(navigation);state.rows=asRecords(state.base);state.dirty=false;
  const mode=state.mode;state.mode='table';renderTable();if(mode!=='table')setMode(mode);
  info(tr('ready','Entwurf geladen. Änderungen werden erst nach Bestätigung gespeichert.','Draft loaded. Changes are saved only after confirmation.'));
 }
 async function open(){
  if(!adminExpertMode())return;
  if(state.open){byId('content-bulk-panel').hidden=false;return}
  if(!navAutosaveReady)return error(tr('not_loaded','Inhalte noch nicht geladen.','Content not loaded.'));
  if(JSON.stringify(navigation)!==navLastSavedJSON){
   const saved=await saveNavigationPending();
   if(!saved)return window.alert(tr('save_first','Bitte zuerst die bisherigen Änderungen speichern.','Save existing changes first.'));
  }
  state.open=true;byId('content-bulk-panel').hidden=false;resetDraft();
  byId('content-bulk-panel').scrollIntoView({behavior:'smooth',block:'start'});
 }
 function init(){
  byId('content-bulk-open').onclick=()=>{void open()};
  byId('content-bulk-close').onclick=()=>{
   if(state.dirty&&!window.confirm(tr('discard','Ungespeicherte Änderungen verwerfen?','Discard unsaved changes?')))return;
   state.open=false;state.dirty=false;byId('content-bulk-panel').hidden=true;
  };
  document.querySelectorAll('[data-bulk-mode]').forEach(btn=>btn.onclick=()=>setMode(btn.dataset.bulkMode));
  byId('bulk-edit-text').oninput=markDirty;
  byId('bulk-edit-preview').onclick=preview;
  byId('bulk-edit-apply').onclick=()=>{void apply()};
  byId('bulk-edit-reset').onclick=resetDraft;
  byId('bulk-add-category').onclick=()=>add('category');
  byId('bulk-add-medium').onclick=()=>add('media');
  byId('bulk-download-csv').onclick=()=>{
   try{const doc=preview();if(doc)download('mupibox-inhalte.csv',toCSV(asRecords(doc)),'text/csv;charset=utf-8')}
   catch(e){error(e.message)}
  };
  byId('bulk-download-json').onclick=()=>{
   try{const doc=preview();if(doc)download('mupibox-inhalte.json',JSON.stringify(doc,null,2),'application/json')}
   catch(e){error(e.message)}
  };
  window.addEventListener('beforeunload',event=>{
   if(!state.open||!state.dirty)return;
   event.preventDefault();event.returnValue='';
  });
  byId('bulk-import').onchange=async event=>{
   const file=event.target.files?.[0];if(!file)return;
   try{
    const str=await file.text(),mode=file.name.toLowerCase().endsWith('.json')?'json':'csv';
    if(state.dirty&&!window.confirm(tr('discard','Ungespeicherte Änderungen verwerfen?','Discard unsaved changes?')))return;
    // Validate import before replacing the current draft.
    let imported;
    if(mode==='json')imported=validateDocument(JSON.parse(str));
    else imported=fromRecords(parseCSV(str));
    state.rows=asRecords(imported);state.mode='table';setMode(mode);
    byId('bulk-edit-text').value=str;
    state.dirty=true;preview();
   }catch(e){error(e.message)}
   finally{event.target.value=''}
  };
 }
 window.MupiContentEditor={init,open,parseCSV,toCSV,fromRecords,asRecords,validateDocument,sortOptions,selectOptions,moveRecord,moveCategory,moveToCategory,placeMedia,assignField,isApplicable};
 if(document.readyState==='loading')document.addEventListener('DOMContentLoaded',init);else init();
})();