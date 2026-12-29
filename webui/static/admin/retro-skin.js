// The skin of the retro player: upload one file, or remove it again.
function showRetroSkin(data){
 $('retro-skin-status').textContent=data.installed
  ?t('retro_skin_active','Aktiver Skin:')+' '+data.name
  :t('retro_skin_none','Kein Skin – die Box zeigt den normalen Player.');
 $('retro-skin-remove').hidden=!data.installed
}
async function loadRetroSkin(){
 try{showRetroSkin(await request('/api/retro-skin'))}
 catch(e){$('retro-skin-status').textContent=e.message}
}
$('retro-skin-file').onchange=async event=>{
 const file=event.target.files[0];if(!file)return;
 const form=new FormData();form.append('skin',file);
 try{showRetroSkin(await request('/api/admin/retro-skin',{method:'POST',body:form}))}
 catch(e){$('retro-skin-status').textContent=t('retro_skin_failed','Die Datei ist kein klassischer Winamp-Skin (.wsz) oder zu groß.')}
 event.target.value=''
};
$('retro-skin-remove').onclick=async()=>{
 try{showRetroSkin(await request('/api/admin/retro-skin',{method:'DELETE'}))}
 catch(e){$('retro-skin-status').textContent=e.message}
};
document.addEventListener('mupibox-admin-route',loadRetroSkin);
