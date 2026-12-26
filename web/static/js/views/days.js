// Time review, visual moment preview, range labeling & activity insights

import { state, isMobileDevice, resolveApp, deviceById } from '../store.js';
import { fetchAssetObjectURL } from '../api.js';
import { resolveTimeRange } from '../util/time.js';
import { esc, fmtDurShort, fmtNumRaw, fmtClock, fmtClockSec, fmtDateTime } from '../util/format.js';
import { disposeAllCharts } from '../viz/echarts-theme.js';
import { panelHTML } from '../ui/panel.js';
import { renderSemicircleGauge, renderStackedBar } from '../viz/gauges.js';
import {
  renderMultiLaneTimelineChart, renderHourlyRhythmChart,
  renderDailyTrendChart, renderCategoriesBarChart,
} from '../viz/charts.js';
import { openMomentSlice, openAppInspector } from '../ui/drawer.js';
import { openBackfillModal } from '../ui/backfill.js';
import { openLightboxById } from '../ui/lightbox.js';

function nearestAssetAt(assets, ts) {
  let best = null;
  let bestDiff = Infinity;
  for (const a of (assets || [])) {
    const d = Math.abs(Number(a.captured_at || 0) - ts);
    if (d < bestDiff) { bestDiff = d; best = a; }
  }
  return { asset: best, diffMs: bestDiff };
}

function nearestAcAt(acSamples, ts) {
  let best = null;
  let bestDiff = Infinity;
  for (const s of (acSamples || [])) {
    if (!s.ok) continue;
    const d = Math.abs(Number(s.ts || 0) * 1000 - ts);
    if (d < bestDiff && d <= 15 * 60 * 1000) { bestDiff = d; best = s; }
  }
  return best;
}

export function renderDaysView(root, ctx) {
  disposeAllCharts();
  const { from, to } = resolveTimeRange(state.timePreset, state.dateISO, state.customFrom, state.customTo);
  const focus = state.insights?.focus || {};
  const topApps = (state.insights?.top_apps || []).slice(0, 20);
  const maxMs = topApps[0]?.duration_ms || 1;
  const sessions = (state.sessions || []).slice().reverse();
  const blocks = state.blocks || [];
  const assets = state.assets || [];
  const acSamples = state.acDetail?.ac_samples || state.energyOverview?.ac_samples || [];
  const addSession = () => openBackfillModal(Math.max(from, to - 3600000), to);
  let brushMode = true;

  // Sticky timeline controls bar
  const ctrlBar = `
    <div class="sticky-subbar span-12">
      <div class="subbar-group num">
        <label class="ctrl-inline">合并间隔
          <input type="range" id="tl-merge-gap" min="0" max="600" step="15" value="${state.mergeGapSec}" />
          <span id="tl-merge-val">${state.mergeGapSec}s</span>
        </label>
        <label class="ctrl-inline">最短块
          <input type="range" id="tl-min-dur" min="1" max="300" step="5" value="${state.minDurSec}" />
          <span id="tl-min-val">${state.minDurSec}s</span>
        </label>
        <label class="ctrl-check">
          <input type="checkbox" id="tl-only-active" ${state.onlyActive ? 'checked' : ''} />
          <span>仅活跃段</span>
        </label>
        ${state.timelineFilterApp ? `<button type="button" class="badge badge-shadow" id="tl-clear-app">应用筛选: ${esc(state.timelineFilterApp)} ✕</button>` : ''}
      </div>
      <div class="subbar-group">
        <button type="button" class="btn-outline btn-xs" id="tl-add-label">+ 补录</button>
        <button type="button" class="btn-outline btn-xs" id="tl-reload">应用参数</button>
      </div>
    </div>
  `;

  // Hero: Multi-Lane Timeline + Visual Moment Preview
  const heroTl = panelHTML({
    title: '时间轨', iconName: 'days',
    span: 12,
    actions: `
      <span class="num muted">${blocks.length} 活动块 · ${sessions.length} 会话</span>
      <span class="seg-group tl-mode-seg" role="group" aria-label="时间轴拖拽模式">
        <button type="button" class="btn-xs" id="tl-brush-btn" aria-pressed="true" title="左键直接拖拽划定范围添加标签（平时按住 Shift+拖拽也可框选）">框选打标</button>
        <button type="button" class="btn-xs" id="tl-pan-btn" aria-pressed="false" title="左键拖拽平移时间轴（在框选模式下也可用右键/中键/Alt+拖拽或底部滑块平移）">拖动平移</button>
      </span>
      <button type="button" class="btn-outline btn-xs" id="tl-fit-btn">聚焦活跃</button>
      <button type="button" class="btn-outline btn-xs" id="tl-reset-btn">全跨度</button>
    `,
    body: `
      <div class="tl-studio-grid">
        <div class="tl-track-col">
          <div class="chart-readout-bar num" id="tl-readout">${fmtDateTime(from)} – ${fmtDateTime(to)} · 左键拖拽划定范围打标 · 滚轮缩放 · 右键/中键/底部滑块平移</div>
          <div id="days-timeline-chart" class="chart-box" style="height:290px;position:relative"></div>
        </div>
        <aside class="tl-preview-box" id="tl-preview-box" aria-label="时刻视觉预览">
          <div class="tl-preview-head">
            <span>视觉预览</span>
            <button type="button" class="btn-link btn-xs" id="tl-preview-inspect" hidden>检视此刻</button>
          </div>
          <button type="button" class="tl-preview-frame" id="tl-preview-frame" title="点击查看大图">
            <span class="muted num">移动光标至时间轴预览快照</span>
          </button>
          <div class="tl-preview-meta num" id="tl-preview-meta">
            <div class="muted">悬停时间轴可还原当时桌面/手机状态、空调温度与最近截屏。</div>
          </div>
        </aside>
      </div>
    `,
  });

  // Row 2: 24h Rhythm + 7d Trend (span 8) | Focus Quality Gauge & Longest Streak (span 4)
  const cardRhythm = panelHTML({
    title: '活动趋势',
    span: 8,
    body: `
      <div class="chart-readout-bar num" id="rhythm-readout">分时活跃</div>
      <div id="days-hourly-chart" class="chart-box" style="height:220px"></div>
      <div class="sub-divider"></div>
      <div id="days-7d-chart" class="chart-box" style="height:185px"></div>
    `,
  });

  const cardFocusQual = panelHTML({
    title: '专注质量',
    span: 4,
    body: `
      ${renderSemicircleGauge({
        value: focus.deep_focus_pct ?? 0,
        max: 100,
        unit: '%',
        label: '深度专注占比',
        rating: (focus.deep_focus_pct ?? 0) >= 55 ? '高度沉浸' : (focus.deep_focus_pct ?? 0) >= 35 ? '平稳工作' : '碎片较多',
        warnAt: 30,
        goodAt: 55,
      })}
      <div style="margin:12px 0">
        ${renderStackedBar([
          { label: '深度专注', value: focus.deep_focus_ms || 0, color: 'var(--v-live)', display: fmtDurShort(focus.deep_focus_ms || 0) },
          { label: '常规桌面', value: Math.max(0, (focus.desktop_active_ms || 0) - (focus.deep_focus_ms || 0)), color: 'var(--dev-win)', display: fmtDurShort(Math.max(0, (focus.desktop_active_ms || 0) - (focus.deep_focus_ms || 0))) },
          { label: '手机活跃', value: focus.mobile_active_ms || 0, color: 'var(--dev-phone)', display: fmtDurShort(focus.mobile_active_ms || 0) },
          { label: '会议影音', value: focus.meeting_ms || 0, color: 'var(--series-3)', display: fmtDurShort(focus.meeting_ms || 0) },
        ], { height: 12 })}
      </div>
      <div class="kv-list num">
        <div><span class="muted">首/末活跃</span><span>${focus.first_active_at ? fmtClock(focus.first_active_at) : '—'} – ${focus.last_active_at ? fmtClock(focus.last_active_at) : '—'}</span></div>
        <div><span class="muted">上下文切换</span><span>${focus.context_switches ?? 0} 次 (${focus.switches_per_hour ?? 0}/h)</span></div>
        <div><span class="muted">手机拿起</span><span>${state.pickupsTotal ?? 0} 次</span></div>
        <div><span class="muted">双端重叠</span><span>${fmtDurShort(focus.overlap_ms)}</span></div>
        <div><span class="muted">闲置</span><span>${fmtDurShort(focus.idle_ms)}</span></div>
        <div><span class="muted">最长连续</span><span>${focus.longest_streak ? `${esc(focus.longest_streak.app_label)} · ${fmtDurShort(focus.longest_streak.duration_ms)}` : '—'}</span></div>
      </div>
    `,
  });

  // Row 3: Categories (span 5) | Top 20 Apps (span 7)
  const cardCats = panelHTML({
    title: '活动分类',
    span: 5,
    body: `<div id="days-cat-chart" class="chart-box" style="height:290px"></div>`,
  });

  const cardTop20 = panelHTML({
    title: '应用排行',
    span: 7,
    body: topApps.length ? `
      <div class="table-scroll" style="max-height:300px">
        <table class="data-table compact">
          <thead><tr><th>#</th><th>应用</th><th>分类</th><th>设备</th><th class="right">时长</th><th class="right">占比</th></tr></thead>
          <tbody>
            ${topApps.map((a, idx) => `
              <tr class="clickable-row" data-inspect-app="${esc(a.process_name)}" data-inspect-dev="${esc(a.device_id || '')}">
                <td class="num muted">${String(idx + 1).padStart(2, '0')}</td>
                <td>
                  <div class="app-cell">
                    ${a.icon_data_url ? `<img class="app-ico" src="${esc(a.icon_data_url)}" alt="" />` : '<span class="app-ico-dot"></span>'}
                    <button class="ellipsis">${esc(a.app_label || a.process_name)}</button>
                  </div>
                </td>
                <td class="muted">${esc(a.category_label || a.category || '—')}</td>
                <td class="num muted">${a.os === 'android' ? 'Android' : 'Win'}</td>
                <td class="right num">${fmtDurShort(a.duration_ms)}</td>
                <td class="right num" style="width:105px">
                  <div class="bar-num-cell">
                    <span class="inline-bar"><i style="width:${((a.duration_ms / maxMs) * 100).toFixed(0)}%"></i></span>
                    <span>${fmtNumRaw(a.share_pct, 1)}%</span>
                  </div>
                </td>
              </tr>
            `).join('')}
          </tbody>
        </table>
      </div>
    ` : `<div class="empty-line num">暂无应用排行数据</div>`,
  });

  // Row 4: Focus & Backfill Sessions (span 12)
  const cardSessions = panelHTML({
    title: '生活标签',
    span: 12,
    actions: `
      <button type="button" class="btn-outline btn-xs" id="days-focus-btn">${state.activeSession ? '■ 停止专注' : '▶ 开始专注'}</button>
      <button type="button" class="btn-primary btn-xs" id="days-backfill-btn">+ 手动补录时段</button>
    `,
    body: sessions.length ? `
      <div class="table-scroll" style="max-height:280px">
        <table class="data-table compact">
          <thead><tr><th>起止时间</th><th>活动名称</th><th>分类/项目</th><th>标签</th><th>来源</th><th class="right">时长</th><th class="right">操作</th></tr></thead>
          <tbody>
            ${sessions.map((s, idx) => `
              <tr>
                <td class="num">${fmtClock(s.start_at)} – ${s.end_at ? fmtClock(s.end_at) : '进行中'}</td>
                <td><strong>${esc(s.title)}</strong></td>
                <td class="muted">${esc(s.project || '—')}</td>
                <td>${(s.tags || []).map(t => `<span class="chip-tag">${esc(t)}</span>`).join('')}</td>
                <td class="num muted">${esc(s.source || '—')}</td>
                <td class="right num">${s.end_at ? fmtDurShort(s.end_at - s.start_at) : 'LIVE'}</td>
                <td class="right"><button type="button" class="btn-link btn-xs edit-sess-btn" data-sess-idx="${idx}">编辑</button></td>
              </tr>
            `).join('')}
          </tbody>
        </table>
      </div>
    ` : `<div class="empty-line num">暂无会话</div>`,
  });

  // Row 5: L3 Raw Insights JSON
  const cardRaw = panelHTML({
    title: '洞察数据',
    span: 12,
    collapsible: true,
    collapsed: !state.debugL3,
    body: `<pre class="raw-pre">${esc(JSON.stringify(state.insights || {}, null, 2))}</pre>`,
  });

  root.innerHTML = `<div class="grid-12">${ctrlBar}${heroTl}${cardRhythm}${cardFocusQual}${cardCats}${cardTop20}${cardSessions}${cardRaw}</div>`;

  const previewFrame = document.getElementById('tl-preview-frame');
  const previewMeta = document.getElementById('tl-preview-meta');
  const previewInspect = document.getElementById('tl-preview-inspect');
  let hoverTs = null;
  let lastPreviewAssetId = '';

  async function updateVisualPreview(ts) {
    if (!previewFrame || !previewMeta || !Number.isFinite(ts)) return;
    hoverTs = ts;
    if (previewInspect) {
      previewInspect.hidden = false;
      previewInspect.onclick = () => openMomentSlice(ts);
    }
    const pcBlk = blocks.find(b => !isMobileDevice(b.device_id) && ts >= b.start_at && ts <= b.end_at) || null;
    const mobBlk = blocks.find(b => isMobileDevice(b.device_id) && ts >= b.start_at && ts <= b.end_at) || null;
    const sess = (state.sessions || []).find(s => ts >= s.start_at && ts <= (s.end_at || Date.now())) || null;
    const ac = nearestAcAt(acSamples, ts);

    const pcText = pcBlk
      ? (pcBlk.in_meeting ? `影音/会议 · ${resolveApp(pcBlk.process_name, pcBlk.device_id, pcBlk.sample_title).label}`
        : pcBlk.is_idle ? '开机闲置'
          : resolveApp(pcBlk.process_name, pcBlk.device_id, pcBlk.sample_title).label)
      : '无桌面记录';
    const mobText = mobBlk
      ? (mobBlk.is_idle ? '息屏待机' : resolveApp(mobBlk.process_name, mobBlk.device_id, mobBlk.sample_title).label)
      : '无手机记录';
    const acText = ac
      ? (ac.power_on ? `${ac.mode_name || '制热'} ${fmtNumRaw(ac.indoor_temp, 1)}° · ${fmtNumRaw(ac.realtime_power_w)}W` : `关闭 · 室内 ${fmtNumRaw(ac.indoor_temp, 1)}°`)
      : '—';
    const ctxLine = (pcBlk || mobBlk)?.sample_title || (pcBlk || mobBlk)?.document || (pcBlk || mobBlk)?.domain || '';

    previewMeta.innerHTML = `
      <div class="tl-prev-ts"><strong>${fmtClockSec(ts)}</strong>${sess ? `<span class="chip-tag">${esc(sess.title)}</span>` : ''}</div>
      <div class="tl-prev-kv"><span class="muted">桌面</span><span class="ellipsis">${esc(pcText)}</span></div>
      <div class="tl-prev-kv"><span class="muted">手机</span><span class="ellipsis">${esc(mobText)}</span></div>
      <div class="tl-prev-kv"><span class="muted">空调</span><span class="ellipsis">${esc(acText)}</span></div>
      ${ctxLine ? `<div class="tl-prev-sub muted ellipsis" title="${esc(ctxLine)}">${esc(ctxLine)}</div>` : ''}
    `;

    const { asset, diffMs } = nearestAssetAt(assets, ts);
    if (!asset) {
      lastPreviewAssetId = '';
      previewFrame.dataset.assetId = '';
      previewFrame.innerHTML = '<span class="muted num">该时段暂无快照</span>';
      previewFrame.onclick = null;
      return;
    }
    previewFrame.onclick = () => openLightboxById(asset.id);
    if (lastPreviewAssetId === asset.id) return;
    lastPreviewAssetId = asset.id;
    previewFrame.dataset.assetId = asset.id;
    const url = await fetchAssetObjectURL(asset.id, true);
    if (url && previewFrame.dataset.assetId === asset.id) {
      const devName = deviceById(asset.device_id)?.name || asset.device_id || '';
      const gapStr = diffMs < 60000 ? `${Math.round(diffMs / 1000)}s` : `${Math.round(diffMs / 60000)}m`;
      previewFrame.innerHTML = `
        <img src="${url}" alt="快照预览 ${fmtClock(asset.captured_at)}" />
        <span class="tl-prev-cap">${fmtClockSec(asset.captured_at)} · ${esc(devName)} · Δ${gapStr}</span>
      `;
    }
  }

  // Render Charts
  const tlChart = renderMultiLaneTimelineChart('days-timeline-chart', {
    blocks,
    sessions: state.sessions || [],
    acSamples,
    fromMs: from,
    toMs: to,
    brushMode,
    readoutEl: document.getElementById('tl-readout'),
    onHoverTime: ts => updateVisualPreview(ts),
    onSelectRange: (s, e) => openBackfillModal(s, e),
    onGap: (start, end) => openBackfillModal(start, end),
    onBlockClick: (meta, ts) => {
      if (meta.kind === 'block') openMomentSlice(ts ?? meta.data.start_at);
      else if (meta.kind === 'session') openBackfillModal(meta.data.start_at, meta.data.end_at || Date.now(), meta.data);
      else if (meta.kind === 'ac') openMomentSlice(ts ?? meta.data.start_at);
    },
  });

  // Initialize visual preview to latest snapshot or latest activity in window
  const initTs = assets[0]?.captured_at || blocks[blocks.length - 1]?.end_at || hoverTs;
  if (initTs) updateVisualPreview(initTs);

  renderHourlyRhythmChart('days-hourly-chart', state.insights?.hourly || [], document.getElementById('rhythm-readout'));
  if (!renderDailyTrendChart('days-7d-chart', state.insights?.daily_trend || [])) root.querySelector('#days-7d-chart').hidden = true;
  if (!renderCategoriesBarChart('days-cat-chart', state.insights?.categories || [])) {
    root.querySelector('#days-cat-chart').innerHTML = '<div class="empty-line">暂无活动分类</div>';
  }

  const brushBtn = document.getElementById('tl-brush-btn');
  const panBtn = document.getElementById('tl-pan-btn');
  const setTlMode = isBrush => {
    brushMode = Boolean(isBrush);
    brushBtn?.setAttribute('aria-pressed', String(brushMode));
    panBtn?.setAttribute('aria-pressed', String(!brushMode));
    tlChart?.setBrushMode?.(brushMode);
  };
  brushBtn?.addEventListener('click', () => setTlMode(true));
  panBtn?.addEventListener('click', () => setTlMode(false));
  document.getElementById('tl-fit-btn')?.addEventListener('click', () => {
    if (!tlChart) return;
    let minT = Infinity, maxT = -Infinity;
    for (const b of blocks) {
      if (b.start_at < minT) minT = b.start_at;
      if (b.end_at > maxT) maxT = b.end_at;
    }
    if (minT < maxT && isFinite(minT)) {
      const pad = Math.max(5 * 60000, (maxT - minT) * 0.04);
      tlChart.zoomToRange?.(Math.max(from, minT - pad), Math.min(to, maxT + pad));
    }
  });
  document.getElementById('tl-reset-btn')?.addEventListener('click', () => tlChart?.resetZoom?.());

  // Wire controls
  const mg = document.getElementById('tl-merge-gap');
  const md = document.getElementById('tl-min-dur');
  mg?.addEventListener('input', () => {
    state.mergeGapSec = Number(mg.value);
    document.getElementById('tl-merge-val').textContent = `${state.mergeGapSec}s`;
  });
  md?.addEventListener('input', () => {
    state.minDurSec = Number(md.value);
    document.getElementById('tl-min-val').textContent = `${state.minDurSec}s`;
  });
  document.getElementById('tl-only-active')?.addEventListener('change', e => {
    state.onlyActive = e.target.checked;
    renderDaysView(root, ctx);
  });
  document.getElementById('tl-clear-app')?.addEventListener('click', () => {
    state.timelineFilterApp = '';
    renderDaysView(root, ctx);
  });
  document.getElementById('tl-reload')?.addEventListener('click', () => ctx.reloadTimeline?.());
  document.getElementById('tl-add-label')?.addEventListener('click', addSession);
  document.getElementById('days-backfill-btn')?.addEventListener('click', addSession);
  document.getElementById('days-focus-btn')?.addEventListener('click', () => ctx.toggleFocusSession?.());

  root.querySelectorAll('.edit-sess-btn').forEach(btn => {
    btn.onclick = () => {
      const s = sessions[Number(btn.dataset.sessIdx)];
      if (s) openBackfillModal(s.start_at, s.end_at || Date.now(), s);
    };
  });
  root.querySelectorAll('[data-inspect-app]').forEach(row => {
    row.onclick = () => openAppInspector(row.dataset.inspectApp, row.dataset.inspectDev);
  });
}
