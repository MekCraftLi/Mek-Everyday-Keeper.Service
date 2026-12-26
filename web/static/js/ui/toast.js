// Graphite Ledger · Toast Stack matching M4 components.css (.toast, .status-shape, .toast-body)

import { esc } from '../util/format.js';

export function toast(message, severity = 'info', durationMs = 3400) {
  const host = document.getElementById('toast-stack');
  if (!host) return;
  const shape = severity === 'pass' ? 'pass' : severity === 'warn' ? 'warn' : severity === 'crit' ? 'crit' : 'live';
  const el = document.createElement('div');
  el.className = `toast is-${severity}`;
  el.innerHTML = `
    <span class="status-shape is-${shape}" aria-hidden="true"></span>
    <div class="toast-body"><div class="toast-title">${esc(message)}</div></div>
    <button type="button" class="btn btn-icon btn-xs" aria-label="关闭通知">✕</button>
  `;
  el.querySelector('button').onclick = () => el.remove();
  host.appendChild(el);
  setTimeout(() => el.remove(), durationMs);
}
