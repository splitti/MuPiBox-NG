// Audiobookshelf streaming for the community app: server, token, approved
// libraries and the one profile that exchanges its progress. Loaded when the
// section is opened.
function absStreamStatus(text){$('abs-stream-status').textContent=text}
function absStreamLibrary(id,name,checked){
 const label=document.createElement('label'),input=document.createElement('input'),span=document.createElement('span');
 label.className='toggle';input.type='checkbox';input.value=id;input.checked=checked;span.textContent=name;label.append(input,span);return label
}
function showAbsStream(data){
 const c=data.config||{};
 $('abs-stream-url').value=c.server_url||'';$('abs-stream-http').checked=!!c.allow_private_http;$('abs-stream-token').value='';
 $('abs-stream-token').placeholder=data.token_configured?t('abs_stream_token_saved','Gespeichert – leer lassen, um es zu behalten'):'';
 $('abs-stream-sync').checked=!!c.sync;$('abs-stream-profile').value=c.sync_profile||'';
 // Until the server was asked, approved libraries are shown by their ID.
 $('abs-stream-libraries').replaceChildren(...(c.libraries||[]).map(id=>absStreamLibrary(id,id,true)))
}
async function loadAbsStreamLibraries(){
 const approved=new Set(Array.from($('abs-stream-libraries').querySelectorAll('input:checked'),i=>i.value));
 const data=await request('/api/admin/audiobookshelf/libraries');
 $('abs-stream-libraries').replaceChildren(...(data.libraries||[]).map(l=>absStreamLibrary(l.id,l.name,approved.has(l.id))))
}
async function loadAbsStream(){
 let profiles=[];
 try{profiles=(await request('/api/admin/parental/profiles')).profiles||[]}catch(error){profiles=[]}
 const option=(value,name)=>{const o=document.createElement('option');o.value=value;o.textContent=name;return o};
 $('abs-stream-profile').replaceChildren(option('',t('abs_stream_no_profile','Ohne Profil')),...profiles.map(p=>option(p.id,p.name)));
 const data=await request('/api/admin/audiobookshelf/config');
 showAbsStream(data);
 $('abs-stream-save').disabled=false;
 if(data.token_configured&&data.config?.server_url)await loadAbsStreamLibraries()
}
async function saveAbsStream(){
 const body={server_url:$('abs-stream-url').value.trim(),token:$('abs-stream-token').value.trim(),allow_private_http:$('abs-stream-http').checked,
  libraries:Array.from($('abs-stream-libraries').querySelectorAll('input:checked'),i=>i.value),sync:$('abs-stream-sync').checked,sync_profile:$('abs-stream-profile').value};
 const data=await request('/api/admin/audiobookshelf/config',{method:'PUT',body:JSON.stringify(body)});
 showAbsStream(data);
 if(!data.token_configured){absStreamStatus(t('abs_stream_token_needed','Bitte das Token für diesen Server eingeben.'));return}
 await loadAbsStreamLibraries();
 absStreamStatus(data.config.libraries.length?t('abs_stream_saved','Gespeichert.'):t('abs_stream_choose','Verbunden. Jetzt Bibliotheken auswählen und erneut speichern.'))
}
let absStreamPageActive=false;
document.addEventListener?.('mupibox-admin-route',event=>{
 const active=event.detail?.view==='providers'&&event.detail?.subview==='audiobookshelf';
 const enter=active&&!absStreamPageActive;
 absStreamPageActive=active;
 if(!active)$('abs-stream-token').value='';
 if(!enter)return;
 $('abs-stream-save').disabled=true;
 // The stored settings are shown even when the server is not reachable.
 loadAbsStream().catch(e=>{absStreamPageActive=false;absStreamStatus(e.message)})
});
document.addEventListener?.('mupibox-admin-logout',()=>{absStreamPageActive=false});
$('abs-stream-save').onclick=async()=>{
 $('abs-stream-save').disabled=true;
 try{await saveAbsStream()}catch(e){absStreamStatus(e.message)}finally{$('abs-stream-save').disabled=false}
};
