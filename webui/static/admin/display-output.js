// Which screen the touchscreen UI appears on. Loaded when the page is opened.
function showDisplayOutput(data){
 const select=$('display-output-choice'),choice=data.choice||{mode:'auto'};
 const option=(value,name)=>{const o=document.createElement('option');o.value=value;o.textContent=name;return o};
 const options=[option('auto',t('display_output_auto','Automatisch (wie bisher)'))];
 const names=[...data.connected];
 // A chosen screen that is unplugged stays visible.
 if(choice.connector&&!names.includes(choice.connector))names.push(choice.connector);
 for(const name of names){
  options.push(option('single '+name,t('display_output_single','Nur')+' '+name));
  options.push(option('mirror '+name,t('display_output_mirror','Spiegeln von')+' '+name));
 }
 select.replaceChildren(...options);
 $('display-output-save').disabled=false;
 select.value=choice.mode==='auto'?'auto':choice.mode+' '+choice.connector;
 // Without a shared resolution the second screen stays dark: say so before saving.
 select.onchange=()=>{
  const [mode,name]=select.value.split(' ');
  const alone=mode==='mirror'&&data.connected.length>1&&!(data.mirrorable||[]).includes(name);
  $('display-output-status').textContent=alone?t('display_output_mirror_other_size','Die Bildschirme haben keine gemeinsame Auflösung. Beim Spiegeln bleibt deshalb nur der gewählte an.'):''
 };
 select.onchange()
}
async function loadDisplayOutput(){showDisplayOutput(await request('/api/admin/display/output'))}
// Saving stays off until the list is there: an empty choice must not be sent.
function refreshDisplayOutput(){loadDisplayOutput().catch(e=>$('display-output-status').textContent=e.message)}
$('display-output-save').disabled=true;
document.addEventListener('mupibox-admin-route',event=>{if(event.detail.view==='hardware'&&event.detail.subview==='display'&&adminExpertMode())refreshDisplayOutput()});
$('display-output-save').onclick=async()=>{
 const [mode,connector]=$('display-output-choice').value.split(' ');
 try{
  showDisplayOutput(await request('/api/admin/display/output',{method:'PUT',body:JSON.stringify({mode,connector:connector||''})}));
  $('display-output-status').textContent=t('display_output_saved','Gespeichert. Gilt nach dem nächsten Neustart der Box.')
 }catch(e){$('display-output-status').textContent=e.message}
};
