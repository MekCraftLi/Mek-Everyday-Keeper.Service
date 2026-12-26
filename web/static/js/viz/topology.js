// Graphite Ledger · Custom SVG Mek-Net 4-Pipe Topology Diagram (04 机器 · Mek-Net)

import { esc, fmtNumRaw } from '../util/format.js';

const LINK_VARS = ['var(--link-1)', 'var(--link-2)', 'var(--link-3)', 'var(--link-4)'];

export function renderMekNetTopology(overview = {}) {
  const links = overview.links || [];
  const activeId = overview.active_default_link || '';
  const meta = overview.meta || {};
  const ipv6 = overview.ipv6_route || {};

  const W = 580, H = 232;
  const leftX = 112, rightX = 468;
  const count = Math.max(1, links.length);
  const topY = 44, bottomY = 186;
  const stepY = count > 1 ? (bottomY - topY) / (count - 1) : 0;

  const pipes = links.map((l, idx) => {
    const y = topY + idx * stepY;
    const live = l.live || {};
    const up = Boolean(live.up);
    const isDefault = l.id === activeId;
    const col = LINK_VARS[idx % LINK_VARS.length];
    const bps = Number(live.rx_bps || 0) + Number(live.tx_bps || 0);
    const mbps = bps / 1e6;
    const strokeW = isDefault ? Math.max(2.5, Math.min(5.5, 2.5 + mbps / 25)) : Math.max(1.2, Math.min(3.5, 1.4 + mbps / 35));
    const dash = !up ? '2 4' : isDefault ? '' : '6 4';
    const rtt = live.icmp_rtt_ms ?? live.tcp_rtt_ms;
    const rttTxt = rtt != null ? `${fmtNumRaw(rtt, 1)}ms` : '—';
    const lossTxt = live.loss_pct != null ? `${fmtNumRaw(live.loss_pct, 1)}%` : '';
    const midX = (leftX + rightX) / 2;

    return `
      <g class="topo-pipe" data-link-id="${esc(l.id)}">
        <line x1="${leftX}" y1="${y.toFixed(1)}" x2="${rightX}" y2="${y.toFixed(1)}"
              stroke="${up ? col : 'var(--s-muted)'}"
              stroke-width="${strokeW.toFixed(1)}"
              stroke-opacity="${up ? (isDefault ? 0.95 : 0.6) : 0.35}"
              ${dash ? `stroke-dasharray="${dash}"` : ''} />
        ${up && isDefault && !matchMedia('(prefers-reduced-motion: reduce)').matches ? `
          <circle r="3" cy="${y.toFixed(1)}" fill="var(--v-live)" class="topo-flow-dot">
            <animate attributeName="cx" from="${leftX}" to="${rightX}" dur="2.4s" repeatCount="indefinite" />
          </circle>
        ` : ''}
        <rect x="${midX - 96}" y="${(y - 11).toFixed(1)}" width="192" height="22" rx="8"
              fill="var(--bg-panel)" stroke="${isDefault ? col : 'var(--rule-2)'}" stroke-width="${isDefault ? 1.25 : 1}" />
        <text x="${midX - 88}" y="${(y + 3.5).toFixed(1)}" fill="${up ? 'var(--fg-1)' : 'var(--fg-3)'}" font-family="var(--font-mono)" font-size="10">
          ${up ? '●' : '◌'} ${esc(l.short_name || l.id)}${isDefault ? ' ★' : ''}
        </text>
        <text x="${midX + 88}" y="${(y + 3.5).toFixed(1)}" text-anchor="end" fill="${up ? 'var(--fg-2)' : 'var(--fg-4)'}" font-family="var(--font-mono)" font-size="10">
          ${rttTxt}${lossTxt && Number(live.loss_pct) > 0 ? ` · ${lossTxt}` : ''}
        </text>
      </g>
    `;
  }).join('');

  return `
    <div class="topo-svg-wrap">
      <svg viewBox="0 0 ${W} ${H}" class="topo-svg" role="img" aria-label="Mek-Net 四链路并行拓扑示意图">
        <title>Mek-Station ⇄ Mek-Host 四链路拓扑</title>
        <!-- Corner meta -->
        <text x="12" y="18" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">IPv6 IFACE: ${esc(ipv6.iface || meta.ipv6_iface || '—')} · TABLE ${esc(ipv6.table || meta.ipv6_table || '—')}</text>
        <text x="${W - 12}" y="18" text-anchor="end" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">DEFAULT: ${esc(activeId || '—').toUpperCase()}</text>

        <!-- Pipes -->
        ${pipes}

        <!-- Left Node: Mek-Station -->
        <rect x="12" y="34" width="100" height="164" rx="14" fill="var(--bg-raised)" stroke="var(--dev-server)" stroke-width="1.5" />
        <text x="62" y="96" text-anchor="middle" fill="var(--fg-1)" font-family="var(--font-display)" font-size="13" font-weight="600">${esc(meta.station_host || 'Mek-Station')}</text>
        <text x="62" y="114" text-anchor="middle" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">Linux 服务端</text>
        <text x="62" y="130" text-anchor="middle" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9">${esc(meta.station_user || 'mekli')}</text>

        <!-- Right Node: Mek-Host -->
        <rect x="468" y="34" width="100" height="164" rx="14" fill="var(--bg-raised)" stroke="var(--dev-win)" stroke-width="1.5" />
        <text x="518" y="96" text-anchor="middle" fill="var(--fg-1)" font-family="var(--font-display)" font-size="13" font-weight="600">${esc(meta.peer_host || 'Mek-Host')}</text>
        <text x="518" y="114" text-anchor="middle" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">Windows 主机</text>
        <text x="518" y="130" text-anchor="middle" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9">SSH:${esc(meta.ssh_port || 22)}</text>

        <!-- Legend footer -->
        <text x="12" y="218" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">实线 ★ = 当前默认承载 · 虚线 = 热备链路 · 线宽随吞吐变化</text>
      </svg>
    </div>
  `;
}
