// Graphite Ledger · Centralized Timezone & Range Mapping

// Backend tz_offset_min uses east-positive minutes (UTC+08:00 -> +480)
export function tzOffsetMin(tsMs = Date.now()) {
  return -new Date(tsMs).getTimezoneOffset();
}

export function tzLabel(tsMs = Date.now()) {
  const off = tzOffsetMin(tsMs);
  const sign = off >= 0 ? '+' : '−';
  const abs = Math.abs(off);
  const h = String(Math.floor(abs / 60)).padStart(2, '0');
  const m = String(abs % 60).padStart(2, '0');
  return `UTC${sign}${h}:${m}`;
}

export function todayISO(now = new Date()) {
  const p = n => String(n).padStart(2, '0');
  return `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}`;
}

export function dateISOFromMs(ms) {
  return todayISO(new Date(ms));
}

export function shiftISO(iso, deltaDays) {
  const [y, m, d] = String(iso || todayISO()).split('-').map(Number);
  const dt = new Date(y, m - 1, d + deltaDays);
  return todayISO(dt);
}

export function resolveTimeRange(preset, dateISO, customFrom = null, customTo = null) {
  const now = Date.now();
  const base = dateISO || todayISO();
  const [y, m, d] = base.split('-').map(Number);
  const dayStart = new Date(y, m - 1, d, 0, 0, 0, 0).getTime();
  const dayEnd = new Date(y, m - 1, d, 23, 59, 59, 999).getTime();

  switch (preset) {
    case '24h':
      return { from: now - 24 * 3600 * 1000, to: now, label: '近 24 小时', energyRange: '24h', acRange: '24h', netRange: '24h', netNote: '' };
    case '7d':
      return { from: dayEnd - 7 * 86400 * 1000 + 1, to: Math.min(dayEnd, now), label: '近 7 天', energyRange: '7d', acRange: '7d', netRange: '7d', netNote: '' };
    case '30d':
      return { from: dayEnd - 30 * 86400 * 1000 + 1, to: Math.min(dayEnd, now), label: '近 30 天', energyRange: '30d', acRange: '30d', netRange: '7d', netNote: '该数据源仅支持 1h/6h/24h/7d，已取 7d' };
    case 'custom': {
      const f = Number(customFrom) || dayStart;
      const t = Number(customTo) || Math.min(dayEnd, now);
      const spanH = (t - f) / 3600000;
      const energyRange = spanH <= 36 ? '24h' : spanH <= 192 ? '7d' : '30d';
      const acRange = spanH <= 8 ? '6h' : spanH <= 36 ? '24h' : spanH <= 192 ? '7d' : '30d';
      const netRange = spanH <= 2 ? '1h' : spanH <= 8 ? '6h' : spanH <= 36 ? '24h' : '7d';
      return { from: f, to: t, label: '自定义窗口', energyRange, acRange, netRange, netNote: `已映射至 ${netRange}` };
    }
    case 'today':
    default: {
      const isToday = base === todayISO();
      return {
        from: dayStart,
        to: isToday ? now : dayEnd,
        label: isToday ? '今日' : base,
        energyRange: '24h',
        acRange: '24h',
        netRange: '24h',
        netNote: '该数据源仅支持 1h/6h/24h/7d，已取 24h',
      };
    }
  }
}

export function metricStepForRange(from, to) {
  const hours = (to - from) / 3600000;
  if (hours <= 6) return '60s';
  if (hours <= 36) return '60s';
  if (hours <= 192) return '300s';
  return '1800s';
}

export function computeSleep24h(sessions24h = []) {
  const now = Date.now();
  const winStart = now - 24 * 3600 * 1000;
  const raw = [];
  for (const s of sessions24h) {
    const title = String(s.title || '');
    const tags = Array.isArray(s.tags) ? s.tags.map(t => String(t).toLowerCase()) : [];
    const isSleep = tags.includes('sleep') || /睡觉|睡眠|补觉|午睡/i.test(title);
    if (!isSleep) continue;
    const st = Math.max(winStart, Number(s.start_at || 0));
    const ed = Math.min(now, Number(s.end_at || now));
    if (ed > st) raw.push({ start: st, end: ed, id: s.id, title: s.title });
  }
  raw.sort((a, b) => a.start - b.start);
  const merged = [];
  for (const seg of raw) {
    if (!merged.length || seg.start > merged[merged.length - 1].end) {
      merged.push({ ...seg });
    } else if (seg.end > merged[merged.length - 1].end) {
      merged[merged.length - 1].end = seg.end;
    }
  }
  const totalMs = merged.reduce((acc, s) => acc + (s.end - s.start), 0);
  return { totalMs, segments: merged };
}
