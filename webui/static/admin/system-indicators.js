/* Shared, read-only header status for Admin and the port-80 library.
 * All values come from the same NG hardware services as the settings UI.
 * Never confuse a fan PWM command with measured RPM.
 */
(() => {
  'use strict';
  const root = document.getElementById('mupi-system-indicators');
  if (!root) return;

  const icons = {
    wifi: '<span class="mupi-indicator-bars" aria-hidden="true"><i></i><i></i><i></i><i></i></span>',
    battery: '<span class="mupi-indicator-battery" aria-hidden="true"><i></i><b>⚡</b></span>',
    fan: '<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9.3"/><circle cx="12" cy="12" r="1.7"/><path d="M12 10c-2.6-3.3-.7-6.4 1.3-6.2 2.4.3 2.7 3.9.6 6.7M14 12c3.9-1.6 6.7.8 5.7 2.9-1 2-4.6 1.4-6.6-1.2M11 14c-1.2 4.1-4.7 4.5-5.8 2.4-1.1-2.1 1.2-4.8 4.5-4.8"/></svg>'
  };
  const language = () => {
    const select = document.querySelector('#mupi-library-language, select[name="admin_language"]');
    const value = select && select.value ? select.value : (navigator.language || 'de');
    return value.toLowerCase().startsWith('de') ? 'de' : 'en';
  };
  const words = {
    de: {
      wifi: 'WLAN', battery: 'Akku', fan: 'Lüfter', network: 'Netzwerk',
      connected: 'Verbunden', disconnected: 'Nicht verbunden', quality: 'Signalqualität',
      interface: 'Schnittstelle', ipv4: 'IPv4', signal: 'Signalstärke',
      level: 'Ladestand', charging: 'Wird geladen', ac: 'Netzbetrieb',
      batteryMode: 'Akkubetrieb', unavailable: 'Nicht erreichbar',
      status: 'Status', active: 'Aktiv', resting: 'Steht (0 % Sollwert)',
      duty: 'PWM-Sollwert', cpu: 'CPU-Temperatur', controlTemp: 'Regeltemperatur',
      rpm: 'Drehzahl', noRpm: 'Nicht messbar (kein RPM-Sensor)',
      close: 'Schließen', percent: '%'
    },
    en: {
      wifi: 'Wi-Fi', battery: 'Battery', fan: 'Fan', network: 'Network',
      connected: 'Connected', disconnected: 'Disconnected', quality: 'Signal quality',
      interface: 'Interface', ipv4: 'IPv4', signal: 'Signal strength',
      level: 'Charge level', charging: 'Charging', ac: 'External power',
      batteryMode: 'On battery', unavailable: 'Not available',
      status: 'Status', active: 'Active', resting: 'Stopped (0% target)',
      duty: 'PWM target', cpu: 'CPU temperature', controlTemp: 'Control temperature',
      rpm: 'RPM', noRpm: 'Not measured (no tachometer)',
      close: 'Close', percent: '%'
    }
  };
  const indicatorText = key => words[language()][key] || key;
  const clamp = value => Math.max(0, Math.min(100, Number(value) || 0));
  const cards = {};
  const dataKeys = ['wifi', 'battery', 'fan'];
  let snapshot = null, selected = '', polling = false;

  root.setAttribute('role', 'group');
 const vpnBadge=document.createElement('span');
 vpnBadge.className='mupi-indicator';
 vpnBadge.textContent='VPN';
 vpnBadge.title='WireGuard';
 vpnBadge.hidden=true;
 root.appendChild(vpnBadge);

  dataKeys.forEach(key => {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'mupi-indicator';
    button.dataset.indicator = key;
    button.hidden = true;
    button.setAttribute('aria-haspopup', 'dialog');
    button.setAttribute('aria-expanded', 'false');
    button.innerHTML = icons[key] + '<span class="mupi-indicator-value"></span>';
    root.appendChild(button);
    cards[key] = button;
    button.addEventListener('click', () => {
      if (selected === key) closeDetails();
      else openDetails(key);
    });
  });

  const popup = document.createElement('section');
  popup.id = 'mupi-system-indicators-details';
  popup.className = 'mupi-indicator-popover';
  popup.setAttribute('role', 'dialog');
  popup.setAttribute('aria-modal', 'false');
  popup.hidden = true;
  document.body.appendChild(popup);

  function row(label, value) {
    const line = document.createElement('div');
    line.className = 'mupi-indicator-detail-row';
    const name = document.createElement('span');
    name.textContent = label;
    const number = document.createElement('strong');
    number.textContent = value;
    line.append(name, number);
    return line;
  }

  function details(key) {
    const item = snapshot && snapshot[key];
    if (!item || !item.visible) {
      closeDetails();
      return;
    }
    popup.replaceChildren();
    const title = document.createElement('div');
    title.className = 'mupi-indicator-detail-title';
    const heading = document.createElement('strong');
    heading.id = 'mupi-indicator-detail-heading';
    heading.textContent = indicatorText(key);
    popup.setAttribute('aria-labelledby', heading.id);
    const close = document.createElement('button');
    close.type = 'button';
    close.className = 'mupi-indicator-detail-close';
    close.textContent = '×';
    close.setAttribute('aria-label', indicatorText('close'));
    close.addEventListener('click', () => {
      closeDetails();
      cards[key].focus();
    });
    title.append(heading, close);
    popup.appendChild(title);
    if (key === 'wifi') {
      popup.append(
        row(indicatorText('status'), item.connected ? indicatorText('connected') : indicatorText('disconnected')),
        ...(item.ssid ? [row(indicatorText('network'), item.ssid)] : []),
        row(indicatorText('interface'), item.interface || '—'),
        row(indicatorText('quality'), item.connected ? clamp(item.quality_percent) + ' %' : '—'),
        row(indicatorText('signal'), item.connected && item.signal_dbm != null ? item.signal_dbm + ' dBm' : '—')
      );
      if (item.ipv4) popup.appendChild(row(indicatorText('ipv4'), item.ipv4));
    }
    if (key === 'battery') {
      const state = !item.available ? indicatorText('unavailable')
        : item.charging ? indicatorText('charging') : item.external_power ? indicatorText('ac') : indicatorText('batteryMode');
      popup.append(
        row(indicatorText('status'), state),
        row(indicatorText('level'), item.available && item.percent != null ? clamp(item.percent) + ' %' : '—')
      );
    }
    if (key === 'fan') {
      const status = !item.available ? indicatorText('unavailable')
        : item.duty_percent === 0 ? indicatorText('resting') : indicatorText('active');
      popup.append(row(indicatorText('status'), status));
      popup.append(row(indicatorText('duty'), item.available && item.duty_percent != null ? clamp(item.duty_percent) + ' %' : '—'));
      if (item.available && item.temperature_c != null)
        popup.append(row(indicatorText('controlTemp'), Number(item.temperature_c).toFixed(1) + ' °C'));
      if (item.available && item.cpu_temperature_c != null)
        popup.append(row(indicatorText('cpu'), Number(item.cpu_temperature_c).toFixed(1) + ' °C'));
      popup.append(row(indicatorText('rpm'), indicatorText('noRpm')));
    }
  }

  function positionDetails() {
    if (!selected || popup.hidden) return;
    const rect = cards[selected].getBoundingClientRect();
    const width = Math.min(330, window.innerWidth - 24);
    const left = Math.max(12, Math.min(rect.right - width, window.innerWidth - width - 12));
    popup.style.width = width + 'px';
    popup.style.left = left + 'px';
    popup.style.top = Math.min(rect.bottom + 8, Math.max(12, window.innerHeight - popup.offsetHeight - 12)) + 'px';
  }
  function openDetails(key) {
    if (!snapshot || !snapshot[key] || !snapshot[key].visible) return;
    selected = key;
    dataKeys.forEach(name => cards[name].setAttribute('aria-expanded', String(name === key)));
    details(key);
    popup.hidden = false;
    positionDetails();
  }
  function closeDetails() {
    selected = '';
    popup.hidden = true;
    dataKeys.forEach(name => cards[name].setAttribute('aria-expanded', 'false'));
  }

  function render(data) {
    snapshot = data;
    let visible = !!data.vpn_connected;
    vpnBadge.hidden = !data.vpn_connected;
    dataKeys.forEach(key => {
      const button = cards[key];
      const item = data[key] || {};
      button.hidden = !item.visible;
      if (!item.visible) return;
      visible = true;
      const value = button.querySelector('.mupi-indicator-value');
      let tone = 'good', caption = indicatorText(key) + ': ';
      if (key === 'wifi') {
        const level = item.connected ? Math.max(1, Math.ceil(clamp(item.quality_percent) / 25)) : 0;
        button.dataset.level = String(level);
        tone = !item.connected ? 'danger' : clamp(item.quality_percent) < 25 ? 'danger'
          : clamp(item.quality_percent) < 50 ? 'warning' : 'good';
        value.textContent = item.connected ? clamp(item.quality_percent) + ' %' : '!';
        caption += item.connected ? clamp(item.quality_percent) + ' %' : indicatorText('disconnected');
      } else if (key === 'battery') {
        const level = clamp(item.percent);
        button.style.setProperty('--mupi-battery-level', level + '%');
        button.dataset.charging = String(!!item.charging && !!item.available);
        tone = !item.available ? 'warning' : level <= 15 ? 'danger' : level <= 25 ? 'warning' : 'good';
        value.textContent = item.available && item.percent != null ? level + ' %' : '!';
        caption += item.available && item.percent != null ? level + ' %' + (item.charging ? ' · ' + indicatorText('charging') : '') : indicatorText('unavailable');
      } else {
        tone = item.available ? 'neutral' : 'warning';
        value.textContent = item.available && item.duty_percent != null ? clamp(item.duty_percent) + ' %' : '!';
        caption += item.available ? indicatorText('duty') + ' ' + clamp(item.duty_percent) + ' %' : indicatorText('unavailable');
      }
      button.dataset.tone = tone;
      button.title = caption;
      button.setAttribute('aria-label', caption);
    });
    root.hidden = !visible;
    if (selected) {
      if (!data[selected] || !data[selected].visible) closeDetails();
      else {
        details(selected);
        positionDetails();
      }
    }
  }

  function showUnreachable() {
    if (!snapshot) return; // don't flash three error icons before detection
    const disconnected = {};
    dataKeys.forEach(key => {
      disconnected[key] = { visible: !!snapshot[key]?.visible, available: false, connected: false };
    });
    render(disconnected);
  }

  async function refresh() {
    if (polling || document.hidden) return;
    polling = true;
    try {
      const response = await fetch('/api/ui/system-indicators', { cache: 'no-store', credentials: 'same-origin' });
      if (!response.ok) throw new Error('Status request failed');
      render(await response.json());
    } catch (_) {
      showUnreachable();
    } finally {
      polling = false;
    }
  }

  document.addEventListener('pointerdown', event => {
    if (selected && !popup.contains(event.target) && !root.contains(event.target)) closeDetails();
  });
  document.addEventListener('keydown', event => {
    if (event.key === 'Escape' && selected) {
      const key = selected;
      closeDetails();
      cards[key].focus();
    }
  });
  document.addEventListener('change', event => {
    if (event.target.matches('#mupi-library-language, select[name="admin_language"]') && snapshot) render(snapshot);
  });
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
  window.addEventListener('resize', positionDetails);
  window.addEventListener('scroll', positionDetails, true);
  refresh();
  setInterval(refresh, 10000);
})();
