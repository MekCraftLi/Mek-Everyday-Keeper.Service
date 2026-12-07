export const PALETTE = [
  '#6366f1', '#10b981', '#f59e0b', '#06b6d4', '#ec4899',
  '#8b5cf6', '#3b82f6', '#14b8a6', '#f97316', '#84cc16',
];

export function colorFor(key) {
  let h = 2166136261;
  const s = String(key || 'unknown').toLowerCase();
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return PALETTE[Math.abs(h) % PALETTE.length];
}

export function esc(s) {
  return String(s ?? '').replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
}

export function fmtDur(ms) {
  if (!ms || ms < 0) return '0s';
  const s = Math.round(ms / 1000);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${sec}s`;
  return `${sec}s`;
}

export function fmtDurShort(ms) {
  if (!ms || ms < 0) return '0m';
  const totalMin = Math.round(ms / 60000);
  const h = Math.floor(totalMin / 60);
  const m = totalMin % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (totalMin > 0) return `${totalMin}m`;
  return `${Math.max(1, Math.round(ms / 1000))}s`;
}

export function fmtClock(ms) {
  if (!ms) return '--:--';
  return new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
}

export function fmtShortClock(ms) {
  if (!ms) return '--:--';
  return new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
}

export function fmtRelative(ms) {
  if (!ms) return '无记录';
  const diff = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diff < 60) return `${diff}秒前`;
  if (diff < 3600) return `${Math.floor(diff / 60)}分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}小时前`;
  return `${Math.floor(diff / 86400)}天前`;
}

export function fmtBytes(bytes) {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(0)} KB`;
  return `${bytes} B`;
}

export function todayISO() {
  const d = new Date();
  const p = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}

export function shiftISO(iso, deltaDays) {
  const [y, m, d] = iso.split('-').map(Number);
  const dt = new Date(y, m - 1, d + deltaDays);
  const p = n => String(n).padStart(2, '0');
  return `${dt.getFullYear()}-${p(dt.getMonth() + 1)}-${p(dt.getDate())}`;
}

export function rangeFromISO(iso, mode) {
  const [y, m, d] = iso.split('-').map(Number);
  const end = new Date(y, m - 1, d, 23, 59, 59, 999).getTime();
  const startDay = new Date(y, m - 1, d, 0, 0, 0, 0).getTime();
  const start = mode === '7d' ? startDay - 6 * 86400 * 1000 : startDay;
  return { start, end };
}

export function tzOffsetMin() {
  return -new Date().getTimezoneOffset();
}

const SLEEP_SESSION_RE = /睡觉|睡眠|午睡|小憩|sleep|nap/i;

export function computeSleep24h(sessions, nowMs = Date.now()) {
  const winStart = nowMs - 24 * 3600 * 1000;
  const raw = [];
  for (const s of (sessions || [])) {
    const text = `${s.title || ''} ${s.project || ''} ${s.note || ''}`;
    if (!SLEEP_SESSION_RE.test(text)) continue;
    const st = Math.max(winStart, Number(s.start_at || 0));
    const en = Math.min(nowMs, Number(s.end_at || nowMs));
    if (en > st) raw.push({ start: st, end: en, title: s.title || '睡觉' });
  }
  raw.sort((a, b) => a.start - b.start);
  const merged = [];
  for (const seg of raw) {
    const last = merged[merged.length - 1];
    if (last && seg.start <= last.end) {
      if (seg.end > last.end) last.end = seg.end;
    } else {
      merged.push({ ...seg });
    }
  }
  const totalMs = merged.reduce((acc, seg) => acc + (seg.end - seg.start), 0);
  return { totalMs, segments: merged };
}
