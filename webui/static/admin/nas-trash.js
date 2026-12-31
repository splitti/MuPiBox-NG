'use strict';
// Files the NAS mirror took off the box. The block only shows when there are some.
(()=>{
 const root=document.getElementById('nas-trash'),list=document.getElementById('nas-trash-list'),all=document.getElementById('nas-trash-empty');
 if(!root||!list||!all)return;
 const fill=(text,values)=>text.replace(/\{(\w+)\}/g,(match,name)=>name in values?String(values[name]):match);
 let busy=false;
 const day=value=>{const d=new Date(value);return value&&!Number.isNaN(d.getTime())?d.toLocaleDateString(locale||undefined,{day:'2-digit',month:'2-digit',year:'numeric'}):t('nas_trash_no_date','ohne Datum')};
 async function act(work){
  if(busy)return;
  busy=true;root.querySelectorAll('button').forEach(b=>{b.disabled=true});
  try{await work()}catch(error){message(error.message,true)}
  busy=false;await load();
 }
 function button(text,run){const b=document.createElement('button');b.type='button';b.textContent=text;b.disabled=busy;b.onclick=run;return b}
 function row(entry){
  const node=document.createElement('div');node.className='device-row nas-row';
  const text=document.createElement('span'),title=document.createElement('strong'),detail=document.createElement('small');
  const folders=entry.folders||[];
  title.textContent=folders.join(', ')||entry.target;
  detail.textContent=[day(entry.deleted_at),entry.name,fill(t('nas_trash_files','{count} Dateien'),{count:entry.files}),formatBytes(Number(entry.bytes||0))].filter(Boolean).join(' · ');
  text.append(title,document.createElement('br'),detail);
  const actions=document.createElement('div');actions.className='toolbar';
  const url='/api/admin/nas-trash/'+encodeURIComponent(entry.id);
  actions.append(
   button(t('nas_trash_restore','Zurückholen'),()=>act(async()=>{
    const result=await request(url+'/restore',{method:'POST',body:'{}'});
    message(result.kept?fill(t('nas_trash_restored_part','{count} Dateien zurückgeholt. {kept} bleiben im Papierkorb, weil es dort schon Dateien mit diesem Namen gibt.'),{count:result.restored,kept:result.kept})
     :fill(t('nas_trash_restored','{count} Dateien zurückgeholt.'),{count:result.restored}),!!result.kept);
   })),
   button(t('nas_trash_delete','Endgültig löschen'),()=>{
    if(confirm(t('nas_trash_delete_confirm','Diese Dateien endgültig von der Box löschen?')))act(()=>request(url,{method:'DELETE'}));
   }));
  node.append(text,actions);return node;
 }
 async function load(){
  try{
   const data=await request('/api/admin/nas-trash'),entries=data.entries||[];
   root.hidden=!entries.length;list.replaceChildren(...entries.map(row));all.disabled=busy;
  }catch(_){root.hidden=true}
 }
 all.addEventListener('click',()=>{
  if(confirm(t('nas_trash_empty_confirm','Den ganzen Papierkorb endgültig leeren?')))act(()=>request('/api/admin/nas-trash',{method:'DELETE'}));
 });
 window.loadNASTrash=load;
})();
