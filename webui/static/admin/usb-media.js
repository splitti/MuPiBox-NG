// USB storage: how the box reacts to a stick, who may see it and which sticks
// it knows. Saved on every change, separate from the large settings form.
(function(){
 const byID=id=>document.getElementById(id);
 function element(tag,props={},children=[]){const node=Object.assign(document.createElement(tag),props);node.append(...children);return node}
 const status=text=>{byID('usb-media-status').textContent=text};
 const STATES={ready:['usb_state_ready','Ready'],scanning:['usb_state_scanning','Being read'],approval:['usb_state_approval','Waiting for approval'],
  unsupported:['usb_state_unsupported','File system not supported'],disabled:['usb_state_disabled','USB is switched off'],error:['usb_state_error','Could not be read']};
 async function change(path,options){
  try{show(await request('/api/admin/usb-media'+path,options));status(t('usb_saved','Saved.'))}
  catch(error){status(error.message);await load()}
 }
 function save(){
  return change('',{method:'PUT',body:JSON.stringify({disabled:!byID('usb-media-enabled').checked,
   require_approval:byID('usb-media-approval').checked,restricted_profiles:byID('usb-media-restricted').checked,
   on_plug:byID('usb-media-on-plug').value})});
 }
 function describe(medium){
  if(!medium)return t('usb_state_absent','Not plugged in');
  if(medium.state==='ready'&&!medium.albums)return t('usb_state_empty','No playable media found');
  const [key,fallback]=STATES[medium.state]||STATES.error;
  let text=t(key,fallback);
  if(medium.state==='ready')text+=' · '+medium.albums+' '+t('usb_albums','albums');
  if(medium.limited)text+=' · '+t('usb_limited','only partly read (too many files)');
  return text;
 }
 function importState(job){
  if(!job)return '';
  const [key,fallback]={copying:['usb_import_running','Copying to the box'],done:['usb_import_done','Copied to the library'],
   cancelled:['usb_import_cancelled','Import cancelled'],error:['usb_import_error','Import failed']}[job.state];
  return t(key,fallback)+' · '+job.copied+'/'+job.total+(job.skipped?' · '+job.skipped+' '+t('usb_import_skipped','not readable'):'')+(job.error?' · '+job.error:'');
 }
 function button(text,path,method){
  const node=element('button',{type:'button',textContent:text});
  node.onclick=()=>void change(path,{method});
  return node;
 }
 function row(known,plugged,job){
  const approved=element('input',{type:'checkbox',checked:!!known.approved});
  approved.onchange=()=>void change('/known/'+encodeURIComponent(known.id),{method:'PUT',body:JSON.stringify({approved:approved.checked})});
  const forget=button(t('usb_forget','Forget'),'/known/'+encodeURIComponent(known.id),'DELETE');
  const mine=job&&job.id===known.id?job:null;
  const actions=[];
  if(mine?.state==='copying')actions.push(button(t('usb_cancel','Cancel import'),'/import','DELETE'));
  else if(plugged?.state==='ready'&&plugged.albums)actions.push(button(t('usb_import','Copy to the box'),'/known/'+encodeURIComponent(known.id)+'/import','POST'));
  return element('div',{className:'device-row'},[
   element('div',{},[element('strong',{textContent:known.label||'USB'}),element('p',{className:'hint',textContent:describe(plugged)}),element('p',{className:'hint',textContent:importState(mine)})]),
   element('label',{className:'toggle'},[approved,element('span',{textContent:t('usb_approved','Approved')})]),forget,...actions]);
 }
 function show(data){
  const settings=data.settings||{};
  byID('usb-media-enabled').checked=!settings.disabled;
  byID('usb-media-approval').checked=!!settings.require_approval;
  byID('usb-media-restricted').checked=!!settings.restricted_profiles;
  byID('usb-media-on-plug').value=settings.on_plug||'';
  const plugged=new Map((data.media||[]).map(m=>[m.id,m]));
  const known=[...(settings.known||[])].reverse();
  byID('usb-media-list').replaceChildren(...(known.length?known.map(k=>row(k,plugged.get(k.id),data.import))
   :[element('p',{className:'hint',textContent:t('usb_none','No stick has been plugged in yet.')})]));
  follow(data);
 }
 // While files are copied the page asks again; it stops with the job or when
 // the panel is closed.
 let timer=0;
 function follow(data){
  clearTimeout(timer);
  if(data.import?.state==='copying'&&byID('usb-media-settings').open)timer=setTimeout(()=>void load(),2000);
 }
 async function load(){
  try{show(await request('/api/admin/usb-media'));status('')}
  catch(error){byID('usb-media-list').replaceChildren();status(error.message)}
 }
 const section=byID('usb-media-settings');
 section.addEventListener('toggle',()=>{if(section.open)void load()});
 for(const id of ['usb-media-enabled','usb-media-approval','usb-media-restricted','usb-media-on-plug'])byID(id).onchange=()=>void save();
 byID('usb-media-refresh').onclick=()=>void load();
})();
