// Graphite Ledger · Custom SVG Room Thermal Cross-Section (05.3 热力学调试台 A区)

import { esc, fmtNumRaw } from '../util/format.js';

export function renderRoomThermalSVG(live = {}) {
  const tin = Number(live.indoor_temp ?? 0);
  const tout = Number(live.outdoor_temp ?? 0);
  const tset = Number(live.target_temp ?? 20);
  const dt = Number(live.delta_t ?? (tin - tout));
  const actW = Number(live.actual_power_w ?? 0);
  const predW = Number(live.predicted_steady_w ?? 0);
  const resW = Number(live.power_residual_w ?? (actW - predW));
  const chargePct = Math.max(0, Math.min(100, Number(live.thermal_charge_pct ?? 0)));
  const spike = Boolean(live.sensor_post_off_spike);
  const pcActive = Boolean(live.pc_active_now);
  const pcMin = Number(live.pc_continuous_min ?? 0);
  const powerOn = Boolean(live.power_on);

  // Map 10..30°C to thermometer column height (y: 162 bottom -> 52 top)
  const thermY = t => {
    const norm = Math.max(0, Math.min(1, (t - 10) / 20));
    return 162 - norm * 110;
  };
  const yIn = thermY(tin);
  const ySet = thermY(tset);
  const ySpikeLow = thermY(Math.max(10, tin - 6));

  // Wall thermal charge fill height (inside right wall & floor envelope)
  const wallH = 128;
  const chargeH = (chargePct / 100) * wallH;
  const chargeY = 176 - chargeH;

  // Heat-flow arrow stroke thickness proportional to power (1..4.5px)
  const actStroke = powerOn ? Math.max(1.2, Math.min(4.8, 1 + actW / 450)) : 1;
  const predStroke = Math.max(1.0, Math.min(4.0, 1 + predW / 500));

  const resSign = resW > 0 ? `+${Math.round(resW)}` : resW < 0 ? `−${Math.abs(Math.round(resW))}` : '0';
  const resCol = Math.abs(resW) > 180 ? 'var(--s-warn)' : 'var(--v-shadow)';

  return `
    <div class="room-svg-wrap">
      <svg viewBox="0 0 380 220" class="room-svg" role="img" aria-label="房间热力学剖面示意图">
        <title>室内 ${fmtNumRaw(tin, 1)}°C / 设定 ${fmtNumRaw(tset, 1)}°C / 室外 ${fmtNumRaw(tout, 1)}°C / 蓄热 ${fmtNumRaw(chargePct, 0)}%</title>
        <defs>
          <pattern id="wall-charge-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
            <line x1="0" y1="0" x2="0" y2="6" stroke="var(--t-indoor)" stroke-width="1.5" stroke-opacity="0.55" />
          </pattern>
          <pattern id="spike-band-hatch" width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(-45)">
            <line x1="0" y1="0" x2="0" y2="5" stroke="var(--s-warn)" stroke-width="1.2" stroke-opacity="0.6" />
          </pattern>
        </defs>

        <!-- Outdoor side (left of window) -->
        <rect x="8" y="28" width="76" height="162" fill="var(--bg-workspace)" stroke="var(--rule-1)" stroke-width="1" />
        <text x="16" y="44" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">OUTDOOR</text>
        <text x="16" y="64" fill="var(--t-outdoor)" font-family="var(--font-mono)" font-size="16" font-weight="500">${fmtNumRaw(tout, 1)}°C</text>
        <text x="16" y="79" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9">${esc(live.outdoor_source || 'ac_sensor')}</text>

        <!-- ΔT Double Arrow across window -->
        <line x1="50" y1="114" x2="124" y2="114" stroke="var(--fg-2)" stroke-width="1" stroke-dasharray="2 2" />
        <polygon points="50,114 56,111 56,117" fill="var(--fg-2)" />
        <polygon points="124,114 118,111 118,117" fill="var(--fg-2)" />
        <rect x="64" y="102" width="48" height="14" fill="var(--bg-panel)" stroke="var(--rule-2)" stroke-width="1" />
        <text x="88" y="112" text-anchor="middle" fill="var(--fg-1)" font-family="var(--font-mono)" font-size="9.5">ΔT ${fmtNumRaw(dt, 1)}</text>

        <!-- Room Envelope & Window -->
        <rect x="92" y="28" width="276" height="162" fill="var(--bg-panel)" stroke="var(--rule-3)" stroke-width="1.5" />
        <!-- Window frame on left wall -->
        <rect x="88" y="74" width="8" height="68" fill="var(--t-outdoor)" fill-opacity="0.22" stroke="var(--t-outdoor)" stroke-width="1" />
        <!-- Right thermal mass wall (shows thermal_charge_pct hatch fill) -->
        <rect x="352" y="48" width="16" height="${wallH}" fill="var(--bg-raised)" stroke="var(--rule-2)" stroke-width="1" />
        <rect x="353" y="${chargeY.toFixed(1)}" width="14" height="${Math.max(0, chargeH).toFixed(1)}" fill="url(#wall-charge-hatch)" />
        <text x="360" y="42" text-anchor="middle" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="8.5">蓄热</text>
        <text x="360" y="187" text-anchor="middle" fill="var(--t-indoor)" font-family="var(--font-mono)" font-size="9">${fmtNumRaw(chargePct, 0)}%</text>

        <!-- Indoor Unit (top center-right) -->
        <rect x="228" y="38" width="96" height="22" rx="2" fill="var(--bg-raised)" stroke="${powerOn ? 'var(--v-live)' : 'var(--rule-2)'}" stroke-width="1.25" />
        <circle cx="238" cy="49" r="3" fill="${powerOn ? 'var(--v-live)' : 'var(--s-muted)'}" />
        <text x="247" y="52" fill="var(--fg-1)" font-family="var(--font-mono)" font-size="9.5">${powerOn ? esc(live.mode_name || '制热') : '待机/关'}</text>

        <!-- Heat flow arrows: Actual (solid) vs Predicted (dashed) -->
        <line x1="256" y1="62" x2="218" y2="108" stroke="${powerOn ? 'var(--load-ac)' : 'var(--s-muted)'}" stroke-width="${actStroke.toFixed(1)}" />
        <polygon points="215,112 223,108 218,102" fill="${powerOn ? 'var(--load-ac)' : 'var(--s-muted)'}" />
        <line x1="286" y1="62" x2="248" y2="108" stroke="var(--v-shadow)" stroke-width="${predStroke.toFixed(1)}" stroke-dasharray="4 3" />
        <polygon points="245,112 253,108 248,102" fill="var(--v-shadow)" />

        <!-- Power & Residual Callout -->
        <text x="276" y="84" fill="var(--fg-1)" font-family="var(--font-mono)" font-size="10">实 ${Math.round(actW)}W</text>
        <text x="276" y="97" fill="var(--v-shadow)" font-family="var(--font-mono)" font-size="10">预 ${Math.round(predW)}W</text>
        <text x="276" y="111" fill="${resCol}" font-family="var(--font-mono)" font-size="10" font-weight="500">ΔP ${resSign}W</text>

        <!-- Indoor Thermometer Column (10..30°C) -->
        <rect x="138" y="52" width="12" height="110" fill="var(--bg-raised)" stroke="var(--rule-2)" stroke-width="1" />
        <rect x="140" y="${yIn.toFixed(1)}" width="8" height="${Math.max(2, 162 - yIn).toFixed(1)}" fill="var(--t-indoor)" />
        ${spike ? `<rect x="139" y="${yIn.toFixed(1)}" width="10" height="${Math.max(4, ySpikeLow - yIn).toFixed(1)}" fill="url(#spike-band-hatch)" stroke="var(--s-warn)" stroke-width="1" />` : ''}
        <!-- Setpoint dashed line across thermometer -->
        <line x1="128" y1="${ySet.toFixed(1)}" x2="178" y2="${ySet.toFixed(1)}" stroke="var(--t-target)" stroke-width="1.2" stroke-dasharray="3 2" />
        <text x="156" y="${(ySet - 3).toFixed(1)}" fill="var(--t-target)" font-family="var(--font-mono)" font-size="9">设 ${fmtNumRaw(tset, 1)}°</text>
        <text x="156" y="${Math.min(160, yIn + 10).toFixed(1)}" fill="var(--t-indoor)" font-family="var(--font-mono)" font-size="11" font-weight="500">${fmtNumRaw(tin, 1)}°C</text>

        ${spike ? `
          <rect x="102" y="166" width="144" height="17" fill="var(--bg-raised)" stroke="var(--s-warn)" stroke-width="1" />
          <text x="108" y="178" fill="var(--s-warn)" font-family="var(--font-mono)" font-size="9">▲ 盘管余热 · 读数虚高 5–7°C</text>
        ` : ''}

        <!-- Desk & PC Monitor Occupancy Indicator (bottom right) -->
        <rect x="260" y="138" width="44" height="28" rx="1.5" fill="var(--bg-raised)" stroke="${pcActive ? 'var(--dev-win)' : 'var(--rule-2)'}" stroke-width="1.25" />
        <line x1="276" y1="166" x2="288" y2="166" stroke="var(--rule-3)" stroke-width="2" />
        <line x1="282" y1="166" x2="282" y2="174" stroke="var(--rule-3)" stroke-width="1.5" />
        <line x1="270" y1="174" x2="294" y2="174" stroke="var(--rule-3)" stroke-width="1.5" />
        <circle cx="282" cy="152" r="4" fill="${pcActive ? 'var(--v-live)' : 'var(--s-muted)'}" />
        <text x="310" y="150" fill="${pcActive ? 'var(--fg-1)' : 'var(--fg-3)'}" font-family="var(--font-mono)" font-size="9.5">${pcActive ? 'PC 在位' : 'PC 离席'}</text>
        <text x="310" y="163" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9">${pcMin}m 连续</text>

        <!-- Floor baseline -->
        <line x1="8" y1="190" x2="368" y2="190" stroke="var(--rule-3)" stroke-width="1" />
        <text x="12" y="207" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">工况: ${esc(live.operating_regime_label || '—')}</text>
        <text x="368" y="207" text-anchor="end" fill="var(--fg-3)" font-family="var(--font-mono)" font-size="9.5">本轮 ${fmtNumRaw(live.current_run_hours ?? 0, 2)}h · ${fmtNumRaw(live.current_run_kwh ?? 0, 2)} kWh</text>
      </svg>
    </div>
  `;
}
