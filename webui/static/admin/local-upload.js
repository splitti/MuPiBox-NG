// Direct uploads are intentionally confined to the already-configured local
// library. One request per file keeps progress and errors independently visible.
function localMediaUploadPanel(initialPath='',onFolderSelected=null,lockedRoot=''){
 const box=document.createElement('section');box.className='local-upload-panel';
 const title=document.createElement('strong');title.textContent=t('local_upload_title','Audiodateien hochladen');
 const intro=document.createElement('p');intro.className='hint';intro.textContent=t('local_upload_hint','Per Drag & Drop oder Dateiauswahl direkt auf die Box kopieren – ohne Samba.');
 const folderField=document.createElement('label');folderField.className='media-wizard-inline-field';
 const folderTitle=document.createElement('span');folderTitle.textContent=t('local_upload_target','Zielordner');
 const folderSelect=document.createElement('select');folderSelect.className='local-upload-folder';
 folderField.append(folderTitle,folderSelect);
 const existingPaths=()=>['',...localDirectories.map(item=>item.path)].filter(value=>!lockedRoot||value===lockedRoot||value.startsWith(lockedRoot+'/'));
 const populateFolders=(preferred=folderSelect.value||initialPath)=>{
  folderSelect.replaceChildren();
  for(const value of existingPaths()){
   const option=document.createElement('option');option.value=value;option.textContent=value||t('local_upload_root','Medien-Hauptordner');folderSelect.append(option)
  }
  folderSelect.value=existingPaths().includes(preferred)?preferred:'';
 };
 populateFolders(initialPath);
 folderSelect.onchange=()=>{if(onFolderSelected)onFolderSelected(folderSelect.value)};
 box.setFolder=value=>populateFolders(value);
 const folderControls=document.createElement('div');folderControls.className='local-upload-folder-actions';
 const createFolder=document.createElement('button');createFolder.type='button';createFolder.textContent=t('local_upload_new_folder','＋ Unterordner');
 createFolder.onclick=async()=>{
  const name=window.prompt(t('local_upload_folder_name','Name des neuen Unterordners'));
  if(name===null)return;
  createFolder.disabled=true;
  try{
   const result=await request('/api/admin/library/upload/folders',{method:'POST',body:JSON.stringify({path:folderSelect.value,name:name.trim()})});
   const data=await request('/api/admin/local-directories');localDirectories=data.directories||[];
   populateFolders(result.path);
   if(onFolderSelected)onFolderSelected(result.path);
   info.textContent=t('local_upload_folder_created','Ordner wurde angelegt.');
  }catch(error){info.textContent=error.message;message(error.message,true)}
  finally{createFolder.disabled=false}
 };
 folderControls.append(createFolder);
 const drop=document.createElement('div');drop.className='local-upload-drop';drop.setAttribute('role','button');drop.tabIndex=0;
 drop.textContent=t('local_upload_drop','Audiodateien hier ablegen oder auswählen');
 const picker=document.createElement('input');picker.type='file';picker.multiple=true;picker.accept='.mp3,.flac,.ogg,.opus,.wav,.m4a,.m4b,.aac,audio/*';picker.hidden=true;
 const choose=document.createElement('button');choose.type='button';choose.textContent=t('local_upload_choose','Dateien auswählen');
 const info=document.createElement('p');info.className='hint';info.setAttribute('aria-live','polite');
 const progress=document.createElement('progress');progress.max=100;progress.value=0;progress.hidden=true;progress.className='local-upload-progress';
 const results=document.createElement('ul');results.className='local-upload-results';
 const allowed=/\.(mp3|flac|ogg|opus|wav|m4a|m4b|aac)$/i;
 let busy=false;
 const transfer=(file,target,onProgress)=>new Promise((resolve,reject)=>{
  const xhr=new XMLHttpRequest();
  xhr.open('PUT','/api/admin/library/upload/file?path='+encodeURIComponent(target)+'&name='+encodeURIComponent(file.name)+'&defer_scan=1');
  xhr.withCredentials=true;
  xhr.setRequestHeader('Content-Type','application/octet-stream');
  xhr.upload.onprogress=event=>{if(event.lengthComputable)onProgress(Math.round(event.loaded/event.total*100))};
  xhr.onload=()=>{
   let data={};try{data=JSON.parse(xhr.responseText||'{}')}catch(_){}
   if(xhr.status>=200&&xhr.status<300){resolve(data);return}
   if(xhr.status===401)showLogin();
   reject(new Error(data.error||('HTTP '+xhr.status)))
  };
  xhr.onerror=()=>reject(new Error(t('local_upload_network_error','Netzwerkfehler beim Upload')));
  xhr.send(file);
 });
 const uploadFiles=async files=>{
  if(busy)return;
  const selected=Array.from(files||[]);if(!selected.length)return;
  busy=true;choose.disabled=true;createFolder.disabled=true;folderSelect.disabled=true;drop.classList.add('busy');
  results.replaceChildren();progress.hidden=false;progress.value=0;
  const destination=folderSelect.value;
  let success=0;
  try{
   for(const file of selected){
    const line=document.createElement('li');line.textContent=file.name;results.append(line);
    if(!allowed.test(file.name)||file.size===0||file.size>256*1024*1024){
     line.textContent=file.name+' – '+t('local_upload_invalid','Dateityp oder Dateigröße nicht erlaubt (max. 256 MiB)');continue
    }
    try{
     info.textContent=t('local_upload_uploading','Hochladen: {name}').replace('{name}',file.name);
     progress.value=0;
     await transfer(file,destination,p=>{progress.value=p});
     success++;line.textContent=file.name+' – '+t('local_upload_done','hochgeladen');progress.value=100;
    }catch(error){line.textContent=file.name+' – '+error.message}
   }
   if(success){
    try{
     info.textContent=t('local_upload_scanning','Bibliothek wird aktualisiert …');
     await request('/api/admin/library/rescan',{method:'POST'});
     const data=await request('/api/admin/local-directories');localDirectories=data.directories||[];
     populateFolders(destination);
     info.textContent=t('local_upload_complete','{count} Datei(en) hochgeladen und eingelesen.').replace('{count}',success);
     message(info.textContent);
    }catch(error){info.textContent=t('local_upload_scan_error','Dateien gespeichert, aber Einlesen fehlgeschlagen: ')+error.message;message(info.textContent,true)}
   }else info.textContent=t('local_upload_no_success','Keine Datei hochgeladen.');
  }finally{busy=false;choose.disabled=false;createFolder.disabled=false;folderSelect.disabled=false;drop.classList.remove('busy');picker.value='';progress.hidden=true}
 };
 choose.onclick=()=>picker.click();
 drop.onclick=()=>picker.click();
 drop.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();picker.click()}};
 picker.onchange=()=>{void uploadFiles(picker.files)};
 drop.ondragover=e=>{e.preventDefault();if(!busy)drop.classList.add('drag-over')};
 drop.ondragleave=()=>drop.classList.remove('drag-over');
 drop.ondrop=e=>{e.preventDefault();drop.classList.remove('drag-over');if(!busy)void uploadFiles(e.dataTransfer?.files)};
 box.append(title,intro,folderField,folderControls,drop,picker,choose,progress,info,results);
 return box;
}
