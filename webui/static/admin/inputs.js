'use strict';
// Freely assigned buttons, double buttons, dials and one button per child.
(()=>{
 const $=id=>document.getElementById('inputs-'+id);
 const panel=$('panel');if(!panel)return;
 const path='/api/admin/inputs';
 let data=null,profiles=[],navigation=null,busy=false,opened=false,generation=0;
 const tr=(key,fallback,values)=>{let s=t('inputs_'+key,fallback);for(const [k,v] of Object.entries(values||{}))s=s.replace('{'+k+'}',v);return s};
 const actionLabel=id=>t('remote_action_'+id,id);
 const notice=value=>{$('message').textContent=value};
 function el(tag,props={},children=[]){const node=Object.assign(document.createElement(tag),props);node.append(...children.filter(Boolean));return node}
 const field=(text,control)=>el('label',{},[el('span',{textContent:text}),control]);
 function select(options,value,change){
  const s=el('select');
  for(const [id,text] of options)s.append(el('option',{value:String(id),textContent:text}));
  s.value=String(value??'');s.onchange=()=>change(s.value);
  return s;
 }
 function check(text,value,change){
  const box=el('input',{type:'checkbox',checked:!!value});box.onchange=()=>change(box.checked);
  return el('label',{className:'toggle'},[box,el('span',{textContent:text})]);
 }
 function number(value,min,max,change){
  const input=el('input',{type:'number',min:String(min),max:String(max),value:value?String(value):''});
  input.oninput=()=>change(Number(input.value)||0);
  return input;
 }
 const dirty=()=>notice('');
 function pinSelect(object,key,text){
  const options=[[0,tr('pin_none','Noch nicht gewählt')]];
  for(let pin=2;pin<=27;pin++)options.push([pin,'GPIO '+pin]);
  const label=field(text,select(options,object[key]||0,v=>{object[key]=Number(v);dirty()}));
  const owner=data.conflicts?.[object[key]];
  if(object[key]&&owner)label.append(el('small',{className:'warning-inline',textContent:tr('pin_conflict','Schon belegt durch {owner}',{owner})}));
  return label;
 }
 function actionEditor(holder,key,text,allowed){
  const action=holder[key]||(holder[key]={do:'none'});
  const box=el('div',{className:'inputs-action'});
  const draw=()=>{
   const rest=[];
   if(action.do==='volume_up'||action.do==='volume_down')rest.push(field(tr('step','Schrittweite (%, 0 = wie eingestellt)'),number(action.step,0,10,v=>{action.step=v;dirty()})));
   if(action.do==='play')rest.push(globalThis.mupiboxMediaTarget(action,navigation,data.labels?.[action.target_type+':'+action.target],dirty));
   box.replaceChildren(field(text,select(allowed.map(id=>[id,actionLabel(id)]),action.do||'none',v=>{action.do=v;dirty();draw()})),...rest);
  };
  draw();
  return box;
 }
 function card(title,list,index,children){
  const remove=el('button',{type:'button',textContent:tr('remove','Entfernen')});
  remove.onclick=()=>{list.splice(index,1);dirty();render()};
  return el('div',{className:'notification-sound-card'},[el('div',{className:'notification-sound-head'},[el('strong',{textContent:title}),remove]),...children]);
 }
 function common(item){
  const name=el('input',{type:'text',maxLength:40,value:item.name||''});name.oninput=()=>{item.name=name.value;dirty()};
  return field(tr('name','Bezeichnung'),name);
 }
 function holdFields(item){
  return [field(tr('hold','Lang drücken ab (ms)'),number(item.hold_ms,500,3000,v=>{item.hold_ms=v;dirty()})),
   check(tr('repeat','Beim Halten wiederholen'),item.repeat,v=>{item.repeat=v;dirty()}),
   check(tr('active_high','Schaltet nach 3,3 V (Touch-Modul)'),item.active_high,v=>{item.active_high=v;dirty()})];
 }
 const grid=children=>el('div',{className:'profile-grid'},children);
 function keyCard(k,i){
  return card(k.name||tr('key_n','Taster {n}',{n:i+1}),data.settings.keys,i,[
   grid([common(k),pinSelect(k,'pin',tr('pin','Anschluss'))]),
   grid([actionEditor(k,'short',tr('short','Kurz drücken'),data.actions),actionEditor(k,'long',tr('long','Lang drücken'),data.actions)]),
   grid(holdFields(k))]);
 }
 function doubleCard(k,i){
  const actions=[['short_a','short_a','A kurz'],['short_b','short_b','B kurz'],['short_both','short_both','Beide kurz'],['long_a','long_a','A lang'],['long_b','long_b','B lang'],['long_both','long_both','Beide lang']];
  return card(k.name||tr('double_n','Doppeltaster {n}',{n:i+1}),data.settings.double_keys,i,[
   grid([common(k),pinSelect(k,'pin_a',tr('pin_a','Anschluss A')),pinSelect(k,'pin_b',tr('pin_b','Anschluss B'))]),
   grid(actions.map(([key,id,fallback])=>actionEditor(k,key,tr(id,fallback),data.actions))),
   grid(holdFields(k))]);
 }
 function dialCard(d,i){
  return card(d.name||tr('dial_n','Drehregler {n}',{n:i+1}),data.settings.dials,i,[
   grid([common(d),pinSelect(d,'pin_a',tr('pin_a','Anschluss A')),pinSelect(d,'pin_b',tr('pin_b','Anschluss B')),pinSelect(d,'pin_press',tr('pin_press','Anschluss Druckknopf'))]),
   grid([actionEditor(d,'right',tr('right','Rechtsdrehen'),data.dial_actions),actionEditor(d,'left',tr('left','Linksdrehen'),data.dial_actions),
    actionEditor(d,'press',tr('press','Drücken'),['title_select',...data.actions])])]);
 }
 function profileRows(){
  const assigned=data.settings.profiles;
  const rows=profiles.map(p=>{
   const entry=assigned.find(x=>x.profile===p.id);
   const current={pin:entry?.pin||0};
   const set=(key,value)=>{
    let found=assigned.find(x=>x.profile===p.id);
    if(!found){found={profile:p.id,pin:0};assigned.push(found)}
    found[key]=value;
    if(!found.pin&&!found.ask_pin)assigned.splice(assigned.indexOf(found),1);
   };
   const holder={get pin(){return current.pin},set pin(v){current.pin=v;set('pin',v);render()}};
   return grid([el('strong',{textContent:p.name}),pinSelect(holder,'pin',tr('pin','Anschluss')),
    p.pin_set&&current.pin?check(tr('ask_pin','PIN auf dem Display abfragen'),entry?.ask_pin,v=>{set('ask_pin',v);dirty()}):null]);
  });
  return rows.length?rows:[el('p',{className:'hint',textContent:tr('no_profiles','Noch keine Kinderprofile angelegt.')})];
 }
 function section(title,list,max,cards,empty){
  const add=el('button',{type:'button',textContent:tr('add','+ Hinzufügen'),disabled:list.length>=max});
  add.onclick=()=>{list.push(empty());dirty();render()};
  return el('div',{},[el('h3',{textContent:title}),...list.map(cards),el('div',{className:'toolbar'},[add])]);
 }
 function render(){
  $('save').disabled=busy||!data;
  if(!data){$('body').replaceChildren();return}
  const s=data.settings;
  const short=()=>({do:'none'});
  $('body').replaceChildren(
   section(tr('keys','Taster'),s.keys,data.max_keys,keyCard,()=>({pin:0,short:short(),long:short(),hold_ms:1000})),
   section(tr('doubles','Doppeltaster'),s.double_keys,data.max_double_keys,doubleCard,()=>({pin_a:0,pin_b:0,short_a:short(),short_b:short(),short_both:short(),long_a:short(),long_b:short(),long_both:short(),hold_ms:1000})),
   section(tr('dials','Drehregler mit freien Aktionen'),s.dials,data.max_dials,dialCard,()=>({pin_a:0,pin_b:0,pin_press:0,right:short(),left:short(),press:short()})),
   el('div',{},[el('h3',{textContent:tr('profiles','Taste je Kind')}),...profileRows()]));
 }
 // The box answers in English; name the pin and its owner in the user's language.
 function problemText(error){
  const text=error.message||String(error);
  let m;
  if((m=text.match(/^GPIO (\d+) is used by (.+)$/)))return tr('error_used','GPIO {pin} ist schon belegt durch {owner}.',{pin:m[1],owner:m[2]});
  if((m=text.match(/^GPIO (\d+) is used twice$/)))return tr('error_twice','GPIO {pin} ist zweimal gewählt.',{pin:m[1]});
  if(text==='a medium is required')return tr('error_medium','Bitte bei „Medium abspielen“ ein Medium wählen.');
  if(text==='hold time must be 500..3000 ms')return tr('error_hold','„Lang drücken ab“ muss zwischen 500 und 3000 ms liegen.');
  if(text==='saved, but a GPIO line could not be opened')return tr('error_open','Gespeichert, aber ein Anschluss ließ sich nicht öffnen. Bitte die GPIO-Belegung prüfen.');
  return t(text,text);
 }
 async function load(){
  const mine=++generation;
  data=null;render();notice('');
  try{
   const [next,list,nav]=await Promise.all([request(path),request('/api/admin/parental/profiles',{skipLoginOn401:true}).catch(()=>({profiles:[]})),request('/api/admin/navigation').catch(()=>null)]);
   if(!opened||mine!==generation)return;
   data=next;profiles=list.profiles||[];navigation=nav;render();
  }catch(error){if(opened&&mine===generation)notice(problemText(error))}
 }
 $('save').onclick=async()=>{
  if(busy||!data)return;busy=true;$('save').disabled=true;notice('');
  try{
   const next=await request(path,{method:'PUT',body:JSON.stringify(data.settings)});
   if(opened){data=next;render();notice(tr('saved','Gespeichert.'));document.getElementById('gpio-inventory-refresh')?.click()}
  }catch(error){if(opened)notice(problemText(error))}
  finally{busy=false;$('save').disabled=!data}
 };
 function enter(){if(opened)return;opened=true;load()}
 function leave(){opened=false;generation++;data=null}
 document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='hardware'&&event.detail.subview==='controls')enter();else leave()});
 document.addEventListener('mupibox-admin-ready',()=>{if(!panel.hidden&&!document.querySelector('#hardware-view').hidden)enter()});
 document.addEventListener('mupibox-admin-logout',leave);
})();
