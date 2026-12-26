// Climate and hardware telemetry

import { state } from '../store.js';
import { triggerAcSample, downloadAuthCsv } from '../api.js';
import {
  esc, numUnit, fmtNumRaw, fmtRelTime, renderStatusBadge,
} from '../util/format.js';
import { airUnit } from '../viz/energy.js';
import { readings } from '../viz/instruments.js';
import { panelHTML, rawPanel } from '../ui/panel.js';
import { renderFanSpeedBar } from '../viz/gauges.js';
import { renderAcTelemetryCharts } from '../viz/charts.js';
import { navigate } from '../router.js';
import { toast } from '../ui/toast.js';

let attrFilter = 'nonnull'; // 'nonnull' | 'all' | 'nullonly'
let attrSearch = '';
let attrJsonMode = false;

const SWITCH_KEYS = [
  ['power', '电源开关'],
  ['eco_mode', 'ECO 节能'],
  ['aux_heating', '电辅热 PTC'],
  ['swing_vertical', '上下扫风'],
  ['swing_horizontal', '左右扫风'],
  ['screen_display', '面板屏显'],
  ['comfort_mode', '舒适模式'],
  ['sleep_mode', '睡眠模式'],
  ['frost_protect', '防冻保护'],
  ['dry', '干燥防霉'],
  ['boost_mode', '强劲模式'],
  ['strong_wind', '强风'],
  ['power_saving', '省电模式'],
  ['out_silent', '外机静音'],
  ['smart_eye', '智慧眼'],
  ['follow_me', '随身感温'],
  ['prompt_tone', '蜂鸣提示'],
  ['fresh_air_power', '新风系统'],
  ['full_dust', '滤网积尘'],
  ['breezeless', '无风感'],
  ['self_clean', '自清洁'],
  ['natural_wind', '自然风'],
  ['purifier', '净化功能'],
  ['indirect_wind', '防直吹'],
];

export function renderHomeAcView(root, ctx) {
  const det = state.acDetail;
  if (!det) {
    root.innerHTML = `<div class="grid-12">${panelHTML({ title: '空调硬件遥测', span: 12, body: `<div class="empty-line num">暂无空调数据</div>` })}</div>`;
    return;
  }

  const st = det.ac_stats || {};
  const cfg = det.ac_config_status || {};
  const raw = det.latest_raw_attributes || det.latest_raw || {};
  const samples = det.ac_samples || [];
  const dt = st.indoor_temp != null && st.outdoor_temp != null ? st.indoor_temp - st.outdoor_temp : null;

  const live = state.acModelBaseline?.live_state || {};
  const r1Left = panelHTML({
    title: '空调状态',iconName:'air',cls:'ac-hero',
    actions:`<button class="btn btn-xs" id="ac-sample-now">立即采样</button>
      <button class="btn btn-xs" id="ac-export-csv">导出 CSV</button>
      <button class="btn-primary btn-xs" id="ac-go-lab">热力学</button>`,
    body:`<div class="ac-stage">
      <div class="ac-main">
        <span>${esc(st.device_name || '美的空调')}</span>
        <div class="ac-temp">${numUnit(st.indoor_temp,'°C',1)}</div>
        <div class="ac-badges">${renderStatusBadge(st.power_on ? 'active':'offline',st.power_on == null ? '未知' : st.power_on ? st.mode_name : '已关机')}
          <span class="muted">室内</span>
          ${live.sensor_post_off_spike ? '<span class="st-warn">盘管余热 · 读数偏高</span>':''}</div>
      </div>
      ${airUnit(st)}
      <div class="ac-side">
        ${readings([['设定',numUnit(st.target_temp,'°C',1),'load-ac'],['室外',numUnit(st.outdoor_temp,'°C',1),'v-shadow'],['温差',numUnit(dt,'°C',1)],['功率',numUnit(st.realtime_power_w,'W')]])}
        ${renderFanSpeedBar(st.fan_speed)}
      </div>
    </div>
    <div class="ac-foot">${readings([['24h 日耗',numUnit(st.consumed_24h_kwh,'kWh',1)],['平均功率',numUnit(st.avg_24h_power_w,'W')],['峰值功率',numUnit(st.peak_24h_power_w,'W')],['总能耗',numUnit(st.total_energy_kwh,'kWh',1)]])}
      <div class="ac-badges"><span class="badge ${st.eco_mode?'st-live':'muted'}">ECO ${st.eco_mode == null ? '—' : st.eco_mode?'开':'关'}</span>
      <span class="badge ${st.aux_heating?'st-warn':'muted'}">电辅热 ${st.aux_heating == null ? '—' : st.aux_heating?'开':'关'}</span></div></div>`,
  });
  const r1Right = panelHTML({
    title:'硬件连接',collapsible:true,
    badge: renderStatusBadge(cfg.state === 'ready' ? 'pass' : 'warn', cfg.message || cfg.state || '—'),
    body: `
      <div class="kv-list num">
        <div><span class="muted">协议 / 型号</span><span>Midea V${esc(cfg.protocol ?? 3)} · ${esc(cfg.model || '—')}</span></div>
        <div><span class="muted">设备 ID</span><span>${esc(cfg.device_id || '—')}</span></div>
        <div><span class="muted">序列号 SN</span><span class="ellipsis" title="${esc(cfg.sn || '')}">${esc(cfg.sn || '—')}</span></div>
        <div><span class="muted">当前 LAN IP</span><span>${esc(cfg.ip_address || st.ip_address || '—')}</span></div>
        <div><span class="muted">候选 IP</span><span>${esc((cfg.candidate_ips || []).join(', ') || '—')}</span></div>
        <div><span class="muted">传输模式</span><span>${esc(cfg.transport_mode || '—')}</span></div>
        <div><span class="muted">SSH 隧道目标</span><span>${esc(cfg.ssh_target || '—')}</span></div>
        <div><span class="muted">室外温来源</span><span>${esc(raw._outdoor_temp_source || 'ac_sensor')}</span></div>
        <div><span class="muted">最近采样</span><span>${fmtRelTime(st.last_ok_at)} (${esc(String(st.last_ok_at || '').slice(11, 19))})</span></div>
      </div>
    `,
  });

  // Row 2: Synchronized 3-Temp & Power Charts
  const r2Charts = panelHTML({
    title: '温度与功率',iconName:'now',
    span: 12,
    actions: `
      <div class="seg-group">
        ${['6h', '24h', '7d', '30d'].map(r =>
          `<button type="button" class="seg-btn ${det.range === r ? 'active' : ''}" data-ac-range="${r}">${r}</button>`
        ).join('')}
      </div>
    `,
    body: `
      <div class="chart-readout-bar num" id="ac-sync-readout">${samples.length} 次采样</div>
      <div id="ac-temp-chart" class="chart-box" style="height:220px"></div>
      <div id="ac-power-chart" class="chart-box" style="height:190px;margin-top:8px"></div>
    `,
  });

  // Protocol fields vary by model and firmware. Keep unknown keys in the table.
  const rawEntries = Object.entries(raw).sort((a, b) => a[0].localeCompare(b[0]));
  const nonNullCnt = rawEntries.filter(([, v]) => v !== null && v !== undefined).length;
  const switchboardHTML = `
    <div class="switch-grid">
      ${SWITCH_KEYS.filter(([key]) => Object.hasOwn(raw, key)).map(([k, lbl]) => {
        const val = raw[k];
        const on = val === true || val === 1;
        const missing = val === null || val === undefined;
        return `
          <div title="${k}" class="switch-cell ${on ? 'on' : missing ? 'na' : 'off'}">
            <span class="switch-led">${on ? '●' : missing ? '◌' : '○'}</span>
            <span class="switch-lbl">${esc(lbl)}</span>
            <span class="num muted">${missing ? 'null' : on ? 'ON' : 'OFF'}</span>
          </div>
        `;
      }).join('')}
    </div>
  `;

  const r3Attrs = panelHTML({
    title:'协议属性',collapsible:true,cls:'attr-sheet',
    badge:`<span class="muted">${nonNullCnt} / ${rawEntries.length}</span>`,
    span: 7,
    body: `<div class="row">
      <div class="seg-group">
        <button type="button" class="seg-btn ${attrFilter === 'nonnull' ? 'active' : ''}" data-attr-f="nonnull">非空</button>
        <button type="button" class="seg-btn ${attrFilter === 'all' ? 'active' : ''}" data-attr-f="all">全部</button>
        <button type="button" class="seg-btn ${attrFilter === 'nullonly' ? 'active' : ''}" data-attr-f="nullonly">仅空</button>
      </div>
      <input type="search" id="ac-attr-search" aria-label="检索属性" class="input-sm" style="width:130px" placeholder="检索属性…" value="${esc(attrSearch)}" />
      <button type="button" class="btn-outline btn-xs" id="ac-attr-json-btn">${attrJsonMode ? '表格视图' : 'JSON'}</button></div>
      ${switchboardHTML}
      <div class="sub-divider"></div>
      <div id="attr-results"></div>`,
  });

  const recentAc = (det.recent_ac_samples || samples.slice(-60)).slice().sort((a,b)=>b.ts-a.ts);
  const maxW = Math.max(500, ...recentAc.map(s => Number(s.realtime_power_w || 0)));
  const r3Samples = panelHTML({
    title:'采样明细',collapsible:true,badge:`<span class="muted">${recentAc.length} 条</span>`,
    span: 5,
    body: `
      <div class="table-scroll" style="max-height:470px">
        <table class="data-table compact">
          <thead><tr><th>时间</th><th>状态</th><th class="right">室/设/外 °C</th><th class="right">功率 W</th></tr></thead>
          <tbody>
            ${recentAc.map(s => `
              <tr>
                <td class="num muted">${esc(String(s.sampled_at || '').slice(11, 19))}</td>
                <td class="num">${s.power_on ? esc(s.mode_name) : '<span class="muted">关</span>'}</td>
                <td class="right num">${fmtNumRaw(s.indoor_temp, 1)} / ${fmtNumRaw(s.target_temp, 1)} / ${fmtNumRaw(s.outdoor_temp, 1)}</td>
                <td class="right num" style="width:98px">
                  <div class="bar-num-cell">
                    <span class="inline-bar"><i style="width:${((Number(s.realtime_power_w || 0) / maxW) * 100).toFixed(0)}%;background:var(--load-ac)"></i></span>
                    <span>${fmtNumRaw(s.realtime_power_w)}</span>
                  </div>
                </td>
              </tr>
            `).join('')}
          </tbody>
        </table>
      </div>
    `,
  });

  root.innerHTML = `<div class="grid-12">${r1Left}${r2Charts}${r3Attrs}${r1Right}${r3Samples}${rawPanel("空调数据",det)}</div>`;

  if (samples.some(s=>s.ok)) {
    renderAcTelemetryCharts('ac-temp-chart','ac-power-chart',samples,st.avg_24h_power_w,root.querySelector('#ac-sync-readout'));
  } else {
    root.querySelector('#ac-temp-chart').innerHTML = '<div class="empty-line">暂无有效采样</div>';
    root.querySelector('#ac-power-chart').hidden = true;
  }

  // Wire controls
  root.querySelector('#ac-go-lab')?.addEventListener('click', () => navigate('home/lab'));
  root.querySelectorAll('[data-ac-range]').forEach(btn => {
    btn.onclick = () => ctx.reloadAcDetail?.(btn.dataset.acRange);
  });
  const sheet = root.querySelector('.attr-sheet');
  const filterRows = () => {
    const q = attrSearch.trim().toLowerCase();
    const visible = rawEntries.filter(([key,val])=>
      (attrFilter==='all' || (attrFilter==='nonnull') === (val != null)) &&
      (!q || (key+' '+JSON.stringify(val)).toLowerCase().includes(q)));
    const output = sheet.querySelector('#attr-results');
    output.innerHTML = attrJsonMode ? `<pre class="raw-pre">${esc(JSON.stringify(Object.fromEntries(visible),null,2))}</pre>` :
      `<div class="table-scroll"><table class="data-table"><thead><tr><th>属性</th><th>值</th></tr></thead><tbody>
        ${visible.map(([key,val])=>`<tr><td>${esc(key)}</td><td class="num">${esc(JSON.stringify(val))}</td></tr>`).join('')}
      </tbody></table></div>`;
  };
  sheet.querySelectorAll('[data-attr-f]').forEach(btn => {
    btn.onclick = () => {
      attrFilter = btn.dataset.attrF;
      sheet.querySelectorAll('[data-attr-f]').forEach(el=>el.classList.toggle('active',el===btn));
      filterRows();
    };
  });
  sheet.querySelector('#ac-attr-search').oninput = e => { attrSearch=e.target.value; filterRows(); };
  sheet.querySelector('#ac-attr-json-btn').onclick = e => {
    attrJsonMode=!attrJsonMode;
    e.target.textContent=attrJsonMode?'表格':'JSON';
    filterRows();
  };
  filterRows();
  root.querySelector('#ac-sample-now')?.addEventListener('click', async e => {
    const el = e.currentTarget;
    el.disabled = true;
    el.textContent = '采样中…';
    try {
      await triggerAcSample();
      toast('空调手动采样完成', 'pass');
      await ctx.reloadAcDetail?.();
    } catch (err) {
      toast(`采样失败: ${err.message}`, 'crit');
    } finally {
      el.disabled = false;
      el.textContent = '立即采样';
    }
  });
  root.querySelector('#ac-export-csv')?.addEventListener('click', async () => {
    try {
      await downloadAuthCsv('/api/v1/energy/ac/export.csv', `ac-samples-${new Date().toISOString().slice(0, 10)}.csv`);
      toast('已导出空调采样 CSV', 'pass');
    } catch (err) {
      toast(err.message, 'crit');
    }
  });
}
