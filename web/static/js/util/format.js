// Graphite Ledger · Centralized Numeric, Unit & Semantic Formatter

export function esc(s) {
  return String(s ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function fmtNumRaw(v, decimals = 0, { signed = false, commas = true } = {}) {
  if (v === null || v === undefined || Number.isNaN(Number(v))) return '—';
  const n = Number(v);
  const abs = Math.abs(n);
  const fixed = abs.toFixed(decimals);
  let [intPart, decPart] = fixed.split('.');
  if (commas) intPart = intPart.replace(/\B(?=(\d{3})+(?!\d))/g, ',');
  const numStr = decPart !== undefined ? `${intPart}.${decPart}` : intPart;
  if (n < 0) return `−${numStr}`; // U+2212 true minus
  if (signed && n > 0) return `+${numStr}`;
  return numStr;
}

export function numUnit(v, unit = '', decimals = 0, opts = {}) {
  if (v === null || v === undefined || Number.isNaN(Number(v))) {
    return `<span class="num muted">—</span>${unit ? `<span class="unit">${esc(unit)}</span>` : ''}`;
  }
  const str = fmtNumRaw(v, decimals, opts);
  const cls = opts.signed
    ? Number(v) > 0 ? 'num sign delta-pos' : Number(v) < 0 ? 'num sign delta-neg' : 'num'
    : 'num';
  return `<span class="${cls}">${str}</span>${unit ? `<span class="unit">${esc(unit)}</span>` : ''}`;
}

export function fmtRmb(v, decimals = 2, opts = {}) {
  if (v === null || v === undefined || Number.isNaN(Number(v))) {
    return `<span class="num muted">—</span>`;
  }
  const n = Number(v);
  const sign = n < 0 ? '−' : (opts.signed && n > 0 ? '+' : '');
  const str = fmtNumRaw(Math.abs(n), decimals, { signed: false, commas: true });
  const cls = opts.signed
    ? n > 0 ? 'num sign delta-pos' : n < 0 ? 'num sign delta-neg' : 'num'
    : 'num';
  return `<span class="unit currency">¥</span><span class="${cls}">${sign}${str}</span>`;
}

export function fmtKwh(v, decimals = 2) { return numUnit(v, 'kWh', decimals); }
export function fmtWatts(v) { return numUnit(v, 'W', 0); }
export function fmtKw(v) { return numUnit(v, 'kW', 2); }
export function fmtTemp(v) { return numUnit(v, '°C', 1); }
export function fmtPct(v, decimals = 1) { return numUnit(v, '%', decimals); }
export function fmtMs(v, decimals = 1) { return numUnit(v, 'ms', decimals); }

export function fmtBps(bps) {
  if (bps === null || bps === undefined || Number.isNaN(Number(bps))) return `<span class="num muted">—</span>`;
  const v = Number(bps);
  if (v >= 1e9) return numUnit(v / 1e9, 'Gbps', 1);
  if (v >= 1e6) return numUnit(v / 1e6, 'Mbps', 1);
  if (v >= 1e3) return numUnit(v / 1e3, 'Kbps', 1);
  return numUnit(v, 'bps', 0);
}

export function fmtBytes(bytes) {
  if (bytes === null || bytes === undefined || Number.isNaN(Number(bytes))) return '—';
  const v = Number(bytes);
  if (v >= 1024 ** 3) return `${(v / 1024 ** 3).toFixed(2)} GB`;
  if (v >= 1024 ** 2) return `${(v / 1024 ** 2).toFixed(1)} MB`;
  if (v >= 1024) return `${(v / 1024).toFixed(1)} KB`;
  return `${Math.round(v)} B`;
}

export function fmtDur(ms) {
  if (ms === null || ms === undefined || Number.isNaN(Number(ms)) || ms < 0) return '—';
  const sec = Math.floor(ms / 1000);
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (d > 0) return `${d}d ${String(h).padStart(2, '0')}h`;
  if (h > 0) return `${h}h ${String(m).padStart(2, '0')}m`;
  if (m > 0) return `${m}m ${String(s).padStart(2, '0')}s`;
  return `${s}s`;
}

export function fmtDurShort(ms) {
  if (ms === null || ms === undefined || ms < 0) return '—';
  const sec = Math.floor(ms / 1000);
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (h > 0) return `${h}h ${String(m).padStart(2, '0')}m`;
  if (m > 0) return `${m}m`;
  return `${sec}s`;
}

export function fmtClockHMS(ms) {
  const sec = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

export function fmtClock(msOrIso) {
  if (!msOrIso) return '—';
  const d = typeof msOrIso === 'number' ? new Date(msOrIso) : new Date(msOrIso);
  if (Number.isNaN(d.getTime())) return '—';
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

export function fmtClockSec(msOrIso) {
  if (!msOrIso) return '—';
  const d = typeof msOrIso === 'number' ? new Date(msOrIso) : new Date(msOrIso);
  if (Number.isNaN(d.getTime())) return '—';
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}:${String(d.getSeconds()).padStart(2, '0')}`;
}

export function fmtDateTime(msOrIso) {
  if (!msOrIso) return '—';
  const d = typeof msOrIso === 'number' ? new Date(msOrIso) : new Date(msOrIso);
  if (Number.isNaN(d.getTime())) return '—';
  const p = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

export function fmtShortDate(msOrIso) {
  if (!msOrIso) return '—';
  const d = typeof msOrIso === 'number' ? new Date(msOrIso) : new Date(msOrIso);
  if (Number.isNaN(d.getTime())) return '—';
  const p = n => String(n).padStart(2, '0');
  return `${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

export function fmtRelTime(msOrSec) {
  if (!msOrSec) return '—';
  const ts = typeof msOrSec === 'string'
    ? new Date(msOrSec).getTime()
    : msOrSec < 1e12 ? msOrSec * 1000 : msOrSec;
  const diff = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diff < 60) return `${diff}s 前`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m 前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h 前`;
  return `${Math.floor(diff / 86400)}d 前`;
}

export function fmtCompactCount(n) {
  const v = Number(n || 0);
  if (v >= 1e6) return `${(v / 1e6).toFixed(2)}M`;
  if (v >= 1e3) return `${(v / 1e3).toFixed(1)}k`;
  return String(v);
}

export function hourToHHMM(h) {
  const norm = ((Number(h) % 24) + 24) % 24;
  const hh = Math.floor(norm);
  const mm = Math.round((norm - hh) * 60) % 60;
  return `${String(hh).padStart(2, '0')}:${String(mm).padStart(2, '0')}`;
}

export function hhmmToHour(str) {
  const [h, m] = String(str || '00:00').split(':').map(Number);
  return (Number.isFinite(h) ? h : 0) + (Number.isFinite(m) ? m : 0) / 60;
}

// Shape + semantic encoding (color never carries meaning alone)
export function statusGlyph(state) {
  const map = {
    pass:    { glyph: '●', cls: 'st-pass',  label: '通过' },
    active:  { glyph: '●', cls: 'st-live',  label: '活跃' },
    ok:      { glyph: '●', cls: 'st-pass',  label: '正常' },
    warn:    { glyph: '▲', cls: 'st-warn',  label: '警告' },
    warning: { glyph: '▲', cls: 'st-warn',  label: '警告' },
    fail:    { glyph: '■', cls: 'st-crit',  label: '失败' },
    crit:    { glyph: '■', cls: 'st-crit',  label: '严重' },
    error:   { glyph: '■', cls: 'st-crit',  label: '异常' },
    meeting: { glyph: '◎', cls: 'st-live',  label: '影音/会议' },
    idle:    { glyph: '○', cls: 'st-muted', label: '闲置' },
    info:    { glyph: '○', cls: 'st-muted', label: '信息' },
    standby: { glyph: '◐', cls: 'st-muted', label: '待机' },
    offline: { glyph: '◌', cls: 'st-muted', label: '离线' },
  };
  return map[String(state || 'offline').toLowerCase()] || map.offline;
}

export function renderStatusBadge(state, textOverride) {
  const g = statusGlyph(state);
  return `<span class="status-pill ${g.cls}"><span class="status-shape" aria-hidden="true">${g.glyph}</span><span>${esc(textOverride ?? g.label)}</span></span>`;
}

// Series palette fallback + HSL clamping for API category colors
const SERIES_DARK = ['#6FB3AD', '#C99A5B', '#7C9CC7', '#C47D5E', '#94AD6E', '#B98CA0', '#9AA5AE', '#C9B46A'];
const SERIES_PAPER = ['#3E7F79', '#9A6A2B', '#4A6C9E', '#A2553A', '#5E7A3E', '#965B72', '#6B7780', '#8E7A2E'];

export function seriesColor(idx, theme = 'graphite') {
  const pal = theme === 'paper' ? SERIES_PAPER : SERIES_DARK;
  return pal[((idx % pal.length) + pal.length) % pal.length];
}

export function normalizeCategoryColor(hex, idx = 0, theme = 'graphite') {
  if (!hex || !/^#?[0-9a-f]{6}$/i.test(hex)) return seriesColor(idx, theme);
  const clean = hex.replace('#', '');
  const r = parseInt(clean.slice(0, 2), 16) / 255;
  const g = parseInt(clean.slice(2, 4), 16) / 255;
  const b = parseInt(clean.slice(4, 6), 16) / 255;
  const max = Math.max(r, g, b), min = Math.min(r, g, b);
  let h = 0, s = 0;
  const l = (max + min) / 2;
  if (max !== min) {
    const d = max - min;
    s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
    switch (max) {
      case r: h = (g - b) / d + (g < b ? 6 : 0); break;
      case g: h = (b - r) / d + 2; break;
      case b: h = (r - g) / d + 4; break;
    }
    h *= 60;
  }
  const sClamp = Math.min(55, Math.max(25, Math.round(s * 100)));
  const lClamp = theme === 'paper'
    ? Math.min(46, Math.max(32, Math.round(l * 100)))
    : Math.min(74, Math.max(58, Math.round(l * 100)));
  return `hsl(${Math.round(h)}, ${sClamp}%, ${lClamp}%)`;
}
