import { store, deviceById } from '../api.js';
import { icon } from '../icons.js';
import { esc, fmtDur, fmtDurShort, fmtShortClock, fmtRelative, colorFor, computeSleep24h } from '../utils.js';
import { renderHourlyDualChart, renderDailyTrendChart, renderCategoryDonut } from '../charts.js';

let rhythmChartMode = 'hourly'; // 'hourly' | 'trend'

export function renderOverview(callbacks) {
  const root = document.getElementById('overview-root');
  if (!root) return;
  const ins = store.insights;
  if (!ins) {
    root.innerHTML = `<div class="panel-clean muted">等待加载个人遥测洞察数据…</div>`;
    return;
  }

  const f = ins.focus || {};
  const cats = ins.categories || [];
  const allApps = ins.top_apps || [];
  const filteredApps = store.selectedCategory
    ? allApps.filter(a => a.category === store.selectedCategory)
    : allApps;

  const totalActive = f.total_active_ms || 0;
  const pcMs = f.desktop_active_ms || 0;
  const mobMs = f.mobile_active_ms || 0;
  const splitDenom = Math.max(1, pcMs + mobMs);
  const pcPct = Math.round((pcMs / splitDenom) * 100);
  const mobPct = 100 - pcPct;

  const streak = f.longest_streak;
  const streakMain = streak ? fmtDur(streak.duration_ms) : '--';
  const streakSub = streak
    ? `${streak.app_label} · ${fmtShortClock(streak.start_at)}–${fmtShortClock(streak.end_at)}`
    : '无连续专注记录';

  const firstLast = f.first_active_at
    ? `${fmtShortClock(f.first_active_at)} – ${fmtShortClock(f.last_active_at)}`
    : '暂无活跃记录';

  const maxAppMs = filteredApps.length ? Math.max(1, filteredApps[0].duration_ms) : 1;

  const appRowsHTML = filteredApps.length
    ? filteredApps.slice(0, 12).map(a => {
        const wPct = Math.max(2, Math.round((a.duration_ms / maxAppMs) * 100));
        const icoEl = a.icon_data_url
          ? `<img class="app-icon-img" src="${a.icon_data_url}" alt="" />`
          : `<span class="app-icon-fallback" style="background:${colorFor(a.process_name)}">${esc((a.app_label || '?').slice(0, 1).toUpperCase())}</span>`;
        const devIco = a.os === 'android' ? icon('smartphone', 12) : icon('monitor', 12);
        return `
          <div class="app-row">
            ${icoEl}
            <div class="app-title-wrap">
              <div class="app-name" title="${esc(a.process_name)}">${esc(a.app_label)}</div>
              <div class="app-sub">${devIco} ${esc(a.process_name)}</div>
            </div>
            <span class="cat-tag" style="color:${a.category_color}">${esc(a.category_label)}</span>
            <div class="inline-bar-track">
              <div class="inline-bar-fill" style="width:${wPct}%;background:${a.category_color}"></div>
            </div>
            <div class="app-dur num" title="占比 ${a.share_pct}%">${fmtDur(a.duration_ms)}</div>
          </div>
        `;
      }).join('')
    : `<div class="muted" style="padding:18px 4px">当前筛选下暂无应用活动记录</div>`;

  // Ambient cells: live status of registered devices + room energy/climate
  const ambientCells = store.devices.map(d => {
    const isMob = d.os === 'android';
    const act = d.activity_state || 'offline';
    const dotCls = act === 'active' || act === 'meeting' ? 'active' : act === 'idle' ? 'idle' : act === 'standby' ? 'standby' : 'offline';
    const linkTxt = d.tailscale_mode === 'direct'
      ? 'Tailscale 直连'
      : d.tailscale_mode === 'relay'
        ? `DERP 中转 (${d.tailscale_relay || '-'})`
        : '通道未连接';
    return `
      <div class="ambient-cell">
        <div class="ambient-head">
          <span style="display:inline-flex;align-items:center;gap:6px">${icon(isMob ? 'smartphone' : 'monitor', 14)} <strong>${esc(d.name)}</strong></span>
          <span style="display:inline-flex;align-items:center;gap:5px"><span class="dot-sm ${dotCls}"></span>${esc(linkTxt)}</span>
        </div>
        <div class="ambient-main">${esc(d.activity_summary || '状态未知')}</div>
        <div class="ambient-foot">最近上报 ${fmtRelative(Math.max(d.last_seen_at || 0, d.last_event_at || 0))} · 标识 ${esc(d.id)}</div>
      </div>
    `;
  });

  const sleep24 = computeSleep24h(store.sessions24h);
  const sleepSegsStr = sleep24.segments.length
    ? sleep24.segments.map(s => `${fmtShortClock(s.start)}–${fmtShortClock(s.end)}`).join(' · ')
    : '最近 24 小时暂无睡眠标注';
  ambientCells.push(`
    <div class="ambient-cell">
      <div class="ambient-head">
        <span style="display:inline-flex;align-items:center;gap:6px">${icon('moon', 14)} <strong>近 24 小时睡眠</strong></span>
        <button class="text-btn" id="btn-jump-sleep-tl" style="padding:0;font-size:11px">时间轴标注</button>
      </div>
      <div class="ambient-main num">${sleep24.totalMs > 0 ? fmtDurShort(sleep24.totalMs) : '0m'}</div>
      <div class="ambient-foot num" title="${esc(sleepSegsStr)}">${esc(sleepSegsStr)}</div>
    </div>
  `);

  if (store.ambientEnergy) {
    const ac = store.ambientEnergy.ac || {};
    const m = store.ambientEnergy.meter || {};
    const indoor = ac.indoor_temp != null ? `${Number(ac.indoor_temp).toFixed(1)}°C` : '--';
    const outdoor = ac.outdoor_temp != null ? `${Number(ac.outdoor_temp).toFixed(1)}°C` : '--';
    const acW = ac.realtime_power_w != null ? `${Math.round(ac.realtime_power_w)}W` : '--';
    const acMode = ac.power_on ? `${ac.mode_name || '运行'} ${acW}` : '关机';
    const remKwh = m.current_power != null ? `${Number(m.current_power).toFixed(1)} kWh` : '--';
    const bal = m.current_balance != null ? `¥${Number(m.current_balance).toFixed(2)}` : '--';
    const avg30 = m.avg_30d_daily_balance != null ? `¥${Number(m.avg_30d_daily_balance).toFixed(2)}/天` : '--';
    const estDays = m.estimated_days_left != null ? `约 ${Number(m.estimated_days_left).toFixed(1)} 天` : '';
    ambientCells.push(`
      <div class="ambient-cell">
        <div class="ambient-head">
          <span style="display:inline-flex;align-items:center;gap:6px">${icon('zap', 14)} <strong>电表与空调</strong></span>
          <button class="text-btn" id="btn-jump-energy" style="padding:0;font-size:11px">详情看板</button>
        </div>
        <div class="ambient-main num">余额 ${bal} · 30日均 ${avg30}</div>
        <div class="ambient-foot num">余电 ${remKwh}${estDays ? ' (' + estDays + ')' : ''} · 室内 ${indoor} / 室外 ${outdoor} · 空调 ${acMode}</div>
      </div>
    `);
  }

  root.innerHTML = `
    <section class="hero-band">
      <div class="hero-left">
        <div>
          <div class="hero-kicker">
            ${icon('clock', 14)}
            <span>${store.rangeMode === '7d' ? '近 7 天累计屏幕活跃' : '当日双端屏幕活跃'} · ${esc(firstLast)}</span>
          </div>
          <div class="hero-big-num num">${fmtDur(totalActive)}</div>
          <div class="hero-subline num">
            <span style="display:inline-flex;align-items:center;gap:5px;color:var(--indigo)">${icon('monitor', 13)} 桌面 ${fmtDur(pcMs)} (${pcPct}%)</span>
            <span style="display:inline-flex;align-items:center;gap:5px;color:var(--emerald)">${icon('smartphone', 13)} 手机 ${fmtDur(mobMs)} (${mobPct}%)</span>
            ${f.overlap_ms > 60000 ? `<span class="subtle">双端重叠 ${fmtDur(f.overlap_ms)}</span>` : ''}
          </div>
        </div>

        <div class="split-meter" title="桌面 ${pcPct}% / 手机 ${mobPct}%">
          <div class="split-seg-pc" style="width:${pcPct}%"></div>
          <div class="split-seg-mob" style="width:${mobPct}%"></div>
        </div>

        <div class="hero-metrics-grid">
          <div>
            <div class="micro-stat-lbl">${icon('flame', 12)} 深度专注占比</div>
            <div class="micro-stat-val num">${(f.deep_focus_pct || 0).toFixed(1)}%</div>
            <div class="micro-stat-sub num">单段 >=15m 共 ${fmtDur(f.deep_focus_ms || 0)}</div>
          </div>
          <div>
            <div class="micro-stat-lbl">${icon('repeat', 12)} 上下文切换</div>
            <div class="micro-stat-val num">${f.context_switches || 0} 次</div>
            <div class="micro-stat-sub num">${(f.switches_per_hour || 0).toFixed(1)} 次/小时${store.pickupsTotal > 0 ? ' · 亮屏 ' + store.pickupsTotal + '次' : ''}</div>
          </div>
          <div>
            <div class="micro-stat-lbl">${icon('activity', 12)} 最长连续专注</div>
            <div class="micro-stat-val num">${streakMain}</div>
            <div class="micro-stat-sub" title="${esc(streakSub)}">${esc(streakSub)}</div>
          </div>
          <div>
            <div class="micro-stat-lbl">${icon('image', 12)} 视觉快照归档</div>
            <div class="micro-stat-val num">${store.assets.length} 张</div>
            <div class="micro-stat-sub">离开空闲 ${fmtDur(f.idle_ms || 0)}</div>
          </div>
        </div>
      </div>

      <div class="hero-right">
        <div class="pane-head">
          <div class="pane-title">
            ${icon('layers', 15)}
            <span>${rhythmChartMode === 'hourly' ? '24 小时双端节律分布' : '近 7 天双端趋势对比'}</span>
          </div>
          <div class="segmented" id="rhythm-mode-seg">
            <button class="seg-btn ${rhythmChartMode === 'hourly' ? 'active' : ''}" data-rm="hourly">24h 节律</button>
            <button class="seg-btn ${rhythmChartMode === 'trend' ? 'active' : ''}" data-rm="trend">7 日趋势</button>
          </div>
        </div>
        <div id="chart-rhythm" class="echarts-box tall"></div>
      </div>
    </section>

    <section class="insights-split">
      <div class="panel-clean">
        <div class="pane-head">
          <div class="pane-title">${icon('layers', 15)} <span>行为语义分布</span></div>
          ${store.selectedCategory ? `<button class="text-btn" id="btn-clear-cat">清除筛选</button>` : '<span class="subtle" style="font-size:11px">点击分类可筛选右侧应用</span>'}
        </div>
        <div id="chart-categories" class="echarts-box sm"></div>
        <div class="cat-legend">
          ${cats.map(c => `
            <div class="cat-row ${store.selectedCategory === c.key ? 'active' : ''}" data-cat="${esc(c.key)}">
              <span style="display:inline-flex;align-items:center;gap:8px">
                <span class="cat-swatch" style="background:${c.color}"></span>
                <span>${esc(c.label)}</span>
              </span>
              <span class="num muted">${fmtDur(c.duration_ms)} · ${c.share_pct}%</span>
            </div>
          `).join('') || '<div class="muted" style="font-size:12px">暂无分类数据</div>'}
        </div>
      </div>

      <div class="panel-clean">
        <div class="pane-head">
          <div class="pane-title">
            ${icon('activity', 15)}
            <span>应用使用排行</span>
            ${store.selectedCategory ? `<span class="badge indigo">已按分类过滤</span>` : ''}
          </div>
          <button class="text-btn" id="btn-jump-timeline">打开时间轴明细</button>
        </div>
        <div class="app-directory">${appRowsHTML}</div>
      </div>
    </section>

    <section class="ambient-strip">${ambientCells.join('')}</section>
  `;

  // Bind interactive controls inside Overview
  root.querySelectorAll('#rhythm-mode-seg .seg-btn').forEach(btn => {
    btn.onclick = () => {
      rhythmChartMode = btn.dataset.rm;
      renderOverview(callbacks);
    };
  });

  root.querySelectorAll('.cat-row').forEach(row => {
    row.onclick = () => {
      const k = row.dataset.cat;
      store.selectedCategory = store.selectedCategory === k ? '' : k;
      renderOverview(callbacks);
    };
  });

  const clrBtn = document.getElementById('btn-clear-cat');
  if (clrBtn) clrBtn.onclick = () => { store.selectedCategory = ''; renderOverview(callbacks); };

  const tlBtn = document.getElementById('btn-jump-timeline');
  if (tlBtn) tlBtn.onclick = () => callbacks?.switchTab?.('timeline');

  const enBtn = document.getElementById('btn-jump-energy');
  if (enBtn) enBtn.onclick = () => callbacks?.switchTab?.('energy');

  const sleepTlBtn = document.getElementById('btn-jump-sleep-tl');
  if (sleepTlBtn) sleepTlBtn.onclick = () => callbacks?.switchTab?.('timeline');

  // Render ECharts cleanly after DOM mount
  requestAnimationFrame(() => {
    if (rhythmChartMode === 'hourly') {
      renderHourlyDualChart('chart-rhythm', ins.hourly || []);
    } else {
      renderDailyTrendChart('chart-rhythm', ins.daily_trend || []);
    }
    renderCategoryDonut('chart-categories', cats, catKey => {
      store.selectedCategory = store.selectedCategory === catKey ? '' : catKey;
      renderOverview(callbacks);
    });
  });
}
