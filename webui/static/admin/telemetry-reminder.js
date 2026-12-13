'use strict';
// Admin-only reminder. No network telemetry is performed until explicit opt-in.
function isStatReminderDue(state, month) {
 return Boolean(state && state.enabled === false && state.statistics_popup_enabled !== false &&
     typeof month === 'string' && /^\d{4}-(0[1-9]|1[0-2])$/.test(month) &&
     state.last_reminder_month !== month);
}
if (typeof module !== 'undefined' && module.exports) {
 module.exports = {isStatReminderDue};
}
if (typeof document !== 'undefined') {
 (function () {
  const dialog = document.getElementById('admin-statistics-reminder-dialog');
  if (!dialog) return;
  const monthUTC = () => new Date().toISOString().slice(0, 7);
  let eligible = false;
  let ready = false;
  let shownInSession = false;
  let loading = false;
  function close() { if (dialog.open) dialog.close(); }
  async function api(method, endpoint) {
   const res = await fetch(endpoint, {
    method, credentials: 'same-origin',
    headers: {'Accept': 'application/json'}
   });
   if (!res.ok) throw new Error('HTTP ' + res.status);
   return res.json();
  }
  function tryShow() {
   if (!ready || !eligible || shownInSession || dialog.open) return;
   if (document.querySelector('dialog[open]')) return; // avoid stacking dialogs
   if (document.getElementById('admin-main')?.hidden) return;
   try {
    dialog.showModal();
    shownInSession = true;
    eligible = false;
    // This writes only a month marker into the local box configuration.
    // It never sends data to the statistics server.
    void api('POST', '/api/admin/telemetry/reminder-shown').catch(() => {});
   } catch (_) { /* never block the admin UI */ }
  }
  async function onAdminReady() {
   ready = true;
   if (loading || shownInSession) return;
   loading = true;
   try {
    const status = await api('GET', '/api/admin/telemetry');
    eligible = isStatReminderDue(status, monthUTC());
    tryShow();
   } catch (_) {
    // Authentication, service, or storage unavailable: do not nag.
    eligible = false;
   } finally { loading = false; }
  }
  document.addEventListener('mupibox-admin-ready', () => { void onAdminReady(); });
  document.addEventListener('mupibox-admin-logout', () => {
   ready = false;
   eligible = false;
   close();
  });
  // Donations and other dialogs take precedence. Retry when they close,
  // without displaying two modals on top of each other.
  document.addEventListener('close', tryShow, true);
  document.getElementById('admin-statistics-reminder-later')?.addEventListener('click', close);
  document.getElementById('admin-statistics-reminder-close')?.addEventListener('click', close);
  dialog.addEventListener('click', event => { if (event.target === dialog) close(); });
  document.getElementById('admin-statistics-reminder-settings')?.addEventListener('click', () => {
   close();
   if (typeof navigateAdmin === 'function') {
    navigateAdmin('about');
    // About is rendered after navigation; scroll only to the opt-in section.
    setTimeout(() => document.getElementById('telemetry-optin')?.scrollIntoView({behavior: 'smooth', block: 'start'}), 100);
   } else {
    location.hash = '#about';
   }
  });
  document.addEventListener('mupibox-notice-settings-changed', event => {
   if (event.detail?.statistics_popup_enabled === false) { eligible = false; close(); }
   else if (event.detail?.statistics_popup_enabled === true) void onAdminReady();
  });
  document.addEventListener('mupibox-statistics-enabled', () => {
   eligible = false;
   close();
  });
 })();
}
