'use strict';
// Voluntary project support stays inside the authenticated Admin UI.
// Calendar-month frequency and preferences are stored on the box.
function donationDue(state, month) {
 return !!(state && state.donation_popup_enabled !== false &&
   /^\d{4}-(0[1-9]|1[0-2])$/.test(month) &&
   state.last_donation_month !== month);
}
if (typeof module !== 'undefined' && module.exports) module.exports = {donationDue};

if (typeof document !== 'undefined') (function(){
 const DONATION_URL = 'https://mupibox.de/spenden/';
 const LEGACY_KEY = 'mupibox-ng-admin-donation-last-shown-v1';
 const dialog = document.getElementById('admin-donation-dialog');
 const footer = document.getElementById('admin-donation-footer');
 if (!dialog || !footer) return;
 const monthUTC = () => new Date().toISOString().slice(0, 7);
 let eligible = false, ready = false, shown = false;
 async function api(method, path) {
  const res = await fetch(path, {method, credentials:'same-origin', headers:{Accept:'application/json'}});
  if (!res.ok) throw new Error('HTTP '+res.status);
  return res.json();
 }
 function close() { if(dialog.open) dialog.close(); }
 function legacyShownThisMonth() {
  try {
   const saved = Number(localStorage.getItem(LEGACY_KEY));
   return Number.isFinite(saved) && saved > 0 &&
      new Date(saved).toISOString().slice(0,7) === monthUTC();
  } catch (_) { return false; }
 }
 function tryShow() {
  if (!ready || !eligible || shown || dialog.open ||
      document.getElementById('admin-main')?.hidden ||
      document.querySelector('dialog[open]')) return;
  try {
   dialog.showModal();
   shown = true; eligible = false;
   // Persistent device-level month marker. No telemetry data is sent.
   void api('POST','/api/admin/telemetry/donation-shown').catch(()=>{});
  } catch (_) {}
 }
 async function onReady() {
  ready = true;
  if (shown) return;
  try {
   const status = await api('GET','/api/admin/telemetry');
   eligible = donationDue(status,monthUTC());
   if (eligible && legacyShownThisMonth()) {
    eligible = false;
    void api('POST','/api/admin/telemetry/donation-shown').catch(()=>{});
   }
   tryShow();
  } catch (_) { eligible = false; }
 }
 for (const link of document.querySelectorAll('[data-admin-donation-link]')) {
  link.href=DONATION_URL; link.target='_blank'; link.rel='noopener noreferrer';
  link.addEventListener('click',close);
 }
 document.getElementById('admin-donation-dismiss')?.addEventListener('click',close);
 document.getElementById('admin-donation-close')?.addEventListener('click',close);
 dialog.addEventListener('click', e=>{if(e.target===dialog)close();});
 document.addEventListener('mupibox-admin-ready',()=>{footer.hidden=false;void onReady();});
 document.addEventListener('mupibox-admin-logout',()=>{close();ready=false;eligible=false;footer.hidden=true;});
 document.addEventListener('close',tryShow,true);
 document.addEventListener('mupibox-notice-settings-changed',event=>{
  if (event.detail?.donation_popup_enabled === false) {eligible=false;close();}
  else if (event.detail?.donation_popup_enabled === true) void onReady();
 });
})();
