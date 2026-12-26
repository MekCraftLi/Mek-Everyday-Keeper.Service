import { state, isMobileDevice, resolveApp } from '../store.js';
import { computeSleep24h } from '../util/time.js';
import { fmtClock, esc, fmtNumRaw as n } from '../util/format.js';

const day = 86400000;
const width = 1200;

// Split long windows at every bin boundary, including the leading partial bin.
export function activityBins(blocks, from, to, count, mobile = isMobileDevice) {
  const rows = [new Float64Array(count), new Float64Array(count)];
  const step = (to - from) / count;
  if (!(step > 0)) return rows;
  for (const b of blocks) {
    if (b.is_idle || b.end_at <= from || b.start_at >= to) continue;
    const row = rows[mobile(b.device_id) ? 1 : 0];
    const start = Math.max(b.start_at, from);
    const end = Math.min(b.end_at, to);
    for (let i = Math.floor((start - from) / step); i < count && from + i * step < end; i++) {
      const left = from + i * step;
      row[i] = Math.min(step, row[i] + Math.min(end, left + step) - Math.max(start, left));
    }
  }
  return rows;
}

export function renderSpineBand(onSelectMoment) {
  const svg = document.getElementById('spine-svg');
  const tip = document.getElementById('spine-hover-readout');
  const now = Date.now();
  const start = now - day;
  const x = ts => Math.round((ts - start) * width / day * 10) / 10;
  const sleep = computeSleep24h(state.sessions24h).segments;
  const blocks = state.spineBlocks || [];
  const rows = activityBins(blocks, start, now, 240);
  const samples = (state.spineSamples || []).filter(s => s.ok && s.ts * 1000 >= start && s.ts * 1000 <= now);
  const maxW = Math.max(100, ...samples.map(s => s.realtime_power_w));
  const bars = rows.map((row, lane) => Array.from(row, (ms,i) => {
    const h = 2 + 15 * ms / (day / 240);
    return !ms ? '' : `<rect x="${i * 5}" y="${lane ? 21 : 20-h}" width="3.5" height="${h}" rx="1.4" fill="var(${lane ? '--dev-phone' : '--dev-win'})"/>`;
  }).join('')).join('');
  const trace = samples.map((s,i) => {
    if (s.realtime_power_w == null) return '';
    const prev = samples[i-1];
    const gap = prev?.realtime_power_w == null || s.ts - prev.ts > 1800;
    return `${gap ? 'M' : 'L'}${x(s.ts*1000)} ${(43 - s.realtime_power_w / maxW * 12).toFixed(1)}`;
  }).join('');
  svg.innerHTML = `
    <path d="M0 20.5H1200" stroke="var(--rule-3)"/>
    ${sleep.map(s=>`<rect x="${x(s.start)}" width="${Math.max(1,x(s.end)-x(s.start))}" y="3" height="32" rx="5" fill="var(--sleep)" opacity=".25"/>`).join('')}
    ${Array.from({length:24},(_,i)=>`<path d="M${i*50} 6v32" stroke="var(--rule-2)" stroke-dasharray="2 4"/>`).join('')}
    ${bars}
    ${samples.map((s,i)=>s.power_on ? `<rect x="${x(s.ts*1000)}" y="46" width="${Math.max(1,Math.min(25,x((samples[i+1]?.ts || s.ts)*1000)-x(s.ts*1000)))}" height="2" fill="var(--load-ac)"/>` : '').join('')}
    <path d="${trace}" stroke="var(--load-ac)" stroke-width="1.4" fill="none"/>
    <path d="M1198 0v48" stroke="var(--v-live)" stroke-width="3"/>
    <path id="spine-line" stroke="var(--fg-1)" d="M0 0v48" opacity="0"/>`;
  let minute = 1440;
  const line = svg.querySelector('#spine-line');
  const inspect = value => {
    minute = Math.min(1440, Math.max(0, Math.round(value)));
    const t = start + minute * 60000;
    const app = blocks.filter(b => b.start_at <= t && b.end_at >= t && !b.is_idle)
      .map(b=>resolveApp(b.process_name,b.device_id).label).join(' / ');
    const rest = sleep.some(s=>s.start <= t && s.end >= t);
    const sample = samples.reduce((prev,s) =>
      Math.abs(s.ts*1000-t) < Math.abs((prev?.ts ?? 0)*1000-t) ? s : prev, null);
    const ac = sample && Math.abs(sample.ts*1000-t) < 900000 ? sample : null;
    const brief = `${fmtClock(t)}  ${app || (rest ? '睡眠' : '无活跃记录')}`;
    const climate = `室内 ${n(ac?.indoor_temp,1)}°  室外 ${n(ac?.outdoor_temp,1)}°  ${n(ac?.realtime_power_w)} W`;
    svg.setAttribute('aria-valuenow',minute);
    svg.setAttribute('aria-valuetext', brief + ' ' + climate);
    line.setAttribute('opacity',1);
    line.setAttribute('transform',`translate(${x(t)} 0)`);
    tip.hidden = false;
    tip.innerHTML = `<div class="ellipsis">${esc(brief)}</div>${climate}`;
    const rect = svg.getBoundingClientRect();
    const edge = tip.offsetWidth/2 + 10;
    tip.style.left = Math.max(edge - rect.left, Math.min(innerWidth-edge-rect.left, rect.width*minute/1440))+'px';
  };
  const hide = () => { tip.hidden = true; line.setAttribute('opacity',0); };
  const select = () => { hide(); onSelectMoment(start+minute*60000); };
  svg.setAttribute('aria-valuenow',1440);
  svg.onpointermove = e => {
    const r = svg.getBoundingClientRect();
    inspect((e.clientX-r.left)/r.width*1440);
  };
  svg.onpointerleave = svg.onblur = hide;
  svg.onclick = e => { svg.onpointermove(e); select(); };
  svg.onkeydown = e => {
    if (e.key === 'Enter') select();
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      inspect(minute + (e.key === 'ArrowLeft' ? -1 : 1) * (e.shiftKey ? 60 : 5));
    }
  };
}
