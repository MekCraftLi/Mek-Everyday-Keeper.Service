// Graphite Ledger · Custom Precision SVG Instruments (Gauges, Bars, 8-Dot Audit)

import { esc, numUnit, statusGlyph } from '../util/format.js';

// Semicircle precision gauge (ticks + segmented arc + pointer + tabular readout)
export function renderSemicircleGauge({
  value = 0,
  max = 100,
  unit = '%',
  label = '',
  rating = '',
  decimals = 1,
  warnAt = 40,
  goodAt = 70,
  width = 200,
  height = 122,
} = {}) {
  const pct = Math.max(0, Math.min(1, Number(value || 0) / Math.max(1e-6, max)));
  const cx = 100, cy = 98, r = 74;
  const startA = Math.PI;
  const angle = startA - pct * Math.PI;
  const pt = (rad, radius = r) => [cx + radius * Math.cos(rad), cy - radius * Math.sin(rad)];
  const arcPath = (a1, a2) => {
    const [x1, y1] = pt(a1);
    const [x2, y2] = pt(a2);
    return `M ${x1.toFixed(1)} ${y1.toFixed(1)} A ${r} ${r} 0 0 1 ${x2.toFixed(1)} ${y2.toFixed(1)}`;
  };

  // Segmented track: 0..warnAt (crit/warn), warnAt..goodAt (warn), goodAt..max (pass/live)
  const aWarn = startA - (warnAt / max) * Math.PI;
  const aGood = startA - (goodAt / max) * Math.PI;

  const ticks = [];
  for (let i = 0; i <= 20; i++) {
    const a = startA - (i / 20) * Math.PI;
    const major = i % 5 === 0;
    const [x1, y1] = pt(a, r - (major ? 10 : 5));
    const [x2, y2] = pt(a, r + 2);
    ticks.push(`<line x1="${x1.toFixed(1)}" y1="${y1.toFixed(1)}" x2="${x2.toFixed(1)}" y2="${y2.toFixed(1)}" stroke="var(${major ? '--rule-3' : '--rule-2'})" stroke-width="${major ? 1.25 : 1}" />`);
  }

  const [nx, ny] = pt(angle, r - 12);
  const valColor = value >= goodAt ? 'var(--s-pass)' : value >= warnAt ? 'var(--s-warn)' : 'var(--s-crit)';

  return `
    <figure class="svg-gauge" aria-label="${esc(label)} ${Number(value || 0).toFixed(decimals)}${esc(unit)}">
      <svg viewBox="0 0 200 116" width="${width}" height="${height}" role="img">
        <title>${esc(label)}: ${Number(value || 0).toFixed(decimals)}${esc(unit)}</title>
        <path d="${arcPath(startA, aWarn)}" fill="none" stroke="var(--s-crit)" stroke-opacity="0.28" stroke-width="5" />
        <path d="${arcPath(aWarn, aGood)}" fill="none" stroke="var(--s-warn)" stroke-opacity="0.32" stroke-width="5" />
        <path d="${arcPath(aGood, 0)}" fill="none" stroke="var(--s-pass)" stroke-opacity="0.32" stroke-width="5" />
        <path d="${arcPath(startA, angle)}" fill="none" stroke="${valColor}" stroke-width="5" />
        ${ticks.join('')}
        <line x1="${cx}" y1="${cy}" x2="${nx.toFixed(1)}" y2="${ny.toFixed(1)}" stroke="var(--fg-1)" stroke-width="1.5" />
        <circle cx="${cx}" cy="${cy}" r="3.5" fill="var(--bg-panel)" stroke="var(--fg-1)" stroke-width="1.5" />
        <text x="16" y="112" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9">0</text>
        <text x="95" y="16" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9">${Math.round(max / 2)}</text>
        <text x="176" y="112" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9">${max}</text>
      </svg>
      <div class="svg-gauge-readout">
        <div class="readout-sub">${numUnit(value, unit, decimals)}</div>
        ${rating ? `<div class="svg-gauge-rating">${esc(rating)}</div>` : ''}
      </div>
    </figure>
  `;
}

// 100% horizontal stacked bar (strictly replaces pie/donut charts)
export function renderStackedBar(segments = [], { height = 14, showLegend = true } = {}) {
  const total = segments.reduce((a, s) => a + Math.max(0, Number(s.value || 0)), 0) || 1;
  const bars = segments
    .filter(s => Number(s.value || 0) > 0)
    .map(s => {
      const pct = (Number(s.value) / total) * 100;
      const style = s.hatch
        ? `width:${pct.toFixed(2)}%;background:repeating-linear-gradient(45deg, ${s.color}, ${s.color} 3px, transparent 3px, transparent 6px);`
        : `width:${pct.toFixed(2)}%;background:${s.color};`;
      return `<div class="stack-seg" style="${style}" title="${esc(s.label)}: ${pct.toFixed(1)}%"></div>`;
    })
    .join('');

  const legend = showLegend
    ? `<div class="stack-legend">${segments.map(s => {
        const pct = (Math.max(0, Number(s.value || 0)) / total) * 100;
        return `
          <span class="stack-leg-item">
            <i class="stack-swatch" style="background:${s.color}"></i>
            <span class="stack-leg-lbl">${esc(s.label)}</span>
            <span class="num">${s.display ?? `${pct.toFixed(1)}%`}</span>
          </span>
        `;
      }).join('')}</div>`
    : '';

  return `
    <div class="stack-bar-wrap">
      <div class="stack-bar-track" style="height:${height}px">${bars}</div>
      ${legend}
    </div>
  `;
}

// Mek-Net 8-point audit matrix (shapes ● / ▲ / ■)
export function renderAuditMatrix(audit = []) {
  if (!audit.length) return `<div class="muted num">暂无审计数据</div>`;
  const fails = audit.filter(a => a.status === 'fail').length;
  const warns = audit.filter(a => a.status === 'warn').length;
  const dots = audit.map((a, idx) => {
    const g = statusGlyph(a.status);
    return `
      <button type="button" class="audit-dot ${g.cls}" data-audit-idx="${idx}"
        aria-pressed="false" aria-controls="audit-item-${idx}" aria-label="${esc(a.title)} · ${esc(a.status)}" title="${esc(a.title)}: ${esc(a.detail || a.status)}">
        <span class="status-shape">${g.glyph}</span>
      </button>
    `;
  }).join('');
  return `
    <div class="audit-matrix">
      <div class="audit-dots">${dots}</div>
      <div class="audit-meta num">
        <span>${audit.length - fails - warns}/${audit.length} 通过</span>
        ${warns ? `<span class="st-warn">▲ ${warns} 警告</span>` : ''}
        ${fails ? `<span class="st-crit">■ ${fails} 失败</span>` : ''}
      </div>
    </div>
  `;
}

// AC Fan speed bar (1..100 solid ticks, 102 = 自动 dashed indicator)
export function renderFanSpeedBar(fanSpeed) {
  if (fanSpeed == null) return '<span class="muted">—</span>';
  const isAuto = fanSpeed === 102;
  const pct = isAuto ? 100 : Math.max(0, Math.min(100, Number(fanSpeed)));
  const cells = Array.from({ length: 10 }, (_, i) => {
    const filled = !isAuto && pct >= (i + 1) * 10 - 5;
    const cls = isAuto ? 'fan-cell auto' : filled ? 'fan-cell on' : 'fan-cell';
    return `<span class="${cls}"></span>`;
  }).join('');
  return `
    <div class="fan-meter">
      <div class="fan-cells" aria-label="风速 ${isAuto ? '自动' : pct + '%'}">${cells}</div>
      <span class="num">${isAuto ? '自动' : `${pct}%`}</span>
    </div>
  `;
}
