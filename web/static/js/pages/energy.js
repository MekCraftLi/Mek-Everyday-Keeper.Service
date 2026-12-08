import { apiFetch } from '../api.js';
import { icon } from '../icons.js';
import { esc, fmtRelative } from '../utils.js';
import { renderEnergyDailyChart, renderEnergyMeterChart, renderEnergyAcChart } from '../charts.js';

let energyRange = '7d';
let energyData = null;
let energyLoading = false;

function fmtVal(v, digits = 2, suffix = '') {
  if (v == null || Number.isNaN(Number(v))) return '--';
  return `${Number(v).toFixed(digits)}${suffix}`;
}

export async function renderEnergy(callbacks, forceFetch = false) {
  const root = document.getElementById('energy-root');
  if (!root) return;

  if (!energyData || forceFetch) {
    if (!energyData) {
      root.innerHTML = `<div class="panel-clean muted">正在加载电表与空调实时数据…</div>`;
    }
    energyLoading = true;
    try {
      energyData = await apiFetch(`/api/v1/energy/overview?range=${encodeURIComponent(energyRange)}`);
    } catch (err) {
      callbacks?.showError?.(`能源数据加载失败: ${err.message}`);
      root.innerHTML = `<div class="panel-clean muted">电表与空调服务暂不可用（${esc(err.message)}）</div>`;
      energyLoading = false;
      return;
    }
    energyLoading = false;
  }

  const m = energyData?.stats || {};
  const ac = energyData?.ac_stats || {};
  const meta = m.meter_meta || {};
  const daily = energyData?.daily || [];
  const samples = energyData?.samples || [];
  const acSamples = energyData?.ac_samples || [];

  const curBal = m.current_balance != null ? `¥${Number(m.current_balance).toFixed(2)}` : '--';
  const curPwr = fmtVal(m.current_power, 1, ' kWh');
  const estDays = m.estimated_days_left != null ? `预计可用 ${Number(m.estimated_days_left).toFixed(1)} 天` : '余额充裕';
  const priceStr = meta.price != null ? `¥${Number(meta.price).toFixed(2)}/度` : '';

  const avg30dCost = m.avg_30d_daily_balance != null ? `¥${Number(m.avg_30d_daily_balance).toFixed(2)} / 天` : '--';
  const avg30dPwr = m.avg_30d_daily_power != null ? `${Number(m.avg_30d_daily_power).toFixed(2)} kWh/天` : '--';
  const avg7dCost = m.avg_daily_balance != null ? `近7日 ¥${Number(m.avg_daily_balance).toFixed(2)}/天` : '';
  const covDays = m.avg_30d_days_covered > 0 ? `统计 ${m.avg_30d_days_covered} 天` : '';

  const c24Bal = m.consumed_24h_balance != null ? `¥${Number(m.consumed_24h_balance).toFixed(2)}` : '--';
  const c24Pwr = fmtVal(m.consumed_24h_power, 2, ' kWh');
  const peakRate = m.peak_24h_power_rate != null ? `峰值 ${Number(m.peak_24h_power_rate).toFixed(2)} kWh/h` : '';

  const acOn = ac.power_on === true;
  const acBadgeCls = acOn ? 'green' : 'neutral';
  const acStateTxt = acOn
    ? `${ac.mode_name || '运行'} ${ac.target_temp != null ? ac.target_temp + '°C' : ''}`
    : '已关机';
  const acPowerW = ac.realtime_power_w != null ? `${Math.round(ac.realtime_power_w)} W` : '--';
  const acAvgW = ac.avg_24h_power_w != null ? `24h 均功 ${Number(ac.avg_24h_power_w).toFixed(0)} W` : '';
  const ac24Kwh = ac.consumed_24h_kwh != null ? `24h ${Number(ac.consumed_24h_kwh).toFixed(2)} kWh` : '';

  const indoorT = ac.indoor_temp != null ? `${Number(ac.indoor_temp).toFixed(1)}°C` : '--';
  const outdoorT = ac.outdoor_temp != null ? `${Number(ac.outdoor_temp).toFixed(1)}°C` : '--';
  const acTotalKwh = ac.total_energy_kwh != null ? `累计 ${Number(ac.total_energy_kwh).toFixed(2)} kWh` : '';

  const meterAge = m.last_ok_ts ? fmtRelative(m.last_ok_ts * 1000) : '未采样';
  const acAge = ac.last_ok_ts ? fmtRelative(ac.last_ok_ts * 1000) : '未采样';

  root.innerHTML = `
    <div class="energy-toolbar">
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap">
        <div class="pane-title">${icon('zap', 16)} <span>电表与空调能源看板</span></div>
        <span class="subtle" style="font-size:11.5px">电表 ${esc(meterAge)} · 空调 ${esc(acAge)}</span>
      </div>
      <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap">
        <div class="segmented" id="energy-range-seg">
          <button class="seg-btn ${energyRange === '24h' ? 'active' : ''}" data-er="24h">24h</button>
          <button class="seg-btn ${energyRange === '7d' ? 'active' : ''}" data-er="7d">7 天</button>
          <button class="seg-btn ${energyRange === '30d' ? 'active' : ''}" data-er="30d">30 天</button>
        </div>
        <button class="ghost-btn sm" id="btn-sample-meter">${icon('refresh', 13)} 采电表</button>
        <button class="ghost-btn sm" id="btn-sample-ac">${icon('snowflake', 13)} 采空调</button>
        <a class="ghost-btn sm" href="/energy/" target="_blank" rel="noopener">${icon('external-link', 13)} 独立页</a>
      </div>
    </div>

    <section class="energy-kpi-grid">
      <div class="panel-clean energy-kpi-card">
        <div class="micro-stat-lbl">${icon('zap', 12)} 账户余额 & 余电</div>
        <div class="energy-kpi-val num" style="color:var(--amber)">${esc(curBal)}</div>
        <div class="micro-stat-sub num">${esc(curPwr)} · ${esc(estDays)}</div>
        ${priceStr ? `<div class="micro-stat-sub num">${esc(priceStr)} · 本月 ${fmtVal(meta.month_usage_kwh, 1, ' 度')}</div>` : ''}
      </div>

      <div class="panel-clean energy-kpi-card energy-kpi-highlight">
        <div class="micro-stat-lbl">${icon('flame', 12)} 30 天平均日电费</div>
        <div class="energy-kpi-val num" style="color:var(--indigo)">${esc(avg30dCost)}</div>
        <div class="micro-stat-sub num">${esc(avg30dPwr)}${covDays ? ' · ' + esc(covDays) : ''}</div>
        ${avg7dCost ? `<div class="micro-stat-sub num">${esc(avg7dCost)}</div>` : ''}
      </div>

      <div class="panel-clean energy-kpi-card">
        <div class="micro-stat-lbl">${icon('activity', 12)} 近 24 小时电表消耗</div>
        <div class="energy-kpi-val num">${esc(c24Bal)}</div>
        <div class="micro-stat-sub num">${esc(c24Pwr)}${peakRate ? ' · ' + esc(peakRate) : ''}</div>
      </div>

      <div class="panel-clean energy-kpi-card">
        <div style="display:flex;justify-content:space-between;align-items:center;gap:6px">
          <div class="micro-stat-lbl">${icon('snowflake', 12)} 美的空调实时</div>
          <span class="badge ${acBadgeCls}">${esc(acStateTxt)}</span>
        </div>
        <div class="energy-kpi-val num" style="color:var(--emerald)">${esc(acPowerW)}</div>
        <div class="micro-stat-sub num">${esc(acAvgW)}${ac24Kwh ? ' · ' + esc(ac24Kwh) : ''}</div>
      </div>

      <div class="panel-clean energy-kpi-card">
        <div class="micro-stat-lbl">${icon('thermometer', 12)} 室内外温度</div>
        <div class="energy-kpi-val num" style="color:var(--cyan)">${esc(indoorT)}</div>
        <div class="micro-stat-sub num">室外 ${esc(outdoorT)}${acTotalKwh ? ' · ' + esc(acTotalKwh) : ''}</div>
      </div>
    </section>

    <section class="panel-clean">
      <div class="pane-head">
        <div class="pane-title">${icon('layers', 15)} <span>近 30 天每日电费与用电量</span></div>
        <span class="badge indigo num">30日均 ${esc(avg30dCost)}</span>
      </div>
      <div id="chart-energy-daily" class="echarts-box tall"></div>
    </section>

    <section class="energy-charts-split">
      <div class="panel-clean">
        <div class="pane-head">
          <div class="pane-title">${icon('zap', 15)} <span>电表余额与余电走势</span></div>
          <span class="subtle num" style="font-size:11.5px">${samples.length} 点</span>
        </div>
        <div id="chart-energy-meter" class="echarts-box"></div>
      </div>

      <div class="panel-clean">
        <div class="pane-head">
          <div class="pane-title">${icon('snowflake', 15)} <span>空调功率与室内外温度</span></div>
          <span class="subtle num" style="font-size:11.5px">${acSamples.length} 点</span>
        </div>
        <div id="chart-energy-ac" class="echarts-box"></div>
      </div>
    </section>
  `;

  root.querySelectorAll('#energy-range-seg .seg-btn').forEach(btn => {
    btn.onclick = () => {
      if (energyLoading) return;
      energyRange = btn.dataset.er;
      renderEnergy(callbacks, true);
    };
  });

  const btnMeter = document.getElementById('btn-sample-meter');
  if (btnMeter) {
    btnMeter.onclick = async () => {
      btnMeter.disabled = true;
      try {
        await apiFetch('/api/v1/energy/sample', { method: 'POST', body: '{}' });
        await renderEnergy(callbacks, true);
      } catch (err) {
        callbacks?.showError?.(err.message);
      } finally {
        btnMeter.disabled = false;
      }
    };
  }

  const btnAc = document.getElementById('btn-sample-ac');
  if (btnAc) {
    btnAc.onclick = async () => {
      btnAc.disabled = true;
      try {
        await apiFetch('/api/v1/energy/ac/sample', { method: 'POST', body: '{}' });
        await renderEnergy(callbacks, true);
      } catch (err) {
        callbacks?.showError?.(err.message);
      } finally {
        btnAc.disabled = false;
      }
    };
  }

  requestAnimationFrame(() => {
    renderEnergyDailyChart('chart-energy-daily', daily, m.avg_30d_daily_balance);
    renderEnergyMeterChart('chart-energy-meter', samples);
    renderEnergyAcChart('chart-energy-ac', acSamples);
  });
}
