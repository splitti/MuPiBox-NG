// Parents decide which apps may put a symbol into the status bar.
(function(){
 function element(tag,props={},children=[]){const node=Object.assign(document.createElement(tag),props);node.append(...children);return node}
 const status=text=>{document.getElementById('statusbar-status').textContent=text};
 function describe(action){
  if(!action)return t('statusbar_no_action','nothing');
  if(action.type==='open')return t('statusbar_action_open','opens the app');
  if(action.type==='info')return t('statusbar_action_info','shows its text');
  return t('statusbar_action_ha','Home Assistant:')+' '+action.command+' '+action.target;
 }
 function card(app,profiles){
  const enabled=element('input',{type:'checkbox',checked:!!app.approved});
  const boxes=profiles.map(p=>element('input',{type:'checkbox',value:p.id,checked:(app.profiles||[]).includes(p.id)}));
  async function save(){
   try{
    await request('/api/admin/statusbar/'+encodeURIComponent(app.id),{method:'PUT',body:JSON.stringify({enabled:enabled.checked,block:app.block,
     profiles:boxes.filter(b=>b.checked).map(b=>b.value)})});
    status(t('statusbar_saved','Saved.'));
   }catch(error){status(error.message);await load()}
  }
  enabled.onchange=save;boxes.forEach(b=>{b.onchange=()=>{if(enabled.checked)void save()}});
  const names=(app.statusBar.icons||[]).map(icon=>icon.label).join(', ');
  const nodes=[element('label',{className:'toggle'},[enabled,element('span',{textContent:app.name})]),
   element('p',{className:'hint',textContent:names+' · '+t('statusbar_tap','Tap:')+' '+describe(app.statusBar.tap)+' · '+t('statusbar_long','Press and hold:')+' '+describe(app.statusBar.longPress)})];
  if(profiles.length)nodes.push(element('div',{className:'toolbar'},[element('span',{textContent:t('statusbar_profiles','Only for (none ticked: everyone):')}),
   ...boxes.map((b,i)=>element('label',{className:'toggle'},[b,element('span',{textContent:profiles[i].name})]))]));
  return element('div',{},nodes);
 }
 async function load(){
  const list=document.getElementById('statusbar-list');
  try{
   const data=await request('/api/admin/statusbar');
   let profiles=[];
   try{profiles=(await request('/api/admin/parental/profiles')).profiles||[]}catch(error){profiles=[]}
   list.replaceChildren(...(data.apps||[]).map(app=>card(app,profiles)));
   status((data.apps||[]).length?'':t('statusbar_none','No installed app offers a status bar symbol.'));
  }catch(error){list.replaceChildren();status(error.message)}
 }
 document.addEventListener('community-apps-list-updated',()=>void load());
})();
