// Graphite Ledger · Bottom Raw Echo Dock (data-open / aria-hidden, M4 .echo-list)

import { state, subscribe, clearEcho } from '../store.js';
import { esc, fmtClockSec, fmtBytes } from '../util/format.js';
import { toast } from './toast.js';

let filterMode = 'all'; // 'all' | 'err' | 'slow'
let searchQ = '';
let redactCurl = true;

function setOpen(el, on) {
  if (!el) return;
  el.setAttribute('data-open', on ? 'true' : 'false');
  el.setAttribute('aria-hidden', on ? 'false' : 'true');
}

export function toggleDock(force) {
  state.dockOpen = typeof force === 'boolean' ? force : !state.dockOpen;
  const el = document.getElementById('echo-dock');
  setOpen(el, state.dockOpen);
  document.getElementById('btn-dock-toggle')?.setAttribute('aria-expanded', state.dockOpen ? 'true' : 'false');
  if (state.dockOpen) renderDockList();
}

function buildCurl(item) {
  const tok = redactCurl ? '$KEEPER_TOKEN' : (state.token || '');
  return `curl -sS -X ${item.method} -H "Authorization: Bearer ${tok}" "${window.location.origin}${item.url}"`;
}

export function renderDockList() {
  const listEl = document.getElementById('dock-list');
  const countEl = document.getElementById('dock-count');
  if (!listEl) return;

  const all = state.echoLog || [];
  const rows = all.filter(r => {
    if (filterMode === 'err' && r.ok) return false;
    if (filterMode === 'slow' && Number(r.ms || 0) <= 500) return false;
    if (searchQ && !String(r.url || '').toLowerCase().includes(searchQ.toLowerCase())) return false;
    return true;
  });

  if (countEl) countEl.textContent = `最近 ${all.length} 次 · 显示 ${rows.length}`;

  if (!rows.length) {
    listEl.innerHTML = `<li class="empty-line num">暂无匹配请求记录</li>`;
    return;
  }

  listEl.innerHTML = rows.map((r, i) => {
    const rowCls = !r.ok ? 'is-error' : r.ms > 500 ? 'is-slow' : '';
    const badgeCls = !r.ok ? 'badge-crit' : 'badge-pass';
    const payload = r.error
      ? r.error
      : r.preview
        ? r.preview
        : JSON.stringify(r.data ?? {}, null, 2).slice(0, 12000);
    return `
      <li class="echo-item">
        <div class="echo-row ${rowCls}">
          <span class="num">${String(all.length - i).padStart(3, '0')}</span>
          <span class="num is-optional">${fmtClockSec(r.ts)}</span>
          <span class="echo-method">${esc(r.method)}</span>
          <span class="echo-path" title="${esc(r.url)}">${esc(r.url)}</span>
          <span><span class="badge ${badgeCls}">${r.status || 'ERR'}</span></span>
          <span class="num">${r.ms}<span class="unit">ms</span></span>
          <span class="num is-optional">${fmtBytes(r.bytes)}</span>
          <span class="echo-actions">
            <button type="button" class="btn btn-xs btn-ghost" data-echo-toggle aria-expanded="false">JSON</button>
            <button type="button" class="btn btn-xs btn-ghost" data-echo-curl="${i}">cURL</button>
          </span>
        </div>
        <div class="echo-detail" hidden>
          <pre class="json-view"><code>${esc(payload)}</code></pre>
        </div>
      </li>
    `;
  }).join('');

  listEl.querySelectorAll('[data-echo-toggle]').forEach(btn => {
    btn.onclick = () => {
      const det = btn.closest('.echo-item')?.querySelector('.echo-detail');
      if (!det) return;
      const open = det.hasAttribute('hidden');
      if (open) det.removeAttribute('hidden'); else det.setAttribute('hidden', '');
      btn.setAttribute('aria-expanded', open ? 'true' : 'false');
    };
  });
  listEl.querySelectorAll('[data-echo-curl]').forEach(btn => {
    btn.onclick = () => {
      const item = rows[Number(btn.dataset.echoCurl)];
      if (!item) return;
      navigator.clipboard?.writeText(buildCurl(item));
      toast(redactCurl ? '已复制脱敏 cURL' : '已复制含令牌 cURL', 'pass');
    };
  });
}

export function initDock() {
  subscribe('echo', () => {
    if (state.dockOpen) renderDockList();
  });

  document.getElementById('btn-dock-toggle')?.addEventListener('click', () => toggleDock());
  document.getElementById('dock-close')?.addEventListener('click', () => toggleDock(false));
  document.getElementById('dock-clear')?.addEventListener('click', () => clearEcho());
  document.getElementById('dock-search')?.addEventListener('input', e => {
    searchQ = e.target.value;
    renderDockList();
  });

  document.querySelectorAll('[data-echo-filter]').forEach(btn => {
    btn.addEventListener('click', () => {
      filterMode = btn.dataset.echoFilter || 'all';
      document.querySelectorAll('[data-echo-filter]').forEach(b => b.setAttribute('aria-pressed', b === btn ? 'true' : 'false'));
      renderDockList();
    });
  });

  const redactEl = document.getElementById('dock-redact');
  if (redactEl) {
    redactEl.checked = redactCurl;
    redactEl.onchange = () => { redactCurl = redactEl.checked; };
  }
}
