// Prepaid electricity and consumption

import { state } from '../store.js';
import { triggerMeterSample, testFeishuNotify, putEnergyConfig, downloadAuthCsv } from '../api.js';
import {
  esc, numUnit, fmtRmb, fmtNumRaw, fmtDateTime, fmtRelTime, renderStatusBadge,
} from '../util/format.js';
import { panelHTML, rawPanel } from '../ui/panel.js';
import { loadFlow, dailyChart } from '../viz/energy.js';
import { fuelGauge, readings, reserve } from '../viz/instruments.js';
import { renderEnergySamplesChart } from '../viz/charts.js';
import { toast } from '../ui/toast.js';

let dailyFlow = false;

export function renderHomeEnergyView(root, ctx) {
  const ov = state.energyOverview;
  if (!ov) {
    root.innerHTML = `<div class="grid-12">${panelHTML({ title: '电表与能耗', span: 12, body: `<div class="empty-line num">暂无电表数据</div>` })}</div>`;
    return;
  }

  const st = ov.stats || {};
  const meta = st.meter_meta || {};
  const ac = ov.ac_stats || state.acDetail?.ac_stats || {};
  const cfg = ov.config || {};
  const alertsCfg = cfg.alerts || {};
  const sampCfg = cfg.sampling || {};
  const cutKwh = meta.cut_threshold_kwh ?? 10;
  const price = meta.price ?? .8;
  const {margin, days, until, depletion} = reserve(st);
  const reservePanel = panelHTML({
    title:'电量续航',span:6,iconName:'bolt',cls:'energy-hero',
    actions:`<button class="btn btn-xs" id="eng-sample-now">立即采样</button><button class="btn btn-xs" id="eng-export-csv">导出 CSV</button>`,
    body:`<div class="energy-dial">${fuelGauge(st)}
      <div class="runway" title="按近期日均用电估算至断电红线的剩余时间">
        <span>到红线</span><strong class="${margin != null && margin<=0?'st-crit':'st-live'}">${numUnit(days,'天',1)}</strong>
        <span>预计 ${until}</span>
        <div class="sub-divider"></div><span>预计耗尽</span><b>${depletion}</b>
      </div></div>
      ${readings([['余额',fmtRmb(st.current_balance)],['安全余量',numUnit(margin,'kWh',1)],['电价',fmtRmb(price)+'/kWh']])}`,
  });
  const split = panelHTML({
    title:'负荷分流',span:6,iconName:'now',cls:'energy-flow',
    actions:`<div class="seg-group"><button id="flow-now" class="seg-btn ${dailyFlow?'':'active'}">功率</button><button id="flow-day" class="seg-btn ${dailyFlow?'active':''}">24h</button></div>`,
    body:`<div id="flow-graph">${loadFlow(st,ac,dailyFlow)}</div>
      ${readings([['每小时',fmtRmb(st.latest_balance_rate)],['24h 峰值',numUnit(st.peak_24h_power_rate,'kW',2)],['24h 用电',numUnit(st.consumed_24h_power,'kWh',1)]])}`,
  });
  const r2Rates = panelHTML({
    title:'消耗统计',collapsible:true,
    body: `
      <div class="kv-list num">
        <div><span class="muted">24h 峰值速率</span><strong>${numUnit(st.peak_24h_power_rate, 'kW', 2)}</strong></div>
        <div><span class="muted">近 24h 消耗</span><span>${numUnit(st.consumed_24h_power, 'kWh', 2)} / ${fmtRmb(st.consumed_24h_balance, 2)}</span></div>
        <div><span class="muted">近期日均</span><span>${numUnit(st.avg_daily_power, 'kWh', 2)} / ${fmtRmb(st.avg_daily_balance, 2)}</span></div>
        <div><span class="muted">30日日均</span><span>${numUnit(st.avg_30d_daily_power, 'kWh', 2)} / ${fmtRmb(st.avg_30d_daily_balance, 2)}</span></div>
        <div><span class="muted">30日累计</span><span>${numUnit(st.consumed_30d_power, 'kWh', 1)} / ${fmtRmb(st.consumed_30d_balance, 1)}</span></div>
      </div>
    `,
  });

  const r2Health = panelHTML({
    title: '表计状态',collapsible:true,
    span: 4,
    badge: renderStatusBadge(st.last_attempt_ok ? 'pass' : 'warn', st.consecutive_errors > 0 ? `连续异常 ${st.consecutive_errors}` : (st.last_attempt_ok ? '采样成功' : '待确认')),
    body: `
      <div class="kv-list num">
        <div><span class="muted">表型 / 总读数</span><span>${esc(meta.device_model || '—')} · ${numUnit(meta.meter_reading, 'kWh', 1)}</span></div>
        <div><span class="muted">拉合闸 / 在线</span><span>${meta.relay_state == null ? '未知' : Number(meta.relay_state) === 1 ? '● 合闸供电' : '■ 断开'} · ${meta.online_state == null ? '未知' : Number(meta.online_state) === 1 ? '在线' : '离线'}</span></div>
        <div><span class="muted">当日 / 当月表计</span><span>${numUnit(meta.day_usage_kwh, 'kWh', 1)} / ${numUnit(meta.month_usage_kwh, 'kWh', 1)}</span></div>
        <div><span class="muted">最近采样</span><span>${fmtRelTime(st.last_ok_at)} (${esc(String(st.last_ok_at || '').slice(11, 19))})</span></div>
        <div><span class="muted">表计凭据</span><span>${esc(ov.cred_status?.error || (ov.cred_status?.configured ? '已配置' : '待配置'))}</span></div>
        <div><span class="muted">气象站</span><span>${esc(cfg.weather?.enabled ? cfg.weather.station_name || cfg.weather.station_id : '未启用')}</span></div>
        <div><span class="muted">飞书通道</span><span>${!cfg.feishu?.enabled ? '未启用' : cfg.feishu.has_webhook || (cfg.feishu.has_chat_id && cfg.feishu.has_credentials_file) ? '已配置' : '待配置'}</span></div>
        <div><span class="muted">下次计划采样</span><span>${esc(String(st.next_sample_at || '—').slice(11, 19))}</span></div>
      </div>
    `,
  });

  // Row 3: 30d Daily Bar Chart (span 7) + Dual-Axis Sample Series (span 5)
  const r3Daily = panelHTML({
    title:'用电节律',iconName:'days',actions:`<span>30 日均 ${fmtNumRaw(st.avg_30d_daily_power,1)} kWh</span><span class="st-warn">★ 充值</span>`,
    span: 7,
    body: `<div id="eng-daily-chart" class="chart-box" style="height:245px"></div>`,
  });

  const r3Series = panelHTML({
    title:'电表轨迹',iconName:'now',
    actions:`<div class="seg-group">${['24h','7d','30d'].map(r=>`<button class="seg-btn ${(ov.range || '24h')===r?'active':''}" data-meter-range="${r}">${r}</button>`).join('')}</div>`,
    span: 5,
    body: `<div id="eng-series-chart" class="chart-box" style="height:245px"></div>`,
  });

  // Row 4: Recent Samples Table (span 8) + Alerts & Config Form (span 4)
  const recent = ov.recent_samples || [];
  const r4Samples = panelHTML({
    title:'采样明细',badge:`<span class="muted">${recent.length} 条</span>`,collapsible:true,
    body: `
      <div class="table-scroll" style="max-height:360px">
        <table class="data-table compact">
          <thead><tr><th>采样时间</th><th class="right">余额 ¥</th><th class="right">余量 kWh</th><th class="right">消耗</th><th class="right">速率 kW</th><th>来源/状态</th></tr></thead>
          <tbody>
            ${recent.map(r => {
              const cls = !r.ok ? 'row-crit' : r.is_recharge ? 'row-pass' : '';
              return `
                <tr class="${cls}">
                  <td class="num">${esc(String(r.sampled_at || '').slice(5, 19).replace('T', ' '))}</td>
                  <td class="right num">${r.balance != null ? fmtNumRaw(r.balance, 2) : '—'}</td>
                  <td class="right num">${r.power != null ? fmtNumRaw(r.power, 2) : '—'}</td>
                  <td class="right num">${r.is_recharge ? `▲ 充值 +${fmtNumRaw(r.recharge_power, 1)}` : r.power_consumed != null ? fmtNumRaw(r.power_consumed, 2) : '—'}</td>
                  <td class="right num">${r.power_rate_per_hour != null ? fmtNumRaw(r.power_rate_per_hour, 2) : '—'}</td>
                  <td class="num muted">${!r.ok ? `■ ${esc(r.error_type || 'ERR')}` : esc(r.source || 'daemon')}</td>
                </tr>
              `;
            }).join('')}
          </tbody>
        </table>
      </div>
    `,
  });

  const alerts = ov.alerts || [];
  const threshold = (key, label) => `<label class="cfg-field"><span>${label}</span>
    <input type="number" min="0" step="any" name="${key}" value="${alertsCfg[key] ?? ''}" placeholder="未设限"></label>`;
  const r4Right = panelHTML({
    title: '告警设置',collapsible:true,
    span: 4,
    actions: `<span>${alerts.length} 条</span>`,
    body: `
      <form id="eng-cfg-form" class="cfg-grid">
        <div class="cfg-checks">
          <label><input type="checkbox" name="enabled" ${alertsCfg.enabled?'checked':''}> 启用告警</label>
          <label><input type="checkbox" name="notify_on_auth_error" ${alertsCfg.notify_on_auth_error?'checked':''}> 鉴权异常</label>
          <label><input type="checkbox" name="feishu" ${cfg.feishu?.enabled?'checked':''}> 飞书推送</label>
        </div>
        ${threshold('low_power_threshold','低电量 kWh')}
        ${threshold('low_balance_threshold','低余额 ¥')}
        ${threshold('max_power_rate_per_hour','高功率 kW')}
        ${threshold('max_balance_rate_per_hour','高消费 ¥/h')}
        <label class="cfg-field"><span>电表间隔 · 分钟</span><input type="number" required min="5" max="1440" name="interval_minutes" value="${sampCfg.interval_minutes ?? 30}"></label>
        <label class="cfg-field"><span>空调间隔 · 秒</span><input type="number" required min="10" max="3600" name="ac_interval_seconds" value="${sampCfg.ac_interval_seconds ?? 30}"></label>
        <label class="cfg-field"><span>告警冷却 · 分钟</span><input type="number" required min="5" name="cooldown_minutes" value="${alertsCfg.cooldown_minutes ?? 180}"></label>
        <label class="cfg-field"><span>连续异常 · 次</span><input type="number" required min="1" name="consecutive_error_alert" value="${alertsCfg.consecutive_error_alert ?? 2}"></label>
        <button type="submit" class="btn-primary" ${cfg.sampling && cfg.alerts ? '' : 'disabled'}>保存设置</button>
      </form>
      <div class="sub-divider"></div>
      <button class="btn btn-xs" id="eng-test-notify">测试飞书推送</button><div class="alert-feed">
        ${alerts.map(a => `
          <div class="alert-row">
            <div class="alert-row-head">
              ${renderStatusBadge(a.severity === 'critical' ? 'crit' : 'warn', a.title || a.alert_type)}
              <span class="num muted">${esc(String(a.created_at || '').slice(5, 16).replace('T', ' '))}</span>
            </div>
            <div class="muted" style="font-size:12px">${esc(a.message || '')} · 飞书:${a.delivered ? '●已推' : '○未推'}</div>
          </div>
        `).join('') || '<div class="empty-line num">暂无历史告警</div>'}
      </div>
    `,
  });

  root.innerHTML = `<div class="grid-12">${reservePanel}${split}${r3Daily}${r3Series}
    ${r2Health}${r2Rates}${r4Right}${r4Samples}${rawPanel('电表数据',ov)}</div>`;
  dailyChart(ov.daily || [],st.avg_30d_daily_power);
  renderEnergySamplesChart('eng-series-chart',ov.samples || [],cutKwh);
  root.querySelectorAll('[data-meter-range]').forEach(btn=>btn.onclick=()=>{
    state.energyRange = btn.dataset.meterRange;
    ctx.reloadEnergy();
  });
  for (const id of ['flow-now','flow-day']) {
    root.querySelector('#'+id).onclick = () => {
      dailyFlow = id === 'flow-day';
      root.querySelector('#flow-now').classList.toggle('active',!dailyFlow);
      root.querySelector('#flow-day').classList.toggle('active',dailyFlow);
      root.querySelector('#flow-graph').innerHTML = loadFlow(st,ac,dailyFlow);
    };
  }
  root.querySelector('#eng-sample-now')?.addEventListener('click', async btn => {
    const el = btn.currentTarget;
    el.disabled = true;
    el.textContent = '采样中…';
    try {
      await triggerMeterSample();
      toast('电表手动采样完成', 'pass');
      await ctx.reloadEnergy?.();
    } catch (err) {
      toast(`采样失败: ${err.message}`, 'crit');
    } finally {
      el.disabled = false;
      el.textContent = '立即采样';
    }
  });
  root.querySelector('#eng-export-csv')?.addEventListener('click', async () => {
    try {
      await downloadAuthCsv('/api/v1/energy/export.csv', `meter-${new Date().toISOString().slice(0, 10)}.csv`);
      toast('已导出电表 CSV', 'pass');
    } catch (err) {
      toast(err.message, 'crit');
    }
  });
  root.querySelector('#eng-test-notify')?.addEventListener('click', async () => {
    try {
      await testFeishuNotify();
      toast('飞书测试推送已发送', 'pass');
      await ctx.reloadEnergy?.();
    } catch (err) {
      toast(`推送失败: ${err.message}`, 'crit');
    }
  });
  root.querySelector('#eng-cfg-form')?.addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.currentTarget);
    const numberOrNull = key => fd.get(key) === '' ? null : Number(fd.get(key));
    try {
      await putEnergyConfig({
        alerts: {
          enabled: fd.has('enabled'),
          notify_on_auth_error: fd.has('notify_on_auth_error'),
          low_power_threshold: numberOrNull('low_power_threshold'),
          low_balance_threshold: numberOrNull('low_balance_threshold'),
          max_power_rate_per_hour: numberOrNull('max_power_rate_per_hour'),
          max_balance_rate_per_hour: numberOrNull('max_balance_rate_per_hour'),
          cooldown_minutes: Number(fd.get('cooldown_minutes')),
          consecutive_error_alert: Number(fd.get('consecutive_error_alert')),
        },
        sampling: {
          interval_minutes: Number(fd.get('interval_minutes')),
          ac_interval_seconds: Number(fd.get('ac_interval_seconds')),
        },
        ...(cfg.feishu ? {feishu:{enabled:fd.has('feishu')}} : {}),
      });
      toast('电表告警配置已保存', 'pass');
      await ctx.reloadEnergy?.();
    } catch (err) {
      toast(`保存失败: ${err.message}`, 'crit');
    }
  });
}
