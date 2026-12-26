// Graphite Ledger · Custom SVG Prepaid Electricity Runway Ruler (05.1 电表与能耗)

import { esc, fmtNumRaw } from '../util/format.js';

export function renderRunwayRuler({
  currentKwh = 0,
  cutThreshold = 10,
  warnThreshold = 30,
  todayUsed = 0,
  daysLeft = null,
  price = 0.8,
} = {}) {
  const cur = Math.max(0, Number(currentKwh || 0));
  const cut = Math.max(0, Number(cutThreshold || 10));
  const warn = Math.max(cut + 5, Number(warnThreshold || 30));
  const used = Math.max(0, Number(todayUsed || 0));

  // Nice upper ceiling
  const rawMax = Math.max(cur + used, warn * 1.4, 60);
  const ceil = Math.ceil(rawMax / 20) * 20;

  const W = 560, H = 98;
  const padL = 16, padR = 16;
  const trackW = W - padL - padR;
  const xOf = v => padL + (Math.max(0, Math.min(ceil, v)) / ceil) * trackW;

  const xCur = xOf(cur);
  const xCut = xOf(cut);
  const xWarn = xOf(warn);
  const xBeforeToday = xOf(Math.min(ceil, cur + used));

  const fillCol = cur <= cut ? 'var(--s-crit)' : cur <= warn ? 'var(--s-warn)' : 'var(--v-live)';

  // Major ticks every ceil/5
  const step = ceil / 5;
  const ticks = [];
  for (let v = 0; v <= ceil; v += step / 2) {
    const x = xOf(v);
    const major = Math.abs(v % step) < 0.01;
    ticks.push(`<line x1="${x.toFixed(1)}" y1="48" x2="${x.toFixed(1)}" y2="${major ? 60 : 54}" stroke="var(${major ? '--rule-3' : '--rule-2'})" stroke-width="1" />`);
    if (major) {
      ticks.push(`<text x="${x.toFixed(1)}" y="73" text-anchor="middle" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="10">${Math.round(v)}</text>`);
    }
  }

  let estDateLabel = '—';
  if (daysLeft !== null && daysLeft !== undefined && Number.isFinite(Number(daysLeft))) {
    const d = new Date(Date.now() + Number(daysLeft) * 86400 * 1000);
    estDateLabel = `预计 ${d.getMonth() + 1}/${d.getDate()} 耗尽`;
  }

  return `
    <div class="runway-ruler-wrap">
      <svg viewBox="0 0 ${W} ${H}" class="runway-svg" role="img" aria-label="预付费电量续航标尺">
        <title>剩余 ${fmtNumRaw(cur, 1)} kWh，断电红线 ${cut} kWh，单价 ¥${fmtNumRaw(price, 2)}/kWh</title>
        <!-- Track base -->
        <rect x="${padL}" y="28" width="${trackW}" height="18" fill="var(--bg-raised)" stroke="var(--rule-2)" stroke-width="1" />
        <!-- Redline danger zone -->
        <rect x="${padL}" y="28" width="${Math.max(0, xCut - padL)}" height="18" fill="var(--s-crit)" fill-opacity="0.16" />
        <!-- Warn zone -->
        <rect x="${xCut}" y="28" width="${Math.max(0, xWarn - xCut)}" height="18" fill="var(--s-warn)" fill-opacity="0.10" />
        <!-- Today's consumption ghost band -->
        ${used > 0 ? `<rect x="${xCur}" y="29" width="${Math.max(0, xBeforeToday - xCur)}" height="16" fill="var(--fg-3)" fill-opacity="0.22" />` : ''}
        <!-- Current power fill -->
        <rect x="${padL}" y="30" width="${Math.max(0, xCur - padL)}" height="14" fill="${fillCol}" fill-opacity="0.78" />
        <!-- 10 kWh mandatory redline + label -->
        <line x1="${xCut}" y1="16" x2="${xCut}" y2="62" stroke="var(--s-crit)" stroke-width="1.5" />
        <text x="${xCut + 4}" y="13" fill="var(--s-crit)" font-family="var(--font-mono)" font-size="10">${cut} kWh 断电红线</text>
        <!-- Warn threshold dashed line -->
        <line x1="${xWarn}" y1="22" x2="${xWarn}" y2="56" stroke="var(--s-warn)" stroke-width="1" stroke-dasharray="3 2" />
        <text x="${xWarn + 4}" y="20" fill="var(--s-warn)" font-family="var(--font-mono)" font-size="9.5">预警 ${warn}</text>
        <!-- Current cursor -->
        <polygon points="${xCur - 4},24 ${xCur + 4},24 ${xCur},29" fill="var(--fg-1)" />
        <!-- Ruler ticks -->
        ${ticks.join('')}
        <!-- Footer metadata -->
        <text x="${padL}" y="92" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="10">单价 ¥${fmtNumRaw(price, 2)}/kWh · 距红线 +${fmtNumRaw(Math.max(0, cur - cut), 1)} kWh</text>
        <text x="${W - padR}" y="92" text-anchor="end" fill="var(--fg-2)" font-family="var(--font-mono)" font-size="10">${esc(estDateLabel)} · 今日已用 ${fmtNumRaw(used, 2)} kWh</text>
      </svg>
    </div>
  `;
}
