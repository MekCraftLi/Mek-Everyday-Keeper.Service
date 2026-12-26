import { steadyPower } from './thermal.js';

import { mountChart, baseChartOption, axisStyle, palette } from './echarts-theme.js';
import { state, isMobileDevice } from '../store.js';
import {
  esc, fmtNumRaw, fmtDurShort, fmtClock, fmtClockSec, fmtDateTime, fmtShortDate,
  normalizeCategoryColor,
} from '../util/format.js';

// 1. Horizontal Category Distribution Bar (replaces pie/donut)
export function renderCategoriesBarChart(elId, categories = []) {
  const p = palette();
  const list = (categories || []).slice(0, 8).slice().reverse();
  if (!list.length) return null;
  return mountChart(elId, baseChartOption({
    grid: { top: 8, right: 54, bottom: 18, left: 82 },
    tooltip: {
      ...baseChartOption().tooltip,
      trigger: 'item',
      formatter: params => {
        const c = list[params.dataIndex];
        return `${esc(c.label)}<br/>时长 ${fmtDurShort(c.duration_ms)} (${fmtNumRaw(c.share_pct, 1)}%)<br/>应用 ${c.app_count} · 事件 ${c.event_count}`;
      },
    },
    xAxis: { type: 'value', ...axisStyle(), axisLabel: { ...axisStyle().axisLabel, formatter: v => `${Math.round(v / 60000)}m` } },
    yAxis: {
      type: 'category',
      data: list.map(c => c.label),
      ...axisStyle(),
      splitLine: { show: false },
      axisLabel: { color: p.fg2, fontFamily: p.ui, fontSize: 12 },
    },
    series: [{
      type: 'bar',
      barWidth: 12,
      data: list.map((c, idx) => ({
        value: c.duration_ms,
        itemStyle: {
          color: normalizeCategoryColor(c.color, idx, state.theme),
          borderRadius: [0, 2, 2, 0],
        },
      })),
      label: {
        show: true,
        position: 'right',
        color: p.fg3,
        fontFamily: p.mono,
        fontSize: 11,
        formatter: params => `${fmtNumRaw(list[params.dataIndex]?.share_pct ?? 0, 1)}%`,
      },
    }],
  }));
}

// 2. 24h Hourly Rhythm (Desktop/Mobile stacked bars + Context Switches line)
export function renderHourlyRhythmChart(elId, hourly = [], readoutEl = null) {
  const p = palette();
  const rows = hourly.length ? hourly : Array.from({ length: 24 }, (_, h) => ({ hour: h, desktop_ms: 0, mobile_ms: 0, switches: 0 }));
  return mountChart(elId, baseChartOption({
    grid: { top: 38, right: 48, bottom: 26, left: 46 },
    legend: { type: 'scroll', top: 0, left: 74, right: 76, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 10, itemHeight: 6 },
    xAxis: { type: 'category', data: rows.map(r => `${String(r.hour).padStart(2, '0')}h`), ...axisStyle() },
    yAxis: [
      { type: 'value', name: 'min', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
      { type: 'value', name: '切换', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle(), splitLine: { show: false } },
    ],
    series: [
      { name: '桌面', type: 'bar', stack: 'act', barMaxWidth: 14, itemStyle: { color: p.devWin }, data: rows.map(r => +(Number(r.desktop_ms || 0) / 60000).toFixed(1)) },
      { name: '手机', type: 'bar', stack: 'act', barMaxWidth: 14, itemStyle: { color: p.devPhone }, data: rows.map(r => +(Number(r.mobile_ms || 0) / 60000).toFixed(1)) },
      { name: '切换', type: 'line', yAxisIndex: 1, symbol: 'none', itemStyle: {color: p.fg2}, lineStyle: { color: p.fg2, width: 1.25, type: 'dashed' }, data: rows.map(r => Number(r.switches || 0)) },
    ],
  }), {
    readoutEl,
    formatReadout: idx => {
      const r = rows[idx];
      if (!r) return '';
      return `<span class="num">${String(r.hour).padStart(2, '0')}:00</span> · 桌面 <span class="num">${fmtNumRaw(r.desktop_ms / 60000, 1)}</span>m · 手机 <span class="num">${fmtNumRaw(r.mobile_ms / 60000, 1)}</span>m · 切换 <span class="num">${r.switches}</span>`;
    },
  });
}

// 3. 7-Day Trend
export function renderDailyTrendChart(elId, daily = []) {
  const p = palette();
  if (!daily.length) return null;
  return mountChart(elId, baseChartOption({
    grid: { top: 38, right: 48, bottom: 26, left: 46 },
    legend: { type: 'scroll', top: 0, left: 74, right: 76, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 10, itemHeight: 6 },
    xAxis: { type: 'category', data: daily.map(d => String(d.date || '').slice(5)), ...axisStyle() },
    yAxis: [
      { type: 'value', name: 'h', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
      { type: 'value', name: '切换', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle(), splitLine: { show: false } },
    ],
    series: [
      { name: '桌面', type: 'bar', stack: 'd', barMaxWidth: 20, itemStyle: { color: p.devWin }, data: daily.map(d => +(Number(d.desktop_ms || 0) / 3600000).toFixed(2)) },
      { name: '手机', type: 'bar', stack: 'd', barMaxWidth: 20, itemStyle: { color: p.devPhone }, data: daily.map(d => +(Number(d.mobile_ms || 0) / 3600000).toFixed(2)) },
      { name: '切换', type: 'line', yAxisIndex: 1, symbolSize: 4, lineStyle: { color: p.series[2], width: 1.25 }, itemStyle: { color: p.series[2] }, data: daily.map(d => Number(d.switches || 0)) },
    ],
  }));
}

// 4. Multi-Lane Timeline Studio (Desktop / Mobile / Sessions / AC ON)
export function renderMultiLaneTimelineChart(elId, {
  blocks = [],
  sessions = [],
  acSamples = [],
  fromMs,
  toMs,
  brushMode = false,
  readoutEl = null,
  onBlockClick = null,
  onHoverTime = null,
  onSelectRange = null,
  onGap = null,
} = {}) {
  const p = palette();
  const lanes = ['空调', '会话', '手机', '桌面']; // bottom-to-top indices 0..3
  const items = [];

  for (const b of blocks) {
    if (state.onlyActive && b.is_idle) continue;
    if (state.timelineFilterApp && String(b.process_name || '').toLowerCase() !== state.timelineFilterApp.toLowerCase()) continue;
    const isMob = isMobileDevice(b.device_id);
    const laneIdx = isMob ? 2 : 3;
    items.push({
      value: [laneIdx, b.start_at, b.end_at, b.duration_ms],
      itemStyle: {
        color: b.is_idle ? p.muted : isMob ? p.devPhone : p.devWin,
        opacity: b.is_idle ? 0.35 : 0.88,
      },
      meta: { kind: 'block', data: b },
    });
  }

  for (const s of sessions) {
    const st = Number(s.start_at || 0);
    const ed = Number(s.end_at || Date.now());
    if (ed <= st) continue;
    const isSleep = (s.tags || []).includes('sleep') || /睡/.test(s.title || '');
    items.push({
      value: [1, st, ed, ed - st],
      itemStyle: { color: isSleep ? p.series[2] : p.series[4], opacity: 0.85 },
      meta: { kind: 'session', data: s },
    });
  }

  // Merge contiguous AC ON samples into lane 0 spans
  let runStart = null;
  let runEnd = null;
  for (const [i,s] of acSamples.entries()) {
    const ts = Number(s.ts || 0) * 1000;
    if (ts < fromMs || ts > toMs) continue;
    if (s.power_on) {
      if (runStart === null) runStart = ts;
      runEnd = Math.min(toMs, (acSamples[i+1]?.ts * 1000) || ts + 60000);
    } else if (runStart !== null) {
      items.push({
        value: [0, runStart, runEnd, runEnd - runStart],
        itemStyle: { color: p.loadAc, opacity: 0.85 },
        meta: { kind: 'ac', data: { start_at: runStart, end_at: runEnd } },
      });
      runStart = null;
      runEnd = null;
    }
  }
  if (runStart !== null) {
    items.push({
      value: [0, runStart, runEnd, runEnd - runStart],
      itemStyle: { color: p.loadAc, opacity: 0.85 },
      meta: { kind: 'ac', data: { start_at: runStart, end_at: runEnd } },
    });
  }

  let isBrush = brushMode !== false;
  let suppressClick = false;
  let dragStart = null;
  let panStart = null;

  const inst = mountChart(elId, baseChartOption({
    grid: { top: 14, right: 16, bottom: 52, left: 52 },
    tooltip: {
      ...baseChartOption().tooltip,
      trigger: 'item',
      formatter: params => {
        if (dragStart || panStart) return '';
        const m = params.data?.meta;
        if (!m) return '';
        if (m.kind === 'block') {
          const b = m.data;
          return `<strong>${esc(b.process_name)}</strong>${b.is_idle ? ' (闲置)' : ''}<br/>${fmtClockSec(b.start_at)} – ${fmtClockSec(b.end_at)} · ${fmtDurShort(b.duration_ms)}<br/>${esc((b.sample_title || '').slice(0, 60))}`;
        }
        if (m.kind === 'session') {
          const s = m.data;
          return `<strong>会话 · ${esc(s.title)}</strong><br/>${fmtClockSec(s.start_at)} – ${s.end_at ? fmtClockSec(s.end_at) : '进行中'}`;
        }
        return `<strong>空调运行段</strong><br/>${fmtClockSec(m.data.start_at)} – ${fmtClockSec(m.data.end_at)}`;
      },
    },
    dataZoom: [
      {
        type: 'inside',
        filterMode: 'weakFilter',
        minValueSpan: 1000,
        xAxisIndex: 0,
        zoomOnMouseWheel: true,
        moveOnMouseMove: false,
        moveOnMouseWheel: false,
      },
      {
        type: 'slider', filterMode: 'weakFilter', minValueSpan: 1000,
        xAxisIndex: 0,
        height: 20,
        bottom: 6,
        borderColor: p.rule2,
        backgroundColor: p.bgPanel,
        fillerColor: p.devWin + '23',
        handleStyle: { color: p.fg2, borderColor: p.rule3 },
        textStyle: { color: p.fg3, fontFamily: p.mono, fontSize: 10 },
      },
    ],
    xAxis: {
      type: 'time',
      axisPointer: { show:true, snap:false, label:{show:false}, lineStyle:{color:p.fg1, width:1} },
      min: fromMs,
      max: toMs, splitNumber: innerWidth < 640 ? 3 : 9,
      ...axisStyle(),
    },
    yAxis: {
      type: 'category',
      data: lanes,
      ...axisStyle(),
      splitLine: { show: true, lineStyle: { color: p.rule1 } },
      axisLabel: { color: p.fg2, fontFamily: p.ui, fontSize: 12 },
    },
    series: [{
      type: 'custom',
      clip: true,
      renderItem: (params, api) => {
        const yIdx = api.value(0);
        const st = api.coord([api.value(1), yIdx]);
        const ed = api.coord([api.value(2), yIdx]);
        const h = Math.max(14, api.size([0, 1])[1] * 0.56);
        const w = Math.max(1, ed[0]-st[0]);
        const shape = echarts.graphic.clipRectByRect({ x:st[0],y:st[1]-h/2,width:w,height:h },params.coordSys);
        if (!shape) return;
        const color = api.visual('color');
        const item = items[params.dataIndex];
        const { kind, data } = item.meta;
        const title = kind === 'session' ? data.title : kind === 'ac' ? '空调' : data.process_name;
        const children = [{
          type:'rect', shape:{ ...shape, r:Math.min(5,shape.width/4) },
          style:{fill:color,opacity:item.itemStyle.opacity}, emphasis:{style:{opacity:1}},
        }];
        if (shape.width > 54 && title) {
          children.push({type:'text',style:{text:title, x:shape.x+8, y:st[1],verticalAlign:'middle',
            width:shape.width-15,overflow:'truncate',fill:state.theme === 'paper' ? '#fff' : '#041427',font:'12px '+p.ui}});
        }
        return { type:'group',children };
      },
      encode: { x: [1, 2], y: 0 },
      data: items,
    }],
  }), {
    onClick: params => {
      if (suppressClick) { suppressClick = false; return; }
      if (params.data?.meta) onBlockClick?.(params.data.meta, Math.round(inst.convertFromPixel({xAxisIndex:0},params.event.offsetX)));
    },
  });
  if (!inst) return null;
  const el = typeof elId === 'string' ? document.getElementById(elId) : elId;
  let band = el.querySelector('.tl-drag-band');
  if (!band) {
    band = document.createElement('div');
    band.className = 'tl-drag-band';
    band.hidden = true;
    band.innerHTML = '<span class="tl-drag-pill num"></span>';
    el.appendChild(band);
  }
  const pill = band.querySelector('.tl-drag-pill');

  let shiftHeld = false;
  let altHeld = false;
  let spaceHeld = false;
  let suppressContextMenu = false;

  const gridBoundsX = () => {
    const dz = inst.getOption()?.dataZoom?.[0] || {};
    const spanMs = Math.max(1000, toMs - fromMs);
    const startPct = Number.isFinite(dz.start) ? dz.start
      : Number.isFinite(dz.startValue) ? Math.max(0, Math.min(100, ((dz.startValue - fromMs) / spanMs) * 100)) : 0;
    const endPct = Number.isFinite(dz.end) ? dz.end
      : Number.isFinite(dz.endValue) ? Math.max(0, Math.min(100, ((dz.endValue - fromMs) / spanMs) * 100)) : 100;
    const visStart = fromMs + spanMs * (startPct / 100);
    const visEnd = fromMs + spanMs * (endPct / 100);
    const pxA = inst.convertToPixel({ xAxisIndex: 0 }, visStart);
    const pxB = inst.convertToPixel({ xAxisIndex: 0 }, visEnd);
    return {
      startPct,
      endPct,
      spanPct: Math.max(0.01, endPct - startPct),
      visStart,
      visEnd,
      xMin: Math.min(pxA, pxB),
      xMax: Math.max(pxA, pxB),
      plotW: Math.max(40, Math.abs(pxB - pxA)),
    };
  };

  const syncCursor = overGrid => {
    if (panStart) { el.style.cursor = 'grabbing'; return; }
    if (dragStart) { el.style.cursor = 'crosshair'; return; }
    if (!overGrid) { el.style.cursor = ''; return; }
    const wantBrush = !altHeld && !spaceHeld && (isBrush || shiftHeld);
    el.style.cursor = wantBrush ? 'crosshair' : 'grab';
  };

  inst.setBrushMode = on => {
    isBrush = Boolean(on);
    syncCursor(false);
  };
  inst.resetZoom = () => inst.dispatchAction({ type: 'dataZoom', start: 0, end: 100 });
  inst.zoomToRange = (sMs, eMs) => inst.dispatchAction({ type: 'dataZoom', startValue: sMs, endValue: eMs });

  const zr = inst.getZr();
  const timeAt = e => Math.round(inst.convertFromPixel({xAxisIndex:0}, e.offsetX));
  const inside = e => e && Number.isFinite(e.offsetX) && Number.isFinite(e.offsetY) && inst.containPixel('grid', [e.offsetX, e.offsetY]);
  const label = readoutEl?.textContent;

  const paintDrag = (x0, x1, t0, t1, gb) => {
    const cl0 = Math.max(gb.xMin, Math.min(gb.xMax, x0));
    const cl1 = Math.max(gb.xMin, Math.min(gb.xMax, x1));
    const left = Math.min(cl0, cl1);
    const width = Math.max(2, Math.abs(cl1 - cl0));
    const h = Math.max(40, el.clientHeight - 14 - 52);
    band.hidden = false;
    band.style.left = `${left}px`;
    band.style.top = '14px';
    band.style.width = `${width}px`;
    band.style.height = `${h}px`;
    const a = Math.max(gb.visStart, Math.min(t0, t1));
    const b = Math.min(gb.visEnd, Math.max(t0, t1));
    if (pill) {
      const span = b - a;
      pill.textContent = span >= 60000
        ? `${fmtClockSec(a).slice(0, 5)} – ${fmtClockSec(b).slice(0, 5)} · ${fmtDurShort(span)}`
        : `${fmtClockSec(a).slice(0, 5)} · 拉长至 ≥ 1m`;
    }
  };

  const cancelBrush = () => {
    dragStart = null;
    band.hidden = true;
    syncCursor(false);
  };

  const beginPan = (offsetX, button) => {
    const gb = gridBoundsX();
    panStart = {
      x: offsetX,
      startPct: gb.startPct,
      endPct: gb.endPct,
      spanPct: gb.spanPct,
      plotW: gb.plotW,
      button,
      moved: false,
    };
    inst.dispatchAction({ type: 'hideTip' });
    syncCursor(true);
  };

  const stepPan = offsetX => {
    if (!panStart) return;
    const dx = offsetX - panStart.x;
    if (Math.abs(dx) >= 4) panStart.moved = true;
    const dPct = -(dx / panStart.plotW) * panStart.spanPct;
    const newStart = Math.max(0, Math.min(100 - panStart.spanPct, panStart.startPct + dPct));
    const newEnd = newStart + panStart.spanPct;
    inst.dispatchAction({ type: 'dataZoom', start: newStart, end: newEnd });
    syncCursor(true);
  };

  const stepBrush = offsetX => {
    if (!dragStart) return;
    const gb = gridBoundsX();
    const gx = inst.convertToPixel({ xAxisIndex: 0 }, dragStart.t);
    const curX = Math.max(gb.xMin, Math.min(gb.xMax, offsetX));
    const curT = Math.round(inst.convertFromPixel({ xAxisIndex: 0 }, curX));
    if (Math.abs(offsetX - dragStart.x) >= 4) dragStart.moved = true;
    paintDrag(gx, curX, dragStart.t, curT, gb);
    onHoverTime?.(curT);
    syncCursor(true);
  };

  zr.on('mousemove', e => {
    if (panStart) { stepPan(e.offsetX); return; }
    if (dragStart) { stepBrush(e.offsetX); return; }
    const over = inside(e);
    syncCursor(over);
    if (!over) return;
    const t = timeAt(e);
    onHoverTime?.(t);
    if (readoutEl) {
      const names = items.filter(({value:v})=>v[1]<=t && t<v[2])
        .map(({meta:m})=>m.kind === 'session' ? m.data.title : m.data.process_name || '空调');
      readoutEl.textContent = fmtShortDate(t) + ' ' + fmtClockSec(t) + '　' + (names.join(' · ') || '空白 · 点击快速补录 / 拖拽框选');
    }
  });
  zr.on('globalout', () => {
    if (!dragStart && !panStart) {
      syncCursor(false);
      if (readoutEl) readoutEl.textContent = label;
    }
  });

  let clickStart = null;
  zr.on('mousedown', e => {
    suppressClick = false;
    if (!inside(e)) return;
    const ev = e.event || {};
    const btn = ev.button ?? 0;
    shiftHeld = Boolean(ev.shiftKey);
    altHeld = Boolean(ev.altKey);
    if (btn === 1 || btn === 2 || (btn === 0 && (altHeld || spaceHeld || (!isBrush && !shiftHeld)))) {
      beginPan(e.offsetX, btn);
      return;
    }
    if (btn === 0) {
      dragStart = { x: e.offsetX, t: timeAt(e), moved: false };
      clickStart = !e.target ? timeAt(e) : null;
      inst.dispatchAction({ type: 'hideTip' });
      syncCursor(true);
    }
  });

  // ZRender skips right/middle mouseup/mousedown on some browsers; handle them natively on el
  el.addEventListener('mousedown', ev => {
    if (ev.button !== 1 && ev.button !== 2) return;
    const rect = el.getBoundingClientRect();
    const ox = ev.clientX - rect.left;
    const oy = ev.clientY - rect.top;
    if (!inst.containPixel('grid', [ox, oy])) return;
    if (ev.button === 1) ev.preventDefault();
    if (!panStart) beginPan(ox, ev.button);
  });

  const finishInteraction = e => {
    if (panStart) {
      const { moved, button } = panStart;
      panStart = null;
      syncCursor(inside(e));
      if (moved) {
        suppressClick = true;
        setTimeout(() => { suppressClick = false; }, 0);
      }
      if (button === 2) {
        suppressContextMenu = true;
        setTimeout(() => { suppressContextMenu = false; }, 100);
      }
      return;
    }
    if (!dragStart) return;
    const endX = e?.offsetX ?? dragStart.x;
    const endT = e?.offsetX != null ? timeAt(e) : dragStart.t;
    const dx = Math.abs(endX - dragStart.x);
    const a = Math.max(fromMs, Math.min(dragStart.t, endT));
    const b = Math.min(toMs, Math.max(dragStart.t, endT));
    const wasMoved = dragStart.moved || dx >= 6;
    cancelBrush();
    if (wasMoved) {
      suppressClick = true;
      setTimeout(() => { suppressClick = false; }, 0);
    }
    if (dx >= 12 && b - a >= 60000) {
      onSelectRange?.(a, b);
    }
  };
  zr.on('mouseup', finishInteraction);

  const onDocMouseMove = ev => {
    if (!el.isConnected) {
      window.removeEventListener('mousemove', onDocMouseMove);
      window.removeEventListener('mouseup', onDocMouseUp);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
      return;
    }
    if (!panStart && !dragStart) return;
    const rect = el.getBoundingClientRect();
    const ox = ev.clientX - rect.left;
    if (panStart) stepPan(ox);
    else if (dragStart) stepBrush(ox);
  };
  const onDocMouseUp = ev => {
    if (!el.isConnected) {
      window.removeEventListener('mousemove', onDocMouseMove);
      window.removeEventListener('mouseup', onDocMouseUp);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
      return;
    }
    if (!dragStart && !panStart) return;
    const rect = el.getBoundingClientRect();
    finishInteraction({ offsetX: ev.clientX - rect.left, offsetY: ev.clientY - rect.top });
  };
  const onKeyDown = ev => {
    if (!el.isConnected) return;
    if (ev.key === 'Shift') shiftHeld = true;
    if (ev.key === 'Alt') altHeld = true;
    if (ev.code === 'Space' && !['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement?.tagName)) {
      spaceHeld = true;
    }
    if (ev.key === 'Escape' && dragStart) {
      suppressClick = true;
      setTimeout(() => { suppressClick = false; }, 0);
      cancelBrush();
    }
    syncCursor(false);
  };
  const onKeyUp = ev => {
    if (!el.isConnected) return;
    if (ev.key === 'Shift') shiftHeld = false;
    if (ev.key === 'Alt') altHeld = false;
    if (ev.code === 'Space') spaceHeld = false;
    syncCursor(false);
  };
  window.addEventListener('mousemove', onDocMouseMove);
  window.addEventListener('mouseup', onDocMouseUp);
  window.addEventListener('keydown', onKeyDown);
  window.addEventListener('keyup', onKeyUp);
  el.addEventListener('contextmenu', ev => {
    if (suppressContextMenu || panStart) ev.preventDefault();
  });

  zr.on('click', e => {
    if (suppressClick) { suppressClick = false; return; }
    if (e.target || !inside(e) || clickStart == null) return;
    const t = timeAt(e);
    if (Math.abs(t - clickStart) > 60000) return;
    const before = items.filter(({value:v})=>v[0] && v[2]<=t).map(({value:v})=>v[2]);
    const after = items.filter(({value:v})=>v[0] && v[1]>=t).map(({value:v})=>v[1]);
    const left = Math.max(t-900000,fromMs,...before);
    const right = Math.min(t+900000,toMs,...after);
    if (right-left>=60000) onGap?.(left,right);
    else onGap?.(t-60000,t+60000);
  });
  return inst;
}

// 5. Hardware Telemetry Line + Min/Max Band
export function renderMetricBandChart(elId, {
  buckets = [],
  name = '',
  unit = '%',
  color = null,
  warnLine = null,
  yMax = null,
  group = 'hw-telemetry',
} = {}) {
  const p = palette();
  const c = color?.startsWith('var(') ? getComputedStyle(document.documentElement).getPropertyValue(color.slice(4,-1)).trim() : color || p.devWin;
  const avgs = buckets.map(b => [b.bucket_ts, Number(b.avg ?? 0)]);
  const mins = buckets.map(b => [b.bucket_ts, Number(b.min ?? b.avg ?? 0)]);
  const spreads = buckets.map(b => [b.bucket_ts, Math.max(0, Number(b.max ?? b.avg ?? 0) - Number(b.min ?? b.avg ?? 0))]);

  return mountChart(elId, baseChartOption({
    grid: { top: 26, right: 20, bottom: 26, left: 48 },
    xAxis: { type: 'time', ...axisStyle() },
    tooltip: {...baseChartOption().tooltip, formatter:pts=>{
      const b = buckets[pts[0]?.dataIndex];
      return b ? `${fmtDateTime(b.bucket_ts)}<br>${name}　${fmtNumRaw(b.avg,1)}${unit}<br>范围　${fmtNumRaw(b.min,1)} – ${fmtNumRaw(b.max,1)}${unit}` : '';
    }},
    yAxis: { type: 'value', max: yMax, name: unit, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
    series: [
      { name: 'min', type: 'line', stack: 'band', symbol: 'none', lineStyle: { opacity: 0 }, areaStyle: { opacity: 0 }, silent: true, data: mins },
      { name: 'range', type: 'line', stack: 'band', symbol: 'none', lineStyle: { opacity: 0 }, areaStyle: { color: c, opacity: 0.12 }, silent: true, data: spreads },
      {
        name,
        type: 'line',
        showSymbol: avgs.length <= 30,
        symbol: 'circle',
        symbolSize: 5,
        lineStyle: { color: c, width: 1.5 },
        itemStyle: { color: c },
        data: avgs,
        markLine: warnLine != null ? {
          silent: true,
          symbol: 'none',
          lineStyle: { color: p.warn, type: 'dashed', width: 1 },
          label: { position: 'insideEndTop', color: p.warn, fontFamily: p.mono, fontSize: 10, formatter: `预警 ${warnLine}${unit}` },
          data: [{ yAxis: warnLine }],
        } : undefined,
      },
    ],
  }), { group });
}

// 6. Mirrored RX (up) / TX (down) Network Area Chart
export function renderMirroredNetChart(elId, { rx = [], tx = [], group = 'hw-telemetry' } = {}) {
  const p = palette();
  const rxPts = rx.map(b => [b.bucket_ts, +(Number(b.avg || 0) / 1e6).toFixed(3)]);
  const txPts = tx.map(b => [b.bucket_ts, -+(Number(b.avg || 0) / 1e6).toFixed(3)]);
  return mountChart(elId, baseChartOption({
    grid: { top: 38, right: 20, bottom: 26, left: 54 },
    legend: { type: 'scroll', top: 0, left: 80, right: 20, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 10, itemHeight: 6 },
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: {
      type: 'value',
      name: 'Mbps',
      nameGap: 10,
      nameTextStyle: { color: p.fg3, fontSize: 10 },
      ...axisStyle(),
      axisLabel: { ...axisStyle().axisLabel, formatter: v => `${Math.abs(v)}` },
    },
    series: [
      { name: '下行 RX', type: 'line', showSymbol: rxPts.length <= 30, symbol: 'circle', symbolSize: 4, lineStyle: { color: p.series[0], width: 1.25 }, areaStyle: { color: p.series[0], opacity: 0.14 }, data: rxPts },
      { name: '上行 TX', type: 'line', showSymbol: txPts.length <= 30, symbol: 'circle', symbolSize: 4, lineStyle: { color: p.series[1], width: 1.25 }, areaStyle: { color: p.series[1], opacity: 0.14 }, data: txPts },
    ],
  }), { group });
}

// 7. Mobile Battery Temp + Charging/Screen Step Bands
export function renderMobileStateChart(elId, { temp = [], charging = [], screen = [], group = 'hw-telemetry' } = {}) {
  const p = palette();
  return mountChart(elId, baseChartOption({
    grid: { top: 38, right: 36, bottom: 26, left: 46 },
    legend: { type: 'scroll', top: 0, left: 72, right: 24, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 10, itemHeight: 6 },
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: [
      { type: 'value', name: '°C', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
      { type: 'value', min: 0, max: 2.2, show: false },
    ],
    series: [
      { name: '电池温度', type: 'line', symbol: 'none', lineStyle: { color: p.loadAc, width: 1.5 }, data: temp.map(b => [b.bucket_ts, Number(b.avg ?? 0)]) },
      { name: '充电态', type: 'line', yAxisIndex: 1, step: 'end', symbol: 'none', lineStyle: { color: p.pass, width: 1 }, areaStyle: { color: p.pass, opacity: 0.12 }, data: charging.map(b => [b.bucket_ts, Number(b.avg || 0) > 0.5 ? 0.6 : 0]) },
      { name: '亮屏态', type: 'line', yAxisIndex: 1, step: 'end', symbol: 'none', lineStyle: { color: p.devPhone, width: 1 }, areaStyle: { color: p.devPhone, opacity: 0.10 }, data: screen.map(b => [b.bucket_ts, Number(b.avg || 0) > 0.5 ? 1.2 : 0]) },
    ],
  }), { group });
}

// 8. Mek-Net 4-Link Time Series
export function renderNetLinksSeriesChart(elId, seriesData = {}, metric = 'rtt') {
  const p = palette();
  const links = seriesData.links || [];
  const linkColors = p.series;
  const fieldMap = {
    rtt: { unit: 'ms', get: pt => pt.icmp_rtt_ms ?? pt.tcp_rtt_ms },
    jitter: { unit: 'ms', get: pt => pt.icmp_jitter_ms },
    loss: { unit: '%', get: pt => pt.loss_pct },
    throughput: { unit: 'Mbps', get: pt => (Number(pt.rx_mbps || 0) + Number(pt.tx_mbps || 0)) },
  };
  const fm = fieldMap[metric] || fieldMap.rtt;

  return mountChart(elId, baseChartOption({
    grid: { top: 38, right: 20, bottom: 42, left: 48 },
    legend: { type: 'scroll', top: 0, left: 74, right: 20, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 12, itemHeight: 4 },
    dataZoom: [{ type: 'inside' }, { type: 'slider', height: 16, bottom: 4, borderColor: p.rule2 }],
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: { type: 'value', name: fm.unit, nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
    series: links.map((l, idx) => ({
      name: l.short_name || l.link_id,
      type: 'line',
      symbol: 'none',
      connectNulls: false,
      lineStyle: { color: linkColors[idx % linkColors.length], width: 1.5 },
      itemStyle: { color: linkColors[idx % linkColors.length] },
      data: (l.points || []).map(pt => [Number(pt.ts) * 1000, fm.get(pt)]),
    })),
  }));
}

export function renderEnergySamplesChart(elId, samples = [], cutThreshold = 10) {
  const p = palette();
  const ok = (samples || []).filter(s => s.ok);
  const errs = (samples || []).filter(s => !s.ok);
  if (!ok.length) {
    document.getElementById(elId).innerHTML = '<div class="empty-line">暂无电表采样</div>';
    return;
  }
  return mountChart(elId, baseChartOption({
    grid: { top: 38, right: 48, bottom: 26, left: 46 },
    legend: { type: 'scroll', top: 0, left: 74, right: 74, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 10, itemHeight: 4 },
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: [
      { type: 'value', name: 'kW', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
      { type: 'value', name: 'kWh', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle(), splitLine: { show: false } },
    ],
    series: [
      {
        name: '平均功率',
        type: 'line',
        symbol: 'none',
        lineStyle: { color: p.loadAc, width: 1.5 },
        areaStyle: { color: p.loadAc, opacity: 0.08 },
        data: ok.map(s => [Number(s.ts) * 1000, s.power_rate_per_hour]),
      },
      {
        name: '剩余电量',
        type: 'line',
        yAxisIndex: 1,
        symbol: 'none',
        lineStyle: { color: p.live, width: 1.5 },
        data: ok.map(s => [Number(s.ts) * 1000, s.power]),
        markLine: {
          silent: true,
          symbol: 'none',
          lineStyle: { color: p.crit, type: 'solid', width: 1.25 },
          label: { position: 'insideEndTop', color: p.crit, fontFamily: p.mono, fontSize: 10, formatter: `${cutThreshold} kWh 断电红线` },
          data: [{ yAxis: cutThreshold }],
        },
        markPoint: errs.length ? {
          symbol: 'rect',
          symbolSize: 7,
          itemStyle: { color: p.crit },
          data: errs.slice(0, 12).map(e => ({ coord: [Number(e.ts) * 1000, 0], name: '采集异常' })),
        } : undefined,
      },
    ],
  }));
}

// 11. AC Synchronized 3-Temp & Power Charts (05.2 HOME AC)
export function renderAcTelemetryCharts(tempElId, powerElId, samples = [], avg24hW = null, readoutEl = null) {
  const p = palette();
  const list = (samples || []).filter(s => s.ok);
  if (!list.length) return;

  // Build OFF-segment shading markArea
  const offAreas = [];
  let offStart = null;
  for (const s of list) {
    const t = Number(s.ts) * 1000;
    if (!s.power_on) {
      if (offStart === null) offStart = t;
    } else if (offStart !== null) {
      offAreas.push([{ xAxis: offStart }, { xAxis: t }]);
      offStart = null;
    }
  }
  if (offStart !== null) offAreas.push([{ xAxis: offStart }, { xAxis: Number(list[list.length - 1].ts) * 1000 }]);

  mountChart(tempElId, baseChartOption({
    dataZoom:[{type:'inside',xAxisIndex:0}],
    grid: { top: 38, right: 20, bottom: 26, left: 46 },
    legend: { type: 'scroll', top: 0, left: 72, right: 20, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 12, itemHeight: 4 },
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: { type: 'value', name: '°C', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
    series: [
      {
        name: '室内温度',
        type: 'line',
        symbol: 'none',
        lineStyle: { color: p.tIndoor, width: 1.75 },
        data: list.map(s => [Number(s.ts) * 1000, s.indoor_temp]),
        markArea: offAreas.length ? { silent: true, itemStyle: { color: 'rgba(110,120,132,.07)' }, data: offAreas } : undefined,
      },
      {
        name: '设定温度',
        type: 'line',
        step: 'end',
        symbol: 'none',
        lineStyle: { color: p.tTarget, width: 1.25, type: 'dashed' },
        data: list.map(s => [Number(s.ts) * 1000, s.target_temp]),
      },
      {
        name: '室外温度',
        type: 'line',
        symbol: 'none',
        lineStyle: { color: p.tOutdoor, width: 1.5 },
        data: list.map(s => [Number(s.ts) * 1000, s.outdoor_temp]),
      },
    ],
  }), {
    group: 'ac-sync',
    readoutEl,
    formatReadout: tsVal => {
      // Find nearest sample
      const s = list.reduce((a,b)=>Math.abs(a.ts * 1000-tsVal)<Math.abs(b.ts * 1000-tsVal)?a:b);
      if (!s) return '';
      return `<span class="num">${fmtDateTime(s.ts * 1000)}</span> · 室内 <span class="num">${fmtNumRaw(s.indoor_temp, 1)}</span>°C · 设定 <span class="num">${fmtNumRaw(s.target_temp, 1)}</span>°C · 室外 <span class="num">${fmtNumRaw(s.outdoor_temp, 1)}</span>°C · 功率 <span class="num">${fmtNumRaw(s.realtime_power_w)}</span>W`;
    },
  });

  mountChart(powerElId, baseChartOption({
    grid: { top: 26, right: 20, bottom: 42, left: 46 },
    dataZoom: [{ type: 'inside' }, { type: 'slider', height: 16, bottom: 4, borderColor: p.rule2 }],
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: { type: 'value', name: 'W', nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
    series: [{
      name: '实时功率',
      type: 'line',
      symbol: 'none',
      lineStyle: { color: p.loadAc, width: 1.5 },
      areaStyle: { color: p.loadAc, opacity: 0.12 },
      data: list.map(s => [Number(s.ts) * 1000, s.realtime_power_w]),
      markLine: avg24hW != null ? {
        silent: true,
        symbol: 'none',
        lineStyle: { color: p.warn, type: 'dashed', width: 1 },
        label: { position: 'insideEndTop', color: p.warn, fontFamily: p.mono, fontSize: 10, formatter: `24h均 ${Math.round(avg24hW)}W` },
        data: [{ yAxis: avg24hW }],
      } : undefined,
    }],
  }), { group: 'ac-sync' });
}

// 12. AC Live Power Residual Micro Chart (Actual vs OLS Predicted + Residual Bars)
export function renderAcResidualChart(elId, samples = [], ols = {}) {
  const p = palette();
  const list = (samples || []).filter(s => s.ok && s.indoor_temp != null && s.outdoor_temp != null).slice(-90);
  if (!list.length) return null;

  const actuals = [];
  const preds = [];
  const residuals = [];
  for (const s of list) {
    const t = Number(s.ts) * 1000;
    const act = s.realtime_power_w;
    const dt = Number(s.indoor_temp) - Number(s.outdoor_temp);
    const pred = s.power_on ? steadyPower(ols,dt) : 0;
    const res = act - pred;
    actuals.push([t, Math.round(act)]);
    preds.push([t, Math.round(pred)]);
    residuals.push({ value: [t, Math.round(res)], itemStyle: { color: res >= 0 ? p.loadAc : p.shadow, opacity: 0.65 } });
  }

  return mountChart(elId, baseChartOption({
    grid: { top: 38, right: 52, bottom: 26, left: 48 },
    legend: { type: 'scroll', top: 0, left: 74, right: 80, pageTextStyle: {color:p.fg2}, pageIconColor: p.fg2, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 12, itemHeight: 4 },
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: [
      { type: 'value', name: 'W', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
      { type: 'value', name: 'ΔP(W)', nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle(), splitLine: { show: false } },
    ],
    series: [
      { name: '残差 ΔP', type: 'bar', yAxisIndex: 1, barMaxWidth: 6, data: residuals },
      { name: '实测功率', type: 'line', symbol: 'none', lineStyle: { color: p.live, width: 1.75 }, data: actuals },
      { name: '模型预测', type: 'line', symbol: 'none', lineStyle: { color: p.shadow, width: 1.5, type: 'dashed' }, data: preds },
    ],
  }));
}

// 13. Camera Battery Voltage & Charging Trend Chart
export function renderCameraBatteryChart(elId, points = []) {
  const p = palette();
  if (!points || !points.length) return null;

  const seriesData = points.map(pt => ({
    value: [pt.ts, pt.mv],
    charging: pt.charging,
  }));
  const mvs = points.map(pt => pt.mv);
  const minMv = Math.min(...mvs);
  const maxMv = Math.max(...mvs);
  const pad = Math.max(20, Math.round((maxMv - minMv) * 0.2));

  return mountChart(elId, baseChartOption({
    grid: { top: 28, right: 24, bottom: 26, left: 56 },
    xAxis: { type: 'time', ...axisStyle() },
    tooltip: {
      ...baseChartOption().tooltip,
      formatter: pts => {
        const d = pts[0]?.data;
        if (!d) return '';
        const [ts, mv] = d.value;
        const chg = d.charging === true ? 'USB 充电' : d.charging === false ? '电池供电' : '—';
        return `${fmtDateTime(ts)}<br>电压　<b>${mv} mV</b> (${(mv / 1000).toFixed(3)} V)<br>供电　${chg}`;
      },
    },
    yAxis: {
      type: 'value',
      min: Math.max(0, minMv - pad),
      max: maxMv + pad,
      name: 'mV',
      nameTextStyle: { color: p.fg3, fontSize: 10 },
      ...axisStyle(),
    },
    series: [{
      name: '电池电压',
      type: 'line',
      showSymbol: points.length <= 40,
      symbolSize: 5,
      smooth: 0.15,
      lineStyle: { color: p.live, width: 2 },
      itemStyle: { color: p.live },
      areaStyle: {
        color: {
          type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
          colorStops: [
            { offset: 0, color: 'rgba(95,212,196,0.28)' },
            { offset: 1, color: 'rgba(95,212,196,0.02)' },
          ],
        },
      },
      markLine: minMv !== maxMv ? {
        silent: true,
        symbol: 'none',
        lineStyle: { type: 'dashed', width: 1, opacity: 0.55 },
        label: { fontFamily: p.mono, fontSize: 10, position: 'insideEndTop' },
        data: [
          { yAxis: maxMv, lineStyle: { color: p.live }, label: { color: p.live, formatter: `最高 ${maxMv} mV` } },
          { yAxis: minMv, lineStyle: { color: p.warn }, label: { color: p.warn, formatter: `最低 ${minMv} mV` } },
        ],
      } : undefined,
      data: seriesData,
    }],
  }));
}

// 14. Multi-Router Resource Comparison Chart
export function renderRouterCompareChart(elId, {
  seriesList = [],
  unit = '%',
  yMax = null,
  warnLine = null,
  decimals = 1,
  group = 'router-res',
} = {}) {
  const el = document.getElementById(elId);
  if (!el) return null;
  const p = palette();
  const colors = [p.shadow, p.live, p.series[2], p.loadAc];
  const nonEmpty = (seriesList || []).filter(s => s.buckets && s.buckets.length);
  if (!nonEmpty.length) {
    el.innerHTML = '<div class="empty-line">等待路由器采集数据</div>';
    return null;
  }
  const maxPts = Math.max(...nonEmpty.map(s => s.buckets.length));
  return mountChart(elId, baseChartOption({
    grid: { top: 40, right: 16, bottom: 24, left: 46 },
    legend: { top: 2, right: 8, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 10, itemHeight: 4 },
    xAxis: { type: 'time', ...axisStyle() },
    tooltip: {
      ...baseChartOption().tooltip,
      formatter: pts => {
        if (!pts || !pts.length) return '';
        const ts = pts[0].value[0];
        const rows = pts.map(pt => `${pt.marker} ${esc(pt.seriesName)}　<b>${fmtNumRaw(pt.value[1], decimals)}${unit}</b>`).join('<br>');
        return `${fmtDateTime(ts)}<br>${rows}`;
      },
    },
    yAxis: { type: 'value', max: yMax, name: unit, nameGap: 10, nameTextStyle: { color: p.fg3, fontSize: 10 }, ...axisStyle() },
    series: seriesList.map((s, idx) => ({
      name: s.name,
      type: 'line',
      showSymbol: maxPts <= 30,
      symbol: 'circle',
      symbolSize: 5,
      smooth: 0.15,
      lineStyle: { color: colors[idx % colors.length], width: 1.75 },
      itemStyle: { color: colors[idx % colors.length] },
      data: (s.buckets || []).map(b => [b.bucket_ts, Number(b.avg ?? 0)]),
      markLine: idx === 0 && warnLine != null ? {
        silent: true,
        symbol: 'none',
        lineStyle: { color: p.warn, type: 'dashed', width: 1 },
        label: { position: 'insideEndTop', color: p.warn, fontFamily: p.mono, fontSize: 10, formatter: `${warnLine}${unit}` },
        data: [{ yAxis: warnLine }],
      } : undefined,
    })),
  }), { group });
}

// 15. Multi-Router Mirrored Traffic Chart (Mbps RX up / TX down)
export function renderRouterTrafficChart(elId, {
  routers = [],
  useTunnel = false,
  group = 'router-res',
} = {}) {
  const el = document.getElementById(elId);
  if (!el) return null;
  const p = palette();
  const rxColors = [p.shadow, p.live];
  const txColors = [p.loadAc, p.series[2]];
  const series = [];
  let maxPts = 0;

  routers.forEach((rt, idx) => {
    const rxB = (useTunnel ? rt.metrics?.tunnelRx : rt.metrics?.rx) || [];
    const txB = (useTunnel ? rt.metrics?.tunnelTx : rt.metrics?.tx) || [];
    maxPts = Math.max(maxPts, rxB.length, txB.length);
    series.push({
      name: `${rt.name} ↓RX`,
      type: 'line',
      symbol: 'circle',
      symbolSize: 5,
      lineStyle: { color: rxColors[idx % rxColors.length], width: 1.5 },
      itemStyle: { color: rxColors[idx % rxColors.length] },
      areaStyle: { color: rxColors[idx % rxColors.length], opacity: 0.10 },
      data: rxB.map(b => [b.bucket_ts, +(Number(b.avg || 0) / 1e6).toFixed(3)]),
    });
    series.push({
      name: `${rt.name} ↑TX`,
      type: 'line',
      symbol: 'circle',
      symbolSize: 5,
      lineStyle: { color: txColors[idx % txColors.length], width: 1.5, type: 'dashed' },
      itemStyle: { color: txColors[idx % txColors.length] },
      areaStyle: { color: txColors[idx % txColors.length], opacity: 0.08 },
      data: txB.map(b => [b.bucket_ts, -+(Number(b.avg || 0) / 1e6).toFixed(3)]),
    });
  });

  if (maxPts === 0) {
    el.innerHTML = '<div class="empty-line">等待流量采样</div>';
    return null;
  }
  const showSym = maxPts <= 30;
  series.forEach(s => { s.showSymbol = showSym; });

  return mountChart(elId, baseChartOption({
    grid: { top: 40, right: 16, bottom: 24, left: 52 },
    legend: { type: 'scroll', top: 2, left: 56, right: 16, textStyle: { color: p.fg3, fontSize: 11 }, itemWidth: 12, itemHeight: 4 },
    xAxis: { type: 'time', ...axisStyle() },
    yAxis: {
      type: 'value',
      name: 'Mbps',
      nameGap: 10,
      nameTextStyle: { color: p.fg3, fontSize: 10 },
      ...axisStyle(),
      axisLabel: { ...axisStyle().axisLabel, formatter: v => `${Math.abs(v)}` },
    },
    tooltip: {
      ...baseChartOption().tooltip,
      formatter: pts => {
        if (!pts || !pts.length) return '';
        const ts = pts[0].value[0];
        const rows = pts.map(pt => `${pt.marker} ${esc(pt.seriesName)}　<b>${fmtNumRaw(Math.abs(pt.value[1]), 2)} Mbps</b>`).join('<br>');
        return `${fmtDateTime(ts)}<br>${rows}`;
      },
    },
    series,
  }), { group });
}
