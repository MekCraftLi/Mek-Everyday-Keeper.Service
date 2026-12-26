import { esc, fmtClock, fmtNumRaw as n } from '../util/format.js';

export const clamp = (value, max = 1) => Math.max(0, Math.min(max, value));
export const point = (cx, cy, r, angle) => {
  const a = angle * Math.PI / 180;
  return [cx + r * Math.sin(a), cy - r * Math.cos(a)].map(x => +x.toFixed(2));
};

export function arc(cx, cy, r, start, end) {
  const sweep = Math.min(359.99, end - start);
  if (!(sweep > 0)) return '';
  return `M${point(cx, cy, r, start)}A${r} ${r} 0 ${sweep > 180 ? 1 : 0} 1 ${point(cx, cy, r, start + sweep)}`;
}

export function ticks(cx, cy, r, start, span, count, major = 5) {
  return Array.from({ length: count + (span < 360 ? 1 : 0) }, (_, i) => {
    const a = start + i / count * span;
    const big = !(i % major);
    return `<path d="M${point(cx, cy, r, a)}L${point(cx, cy, r - (big ? 9 : 4), a)}" stroke="currentColor" opacity="${big ? .7 : .32}"/>`;
  }).join('');
}

// A local clock before login, and a rolling sleep dial after login. Midnight is north.
export function dayDial(sleep = null) {
  const now = new Date();
  const angle = (now.getHours() + now.getMinutes() / 60) * 15;
  const segments = sleep ? sleep.segments : [];
  const [x, y] = point(150, 150, 113, angle);
  const labels = Array.from({ length: 8 }, (_, i) => {
    const [lx, ly] = point(150, 150, 141, i * 45);
    return `<text x="${lx}" y="${ly + 4}" font-size="11">${String(i * 3).padStart(2, '0')}</text>`;
  }).join('');
  const total = Math.round((sleep?.totalMs || 0) / 60000);
  const label = sleep ? (total ? `${Math.floor(total / 60)}h ${String(total % 60).padStart(2,'0')}m` : '未标注') : fmtClock(+now);
  const date = now.toLocaleDateString('zh-CN', { month: 'long', day: 'numeric', weekday: 'short' });
  const id = sleep ? 'rest' : 'local';
  return `<svg viewBox="0 0 300 300" class="day-dial" role="img" aria-label="${sleep ? '近24小时睡眠' : '本地时间'} ${label}">
    <defs>
      <linearGradient id="${id}-ring" x2="1" y2=".4">
        <stop stop-color="var(--sleep)"/><stop offset=".55" stop-color="var(--v-shadow)"/><stop offset="1" stop-color="var(--v-live)"/>
      </linearGradient>
      <radialGradient id="${id}-glow" cx=".45" cy=".1" r=".9">
        <stop stop-color="var(--sleep)" stop-opacity=".2"/><stop offset="1" stop-color="var(--dev-win)" stop-opacity=".01"/>
      </radialGradient>
    </defs>
    <circle cx="150" cy="150" r="100" fill="url(#${id}-glow)" stroke="var(--rule-2)"/>
    <g text-anchor="middle" fill="var(--fg-3)" font-family="var(--font-mono)">${labels}</g>
    <g color="var(--fg-2)">${ticks(150,150,130,0,360,120)}</g>
    <g fill="none" stroke-width="12">
      <circle cx="150" cy="150" r="113" stroke="var(--rule-2)"/>
      <path d="${arc(150,150,113,-75,75)}" stroke="var(--sleep)" opacity=".18"/>
      ${sleep ? segments.map(s => {
        const start = angle - (+now - s.start) / 240000;
        return `<path d="${arc(150,150,113,start,start+(s.end-s.start)/240000)}" stroke="url(#${id}-ring)"><title>${fmtClock(s.start)} – ${fmtClock(s.end)}</title></path>`;
      }).join('') : `<path d="${arc(150,150,113,0,angle)}" stroke="url(#local-ring)" stroke-linecap="round"/>`}
    </g>
    <circle cx="${x}" cy="${y}" r="12" fill="var(--v-live)" opacity=".16"/>
    <circle cx="${x}" cy="${y}" r="6" fill="var(--v-live)" stroke="var(--bg-panel)" stroke-width="2"/>
    <g fill="var(--sleep)" transform="translate(150 104)">
      <path d="M-3-13A13 13 0 1 0 13 3A12 12 0 0 1-3-13"/>
      <path d="M8-15l1.5 4.5L14-9 9.5-7.5 8-3 6.5-7.5 2-9l4.5-1.5Z"/>
    </g>
    <text x="150" y="164" text-anchor="middle" fill="var(--fg-1)" font-family="var(--font-mono)" font-size="${sleep ? 32 : 45}" letter-spacing="-2">${label}</text>
    <text x="150" y="193" text-anchor="middle" fill="var(--fg-2)" font-size="13">${sleep ? '近 24 小时' : date}</text>
  </svg>`;
}

export function fuelGauge(stats) {
  const kwh = stats.current_power;
  const cut = Number(stats.meter_meta?.cut_threshold_kwh ?? 10);
  const max = Math.max(100, Math.ceil(Math.max(kwh ?? 0, cut) / 50) * 50);
  const angle = v => -122 + clamp(v / max) * 244;
  const [x,y] = point(180,163,119,angle(kwh));
  return `<svg class="fuel" viewBox="0 0 360 260" role="img" aria-label="余电 ${n(kwh,1)} kWh，红线 ${cut} kWh">
    <defs><linearGradient id="reserve"><stop stop-color="var(--s-warn)"/><stop offset=".38" stop-color="var(--v-live)"/><stop offset="1" stop-color="var(--v-shadow)"/></linearGradient></defs>
    <g color="var(--fg-2)">${ticks(180,163,144,-122,244,80,8)}</g>
    <g fill="none" stroke-linecap="round">
      <path stroke="var(--rule-2)" d="${arc(180,163,119,-122,122)}" stroke-width="17"/>
      <path stroke="url(#reserve)" d="${arc(180,163,119,-122,angle(kwh))}" stroke-width="17"/>
      <path stroke="var(--s-crit)" d="${arc(180,163,119,-122,angle(cut))}" stroke-width="17" opacity=".92"/>
      <path stroke="var(--s-crit)" d="M${point(180,163,101,angle(cut))}L${point(180,163,149,angle(cut))}" stroke-width="2"/>
      ${kwh == null ? '' : `<circle cx="${x}" cy="${y}" r="7" stroke="var(--bg-panel)" stroke-width="3" fill="var(--fg-1)"/>`}
    </g>
    <g text-anchor="middle" fill="var(--fg-2)" font-size="14">
      <text x="180" y="112">剩余电量</text>
      <text x="180" y="166" font-family="var(--font-mono)" font-size="46" letter-spacing="-3" fill="${kwh != null && kwh <= cut ? 'var(--s-crit)' : 'var(--fg-1)'}">${n(kwh,1)}</text>
      <text x="180" y="191">kWh</text>
      <text x="84" y="251">0</text><text x="276" y="251">${max}</text>
      <text x="180" y="239" fill="var(--s-crit)">红线 ${cut} kWh</text>
    </g>
  </svg>`;
}

export function readings(pairs) {
  return `<div class="readings">${pairs.map(([k,v,c]) =>
    `<div><span>${esc(k)}</span><strong style="color:${c ? `var(--${c})` : 'inherit'}">${v}</strong></div>`).join('')}</div>`;
}

export function reserve(stats) {
  const cut = Number(stats.meter_meta?.cut_threshold_kwh ?? 10);
  const margin = stats.current_power == null ? null : stats.current_power - cut;
  const days = margin == null ? null : margin <= 0 ? 0 :
    stats.avg_daily_power > 0 ? margin / stats.avg_daily_power : null;
  const date = d => d == null ? '—' : new Date((stats.last_ok_ts * 1000 || Date.now()) + d * 86400000)
    .toLocaleDateString('zh-CN', { month:'numeric',day:'numeric' });
  return { cut, margin, days, until:date(days), depletion:date(stats.estimated_days_left) };
}
