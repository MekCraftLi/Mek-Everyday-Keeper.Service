// 04 机器 MACHINES · Devices / Hardware Telemetry / Mek-Net 4-Link Observability / App Dictionary

import { state } from '../store.js';
import {
  esc, numUnit, fmtNumRaw, fmtBps, fmtBytes, fmtDur, fmtRelTime, fmtDateTime,
  renderStatusBadge, statusGlyph,
} from '../util/format.js';
import { triggerRouterProbe } from '../api.js';
import { readings } from '../viz/instruments.js';
import { panelHTML, icon, rawPanel } from '../ui/panel.js';
import { renderAuditMatrix } from '../viz/gauges.js';
import { renderMekNetTopology } from '../viz/topology.js';
import {
  renderMetricBandChart, renderMirroredNetChart,
  renderMobileStateChart, renderNetLinksSeriesChart,
  renderRouterCompareChart, renderRouterTrafficChart,
} from '../viz/charts.js';
import { openDeviceInspector } from '../ui/drawer.js';
import { toast } from '../ui/toast.js';
import {
  buildFleetNodesSection, wireFleetNodesSection,
  renderFleetServicesSub,
  buildFleetNetControlsSection, wireFleetNetControlsSection,
  renderFleetStorageSub, renderFleetEnvSub,
} from './fleet.js';

function statsOfBuckets(buckets = []) {
  if (!buckets.length) return { cur: null, min: null, max: null, avg: null, count: 0 };
  let min = Infinity, max = -Infinity, sum = 0, cnt = 0;
  for (const b of buckets) {
    if (b.min != null) min = Math.min(min, Number(b.min));
    if (b.max != null) max = Math.max(max, Number(b.max));
    sum += Number(b.avg ?? 0) * (b.count ?? 1);
    cnt += Number(b.count ?? 1);
  }
  return {
    cur: buckets[buckets.length - 1]?.avg ?? null,
    min: Number.isFinite(min) ? min : null,
    max: Number.isFinite(max) ? max : null,
    avg: cnt ? sum / cnt : null,
    count: cnt,
  };
}

export function renderMachinesView(root, ctx) {
  const sub = state.subRoute || state.machinesSub || 'devices';
  if (sub === 'services') return renderFleetServicesSub(root, ctx);
  if (sub === 'telemetry') return renderTelemetrySub(root);
  if (sub === 'net') return renderNetSub(root, ctx);
  if (sub === 'storage') return renderFleetStorageSub(root, ctx);
  if (sub === 'env') return renderFleetEnvSub(root, ctx);
  if (sub === 'apps') return renderAppsSub(root, ctx);
  return renderDevicesSub(root, ctx);
}

function deviceIconName(os) {
  if (os === 'android') return 'phone';
  if (os === 'freertos-bk7252nl') return 'camera';
  if (os === 'openwrt') return 'router';
  return 'machines';
}

function deviceConnLabel(d) {
  if (d.os === 'openwrt') return d.collecting ? 'IPIP 直连' : '离线';
  if (d.os === 'freertos-bk7252nl') return d.collecting ? 'Wi-Fi' : '低功耗休眠';
  return d.tailscale_online ? d.tailscale_mode || '在线' : '离线';
}

function renderDevicesSub(root, ctx) {
  const devs = state.devices.filter(d=>!state.deviceId || state.deviceId === d.id);
  const cards = devs.map(d=>`<button class="machine-row inspect-dev-btn" data-dev="${esc(d.id)}">
    <span class="device-symbol">${icon(deviceIconName(d.os))}</span>
    <span><strong>${esc(d.name || d.id)}</strong> ${renderStatusBadge(d.activity_state)}
      <small>${esc(d.os)} · ${esc(d.collecting?'采集中':'未采集')}</small></span>
    <span class="ellipsis">${esc(d.last_process || '—')}<small class="ellipsis">${esc(d.activity_summary)}</small></span>
    <span>${d.os === 'openwrt' && d.cpu_pct == null && d.mem_pct != null
      ? `MEM ${numUnit(d.mem_pct,'%',1)}<small class="app-track"><i style="width:${Math.max(0,Math.min(100,d.mem_pct || 0))}%;background:var(--v-live)"></i></small>`
      : `CPU ${numUnit(d.cpu_pct,'%',1)}<small class="app-track"><i style="width:${Math.max(0,Math.min(100,d.cpu_pct || 0))}%;background:var(--indigo)"></i></small>`}</span>
    <span>${esc(deviceConnLabel(d))}<small>${fmtRelTime(d.last_metric_at || d.last_seen_at)}</small></span>
    ${icon('right')}
  </button>`).join('');

  const allRouters = (state.routersOverview?.routers || []).filter(r => !state.deviceId || state.deviceId === r.id);
  const routerSeries = allRouters.map(r => ({ ...r, metrics: state.routerMetrics?.[r.id] || {} }));
  const trafficMode = state.routerTrafficMode || 'wan';

  const routerPanel = allRouters.length ? panelHTML({
    title: '路由器资源监控',
    iconName: 'router',
    cls: 'router-panel',
    actions: `
      <div class="seg-group">
        <button type="button" class="seg-btn ${trafficMode === 'wan' ? 'active' : ''}" data-rt-net="wan">WAN 流量</button>
        <button type="button" class="seg-btn ${trafficMode === 'tunnel' ? 'active' : ''}" data-rt-net="tunnel">f2p-lan 隧道</button>
      </div>
      <button type="button" class="btn-outline btn-xs" id="routers-probe-btn">立即采集</button>
      <a href="#/machines/telemetry">详细遥测 →</a>
    `,
    body: `
      <div class="router-cards-grid">
        ${allRouters.map(r => {
          const memTxt = r.mem_pct != null
            ? `${fmtNumRaw(r.mem_pct, 1)}%` + (r.mem_used_mb != null ? ` (${fmtNumRaw(r.mem_used_mb, 0)}/${fmtNumRaw(r.mem_total_mb, 0)}MB)` : '')
            : '—';
          return `<div class="router-card">
            <div class="router-card-head">
              <div>
                <strong>${esc(r.name)}</strong>
                <span class="muted num" style="margin-left:8px">${esc(r.ip)} · ${esc(r.arch || 'Linux')}</span>
              </div>
              ${renderStatusBadge(r.online ? 'active' : 'offline', r.online ? '在线' : '离线')}
            </div>
            <div class="router-kpis num">
              <div><span class="muted">CPU</span><span class="k-val">${numUnit(r.cpu_pct, '%', 1)}</span></div>
              <div><span class="muted">内存</span><span class="k-val">${esc(memTxt)}</span></div>
              <div><span class="muted">温度</span><span class="k-val">${numUnit(r.temp_c, '°C', 1)}</span></div>
              <div><span class="muted">1m 负载</span><span class="k-val">${r.load1 != null ? fmtNumRaw(r.load1, 2) : '—'}</span></div>
              <div><span class="muted">闪存 (${esc(r.disk_mount)})</span><span class="k-val">${numUnit(r.disk_pct, '%', 1)}</span></div>
              <div><span class="muted">Conntrack</span><span class="k-val">${r.conntrack != null ? fmtNumRaw(r.conntrack) : '—'}</span></div>
              <div><span class="muted">运行时间</span><span class="k-val">${r.uptime_sec != null ? esc(fmtDur(r.uptime_sec * 1000)) : '—'}</span></div>
              <div><span class="muted">节点角色</span><span class="k-val">${esc(r.role === 'station' ? 'Station' : r.role === 'home' ? 'Home' : r.role || '—')}</span></div>
              <div class="k-wide"><span class="muted">WAN (${esc(r.wan_iface)})</span><span class="k-val">${r.wan_rx_bps != null ? `↓ ${fmtBps(r.wan_rx_bps)} · ↑ ${fmtBps(r.wan_tx_bps)}` : '—'}</span></div>
              <div class="k-wide"><span class="muted">隧道 (${esc(r.tunnel_iface || 'f2p-lan')})</span><span class="k-val">${r.tunnel_rx_bps != null ? `↓ ${fmtBps(r.tunnel_rx_bps)} · ↑ ${fmtBps(r.tunnel_tx_bps)}` : '—'}</span></div>
            </div>
          </div>`;
        }).join('')}
      </div>
      <div class="grid-12">
        <div class="span-4"><div class="diag-sub num">CPU 占用率 (%)</div><div id="rt-dev-cpu" style="height:210px"></div></div>
        <div class="span-4"><div class="diag-sub num">内存占用率 (%)</div><div id="rt-dev-mem" style="height:210px"></div></div>
        <div class="span-4"><div class="diag-sub num">SoC 温度 (°C)</div><div id="rt-dev-temp" style="height:210px"></div></div>
        <div class="span-12"><div class="diag-sub num">${trafficMode === 'tunnel' ? 'IPIP 隧道 (f2p-lan) 吞吐 (Mbps)' : 'WAN 口实时吞吐 (Mbps)'}</div><div id="rt-dev-net" style="height:210px"></div></div>
      </div>
    `,
  }) : '';

  root.innerHTML = panelHTML({title:'设备状态',iconName:'machines',
    actions:'<a href="#/machines/telemetry">硬件遥测 →</a>',
    body:cards || '<div class="empty-line">暂无注册设备</div>'}) +
    buildFleetNodesSection() +
    routerPanel +
    (state.netOverview?.links?.length ? panelHTML({ title:'链路概览', iconName:'signal',
      cls:'machine-topo',actions:'<a href="#/machines/net">Mek-Net →</a>',body:renderMekNetTopology(state.netOverview) }) : '');
  wireFleetNodesSection(root, { ...ctx, rerender: () => renderDevicesSub(root, ctx) });

  if (routerSeries.length) {
    renderRouterCompareChart('rt-dev-cpu', {
      seriesList: routerSeries.map(r => ({ name: r.name, buckets: r.metrics.cpu || [] })),
      unit: '%', yMax: 100, warnLine: 85, decimals: 1,
    });
    renderRouterCompareChart('rt-dev-mem', {
      seriesList: routerSeries.map(r => ({ name: r.name, buckets: r.metrics.mem || [] })),
      unit: '%', yMax: 100, warnLine: 85, decimals: 1,
    });
    renderRouterCompareChart('rt-dev-temp', {
      seriesList: routerSeries.map(r => ({ name: r.name, buckets: r.metrics.temp || [] })),
      unit: '°C', warnLine: 80, decimals: 1,
    });
    renderRouterTrafficChart('rt-dev-net', {
      routers: routerSeries,
      useTunnel: trafficMode === 'tunnel',
    });
  }

  root.querySelectorAll('.inspect-dev-btn').forEach(btn => {
    btn.onclick = () => {
      const dev = state.devices.find(d => d.id === btn.dataset.dev);
      if (dev) openDeviceInspector(dev);
    };
  });
  root.querySelectorAll('[data-rt-net]').forEach(btn => {
    btn.onclick = () => {
      state.routerTrafficMode = btn.dataset.rtNet;
      renderDevicesSub(root, ctx);
    };
  });
  root.querySelector('#routers-probe-btn')?.addEventListener('click', async btnEv => {
    const b = btnEv.currentTarget;
    b.disabled = true;
    b.textContent = '采集中…';
    try {
      const ov = await triggerRouterProbe();
      state.routersOverview = ov;
      toast('已完成路由器实时采集', 'pass');
      await ctx?.refresh?.();
    } catch (e) {
      toast(`采集失败: ${e.message}`, 'crit');
    } finally {
      b.disabled = false;
      b.textContent = '立即采集';
    }
  });
}

function renderTelemetrySub(root) {
  const m = state.metrics || {};
  const selected = state.devices.find(d=>d.id===state.deviceId);
  const desktop = !selected || ['windows', 'linux', 'darwin'].includes(selected.os);
  const phone = !selected || selected.os === 'android';
  const routerDevs = state.devices.filter(d => d.os === 'openwrt' && (!state.deviceId || state.deviceId === d.id));
  const rmMap = state.routerMetrics || {};

  const instrument = (title,id,buckets,unit,span=6) => {
    const stats = statsOfBuckets(buckets || []);
    const values = buckets && readings([['最新',numUnit(stats.cur,unit,1),'v-shadow'],
      ['均值',numUnit(stats.avg,unit,1)],['最低',numUnit(stats.min,unit,1)],['最高',numUnit(stats.max,unit,1)]]);
    return panelHTML({ title,span,iconName:'now',body:`${values || ''}<div id="${id}" style="height:220px"></div>` });
  };

  const routerSections = routerDevs.map(r => {
    const rm = rmMap[r.id] || {};
    const slug = r.id.replace(/[^a-zA-Z0-9_-]/g, '_');
    return `
      ${instrument(`${r.name} · 处理器`, `tel-rt-${slug}-cpu`, rm.cpu, '%', 4)}
      ${instrument(`${r.name} · 内存`, `tel-rt-${slug}-mem`, rm.mem, '%', 4)}
      ${instrument(`${r.name} · SoC 温度`, `tel-rt-${slug}-temp`, rm.temp, '°C', 4)}
      ${instrument(`${r.name} · 系统负载 Load1`, `tel-rt-${slug}-load`, rm.load1, '', 6)}
      ${instrument(`${r.name} · 闪存占用`, `tel-rt-${slug}-disk`, rm.disk, '%', 6)}
      ${instrument(`${r.name} · WAN 吞吐`, `tel-rt-${slug}-wan`, null, '', 6)}
      ${instrument(`${r.name} · IPIP 隧道 (f2p-lan)`, `tel-rt-${slug}-tun`, null, '', 6)}
    `;
  }).join('');

  root.innerHTML = `<div class="grid-12">
    ${desktop ? instrument('处理器','tel-cpu',m.cpu,'%')+instrument('内存','tel-mem',m.mem,'%')+
      instrument('桌面网络','tel-net',null,'',12) : ''}
    ${phone ? instrument('手机电量','tel-bat',m.batLvl,'%')+instrument('电池温度','tel-mob-state',m.batTemp,'°C')+
      instrument('手机网络','tel-mob-net',null,'',12) : ''}
    ${routerSections}
    ${rawPanel('采样数据', { m, routerMetrics: rmMap, routersOverview: state.routersOverview })}
  </div>`;

  if (desktop) {
    renderMetricBandChart('tel-cpu', { buckets: m.cpu, name: 'CPU', unit: '%', color: 'var(--dev-win)', warnLine: 85, yMax: 100 });
    renderMetricBandChart('tel-mem', { buckets: m.mem, name: 'MEM', unit: '%', color: 'var(--series-3)', warnLine: 85, yMax: 100 });
    renderMirroredNetChart('tel-net', { rx: m.rx, tx: m.tx });
  }
  if (phone) {
    renderMirroredNetChart('tel-mob-net',{rx:m.mobRx,tx:m.mobTx});
    renderMetricBandChart('tel-bat', { buckets: m.batLvl, name: '电量', unit: '%', color: 'var(--dev-phone)', warnLine: 20, yMax: 100 });
    renderMobileStateChart('tel-mob-state', { temp: m.batTemp, charging: m.batChg, screen: m.screenOn });
  }
  routerDevs.forEach((r, idx) => {
    const rm = rmMap[r.id] || {};
    const slug = r.id.replace(/[^a-zA-Z0-9_-]/g, '_');
    const col = idx === 0 ? 'var(--v-shadow)' : 'var(--v-live)';
    renderMetricBandChart(`tel-rt-${slug}-cpu`, { buckets: rm.cpu || [], name: 'CPU', unit: '%', color: col, warnLine: 85, yMax: 100 });
    renderMetricBandChart(`tel-rt-${slug}-mem`, { buckets: rm.mem || [], name: 'MEM', unit: '%', color: 'var(--series-3)', warnLine: 85, yMax: 100 });
    renderMetricBandChart(`tel-rt-${slug}-temp`, { buckets: rm.temp || [], name: '温度', unit: '°C', color: 'var(--load-ac)', warnLine: 80 });
    renderMetricBandChart(`tel-rt-${slug}-load`, { buckets: rm.load1 || [], name: 'Load1', unit: '', color: col });
    renderMetricBandChart(`tel-rt-${slug}-disk`, { buckets: rm.disk || [], name: '闪存', unit: '%', color: 'var(--indigo)', warnLine: 85, yMax: 100 });
    renderMirroredNetChart(`tel-rt-${slug}-wan`, { rx: rm.rx || [], tx: rm.tx || [] });
    renderMirroredNetChart(`tel-rt-${slug}-tun`, { rx: rm.tunnelRx || [], tx: rm.tunnelTx || [] });
  });
}

function renderNetSub(root, ctx) {
  const ov = state.netOverview;
  const ser = state.netSeries;
  const bench = state.netBenchmarks;
  const evs = state.netEvents;
  const diag = state.netDiagnostics;

  if (!ov?.available) {
    root.innerHTML = `<div class="grid-12">${panelHTML({ title: '网络状态', span: 12, body: `<div class="empty-line num">Mek-Net 数据暂不可用</div>` })}</div>`;
    return;
  }

  const defLink = (ov.links || []).find(l => l.id === ov.active_default_link) || ov.links?.[0];
  const dl = defLink?.live || {};
  const audit = ov.audit || [];
  const failCount = audit.filter(a => a.status === 'fail').length;
  const warnCount = audit.filter(a => a.status === 'warn').length;

  const row1Left = panelHTML({
    title: '主链路', iconName:'signal',
    span: 12,
    body: `
      <div class="net-hero-grid">
        <div>
          <div style="font-size:26px;font-weight:600">${esc(defLink?.name || ov.active_default_link)}</div>
          <div class="num muted" style="margin-top:4px">${esc(defLink?.protocol || '')} · ${esc(defLink?.station_ip || '')} → ${esc(defLink?.peer_ip || '')} · MTU ${defLink?.mtu ?? '—'} · SSH ${esc(defLink?.ssh_alias_to_peer || '')}</div>
        </div>
        <div class="net-hero-kpis num">
          <div><span class="muted">RTT</span><div class="readout-sub">${numUnit(dl.icmp_rtt_ms ?? dl.tcp_rtt_ms, 'ms', 1)}</div></div>
          <div><span class="muted">P95 RTT</span><div class="readout-sub">${numUnit(dl.icmp_p95_ms, 'ms', 1)}</div></div>
          <div><span class="muted">丢包</span><div class="readout-sub">${numUnit(dl.loss_pct, '%', 1)}</div></div>
          <div><span class="muted">实时速率</span><div class="readout-sub">${fmtBps((dl.rx_bps || 0) + (dl.tx_bps || 0))}</div></div>
        </div>
      </div>
    `,
  });

  const row1Right = panelHTML({
    title: '系统审计',collapsible:true,
    span: 4,
    badge: !audit.length ? '<span class="muted">待检查</span>' : failCount ? `<span class="badge badge-crit">■ ${failCount} 失败</span>` : warnCount ? `<span class="badge badge-warn">▲ ${warnCount} 警告</span>` : `<span class="badge badge-pass">● 全通</span>`,
    body: `
      ${renderAuditMatrix(audit)}
      <div class="audit-list">
        ${audit.map((a, idx) => {
          const g = statusGlyph(a.status);
          return `<div class="audit-row" id="audit-item-${idx}"><span class="status-shape ${g.cls}">${g.glyph}</span><span>${esc(a.title)}</span><span class="muted num">${esc(a.detail || '')}</span></div>`;
        }).join('')}
      </div>
    `,
  });

  const row2Topo = panelHTML({
    title: '网络拓扑',
    span: 6,
    body: renderMekNetTopology(ov),
  });

  const row2Table = panelHTML({
    title: '实时指标',
    span: 6,
    body: `
      <div class="table-scroll">
        <table class="data-table compact">
          <thead><tr><th>链路</th><th>状态</th><th class="right">RTT/P95</th><th class="right">丢包</th><th class="right">速率</th><th class="right">累计</th></tr></thead>
          <tbody>
            ${(ov.links || []).map(l => {
              const lv = l.live || {};
              const isDef = l.id === ov.active_default_link;
              return `
                <tr class="${isDef ? 'row-highlight' : ''}">
                  <td><strong>${isDef ? '★ ' : ''}${esc(l.short_name)}</strong><div class="muted num" style="font-size:11px">${esc(l.station_iface || '')} · ${esc(lv.proto_state || l.transport)}</div></td>
                  <td>${renderStatusBadge(lv.up ? 'pass' : 'fail', lv.up ? 'UP' : 'DOWN')}</td>
                  <td class="right num">${lv.icmp_rtt_ms != null ? `${fmtNumRaw(lv.icmp_rtt_ms, 1)} / ${fmtNumRaw(lv.icmp_p95_ms, 1)}` : lv.tcp_rtt_ms != null ? fmtNumRaw(lv.tcp_rtt_ms, 1) : '—'}</td>
                  <td class="right num">${fmtNumRaw(lv.loss_pct, 1)}%</td>
                  <td class="right num">${fmtBps((lv.rx_bps || 0) + (lv.tx_bps || 0))}</td>
                  <td class="right num">${fmtBytes((lv.rx_bytes || 0) + (lv.tx_bytes || 0))}</td>
                </tr>
              `;
            }).join('')}
          </tbody>
        </table>
      </div>
    `,
  });

  const row3Series = panelHTML({
    title: '链路质量',
    span: 12,
    actions: `
      <div class="seg-group">
        ${[['rtt', '延迟'], ['jitter', '抖动'], ['loss', '丢包'], ['throughput', '吞吐']].map(([k, lbl]) =>
          `<button type="button" class="seg-btn ${state.netSeriesMetric === k ? 'active' : ''}" data-net-metric="${k}">${lbl}</button>`
        ).join('')}
      </div>
      <div class="seg-group">
        ${['1h', '6h', '24h', '7d'].map(r =>
          `<button type="button" class="seg-btn ${state.netSeriesRange === r ? 'active' : ''}" data-net-range="${r}">${r}</button>`
        ).join('')}
      </div>
    `,
    body: `<div id="net-series-chart" class="chart-box" style="height:250px"></div>`,
  });

  const benchLinks = bench?.links || [];
  const row4Bench = panelHTML({
    title: '吞吐压测',
    span: 6,
    body: benchLinks.length ? `
      <div class="bench-list">
        ${benchLinks.map(b => {
          const lt = b.latest || {};
          return `
            <div class="bench-row">
              <div class="bench-head">
                <strong>${esc(b.short_name)}</strong>
                <span class="num muted">额定 ${b.bandwidth_mbps} Mbps · RTT ${lt.rtt_ms != null ? fmtNumRaw(lt.rtt_ms, 1) : '—'}ms · 重传 ${fmtNumRaw(lt.retransmits)}</span>
              </div>
              <div class="bench-bar-line num">
                <span class="muted">TX</span>
                <span class="inline-bar wide"><i style="width:${Math.min(100, Number(b.tx_pct || 0)).toFixed(0)}%;background:var(--v-live)"></i></span>
                <span class="right">${fmtNumRaw(lt.tx_mbps, 1)} Mbps (${fmtNumRaw(b.tx_pct, 0)}%)</span>
              </div>
              <div class="bench-bar-line num">
                <span class="muted">RX</span>
                <span class="inline-bar wide"><i style="width:${Math.min(100, Number(b.rx_pct || 0)).toFixed(0)}%;background:var(--series-3)"></i></span>
                <span class="right">${fmtNumRaw(lt.rx_mbps, 1)} Mbps (${fmtNumRaw(b.rx_pct, 0)}%)</span>
              </div>
            </div>
          `;
        }).join('')}
      </div>
    ` : `<div class="empty-line num">暂无压测记录</div>`,
  });

  const runs = bench?.runs || [];
  const history = panelHTML({
    title: '压测记录', collapsible: true,
    badge: `<span class="muted">${runs.length} 条</span>`,
    body: runs.length ? `<div class="table-scroll"><table class="data-table compact">
      <thead><tr><th>时间</th><th>链路</th><th>时长 s</th><th>TX / RX Mbps</th>
        <th>重传</th><th>RTT ms</th><th>抖动 ms</th><th>结果</th></tr></thead>
      <tbody>${runs.map(run => `<tr>
        <td>${fmtDateTime(run.ts * 1000)}</td><td>${esc(run.link_name || run.link_id)}</td>
        <td>${fmtNumRaw(run.duration_sec)}</td>
        <td>${fmtNumRaw(run.tx_mbps, 2)} / ${fmtNumRaw(run.rx_mbps, 2)}</td>
        <td>${fmtNumRaw(run.retransmits)}</td><td>${fmtNumRaw(run.rtt_ms, 2)}</td>
        <td>${fmtNumRaw(run.jitter_ms, 2)}</td>
        <td class="${run.ok ? 'st-live' : 'st-crit'}">${run.ok ? '正常' : esc(run.error || '失败')}</td>
      </tr>`).join('')}</tbody></table></div>` : '<div class="empty-line">暂无压测记录</div>',
  });

  const evList = evs?.events || [];
  const row4Events = panelHTML({
    title: '链路事件',
    span: 6,
    body: evList.length ? `
      <div class="table-scroll" style="max-height:260px">
        <table class="data-table compact">
          <thead><tr><th>时间</th><th>链路</th><th>类别</th><th>消息</th></tr></thead>
          <tbody>
            ${evList.map(e => `
              <tr>
                <td class="num muted">${fmtDateTime(e.ts * 1000).slice(5)}</td>
                <td class="num">${esc(e.link_name || e.link_id || '—')}</td>
                <td><span class="badge ${e.level === 'error' ? 'badge-crit' : e.level === 'warn' ? 'badge-warn' : 'badge-raw'}">${esc(e.category || e.level)}</span></td>
                <td>${esc(e.message)}</td>
              </tr>
            `).join('')}
          </tbody>
        </table>
      </div>
    ` : `<div class="empty-line num">暂无链路事件</div>`,
  });

  const latestDiag = diag?.latest || {};
  const row5Diag = panelHTML({
    title: '诊断快照',
    span: 12,
    collapsible: true,
    collapsed: !state.debugL3,
    actions: `<button type="button" class="btn-outline btn-xs" id="net-copy-diag">复制全部诊断 JSON</button>`,
    body: `
      <div class="diag-4grid">
        <div><div class="diag-sub num">ip route (IPv4)</div><pre class="raw-pre">${esc(latestDiag.ip_route_v4 || '—')}</pre></div>
        <div><div class="diag-sub num">ip -6 rule (IPv6)</div><pre class="raw-pre">${esc(latestDiag.ip_rule_v6 || '—')}</pre></div>
        <div><div class="diag-sub num">tailscale netcheck</div><pre class="raw-pre">${esc(latestDiag.tailscale_netcheck || '—')}</pre></div>
        <div><div class="diag-sub num">ipv6_route & samples</div><pre class="raw-pre">${esc(JSON.stringify({ ipv6_route: latestDiag.ipv6_route, samples: latestDiag.samples }, null, 2))}</pre></div>
      </div>
    `,
  });

  root.innerHTML = `<div class="grid-12">${row1Left}${row2Topo}${row2Table}${buildFleetNetControlsSection()}${row3Series}${row4Bench}${row4Events}${row1Right}${history}${row5Diag}${rawPanel('链路数据',{ov,ser,bench,evs,diag})}</div>`;
  wireFleetNetControlsSection(root, { ...ctx, rerender: () => renderNetSub(root, ctx) });
  renderNetLinksSeriesChart('net-series-chart', ser || {}, state.netSeriesMetric);

  const auditDots = root.querySelectorAll('[data-audit-idx]');
  const auditRows = root.querySelectorAll('.audit-row');
  auditDots.forEach((btn, i) => {
    btn.onclick = () => {
      auditDots.forEach(dot => dot.setAttribute('aria-pressed', dot === btn));
      auditRows.forEach((row, j) => row.classList.toggle('selected', i === j));
      auditRows[i].scrollIntoView({ block: 'nearest' });
    };
  });
  root.querySelectorAll('[data-net-metric]').forEach(btn => {
    btn.onclick = () => {
      state.netSeriesMetric = btn.dataset.netMetric;
      renderNetSub(root, ctx);
    };
  });
  root.querySelectorAll('[data-net-range]').forEach(btn => {
    btn.onclick = () => {
      state.netSeriesRange = btn.dataset.netRange;
      ctx.reloadNetSeries?.(state.netSeriesRange);
    };
  });
  root.querySelector('#net-copy-diag')?.addEventListener('click', () => {
    navigator.clipboard?.writeText(JSON.stringify(diag || {}, null, 2));
    toast('已复制 Mek-Net 诊断快照 JSON', 'pass');
  });
}

function renderAppsSub(root, ctx) {
  const list = state.appEntities || [];
  root.innerHTML = `
    <div class="grid-12">
      ${panelHTML({
        title: '应用词典', badge: `<span class="muted">${list.length}</span>`,
        span: 12,
        actions: `
          <input type="search" id="apps-dict-search" aria-label="搜索应用" class="input-sm" placeholder="筛选应用名称或进程键…" />
          <button type="button" class="btn-outline btn-xs" id="apps-reload">重新载入缓存</button>
        `,
        body: `
          <div class="table-scroll" style="max-height:540px">
            <table class="data-table compact" id="apps-dict-table">
              <thead><tr><th>图标</th><th>显示名称</th><th>进程键 (external_key)</th><th>设备</th></tr></thead>
              <tbody>
                ${list.map(e => `
                  <tr data-search="${esc(`${e.data_json?.app_label || ''} ${e.external_key || ''} ${e.device_id || ''}`).toLowerCase()}">
                    <td>${e.data_json?.icon_data_url ? `<img class="app-ico" src="${esc(e.data_json.icon_data_url)}" alt="" />` : '<span class="app-ico-dot"></span>'}</td>
                    <td><strong>${esc(e.data_json?.app_label || '—')}</strong></td>
                    <td class="num">${esc(e.external_key || '—')}</td>
                    <td class="num muted">${esc(e.device_id || '—')}</td>
                  </tr>
                `).join('')}
              </tbody>
            </table>
          </div>
        `,
      })}
    </div>
  `;
  root.querySelector('#apps-dict-search')?.addEventListener('input', e => {
    const q = e.target.value.trim().toLowerCase();
    root.querySelectorAll('#apps-dict-table tbody tr').forEach(tr => {
      tr.classList.toggle('hidden', Boolean(q && !tr.dataset.search.includes(q)));
    });
  });
  root.querySelector('#apps-reload')?.addEventListener('click', () => ctx.reloadAppEntities?.());
}
