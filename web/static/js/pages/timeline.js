import { store, isMobileDevice, resolveApp, fetchImageURL, deviceById } from '../api.js';
import { icon } from '../icons.js';
import { esc, fmtDur, fmtDurShort, fmtClock, fmtShortClock, colorFor } from '../utils.js';

let ledgerQuery = '';
let dragStartRatio = null;
let lastDragAt = 0;
let activeCallbacks = null;

export function zoomTimelineToActive() {
  if (!store.blocks.length && !store.assets.length) {
    store.viewStartMs = store.fullStartMs;
    store.viewEndMs = store.fullEndMs;
    return;
  }
  let minT = Infinity;
  let maxT = -Infinity;
  for (const b of store.blocks) {
    if (b.start_at < minT) minT = b.start_at;
    if (b.end_at > maxT) maxT = b.end_at;
  }
  for (const a of store.assets) {
    if (a.captured_at >= store.fullStartMs && a.captured_at <= store.fullEndMs) {
      if (a.captured_at < minT) minT = a.captured_at;
      if (a.captured_at > maxT) maxT = a.captured_at;
    }
  }
  if (!Number.isFinite(minT) || !Number.isFinite(maxT)) {
    store.viewStartMs = store.fullStartMs;
    store.viewEndMs = store.fullEndMs;
    return;
  }
  const pad = Math.max(15 * 60 * 1000, Math.round((maxT - minT) * 0.06));
  store.viewStartMs = Math.max(store.fullStartMs, minT - pad);
  store.viewEndMs = Math.min(store.fullEndMs, maxT + pad);
}

export function renderTimeline(callbacks) {
  activeCallbacks = callbacks;
  const root = document.getElementById('timeline-root');
  if (!root) return;

  const selectedDev = deviceById(store.deviceId);
  const hasDesktop = store.blocks.some(b => !isMobileDevice(b.device_id));
  const hasMobile = store.blocks.some(b => isMobileDevice(b.device_id));
  const showDesktop = !selectedDev ? (hasDesktop || !hasMobile) : selectedDev.os !== 'android';
  const showMobile = !selectedDev ? (hasMobile || store.devices.some(d => d.os === 'android')) : selectedDev.os === 'android';

  root.innerHTML = `
    <section class="studio-stage">
      <div>
        <div class="pane-head">
          <div class="pane-title">
            ${icon('gantt-chart', 15)}
            <span>双端多轨交互时间轴</span>
            <span class="subtle" style="font-weight:400;font-size:11.5px">划过或点击联动预览快照 · 鼠标拖拽可补录专注会话</span>
          </div>
          <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
            <button class="ghost-btn sm" id="tl-btn-add-label">${icon('plus', 13)} 添加标签时段</button>
            <div class="segmented">
              <button class="seg-btn" id="tl-btn-fit">聚焦活跃</button>
              <button class="seg-btn" id="tl-btn-24h">全天 24h</button>
            </div>
          </div>
        </div>

        <div class="tracks-canvas" id="tracks-canvas">
          <div class="time-ruler" id="time-ruler"></div>
          <div class="lane-row">
            <div class="lane-name">${icon('activity', 12)} 状态轨</div>
            <div class="lane-bar" id="lane-usage"></div>
          </div>
          <div class="lane-row ${showDesktop ? '' : 'hidden'}">
            <div class="lane-name">${icon('monitor', 12)} 桌面应用</div>
            <div class="lane-bar" id="lane-desktop"></div>
          </div>
          <div class="lane-row ${showMobile ? '' : 'hidden'}">
            <div class="lane-name">${icon('smartphone', 12)} 手机应用</div>
            <div class="lane-bar" id="lane-mobile"></div>
          </div>
          <div class="lane-row">
            <div class="lane-name">${icon('book-open', 12)} 文档域名</div>
            <div class="lane-bar" id="lane-docs"></div>
          </div>
          <div class="lane-row">
            <div class="lane-name">${icon('tag', 12)} 标签 Sessions</div>
            <div class="lane-bar" id="lane-sessions" title="点击或拖拽标签轨，快速标注吃饭、睡觉等活动时段"></div>
          </div>
          <div class="scrub-line hidden" id="scrub-line"></div>
          <div class="drag-box hidden" id="drag-box"></div>
        </div>
      </div>

      <aside class="inspector-box">
        <div class="section-micro">时刻快照与双端状态还原</div>
        <div class="inspector-frame" id="inspector-frame">
          <span class="subtle" style="font-size:12px">移动光标或点击左侧轨道预览</span>
        </div>
        <div class="inspector-meta" id="inspector-meta">
          <div class="subtle">悬停任意时间点查看当时电脑是否开机、手机是否活跃以及对应截图。</div>
        </div>
      </aside>
    </section>

    <section class="panel-clean">
      <div class="ledger-head">
        <div class="pane-title">
          ${icon('layers', 15)}
          <span>降噪活动明细表</span>
          <span class="badge neutral num" id="ledger-count">0</span>
        </div>
        <div class="search-box">
          ${icon('search', 14)}
          <input id="ledger-search" type="search" value="${esc(ledgerQuery)}" placeholder="搜索应用、标题、域名…" />
        </div>
      </div>
      <div class="ledger-table-wrap" id="ledger-table-wrap"></div>
    </section>
  `;

  paintTracks();
  paintLedger();
  bindTrackInteraction(callbacks);

  document.getElementById('tl-btn-fit').onclick = () => {
    zoomTimelineToActive();
    paintTracks();
  };
  document.getElementById('tl-btn-24h').onclick = () => {
    store.viewStartMs = store.fullStartMs;
    store.viewEndMs = store.fullEndMs;
    paintTracks();
  };
  const addLabelBtn = document.getElementById('tl-btn-add-label');
  if (addLabelBtn) {
    addLabelBtn.onclick = () => {
      const now = Date.now();
      const sMs = now >= store.fullStartMs && now <= store.fullEndMs
        ? now - 30 * 60_000
        : Math.round((store.viewStartMs + store.viewEndMs) / 2) - 15 * 60_000;
      callbacks?.openBackfill?.(Math.max(store.fullStartMs, sMs), Math.min(store.fullEndMs, sMs + 30 * 60_000));
    };
  }
  const searchInput = document.getElementById('ledger-search');
  if (searchInput) {
    searchInput.oninput = e => {
      ledgerQuery = e.target.value;
      paintLedger();
    };
  }
}

function paintTracks() {
  const vStart = store.viewStartMs;
  const vEnd = Math.max(vStart + 60_000, store.viewEndMs);
  const span = vEnd - vStart;

  const ruler = document.getElementById('time-ruler');
  if (!ruler) return;
  ruler.innerHTML = '';
  for (let i = 0; i <= 6; i++) {
    const t = vStart + (span * i) / 6;
    const tick = document.createElement('div');
    tick.className = 'ruler-tick num';
    tick.style.left = `${(i / 6) * 100}%`;
    tick.textContent = fmtShortClock(t);
    ruler.appendChild(tick);
  }

  const laneUsage = document.getElementById('lane-usage');
  const laneDesktop = document.getElementById('lane-desktop');
  const laneMobile = document.getElementById('lane-mobile');
  const laneDocs = document.getElementById('lane-docs');
  const laneSessions = document.getElementById('lane-sessions');
  [laneUsage, laneDesktop, laneMobile, laneDocs, laneSessions].forEach(el => { if (el) el.innerHTML = ''; });

  const renderSeg = (lane, cs, ce, bg, label, tooltip, longLabel = null) => {
    const leftPct = ((cs - vStart) / span) * 100;
    const widthPct = ((ce - cs) / span) * 100;
    const segPx = (widthPct / 100) * (lane.clientWidth || 720);
    const el = document.createElement('div');
    el.className = 'tl-seg';
    el.style.left = `${leftPct}%`;
    el.style.width = `${widthPct}%`;
    el.style.background = bg;
    if (longLabel && segPx >= 78) {
      el.classList.add('has-text');
      el.textContent = longLabel;
    } else if (segPx >= 28) {
      el.classList.add('has-text');
      el.textContent = label;
    }
    el.title = tooltip;
    lane.appendChild(el);
    return el;
  };

  const renderCoalescedLane = (lane, rawItems, minPx = 2) => {
    if (!lane || !rawItems.length) return;
    const lanePx = lane.clientWidth || 720;
    const minDurMs = (minPx / lanePx) * span;

    // 1. Clip to viewport & sort chronologically
    const clipped = [];
    for (const it of rawItems) {
      const cs = Math.max(vStart, it.start);
      const ce = Math.min(vEnd, it.end);
      if (ce > cs) clipped.push({ ...it, start: cs, end: ce });
    }
    if (!clipped.length) return;
    clipped.sort((a, b) => a.start - b.start);

    // 2. Merge adjacent same-key segments across sub-pixel gaps
    const merged = [];
    for (const it of clipped) {
      const prev = merged[merged.length - 1];
      if (prev && prev.key === it.key && it.start - prev.end <= minDurMs) {
        if (it.end > prev.end) prev.end = it.end;
      } else {
        merged.push({ ...it });
      }
    }

    // 3. Absorb ultra-short (< minPx) segments into touching left/right neighbor, else drop
    const kept = [];
    for (let i = 0; i < merged.length; i++) {
      const cur = merged[i];
      if (cur.end - cur.start >= minDurMs) {
        kept.push(cur);
        continue;
      }
      const prev = kept[kept.length - 1];
      const next = merged[i + 1];
      if (prev && cur.start - prev.end <= minDurMs) {
        prev.end = Math.max(prev.end, cur.end);
      } else if (next && next.start - cur.end <= minDurMs) {
        next.start = Math.min(next.start, cur.start);
      }
      // else isolated sliver below minPx: skip drawing
    }

    // 4. Final pass to merge any newly adjacent identical-key blocks
    const finalItems = [];
    for (const it of kept) {
      const prev = finalItems[finalItems.length - 1];
      if (prev && prev.key === it.key && it.start - prev.end <= minDurMs) {
        prev.end = Math.max(prev.end, it.end);
      } else {
        finalItems.push(it);
      }
    }

    for (const it of finalItems) {
      const dur = it.end - it.start;
      const tip = `${it.tipPrefix}\n${fmtClock(it.start)} – ${fmtClock(it.end)} (${fmtDur(dur)})`;
      renderSeg(lane, it.start, it.end, it.bg, it.label, tip);
    }
  };

  const usageItems = [];
  const desktopItems = [];
  const mobileItems = [];
  const docItems = [];

  for (const b of store.blocks) {
    const uCol = b.in_meeting ? '#3b82f6' : b.is_idle ? '#52525b' : '#10b981';
    const uLbl = b.in_meeting ? '影音/会议' : b.is_idle ? '空闲离开' : '活跃';
    usageItems.push({
      key: uLbl,
      start: b.start_at,
      end: b.end_at,
      bg: uCol,
      label: uLbl,
      tipPrefix: uLbl,
    });

    if (!b.is_idle) {
      const app = resolveApp(b.process_name, b.device_id, b.sample_title);
      const target = isMobileDevice(b.device_id) ? mobileItems : desktopItems;
      target.push({
        key: app.raw,
        start: b.start_at,
        end: b.end_at,
        bg: colorFor(b.process_name),
        label: app.label,
        tipPrefix: `${app.label} (${app.raw})${b.sample_title ? '\n' + b.sample_title : ''}`,
      });

      const docLbl = b.document || b.domain || '';
      if (docLbl) {
        docItems.push({
          key: docLbl,
          start: b.start_at,
          end: b.end_at,
          bg: colorFor('doc:' + docLbl),
          label: docLbl,
          tipPrefix: docLbl,
        });
      }
    }
  }

  renderCoalescedLane(laneUsage, usageItems, 2);
  renderCoalescedLane(laneDesktop, desktopItems, 2);
  renderCoalescedLane(laneMobile, mobileItems, 2);
  renderCoalescedLane(laneDocs, docItems, 2);

  for (const s of store.sessions) {
    const endMs = s.end_at || Date.now();
    const cs = Math.max(vStart, s.start_at);
    const ce = Math.min(vEnd, endMs);
    if (ce <= cs) continue;
    const lanePx = laneSessions ? (laneSessions.clientWidth || 720) : 720;
    if (((ce - cs) / span) * lanePx < 1.5) continue;
    const durStr = fmtDurShort(Math.max(0, endMs - s.start_at));
    const longLabel = `${s.title} · ${durStr}`;
    const el = renderSeg(
      laneSessions,
      cs,
      ce,
      colorFor('session:' + s.title),
      s.title,
      `${s.title} (${s.source}) · ${durStr}\n${fmtClock(s.start_at)} – ${fmtClock(endMs)}\n点击编辑或删除`,
      longLabel,
    );
    if (el) {
      el.style.cursor = 'pointer';
      el.onclick = e => {
        e.stopPropagation();
        if (Date.now() - lastDragAt < 400) return;
        activeCallbacks?.openBackfill?.(s.start_at, endMs, s);
      };
    }
  }
}

function paintLedger() {
  const wrap = document.getElementById('ledger-table-wrap');
  const cntEl = document.getElementById('ledger-count');
  if (!wrap) return;
  const q = ledgerQuery.trim().toLowerCase();
  const filtered = store.blocks
    .slice()
    .reverse()
    .filter(b => {
      if (!q) return true;
      const app = resolveApp(b.process_name, b.device_id, b.sample_title);
      const hay = `${app.label} ${b.process_name} ${b.document || ''} ${b.domain || ''} ${b.sample_title || ''} ${(b.auto_tags || []).join(' ')}`.toLowerCase();
      return hay.includes(q);
    });

  if (cntEl) cntEl.textContent = `${filtered.length} 条`;
  if (!filtered.length) {
    wrap.innerHTML = `<div class="muted" style="padding:14px 4px">没有匹配的活动记录</div>`;
    return;
  }

  const rows = filtered.slice(0, 180).map(b => {
    const app = resolveApp(b.process_name, b.device_id, b.sample_title);
    const isMob = isMobileDevice(b.device_id);
    const dev = deviceById(b.device_id);
    const devBadge = `<span class="badge ${isMob ? 'green' : 'indigo'}">${icon(isMob ? 'smartphone' : 'monitor', 11)} ${esc(dev?.name || b.device_id)}</span>`;
    const ico = app.iconUrl
      ? `<img class="app-icon-img" style="width:16px;height:16px" src="${app.iconUrl}" alt="" />`
      : `<span class="dot-sm" style="background:${colorFor(b.process_name)}"></span>`;
    const ctx = b.document || b.domain || (b.sample_title && b.sample_title !== app.label ? b.sample_title : app.raw);
    const statusTxt = b.is_idle ? '空闲离开' : b.in_meeting ? '影音/会议' : '活跃';
    return `
      <tr>
        <td class="num" style="white-space:nowrap">${fmtClock(b.start_at)} – ${fmtClock(b.end_at)}</td>
        <td>${devBadge}</td>
        <td><span style="display:inline-flex;align-items:center;gap:6px" title="${esc(app.raw)}">${ico}<strong>${esc(app.label)}</strong></span></td>
        <td class="muted">${esc(ctx)}</td>
        <td class="num" style="white-space:nowrap">${fmtDur(b.duration_ms)}</td>
        <td><span class="badge neutral">${statusTxt}</span></td>
      </tr>
    `;
  }).join('');

  wrap.innerHTML = `
    <table class="ledger">
      <thead><tr><th>时间段</th><th>设备</th><th>应用</th><th>文档 / 上下文</th><th>时长</th><th>状态</th></tr></thead>
      <tbody>${rows}</tbody>
    </table>
  `;
}

function nearestMetric(buckets, ts, maxGapMs) {
  let best = null;
  let bestDiff = maxGapMs;
  for (const b of (buckets || [])) {
    const d = Math.abs(b.bucket_ts - ts);
    if (d <= bestDiff) { bestDiff = d; best = b; }
  }
  return best;
}

function nearestAsset(ts) {
  let best = null;
  let bestDiff = Infinity;
  for (const a of store.assets) {
    const d = Math.abs(a.captured_at - ts);
    if (d < bestDiff) { bestDiff = d; best = a; }
  }
  return best;
}

function bindTrackInteraction(callbacks) {
  const area = document.getElementById('tracks-canvas');
  const cursorEl = document.getElementById('scrub-line');
  const dragEl = document.getElementById('drag-box');
  if (!area) return;

  const calc = clientX => {
    const rect = area.getBoundingClientRect();
    const lbl = area.querySelector('.lane-row:not(.hidden) .lane-name');
    const offset = (lbl ? lbl.getBoundingClientRect().width : 92) + 12;
    const width = Math.max(1, rect.width - offset - 12);
    return { ratio: Math.min(1, Math.max(0, (clientX - rect.left - offset) / width)), offset, width };
  };

  const inspectAt = async clientX => {
    const { ratio, offset, width } = calc(clientX);
    cursorEl.style.left = `${offset + ratio * width}px`;
    cursorEl.classList.remove('hidden');

    if (dragStartRatio !== null) {
      const r0 = Math.min(dragStartRatio, ratio);
      const r1 = Math.max(dragStartRatio, ratio);
      dragEl.style.left = `${offset + r0 * width}px`;
      dragEl.style.width = `${Math.max(2, (r1 - r0) * width)}px`;
      dragEl.classList.remove('hidden');
    }

    const ts = store.viewStartMs + ratio * (store.viewEndMs - store.viewStartMs);
    const pcBlk = store.blocks.find(b => !isMobileDevice(b.device_id) && ts >= b.start_at && ts <= b.end_at) || null;
    const mobBlk = store.blocks.find(b => isMobileDevice(b.device_id) && ts >= b.start_at && ts <= b.end_at) || null;
    const cpuNear = nearestMetric(store.metrics.cpu, ts, 3 * 60 * 1000);
    const batNear = nearestMetric(store.metrics.batLvl, ts, 5 * 60 * 1000);

    const pcLine = pcBlk
      ? (pcBlk.in_meeting ? `影音/会议 · ${resolveApp(pcBlk.process_name, pcBlk.device_id, pcBlk.sample_title).label}`
        : pcBlk.is_idle ? '开机闲置离开'
          : `活跃使用 · ${resolveApp(pcBlk.process_name, pcBlk.device_id, pcBlk.sample_title).label}`)
      : (cpuNear ? `开机运行 (CPU ${cpuNear.avg.toFixed(0)}%)` : '关机或未开机');

    const mobLine = mobBlk
      ? (mobBlk.is_idle ? '息屏待机' : `亮屏使用 · ${resolveApp(mobBlk.process_name, mobBlk.device_id, mobBlk.sample_title).label}`)
      : (batNear ? `息屏待机 (电量 ${Math.round(batNear.avg)}%)` : '无此刻记录');

    const focusBlk = pcBlk || mobBlk;
    const metaEl = document.getElementById('inspector-meta');
    if (metaEl) {
      metaEl.innerHTML = `
        <div class="num" style="font-weight:600;color:var(--text)">${fmtClock(ts)}</div>
        <div class="state-kv">${icon('monitor', 13)} <span>桌面：${esc(pcLine)}</span></div>
        <div class="state-kv">${icon('smartphone', 13)} <span>手机：${esc(mobLine)}</span></div>
        ${focusBlk ? `<div class="subtle" style="margin-top:4px;word-break:break-word">${esc(focusBlk.document || focusBlk.domain || focusBlk.sample_title || focusBlk.process_name)}</div>` : ''}
      `;
    }

    const asset = nearestAsset(ts);
    const frame = document.getElementById('inspector-frame');
    if (asset && frame && frame.dataset.assetId !== asset.id) {
      frame.dataset.assetId = asset.id;
      const url = await fetchImageURL(asset.id, true);
      if (url && frame.dataset.assetId === asset.id) {
        frame.innerHTML = '';
        const img = document.createElement('img');
        img.src = url;
        img.title = '点击查看原图';
        img.onclick = () => callbacks?.openLightbox?.(asset.id);
        frame.appendChild(img);
      }
    }
  };

  area.onpointermove = e => inspectAt(e.clientX);
  area.onmouseleave = () => cursorEl.classList.add('hidden');
  area.onpointerdown = e => {
    if (e.pointerType === 'mouse' && e.button !== 0) return;
    if (e.pointerType === 'touch') {
      inspectAt(e.clientX);
      const sessLane = document.getElementById('lane-sessions');
      if (sessLane && sessLane.contains(e.target)) {
        const { ratio } = calc(e.clientX);
        const ts = store.viewStartMs + ratio * (store.viewEndMs - store.viewStartMs);
        callbacks?.openBackfill?.(Math.max(store.fullStartMs, ts - 15 * 60_000), Math.min(store.fullEndMs, ts + 15 * 60_000));
      }
      return;
    }
    dragStartRatio = calc(e.clientX).ratio;
  };

  const sessLaneEl = document.getElementById('lane-sessions');
  if (sessLaneEl) {
    sessLaneEl.onclick = e => {
      if (dragStartRatio !== null || Date.now() - lastDragAt < 400) return;
      const { ratio } = calc(e.clientX);
      const ts = store.viewStartMs + ratio * (store.viewEndMs - store.viewStartMs);
      callbacks?.openBackfill?.(Math.max(store.fullStartMs, ts - 15 * 60_000), Math.min(store.fullEndMs, ts + 15 * 60_000));
    };
  }

  const onUp = e => {
    if (dragStartRatio === null) return;
    const endRatio = calc(e.clientX).ratio;
    const r0 = Math.min(dragStartRatio, endRatio);
    const r1 = Math.max(dragStartRatio, endRatio);
    dragStartRatio = null;
    dragEl.classList.add('hidden');
    if (r1 - r0 > 0.015) {
      lastDragAt = Date.now();
      const span = store.viewEndMs - store.viewStartMs;
      callbacks?.openBackfill?.(
        Math.round(store.viewStartMs + r0 * span),
        Math.round(store.viewStartMs + r1 * span),
      );
    }
  };
  window.onpointerup = onUp;
}
