
import { state, subscribe } from './store.js';
import {
  fetchStatus, fetchDevices, fetchAppEntities, fetchInsights, fetchTimeline,
  fetchSessions, fetchAssets, fetchJournal, fetchMetric,
  fetchNetOverview, fetchNetSeries, fetchNetBenchmarks, fetchNetEvents, fetchNetDiagnostics,
  fetchRoutersOverview, fetchFleetOverview, fetchFleetManifest, fetchFleetAudit,
  fetchEnergyOverview, fetchAcDetail, fetchAcModel, fetchCameraOverview,
  startSession, stopSession, triggerMeterSample, triggerAcSample, triggerCameraCapture, testFeishuNotify, downloadAuthCsv,
} from './api.js';
import { initRouter, navigate } from './router.js';
import { resolveTimeRange, tzOffsetMin, shiftISO, todayISO, metricStepForRange } from './util/time.js';
import { esc, fmtDurShort, fmtClockHMS, fmtClockSec } from './util/format.js';
import { disposeAllCharts, resizeAllCharts } from './viz/echarts-theme.js';
import { renderSpineBand } from './viz/spine.js';
import { initTokenGate, openTokenGate } from './ui/gate.js';
import { initDock, toggleDock } from './ui/dock.js';
import { initDrawer, closeDrawer, openMomentSlice, openDrawer } from './ui/drawer.js';
import { initPalette, openPalette, closePalette } from './ui/palette.js';
import { initLightbox, closeLightbox } from './ui/lightbox.js';
import { initBackfillModal, openBackfillModal, closeBackfillModal } from './ui/backfill.js';
import { toast } from './ui/toast.js';

import { renderNowView } from './views/now.js';
import { renderDaysView } from './views/days.js';
import { renderMemoryView, queueJournalInsert } from './views/memory.js';
import { renderMachinesView } from './views/machines.js';
import { renderHomeEnergyView } from './views/home-energy.js';
import { renderHomeAcView } from './views/home-ac.js';
import { renderHomeLabView } from './views/home-lab.js';
import { renderHomeCameraView } from './views/home-camera.js';

let focusTicker = null;
let pollTimer = null;
let timelineAbort = null;

function applyTheme(theme) {
  state.theme = theme === 'paper' ? 'paper' : 'graphite';
  localStorage.setItem('keeper_theme', state.theme);
  document.documentElement.dataset.theme = state.theme === 'paper' ? 'paper' : 'graphite';
  document.querySelector('meta[name=theme-color]').content = getComputedStyle(document.documentElement).getPropertyValue('--bg-page').trim();
  renderCurrentView();
  renderSpineBand(ts => openMomentSlice(ts, true));
}

function applyDebugL3(on) {
  state.debugL3 = Boolean(on);
  localStorage.setItem('keeper_debug_l3', state.debugL3 ? '1' : '0');
  document.documentElement.dataset.debugL3 = state.debugL3 ? 'on' : 'off';
  const btn = document.getElementById('btn-toggle-l3');
  if (btn) btn.setAttribute('aria-checked', state.debugL3 ? 'true' : 'false');
  document.querySelectorAll('details.l3-collapsible').forEach(d => {
    d.open = state.debugL3;
  });
}

function updateFocusUI() {
  const active = state.activeSession;
  clearInterval(focusTicker);
  const timer = document.getElementById('rail-focus-time');
  const input = document.getElementById('rail-focus-input');
  input.disabled = !!active;
  if (active) input.value = active.title || '专注';
  document.getElementById('focus-label').textContent = active ? '专注中' : '开始专注';
  document.getElementById('rail-focus-toggle').textContent = active ? '停止专注' : '开始';
  const tick = () => { timer.textContent = active ? fmtClockHMS(Date.now() - active.start_at) : ''; };
  tick();
  if (active) focusTicker = setInterval(tick, 1000);
}

let focusBusy = false;
async function toggleFocusSession(customTitle = '') {
  if (focusBusy) return;
  focusBusy = true;
  document.getElementById('focus-box').hidePopover?.();
  try {
    if (!state.activeSession) {
      const inp = document.getElementById('rail-focus-input');
      const title = customTitle || inp?.value?.trim() || '专注会话';
      const res = await startSession({ title, source: 'web' });
      state.activeSession = res.session || { title, start_at: Date.now() };
      toast(`开始专注：${title}`, 'live');
    } else {
      const dur = fmtDurShort(Date.now() - Number(state.activeSession.start_at || Date.now()));
      await stopSession();
      state.activeSession = null;
      const inp = document.getElementById('rail-focus-input');
      if (inp) inp.value = '';
      toast(`专注已保存 (${dur})`, 'pass');
    }
    updateFocusUI();
    await loadCoreData();
  } catch (err) {
    toast(`专注操作失败: ${err.message}`, 'crit');
  } finally {
    focusBusy = false;
  }
}

function renderShellChrome() {
  document.querySelectorAll('#nav-rail a').forEach(el => {
    if (el.dataset.route === state.route) el.setAttribute('aria-current','page');
    else el.removeAttribute('aria-current');
  });
  const title = document.querySelector('#nav-rail a[aria-current]').textContent.trim();
  document.getElementById('tb-title').textContent = title;
  const subSlot = document.getElementById('subnav-slot');
  subSlot.hidden = !['home','machines'].includes(state.route);
  subSlot.querySelectorAll('a').forEach(el => {
    el.hidden = !el.dataset.route.startsWith(state.route+'/');
    if (el.dataset.route === state.route+'/'+state.subRoute) el.setAttribute('aria-current','page');
    else el.removeAttribute('aria-current');
  });
  const section = subSlot.querySelector('[aria-current]')?.textContent;
  document.title = [section,title,'Everyday Keeper'].filter(Boolean).join(' · ');

  document.querySelectorAll('#time-ctrl [data-range]').forEach(btn => {
    btn.setAttribute('aria-pressed', btn.dataset.range === state.timePreset && (state.timePreset !== 'today' || state.dateISO === todayISO()) ? 'true' : 'false');
  });
  const dp = document.getElementById('time-date-input');
  if (dp && dp.value !== state.dateISO) dp.value = state.dateISO;

  // Device lens selector
  const lensEl = document.getElementById('device-lens-select');
  if (lensEl) {
    const opts = [
      `<option value="">全部设备</option>`,
      ...(state.devices || []).map(d => `<option value="${esc(d.id)}" ${state.deviceId === d.id ? 'selected' : ''}>${esc(d.name || d.id)}</option>`),
    ];
    lensEl.innerHTML = opts.join('');
    lensEl.value = state.deviceId || '';
  }

  document.getElementById('ledger-ver').textContent = state.status?.version || '';
  document.getElementById('ledger-uptime').textContent = state.status ? '已运行 ' + fmtDurShort(state.status.uptime_sec*1000) : '';
  document.querySelector('.controls').hidden = state.route === 'home' || (state.route === 'machines' && ['services','net','storage','env','apps'].includes(state.subRoute));
  document.getElementById('time-date-input').max = todayISO();
  document.getElementById('time-next-day').disabled = state.dateISO >= todayISO();
}

const viewCtx = {
  toggleFocusSession,
  openBackfill: (s, e, ex) => openBackfillModal(s, e, ex),
  reloadTimeline: () => loadTimelineOnly(),
  reloadAssets: () => loadAssetsOnly(),
  reloadJournal: () => loadJournalOnly(),
  reloadNetSeries: r => loadNetSeriesOnly(r),
  reloadAppEntities: () => loadAppEntitiesOnly(),
  reloadFleet: () => loadCoreData(),
  refresh: () => loadCoreData(),
  reloadEnergy: () => loadEnergyDomain(),
  reloadAcDetail: r => loadAcDetailOnly(r),
  reloadAcModel: () => loadAcModelOnly(),
  reloadCamera: date => loadCameraOnly(date),
};

function renderCurrentView() {
  renderShellChrome();
  const root = document.getElementById('view-root');
  if (!root) return;
  root.dataset.view = state.route;
  root.dataset.section = state.subRoute;
  disposeAllCharts();

  if (state.route === 'now') renderNowView(root, viewCtx);
  else if (state.route === 'days') renderDaysView(root, viewCtx);
  else if (state.route === 'memory') renderMemoryView(root, viewCtx);
  else if (state.route === 'machines') renderMachinesView(root, viewCtx);
  else if (state.route === 'home') {
    if (state.subRoute === 'energy') renderHomeEnergyView(root, viewCtx);
    else if (state.subRoute === 'ac') renderHomeAcView(root, viewCtx);
    else if (state.subRoute === 'camera') renderHomeCameraView(root, viewCtx);
    else renderHomeLabView(root, viewCtx);
  }
  if (state.debugL3) root.querySelectorAll('details.l3-collapsible').forEach(el => { el.open = true; });
  requestAnimationFrame(resizeAllCharts);
}

// Data Loading Functions
async function loadAppEntitiesOnly() {
  try {
    const res = await fetchAppEntities();
    state.appEntities = res.entities || [];
    state.appEntitiesLoaded = true;
    state.appIcons.clear();
    state.appLabels.clear();
    for (const ent of state.appEntities) {
      const k = String(ent.external_key || '').toLowerCase();
      if (!k) continue;
      const dp = `${ent.device_id || ''}:${k}`;
      if (ent.data_json?.icon_data_url) {
        state.appIcons.set(dp, ent.data_json.icon_data_url);
        if (!state.appIcons.has(k)) state.appIcons.set(k, ent.data_json.icon_data_url);
      }
      if (ent.data_json?.app_label) {
        state.appLabels.set(dp, ent.data_json.app_label);
        if (!state.appLabels.has(k)) state.appLabels.set(k, ent.data_json.app_label);
      }
    }
    if (state.route === 'machines' && state.subRoute === 'apps') renderCurrentView();
  } catch (err) {
    toast(`应用词典载入失败: ${err.message}`, 'warn');
  }
}

function loadTimelineOnly() {
  return loadCoreData();
}

function loadAssetsOnly() { return loadCoreData(); }
function loadJournalOnly() { return loadCoreData(); }
function loadAcModelOnly() { return loadCoreData(); }
function loadEnergyDomain() { return loadCoreData(); }
function loadAcDetailOnly(range) {
  if (range) state.acRange = range;
  return loadCoreData();
}
async function loadCameraOnly(date) {
  if (date) state.cameraDateISO = date;
  try {
    state.cameraOverview = await fetchCameraOverview(state.cameraDateISO);
    if (state.route === 'home' && state.subRoute === 'camera') renderCurrentView();
  } catch (err) {
    toast(`相机数据载入失败: ${err.message}`, 'warn');
  }
}
function loadNetSeriesOnly(range) {
  state.netSeriesRange = range;
  return loadCoreData();
}

let syncId = 0;
let appLoad;
function canRefresh() {
  return !document.hidden && state.token && !state.gateOpen && !state.drawerOpen &&
    !document.querySelector('.overlay[data-open=true], #jrn-body, details[open], #focus-box:popover-open, #view-root :focus, #view-root [data-zoomed], #view-root [data-editing]') &&
    !state.simBusy;
}

async function loadCoreData(background = false) {
  if (!state.token) return openTokenGate();
  const id = ++syncId;
  const note = document.getElementById('sync-note');
  const refresh = document.getElementById('btn-refresh');
  refresh.setAttribute('aria-busy','true');
  const { route, subRoute, deviceId, timePreset, dateISO } = state;
  const { from, to, energyRange, acRange } = resolveTimeRange(timePreset,dateISO);
  const now = Date.now();
  const from24 = now - 86400000;
  const is24 = timePreset === '24h';
  const missed = [];
  const next = {};
  const requests = [];
  function read(key, label, request, pick = data => data) {
    requests.push(request.then(data => { next[key] = pick(data); }).catch(e => {
      if (e.name !== 'AbortError') missed.push(label);
    }));
  }
  try {
    const [st, dev] = await Promise.all([fetchStatus(), fetchDevices()]);
    if (id !== syncId) return;
    const devices = dev.devices || [];
    if (deviceId && !devices.some(d => d.id === deviceId)) {
      state.deviceId = '';
      localStorage.removeItem('keeper_device_id');
      return loadCoreData();
    }
    if (!appLoad && !state.appEntitiesLoaded) {
      appLoad = loadAppEntitiesOnly().finally(() => { appLoad = null; });
    }
    timelineAbort?.abort();
    timelineAbort = new AbortController();
    const timeline = (a,b,mergeGap=60,minDur=1) =>
      fetchTimeline({ from:a,to:b,mergeGap,minDur,deviceId,signal:timelineAbort.signal });
    const common = is24 && state.mergeGapSec === 60 && state.minDurSec === 1;
    read('spineBlocks','时间脊线',timeline(from24,now),r=>r.blocks || []);
    if (!common) read('blocks','活动',timeline(from,to,state.mergeGapSec,state.minDurSec),r=>r.blocks || []);
    read('sessions24h','睡眠',fetchSessions({from:from24,to:now}),r=>r.sessions || []);
    if (!is24) read('sessions','会话',fetchSessions({from,to}),r=>r.sessions || []);
    read('summary','洞察',fetchInsights({from,to,days:7,tzOffset:tzOffsetMin(to),deviceId}));
    const windowStart = state.memoryScope === '30d' ? to - 30*86400000 : from;
    const assetLimit = route === 'days' ? 800 : 300;
    read('assets','快照',fetchAssets({from:windowStart,to,limit:assetLimit,kind:state.assetKind,deviceId}),
      r=>(r.assets || []).slice().sort((a,b)=>b.captured_at-a.captured_at));
    read('journal','日记',fetchJournal({from:windowStart,to}),r=>r.entries || []);
    // The energy API uses rolling ranges, including for a previously selected calendar day.
    const age = now - from;
    const history = age > 7 * 86400000 ? '30d' : age > 86400000 + 1000 ? '7d' : acRange;
    const acWindow = route === 'home' ? (subRoute === 'ac' ? state.acRange : '24h') : history;
    const energyWindow = route === 'home' ? state.energyRange : (history === '6h' ? energyRange : history);
    read('energyOverview','电表',fetchEnergyOverview(energyWindow));
    read('acDetail','空调',fetchAcDetail(acWindow));
    if (acWindow !== '24h' && energyWindow !== '24h') {
      read('spineSamples','室温',fetchAcDetail('24h'),r=>r.ac_samples || []);
    }
    const revision = state.simRevision;
    const lab = route === 'home' && subRoute === 'lab';
    if (lab && state.acSimParams && !state.simBusy) {
      read('acModelBaseline','原策略',fetchAcModel());
    }
    if ((route === 'home' || route === 'now') && (!lab || !state.simBusy)) {
      read('acModel','热力学',fetchAcModel(lab ? state.acSimParams || {} : {}));
    }
    if (route === 'home' && subRoute === 'camera') {
      read('cameraOverview', '相机', fetchCameraOverview(state.cameraDateISO));
    }
    if (route === 'machines' || route === 'now') {
      read('netOverview','网络',fetchNetOverview());
      read('fleetOverview','全网规范',fetchFleetOverview());
    }
    if (route === 'machines') {
      read('routersOverview', '路由器', fetchRoutersOverview());
    }
    if (route === 'machines' && subRoute === 'env') {
      read('fleetManifest', '规范手册', fetchFleetManifest());
      read('fleetAudit', '审计日志', fetchFleetAudit(50), r => r.events || []);
    }
    if (route === 'machines' && subRoute === 'net') {
      read('netSeries','链路',fetchNetSeries(state.netSeriesRange));
      read('netBenchmarks','压测',fetchNetBenchmarks(30));
      read('netEvents','事件',fetchNetEvents(50));
      read('netDiagnostics','诊断',fetchNetDiagnostics());
    }
    if (route === 'machines' && (subRoute === 'devices' || subRoute === 'telemetry')) {
      const step = metricStepForRange(from,to);
      const selected = devices.filter(d => !deviceId || d.id === deviceId);
      const routerDevs = selected.filter(d => d.os === 'openwrt');
      next.routerMetrics = {};
      for (const rd of routerDevs) {
        const rm = {};
        next.routerMetrics[rd.id] = rm;
        for (const [key, metric] of [
          ['cpu', 'cpu.usage_pct'],
          ['mem', 'mem.usage_pct'],
          ['temp', 'thermal.temp_c'],
          ['load1', 'cpu.load1'],
          ['disk', 'disk.usage_pct'],
          ['rx', 'net.rx_bps'],
          ['tx', 'net.tx_bps'],
          ['tunnelRx', 'net.tunnel_rx_bps'],
          ['tunnelTx', 'net.tunnel_tx_bps'],
        ]) {
          rm[key] = [];
          requests.push(fetchMetric({ metric, from, to, step, deviceId: rd.id })
            .then(data => { rm[key] = data.buckets || []; })
            .catch(() => missed.push('路由器指标')));
        }
      }
      if (subRoute === 'telemetry') {
        const pc = selected.find(d => ['windows', 'linux', 'darwin'].includes(d.os));
        const phone = selected.find(d => d.os === 'android');
        next.metrics = {};
        for (const [key,metric,device] of [
          ['cpu','cpu.usage_pct',pc], ['mem','mem.usage_pct',pc], ['rx','net.rx_bps',pc], ['tx','net.tx_bps',pc],
          ['batLvl','battery.level_pct',phone], ['batTemp','battery.temp_c',phone], ['batChg','battery.charging',phone],
          ['screenOn','screen.on',phone], ['mobRx','net.rx_bps',phone], ['mobTx','net.tx_bps',phone],
        ]) {
          next.metrics[key] = [];
          if (device) requests.push(fetchMetric({metric,from,to,step,deviceId:device.id})
            .then(data=>{ next.metrics[key] = data.buckets || []; }).catch(()=>missed.push('指标')));
        }
      }
    }
    await Promise.all(requests);
    if (id !== syncId || (background && !canRefresh())) return;
    if (lab && (revision !== state.simRevision || state.simBusy)) {
      delete next.acModel;
      delete next.acModelBaseline;
    }
    if (next.acModel && (!state.acSimParams || !lab)) {
      state.acModelBaseline = next.acModel;
    }
    if (common) next.blocks = next.spineBlocks || [];
    if (is24) next.sessions = next.sessions24h || [];
    if (acWindow === '24h' || energyWindow === '24h') {
      next.spineSamples = (acWindow === '24h' ? next.acDetail : next.energyOverview)?.ac_samples || [];
    }
    if (next.summary) {
      next.insights = next.summary.insights;
      next.pickupsTotal = next.summary.pickups_total;
      next.ambientEnergy = next.summary.ambient_energy;
      delete next.summary;
    }
    Object.assign(state,next,{ status:st, devices });
    if (next.sessions24h) state.activeSession = state.sessions24h.find(s=>!s.end_at) || null;
    updateFocusUI();
    note.hidden = !missed.length;
    note.textContent = missed.length ? `${[...new Set(missed)].join('、')} 未更新，部分读数可能过期。` : '';
    renderSpineBand(ts=>openMomentSlice(ts,true));
    renderCurrentView();
  } catch (err) {
    if (id !== syncId || state.gateOpen) return;
    note.hidden = false;
    note.textContent = '同步失败，请检查连接后刷新。';
    if (!state.status) document.getElementById('view-root').textContent = '';
    console.error(err);
  } finally {
    if (id === syncId) refresh.setAttribute('aria-busy','false');
  }
}

function buildCommands() {
  return [
    { group: '工作区跳转', label: '此刻 · 活动与睡眠', shortcut: '⌘1', run: () => navigate('now') },
    { group: '工作区跳转', label: '日子 · 时间轨与专注', shortcut: '⌘2', run: () => navigate('days') },
    { group: '工作区跳转', label: '记忆 · 快照墙与日记', shortcut: '⌘3', run: () => navigate('memory') },
    { group: '工作区跳转', label: '机器 · 设备与节点规范', shortcut: '⌘4', run: () => navigate('machines/devices') },
    { group: '工作区跳转', label: '机器 · 多节点服务编排', run: () => navigate('machines/services') },
    { group: '工作区跳转', label: '机器 · 硬件遥测曲线', run: () => navigate('machines/telemetry') },
    { group: '工作区跳转', label: '机器 · Mek-Net 与 .mek 域名同步', run: () => navigate('machines/net') },
    { group: '工作区跳转', label: '机器 · 三层公共存储网关', run: () => navigate('machines/storage') },
    { group: '工作区跳转', label: '机器 · 跨机项目/工具链与 MANIFEST', run: () => navigate('machines/env') },
    { group: '工作区跳转', label: '机器 · 应用元数据词典', run: () => navigate('machines/apps') },
    { group: '工作区跳转', label: '屋子 · 电表与能耗', run: () => navigate('home/energy') },
    { group: '工作区跳转', label: '屋子 · 空调与协议属性', run: () => navigate('home/ac') },
    { group: '工作区跳转', label: '屋子 · 热力学与控温策略', shortcut: '⌘5', run: () => navigate('home/lab') },
    { group: '工作区跳转', label: '屋子 · 定时相机与红外控制', run: () => navigate('home/camera') },

    { group: '快捷动作', label: state.activeSession ? '停止当前专注计时' : '开始专注计时', shortcut: 'F', run: () => toggleFocusSession() },
    { group: '快捷动作', label: '手动补录时间段标签 (睡觉/吃饭/会议)', run: () => openBackfillModal(Date.now() - 3600000, Date.now()) },
    { group: '快捷动作', label: '立即手动采样家庭电表', run: async () => { await triggerMeterSample(); toast('电表采样完成', 'pass'); loadEnergyDomain(); } },
    { group: '快捷动作', label: '立即手动采样美的空调', run: async () => { await triggerAcSample(); toast('空调采样完成', 'pass'); loadEnergyDomain(); } },
    { group: '快捷动作', label: '立即抓拍室内相机', run: async () => { await triggerCameraCapture(); toast('相机抓拍完成', 'pass'); loadCameraOnly(); } },
    { group: '快捷动作', label: '发送飞书测试告警通知', run: async () => { await testFeishuNotify(); toast('测试推送已发送', 'pass'); } },
    { group: '快捷动作', label: '复制空调热力学调试 JSON', run: () => { navigator.clipboard?.writeText(JSON.stringify(state.acModel || {}, null, 2)); toast('已复制 AC 调试 JSON', 'pass'); } },
    { group: '快捷动作', label: '导出电表历史 CSV', run: () => downloadAuthCsv('/api/v1/energy/export.csv', 'meter.csv') },
    { group: '快捷动作', label: '导出空调采样 CSV', run: () => downloadAuthCsv('/api/v1/energy/ac/export.csv', 'ac.csv') },

    { group: '界面与调试', label: '切换主题：明暗模式', run: () => applyTheme(state.theme === 'paper' ? 'graphite' : 'paper') },
    { group: '界面与调试', label: state.debugL3 ? '收起全部详情' : '展开全部详情', shortcut: 'R', run: () => applyDebugL3(!state.debugL3) },
    { group: '界面与调试', label: '查看接口日志', shortcut: '`', run: () => toggleDock() },
    { group: '界面与调试', label: '更换或清除 Bearer 令牌', run: () => openTokenGate() },
  ];
}

function initGlobalShortcuts() {
  window.addEventListener('keydown', e => {
    if (state.gateOpen || e.defaultPrevented || document.querySelector('#lightbox-modal[data-open=true]')) return;
    if (document.querySelector('#backfill-modal[data-open=true]')) {
      if (e.key === 'Escape') closeBackfillModal();
      return;
    }
    const inInput = e.target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName);

    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      state.paletteOpen ? closePalette() : openPalette();
      return;
    }
    if (e.metaKey || e.ctrlKey) {
      const map = { '1': 'now', '2': 'days', '3': 'memory', '4': 'machines/devices', '5': 'home/lab' };
      if (map[e.key]) {
        e.preventDefault();
        navigate(map[e.key]);
        return;
      }
    }
    if (e.key === 'Escape') {
      if (state.paletteOpen) closePalette();
      else if (state.drawerOpen) closeDrawer();
      else if (state.simOpen) document.getElementById('lab-close')?.click();
      else if (state.dockOpen) toggleDock(false);
      return;
    }
    if (state.paletteOpen || state.drawerOpen || inInput || e.ctrlKey || e.metaKey || e.altKey || e.isComposing) return;

    if (e.key === '`') {
      e.preventDefault();
      toggleDock();
    } else if (e.key.toLowerCase() === 'r') {
      e.preventDefault();
      applyDebugL3(!state.debugL3);
      toast(state.debugL3 ? '已展开全部详情' : '已收起全部详情', 'info');
    } else if (e.key.toLowerCase() === 't') {
      const order = ['today', '24h', '7d', '30d'];
      state.timePreset = order[(order.indexOf(state.timePreset) + 1) % order.length];
      state.dateISO = todayISO();
      localStorage.setItem('keeper_time_preset', state.timePreset);
      loadCoreData();
    } else if (e.key.toLowerCase() === 'd') {
      const ids = ['', ...(state.devices || []).map(d => d.id)];
      state.deviceId = ids[(ids.indexOf(state.deviceId) + 1) % ids.length];
      localStorage.setItem('keeper_device_id', state.deviceId);
      loadCoreData();
    } else if (e.key.toLowerCase() === 'f') {
      toggleFocusSession();
    } else if (e.key.toLowerCase() === 'n') {
      state.timePreset = 'today';
      state.dateISO = todayISO();
      loadCoreData();
    }
  });
}

function initControls() {
  document.querySelector('.skip').onclick = event => {
    event.preventDefault();
    document.getElementById('workspace-main').focus();
  };
  document.getElementById('btn-spine-expand').onclick = () => {
    state.timePreset = '24h';
    state.dateISO = todayISO();
    localStorage.setItem('keeper_time_preset', '24h');
    navigate('days');
  };
  const clock = document.getElementById('wall-time');
  const tick = () => { clock.textContent = fmtClockSec(Date.now()); };
  tick();
  setInterval(tick,1000);
  document.getElementById('sys-status').onclick = () => openDrawer({
    kind: '服务', title:'服务状态', rawObj:state.status,
    overviewHTML: `<div class="drawer-kv"><span>版本</span>${esc(state.status?.version)}</div>` +
      Object.entries(state.status?.counts || {}).map(([k,v])=>`<div class="drawer-kv"><span>${esc(k)}</span>${esc(v)}</div>`).join(''),
    relationsHTML: `<pre class="raw-pre">${esc(JSON.stringify(state.ambientEnergy,null,2))}</pre>`,
  });
  document.getElementById('rail-focus-input').onkeydown = e => {
    if (e.key === 'Enter') toggleFocusSession();
  };
  // Rail focus timer & quick backfill
  document.getElementById('rail-focus-toggle')?.addEventListener('click', () => toggleFocusSession());
  document.getElementById('rail-backfill-quick')?.addEventListener('click', () => { document.getElementById('focus-box').hidePopover?.(); openBackfillModal(Date.now() - 3600000, Date.now()); });

  // Rail L3 debug toggle & token button
  document.getElementById('btn-toggle-l3')?.addEventListener('click', () => applyDebugL3(!state.debugL3));
  document.getElementById('btn-rail-token')?.addEventListener('click', () => openTokenGate());

  // Titlebar controls
  document.querySelectorAll('#time-ctrl [data-range]').forEach(btn => {
    btn.addEventListener('click', () => {
      state.timePreset = btn.dataset.range;
      state.dateISO = todayISO();
      localStorage.setItem('keeper_time_preset', state.timePreset);
      loadCoreData();
    });
  });
  document.getElementById('time-prev-day')?.addEventListener('click', () => {
    state.timePreset = 'today';
    state.dateISO = shiftISO(state.dateISO, -1);
    loadCoreData();
  });
  document.getElementById('time-next-day')?.addEventListener('click', () => {
    state.timePreset = 'today';
    state.dateISO = shiftISO(state.dateISO, 1);
    loadCoreData();
  });
  document.getElementById('time-date-input')?.addEventListener('change', e => {
    state.timePreset = 'today';
    state.dateISO = e.target.value || todayISO();
    loadCoreData();
  });
  document.getElementById('device-lens-select')?.addEventListener('change', e => {
    state.deviceId = e.target.value;
    localStorage.setItem('keeper_device_id', state.deviceId);
    loadCoreData();
  });
  document.getElementById('btn-theme')?.addEventListener('click', () => {
    applyTheme(state.theme === 'paper' ? 'graphite' : 'paper');
  });
  document.getElementById('btn-refresh').onclick = () => loadCoreData();
}

function startPolling() {
  if (pollTimer) clearInterval(pollTimer);
  pollTimer = setInterval(() => {
    if (canRefresh()) loadCoreData(true);
  }, 30000);
  document.addEventListener('visibilitychange', () => {
    if (canRefresh()) loadCoreData(true);
  });
}

function bootstrap() {
  document.documentElement.dataset.theme = state.theme;
  applyDebugL3(state.debugL3);
  updateFocusUI();

  initTokenGate(() => loadCoreData());
  initDock();
  initDrawer();
  initPalette(buildCommands);
  initLightbox({
    onSaved: () => loadAssetsOnly(),
    onInsertJournal: asset => {
      queueJournalInsert(`![快照](keeper://asset/${asset.id})`);
      navigate('memory');
    },
  });
  initBackfillModal(() => loadCoreData());
  initControls();
  initGlobalShortcuts();

  subscribe('route', () => {
    closeDrawer();
    closeLightbox();
    closeBackfillModal();
    state.simOpen = false;
    window.scrollTo(0, 0);
    renderShellChrome();
    if (state.token) {
      if (state.status) renderCurrentView();
      loadCoreData();
    }
  });
  subscribe('auth-401', msg => openTokenGate(msg));

  initRouter();
  if (!state.token) openTokenGate();
  startPolling();
}

bootstrap();
