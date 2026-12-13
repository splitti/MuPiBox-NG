'use strict';
// Community permission and activity overview. Neither SDK call arguments nor any
// credentials enter this page. All developer-provided text uses textContent.
(() => {
 const byId=id=>document.getElementById(id);
 const german=()=>String(document.documentElement.lang||'en').toLowerCase().startsWith('de');
 const phrase=(de,en)=>german()?de:en;
 const line=(tag,text,cls='')=>{const node=document.createElement(tag);node.textContent=String(text||'');if(cls)node.className=cls;return node};
 const api=async(url,options={})=>{
  const response=await fetch(url,{credentials:'same-origin',cache:'no-store',...options});
  const data=await response.json().catch(()=>({}));
  if(!response.ok)throw Error(data.error||'HTTP '+response.status);
  return data;
 };
 const urlFor=(id,suffix)=>'/api/admin/plugin-apps/'+encodeURIComponent(id)+'/'+suffix;
 let pending=false;
 async function render(){
  const view=byId('box-view'),root=byId('community-security-list'),status=byId('community-security-status');
  if(!view||!root||!status||view.hidden||view.dataset.activeSubview!=='security'||pending)return;
  pending=true;
  status.textContent=phrase('Lade Berechtigungen und Aktivität …','Loading permissions and activity …');
  try{
   const result=await api('/api/admin/plugin-apps/security');
   root.replaceChildren();
   const apps=Array.isArray(result.apps)?result.apps:[];
   if(apps.some(app=>app.id==='official.mupi-lost-notes'&&app.runtime==='qtquick')){
    const note=line('p',phrase('Qt-Freigaben stehen bei den Berechtigungen der jeweiligen Community-App.',
     'Manage Qt approvals in the Community app’s permissions.'),'hint');
    const link=line('a',phrase('Community-Apps öffnen','Open Community Apps'));
    link.href='#providers/plugins';
    root.append(note,link);
   }else if(result.qt_opt_in===true){
    const revoke=line('button',phrase('Native Qt-Laufzeit auf der Box sperren','Disable the native Qt runtime on this box'));
    revoke.type='button';
    revoke.addEventListener('click',async()=>{
     revoke.disabled=true;
     try{
      await api('/api/admin/plugin-apps/qt-consent',{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({enabled:false})});
      revoke.remove();
      status.textContent=phrase('Qt-Laufzeit gesperrt.','Qt runtime disabled.');
     }catch(error){status.textContent=error.message;revoke.disabled=false;}
    });
    root.append(revoke);
   }
   if(!apps.length)root.append(line('p',phrase('Noch keine Community-App installiert.','No community apps installed.'),'hint'));
   for(const app of apps){
    const box=document.createElement('details');box.className='plugin-app-presentation';
    const label=document.createElement('summary');
    label.textContent=(app.name||app.id)+' · '+(app.enabled?phrase('aktiv','enabled'):phrase('deaktiviert','disabled'))+' · '+app.runtime;
    box.append(label);
    box.append(line('p',phrase('ID: ','ID: ')+app.id+' · '+phrase('Version: ','Version: ')+app.version,'hint'));
    const activity=app.activity||{};
    const count=Number(activity.requests)||0;
    box.append(line('p',phrase('SDK-Anfragen seit Backend-Start (auch abgewiesene): ','SDK requests since backend start (including denied): ')+count,'hint'));
    if(activity.last_request&&!String(activity.last_request).startsWith('0001-')){
     const time=new Date(activity.last_request);
     if(!Number.isNaN(time.getTime()))box.append(line('p',phrase('Zuletzt: ','Last: ')+time.toLocaleString(),'hint'));
    }
    const methods=Object.entries(activity.methods||{}).sort((a,b)=>b[1]-a[1]);
    if(methods.length){
     const list=document.createElement('ul');
     methods.forEach(([method,times])=>list.append(line('li',method+' · '+times)));
     box.append(list);
    }else box.append(line('p',phrase('Noch keine SDK-Aktivität erfasst.','No SDK activity recorded yet.'),'hint'));
    box.append(line('p',phrase('Berechtigungen (Entwicklerbegründung, keine unabhängige Prüfung):','Permissions (developer explanation, not independently verified):'),'hint'));
    const grants=Object.entries(app.grants||{});
    if(!grants.length)box.append(line('p',phrase('Keine Rechte angefordert.','No permissions requested.')));
    for(const [permission,enabled] of grants){
     const row=document.createElement('label');row.className='plugin-app-presentation-flag';
     const input=document.createElement('input');input.type='checkbox';input.checked=enabled===true;
     input.setAttribute('aria-label',permission+' – '+(app.name||app.id));
     const description=document.createElement('span');
     description.append(line('strong',permission),document.createElement('br'),line('small',app.reasons?.[permission]||phrase('Keine Entwicklerbegründung angegeben.','No developer explanation supplied.'),'hint'));
     row.append(input,description);box.append(row);
     input.addEventListener('change',async()=>{
      const desired=input.checked;input.disabled=true;
      if(desired&&!window.confirm(phrase('Recht '+permission+' für '+(app.name||app.id)+' erlauben?','Grant '+permission+' to '+(app.name||app.id)+'?'))){input.checked=false;input.disabled=false;return}
      try{
       const response=await api(urlFor(app.id,'permissions'),{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({permission,enabled:desired})});
       input.checked=response.permissions?.[permission]===true;
       status.textContent=phrase('Recht aktualisiert. Laufende Sitzungen werden neu geprüft.','Permission updated. Running sessions will be rechecked.');
      }catch(error){input.checked=!desired;status.textContent=error.message}
      finally{input.disabled=false}
     });
    }
    root.append(box);
   }
   status.textContent=phrase('Berechtigungen und Aktivität geladen. Änderungen werden sofort gespeichert.','Permissions and activity loaded. Changes save immediately.');
  }catch(error){status.textContent=phrase('Sicherheitsübersicht nicht verfügbar: ','Security overview unavailable: ')+error.message}
  finally{pending=false}
 }
 document.addEventListener('DOMContentLoaded',()=>{
  byId('community-security-refresh')?.addEventListener('click',()=>void render());
  window.addEventListener('hashchange',()=>{setTimeout(()=>void render(),0)});
  const view=byId('box-view');
  if(view){new MutationObserver(()=>void render()).observe(view,{attributes:true,attributeFilter:['hidden','data-active-subview']})}
  void render();
 });
})();
