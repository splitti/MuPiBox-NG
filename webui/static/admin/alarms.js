// Alarms: parents enter them here; the box rings them itself.
(function(){
 const days=['mon','tue','wed','thu','fri','sat','sun'];
 let alarms=[],sounds=[],folders=[];
 const list=()=>document.getElementById('alarm-list');
 const status=(text)=>{document.getElementById('alarm-status').textContent=text};
 function element(tag,props={},children=[]){const node=Object.assign(document.createElement(tag),props);node.append(...children);return node}
 function row(alarm){
  const time=element('input',{type:'time',value:alarm.time,required:true});
  const label=element('input',{type:'text',value:alarm.label||'',maxLength:40,placeholder:t('alarm_label','Name (optional)')});
  const enabled=element('input',{type:'checkbox',checked:!!alarm.enabled});
  const sound=element('select',{},[element('option',{value:'',textContent:t('alarm_sound_default','Built-in alarm sound')}),
   ...sounds.map(s=>element('option',{value:s.id,textContent:s.name}))]);
  if(folders.length)sound.append(element('optgroup',{label:t('alarm_sound_media','Own media')},folders.map(f=>element('option',{value:'folder:'+f.id,textContent:f.name}))));
  // A folder that is gone stays selected, so saving does not silently drop it.
  if(alarm.folder&&!folders.some(f=>f.id===alarm.folder))sound.append(element('option',{value:'folder:'+alarm.folder,textContent:alarm.folder}));
  sound.value=alarm.folder?'folder:'+alarm.folder:alarm.sound||'';
  const boxes=days.map(day=>element('input',{type:'checkbox',value:day,checked:(alarm.days||[]).includes(day)}));
  const remove=element('button',{type:'button',className:'danger',textContent:t('alarm_remove','Remove')});
  const node=element('div',{className:'row-grid parental-time-grid'},[
   element('label',{className:'toggle'},[enabled,element('span',{textContent:t('alarm_on','On')})]),
   element('label',{},[element('span',{textContent:t('alarm_time','Time')}),time]),
   element('label',{},[element('span',{textContent:t('alarm_name','Name')}),label]),
   element('label',{},[element('span',{textContent:t('alarm_sound','Sound')}),sound]),
   element('div',{className:'toolbar'},boxes.map((box,i)=>element('label',{className:'toggle'},[box,element('span',{textContent:t('weekday_'+days[i],days[i])})]))),
   remove,
  ]);
  remove.onclick=()=>node.remove();
  node.alarmValue=()=>({id:alarm.id,time:time.value,label:label.value.trim(),enabled:enabled.checked,
   sound:sound.value.startsWith('folder:')?'':sound.value,folder:sound.value.startsWith('folder:')?sound.value.slice(7):'',
   days:boxes.filter(box=>box.checked).map(box=>box.value)});
  return node;
 }
 function render(view){
  alarms=view.alarms||[];
  document.getElementById('alarm-touch').checked=!!view.touch;
  list().replaceChildren(...alarms.map(row));
  if(!view.clock_trusted)status(t('alarm_clock_unset','The box does not know the time yet. Alarms ring only after it has been set.'));
  else if(view.next)status(t('alarm_next','Next alarm:')+' '+new Date(view.next.at).toLocaleString());
  else status(t('alarm_none','No alarm is set.'));
 }
 async function load(){
  if(!authState.protected||!authState.authenticated){status(t('parental_password_required','An admin password is required.'));return}
  try{
   const catalog=await request('/api/admin/system-sounds');
   sounds=(catalog.sounds||[]).filter(s=>(s.events||[]).includes('alarm')&&s.id!=='alarm_morning_chime');
   folders=(await request('/api/library')||[]).filter(f=>(f.tracks||[]).some(track=>!track.provider||track.provider==='local'));
   render(await request('/api/admin/alarms'));
  }catch(error){status(error.message)}
 }
 document.getElementById('alarm-add').addEventListener('click',()=>{
  if(list().children.length>=10){status(t('alarm_limit','At most 10 alarms.'));return}
  list().append(row({id:'alarm-'+Date.now().toString(36),time:'07:00',enabled:true,days:['mon','tue','wed','thu','fri']}));
 });
 document.getElementById('alarm-save').addEventListener('click',async()=>{
  const next=[...list().children].map(node=>node.alarmValue());
  if(next.some(alarm=>!alarm.time)){status(t('alarm_time_missing','Enter a time for every alarm.'));return}
  try{render(await request('/api/admin/alarms',{method:'PUT',body:JSON.stringify({alarms:next,touch:document.getElementById('alarm-touch').checked})}))}
  catch(error){status(error.message)}
 });
 window.loadAlarms=load;
})();
