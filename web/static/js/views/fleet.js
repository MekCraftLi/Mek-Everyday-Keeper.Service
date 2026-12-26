// Unified MEK Fleet Control Plane & 3-Tier Public Storage Views
// Fits natively inside Everyday Keeper's graphite/paper "夜间工作台" aesthetic.

import { state } from '../store.js';
import { esc, numUnit, fmtBytes, fmtRelTime, fmtDateTime } from '../util/format.js';
import { panelHTML, rawPanel } from '../ui/panel.js';
import { toast } from '../ui/toast.js';
import {
  probeFleetNode, syncFleetNode, fetchFleetDiscovery, upsertFleetNode,
  controlFleetService, fetchFleetServiceLogs,
  syncFleetDomains, controlMekNet,
  fetchFleetManifest, renderFleetManifest, fetchFleetAudit,
  fetchStorageList, runStorageBackup, runStorageHygiene,
} from '../api.js';

function pill(text, tone = 'muted') {
  const colorMap = {
    live: 'var(--v-live)',
    warn: 'var(--s-warn)',
    crit: 'var(--s-crit)',
    indigo: 'var(--indigo)',
    muted: 'var(--fg-2)',
  };
  const c = colorMap[tone] || colorMap.muted;
  return `<span class="num" style="display:inline-flex;align-items:center;padding:1px 7px;border-radius:999px;border:1px solid ${c};color:${c};font-size:11px;line-height:1.5;white-space:nowrap">${esc(text)}</span>`;
}

function progressBar(pct, warnPct = 80, critPct = 90) {
  const v = Math.max(0, Math.min(100, Number(pct || 0)));
  const color = v >= critPct ? 'var(--s-crit)' : v >= warnPct ? 'var(--s-warn)' : 'var(--v-live)';
  return `<div style="height:6px;border-radius:999px;background:var(--bg-raised);overflow:hidden;margin-top:6px"><i style="display:block;height:100%;width:${v}%;background:${color}"></i></div>`;
}

function nodeGuardBadge(spec) {
  if (spec.management === 'passive' || spec.touch === 'never') return pill('只读零接触', 'warn');
  if (spec.management === 'push-only') return pill('Push 上报', 'indigo');
  if (spec.constraints?.forbid_flash_logging) return pill('闪存保护', 'indigo');
  if (spec.management === 'local') return pill('中心 Hub', 'live');
  return pill('受管节点', 'live');
}

// ---------------------------------------------------------------------------
// 1. Unified Fleet Nodes & Discovery Panel (embedded inside #machines/devices)
// ---------------------------------------------------------------------------
export function buildFleetNodesSection() {
  const ov = state.fleetOverview;
  if (!ov || !Array.isArray(ov.nodes)) return '';

  const nodes = ov.nodes;
  const onlineCnt = nodes.filter(n => n.online).length;
  const rows = nodes.map(n => {
    const s = n.spec || {};
    const readOnly = s.management === 'passive' || s.touch === 'never' || s.management === 'push-only';
    const statusBadge = s.management === 'passive' || s.touch === 'never'
      ? pill('被动档案', 'muted')
      : n.online ? pill('在线', 'live') : pill('离线', s.access?.allow_offline ? 'muted' : 'crit');
    const memTxt = n.mem_pct != null ? `${numUnit(n.mem_pct, '%', 1)}` : (s.constraints?.ram_total_mb ? `${s.constraints.ram_total_mb}M` : '—');
    const diskTxt = n.disk_pct != null ? numUnit(n.disk_pct, '%', 0) : '—';
    const rootPath = s.paths?.mek_root || '—';
    const actions = readOnly
      ? `<span class="muted" style="font-size:11.5px">严禁探测/变更</span>`
      : `<button type="button" class="btn-outline btn-xs" data-fleet-probe="${esc(s.id)}">探测</button>
         <button type="button" class="btn-outline btn-xs" data-fleet-sync="${esc(s.id)}">同步规范</button>`;
    return `<tr>
      <td><strong>${esc(s.name || s.id)}</strong><div class="num muted" style="font-size:11px">${esc(s.id)} · ${esc(s.domain || '—')}</div></td>
      <td>${statusBadge} ${nodeGuardBadge(s)}</td>
      <td class="num">${esc(s.arch || '—')}<div class="muted" style="font-size:11px">${esc(s.role || '')}</div></td>
      <td class="num">${esc(n.active_ip || s.access?.ip || '—')}</td>
      <td class="num">${esc(rootPath)}<div class="muted" style="font-size:11px">log: ${esc(s.paths?.log_dir || '—')}</div></td>
      <td class="num">MEM ${memTxt} · DSK ${diskTxt}${n.temp_c != null ? ` · ${numUnit(n.temp_c, '°C', 1)}` : ''}</td>
      <td style="white-space:nowrap">${actions}</td>
    </tr>`;
  }).join('');

  const disc = state.fleetDiscovery;
  let discHTML = '';
  if (disc && Array.isArray(disc.devices)) {
    const unmanaged = disc.devices.filter(d => !d.managed);
    discHTML = `<div style="margin-top:12px">
      <div class="diag-sub num">局域网 & Tailscale 发现设备（共 ${disc.devices.length} 台 · 未纳管 ${unmanaged.length} 台）</div>
      <div class="table-scroll" style="max-height:240px">
        <table class="data-table compact">
          <thead><tr><th>IP</th><th>主机名</th><th>MAC</th><th>来源</th><th>状态</th><th>操作</th></tr></thead>
          <tbody>${disc.devices.map((d, idx) => `<tr>
            <td class="num">${esc(d.ip)}</td>
            <td>${esc(d.hostname || '—')}</td>
            <td class="num muted">${esc(d.mac || '—')}</td>
            <td class="num">${esc(d.source || '—')}</td>
            <td>${d.managed ? pill(`已纳管:${d.node_id}`, 'live') : pill('未纳管', 'warn')}</td>
            <td>${d.managed ? '' : `<button type="button" class="btn-outline btn-xs" data-onboard-idx="${idx}">一键登记</button>`}</td>
          </tr>`).join('')}</tbody>
        </table>
      </div>
    </div>`;
  }

  return panelHTML({
    title: '全网节点规范目录',
    iconName: 'machines',
    badge: `<span class="num muted">${onlineCnt}/${nodes.length} 在线</span>`,
    span: 12,
    actions: `
      <a href="#/machines/services">服务编排 →</a>
      <button type="button" class="btn-outline btn-xs" id="fleet-discover-btn">扫描新设备</button>
    `,
    body: `
      <div class="table-scroll">
        <table class="data-table compact">
          <thead><tr><th>节点</th><th>治理态与红线</th><th>架构/角色</th><th>地址</th><th>路径规范</th><th>实时负载</th><th>操作</th></tr></thead>
          <tbody>${rows}</tbody>
        </table>
      </div>
      ${discHTML}
    `,
  });
}

export function wireFleetNodesSection(root, ctx) {
  root.querySelectorAll('[data-fleet-probe]').forEach(btn => {
    btn.onclick = async () => {
      const id = btn.dataset.fleetProbe;
      btn.disabled = true;
      try {
        await probeFleetNode(id);
        toast(`已完成节点 ${id} 实时探测`, 'pass');
        await ctx.reloadFleet?.();
      } catch (e) {
        toast(`探测失败: ${e.message}`, 'crit');
      } finally {
        btn.disabled = false;
      }
    };
  });
  root.querySelectorAll('[data-fleet-sync]').forEach(btn => {
    btn.onclick = async () => {
      const id = btn.dataset.fleetSync;
      btn.disabled = true;
      try {
        await syncFleetNode(id);
        toast(`已向 ${id} 同步探针与规范卡片`, 'pass');
        await ctx.reloadFleet?.();
      } catch (e) {
        toast(`同步失败: ${e.message}`, 'crit');
      } finally {
        btn.disabled = false;
      }
    };
  });
  root.querySelector('#fleet-discover-btn')?.addEventListener('click', async ev => {
    const b = ev.currentTarget;
    b.disabled = true;
    b.textContent = '扫描中…';
    try {
      state.fleetDiscovery = await fetchFleetDiscovery();
      toast(`扫描完成，发现 ${state.fleetDiscovery.unmanaged || 0} 台未纳管设备`, 'pass');
      ctx.rerender?.();
    } catch (e) {
      toast(`扫描失败: ${e.message}`, 'crit');
    } finally {
      b.disabled = false;
      b.textContent = '扫描新设备';
    }
  });
  root.querySelectorAll('[data-onboard-idx]').forEach(btn => {
    btn.onclick = async () => {
      const idx = Number(btn.dataset.onboardIdx);
      const dev = state.fleetDiscovery?.devices?.[idx];
      if (!dev) return;
      const cleanId = (dev.hostname || `dev-${dev.ip.replaceAll('.', '-')}`).toLowerCase().replace(/[^a-z0-9_-]/g, '-').replace(/^-+/, 'n-').slice(0, 32);
      const id = window.prompt('输入新节点 ID（小写字母/数字/-）:', cleanId);
      if (!id) return;
      try {
        await upsertFleetNode(id.trim(), {
          schema: 'mek-node/v1',
          id: id.trim(),
          name: dev.hostname || id.trim(),
          hostname: dev.hostname || id.trim(),
          domain: `${id.trim()}.mek`,
          role: 'device',
          tier: 'edge-std',
          management: 'passive',
          touch: 'never',
          site: 'home-lan',
          arch: 'unknown',
          os: 'unknown',
          access: { ip: dev.ip, probe_mode: 'ping-only', allow_offline: true },
          notes: { summary: `通过 ${dev.source} 自动发现登记（MAC: ${dev.mac || 'unknown'}）` },
        });
        toast(`已将 ${id} 登记至 /srv/mek/fleet/nodes/`, 'pass');
        await ctx.reloadFleet?.();
      } catch (e) {
        toast(`登记失败: ${e.message}`, 'crit');
      }
    };
  });
}

// ---------------------------------------------------------------------------
// 2. Multi-Node Services Orchestrator (#/machines/services)
// ---------------------------------------------------------------------------
export function renderFleetServicesSub(root, ctx) {
  const ov = state.fleetOverview;
  const svcs = ov?.services || [];
  const wds = ov?.watchdog || [];

  const activeAlways = svcs.filter(s => s.spec?.lifecycle === 'always-on' && s.active).length;
  const totalAlways = svcs.filter(s => s.spec?.lifecycle === 'always-on').length;
  const activeOnDemand = svcs.filter(s => s.spec?.lifecycle === 'on-demand' && s.active).length;
  const totalOnDemand = svcs.filter(s => s.spec?.lifecycle === 'on-demand').length;

  const lifecycleTone = lc => lc === 'always-on' ? 'live' : lc === 'infra' ? 'indigo' : lc === 'deprecated' ? 'muted' : 'warn';

  const rows = svcs.map(item => {
    const s = item.spec || {};
    const isProtected = s.lifecycle === 'always-on' || s.allow_stop === false;
    const isKeeper = s.id === 'keeper';
    const isDeprecated = s.lifecycle === 'deprecated' || s.runtime === 'archived';
    const stateBadge = isDeprecated
      ? pill('已归档', 'muted')
      : item.active ? pill(item.state || 'active', 'live') : pill(item.state || 'inactive', isProtected ? 'crit' : 'muted');
    const urlLink = s.web_url
      ? `<a href="${esc(s.web_url)}" target="_blank" rel="noopener" class="num" style="font-size:11.5px">${esc(s.web_url)}</a>`
      : (s.ports?.length ? `<span class="num muted">:${s.ports.join(',')}</span>` : '<span class="muted">—</span>');
    const memTxt = item.memory_mb > 0 ? `${item.memory_mb.toFixed(0)} MiB` : (s.ram_limit_mb ? `≤${s.ram_limit_mb}M` : '—');
    const controls = isDeprecated ? '<span class="muted">—</span>' : `
      <button type="button" class="btn-outline btn-xs" data-svc-act="start" data-svc-id="${esc(s.id)}">启动</button>
      <button type="button" class="btn-outline btn-xs" data-svc-act="restart" data-svc-id="${esc(s.id)}">重启</button>
      ${isKeeper ? '' : `<button type="button" class="btn-outline btn-xs" data-svc-act="stop" data-svc-id="${esc(s.id)}" data-svc-protected="${isProtected ? '1' : '0'}">停止</button>`}
      <button type="button" class="btn-outline btn-xs" data-svc-logs="${esc(s.id)}">日志</button>
    `;
    return `<tr data-svc-lc="${esc(s.lifecycle || '')}">
      <td><strong>${esc(s.name || s.id)}</strong><div class="num muted" style="font-size:11px">${esc(s.id)} · ${esc(s.runtime || '')}</div></td>
      <td class="num">${esc(s.node_id || 'station')}</td>
      <td>${pill(s.lifecycle || 'other', lifecycleTone(s.lifecycle))}</td>
      <td>${stateBadge}</td>
      <td>${urlLink}</td>
      <td class="num">${esc(memTxt)}</td>
      <td style="white-space:nowrap">${controls}</td>
    </tr>`;
  }).join('');

  const wdPanel = wds.length ? panelHTML({
    title: '内置跨机自愈守护',
    badge: `<span class="num muted">取代独立 watchdog</span>`,
    span: 12,
    body: `<div class="table-scroll"><table class="data-table compact">
      <thead><tr><th>节点</th><th>设备 ID</th><th>任务名</th><th>状态</th><th>可达地址</th><th>最近巡检</th><th>错误/详情</th></tr></thead>
      <tbody>${wds.map(w => `<tr>
        <td class="num">${esc(w.node_id)}</td>
        <td class="num">${esc(w.device_id)}</td>
        <td class="num">${esc(w.task_name)}</td>
        <td>${w.healthy ? pill(w.status || 'healthy', 'live') : pill(w.status || 'stale', 'warn')}</td>
        <td class="num">${esc(w.active_ip || '—')}</td>
        <td class="num muted">${w.last_check_at ? fmtRelTime(w.last_check_at) : '—'}</td>
        <td class="muted">${esc(w.last_error || '正常')}</td>
      </tr>`).join('')}</tbody>
    </table></div>`,
  }) : '';

  const logBox = state.serviceLogViewer ? panelHTML({
    title: `服务日志 · ${state.serviceLogViewer.id}`,
    span: 12,
    actions: `<button type="button" class="btn-outline btn-xs" id="close-svc-logs">关闭日志</button>`,
    body: `<pre class="raw-pre" style="max-height:360px;overflow:auto">${esc(state.serviceLogViewer.logs || '(空)')}</pre>`,
  }) : '';

  root.innerHTML = `<div class="grid-12">
    ${panelHTML({
      title: '多节点服务编排',
      badge: `<span class="num muted">常驻 ${activeAlways}/${totalAlways} · 按需 ${activeOnDemand}/${totalOnDemand}</span>`,
      span: 12,
      actions: `
        <div class="seg-group" id="svc-filter-group">
          <button type="button" data-lc="all" aria-pressed="true">全部</button>
          <button type="button" data-lc="always-on">常驻</button>
          <button type="button" data-lc="on-demand">按需</button>
          <button type="button" data-lc="infra">基建</button>
        </div>
      `,
      body: svcs.length ? `<div class="table-scroll"><table class="data-table compact" id="fleet-svc-table">
        <thead><tr><th>服务</th><th>节点</th><th>分级</th><th>状态</th><th>入口/端口</th><th>内存</th><th>控制</th></tr></thead>
        <tbody>${rows}</tbody>
      </table></div>` : '<div class="empty-line">正在读取全网服务注册表…</div>',
    })}
    ${logBox}
    ${wdPanel}
  </div>`;

  root.querySelectorAll('#svc-filter-group button').forEach(btn => {
    btn.onclick = () => {
      const lc = btn.dataset.lc;
      root.querySelectorAll('#svc-filter-group button').forEach(b => b.setAttribute('aria-pressed', String(b === btn)));
      root.querySelectorAll('#fleet-svc-table tbody tr').forEach(tr => {
        tr.classList.toggle('hidden', lc !== 'all' && tr.dataset.svcLc !== lc);
      });
    };
  });
  root.querySelectorAll('[data-svc-act]').forEach(btn => {
    btn.onclick = async () => {
      const id = btn.dataset.svcId;
      const action = btn.dataset.svcAct;
      const isProt = btn.dataset.svcProtected === '1';
      let confirm = false;
      if (action === 'stop' && isProt) {
        if (!window.confirm(`服务 "${id}" 为核心常驻/受保护服务，确认要强制停止吗？`)) return;
        confirm = true;
      }
      btn.disabled = true;
      try {
        await controlFleetService(id, action, confirm);
        toast(`已对 ${id} 执行 ${action}`, 'pass');
        await ctx.reloadFleet?.();
      } catch (e) {
        toast(`操作失败: ${e.message}`, 'crit');
      } finally {
        btn.disabled = false;
      }
    };
  });
  root.querySelectorAll('[data-svc-logs]').forEach(btn => {
    btn.onclick = async () => {
      const id = btn.dataset.svcLogs;
      btn.disabled = true;
      try {
        const res = await fetchFleetServiceLogs(id, 100);
        state.serviceLogViewer = { id, logs: res.logs || '' };
        renderFleetServicesSub(root, ctx);
      } catch (e) {
        toast(`获取日志失败: ${e.message}`, 'crit');
      } finally {
        btn.disabled = false;
      }
    };
  });
  root.querySelector('#close-svc-logs')?.addEventListener('click', () => {
    state.serviceLogViewer = null;
    renderFleetServicesSub(root, ctx);
  });
}

// ---------------------------------------------------------------------------
// 3. Mek-Net Pin Controls & .mek Domain Sync (embedded inside #machines/net)
// ---------------------------------------------------------------------------
export function buildFleetNetControlsSection() {
  const domains = state.fleetOverview?.domains;
  if (!domains) return '';
  const records = domains.records || [];
  const plan = state.domainSyncPlan;

  const pinBar = `
    <div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin-bottom:12px">
      <span class="muted" style="font-size:12px">Mek-Net 链路主动控制：</span>
      <button type="button" class="btn-outline btn-xs" data-meknet-act="probe">立即探测四链路</button>
      <button type="button" class="btn-outline btn-xs" data-meknet-act="pin" data-meknet-link="fastp2p">锁定 FastP2P</button>
      <button type="button" class="btn-outline btn-xs" data-meknet-act="pin" data-meknet-link="tailscale">锁定 Tailscale</button>
      <button type="button" class="btn-outline btn-xs" data-meknet-act="pin" data-meknet-link="sakurafrp">锁定 SakuraFRP</button>
      <button type="button" class="btn-outline btn-xs" data-meknet-act="unpin">恢复自动选优</button>
    </div>
  `;

  const syncPreview = plan ? `<div style="margin-top:12px">
    <div class="diag-sub num">同步状态（${plan.applied ? '已全网生效' : '预演 Diff'}）</div>
    <div class="table-scroll"><table class="data-table compact">
      <thead><tr><th>同步目标</th><th>路径</th><th>状态</th><th>说明</th></tr></thead>
      <tbody>${(plan.targets || []).map(t => `<tr>
        <td class="num">${esc(t.id)}</td>
        <td class="num muted">${esc(t.path)}</td>
        <td>${t.error ? pill('错误', 'crit') : t.changed ? pill(t.status || '待更新', 'warn') : pill(t.status || '一致', 'live')}</td>
        <td class="muted">${esc(t.error || (t.changed ? '检测到差异' : '已是最新'))}</td>
      </tr>`).join('')}</tbody>
    </table></div>
  </div>` : '';

  return panelHTML({
    title: '.mek 全域语义域名与路由同步',
    iconName: 'signal',
    badge: `<span class="num muted">Hub IP: ${esc(domains.hub_ip || '—')} · ${records.length} 条记录</span>`,
    span: 12,
    actions: `
      <button type="button" class="btn-outline btn-xs" id="fleet-domain-diff">预演 Diff</button>
      <button type="button" class="btn-primary btn-xs" id="fleet-domain-apply">全网同步生效</button>
    `,
    body: `
      ${pinBar}
      <div class="table-scroll" style="max-height:320px">
        <table class="data-table compact">
          <thead><tr><th>域名 (FQDN)</th><th>目标</th><th>类型</th><th>端口</th><th>同步路由</th><th>备注</th></tr></thead>
          <tbody>${records.map(r => `<tr>
            <td class="num"><strong>${esc(r.fqdn)}</strong></td>
            <td class="num">${esc(r.target === '@hub' ? `${domains.hub_ip} (@hub)` : r.target)}</td>
            <td>${pill(r.kind || 'node', r.kind === 'service' ? 'indigo' : r.kind === 'dynamic' ? 'warn' : 'live')}</td>
            <td class="num muted">${r.port ? r.port : '—'}</td>
            <td>${r.sync_routers === false ? pill('仅本机', 'muted') : pill('双路由', 'live')}</td>
            <td class="muted">${esc(r.notes || '')}</td>
          </tr>`).join('')}</tbody>
        </table>
      </div>
      ${syncPreview}
    `,
  });
}

export function wireFleetNetControlsSection(root, ctx) {
  root.querySelectorAll('[data-meknet-act]').forEach(btn => {
    btn.onclick = async () => {
      const action = btn.dataset.meknetAct;
      const linkId = btn.dataset.meknetLink || '';
      btn.disabled = true;
      try {
        await controlMekNet(action, linkId);
        toast(`Mek-Net ${action}${linkId ? ' ' + linkId : ''} 执行完成`, 'pass');
        await ctx.reloadFleet?.();
      } catch (e) {
        toast(`Mek-Net 控制失败: ${e.message}`, 'crit');
      } finally {
        btn.disabled = false;
      }
    };
  });
  root.querySelector('#fleet-domain-diff')?.addEventListener('click', async ev => {
    const b = ev.currentTarget;
    b.disabled = true;
    try {
      state.domainSyncPlan = await syncFleetDomains(false);
      toast('已生成全网域名同步预演', 'pass');
      ctx.rerender?.();
    } catch (e) {
      toast(`预演失败: ${e.message}`, 'crit');
    } finally {
      b.disabled = false;
    }
  });
  root.querySelector('#fleet-domain-apply')?.addEventListener('click', async ev => {
    const b = ev.currentTarget;
    b.disabled = true;
    try {
      state.domainSyncPlan = await syncFleetDomains(true);
      toast('已将 .mek 域名同步至本机与双路由器', 'pass');
      ctx.rerender?.();
    } catch (e) {
      toast(`同步失败: ${e.message}`, 'crit');
    } finally {
      b.disabled = false;
    }
  });
}

// ---------------------------------------------------------------------------
// 4. Unified 3-Tier Public Storage Gateway (#/machines/storage)
// ---------------------------------------------------------------------------
export function renderFleetStorageSub(root, ctx) {
  const st = state.fleetOverview?.storage;
  const tiers = st?.tiers || [];
  const jobs = st?.backup_jobs || [];

  const tierCards = tiers.map(t => {
    const capTxt = t.total_gb > 0
      ? `${t.used_gb.toFixed(1)} / ${t.total_gb.toFixed(1)} GB（余 ${t.free_gb.toFixed(1)} GB）`
      : (t.error ? `离线/不可达: ${t.error}` : '等待采集');
    return panelHTML({
      title: `Tier ${t.tier} · ${t.name}`,
      badge: t.available ? pill(`${t.used_pct.toFixed(1)}%`, t.used_pct >= 90 ? 'crit' : t.used_pct >= 80 ? 'warn' : 'live') : pill('不可达', 'warn'),
      span: 4,
      body: `
        <div class="num" style="font-size:13px">${esc(capTxt)}</div>
        ${progressBar(t.used_pct, 80, 90)}
        <div class="num muted" style="font-size:11.5px;margin-top:8px">根目录：${esc(t.base_dir || t.mount_point || '—')}</div>
        <div class="muted" style="font-size:11.5px;margin-top:4px">${esc(t.purpose || '')}</div>
      `,
    });
  }).join('');

  const objs = state.storageObjects || [];
  const nsBrowser = panelHTML({
    title: '公共存储命名空间浏览器',
    badge: `<span class="num muted">keeper storage put/get --tier 0|1|2 --ns &lt;ns&gt;</span>`,
    span: 12,
    actions: `
      <select id="st-tier-sel" class="input-sm">
        <option value="0" ${state.storageTier === 0 ? 'selected' : ''}>Tier 0 · Hub SSD</option>
        <option value="1" ${state.storageTier === 1 ? 'selected' : ''}>Tier 1 · NAS (/mnt/nas/mek-archive)</option>
        <option value="2" ${state.storageTier === 2 ? 'selected' : ''}>Tier 2 · 百度网盘 (/MekInfra)</option>
      </select>
      <input id="st-ns-input" class="input-sm" value="${esc(state.storageNamespace || 'keeper')}" placeholder="命名空间 (如 keeper / routers)" />
      <button type="button" class="btn-outline btn-xs" id="st-list-btn">查询对象</button>
    `,
    body: objs.length ? `<div class="table-scroll"><table class="data-table compact">
      <thead><tr><th>对象名</th><th>路径</th><th>大小</th><th>SHA256</th></tr></thead>
      <tbody>${objs.map(o => `<tr>
        <td class="num"><strong>${esc(o.name)}</strong></td>
        <td class="num muted">${esc(o.path || '—')}</td>
        <td class="num">${o.size_bytes ? fmtBytes(o.size_bytes) : '—'}</td>
        <td class="num muted">${esc(o.sha256 ? o.sha256.slice(0, 16) + '…' : '—')}</td>
      </tr>`).join('')}</tbody>
    </table></div>` : `<div class="empty-line">选择层级与命名空间后点击「查询对象」（所有服务共用同一套安全前缀校验，严禁触碰 NAS/网盘个人目录）。</div>`,
  });

  const backupPanel = panelHTML({
    title: '自动化灾备与安全清理',
    span: 12,
    actions: `
      <button type="button" class="btn-outline btn-xs" id="st-hygiene-dry">扫描可清理空间</button>
      <button type="button" class="btn-outline btn-xs" id="st-hygiene-apply">安全清理悬空镜像</button>
    `,
    body: `<div class="table-scroll"><table class="data-table compact">
      <thead><tr><th>任务 ID</th><th>名称</th><th>周期</th><th>目标层</th><th>保留</th><th>操作</th></tr></thead>
      <tbody>${jobs.map(j => `<tr>
        <td class="num"><strong>${esc(j.id)}</strong></td>
        <td>${esc(j.name)}</td>
        <td class="num">${esc(j.schedule || '—')}</td>
        <td class="num muted">${esc((j.targets || []).join(', '))}</td>
        <td class="num">${j.retention_days || 30}d</td>
        <td><button type="button" class="btn-primary btn-xs" data-backup-job="${esc(j.id)}">立即备份</button></td>
      </tr>`).join('')}</tbody>
    </table></div>`,
  });

  root.innerHTML = `<div class="grid-12">${tierCards}${nsBrowser}${backupPanel}</div>`;

  root.querySelector('#st-list-btn')?.addEventListener('click', async ev => {
    const b = ev.currentTarget;
    state.storageTier = Number(root.querySelector('#st-tier-sel')?.value || 0);
    state.storageNamespace = String(root.querySelector('#st-ns-input')?.value || '').trim();
    b.disabled = true;
    try {
      const res = await fetchStorageList(state.storageTier, state.storageNamespace);
      state.storageObjects = res.objects || [];
      toast(`Tier ${state.storageTier} / ${state.storageNamespace} 共 ${state.storageObjects.length} 个对象`, 'pass');
      renderFleetStorageSub(root, ctx);
    } catch (e) {
      toast(`查询失败: ${e.message}`, 'crit');
    } finally {
      b.disabled = false;
    }
  });
  root.querySelectorAll('[data-backup-job]').forEach(btn => {
    btn.onclick = async () => {
      const jobId = btn.dataset.backupJob;
      btn.disabled = true;
      btn.textContent = '备份中…';
      try {
        const res = await runStorageBackup(jobId);
        toast(`备份 ${jobId} 完成（${res.ok ? '已校验' : '部分告警'}）`, res.ok ? 'pass' : 'warn');
        await ctx.reloadFleet?.();
      } catch (e) {
        toast(`备份失败: ${e.message}`, 'crit');
      } finally {
        btn.disabled = false;
        btn.textContent = '立即备份';
      }
    };
  });
  root.querySelector('#st-hygiene-dry')?.addEventListener('click', async () => {
    try {
      const res = await runStorageHygiene(true);
      toast(`发现 ${res.dangling_images || 0} 个悬空构建镜像（未删除任何命名镜像）`, 'pass');
    } catch (e) {
      toast(`扫描失败: ${e.message}`, 'crit');
    }
  });
  root.querySelector('#st-hygiene-apply')?.addEventListener('click', async () => {
    if (!window.confirm('执行安全清理：仅删除 Podman <none>:<none> 悬空构建层（保留全部命名镜像与交叉编译镜像），继续吗？')) return;
    try {
      const res = await runStorageHygiene(false);
      toast(`安全清理完成：${res.summary || 'OK'}`, 'pass');
      await ctx.reloadFleet?.();
    } catch (e) {
      toast(`清理失败: ${e.message}`, 'crit');
    }
  });
}

// ---------------------------------------------------------------------------
// 5. Dev Environments, Toolchains, Projects & MANIFEST.md (#/machines/env)
// ---------------------------------------------------------------------------
export function renderFleetEnvSub(root, ctx) {
  const ov = state.fleetOverview;
  const projects = ov?.projects?.projects || [];
  const toolchains = ov?.toolchains?.toolchains || [];
  const manifest = state.fleetManifest;
  const audit = state.fleetAudit || [];

  const projPanel = panelHTML({
    title: '跨设备项目路径地图',
    badge: `<span class="num muted">${projects.length} 个项目</span>`,
    span: 12,
    body: `<div class="table-scroll"><table class="data-table compact">
      <thead><tr><th>项目</th><th>类别</th><th>各节点源码路径</th><th>工具链</th><th>目标设备</th><th>存储命名空间</th></tr></thead>
      <tbody>${projects.map(p => `<tr>
        <td><strong>${esc(p.name || p.id)}</strong><div class="num muted" style="font-size:11px">${esc(p.id)}</div></td>
        <td>${pill(p.category || 'dev', 'indigo')}</td>
        <td class="num" style="font-size:11.5px">${Object.entries(p.paths || {}).map(([k, v]) => `<div><span class="muted">${esc(k)}:</span> ${esc(v)}</div>`).join('')}</td>
        <td class="num muted">${esc((p.toolchains || []).join(', ') || '—')}</td>
        <td class="num muted">${esc((p.target_nodes || []).join(', ') || '—')}</td>
        <td class="num">${esc(p.storage_namespace || '—')}</td>
      </tr>`).join('')}</tbody>
    </table></div>`,
  });

  const tcPanel = panelHTML({
    title: '跨架构编译工具链与运行时',
    badge: `<span class="num muted">keeper env use / run &lt;id&gt;</span>`,
    span: 12,
    body: `<div class="table-scroll"><table class="data-table compact">
      <thead><tr><th>ID</th><th>名称</th><th>目标架构</th><th>路径/镜像</th><th>快速命令</th></tr></thead>
      <tbody>${toolchains.map(tc => `<tr>
        <td class="num"><strong>${esc(tc.id)}</strong></td>
        <td>${esc(tc.name)}<div class="muted" style="font-size:11px">${esc(tc.notes || '')}</div></td>
        <td class="num">${esc(tc.target_arch || '—')}</td>
        <td class="num muted">${esc(tc.path || '—')}</td>
        <td><button type="button" class="btn-outline btn-xs" data-copy-env="${esc(tc.id)}">复制激活命令</button></td>
      </tr>`).join('')}</tbody>
    </table></div>`,
  });

  const manifestPanel = panelHTML({
    title: '全网环境规范总手册 (MANIFEST.md)',
    badge: `<span class="num muted">${esc(manifest?.path || '/srv/mek/MANIFEST.md')}</span>`,
    span: 12,
    collapsible: true,
    collapsed: false,
    actions: `
      <button type="button" class="btn-outline btn-xs" id="fleet-manifest-rerender">重新生成规范手册</button>
      <button type="button" class="btn-outline btn-xs" id="fleet-manifest-copy">复制 Markdown</button>
    `,
    body: `<pre class="raw-pre" style="max-height:420px;overflow:auto;white-space:pre-wrap">${esc(manifest?.markdown || '点击「重新生成规范手册」加载…')}</pre>`,
  });

  const auditPanel = panelHTML({
    title: '控制面操作审计日志',
    badge: `<span class="num muted">最近 ${audit.length} 条</span>`,
    span: 12,
    collapsible: true,
    collapsed: !state.debugL3,
    body: audit.length ? `<div class="table-scroll" style="max-height:280px"><table class="data-table compact">
      <thead><tr><th>时间</th><th>操作者</th><th>动作</th><th>目标</th><th>结果</th><th>详情</th></tr></thead>
      <tbody>${audit.map(a => `<tr>
        <td class="num muted">${a.ts ? fmtDateTime(a.ts) : '—'}</td>
        <td class="num">${esc(a.actor || '—')}</td>
        <td class="num">${esc(a.action || '—')}</td>
        <td class="num">${esc(a.target || '—')}</td>
        <td>${a.ok ? pill('OK', 'live') : pill('拒绝/失败', 'crit')}</td>
        <td class="muted">${esc(a.detail || '')}</td>
      </tr>`).join('')}</tbody>
    </table></div>` : '<div class="empty-line">暂无操作审计记录</div>',
  });

  root.innerHTML = `<div class="grid-12">${projPanel}${tcPanel}${manifestPanel}${auditPanel}${rawPanel('Fleet 原始快照', ov || {})}</div>`;

  root.querySelectorAll('[data-copy-env]').forEach(btn => {
    btn.onclick = () => {
      const id = btn.dataset.copyEnv;
      const cmd = `eval "$(keeper env use ${id})"`;
      navigator.clipboard?.writeText(cmd);
      toast(`已复制：${cmd}`, 'pass');
    };
  });
  root.querySelector('#fleet-manifest-rerender')?.addEventListener('click', async ev => {
    const b = ev.currentTarget;
    b.disabled = true;
    try {
      state.fleetManifest = await renderFleetManifest();
      toast('已重新生成 /srv/mek/MANIFEST.md 与 fleet-context.json', 'pass');
      renderFleetEnvSub(root, ctx);
    } catch (e) {
      toast(`生成失败: ${e.message}`, 'crit');
    } finally {
      b.disabled = false;
    }
  });
  root.querySelector('#fleet-manifest-copy')?.addEventListener('click', () => {
    navigator.clipboard?.writeText(state.fleetManifest?.markdown || '');
    toast('已复制 MANIFEST.md', 'pass');
  });
  if (!manifest) {
    fetchFleetManifest().then(m => {
      state.fleetManifest = m;
      if (state.route === 'machines' && state.subRoute === 'env') renderFleetEnvSub(root, ctx);
    }).catch(() => {});
  }
  if (!audit.length) {
    fetchFleetAudit(50).then(r => {
      state.fleetAudit = r.events || [];
      if (state.route === 'machines' && state.subRoute === 'env') renderFleetEnvSub(root, ctx);
    }).catch(() => {});
  }
}
