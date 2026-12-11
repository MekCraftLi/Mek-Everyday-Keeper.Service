import { store, apiFetch, fetchImageURL, deviceById, isMobileDevice } from './api.js';
import { icon } from './icons.js';
import { esc, todayISO, shiftISO, rangeFromISO, tzOffsetMin, fmtDur, fmtDurShort, fmtClock, fmtShortClock, fmtBytes, computeSleep24h } from './utils.js';
import { resizeAllCharts } from './charts.js';
import { renderOverview } from './pages/overview.js';
import { renderTimeline, zoomTimelineToActive } from './pages/timeline.js';
import { renderGallery } from './pages/gallery.js';
import { renderTelemetry } from './pages/telemetry.js';
import { renderJournal } from './pages/journal.js';
import { renderEnergy } from './pages/energy.js';

function hydrateIcons(scope = document) {
  scope.querySelectorAll('[data-ico]').forEach(el => {
    const name = el.dataset.ico;
    const size = Number(el.dataset.size || 16);
    el.innerHTML = icon(name, size);
  });
  const brandMark = document.getElementById('brand-mark');
  if (brandMark) brandMark.innerHTML = icon('layers', 15);
}

function applyTheme(theme) {
  store.theme = theme === 'light' ? 'light' : 'dark';
  localStorage.setItem('keeper_theme', store.theme);
  document.documentElement.dataset.theme = store.theme;
  const ico = document.getElementById('theme-ico');
  const lbl = document.getElementById('theme-lbl');
  if (ico) ico.innerHTML = icon(store.theme === 'dark' ? 'sun' : 'moon', 14);
  if (lbl) lbl.textContent = store.theme === 'dark' ? '浅色' : '深色';
  renderCurrentTab();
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

function switchTab(tabName) {
  store.tab = tabName;
  localStorage.setItem('keeper_tab', tabName);
  document.querySelectorAll('.nav-btn').forEach(b => b.classList.toggle('active', b.dataset.tab === tabName));
  document.querySelectorAll('.view').forEach(v => v.classList.toggle('active', v.id === `view-${tabName}`));
  renderCurrentTab();
  requestAnimationFrame(resizeAllCharts);
}

function renderPresenceHeader() {
  const dot = document.getElementById('presence-dot');
  const sumEl = document.getElementById('presence-summary');
  const devsEl = document.getElementById('presence-devices');
  const metaEl = document.getElementById('srv-meta');

  if (metaEl && store.status) {
    const c = store.status.counts || {};
    metaEl.textContent = `v${store.status.version} · ${c.devices || 0} 设备 · ${c.assets || 0} 快照`;
  }

  const pc = store.devices.find(d => d.os !== 'android');
  const mob = store.devices.find(d => d.os === 'android');
  const pcAct = pc?.activity_state || 'offline';
  const mobAct = mob?.activity_state || 'offline';
  const pcActive = pcAct === 'active' || pcAct === 'meeting';
  const mobActive = mobAct === 'active';

  const pcShort = !pc ? '无桌面' : pcAct === 'active' ? `电脑活跃 (${pc.last_process || ''})` : pcAct === 'meeting' ? '电脑影音' : pcAct === 'idle' ? '电脑离开待机' : pc.power_state === 'powered_on_agent_stopped' ? '电脑开机未采' : '电脑关机';
  const mobApp = mob?.last_title || mob?.last_process || '';
  const mobShort = !mob ? '无手机' : mobAct === 'active' ? `手机活跃 (${mobApp})` : mobAct === 'standby' ? '手机息屏待机' : '手机离线';

  let summary = `${pcShort} · ${mobShort}`;
  let dotCls = 'offline';
  if (pcActive && mobActive) {
    summary = `双端并行使用 · ${pcShort} / ${mobShort}`;
    dotCls = 'active';
  } else if (pcActive) {
    summary = `正在使用桌面 · ${pcShort}`;
    dotCls = 'active';
  } else if (mobActive) {
    summary = `正在使用手机 · ${mobShort}`;
    dotCls = 'active';
  } else if (pcAct === 'idle' || mobAct === 'standby' || pc?.power_state === 'powered_on_agent_stopped') {
    summary = `暂未操作 · ${pcShort} · ${mobShort}`;
    dotCls = 'standby';
  }

  if (dot) dot.className = `pulse-dot ${dotCls}`;
  if (sumEl) sumEl.textContent = summary;

  if (devsEl) {
    const sleep24 = computeSleep24h(store.sessions24h);
    const sleepSegsTxt = sleep24.segments.length
      ? sleep24.segments.map(s => `${fmtShortClock(s.start)}–${fmtShortClock(s.end)}`).join(', ')
      : '近24小时暂无睡眠标注，点击前往时间轴添加';
    const sleepChipHTML = `
      <button type="button" class="dev-chip" id="sleep-24h-chip" title="${esc(sleepSegsTxt)}">
        ${icon('moon', 12)}
        <span>近24h睡眠</span>
        <span class="subtle num">${sleep24.totalMs > 0 ? fmtDurShort(sleep24.totalMs) : '暂无'}</span>
      </button>
    `;
    devsEl.innerHTML = store.devices.map(d => {
      const isMob = d.os === 'android';
      const act = d.activity_state || 'offline';
      const dCls = act === 'active' || act === 'meeting' ? 'active' : act === 'idle' ? 'idle' : act === 'standby' ? 'standby' : 'offline';
      const sel = store.deviceId === d.id ? 'selected' : '';
      const shortState = act === 'active' ? '活跃' : act === 'meeting' ? '影音' : act === 'idle' ? '闲置' : act === 'standby' ? (d.power_state === 'powered_on_agent_stopped' ? '未采' : '待机') : '离线';
      return `
        <button type="button" class="dev-chip ${sel}" data-dev="${esc(d.id)}" title="${esc(d.activity_summary || d.name)}">
          <span class="dot-sm ${dCls}"></span>
          ${icon(isMob ? 'smartphone' : 'monitor', 12)}
          <span>${esc(d.name)}</span>
          <span class="subtle">${shortState}</span>
        </button>
      `;
    }).join('') + sleepChipHTML;
    devsEl.querySelectorAll('.dev-chip[data-dev]').forEach(btn => {
      btn.onclick = () => selectDevice(store.deviceId === btn.dataset.dev ? '' : btn.dataset.dev);
    });
    const sleepChip = document.getElementById('sleep-24h-chip');
    if (sleepChip) sleepChip.onclick = () => switchTab('timeline');
  }

  // Update segmented device selector in top right
  const seg = document.getElementById('device-seg');
  if (seg) {
    const btns = [
      `<button class="seg-btn ${store.deviceId === '' ? 'active' : ''}" data-dev="">全部</button>`,
      ...store.devices.map(d => {
        const isMob = d.os === 'android';
        return `<button class="seg-btn ${store.deviceId === d.id ? 'active' : ''}" data-dev="${esc(d.id)}">${icon(isMob ? 'smartphone' : 'monitor', 12)} ${isMob ? '手机' : '桌面'}</button>`;
      }),
    ];
    seg.innerHTML = btns.join('');
    seg.querySelectorAll('.seg-btn').forEach(b => {
      b.onclick = () => selectDevice(b.dataset.dev);
    });
  }
}

function selectDevice(devId) {
  store.deviceId = devId || '';
  localStorage.setItem('keeper_device_id', store.deviceId);
  loadAll();
}

const pageCallbacks = {
  switchTab,
  reload: () => loadAll(),
  showError,
  openLightbox: id => openLightboxById(id),
  openBackfill: (s, e, existing = null) => openBackfillModal(s, e, existing),
};

function renderCurrentTab() {
  switch (store.tab) {
    case 'overview':
      renderOverview(pageCallbacks);
      break;
    case 'timeline':
      renderTimeline(pageCallbacks);
      break;
    case 'gallery':
      renderGallery(pageCallbacks);
      break;
    case 'telemetry':
      renderTelemetry();
      break;
    case 'journal':
      renderJournal(pageCallbacks);
      break;
    case 'energy':
      renderEnergy(pageCallbacks);
      break;
    default:
      break;
  }
}

async function loadAll() {
  showError('');
  if (!store.token) {
    openSettingsModal();
    return;
  }

  const { start, end } = rangeFromISO(store.dateISO, store.rangeMode);
  store.fullStartMs = start;
  store.fullEndMs = end;

  try {
    const [status, devRes] = await Promise.all([
      apiFetch('/api/v1/status'),
      apiFetch('/api/v1/devices'),
    ]);
    store.status = status;
    store.devices = devRes.devices || [];

    if (store.deviceId && !store.devices.some(d => d.id === store.deviceId)) {
      store.deviceId = '';
    }

    const dq = store.deviceId ? `&device_id=${encodeURIComponent(store.deviceId)}` : '';
    const sel = deviceById(store.deviceId);
    const isMobOnly = Boolean(sel && sel.os === 'android');
    const isPcOnly = Boolean(sel && sel.os !== 'android');

    const pcDev = store.devices.find(d => d.os !== 'android') || null;
    const mobDev = store.devices.find(d => d.os === 'android') || null;
    const pcDq = pcDev && !store.deviceId ? `&device_id=${encodeURIComponent(pcDev.id)}` : dq;
    const mobDq = mobDev && !store.deviceId ? `&device_id=${encodeURIComponent(mobDev.id)}` : dq;

    const assetFrom = store.assetScope === '30d' ? Math.max(0, end - 30 * 86400 * 1000) : start;
    const now24End = Date.now();
    const now24Start = now24End - 24 * 3600 * 1000;
    const kindQ = store.assetKind ? `&kind=${encodeURIComponent(store.assetKind)}` : '';
    const emptyM = Promise.resolve({ buckets: [] });

    const [
      insightsRes,
      tlRes,
      assetsRes,
      sessionsRes,
      sessions24hRes,
      journalRes,
      iconsRes,
      cpuRes,
      memRes,
      rxRes,
      txRes,
      batLvlRes,
      batTempRes,
      batChgRes,
      scrRes,
      mobRxRes,
      mobTxRes,
    ] = await Promise.all([
      apiFetch(`/api/v1/query/insights?from=${start}&to=${end}&days=7&tz_offset_min=${tzOffsetMin()}${dq}`),
      apiFetch(`/api/v1/query/timeline?from=${start}&to=${end}&merge_gap_sec=60&min_duration_sec=1${dq}`),
      apiFetch(`/api/v1/query/assets?from=${assetFrom}&to=${end}&limit=300&with_annotations=true${kindQ}${dq}`),
      apiFetch(`/api/v1/sessions?from=${start}&to=${end}&limit=200`),
      apiFetch(`/api/v1/sessions?from=${now24Start}&to=${now24End}&limit=200`),
      apiFetch(`/api/v1/journal?from=${start}&to=${end}&limit=50`),
      apiFetch('/api/v1/query/entities?kind=app_info&limit=1000'),
      isMobOnly ? emptyM : apiFetch(`/api/v1/query/metrics?metric=cpu.usage_pct&from=${start}&to=${end}&step=60s${pcDq}`),
      isMobOnly ? emptyM : apiFetch(`/api/v1/query/metrics?metric=mem.usage_pct&from=${start}&to=${end}&step=60s${pcDq}`),
      isMobOnly ? emptyM : apiFetch(`/api/v1/query/metrics?metric=net.rx_bps&from=${start}&to=${end}&step=60s${pcDq}`),
      isMobOnly ? emptyM : apiFetch(`/api/v1/query/metrics?metric=net.tx_bps&from=${start}&to=${end}&step=60s${pcDq}`),
      (!isPcOnly && mobDev) ? apiFetch(`/api/v1/query/metrics?metric=battery.level_pct&from=${start}&to=${end}&step=60s${mobDq}`) : emptyM,
      (!isPcOnly && mobDev) ? apiFetch(`/api/v1/query/metrics?metric=battery.temp_c&from=${start}&to=${end}&step=60s${mobDq}`) : emptyM,
      (!isPcOnly && mobDev) ? apiFetch(`/api/v1/query/metrics?metric=battery.charging&from=${start}&to=${end}&step=60s${mobDq}`) : emptyM,
      (!isPcOnly && mobDev) ? apiFetch(`/api/v1/query/metrics?metric=screen.on&from=${start}&to=${end}&step=60s${mobDq}`) : emptyM,
      (!isPcOnly && mobDev) ? apiFetch(`/api/v1/query/metrics?metric=net.rx_bps&from=${start}&to=${end}&step=60s${mobDq}`) : emptyM,
      (!isPcOnly && mobDev) ? apiFetch(`/api/v1/query/metrics?metric=net.tx_bps&from=${start}&to=${end}&step=60s${mobDq}`) : emptyM,
    ]);

    store.insights = insightsRes.insights || null;
    store.pickupsTotal = insightsRes.pickups_total || 0;
    store.ambientEnergy = insightsRes.ambient_energy || null;
    store.blocks = tlRes.blocks || [];
    store.assets = (assetsRes.assets || []).slice().sort((a, b) => b.captured_at - a.captured_at);
    store.sessions = sessionsRes.sessions || [];
    store.sessions24h = sessions24hRes.sessions || [];
    store.journal = journalRes.entries || [];
    store.metrics = {
      cpu: cpuRes.buckets || [],
      mem: memRes.buckets || [],
      rx: rxRes.buckets || [],
      tx: txRes.buckets || [],
      batLvl: batLvlRes.buckets || [],
      batTemp: batTempRes.buckets || [],
      batChg: batChgRes.buckets || [],
      screenOn: scrRes.buckets || [],
      mobRx: mobRxRes.buckets || [],
      mobTx: mobTxRes.buckets || [],
    };

    store.appIcons.clear();
    store.appLabels.clear();
    for (const ent of (iconsRes.entities || [])) {
      const k = String(ent.external_key || '').toLowerCase();
      if (!k) continue;
      const dp = `${ent.device_id || ''}:${k}`;
      const icoUrl = ent.data_json?.icon_data_url;
      const lbl = ent.data_json?.app_label;
      if (icoUrl) {
        store.appIcons.set(dp, icoUrl);
        if (!store.appIcons.has(k)) store.appIcons.set(k, icoUrl);
      }
      if (lbl) {
        store.appLabels.set(dp, lbl);
        if (!store.appLabels.has(k)) store.appLabels.set(k, lbl);
      }
    }

    zoomTimelineToActive();
    renderPresenceHeader();
    renderCurrentTab();
  } catch (err) {
    showError(err.message);
    if (String(err.message).includes('401')) openSettingsModal();
  }
}

// Modals: Settings, Lightbox, Backfill
function openSettingsModal() {
  document.getElementById('token-input').value = store.token;
  document.getElementById('settings-modal').classList.remove('hidden');
}
function closeSettingsModal() {
  document.getElementById('settings-modal').classList.add('hidden');
}

async function openLightboxById(id) {
  const idx = store.assets.findIndex(a => a.id === id);
  if (idx < 0) return;
  store.lbIndex = idx;
  await renderLightbox();
  document.getElementById('lightbox').classList.remove('hidden');
}

async function renderLightbox() {
  const a = store.assets[store.lbIndex];
  if (!a) return;
  document.getElementById('lb-prev').disabled = store.lbIndex <= 0;
  document.getElementById('lb-next').disabled = store.lbIndex >= store.assets.length - 1;

  const isMob = isMobileDevice(a.device_id);
  const dev = deviceById(a.device_id);
  document.getElementById('lb-title').textContent = `快照 ${store.lbIndex + 1} / ${store.assets.length} · ${new Date(a.captured_at).toLocaleString()}`;
  document.getElementById('lb-meta').innerHTML = `
    <div><strong>设备：</strong>${esc(dev?.name || a.device_id)} (${isMob ? 'Android' : 'Windows'})</div>
    <div><strong>分辨率：</strong><span class="num">${a.width || '?'}×${a.height || '?'} · ${fmtBytes(a.size_bytes)}</span></div>
    <div><strong>存储：</strong>${esc(a.storage_tier)} / ${esc(a.mime_type || a.kind)}</div>
    <div class="subtle num" style="word-break:break-all">ID: ${esc(a.id)}</div>
  `;

  const annEl = document.getElementById('lb-annotations');
  annEl.innerHTML = (a.annotations || []).length
    ? a.annotations.map(n => `<div class="ann-item"><strong>[${esc(n.kind)}]</strong> ${esc(n.content)}</div>`).join('')
    : '<div class="subtle" style="font-size:12px">暂无标注</div>';

  const imgEl = document.getElementById('lb-img');
  imgEl.src = '';
  const url = await fetchImageURL(a.id, false);
  if (url) imgEl.src = url;
}

function toHHMM(ms) {
  const d = new Date(ms);
  const p = n => String(n).padStart(2, '0');
  return `${p(d.getHours())}:${p(d.getMinutes())}`;
}

function parseBackfillTimes(startEl, endEl, baseDateISO) {
  const [y, m, d] = (baseDateISO || todayISO()).split('-').map(Number);
  const [sh, sm] = (startEl.value || '12:00').split(':').map(Number);
  const [eh, em] = (endEl.value || '12:30').split(':').map(Number);
  const startMs = new Date(y, m - 1, d, sh, sm, 0, 0).getTime();
  let endMs = new Date(y, m - 1, d, eh, em, 0, 0).getTime();
  if (endMs <= startMs) {
    // Support overnight labels like 23:30 -> 07:30 next morning
    endMs += 86_400_000;
  }
  return { startMs, endMs };
}

function openBackfillModal(startMs, endMs, existing = null) {
  store.pendingBackfill = { id: existing?.id || '', startMs, endMs };
  const titleHead = document.getElementById('bf-modal-title');
  const delBtn = document.getElementById('bf-delete');
  const titleEl = document.getElementById('bf-title');
  const projEl = document.getElementById('bf-project');
  const tagsEl = document.getElementById('bf-tags');
  const sInput = document.getElementById('bf-start-time');
  const eInput = document.getElementById('bf-end-time');
  const lbl = document.getElementById('bf-range-label');
  if (titleHead) titleHead.textContent = existing ? '编辑 / 删除时间段标签' : '添加时间段标签';
  if (delBtn) delBtn.classList.toggle('hidden', !existing?.id);
  if (titleEl) titleEl.value = existing?.title || '';
  if (projEl) projEl.value = existing?.project || '';
  if (tagsEl) tagsEl.value = Array.isArray(existing?.tags) ? existing.tags.join(',') : '';
  if (sInput) sInput.value = toHHMM(startMs);
  if (eInput) eInput.value = toHHMM(endMs);
  const refreshLabel = () => {
    const { startMs: s, endMs: e } = parseBackfillTimes(sInput, eInput, store.dateISO);
    store.pendingBackfill = { id: existing?.id || '', startMs: s, endMs: e };
    if (lbl) lbl.textContent = `${store.dateISO} · ${fmtClock(s)} – ${fmtClock(e)} (${fmtDur(e - s)})`;
  };
  if (sInput) sInput.onchange = refreshLabel;
  if (eInput) eInput.onchange = refreshLabel;
  refreshLabel();
  document.getElementById('backfill-modal').classList.remove('hidden');
}

function init() {
  hydrateIcons();
  store.dateISO = todayISO();
  const dp = document.getElementById('date-picker');
  dp.value = store.dateISO;
  applyTheme(store.theme);

  // Navigation
  document.querySelectorAll('.nav-btn').forEach(btn => {
    btn.onclick = () => switchTab(btn.dataset.tab);
  });

  // Date & Range controls
  dp.onchange = () => { store.dateISO = dp.value; loadAll(); };
  document.getElementById('btn-prev-day').onclick = () => { store.dateISO = shiftISO(store.dateISO, -1); dp.value = store.dateISO; loadAll(); };
  document.getElementById('btn-next-day').onclick = () => { store.dateISO = shiftISO(store.dateISO, 1); dp.value = store.dateISO; loadAll(); };
  document.getElementById('btn-today').onclick = () => { store.dateISO = todayISO(); dp.value = store.dateISO; loadAll(); };

  document.querySelectorAll('#range-seg .seg-btn').forEach(btn => {
    btn.onclick = () => {
      store.rangeMode = btn.dataset.range;
      document.querySelectorAll('#range-seg .seg-btn').forEach(b => b.classList.toggle('active', b === btn));
      loadAll();
    };
  });

  document.getElementById('btn-refresh').onclick = loadAll;
  const autoBtn = document.getElementById('btn-auto-refresh');
  autoBtn.onclick = () => {
    store.autoRefresh = !store.autoRefresh;
    autoBtn.classList.toggle('active', store.autoRefresh);
    if (store.refreshTimer) clearInterval(store.refreshTimer);
    if (store.autoRefresh) store.refreshTimer = setInterval(loadAll, 30_000);
  };

  // Theme & Settings Modal
  const toggleTheme = () => applyTheme(store.theme === 'dark' ? 'light' : 'dark');
  document.getElementById('btn-theme').onclick = toggleTheme;
  document.getElementById('btn-modal-theme').onclick = toggleTheme;
  document.getElementById('btn-open-settings').onclick = openSettingsModal;
  document.getElementById('btn-mobile-settings').onclick = openSettingsModal;
  document.getElementById('settings-close').onclick = closeSettingsModal;
  document.getElementById('settings-close-bg').onclick = closeSettingsModal;
  document.getElementById('btn-save-token').onclick = () => {
    store.token = document.getElementById('token-input').value.trim();
    localStorage.setItem('keeper_token', store.token);
    closeSettingsModal();
    loadAll();
  };

  // Quick Focus Session
  document.getElementById('btn-session-toggle').onclick = async () => {
    const titleEl = document.getElementById('quick-session-title');
    const icoEl = document.getElementById('session-toggle-ico');
    try {
      if (!store.activeSession) {
        const title = titleEl.value.trim() || '专注会话';
        const res = await apiFetch('/api/v1/sessions/start', {
          method: 'POST',
          body: JSON.stringify({ title, source: 'web' }),
        });
        store.activeSession = res.session;
        titleEl.disabled = true;
        icoEl.innerHTML = icon('square', 13);
      } else {
        await apiFetch('/api/v1/sessions/stop', { method: 'POST', body: '{}' });
        store.activeSession = null;
        titleEl.disabled = false;
        titleEl.value = '';
        icoEl.innerHTML = icon('play', 14);
      }
      loadAll();
    } catch (err) {
      showError(err.message);
    }
  };

  // Lightbox controls
  const closeLB = () => document.getElementById('lightbox').classList.add('hidden');
  document.getElementById('lb-close').onclick = closeLB;
  document.getElementById('lightbox-close-bg').onclick = closeLB;
  document.getElementById('lb-prev').onclick = () => { if (store.lbIndex > 0) { store.lbIndex--; renderLightbox(); } };
  document.getElementById('lb-next').onclick = () => { if (store.lbIndex < store.assets.length - 1) { store.lbIndex++; renderLightbox(); } };
  document.getElementById('lb-copy-uri').onclick = () => {
    const a = store.assets[store.lbIndex];
    if (a) navigator.clipboard?.writeText(`keeper://asset/${a.id}`);
  };
  document.getElementById('lb-ann-save').onclick = async () => {
    const a = store.assets[store.lbIndex];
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

  // Backfill modal controls
  const closeBF = () => document.getElementById('backfill-modal').classList.add('hidden');
  document.getElementById('bf-close').onclick = closeBF;
  document.getElementById('bf-close-bg').onclick = closeBF;
  document.querySelectorAll('#bf-presets .ref-chip').forEach(btn => {
    btn.onclick = () => {
      document.getElementById('bf-title').value = btn.dataset.title || '';
      if (btn.dataset.tag) document.getElementById('bf-tags').value = btn.dataset.tag;
    };
  });
  document.getElementById('bf-delete').onclick = async () => {
    const id = store.pendingBackfill?.id;
    if (!id) return;
    try {
      await apiFetch(`/api/v1/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' });
      closeBF();
      loadAll();
    } catch (err) {
      showError(err.message);
    }
  };
  document.getElementById('bf-save').onclick = async () => {
    const sInput = document.getElementById('bf-start-time');
    const eInput = document.getElementById('bf-end-time');
    const { startMs, endMs } = parseBackfillTimes(sInput, eInput, store.dateISO);
    const title = document.getElementById('bf-title').value.trim();
    if (!title) return;
    const project = document.getElementById('bf-project').value.trim();
    const tags = document.getElementById('bf-tags').value.split(',').map(s => s.trim()).filter(Boolean);
    const body = {
      title,
      project,
      tags,
      start_at: startMs,
      end_at: endMs,
      source: 'web_timeline',
    };
    if (store.pendingBackfill?.id) body.id = store.pendingBackfill.id;
    try {
      await apiFetch('/api/v1/sessions/backfill', {
        method: 'POST',
        body: JSON.stringify(body),
      });
      closeBF();
      document.getElementById('bf-title').value = '';
      document.getElementById('bf-project').value = '';
      document.getElementById('bf-tags').value = '';
      loadAll();
    } catch (err) {
      showError(err.message);
    }
  };

  // Keyboard shortcuts for Lightbox
  window.addEventListener('keydown', e => {
    if (document.getElementById('lightbox').classList.contains('hidden')) return;
    if (e.key === 'Escape') closeLB();
    if (e.key === 'ArrowLeft' && store.lbIndex > 0) { store.lbIndex--; renderLightbox(); }
    if (e.key === 'ArrowRight' && store.lbIndex < store.assets.length - 1) { store.lbIndex++; renderLightbox(); }
  });

  switchTab(store.tab);
  if (store.token) {
    loadAll();
  } else {
    openSettingsModal();
  }
}

init();
