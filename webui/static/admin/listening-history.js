// Admin-only listening-history maintenance. No media or resume data is deleted.
(() => {
  'use strict';
  const byId=id=>document.getElementById(id);
  const panel=()=>byId('listening-history-maintenance');
  let rows=[];
  let busy=false;
  const tr=(key,fallback)=>typeof t==='function'?t(key,fallback):fallback;
  function report(text,error=false){
    const el=byId('listening-history-status');
    if(!el)return;
    el.textContent=text;
    el.dataset.state=error?'error':'ok';
  }
  function render(){
    const list=byId('listening-history-item');
    if(!list)return;
    list.replaceChildren();
    const placeholder=document.createElement('option');
    placeholder.value='';
    placeholder.textContent=tr('listening_history_choose','Titel auswählen …');
    list.appendChild(placeholder);
    const filter=(byId('listening-history-filter').value||'').trim().toLocaleLowerCase();
    for(const item of rows){
      if(filter && ![item.title,item.provider,item.context_id].some(value=>String(value||'').toLocaleLowerCase().includes(filter))) continue;
      const opt=document.createElement('option');
      opt.value=JSON.stringify({provider:item.provider,context_id:item.context_id});
      const name=item.title&&item.title!==item.context_id?item.title:item.context_id;
      const count=item.total_known?`${item.completed}/${item.tracks}`:
        `${item.completed}/${item.tracks} ${tr('listening_history_recorded','erfasst')}`;
      opt.textContent=`${name} · ${item.provider} (${count})`;
      list.appendChild(opt);
    }
    byId('listening-history-count').textContent=tr('listening_history_found','Gespeicherte Titel: ')+rows.length;
  }
  async function reload(preserveStatus=false){
    if(busy)return;
    busy=true;
    byId('listening-history-reload').disabled=true;
    try{
      const picker=byId('listening-history-profile'),profile=picker.value;
      picker.disabled=true;
      const data=await request('/api/admin/listening-history?profile='+encodeURIComponent(profile),{cache:'no-store'});
      const base=document.createElement('option');base.value='';base.textContent=tr('parent_profiles_box','Box-wide mode');picker.replaceChildren(base);
      for(const p of data.profiles||[]){const o=document.createElement('option');o.value=p.id;o.textContent=p.name;picker.append(o)}
      picker.value=data.profile||'';
      rows=Array.isArray(data.contexts)?data.contexts:[];
      render();
      if(!preserveStatus) report(rows.length?'':tr('listening_history_empty','Noch kein Hörverlauf vorhanden.'));
    }catch(error){report(tr('listening_history_error','Hörverlauf konnte nicht geladen werden: ')+error.message,true);}
    finally{busy=false;byId('listening-history-reload').disabled=false;byId('listening-history-profile').disabled=false;}
  }
  async function reset(scope){
    if(busy)return;
    let input={scope,profile:byId('listening-history-profile').value,confirm:'RESET_LISTENING_HISTORY'};
    const profileName=byId('listening-history-profile').selectedOptions[0]?.textContent||'';
    if(scope==='item'){
      const encoded=byId('listening-history-item').value;
      if(!encoded){report(tr('listening_history_choose','Titel auswählen …'),true);return;}
      Object.assign(input,JSON.parse(encoded));
    }else{
      const expected=tr('listening_history_phrase','ZURÜCKSETZEN');
      const answer=window.prompt(tr('listening_history_all_confirm','Den gesamten Hörverlauf löschen (Wiedergabepositionen bleiben erhalten)? Zum Bestätigen eingeben: ')+expected);
      if(answer!==expected)return;
    }
    if(!window.confirm(profileName+'\n\n'+(scope==='all'?
      tr('listening_history_final_all','Wirklich alle Hörstatus-Daten löschen?'):
      tr('listening_history_final_item','Hörstatus dieses Titels mit allen Kapiteln zurücksetzen?'))))return;
    busy=true;
    byId('listening-history-profile').disabled=true;
    byId('listening-history-reset-item').disabled=true;
    byId('listening-history-reset-all').disabled=true;
    let successful=false;
    try{
      const result=await request('/api/admin/listening-history/reset',{method:'POST',body:JSON.stringify(input)});
      report(tr('listening_history_done','Hörverlauf zurückgesetzt. Kapitel entfernt: ')+result.tracks_removed);
      rows=[];
      successful=true;
    }catch(error){report(tr('listening_history_error','Hörverlauf konnte nicht geladen werden: ')+error.message,true);}
    finally{
      busy=false;
      byId('listening-history-profile').disabled=false;
      byId('listening-history-reset-item').disabled=false;
      byId('listening-history-reset-all').disabled=false;
    }
    if(successful) await reload(true);
  }
  document.addEventListener('DOMContentLoaded',()=>{
    if(!panel())return;
    byId('listening-history-reload').addEventListener('click',()=>reload());
    byId('listening-history-profile').addEventListener('change',()=>{rows=[];render();reload()});
    byId('listening-history-filter').addEventListener('input',render);
    byId('listening-history-reset-item').addEventListener('click',()=>reset('item'));
    byId('listening-history-reset-all').addEventListener('click',()=>reset('all'));
  });
})();
