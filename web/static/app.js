const state = {
  token: localStorage.getItem('keeper_token') || '',
  deviceId: '',
  devices: [],
  blocks: [],
  sessions: [],
  assets: [],
  appIcons: new Map(),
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

function appIconHTML(processName) {
  const url = state.appIcons.get(String(processName || '').toLowerCase());
  if (!url) return `<span style="color:${colorFor(processName)}">●</span>`;
  return `<img class="app-icon" src="${url}" alt="" />`;
}

function showError(msg) {
  const el = document.getElementById('error-banner');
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

async function loadAll() {
  showError('');
  if (!document.getElementById('token-input').value.trim()) {
    showError('请在右上角输入 Bearer Token 后点击刷新。');
    return;
  }

  const { start, end } = getSelectedRange();
  state.fullStartMs = start;
  state.fullEndMs = end;
  state.viewStartMs = start;
  state.viewEndMs = end;

  const devEl = document.getElementById('device-filter');
  state.deviceId = devEl ? devEl.value : '';
  const dq = state.deviceId ? `&device_id=${encodeURIComponent(state.deviceId)}` : '';
  const selectedDev = state.devices.find(d => d.id === state.deviceId);
  const isAndroid = selectedDev && selectedDev.os === 'android';
  const m1Metric = isAndroid ? 'battery.level_pct' : 'cpu.usage_pct';
  const m2Metric = isAndroid ? 'battery.temp_c' : 'mem.usage_pct';
  const m2Unit = isAndroid ? '°C' : '%';
  const m1Title = document.getElementById('metric1-title');
  const m2Title = document.getElementById('metric2-title');
  if (m1Title) m1Title.textContent = isAndroid ? '电池电量 (%)' : 'CPU 使用率 (%)';
  if (m2Title) m2Title.textContent = isAndroid ? '电池温度 (°C)' : '内存使用率 (%)';

  try {
    const [status, devRes, overview, tl, sumApps, sumDocs, sumHours, assetsRes, sessionsRes, journalRes, iconsRes, cpuRes, memRes, rxRes, txRes] =
      await Promise.all([
        apiFetch('/api/v1/status'),
        apiFetch('/api/v1/devices'),
        apiFetch(`/api/v1/query/overview?from=${start}&to=${end}${dq}`),
        apiFetch(`/api/v1/query/timeline?from=${start}&to=${end}&merge_gap_sec=60&min_duration_sec=1${dq}`),
        apiFetch(`/api/v1/query/summary?from=${start}&to=${end}&group_by=process${dq}`),
        apiFetch(`/api/v1/query/summary?from=${start}&to=${end}&group_by=document${dq}`),
        apiFetch(`/api/v1/query/summary?from=${start}&to=${end}&group_by=hour${dq}`),
        apiFetch(`/api/v1/query/assets?kind=screenshot&from=${start}&to=${end}&limit=300&with_annotations=true${dq}`),
        apiFetch(`/api/v1/sessions?from=${start}&to=${end}&limit=200`),
        apiFetch(`/api/v1/journal?from=${start}&to=${end}&limit=50`),
        apiFetch(`/api/v1/query/entities?kind=app_info&limit=200`),
        apiFetch(`/api/v1/query/metrics?metric=${m1Metric}&from=${start}&to=${end}&step=60s${dq}`),
        apiFetch(`/api/v1/query/metrics?metric=${m2Metric}&from=${start}&to=${end}&step=60s${dq}`),
        apiFetch(`/api/v1/query/metrics?metric=net.rx_bps&from=${start}&to=${end}&step=60s${dq}`),
        apiFetch(`/api/v1/query/metrics?metric=net.tx_bps&from=${start}&to=${end}&step=60s${dq}`),
      ]);

    state.devices = devRes.devices || [];
    if (devEl) {
      const prev = state.deviceId;
      devEl.innerHTML = '<option value="">全部设备</option>' +
        state.devices.map(d => `<option value="${esc(d.id)}">${esc(d.name)} (${esc(d.os)})</option>`).join('');
      devEl.value = prev;
    }

    state.appIcons.clear();
    for (const ent of (iconsRes.entities || [])) {
      if (state.deviceId && ent.device_id && ent.device_id !== state.deviceId) continue;
      const iconUrl = ent.data_json && ent.data_json.icon_data_url;
      if (iconUrl && ent.external_key) {
        state.appIcons.set(String(ent.external_key).toLowerCase(), iconUrl);
      }
    }

    renderStatus(status);
    renderKPIs(overview.overview || {});
    state.blocks = tl.blocks || [];
    state.sessions = sessionsRes.sessions || [];
    state.assets = (assetsRes.assets || []).slice().sort((a, b) => b.captured_at - a.captured_at);

    zoomToActiveRange();
    renderBars('chart-apps', sumApps.buckets || [], 10);
    renderBars('chart-docs', sumDocs.buckets || [], 10);
    renderHourlyChart(sumHours.buckets || []);
    renderTimelineTable(state.blocks);
    renderScreenshotsGallery(state.assets);
    renderMetricChart('chart-cpu', 'cpu-stats', cpuRes.buckets || [], '%', 1, '#38bdf8');
    renderMetricChart('chart-mem', 'mem-stats', memRes.buckets || [], m2Unit, 1, '#a855f7');
    renderMetricChart('chart-rx', 'rx-stats', rxRes.buckets || [], ' KB/s', 1 / 1024, '#22c55e');
    renderMetricChart('chart-tx', 'tx-stats', txRes.buckets || [], ' KB/s', 1 / 1024, '#f59e0b');
    renderSessionsList(state.sessions);
    renderJournalList(journalRes.entries || []);
    const eFrame = document.getElementById('energy-frame');
    if (eFrame && eFrame.contentWindow) {
      eFrame.contentWindow.location.reload();
    }
  } catch (err) {
    showError(err.message);
  }
}

function renderStatus(st) {
  document.getElementById('srv-status-badge').textContent = `在线 · v${st.version}`;
  const c = st.counts || {};
  document.getElementById('db-mini-counts').textContent =
    `事件 ${c.window_events || 0} · 截图 ${c.assets || 0} · 指标 ${c.metric_samples || 0}`;
}

function renderKPIs(ov) {
  document.getElementById('kpi-active').textContent = fmtDur(ov.active_ms || 0);
  document.getElementById('kpi-events-cnt').textContent = `${ov.event_count || 0} 条原始活动`;
  document.getElementById('kpi-meeting').textContent = fmtDur(ov.meeting_ms || 0);
  document.getElementById('kpi-idle').textContent = fmtDur(ov.idle_ms || 0);
  document.getElementById('kpi-activity').textContent = `${Math.round(ov.avg_activity_pct || 0)}%`;
  document.getElementById('kpi-shots').textContent = `${ov.screenshot_count || 0} 张`;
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
      if (a.captured_at < minT) minT = a.captured_at;
      if (a.captured_at > maxT) maxT = a.captured_at;
    }
    const pad = Math.max(15 * 60 * 1000, Math.round((maxT - minT) * 0.06));
    state.viewStartMs = Math.max(state.fullStartMs, minT - pad);
    state.viewEndMs = Math.min(state.fullEndMs, maxT + pad);
  }
  renderMultiTrackTimeline();
}

function renderMultiTrackTimeline() {
  const vStart = state.viewStartMs;
  const vEnd = Math.max(vStart + 60_000, state.viewEndMs);
  const span = vEnd - vStart;

  // Time axis ticks (8 divisions)
  const axisEl = document.getElementById('time-axis');
  axisEl.innerHTML = '';
  for (let i = 0; i <= 8; i++) {
    const t = vStart + (span * i) / 8;
    const tick = document.createElement('div');
    tick.className = 'axis-tick';
    tick.style.left = `${(i / 8) * 100}%`;
    tick.textContent = fmtShortClock(t);
    axisEl.appendChild(tick);
  }

  const laneUsage = document.getElementById('lane-usage');
  const laneApps = document.getElementById('lane-apps');
  const laneDocs = document.getElementById('lane-docs');
  const laneSessions = document.getElementById('lane-sessions');
  laneUsage.innerHTML = '';
  laneApps.innerHTML = '';
  laneDocs.innerHTML = '';
  laneSessions.innerHTML = '';

  const place = (lane, sMs, eMs, bg, label, tooltip) => {
    const cs = Math.max(vStart, sMs);
    const ce = Math.min(vEnd, eMs);
    if (ce <= cs) return;
    const leftPct = ((cs - vStart) / span) * 100;
    const widthPct = Math.max(0.25, ((ce - cs) / span) * 100);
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
    // Track 1: Usage
    const usageColor = b.in_meeting ? '#3b82f6' : b.is_idle ? '#475569' : '#22c55e';
    const usageLbl = b.in_meeting ? 'Meeting' : b.is_idle ? 'Away' : 'Active';
    place(laneUsage, b.start_at, b.end_at, usageColor, usageLbl, `${usageLbl} · ${timeTip}`);

    if (!b.is_idle) {
      // Track 2: Apps
      place(
        laneApps,
        b.start_at,
        b.end_at,
        colorFor(b.process_name),
        b.process_name,
        `${b.process_name}\n${b.sample_title || ''}\n${timeTip}`,
      );
      // Track 3: Documents / Domains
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
  const laneOffset = 106; // 96px label + padding

  const ratioFromClientX = clientX => {
    const rect = area.getBoundingClientRect();
    const laneWidth = Math.max(1, rect.width - laneOffset - 10);
    return Math.min(1, Math.max(0, (clientX - rect.left - laneOffset) / laneWidth));
  };

  area.addEventListener('mousemove', async e => {
    const ratio = ratioFromClientX(e.clientX);
    const laneWidth = Math.max(1, area.getBoundingClientRect().width - laneOffset - 10);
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
    const blk = findBlockAt(ts);
    const asset = findNearestAsset(ts);

    const metaEl = document.getElementById('preview-meta');
    metaEl.innerHTML = `
      <div><strong>时刻：</strong>${fmtClock(ts)}</div>
      <div><strong>应用：</strong><span class="app-cell">${blk ? appIconHTML(blk.process_name) + ' ' + esc(blk.process_name) : '<span class="muted">无记录</span>'}</span></div>
      <div><strong>上下文：</strong>${blk ? esc(blk.document || blk.domain || blk.sample_title || '-') : '-'}</div>
    `;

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
  });

  area.addEventListener('mouseleave', () => {
    cursorEl.classList.add('hidden');
  });

  area.addEventListener('mousedown', e => {
    if (e.button !== 0) return;
    state.dragStartRatio = ratioFromClientX(e.clientX);
  });

  window.addEventListener('mouseup', e => {
    if (state.dragStartRatio === null) return;
    const endRatio = ratioFromClientX(e.clientX);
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
      return `
        <div>
          <div class="bar-item-head">
            <span class="bar-item-name" title="${esc(b.key)}">${elId === 'chart-apps' ? appIconHTML(b.key) : ''}${esc(b.key)}</span>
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
      const ctx = b.document || b.domain || b.sample_title || '-';
      return `
        <tr>
          <td>${fmtClock(b.start_at)} - ${fmtClock(b.end_at)}</td>
          <td><span class="app-cell">${appIconHTML(b.process_name)} ${esc(b.process_name)}</span></td>
          <td>${esc(ctx)}</td>
          <td>${fmtDur(b.duration_ms)}</td>
          <td>${tags || '-'}</td>
        </tr>
      `;
    })
    .join('');

  el.innerHTML = `
    <table>
      <thead><tr><th>时间段</th><th>应用</th><th>文档 / 域名 / 标题</th><th>时长</th><th>自动标签</th></tr></thead>
      <tbody>${rows}</tbody>
    </table>
  `;
}

function renderScreenshotsGallery(assets) {
  document.getElementById('gallery-count').textContent = `${assets.length} 张`;
  const grid = document.getElementById('screenshots-grid');
  grid.innerHTML = '';
  if (!assets.length) {
    grid.innerHTML = '<div class="muted small">该时间段暂无截图</div>';
    return;
  }

  const ordered = assets;
  for (const a of ordered) {
    const card = document.createElement('div');
    card.className = 'shot-card';

    const img = document.createElement('img');
    img.className = 'shot-thumb';
    img.alt = a.id;
    img.onclick = () => openLightboxById(a.id);
    fetchImageURL(a.id, true).then(u => { if (u) img.src = u; });

    const info = document.createElement('div');
    info.className = 'shot-info';
    const annCnt = (a.annotations || []).length;
    info.innerHTML = `
      <div class="shot-row">
        <strong>${fmtClock(a.captured_at)}</strong>
        <span class="muted">${a.width || '?'}×${a.height || '?'}</span>
      </div>
      <div class="shot-row muted">
        <span>${esc(a.storage_tier)} · ${(a.size_bytes / 1024).toFixed(0)} KB</span>
        <span>${annCnt > 0 ? '🏷 ' + annCnt : ''}</span>
      </div>
    `;
    card.appendChild(img);
    card.appendChild(info);
    grid.appendChild(card);
  }
}

function renderMetricChart(elId, statsId, buckets, unit, scale, strokeColor) {
  const el = document.getElementById(elId);
  const statsEl = document.getElementById(statsId);
  if (!buckets.length) {
    statsEl.textContent = '暂无数据';
    el.innerHTML = '<div class="muted small">暂无采样</div>';
    return;
  }

  const vals = buckets.map(b => b.avg * scale);
  const minV = Math.min(...vals);
  const maxV = Math.max(...vals, 1e-6);
  const avgV = vals.reduce((a, b) => a + b, 0) / vals.length;
  statsEl.textContent = `min ${minV.toFixed(1)}${unit} · avg ${avgV.toFixed(1)}${unit} · max ${maxV.toFixed(1)}${unit}`;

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
  document.getElementById('lb-title').textContent = `截图 ${state.lbIndex + 1} / ${state.assets.length} · ${fmtClock(a.captured_at)}`;
  document.getElementById('lb-meta').innerHTML = `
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
  // Init date & token
  const now = new Date();
  const pad2 = n => String(n).padStart(2, '0');
  document.getElementById('date-picker').value =
    `${now.getFullYear()}-${pad2(now.getMonth() + 1)}-${pad2(now.getDate())}`;
  document.getElementById('token-input').value = state.token;

  // Navigation tabs
  document.querySelectorAll('.nav-item').forEach(btn => {
    btn.addEventListener('click', () => {
      document.querySelectorAll('.nav-item').forEach(b => b.classList.remove('active'));
      document.querySelectorAll('.tab-panel').forEach(p => p.classList.remove('active'));
      btn.classList.add('active');
      document.getElementById('tab-' + btn.dataset.tab).classList.add('active');
    });
  });

  document.getElementById('btn-refresh').onclick = loadAll;
  document.getElementById('date-picker').onchange = loadAll;
  document.getElementById('range-mode').onchange = loadAll;
  const devFilterEl = document.getElementById('device-filter');
  if (devFilterEl) devFilterEl.onchange = loadAll;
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

  // Focus Session Toggle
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

  // Save Journal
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

  // Lightbox controls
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

  // Backfill modal controls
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
