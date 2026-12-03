const state = {
  token: localStorage.getItem('keeper_token') || '',
  deviceId: localStorage.getItem('keeper_device_id') || '',
  devices: [],
  deviceStats: new Map(),
  cpuBuckets: [],
  batLvlBuckets: [],
  blocks: [],
  sessions: [],
  assets: [],
  appIcons: new Map(),
  appLabels: new Map(),
  appDevice: new Map(),
  imgUrlCache: new Map(),
  viewStartMs: 0,
  viewEndMs: 0,
  fullStartMs: 0,
  fullEndMs: 0,
  activeSession: null,
  lbIndex: -1,
  refreshTimer: null,
  dragStartRatio: null,
  pendingBackfill: null,
};

const PALETTE = [
  '#38bdf8', '#22c55e', '#a855f7', '#f59e0b', '#ec4899',
  '#14b8a6', '#6366f1', '#f97316', '#84cc16', '#06b6d4',
];

function colorFor(key) {
  let h = 2166136261;
  const s = String(key || 'unknown').toLowerCase();
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return PALETTE[Math.abs(h) % PALETTE.length];
}

function esc(s) {
  return String(s ?? '').replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
}

function fmtDur(ms) {
  if (!ms || ms < 0) return '0s';
  const s = Math.round(ms / 1000);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = s % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${sec}s`;
  return `${sec}s`;
}

function fmtClock(ms) {
  const d = new Date(ms);
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function fmtShortClock(ms) {
  const d = new Date(ms);
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

function fmtRelativeTime(ms) {
  if (!ms) return '未上报';
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000));
  if (diffSec < 60) return `${diffSec} 秒前`;
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`;
  return new Date(ms).toLocaleDateString();
}

function deviceById(id) {
  return state.devices.find(d => d.id === id) || null;
}

function deviceBadgeHTML(deviceId, compact = false) {
  const dev = deviceById(deviceId);
  const os = dev ? dev.os : (String(deviceId || '').startsWith('android') ? 'android' : 'windows');
  const icon = os === 'android' ? '📱' : '💻';
  const label = dev ? dev.name : (deviceId || '未知设备');
  const cls = os === 'android' ? 'android' : 'win';
  if (compact) {
    return `<span class="dev-badge ${cls}" title="${esc(label)} (${esc(os)})">${icon}</span>`;
  }
  return `<span class="dev-badge ${cls}">${icon} ${esc(label)}</span>`;
}

function resolveAppDisplay(processName, deviceId, fallbackTitle) {
  const p = String(processName || 'unknown');
  const keySpecific = `${deviceId || ''}:${p.toLowerCase()}`;
  const label =
    state.appLabels.get(keySpecific) ||
    state.appLabels.get(p.toLowerCase()) ||
    (p.includes('.') && !p.endsWith('.exe') && fallbackTitle ? fallbackTitle : p);
  return { label, raw: p };
}

function appIconHTML(processName, deviceId) {
  const p = String(processName || '').toLowerCase();
  const url = state.appIcons.get(`${deviceId || ''}:${p}`) || state.appIcons.get(p);
  if (!url) return `<span style="color:${colorFor(processName)}">●</span>`;
  return `<img class="app-icon" src="${url}" alt="" />`;
}

function showError(msg) {
  const el = document.getElementById('error-banner');
  if (!el) return;
  if (!msg) {
    el.classList.add('hidden');
    el.textContent = '';
    return;
  }
  el.textContent = msg;
  el.classList.remove('hidden');
}

async function apiFetch(path, opts = {}) {
  const tok = document.getElementById('token-input').value.trim();
  state.token = tok;
  localStorage.setItem('keeper_token', tok);
  const headers = Object.assign({}, opts.headers || {}, { Authorization: 'Bearer ' + tok });
  if (opts.body && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json';
  }
  const res = await fetch(path, { ...opts, headers });
  if (!res.ok) {
    const txt = await res.text();
    throw new Error(`HTTP ${res.status}: ${txt}`);
  }
  return res.json();
}

async function fetchImageURL(assetID, thumb) {
  const key = `${assetID}:${thumb ? 't' : 'o'}`;
  if (state.imgUrlCache.has(key)) return state.imgUrlCache.get(key);
  const res = await fetch(`/api/v1/assets/${encodeURIComponent(assetID)}${thumb ? '?thumb=1' : ''}`, {
    headers: { Authorization: 'Bearer ' + state.token },
  });
  if (!res.ok) return '';
  const url = URL.createObjectURL(await res.blob());
  state.imgUrlCache.set(key, url);
  return url;
}

function getSelectedRange() {
  const dateStr = document.getElementById('date-picker').value;
  const mode = document.getElementById('range-mode').value;
  const [y, m, d] = dateStr.split('-').map(Number);
  const end = new Date(y, m - 1, d, 23, 59, 59, 999).getTime();
  const startDay = new Date(y, m - 1, d, 0, 0, 0, 0).getTime();
  const start = mode === '7d' ? startDay - 6 * 86400 * 1000 : startDay;
  return { start, end };
}

function setSelectedDevice(devId) {
  state.deviceId = devId || '';
  localStorage.setItem('keeper_device_id', state.deviceId);
  const devEl = document.getElementById('device-filter');
  if (devEl) devEl.value = state.deviceId;
  loadAll();
}

async function loadAll() {
  showError('');
  if (!document.getElementById('token-input').value.trim()) {
    showError('请在顶部输入 Bearer Token 后点击刷新。');
    return;
  }

  const { start, end } = getSelectedRange();
  state.fullStartMs = start;
  state.fullEndMs = end;
  state.viewStartMs = start;
  state.viewEndMs = end;

  const devEl = document.getElementById('device-filter');
  if (devEl) {
    state.deviceId = devEl.value;
    localStorage.setItem('keeper_device_id', state.deviceId);
  }
  const dq = state.deviceId ? `&device_id=${encodeURIComponent(state.deviceId)}` : '';

  const assetKind = document.getElementById('asset-kind-filter')?.value || '';
  const assetScope = document.getElementById('asset-scope')?.value || 'range';
  const assetFrom = assetScope === '30d' ? Math.max(0, end - 30 * 86400 * 1000) : start;
  const kindQ = assetKind ? `&kind=${encodeURIComponent(assetKind)}` : '';

  try {
    // 1. Fetch devices first so dual-device layout & OS mode are accurate on first render
    const [status, devRes] = await Promise.all([
      apiFetch('/api/v1/status'),
      apiFetch('/api/v1/devices'),
    ]);
    state.devices = devRes.devices || [];

    if (devEl) {
      const prev = state.deviceId;
      devEl.innerHTML = '<option value="">全部设备（双端）</option>' +
        state.devices.map(d => `<option value="${esc(d.id)}">${d.os === 'android' ? '📱' : '💻'} ${esc(d.name)} (${esc(d.os)})</option>`).join('');
      devEl.value = state.devices.some(d => d.id === prev) ? prev : '';
      state.deviceId = devEl.value;
    }

    const effectiveDq = state.deviceId ? `&device_id=${encodeURIComponent(state.deviceId)}` : '';
    const selectedDev = deviceById(state.deviceId);
    const isAndroidOnly = Boolean(selectedDev && selectedDev.os === 'android');
    const isDesktopOnly = Boolean(selectedDev && selectedDev.os !== 'android');

    const desktopDev = state.devices.find(d => d.os === 'windows') || null;
    const androidDev = state.devices.find(d => d.os === 'android') || null;
    const desktopDq = desktopDev && !state.deviceId ? `&device_id=${encodeURIComponent(desktopDev.id)}` : effectiveDq;
    const androidDq = androidDev && !state.deviceId ? `&device_id=${encodeURIComponent(androidDev.id)}` : effectiveDq;

    const emptyMetric = Promise.resolve({ buckets: [] });

    const [
      overview,
      tl,
      sumApps,
      sumDocs,
      sumHours,
      assetsRes,
      sessionsRes,
      journalRes,
      iconsRes,
      cpuRes,
      memRes,
      rxRes,
      txRes,
      batLvlRes,
      batTempRes,
      batChgRes,
    ] = await Promise.all([
      apiFetch(`/api/v1/query/overview?from=${start}&to=${end}${effectiveDq}`),
      apiFetch(`/api/v1/query/timeline?from=${start}&to=${end}&merge_gap_sec=60&min_duration_sec=1${effectiveDq}`),
      apiFetch(`/api/v1/query/summary?from=${start}&to=${end}&group_by=process${effectiveDq}`),
      apiFetch(`/api/v1/query/summary?from=${start}&to=${end}&group_by=document${effectiveDq}`),
      apiFetch(`/api/v1/query/summary?from=${start}&to=${end}&group_by=hour${effectiveDq}`),
      apiFetch(`/api/v1/query/assets?from=${assetFrom}&to=${end}&limit=300&with_annotations=true${kindQ}${effectiveDq}`),
      apiFetch(`/api/v1/sessions?from=${start}&to=${end}&limit=200`),
      apiFetch(`/api/v1/journal?from=${start}&to=${end}&limit=50`),
      apiFetch(`/api/v1/query/entities?kind=app_info&limit=300`),
      isAndroidOnly ? emptyMetric : apiFetch(`/api/v1/query/metrics?metric=cpu.usage_pct&from=${start}&to=${end}&step=60s${desktopDq}`),
      isAndroidOnly ? emptyMetric : apiFetch(`/api/v1/query/metrics?metric=mem.usage_pct&from=${start}&to=${end}&step=60s${desktopDq}`),
      isAndroidOnly ? emptyMetric : apiFetch(`/api/v1/query/metrics?metric=net.rx_bps&from=${start}&to=${end}&step=60s${desktopDq}`),
      isAndroidOnly ? emptyMetric : apiFetch(`/api/v1/query/metrics?metric=net.tx_bps&from=${start}&to=${end}&step=60s${desktopDq}`),
      (!isDesktopOnly && androidDev) ? apiFetch(`/api/v1/query/metrics?metric=battery.level_pct&from=${start}&to=${end}&step=60s${androidDq}`) : emptyMetric,
      (!isDesktopOnly && androidDev) ? apiFetch(`/api/v1/query/metrics?metric=battery.temp_c&from=${start}&to=${end}&step=60s${androidDq}`) : emptyMetric,
      (!isDesktopOnly && androidDev) ? apiFetch(`/api/v1/query/metrics?metric=battery.charging&from=${start}&to=${end}&step=60s${androidDq}`) : emptyMetric,
    ]);

    // Fetch quick per-device overviews in parallel so device strip cards always stay rich
    state.deviceStats.clear();
    await Promise.all(
      state.devices.map(async d => {
        try {
          const r = await apiFetch(`/api/v1/query/overview?from=${start}&to=${end}&device_id=${encodeURIComponent(d.id)}`);
          state.deviceStats.set(d.id, r.overview || {});
        } catch (_) {
          // ignore per-device strip errors
        }
      })
    );

    // Build icon, label, and source-device maps
    state.appIcons.clear();
    state.appLabels.clear();
    state.appDevice.clear();
    for (const ent of (iconsRes.entities || [])) {
      if (state.deviceId && ent.device_id && ent.device_id !== state.deviceId) continue;
      const key = String(ent.external_key || '').toLowerCase();
      if (!key) continue;
      const devPrefix = `${ent.device_id || ''}:${key}`;
      const iconUrl = ent.data_json && ent.data_json.icon_data_url;
      const appLabel = ent.data_json && ent.data_json.app_label;
      if (iconUrl) {
        state.appIcons.set(devPrefix, iconUrl);
        if (!state.appIcons.has(key)) state.appIcons.set(key, iconUrl);
      }
      if (appLabel) {
        state.appLabels.set(devPrefix, appLabel);
        if (!state.appLabels.has(key)) state.appLabels.set(key, appLabel);
      }
      if (ent.device_id && !state.appDevice.has(key)) {
        state.appDevice.set(key, ent.device_id);
      }
    }

    state.blocks = tl.blocks || [];
    state.cpuBuckets = cpuRes.buckets || [];
    state.batLvlBuckets = batLvlRes.buckets || [];
    state.sessions = sessionsRes.sessions || [];
    state.assets = (assetsRes.assets || []).slice().sort((a, b) => b.captured_at - a.captured_at);

    // Enrich appLabels / appDevice from timeline blocks when entities omitted a process
    for (const b of state.blocks) {
      const k = String(b.process_name || '').toLowerCase();
      if (k && b.device_id && !state.appDevice.has(k)) {
        state.appDevice.set(k, b.device_id);
      }
      if (k && b.sample_title && k.includes('.') && !k.endsWith('.exe')) {
        const dp = `${b.device_id || ''}:${k}`;
        if (!state.appLabels.has(dp)) state.appLabels.set(dp, b.sample_title);
        if (!state.appLabels.has(k)) state.appLabels.set(k, b.sample_title);
      }
    }

    renderStatus(status);
    renderDeviceStrip(overview.overview || {}, batLvlRes.buckets || [], batTempRes.buckets || [], batChgRes.buckets || [], cpuRes.buckets || []);
    renderKPIs(overview.overview || {}, selectedDev, batLvlRes.buckets || [], batTempRes.buckets || [], batChgRes.buckets || [], sumApps.buckets || []);

    const scopeLbl = document.getElementById('apps-scope-label');
    if (scopeLbl) {
      scopeLbl.textContent = selectedDev ? `${selectedDev.os === 'android' ? '📱' : '💻'} ${selectedDev.name}` : '全部设备汇总';
    }

    zoomToActiveRange();
    renderBars('chart-apps', sumApps.buckets || [], 12);
    renderBars('chart-docs', sumDocs.buckets || [], 10);
    renderHourlyChart(sumHours.buckets || []);
    renderTimelineTable(state.blocks);
    renderScreenshotsGallery(state.assets);

    // Dual-Device Metrics Sections visibility
    const secDesktop = document.getElementById('desktop-metrics-section');
    const secMobile = document.getElementById('mobile-metrics-section');
    if (secDesktop) secDesktop.classList.toggle('hidden', isAndroidOnly);
    if (secMobile) secMobile.classList.toggle('hidden', isDesktopOnly || !androidDev);

    renderMetricChart('chart-cpu', 'cpu-stats', cpuRes.buckets || [], '%', 1, '#38bdf8');
    renderMetricChart('chart-mem', 'mem-stats', memRes.buckets || [], '%', 1, '#a855f7');
    renderMetricChart('chart-rx', 'rx-stats', rxRes.buckets || [], ' KB/s', 1 / 1024, '#22c55e');
    renderMetricChart('chart-tx', 'tx-stats', txRes.buckets || [], ' KB/s', 1 / 1024, '#f59e0b');
    renderMetricChart('chart-bat-level', 'bat-level-stats', batLvlRes.buckets || [], '%', 1, '#22c55e');
    renderMetricChart('chart-bat-temp', 'bat-temp-stats', batTempRes.buckets || [], '°C', 1, '#f97316');
    renderMetricChart('chart-bat-chg', 'bat-chg-stats', batChgRes.buckets || [], '', 1, '#38bdf8');

    renderSessionsList(state.sessions);
    renderJournalList(journalRes.entries || []);
  } catch (err) {
    showError(err.message);
  }
}

function deviceStatusMeta(d) {
  const act = d?.activity_state || 'offline';
  const pwr = d?.power_state || 'offline';
  let label = '⚫ 离线';
  let shortLbl = '离线';
  let cls = 'st-offline';

  if (act === 'active') {
    label = d?.os === 'android' ? '🟢 开机·亮屏活跃' : '🟢 开机·键鼠活跃';
    shortLbl = '活跃';
    cls = 'st-collecting';
  } else if (act === 'meeting') {
    label = '📺 开机·影音会议';
    shortLbl = '影音';
    cls = 'st-collecting';
  } else if (act === 'idle') {
    label = '🟠 开机·离开待机';
    shortLbl = '待机';
    cls = 'st-idle';
  } else if (act === 'standby') {
    if (pwr === 'powered_on_agent_stopped') {
      label = '🔵 开机(未开采集)';
      shortLbl = '开机未采';
      cls = 'st-online';
    } else {
      label = '🌙 开机·息屏待机';
      shortLbl = '待机';
      cls = 'st-online';
    }
  } else if (pwr === 'off_or_sleep') {
    label = '⚫ 关机/休眠';
    shortLbl = '关机';
    cls = 'st-offline';
  }

  const tsMode = d?.tailscale_mode || 'unknown';
  let linkLabel = '';
  let linkCls = '';
  if (tsMode === 'direct') {
    linkLabel = '直连';
    linkCls = 'direct';
  } else if (tsMode === 'relay') {
    linkLabel = d.tailscale_relay ? `中转 ${d.tailscale_relay}` : '中转';
    linkCls = 'relay';
  } else if (tsMode === 'offline') {
    linkLabel = '通道断开';
    linkCls = 'offline';
  }
  return { act, pwr, label, shortLbl, cls, linkLabel, linkCls };
}

function buildHumanNowSummary() {
  const pc = state.devices.find(d => d.os !== 'android');
  const mob = state.devices.find(d => d.os === 'android');
  const pcAct = pc?.activity_state || 'offline';
  const mobAct = mob?.activity_state || 'offline';
  const pcActive = pcAct === 'active' || pcAct === 'meeting';
  const mobActive = mobAct === 'active';

  const pcShort = !pc ? '无桌面' : pcAct === 'active' ? `电脑(${pc.last_process || '活跃'})` : pcAct === 'meeting' ? '电脑影音' : pcAct === 'idle' ? '电脑闲置' : pc?.power_state === 'powered_on_agent_stopped' ? '电脑开机未采' : '电脑关机';
  const mobApp = mob ? (resolveAppDisplay(mob.last_process, mob.id, mob.last_title).label) : '';
  const mobShort = !mob ? '无手机' : mobAct === 'active' ? `手机(${mobApp})` : mobAct === 'standby' ? '手机待机' : '手机离线';

  let text = `${pcShort} · ${mobShort}`;
  let cls = 'st-offline';
  if (pcActive && mobActive) {
    text = `⚡ 双端并用：${pcShort} + ${mobShort}`;
    cls = 'st-collecting';
  } else if (pcActive) {
    text = `🧑‍💻 正在用电脑（${pc.last_process || '活跃'}）· ${mobShort}`;
    cls = 'st-collecting';
  } else if (mobActive) {
    text = `📱 正在用手机（${mobApp}）· ${pcShort}`;
    cls = 'st-collecting';
  } else if (pcAct === 'idle' || mobAct === 'standby' || pc?.power_state === 'powered_on_agent_stopped') {
    text = `🌙 暂未操作：${pcShort} · ${mobShort}`;
    cls = 'st-online';
  } else {
    text = `⚫ 双端离线：${pcShort} · ${mobShort}`;
  }
  return { text, cls };
}

function renderStatus(st) {
  const srvBadge = document.getElementById('srv-status-badge');
  const dot = document.getElementById('brand-dot');
  const pill = document.getElementById('mobile-status-pill');
  const summary = buildHumanNowSummary();
  const onlineCnt = state.devices.filter(d => d.status === 'collecting' || d.status === 'online').length;
  const devBrief = state.devices
    .map(d => {
      const m = deviceStatusMeta(d);
      const ico = d.os === 'android' ? '📱' : '💻';
      return `${ico}${d.name}:${m.shortLbl}`;
    })
    .join(' · ');

  if (srvBadge) {
    srvBadge.textContent = devBrief || `在线 · v${st.version}`;
  }
  if (dot) dot.classList.add('online');
  const c = st.counts || {};
  if (pill) {
    pill.textContent = summary.text;
  }
  const countsEl = document.getElementById('db-mini-counts');
  if (countsEl) {
    countsEl.textContent = `设备 ${c.devices || 0}（在线 ${onlineCnt}）· 事件 ${c.window_events || 0} · 媒体 ${c.assets || 0}`;
  }
  renderTopDeviceStatusBar(st, summary);
}

function renderTopDeviceStatusBar(st, summary = buildHumanNowSummary()) {
  const bar = document.getElementById('top-device-status-bar');
  if (!bar) return;
  const chips = [
    `<span class="status-chip ${summary.cls}" title="综合双端判断你当前是否在操作电脑或手机">${esc(summary.text)}</span>`,
  ];
  for (const d of state.devices) {
    const m = deviceStatusMeta(d);
    const isAndroid = d.os === 'android';
    const ico = isAndroid ? '📱' : '💻';
    const isSel = state.deviceId === d.id;
    const linkHTML = m.linkLabel ? `<span class="link-tag ${m.linkCls}">${esc(m.linkLabel)}</span>` : '';
    const desc = d.activity_summary || m.label;
    const refTs = Math.max(d.last_seen_at || 0, d.last_event_at || 0);
    const tip = `${d.name} (${d.id}) · ${desc} · 最近活动=${fmtRelativeTime(refTs)}${d.cur_addr ? ' · ' + d.cur_addr : ''}`;
    chips.push(
      `<button type="button" class="status-chip ${m.cls} ${isSel ? 'active' : ''}" data-dev-id="${esc(d.id)}" title="${esc(tip)}">${ico} <strong>${esc(d.name)}</strong> ${esc(desc)} ${linkHTML}<span class="muted">· ${fmtRelativeTime(refTs)}</span></button>`,
    );
  }
  bar.innerHTML = chips.join('');
  bar.querySelectorAll('button.status-chip').forEach(btn => {
    btn.onclick = () => {
      const target = btn.dataset.devId || '';
      setSelectedDevice(state.deviceId === target ? '' : target);
    };
  });
}

function summarizeDeviceRange(devId) {
  const list = state.blocks.filter(b => b.device_id === devId);
  if (!list.length) return '';
  let minT = Infinity;
  let maxT = -Infinity;
  const byApp = new Map();
  for (const b of list) {
    if (b.start_at < minT) minT = b.start_at;
    if (b.end_at > maxT) maxT = b.end_at;
    if (!b.is_idle && b.process_name) {
      byApp.set(b.process_name, (byApp.get(b.process_name) || 0) + b.duration_ms);
    }
  }
  let topProc = '';
  let topMs = 0;
  for (const [k, v] of byApp.entries()) {
    if (v > topMs) {
      topMs = v;
      topProc = k;
    }
  }
  const topName = topProc ? resolveAppDisplay(topProc, devId, '').label : '';
  return `时段 ${fmtShortClock(minT)}–${fmtShortClock(maxT)}${topName ? ' · 常做:' + topName : ''}`;
}

function renderDeviceStrip(totalOv, batLvl, batTemp, batChg, cpuBuckets) {
  const el = document.getElementById('device-strip');
  if (!el) return;

  const totalActive = state.devices.reduce((acc, d) => acc + ((state.deviceStats.get(d.id)?.active_ms) || 0), 0) || (totalOv.active_ms || 0);
  const allActive = state.deviceId === '';
  const summary = buildHumanNowSummary();

  const cards = [
    `<button type="button" class="device-pill ${allActive ? 'active' : ''}" data-dev-id="">
      <div class="device-pill-head">
        <span>🌐 全部设备（双端汇总）</span>
        <span class="status-chip ${summary.cls}" style="padding:1px 7px">${esc(summary.text)}</span>
      </div>
      <div class="device-pill-sub">
        <span>总活跃 ${fmtDur(totalActive)} · ${state.assets.length} 个媒体</span>
        <span>${state.blocks.length} 段活动区间</span>
      </div>
    </button>`,
  ];

  const latestBat = batLvl.length ? Math.round(batLvl[batLvl.length - 1].avg) : null;
  const latestTemp = batTemp.length ? batTemp[batTemp.length - 1].avg.toFixed(1) : null;
  const latestChg = batChg.length ? batChg[batChg.length - 1].avg >= 0.5 : false;
  const latestCpu = cpuBuckets.length ? cpuBuckets[cpuBuckets.length - 1].avg.toFixed(1) : null;

  for (const d of state.devices) {
    const ov = state.deviceStats.get(d.id) || {};
    const m = deviceStatusMeta(d);
    const isAndroid = d.os === 'android';
    const isSelected = state.deviceId === d.id;
    const rangeTxt = summarizeDeviceRange(d.id);
    let extra = rangeTxt || `${ov.event_count || 0} 条记录`;
    if (isAndroid && latestBat !== null && !rangeTxt) {
      extra = `电量 ${latestBat}%${latestTemp ? ' · ' + latestTemp + '°C' : ''}${latestChg ? ' ⚡充电' : ''}`;
    } else if (!isAndroid && !rangeTxt && latestCpu !== null) {
      extra = `CPU ${latestCpu}%`;
    }
    const linkBadge = m.linkLabel ? `<span class="link-tag ${m.linkCls}">${esc(m.linkLabel)}</span>` : '';

    cards.push(`
      <button type="button" class="device-pill ${isSelected ? 'active' : ''}" data-dev-id="${esc(d.id)}">
        <div class="device-pill-head">
          <span>${isAndroid ? '📱' : '💻'} ${esc(d.name)}</span>
          <span style="display:inline-flex;gap:5px;align-items:center;flex-wrap:wrap">
            <span class="status-chip ${m.cls}" style="padding:1px 6px">${m.label}</span>
            ${linkBadge}
          </span>
        </div>
        <div class="device-pill-sub">
          <span><strong>实时：</strong>${esc(d.activity_summary || m.label)}</span>
        </div>
        <div class="device-pill-sub">
          <span>活跃 ${fmtDur(ov.active_ms || 0)}${!isAndroid && ov.idle_ms ? ' · 空闲 ' + fmtDur(ov.idle_ms) : ''} · ${esc(extra)}</span>
          <span>同步于 ${fmtRelativeTime(d.last_seen_at)}</span>
        </div>
      </button>
    `);
  }

  el.innerHTML = cards.join('');
  el.querySelectorAll('.device-pill').forEach(btn => {
    btn.onclick = () => {
      const target = btn.dataset.devId || '';
      if (target && state.deviceId === target) {
        setSelectedDevice('');
      } else {
        setSelectedDevice(target);
      }
    };
  });
}

function renderKPIs(ov, selectedDev, batLvl, batTemp, batChg, appBuckets) {
  const isAndroid = Boolean(selectedDev && selectedDev.os === 'android');
  const setTxt = (id, v) => {
    const e = document.getElementById(id);
    if (e) e.textContent = v;
  };

  if (isAndroid) {
    const latestBat = batLvl.length ? Math.round(batLvl[batLvl.length - 1].avg) : null;
    const latestTemp = batTemp.length ? batTemp[batTemp.length - 1].avg.toFixed(1) : null;
    const latestChg = batChg.length ? batChg[batChg.length - 1].avg >= 0.5 : false;

    setTxt('kpi-label-1', '手机亮屏使用时长');
    setTxt('kpi-active', fmtDur(ov.active_ms || 0));
    setTxt('kpi-events-cnt', `${ov.event_count || 0} 条前台事件`);

    setTxt('kpi-label-2', '当前电池电量');
    setTxt('kpi-meeting', latestBat !== null ? `${latestBat}%` : '--');
    setTxt('kpi-sub-2', latestTemp ? `${latestTemp}°C · ${latestChg ? '充电中' : '电池供电'}` : '暂无电量采样');

    setTxt('kpi-label-3', '应用切换 / 应用数');
    setTxt('kpi-idle', `${state.blocks.length} 次`);
    setTxt('kpi-sub-3', `覆盖 ${appBuckets.length} 个手机应用`);

    setTxt('kpi-label-4', '最近同步');
    setTxt('kpi-activity', fmtRelativeTime(selectedDev.last_seen_at));
    setTxt('kpi-sub-4', `设备 ID: ${selectedDev.id}`);

    setTxt('kpi-label-5', '当前列表媒体');
    setTxt('kpi-shots', `${state.assets.length} 张`);
    setTxt('kpi-sub-5', '可切换「近 30 天媒体」查看历史');
    return;
  }

  // Desktop or Dual-Device Aggregated KPIs
  const winDevs = state.devices.filter(d => d.os !== 'android');
  const mobDevs = state.devices.filter(d => d.os === 'android');
  const winMs = winDevs.reduce((acc, d) => acc + (state.deviceStats.get(d.id)?.active_ms || 0), 0);
  const mobMs = mobDevs.reduce((acc, d) => acc + (state.deviceStats.get(d.id)?.active_ms || 0), 0);

  setTxt('kpi-label-1', selectedDev ? '活跃工作时长' : '双端累计活跃时长');
  setTxt('kpi-active', fmtDur(ov.active_ms || 0));
  setTxt(
    'kpi-events-cnt',
    !selectedDev && (winMs || mobMs)
      ? `💻 ${fmtDur(winMs)} · 📱 ${fmtDur(mobMs)}`
      : `${ov.event_count || 0} 条活动记录`,
  );

  setTxt('kpi-label-2', '会议 / 媒体');
  setTxt('kpi-meeting', fmtDur(ov.meeting_ms || 0));
  setTxt('kpi-sub-2', '音频会话防误判');

  setTxt('kpi-label-3', '离开 / 空闲');
  setTxt('kpi-idle', fmtDur(ov.idle_ms || 0));
  setTxt('kpi-sub-3', '锁屏或超阈值闲置');

  setTxt('kpi-label-4', '平均活跃度');
  setTxt('kpi-activity', `${Math.round(ov.avg_activity_pct || 0)}%`);
  setTxt('kpi-sub-4', '桌面键鼠操作占比');

  setTxt('kpi-label-5', '媒体 / 截屏捕获');
  setTxt('kpi-shots', `${ov.screenshot_count || state.assets.length || 0} 张`);
  setTxt('kpi-sub-5', '原分辨率 CAS 去重');
}

function zoomToActiveRange() {
  if (state.blocks.length === 0 && state.assets.length === 0) {
    state.viewStartMs = state.fullStartMs;
    state.viewEndMs = state.fullEndMs;
  } else {
    let minT = Infinity;
    let maxT = -Infinity;
    for (const b of state.blocks) {
      if (b.start_at < minT) minT = b.start_at;
      if (b.end_at > maxT) maxT = b.end_at;
    }
    for (const a of state.assets) {
      if (a.captured_at >= state.fullStartMs && a.captured_at <= state.fullEndMs) {
        if (a.captured_at < minT) minT = a.captured_at;
        if (a.captured_at > maxT) maxT = a.captured_at;
      }
    }
    if (!Number.isFinite(minT) || !Number.isFinite(maxT)) {
      state.viewStartMs = state.fullStartMs;
      state.viewEndMs = state.fullEndMs;
    } else {
      const pad = Math.max(15 * 60 * 1000, Math.round((maxT - minT) * 0.06));
      state.viewStartMs = Math.max(state.fullStartMs, minT - pad);
      state.viewEndMs = Math.min(state.fullEndMs, maxT + pad);
    }
  }
  renderMultiTrackTimeline();
}

function isMobileBlock(b) {
  const dev = deviceById(b.device_id);
  if (dev) return dev.os === 'android';
  return String(b.device_id || '').startsWith('android') || (b.auto_tags || []).includes('mobile');
}

function renderMultiTrackTimeline() {
  const vStart = state.viewStartMs;
  const vEnd = Math.max(vStart + 60_000, state.viewEndMs);
  const span = vEnd - vStart;

  const axisEl = document.getElementById('time-axis');
  axisEl.innerHTML = '';
  for (let i = 0; i <= 6; i++) {
    const t = vStart + (span * i) / 6;
    const tick = document.createElement('div');
    tick.className = 'axis-tick';
    tick.style.left = `${(i / 6) * 100}%`;
    tick.textContent = fmtShortClock(t);
    axisEl.appendChild(tick);
  }

  const laneUsage = document.getElementById('lane-usage');
  const laneDesktop = document.getElementById('lane-apps-desktop');
  const laneMobile = document.getElementById('lane-apps-mobile');
  const laneDocs = document.getElementById('lane-docs');
  const laneSessions = document.getElementById('lane-sessions');
  laneUsage.innerHTML = '';
  laneDesktop.innerHTML = '';
  laneMobile.innerHTML = '';
  laneDocs.innerHTML = '';
  laneSessions.innerHTML = '';

  const selectedDev = deviceById(state.deviceId);
  const hasDesktopBlocks = state.blocks.some(b => !isMobileBlock(b));
  const hasMobileBlocks = state.blocks.some(b => isMobileBlock(b));
  const showDesktopRow = !selectedDev ? (hasDesktopBlocks || !hasMobileBlocks) : selectedDev.os !== 'android';
  const showMobileRow = !selectedDev ? (hasMobileBlocks || state.devices.some(d => d.os === 'android')) : selectedDev.os === 'android';

  document.getElementById('row-apps-desktop')?.classList.toggle('hidden', !showDesktopRow);
  document.getElementById('row-apps-mobile')?.classList.toggle('hidden', !showMobileRow);

  const place = (lane, sMs, eMs, bg, label, tooltip) => {
    const cs = Math.max(vStart, sMs);
    const ce = Math.min(vEnd, eMs);
    if (ce <= cs) return;
    const leftPct = ((cs - vStart) / span) * 100;
    const widthPct = Math.max(0.3, ((ce - cs) / span) * 100);
    const el = document.createElement('div');
    el.className = 'tl-block';
    el.style.left = `${leftPct}%`;
    el.style.width = `${widthPct}%`;
    el.style.background = bg;
    if (widthPct > 2.2) el.textContent = label;
    el.title = tooltip;
    lane.appendChild(el);
  };

  for (const b of state.blocks) {
    const timeTip = `${fmtClock(b.start_at)} - ${fmtClock(b.end_at)} (${fmtDur(b.duration_ms)})`;
    const usageColor = b.in_meeting ? '#3b82f6' : b.is_idle ? '#475569' : '#22c55e';
    const usageLbl = b.in_meeting ? 'Meeting' : b.is_idle ? 'Away' : 'Active';
    place(laneUsage, b.start_at, b.end_at, usageColor, usageLbl, `${usageLbl} · ${timeTip}`);

    if (!b.is_idle) {
      const appDisp = resolveAppDisplay(b.process_name, b.device_id, b.sample_title);
      const targetLane = isMobileBlock(b) ? laneMobile : laneDesktop;
      place(
        targetLane,
        b.start_at,
        b.end_at,
        colorFor(b.process_name),
        appDisp.label,
        `${appDisp.label} (${appDisp.raw})\n${b.sample_title || ''}\n${timeTip}`,
      );

      const docLbl = b.document || b.domain || '';
      if (docLbl) {
        place(
          laneDocs,
          b.start_at,
          b.end_at,
          colorFor('doc:' + docLbl),
          docLbl,
          `${docLbl}\n${timeTip}`,
        );
      }
    }
  }

  for (const s of state.sessions) {
    const endMs = s.end_at || Date.now();
    place(
      laneSessions,
      s.start_at,
      endMs,
      '#a855f7',
      s.title,
      `${s.title} (${s.source})\n${fmtClock(s.start_at)} - ${fmtClock(endMs)}`,
    );
  }
}

function findNearestAsset(tsMs) {
  if (!state.assets.length) return null;
  let best = null;
  let bestDiff = Infinity;
  for (const a of state.assets) {
    const diff = Math.abs(a.captured_at - tsMs);
    if (diff < bestDiff) {
      bestDiff = diff;
      best = a;
    }
  }
  return best;
}

function findBlockAt(tsMs) {
  return state.blocks.find(b => tsMs >= b.start_at && tsMs <= b.end_at) || null;
}

function setupTimelineInteraction() {
  const area = document.getElementById('tracks-area');
  const cursorEl = document.getElementById('scrub-cursor');
  const dragEl = document.getElementById('drag-selection');

  const getLaneOffset = () => {
    const lbl = area.querySelector('.track-row:not(.hidden) .track-label');
    return (lbl ? lbl.getBoundingClientRect().width : 96) + 10;
  };

  const ratioFromClientX = clientX => {
    const rect = area.getBoundingClientRect();
    const laneOffset = getLaneOffset();
    const laneWidth = Math.max(1, rect.width - laneOffset - 10);
    return {
      ratio: Math.min(1, Math.max(0, (clientX - rect.left - laneOffset) / laneWidth)),
      laneOffset,
      laneWidth,
    };
  };

  const updateAtClientX = async clientX => {
    const { ratio, laneOffset, laneWidth } = ratioFromClientX(clientX);
    const xPx = laneOffset + ratio * laneWidth;
    cursorEl.style.left = `${xPx}px`;
    cursorEl.classList.remove('hidden');

    if (state.dragStartRatio !== null) {
      const r0 = Math.min(state.dragStartRatio, ratio);
      const r1 = Math.max(state.dragStartRatio, ratio);
      dragEl.style.left = `${laneOffset + r0 * laneWidth}px`;
      dragEl.style.width = `${Math.max(2, (r1 - r0) * laneWidth)}px`;
      dragEl.classList.remove('hidden');
    }

    const ts = state.viewStartMs + ratio * (state.viewEndMs - state.viewStartMs);
    const pcBlk = state.blocks.find(b => !isMobileBlock(b) && ts >= b.start_at && ts <= b.end_at) || null;
    const mobBlk = state.blocks.find(b => isMobileBlock(b) && ts >= b.start_at && ts <= b.end_at) || null;
    const blk = pcBlk || mobBlk || findBlockAt(ts);
    const asset = findNearestAsset(ts);

    const nearestMetricNear = (buckets, maxGapMs) => {
      let best = null;
      let bestDiff = maxGapMs;
      for (const b of (buckets || [])) {
        const diff = Math.abs(b.bucket_ts - ts);
        if (diff <= bestDiff) {
          bestDiff = diff;
          best = b;
        }
      }
      return best;
    };
    const cpuNear = nearestMetricNear(state.cpuBuckets, 3 * 60 * 1000);
    const batNear = nearestMetricNear(state.batLvlBuckets, 5 * 60 * 1000);

    const pcStateLine = (() => {
      if (pcBlk) {
        const disp = resolveAppDisplay(pcBlk.process_name, pcBlk.device_id, pcBlk.sample_title);
        if (pcBlk.in_meeting) return `📺 电脑影音/会议 · ${esc(disp.label)}`;
        if (pcBlk.is_idle) return `🟠 电脑开机·空闲离开`;
        return `🟢 电脑开机活跃 · ${esc(disp.label)}`;
      }
      if (cpuNear) return `🔵 电脑开机运行 (CPU ${cpuNear.avg.toFixed(0)}%)`;
      return `⚫ 电脑未开机/未采集`;
    })();

    const mobStateLine = (() => {
      if (mobBlk) {
        const disp = resolveAppDisplay(mobBlk.process_name, mobBlk.device_id, mobBlk.sample_title);
        return mobBlk.is_idle
          ? `🌙 手机息屏待机`
          : `🟢 手机亮屏使用 · ${esc(disp.label)}`;
      }
      if (batNear) return `🌙 手机开机待机 (电量 ${Math.round(batNear.avg)}%)`;
      return `⚪ 手机无此刻记录`;
    })();

    const metaEl = document.getElementById('preview-meta');
    if (blk) {
      const disp = resolveAppDisplay(blk.process_name, blk.device_id, blk.sample_title);
      metaEl.innerHTML = `
        <div><strong>时刻：</strong>${fmtClock(ts)}</div>
        <div><strong>💻：</strong>${pcStateLine}</div>
        <div><strong>📱：</strong>${mobStateLine}</div>
        <div style="margin-top:4px"><strong>焦点应用：</strong><span class="app-cell">${appIconHTML(blk.process_name, blk.device_id)} ${esc(disp.label)}</span></div>
        <div class="muted">${esc(blk.document || blk.domain || blk.sample_title || disp.raw)}</div>
      `;
    } else {
      metaEl.innerHTML = `
        <div><strong>时刻：</strong>${fmtClock(ts)}</div>
        <div><strong>💻：</strong>${pcStateLine}</div>
        <div><strong>📱：</strong>${mobStateLine}</div>
      `;
    }

    if (asset) {
      const wrap = document.getElementById('preview-img-wrap');
      if (wrap.dataset.assetId !== asset.id) {
        wrap.dataset.assetId = asset.id;
        const url = await fetchImageURL(asset.id, true);
        if (url && wrap.dataset.assetId === asset.id) {
          wrap.innerHTML = '';
          const img = document.createElement('img');
          img.src = url;
          img.title = '点击查看原图';
          img.onclick = () => openLightboxById(asset.id);
          wrap.appendChild(img);
        }
      }
    }
  };

  area.addEventListener('pointermove', e => updateAtClientX(e.clientX));
  area.addEventListener('mouseleave', () => cursorEl.classList.add('hidden'));

  area.addEventListener('pointerdown', e => {
    if (e.pointerType === 'mouse' && e.button !== 0) return;
    const { ratio } = ratioFromClientX(e.clientX);
    if (e.pointerType === 'touch') {
      updateAtClientX(e.clientX);
      return;
    }
    state.dragStartRatio = ratio;
  });

  window.addEventListener('pointerup', e => {
    if (state.dragStartRatio === null) return;
    const { ratio: endRatio } = ratioFromClientX(e.clientX);
    const r0 = Math.min(state.dragStartRatio, endRatio);
    const r1 = Math.max(state.dragStartRatio, endRatio);
    state.dragStartRatio = null;
    dragEl.classList.add('hidden');

    if (r1 - r0 > 0.015) {
      const span = state.viewEndMs - state.viewStartMs;
      const sMs = Math.round(state.viewStartMs + r0 * span);
      const eMs = Math.round(state.viewStartMs + r1 * span);
      openBackfillModal(sMs, eMs);
    }
  });
}

function renderBars(elId, buckets, maxItems) {
  const el = document.getElementById(elId);
  if (!el) return;
  if (!buckets.length) {
    el.innerHTML = '<div class="muted small">暂无统计数据</div>';
    return;
  }
  const top = buckets.slice(0, maxItems);
  const total = buckets.reduce((acc, b) => acc + b.duration_ms, 0) || 1;
  const maxVal = top[0].duration_ms || 1;

  el.innerHTML = top
    .map(b => {
      const pct = ((b.duration_ms / total) * 100).toFixed(1);
      const wPct = Math.max(2, (b.duration_ms / maxVal) * 100);
      const col = colorFor(b.key);
      if (elId === 'chart-apps') {
        const devId = state.deviceId || state.appDevice.get(String(b.key).toLowerCase()) || '';
        const disp = resolveAppDisplay(b.key, devId, '');
        const badge = !state.deviceId && devId ? deviceBadgeHTML(devId, true) : '';
        return `
          <div>
            <div class="bar-item-head">
              <span class="bar-item-name" title="${esc(disp.raw)}">${badge}${appIconHTML(b.key, devId)}<span>${esc(disp.label)}</span></span>
              <span class="muted">${fmtDur(b.duration_ms)} (${pct}%)</span>
            </div>
            <div class="bar-track"><div class="bar-fill" style="width:${wPct}%;background:${col}"></div></div>
          </div>
        `;
      }
      return `
        <div>
          <div class="bar-item-head">
            <span class="bar-item-name" title="${esc(b.key)}">${esc(b.key)}</span>
            <span class="muted">${fmtDur(b.duration_ms)} (${pct}%)</span>
          </div>
          <div class="bar-track"><div class="bar-fill" style="width:${wPct}%;background:${col}"></div></div>
        </div>
      `;
    })
    .join('');
}

function renderHourlyChart(buckets) {
  const el = document.getElementById('chart-hourly');
  const map = new Map();
  for (const b of buckets) {
    const m = String(b.key).match(/T(\d{2}):/);
    if (m) {
      const utcHour = Number(m[1]);
      const localHour = (utcHour - new Date().getTimezoneOffset() / 60 + 24) % 24;
      map.set(Math.floor(localHour), (map.get(Math.floor(localHour)) || 0) + b.duration_ms);
    }
  }
  const maxMs = Math.max(1, ...Array.from(map.values()));
  let html = '';
  for (let h = 0; h < 24; h++) {
    const ms = map.get(h) || 0;
    const hPct = Math.round((ms / maxMs) * 100);
    html += `
      <div class="hr-col" title="${String(h).padStart(2, '0')}:00 · ${fmtDur(ms)}">
        <div class="hr-bar" style="height:${hPct}%"></div>
        <div class="hr-lbl">${h % 3 === 0 ? h : ''}</div>
      </div>
    `;
  }
  el.innerHTML = html;
}

function renderTimelineTable(blocks) {
  document.getElementById('timeline-count-label').textContent = `${blocks.length} 条合并区间`;
  const el = document.getElementById('timeline-table');
  if (!blocks.length) {
    el.innerHTML = '<div class="muted small">暂无活动记录</div>';
    return;
  }
  const rows = blocks
    .slice()
    .reverse()
    .slice(0, 150)
    .map(b => {
      const tags = (b.auto_tags || []).map(t => `<span class="tag-pill">${esc(t)}</span>`).join('');
      const disp = resolveAppDisplay(b.process_name, b.device_id, b.sample_title);
      const ctx = b.document || b.domain || (b.sample_title && b.sample_title !== disp.label ? b.sample_title : disp.raw);
      return `
        <tr>
          <td>${fmtClock(b.start_at)} - ${fmtClock(b.end_at)}</td>
          <td>${deviceBadgeHTML(b.device_id, false)}</td>
          <td><span class="app-cell" title="${esc(disp.raw)}">${appIconHTML(b.process_name, b.device_id)} ${esc(disp.label)}</span></td>
          <td>${esc(ctx)}</td>
          <td>${fmtDur(b.duration_ms)}</td>
          <td>${tags || '-'}</td>
        </tr>
      `;
    })
    .join('');

  el.innerHTML = `
    <table>
      <thead><tr><th>时间段</th><th>设备</th><th>应用</th><th>上下文 / 包名</th><th>时长</th><th>自动标签</th></tr></thead>
      <tbody>${rows}</tbody>
    </table>
  `;
}

function renderScreenshotsGallery(assets) {
  document.getElementById('gallery-count').textContent = `${assets.length} 张`;
  const grid = document.getElementById('screenshots-grid');
  grid.innerHTML = '';
  if (!assets.length) {
    grid.innerHTML = '<div class="muted small">当前范围暂无媒体，可尝试将右上方「时间跨度」切换为「最近 30 天媒体」</div>';
    return;
  }

  for (const a of assets) {
    const card = document.createElement('div');
    card.className = 'shot-card';

    const box = document.createElement('div');
    box.className = 'shot-thumb-box';
    const img = document.createElement('img');
    img.className = 'shot-thumb';
    img.alt = a.id;
    img.onclick = () => openLightboxById(a.id);
    fetchImageURL(a.id, true).then(u => { if (u) img.src = u; });
    box.appendChild(img);

    const info = document.createElement('div');
    info.className = 'shot-info';
    const annCnt = (a.annotations || []).length;
    const dtStr = new Date(a.captured_at).toLocaleString([], { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
    info.innerHTML = `
      <div class="shot-row">
        <strong>${esc(dtStr)}</strong>
        ${deviceBadgeHTML(a.device_id, false)}
      </div>
      <div class="shot-row muted">
        <span>${esc(a.kind)} · ${a.width || '?'}×${a.height || '?'}</span>
        <span>${(a.size_bytes / 1024).toFixed(0)} KB ${annCnt > 0 ? '· 🏷' + annCnt : ''}</span>
      </div>
    `;
    card.appendChild(box);
    card.appendChild(info);
    grid.appendChild(card);
  }
}

function renderMetricChart(elId, statsId, buckets, unit, scale, strokeColor) {
  const el = document.getElementById(elId);
  const statsEl = document.getElementById(statsId);
  if (!el || !statsEl) return;
  if (!buckets.length) {
    statsEl.textContent = '暂无数据';
    el.innerHTML = '<div class="muted small">暂无采样</div>';
    return;
  }

  const vals = buckets.map(b => b.avg * scale);
  const minV = Math.min(...vals);
  const maxV = Math.max(...vals, 1e-6);
  const avgV = vals.reduce((a, b) => a + b, 0) / vals.length;
  const lastV = vals[vals.length - 1];
  statsEl.textContent = `当前 ${lastV.toFixed(1)}${unit} · avg ${avgV.toFixed(1)}${unit} · max ${maxV.toFixed(1)}${unit}`;

  const W = 500;
  const H = 160;
  const pad = 12;
  const yMax = Math.max(maxV * 1.15, unit === '%' ? 100 : maxV * 1.15);
  const pts = buckets.map((b, i) => {
    const x = pad + (i / Math.max(1, buckets.length - 1)) * (W - pad * 2);
    const y = H - pad - ((b.avg * scale) / yMax) * (H - pad * 2);
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });

  el.innerHTML = `
    <svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">
      <line x1="${pad}" y1="${H - pad}" x2="${W - pad}" y2="${H - pad}" stroke="#334155" stroke-width="1"/>
      <line x1="${pad}" y1="${pad}" x2="${W - pad}" y2="${pad}" stroke="#1e293b" stroke-dasharray="3,3" stroke-width="1"/>
      <polyline fill="none" stroke="${strokeColor}" stroke-width="2" points="${pts.join(' ')}" />
    </svg>
  `;
}

function renderSessionsList(sessions) {
  const el = document.getElementById('sessions-list');
  if (!el) return;
  if (!sessions.length) {
    el.innerHTML = '<div class="muted small">暂无专注或补录会话（可在时间轴拖拽区间快速补录）</div>';
    return;
  }
  el.innerHTML = sessions
    .slice()
    .reverse()
    .map(s => `
      <div class="list-item">
        <div class="shot-row">
          <strong>${esc(s.title)}</strong>
          <span class="tag-pill">${esc(s.source)}</span>
        </div>
        <div class="muted small" style="margin-top:4px">
          ${fmtClock(s.start_at)} - ${s.end_at ? fmtClock(s.end_at) : '进行中'}
          ${s.project ? ' · 项目: ' + esc(s.project) : ''}
        </div>
      </div>
    `)
    .join('');
}

function renderJournalList(entries) {
  const el = document.getElementById('journal-list');
  if (!el) return;
  if (!entries.length) {
    el.innerHTML = '<div class="muted small">暂无日记记录</div>';
    return;
  }
  el.innerHTML = entries
    .map(e => `
      <div class="list-item">
        <div class="shot-row">
          <strong>${esc(e.title || '(无标题)')}</strong>
          <span class="muted small">${new Date(e.occurred_at).toLocaleString()}</span>
        </div>
        <pre style="white-space:pre-wrap;margin:8px 0 0;font-family:inherit;line-height:1.5">${esc(e.body_md)}</pre>
      </div>
    `)
    .join('');
}

// Lightbox
async function openLightboxById(id) {
  const idx = state.assets.findIndex(a => a.id === id);
  if (idx < 0) return;
  state.lbIndex = idx;
  await renderLightbox();
  document.getElementById('lightbox').classList.remove('hidden');
}

async function renderLightbox() {
  const a = state.assets[state.lbIndex];
  if (!a) return;
  const prevBtn = document.getElementById('lb-prev');
  const nextBtn = document.getElementById('lb-next');
  if (prevBtn) prevBtn.disabled = state.lbIndex <= 0;
  if (nextBtn) nextBtn.disabled = state.lbIndex >= state.assets.length - 1;
  document.getElementById('lb-title').textContent = `媒体 ${state.lbIndex + 1} / ${state.assets.length} · ${new Date(a.captured_at).toLocaleString()}`;
  document.getElementById('lb-meta').innerHTML = `
    <div>设备: ${deviceBadgeHTML(a.device_id, false)} · 类型: ${esc(a.kind)}</div>
    <div>ID: ${esc(a.id)}</div>
    <div>分辨率: ${a.width || '?'}×${a.height || '?'} · ${(a.size_bytes / 1024).toFixed(1)} KB</div>
    <div>分层: ${esc(a.storage_tier)} (${esc(a.compression_codec)})</div>
  `;
  const annEl = document.getElementById('lb-annotations');
  annEl.innerHTML = (a.annotations || []).length
    ? a.annotations.map(n => `<div class="list-item"><strong>[${esc(n.kind)}]</strong> ${esc(n.content)}</div>`).join('')
    : '<div class="muted small">暂无标注</div>';

  const imgEl = document.getElementById('lb-img');
  imgEl.src = '';
  const url = await fetchImageURL(a.id, false);
  if (url) imgEl.src = url;
}

function openBackfillModal(startMs, endMs) {
  state.pendingBackfill = { startMs, endMs };
  document.getElementById('bf-range-label').textContent =
    `${fmtClock(startMs)} - ${fmtClock(endMs)} (${fmtDur(endMs - startMs)})`;
  document.getElementById('backfill-modal').classList.remove('hidden');
}

function initUI() {
  const now = new Date();
  const pad2 = n => String(n).padStart(2, '0');
  document.getElementById('date-picker').value =
    `${now.getFullYear()}-${pad2(now.getMonth() + 1)}-${pad2(now.getDate())}`;
  document.getElementById('token-input').value = state.token;

  document.querySelectorAll('.nav-item').forEach(btn => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.nav-item').forEach(b => b.classList.remove('active'));
      document.querySelectorAll('.tab-panel').forEach(p => p.classList.remove('active'));
      btn.classList.add('active');
      document.getElementById('tab-' + btn.dataset.tab)?.classList.add('active');
    });
  });

  document.getElementById('btn-refresh').onclick = loadAll;
  document.getElementById('date-picker').onchange = loadAll;
  document.getElementById('range-mode').onchange = loadAll;

  const devFilterEl = document.getElementById('device-filter');
  if (devFilterEl) devFilterEl.onchange = loadAll;

  const kindFilterEl = document.getElementById('asset-kind-filter');
  if (kindFilterEl) kindFilterEl.onchange = loadAll;

  const scopeEl = document.getElementById('asset-scope');
  if (scopeEl) scopeEl.onchange = loadAll;

  document.getElementById('btn-today').onclick = () => {
    const d = new Date();
    document.getElementById('date-picker').value =
      `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
    loadAll();
  };

  const shiftDay = delta => {
    const [y, m, d] = document.getElementById('date-picker').value.split('-').map(Number);
    const dt = new Date(y, m - 1, d + delta);
    document.getElementById('date-picker').value =
      `${dt.getFullYear()}-${pad2(dt.getMonth() + 1)}-${pad2(dt.getDate())}`;
    loadAll();
  };
  document.getElementById('btn-prev-day').onclick = () => shiftDay(-1);
  document.getElementById('btn-next-day').onclick = () => shiftDay(1);

  document.getElementById('btn-zoom-fit').onclick = zoomToActiveRange;
  document.getElementById('btn-zoom-24h').onclick = () => {
    state.viewStartMs = state.fullStartMs;
    state.viewEndMs = state.fullEndMs;
    renderMultiTrackTimeline();
  };

  document.getElementById('auto-refresh').onchange = e => {
    if (state.refreshTimer) clearInterval(state.refreshTimer);
    if (e.target.checked) state.refreshTimer = setInterval(loadAll, 30_000);
  };

  document.getElementById('btn-session-toggle').onclick = async () => {
    const btn = document.getElementById('btn-session-toggle');
    const titleEl = document.getElementById('quick-session-title');
    try {
      if (!state.activeSession) {
        const title = titleEl.value.trim() || '专注工作';
        const res = await apiFetch('/api/v1/sessions/start', {
          method: 'POST',
          body: JSON.stringify({ title, source: 'web' }),
        });
        state.activeSession = res.session;
        btn.textContent = '结束';
        titleEl.disabled = true;
      } else {
        await apiFetch('/api/v1/sessions/stop', { method: 'POST', body: '{}' });
        state.activeSession = null;
        btn.textContent = '开始';
        titleEl.disabled = false;
        titleEl.value = '';
      }
      loadAll();
    } catch (err) {
      showError(err.message);
    }
  };

  document.getElementById('btn-save-journal').onclick = async () => {
    const title = document.getElementById('jrn-title').value.trim();
    const body_md = document.getElementById('jrn-body').value.trim();
    const tags = document.getElementById('jrn-tags').value.split(',').map(s => s.trim()).filter(Boolean);
    if (!body_md) return;
    try {
      await apiFetch('/api/v1/journal', { method: 'POST', body: JSON.stringify({ title, body_md, tags }) });
      document.getElementById('jrn-title').value = '';
      document.getElementById('jrn-body').value = '';
      document.getElementById('jrn-tags').value = '';
      loadAll();
    } catch (err) {
      showError(err.message);
    }
  };

  const closeLB = () => document.getElementById('lightbox').classList.add('hidden');
  document.getElementById('lb-close').onclick = closeLB;
  document.getElementById('lightbox-close-bg').onclick = closeLB;
  document.getElementById('lb-prev').onclick = () => {
    if (state.lbIndex > 0) { state.lbIndex--; renderLightbox(); }
  };
  document.getElementById('lb-next').onclick = () => {
    if (state.lbIndex < state.assets.length - 1) { state.lbIndex++; renderLightbox(); }
  };
  document.getElementById('lb-copy-uri').onclick = () => {
    const a = state.assets[state.lbIndex];
    if (a) navigator.clipboard?.writeText(`keeper://asset/${a.id}`);
  };
  document.getElementById('lb-ann-save').onclick = async () => {
    const a = state.assets[state.lbIndex];
    const kind = document.getElementById('lb-ann-kind').value.trim() || 'note';
    const content = document.getElementById('lb-ann-content').value.trim();
    if (!a || !content) return;
    try {
      await apiFetch('/api/v1/annotations', {
        method: 'POST',
        body: JSON.stringify({ target_type: 'asset', target_id: a.id, kind, content, created_by: 'user' }),
      });
      document.getElementById('lb-ann-content').value = '';
      await loadAll();
      await renderLightbox();
    } catch (err) {
      showError(err.message);
    }
  };

  const closeBF = () => document.getElementById('backfill-modal').classList.add('hidden');
  document.getElementById('bf-close').onclick = closeBF;
  document.getElementById('bf-close-bg').onclick = closeBF;
  document.getElementById('bf-save').onclick = async () => {
    if (!state.pendingBackfill) return;
    const title = document.getElementById('bf-title').value.trim();
    if (!title) return;
    const project = document.getElementById('bf-project').value.trim();
    const tags = document.getElementById('bf-tags').value.split(',').map(s => s.trim()).filter(Boolean);
    try {
      await apiFetch('/api/v1/sessions/backfill', {
        method: 'POST',
        body: JSON.stringify({
          title,
          project,
          tags,
          start_at: state.pendingBackfill.startMs,
          end_at: state.pendingBackfill.endMs,
          source: 'web_timeline',
        }),
      });
      closeBF();
      document.getElementById('bf-title').value = '';
      loadAll();
    } catch (err) {
      showError(err.message);
    }
  };

  window.addEventListener('keydown', e => {
    if (document.getElementById('lightbox').classList.contains('hidden')) return;
    if (e.key === 'Escape') closeLB();
    if (e.key === 'ArrowLeft' && state.lbIndex > 0) { state.lbIndex--; renderLightbox(); }
    if (e.key === 'ArrowRight' && state.lbIndex < state.assets.length - 1) { state.lbIndex++; renderLightbox(); }
  });

  setupTimelineInteraction();

  const btnEHome = document.getElementById('btn-energy-home');
  const btnEAc = document.getElementById('btn-energy-ac');
  const eFrame = document.getElementById('energy-frame');
  const ePop = document.getElementById('btn-energy-popout');
  if (btnEHome && btnEAc && eFrame) {
    const switchEnergyView = (path, isAc) => {
      eFrame.src = path;
      if (ePop) ePop.href = path;
      btnEHome.className = isAc ? 'btn-ghost btn-sm' : 'btn-primary btn-sm';
      btnEAc.className = isAc ? 'btn-primary btn-sm' : 'btn-ghost btn-sm';
    };
    btnEHome.onclick = () => switchEnergyView('/energy/', false);
    btnEAc.onclick = () => switchEnergyView('/energy/ac', true);
  }

  if (state.token) loadAll();
}

initUI();
