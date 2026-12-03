import { store, deviceById } from '../api.js';
import { icon } from '../icons.js';
import { esc, fmtRelative } from '../utils.js';
import { renderTimeSeriesChart } from '../charts.js';

function statsBadge(buckets, unit, scale = 1) {
  if (!buckets || !buckets.length) return '<span class="subtle" style="font-size:11px">暂无采样</span>';
  const vals = buckets.map(b => b.avg * scale);
  const cur = vals[vals.length - 1];
  const avg = vals.reduce((a, v) => a + v, 0) / vals.length;
  const max = Math.max(...vals);
  return `<span class="num muted" style="font-size:11.5px">当前 ${cur.toFixed(1)}${unit} · 均值 ${avg.toFixed(1)}${unit} · 峰值 ${max.toFixed(1)}${unit}</span>`;
}

export function renderTelemetry() {
  const root = document.getElementById('telemetry-root');
  if (!root) return;

  const sel = deviceById(store.deviceId);
  const showDesktop = !sel || sel.os !== 'android';
  const showMobile = (!sel && store.devices.some(d => d.os === 'android')) || (sel && sel.os === 'android');

  const matrixRows = store.devices.map(d => {
    const isMob = d.os === 'android';
    const act = d.activity_state || 'offline';
    const stCls = act === 'active' || act === 'meeting' ? 'green' : act === 'idle' ? 'amber' : act === 'standby' ? 'indigo' : 'neutral';
    const linkCls = d.tailscale_mode === 'direct' ? 'green' : d.tailscale_mode === 'relay' ? 'amber' : 'neutral';
    const linkTxt = d.tailscale_mode === 'direct'
      ? '直连 P2P'
      : d.tailscale_mode === 'relay'
        ? `DERP 中转 (${d.tailscale_relay || '-'})`
        : '离线/未知';

    const vitals = isMob
      ? (d.battery_pct != null ? `电量 ${Math.round(d.battery_pct)}%${d.battery_temp_c != null ? ' · ' + d.battery_temp_c.toFixed(1) + '°C' : ''}${d.battery_charging >= 0.5 ? ' · 充电中' : ''}` : '--')
      : (d.cpu_pct != null ? `CPU ${d.cpu_pct.toFixed(1)}%` : '--');

    return `
      <tr>
        <td>
          <div style="display:inline-flex;align-items:center;gap:7px">
            ${icon(isMob ? 'smartphone' : 'monitor', 14)}
            <div>
              <strong>${esc(d.name)}</strong>
              <div class="subtle" style="font-size:11px">${esc(d.id)}</div>
            </div>
          </div>
        </td>
        <td><span class="badge ${stCls}">${esc(d.activity_summary || d.power_state || '-')}</span></td>
        <td><span class="badge ${linkCls}">${icon('network', 11)} ${esc(linkTxt)}</span></td>
        <td class="num muted" style="font-size:11.5px">${esc(d.tailscale_ip || '-')}${d.cur_addr ? '<div class="subtle">' + esc(d.cur_addr) + '</div>' : ''}</td>
        <td class="num">${esc(vitals)}</td>
        <td class="num muted">${fmtRelative(Math.max(d.last_seen_at || 0, d.last_event_at || 0))}</td>
      </tr>
    `;
  }).join('');

  root.innerHTML = `
    <section class="panel-clean">
      <div class="pane-head">
        <div class="pane-title">${icon('network', 15)} <span>双端节点与 Tailscale 链路矩阵</span></div>
        <span class="subtle" style="font-size:11.5px">结合实时事件、遥测心跳与本机 tailscaled.sock 状态综合判定</span>
      </div>
      <div style="overflow-x:auto">
        <table class="matrix-table">
          <thead>
            <tr><th>设备节点</th><th>当前电源与行为状态</th><th>Tailscale 链路</th><th>对端地址</th><th>核心指标</th><th>最近上报</th></tr>
          </thead>
          <tbody>${matrixRows || '<tr><td colspan="6" class="muted">暂无已注册设备</td></tr>'}</tbody>
        </table>
      </div>
    </section>

    ${showDesktop ? `
      <section class="telemetry-group">
        <div class="section-micro" style="display:flex;align-items:center;gap:6px">${icon('monitor', 13)} 桌面主机性能遥测（Windows）</div>
        <div class="telemetry-grid">
          <div class="panel-clean">
            <div class="pane-head">
              <div class="pane-title">${icon('cpu', 15)} <span>CPU 与内存使用率</span></div>
              ${statsBadge(store.metrics.cpu, '%')}
            </div>
            <div id="tel-pc-compute" class="echarts-box"></div>
          </div>
          <div class="panel-clean">
            <div class="pane-head">
              <div class="pane-title">${icon('wifi', 15)} <span>桌面网络吞吐 (KB/s)</span></div>
              ${statsBadge(store.metrics.rx, ' KB/s', 1 / 1024)}
            </div>
            <div id="tel-pc-net" class="echarts-box"></div>
          </div>
        </div>
      </section>
    ` : ''}

    ${showMobile ? `
      <section class="telemetry-group">
        <div class="section-micro" style="display:flex;align-items:center;gap:6px">${icon('smartphone', 13)} 移动终端状态遥测（Android）</div>
        <div class="telemetry-grid">
          <div class="panel-clean">
            <div class="pane-head">
              <div class="pane-title">${icon('battery', 15)} <span>电池电量 (%) 与充电状态</span></div>
              ${statsBadge(store.metrics.batLvl, '%')}
            </div>
            <div id="tel-mob-bat" class="echarts-box"></div>
          </div>
          <div class="panel-clean">
            <div class="pane-head">
              <div class="pane-title">${icon('thermometer', 15)} <span>电池温度 (°C)</span></div>
              ${statsBadge(store.metrics.batTemp, '°C')}
            </div>
            <div id="tel-mob-temp" class="echarts-box"></div>
          </div>
          <div class="panel-clean">
            <div class="pane-head">
              <div class="pane-title">${icon('activity', 15)} <span>亮屏活动脉冲 (1=亮屏 / 0=息屏)</span></div>
              ${statsBadge(store.metrics.screenOn, '')}
            </div>
            <div id="tel-mob-screen" class="echarts-box"></div>
          </div>
          <div class="panel-clean">
            <div class="pane-head">
              <div class="pane-title">${icon('wifi', 15)} <span>手机网络速率 (KB/s)</span></div>
              ${statsBadge(store.metrics.mobRx, ' KB/s', 1 / 1024)}
            </div>
            <div id="tel-mob-net" class="echarts-box"></div>
          </div>
        </div>
      </section>
    ` : ''}
  `;

  requestAnimationFrame(() => {
    if (showDesktop) {
      renderTimeSeriesChart('tel-pc-compute', [
        { name: 'CPU %', buckets: store.metrics.cpu, color: '#6366f1' },
        { name: '内存 %', buckets: store.metrics.mem, color: '#8b5cf6' },
      ], { unit: '%', ySuffix: '%', max: 100 });

      renderTimeSeriesChart('tel-pc-net', [
        { name: '下行 KB/s', buckets: store.metrics.rx, scale: 1 / 1024, color: '#10b981' },
        { name: '上行 KB/s', buckets: store.metrics.tx, scale: 1 / 1024, color: '#f59e0b' },
      ], { unit: ' KB/s' });
    }
    if (showMobile) {
      renderTimeSeriesChart('tel-mob-bat', [
        { name: '电量 %', buckets: store.metrics.batLvl, color: '#10b981' },
        { name: '充电 (×100)', buckets: store.metrics.batChg, scale: 100, step: 'end', area: false, color: '#f59e0b' },
      ], { unit: '%', ySuffix: '%', max: 100 });

      renderTimeSeriesChart('tel-mob-temp', [
        { name: '电池温度', buckets: store.metrics.batTemp, color: '#f43f5e' },
      ], { unit: '°C', ySuffix: '°C' });

      renderTimeSeriesChart('tel-mob-screen', [
        { name: '亮屏状态', buckets: store.metrics.screenOn, step: 'end', color: '#06b6d4' },
      ], { max: 1.2 });

      renderTimeSeriesChart('tel-mob-net', [
        { name: '下行 KB/s', buckets: store.metrics.mobRx, scale: 1 / 1024, color: '#10b981' },
        { name: '上行 KB/s', buckets: store.metrics.mobTx, scale: 1 / 1024, color: '#f59e0b' },
      ], { unit: ' KB/s', emptyText: '等待手机端同步流量速率样本' });
    }
  });
}
