// Jellyfin sign-in with a code (Quick Connect) or with name and password.
let jellyfinCodeRound=0;
function jellyfinLoginText(text){$('jellyfin-login-status').textContent=text}
function jellyfinLoginError(error){
 return error.code==='jellyfin_login_refused'?t('jellyfin_login_refused','Jellyfin nimmt Name oder Passwort nicht an.')
  :error.code==='jellyfin_code_off'?t('jellyfin_code_off','Die Anmeldung mit Code ist auf diesem Server ausgeschaltet. Bitte Name und Passwort nehmen.'):error.message
}
// The address on the page counts, so it is saved first.
async function jellyfinLoginReady(){
 if(!field('jellyfin_server_url').value.trim()){jellyfinLoginText(t('jellyfin_login_address','Bitte zuerst die Server-Adresse eintragen.'));field('jellyfin_server_url').focus();return false}
 field('jellyfin_enabled').checked=true;
 return await persistSettingsScope('jellyfin',null,true)!==false
}
async function jellyfinLoginDone(user){
 jellyfinLoginText(t('jellyfin_login_done','Angemeldet als {user}.').replace('{user}',()=>user));
 await testExternalProvider('jellyfin')
}
async function startJellyfinCode(){
 const button=$('jellyfin-code-start'),round=++jellyfinCodeRound;
 button.disabled=true;jellyfinLoginText('');
 try{
  if(!await jellyfinLoginReady())return;
  const {code}=await request('/api/admin/external/jellyfin/quick-connect',{method:'POST',body:'{}'});
  jellyfinLoginText(t('jellyfin_code_enter','Code {code}: In einer Jellyfin-App oder auf der Jellyfin-Seite anmelden, im Benutzermenü „Quick Connect“ öffnen und den Code eingeben. Diese Seite wartet darauf.').replace('{code}',code));
  while(round===jellyfinCodeRound){
   await new Promise(resolve=>setTimeout(resolve,3000));
   // Left the page: the code simply runs out.
   if(round!==jellyfinCodeRound||!$('jellyfin-code-start').offsetParent)return;
   let answer;
   try{answer=await request('/api/admin/external/jellyfin/quick-connect')}
   catch(e){if(e.status===502)continue;throw e}
   if(answer.state==='signed_in'){await jellyfinLoginDone(answer.user);return}
   if(answer.state==='expired'){jellyfinLoginText(t('jellyfin_code_expired','Der Code ist abgelaufen. Bitte einen neuen holen.'));return}
  }
 }catch(e){jellyfinLoginText(jellyfinLoginError(e))}
 finally{button.disabled=false}
}
async function loginJellyfin(){
 const button=$('jellyfin-login'),name=$('jellyfin-login-name'),password=$('jellyfin-login-password');
 if(!name.value.trim()){name.focus();return false}
 jellyfinCodeRound++;button.disabled=true;jellyfinLoginText('');
 try{
  if(!await jellyfinLoginReady())return false;
  const {user}=await request('/api/admin/external/jellyfin/login',{method:'POST',body:JSON.stringify({username:name.value.trim(),password:password.value})});
  password.value='';adminOwnSaved('jellyfin-login');await jellyfinLoginDone(user);return true
 }catch(e){jellyfinLoginText(jellyfinLoginError(e));return false}
 finally{button.disabled=false}
}
$('jellyfin-code-start').onclick=startJellyfinCode;
$('jellyfin-login').onclick=loginJellyfin;
