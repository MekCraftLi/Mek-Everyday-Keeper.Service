// Graphite Ledger · Right-Side Inspector Drawer (data-open, M4 tabs, Moment Slice & Entity Lens)

import { dateISOFromMs } from '../util/time.js';
import { state, resolveApp } from '../store.js';
import { fetchAssetObjectURL } from '../api.js';
import { esc, fmtDateTime, fmtClock, fmtDurShort, fmtNumRaw, renderStatusBadge } from '../util/format.js';
import { navigate } from '../router.js';
import { openLightboxById } from './lightbox.js';
import { openBackfillModal } from './backfill.js';

let activeTab = 'overview';

function setOpen(el, on) {
  if (!el) return;
  el.setAttribute('data-open', on ? 'true' : 'false');
  el.setAttribute('aria-hidden', on ? 'false' : 'true');
}

export function openDrawer(spec) {
  state.drawerStack.push(spec);
  state.drawerOpen = true;
  activeTab = 'overview';
  renderDrawer();
  document.getElementById('tab-overview').focus({preventScroll:true});
}

export function closeDrawer() {
  state.drawerOpen = false;
  state.drawerStack = [];
  setOpen(document.getElementById('inspector-drawer'), false);
}

export function popDrawer() {
  if (state.drawerStack.length > 1) {
    state.drawerStack.pop();
    activeTab = 'overview';
    renderDrawer();
  } else {
    closeDrawer();
  }
}

export function openMomentSlice(tsMs, fromSpine = false) {
  const win5m = 5 * 60 * 1000;
  const sessions = (fromSpine ? state.sessions24h : state.sessions).filter(s=>s.start_at<=tsMs && (s.end_at || Date.now())>=tsMs);
  const blocks = (fromSpine ? state.spineBlocks : state.blocks).filter(b => b.start_at <= tsMs + 60000 && b.end_at >= tsMs - 60000);
  const assets = (state.assets || []).filter(a => Math.abs(Number(a.captured_at) - tsMs) <= win5m).slice(0, 6);
  const dayISO = dateISOFromMs(tsMs);
  const journals = (state.journal || []).filter(j => dateISOFromMs(j.occurred_at) === dayISO);

  const acList = fromSpine ? state.spineSamples : state.acDetail?.ac_samples || state.energyOverview?.ac_samples || [];
  let nearestAc = null, bestAcDiff = Infinity;
  for (const s of acList) {
    const diff = Math.abs(Number(s.ts) * 1000 - tsMs);
    if (diff < bestAcDiff && diff <= 15 * 60 * 1000) { bestAcDiff = diff; nearestAc = s; }
  }

  const meterList = state.energyOverview?.samples || [];
  let nearestMeter = null, bestMDiff = Infinity;
  for (const s of meterList) {
    const diff = Math.abs(Number(s.ts) * 1000 - tsMs);
    if (diff < bestMDiff && diff <= 45 * 60 * 1000) { bestMDiff = diff; nearestMeter = s; }
  }

  const overviewHTML = `
    <div class="drawer-section">
      ${sessions.map(s=>`<div class="drawer-kv"><strong>${esc(s.title)}</strong><span class="num">${fmtClock(s.start_at)} – ${s.end_at ? fmtClock(s.end_at) : '进行中'}</span></div>`).join('')}
      <div class="drawer-sec-title">窗口活动块</div>
      ${blocks.length
        ? blocks.map(b => {
            const app = resolveApp(b.process_name, b.device_id, b.sample_title);
            return `<div class="drawer-kv"><span>${esc(app.label)} <span class="muted">(${esc(b.device_id)})</span></span><span class="num">${fmtClock(b.start_at)}–${fmtClock(b.end_at)}</span></div>
                    <div class="muted" style="font-size:12px;margin-bottom:6px">${esc((b.sample_title || '').slice(0, 80))}</div>`;
          }).join('')
        : `<div class="muted num">该时刻无窗口采样</div>`}
    </div>
    <div class="drawer-section">
      <div class="drawer-sec-title">室内环境与空调</div>
      ${nearestAc
        ? `<div class="drawer-kv"><span>工况 / 设定</span><span class="num">${nearestAc.power_on ? esc(nearestAc.mode_name) : '关闭'} · ${fmtNumRaw(nearestAc.target_temp, 1)}°C</span></div>
           <div class="drawer-kv"><span>室内 / 室外</span><span class="num">${fmtNumRaw(nearestAc.indoor_temp, 1)}°C / ${fmtNumRaw(nearestAc.outdoor_temp, 1)}°C</span></div>
           <div class="drawer-kv"><span>实时功率</span><span class="num">${fmtNumRaw(nearestAc.realtime_power_w)} W</span></div>`
        : `<div class="muted num">该时刻无空调采样</div>`}
    </div>
    <div class="drawer-section">
      <div class="drawer-sec-title">家庭电表</div>
      ${nearestMeter
        ? `<div class="drawer-kv"><span>余额 / 余量</span><span class="num">¥${fmtNumRaw(nearestMeter.balance, 2)} · ${fmtNumRaw(nearestMeter.power, 2)} kWh</span></div>
           <div class="drawer-kv"><span>时段速率</span><span class="num">${fmtNumRaw(nearestMeter.power_rate_per_hour, 2)} kW</span></div>`
        : `<div class="muted num">该时刻无电表采样</div>`}
    </div>
    <div class="drawer-section">
      <div class="drawer-sec-title">±5 分钟快照 (${assets.length})</div>
      ${assets.length
        ? `<div class="drawer-thumbs">${assets.map(a => `<button type="button" class="drawer-thumb-btn" data-asset-id="${esc(a.id)}"><img data-lazy-thumb="${esc(a.id)}" alt="" /><span class="num">${fmtClock(a.captured_at)}</span></button>`).join('')}</div>`
        : `<div class="muted num">该时刻附近无快照</div>`}
    </div>
  `;

  const relationsHTML = `
    <div class="drawer-section">
      <div class="drawer-sec-title">当日日记 (${journals.length})</div>
      ${journals.map(j => `<div class="drawer-rel-item"><strong>${esc(j.title || '无标题')}</strong><div class="muted num">${fmtClock(j.occurred_at)}</div></div>`).join('') || `<div class="muted num">当日暂无日记条目</div>`}
    </div>
    <div class="drawer-section">
      <div class="drawer-sec-title">快捷联动</div>
      <div class="drawer-action-row">
        <button type="button" class="btn btn-xs" id="slice-go-days">在时间轨中查看</button>
        <button type="button" class="btn btn-xs" id="slice-backfill">以此刻补录标签</button>
      </div>
    </div>
  `;

  openDrawer({
    kind: '时刻剖面',
    title: fmtDateTime(tsMs),
    overviewHTML,
    relationsHTML,
    rawObj: { ts_ms: tsMs, blocks, sessions, nearest_ac: nearestAc, nearest_meter: nearestMeter, nearby_assets: assets.map(a => a.id) },
    afterRender: root => {
      root.querySelectorAll('[data-lazy-thumb]').forEach(async img => {
        const url = await fetchAssetObjectURL(img.dataset.lazyThumb, true);
        if (url) img.src = url;
      });
      root.querySelectorAll('.drawer-thumb-btn').forEach(btn => {
        btn.onclick = () => openLightboxById(btn.dataset.assetId);
      });
      root.querySelector('#slice-go-days')?.addEventListener('click', () => { state.dateISO = dayISO; state.timePreset = 'today'; closeDrawer(); navigate('days'); });
      root.querySelector('#slice-backfill')?.addEventListener('click', () => openBackfillModal(tsMs - 30 * 60 * 1000, tsMs));
    },
  });
}

export function openDeviceInspector(dev) {
  if (!dev) return;
  const routerRows = dev.os === 'openwrt' ? `
        <div class="drawer-kv"><span>内存</span><span class="num">${dev.mem_pct != null ? `${fmtNumRaw(dev.mem_pct, 1)}%` : '—'}</span></div>
        <div class="drawer-kv"><span>温度</span><span class="num">${dev.temp_c != null ? `${fmtNumRaw(dev.temp_c, 1)}°C` : '—'}</span></div>
        <div class="drawer-kv"><span>1m 负载</span><span class="num">${dev.load1 != null ? fmtNumRaw(dev.load1, 2) : '—'}</span></div>
        <div class="drawer-kv"><span>闪存占用</span><span class="num">${dev.disk_pct != null ? `${fmtNumRaw(dev.disk_pct, 1)}%` : '—'}</span></div>` : '';
  const connRow = dev.os === 'openwrt'
    ? `<div class="drawer-kv"><span>链路模式</span><span class="num">${dev.collecting ? 'LAN / IPIP 直连' : '离线'}</span></div>`
    : `<div class="drawer-kv"><span>Tailscale</span><span class="num">${dev.tailscale_online ? `${esc(dev.tailscale_mode)} · ${esc(dev.tailscale_ip)}` : '离线'}</span></div>`;
  openDrawer({
    kind: '设备透镜',
    title: dev.name || dev.id,
    overviewHTML: `
      <div class="drawer-section">
        <div class="drawer-kv"><span>状态</span>${renderStatusBadge(dev.activity_state || 'offline')}</div>
        <div class="drawer-kv"><span>系统 / ID</span><span class="num">${esc(dev.os)} · ${esc(dev.id)}</span></div>
        <div class="drawer-kv"><span>摘要</span><span>${esc(dev.activity_summary || '—')}</span></div>
        <div class="drawer-kv"><span>采集</span><span class="num">${dev.collecting ? '采集中' : '未采集'}</span></div>
        <div class="drawer-kv"><span>CPU</span><span class="num">${dev.cpu_pct != null ? `${fmtNumRaw(dev.cpu_pct, 1)}%` : '—'}</span></div>${routerRows}
        <div class="drawer-kv"><span>最近进程</span><span class="num">${esc(dev.last_process || '—')}</span></div>
        <div class="drawer-kv"><span>最近窗口</span><span>${esc(dev.last_title || '—')}</span></div>
        ${connRow}
      </div>
    `,
    relationsHTML: `
      <div class="drawer-section">
        <div class="drawer-action-row">
          <button type="button" class="btn btn-xs" id="dev-go-tel">查看该设备遥测</button>
          <button type="button" class="btn btn-xs" id="dev-go-days">时间轨筛选该设备</button>
        </div>
      </div>
    `,
    rawObj: dev,
    afterRender: root => {
      root.querySelector('#dev-go-tel')?.addEventListener('click', () => { state.deviceId = dev.id; closeDrawer(); navigate('machines/telemetry'); });
      root.querySelector('#dev-go-days')?.addEventListener('click', () => { state.deviceId = dev.id; closeDrawer(); navigate('days'); });
    },
  });
}

export function openAppInspector(processName, deviceId = '') {
  const info = resolveApp(processName, deviceId);
  const matching = (state.blocks || []).filter(b => String(b.process_name || '').toLowerCase() === String(processName || '').toLowerCase());
  const totalMs = matching.reduce((a, b) => a + Number(b.duration_ms || 0), 0);
  const refs = (state.journal || []).filter(j => String(j.body_md || '').includes(`keeper://app/${processName}`));

  openDrawer({
    kind: '应用透镜',
    title: info.label || processName,
    overviewHTML: `
      <div class="drawer-section">
        <div class="drawer-kv"><span>进程键</span><span class="num">${esc(processName)}</span></div>
        <div class="drawer-kv"><span>时间窗片段</span><span class="num">${matching.length} 段 · ${fmtDurShort(totalMs)}</span></div>
        <div class="drawer-kv"><span>引用 URI</span><span class="num">keeper://app/${esc(processName)}</span></div>
      </div>
      <div class="drawer-section">
        <div class="drawer-sec-title">最近活动时段</div>
        ${matching.slice(-8).reverse().map(b => `<div class="drawer-kv"><span class="num">${fmtClock(b.start_at)}–${fmtClock(b.end_at)}</span><span class="num">${fmtDurShort(b.duration_ms)}</span></div>`).join('') || '<div class="muted num">暂无记录</div>'}
      </div>
    `,
    relationsHTML: `
      <div class="drawer-section">
        <div class="drawer-sec-title">引用此应用的日记 (${refs.length})</div>
        ${refs.map(j => `<div class="drawer-rel-item">${esc(j.title || '无标题')}</div>`).join('') || '<div class="muted num">暂无日记引用</div>'}
      </div>
      <div class="drawer-section">
        <button type="button" class="btn btn-xs" id="app-filter-tl">在时间轨中仅看此应用</button>
      </div>
    `,
    rawObj: { process_name: processName, label: info.label, block_count: matching.length, total_ms: totalMs },
    afterRender: root => {
      root.querySelector('#app-filter-tl')?.addEventListener('click', () => { state.timelineFilterApp = processName; closeDrawer(); navigate('days'); });
    },
  });
}

function renderDrawer() {
  const el = document.getElementById('inspector-drawer');
  if (!el) return;
  const spec = state.drawerStack[state.drawerStack.length - 1];
  if (!spec) { setOpen(el, false); return; }
  setOpen(el, true);

  const kindEl = document.getElementById('drawer-kind');
  const titleEl = document.getElementById('drawer-title');
  const backBtn = document.getElementById('drawer-back');
  const depthEl = document.getElementById('drawer-depth');

  if (kindEl) kindEl.textContent = spec.kind || '检视';
  if (titleEl) titleEl.textContent = spec.title || '';
  if (backBtn) backBtn.disabled = state.drawerStack.length <= 1;
  if (depthEl) depthEl.textContent = state.drawerStack.length > 1 ? `第 ${state.drawerStack.length} 层` : '';

  const pOv = document.getElementById('tabpanel-overview');
  const pRel = document.getElementById('tabpanel-relations');
  const pRaw = document.getElementById('tabpanel-raw');

  if (pOv) pOv.innerHTML = spec.overviewHTML || '';
  if (pRel) pRel.innerHTML = spec.relationsHTML || '';
  if (pRaw) pRaw.innerHTML = `<div class="voice-raw raw-block"><pre class="json-view"><code>${esc(JSON.stringify(spec.rawObj ?? {}, null, 2))}</code></pre></div>`;

  const syncTabs = () => {
    el.querySelectorAll('[data-drawer-tab]').forEach(btn => {
      const sel = btn.dataset.drawerTab === activeTab;
      btn.setAttribute('aria-selected', sel ? 'true' : 'false');
      btn.tabIndex = sel ? 0 : -1;
    });
    if (pOv) pOv.hidden = activeTab !== 'overview';
    if (pRel) pRel.hidden = activeTab !== 'relations';
    if (pRaw) pRaw.hidden = activeTab !== 'raw';
  };
  syncTabs();

  const tabs = [...el.querySelectorAll('[data-drawer-tab]')];
  tabs.forEach((btn,i) => {
    btn.onkeydown = e => {
      const target = {ArrowLeft:(i+tabs.length-1)%tabs.length, ArrowRight:(i+1)%tabs.length, Home:0, End:tabs.length-1}[e.key];
      if (target == null) return;
      e.preventDefault();
      tabs[target].click();
      tabs[target].focus();
    };
    btn.onclick = () => {
      activeTab = btn.dataset.drawerTab;
      syncTabs();
    };
  });

  if (pOv) spec.afterRender?.(pOv);
  if (pRel) spec.afterRender?.(pRel);
}

export function initDrawer() {
  document.getElementById('drawer-close')?.addEventListener('click', closeDrawer);
  document.getElementById('drawer-close-foot')?.addEventListener('click', closeDrawer);
  document.getElementById('drawer-back')?.addEventListener('click', popDrawer);
}
