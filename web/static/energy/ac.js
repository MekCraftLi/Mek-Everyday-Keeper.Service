(() => {
  "use strict";

  const state = {
    range: "7d",
    attrFilter: "nonnull",
    data: null,
    charts: {},
    view: {},
  };

  const $ = (id) => document.getElementById(id);

  function esc(str) {
    return String(str ?? "")
      .replaceAll("&", "&amp;")
      .replaceAll("<", "&lt;")
      .replaceAll(">", "&gt;")
      .replaceAll('"', "&quot;")
      .replaceAll("'", "&#39;");
  }

  function fmtNum(v, digits = 2) {
    if (v === null || v === undefined || Number.isNaN(Number(v))) return "--";
    return Number(v).toFixed(digits);
  }

  function fmtShortTime(iso) {
    if (!iso) return "--";
    return iso.slice(5, 16).replace("T", " ");
  }

  let toastTimer = null;
  function showToast(msg, kind = "ok") {
    const el = $("toast");
    el.textContent = msg;
    el.className = `toast ${kind}`;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.add("hidden"), 4200);
  }

  function rewriteApiUrl(url) {
    return url.startsWith("/api/") ? "/api/v1/energy/" + url.slice(5) : url;
  }

  function authHeaders() {
    const qTok = new URLSearchParams(window.location.search).get("token");
    if (qTok) localStorage.setItem("keeper_token", qTok);
    const tok = localStorage.getItem("keeper_token") || "";
    return tok ? { Authorization: "Bearer " + tok } : {};
  }

  async function apiFetch(url, options = {}) {
    const resp = await fetch(rewriteApiUrl(url), {
      headers: { "Content-Type": "application/json", ...authHeaders(), ...(options.headers || {}) },
      ...options,
    });
    const body = await resp.json().catch(() => ({}));
    return { status: resp.status, ok: resp.ok, body };
  }

  document.addEventListener("click", async (ev) => {
    const link = ev.target.closest('a[href*="/export.csv"]');
    if (!link) return;
    ev.preventDefault();
    const apiPath = rewriteApiUrl(link.getAttribute("href") || "");
    const resp = await fetch(apiPath, { headers: authHeaders() });
    if (!resp.ok) {
      showToast("导出失败 HTTP " + resp.status, "err");
      return;
    }
    const blobUrl = URL.createObjectURL(await resp.blob());
    const a = document.createElement("a");
    a.href = blobUrl;
    a.download = "midea-ac-samples.csv";
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(blobUrl), 1000);
  });

  function polarToXY(cx, cy, r, deg) {
    const rad = ((deg - 90) * Math.PI) / 180;
    return { x: cx + r * Math.cos(rad), y: cy + r * Math.sin(rad) };
  }

  function describeArc(cx, cy, r, startDeg, endDeg) {
    const s = polarToXY(cx, cy, r, startDeg);
    const e = polarToXY(cx, cy, r, endDeg);
    const largeArc = Math.abs(endDeg - startDeg) > 180 ? 1 : 0;
    const sweep = endDeg >= startDeg ? 1 : 0;
    return `M ${s.x.toFixed(2)} ${s.y.toFixed(2)} A ${r} ${r} 0 ${largeArc} ${sweep} ${e.x.toFixed(2)} ${e.y.toFixed(2)}`;
  }

  const MODE_LABELS = {
    0: "关闭 (0)",
    1: "自动 (1)",
    2: "制冷 (2)",
    3: "抽湿 (3)",
    4: "制热 (4)",
    5: "送风 (5)",
  };

  // 21 hardware boolean switches rendered as LED switchboard tiles
  const SWITCH_DEFS = [
    ["power", "电源开关", false],
    ["aux_heating", "电辅热", true],
    ["eco_mode", "ECO 节能", false],
    ["boost_mode", "强劲模式", false],
    ["sleep_mode", "睡眠模式", false],
    ["comfort_mode", "舒适省电", false],
    ["power_saving", "省电模式", false],
    ["swing_vertical", "上下扫风", false],
    ["swing_horizontal", "左右扫风", false],
    ["indirect_wind", "防直吹", false],
    ["breezeless", "无风感", false],
    ["natural_wind", "自然风", false],
    ["dry", "干燥防霉", false],
    ["frost_protect", "防冻保护", false],
    ["self_clean", "自清洁", false],
    ["out_silent", "外机静音", false],
    ["smart_eye", "智慧眼", false],
    ["follow_me", "随身感温", false],
    ["screen_display", "面板屏显", false],
    ["prompt_tone", "蜂鸣提示", false],
    ["fresh_air_power", "新风系统", false],
    ["full_dust", "滤网积尘", true],
  ];

  const ATTR_GROUPS = [
    {
      title: "核心运行与温控",
      keys: [
        ["power", "电源开关"],
        ["mode", "运行模式"],
        ["target_temperature", "设定温度 (°C)"],
        ["indoor_temperature", "室内温度 (°C)"],
        ["outdoor_temperature", "室外温度 (°C)"],
        ["fan_speed", "风速 (%)"],
        ["pmv", "PMV 舒适度指数"],
        ["error_code", "故障代码"],
        ["temp_fahrenheit", "华氏度显示"],
        ["min_temperature", "最低可设温度"],
        ["max_temperature", "最高可设温度"],
      ],
    },
    {
      title: "模式与舒适开关",
      keys: [
        ["eco_mode", "ECO 节能模式"],
        ["aux_heating", "电辅热"],
        ["boost_mode", "强劲模式"],
        ["sleep_mode", "睡眠模式"],
        ["comfort_mode", "舒适省电"],
        ["power_saving", "省电模式"],
        ["dry", "干燥防霉"],
        ["frost_protect", "防冻保护"],
        ["natural_wind", "自然风"],
        ["indirect_wind", "防直吹"],
        ["breezeless", "无风感"],
        ["swing_vertical", "上下扫风"],
        ["swing_horizontal", "左右扫风"],
        ["smart_eye", "智慧眼"],
        ["follow_me", "随身感温"],
        ["screen_display", "屏显开关"],
        ["screen_display_alternate", "屏显状态(备用)"],
        ["prompt_tone", "蜂鸣提示音"],
        ["full_dust", "滤网积尘提醒"],
        ["out_silent", "外机静音"],
        ["self_clean", "自清洁"],
      ],
    },
    {
      title: "能耗与运行时长",
      keys: [
        ["realtime_power", "实时功率 (W)"],
        ["total_energy_consumption", "累计总用电量 (度)"],
        ["total_operating_consumption", "累计运行耗电 (度)"],
        ["current_energy_consumption", "本次运行耗电 (度)"],
        ["electrify_time", "通电时长"],
        ["total_operating_time", "累计运行时长"],
        ["current_operating_time", "本次运行时长"],
      ],
    },
    {
      title: "新风与底层压缩机传感器",
      keys: [
        ["fresh_air_power", "新风开关"],
        ["fresh_air_fan_speed", "新风风速"],
        ["fresh_air_mode", "新风模式"],
        ["fresh_air_1", "新风参数 1"],
        ["fresh_air_2", "新风参数 2"],
        ["compressor_frequency", "压缩机频率 (Hz)"],
        ["target_compressor_frequency", "目标压缩机频率 (Hz)"],
        ["compressor_current", "压缩机电流 (A)"],
        ["compressor_voltage", "压缩机电压 (V)"],
        ["compressor_power", "压缩机功率 (W)"],
        ["indoor_ambient_temperature", "内机环境温度 (°C)"],
        ["indoor_coil_temperature", "内机盘管温度 (°C)"],
        ["outdoor_coil_temperature", "外机盘管温度 (°C)"],
        ["outdoor_ambient_temperature", "外机环境温度 (°C)"],
        ["discharge_pipe_temperature", "排气温度 (°C)"],
        ["indoor_fan_speed", "内风机转速"],
        ["target_indoor_fan_speed", "目标内风机转速"],
        ["outdoor_fan_speed", "外风机转速"],
        ["water_pump_running", "水泵运行"],
      ],
    },
  ];

  async function loadDetail() {
    const { ok, body } = await apiFetch(`/api/ac/detail?range=${encodeURIComponent(state.range)}`);
    if (!ok) {
      showToast("加载空调详情失败", "err");
      return;
    }
    state.data = body;
    renderAll();
  }

  function renderAll() {
    const d = state.data;
    if (!d) return;
    renderHeader(d);
    renderHeroThermostat(d);
    renderPowerGaugeCard(d);
    renderEnvironmentCard(d);
    renderPowerChart(d);
    renderTempChart(d);
    renderSwitchboard(d);
    renderDeviceMeta(d);
    renderAttributes(d);
    renderTable(d);
    $("lastRefreshText").textContent = `数据更新于：${fmtShortTime(d.server_time)}`;
  }

  function renderHeader(d) {
    const cfg = d.ac_config_status || {};
    const ac = d.ac_stats || {};
    const acIntervalSec = d.sampling?.ac_interval_seconds ?? 30;

    $("acPageTitle").textContent = `${ac.device_name || cfg.name || "美的空调"} · 气候遥测`;
    $("acPageInterval").textContent = `每 ${acIntervalSec} 秒实时采样`;
    $("acPageUpdated").textContent = ac.last_ok_at ? `最近成功：${fmtShortTime(ac.last_ok_at)}` : "尚未采到数据";

    const pill = $("acPageStatus");
    const banner = $("acBanner");

    if (!cfg.configured) {
      pill.className = "pill pill-warn";
      pill.innerHTML = '<span class="pill-dot"></span>未配置';
      banner.className = "banner banner-warn";
      banner.innerHTML = `<div class="banner-title">尚未配置空调局域网直连</div><div class="banner-body">${esc(cfg.message || "")}</div>`;
      return;
    }

    if (ac.last_attempt_ok === false) {
      const isOff = ac.last_error_type === "host_offline";
      pill.className = isOff ? "pill pill-warn" : "pill pill-err";
      pill.innerHTML = `<span class="pill-dot"></span>${isOff ? "客户端离线" : "采样异常"}`;
      banner.className = isOff ? "banner banner-warn" : "banner banner-err";
      banner.innerHTML = `
        <div class="banner-title">${isOff ? "客户端跳板机离线，当前展示上次有效遥测" : "最近一次空调采样失败"}</div>
        <div class="banner-body">时间：${esc(fmtShortTime(ac.last_attempt_at))} · 详情：${esc(ac.last_error_message || "")}</div>
      `;
    } else {
      banner.className = "banner hidden";
      banner.innerHTML = "";
      if (ac.power_on === true) {
        pill.className = "pill pill-ok";
        pill.innerHTML = `<span class="pill-dot pulse"></span>开机 · ${esc(ac.mode_name || "运行中")}`;
      } else if (ac.power_on === false) {
        pill.className = "pill pill-muted";
        pill.innerHTML = '<span class="pill-dot"></span>已关机';
      } else {
        pill.className = "pill pill-muted";
        pill.innerHTML = '<span class="pill-dot"></span>待采样';
      }
    }
  }

  /* ---------------- Card A: Big Flagship Thermostat Dial ---------------- */
  function renderHeroThermostat(d) {
    const ac = d.ac_stats || {};
    const card = $("acHeroThermoCard");
    const isOn = ac.power_on === true;
    const isHeat = isOn && ac.mode === 4;
    const isCool = isOn && ac.mode === 2;

    card.classList.remove("mode-cool", "mode-off");
    if (!isOn) card.classList.add("mode-off");
    else if (isCool) card.classList.add("mode-cool");

    const accent = !isOn ? "#64748b" : isHeat ? "#f59e0b" : isCool ? "#38bdf8" : "#34d399";
    const glow = !isOn ? "rgba(100,116,139,0.18)" : isHeat ? "rgba(245,158,11,0.5)" : isCool ? "rgba(56,189,248,0.5)" : "rgba(52,211,153,0.45)";

    const modePill = $("acModePill");
    if (isOn) {
      modePill.className = isHeat ? "pill pill-warn" : isCool ? "pill pill-cyan" : "pill pill-ok";
      modePill.textContent = `${isHeat ? "🔥 " : isCool ? "❄️ " : ""}${ac.mode_name || "运行中"}`;
    } else {
      modePill.className = "pill pill-muted";
      modePill.textContent = ac.power_on === false ? "关机待机" : "等待数据";
    }

    const svg = $("bigThermoSvg");
    const cx = 110, cy = 110, r = 86;
    const startDeg = -135, endDeg = 135;
    const minT = 16, maxT = 30;
    const tempToDeg = (t) => startDeg + Math.max(0, Math.min(1, (t - minT) / (maxT - minT))) * (endDeg - startDeg);

    const targetT = ac.target_temp;
    const indoorT = ac.indoor_temp;
    const targetDeg = targetT != null ? tempToDeg(targetT) : startDeg;
    const indoorDeg = indoorT != null ? tempToDeg(indoorT) : null;

    let ticks = "";
    for (let i = 0; i <= 28; i++) {
      const deg = startDeg + (i / 28) * (endDeg - startDeg);
      const major = i % 4 === 0;
      const p1 = polarToXY(cx, cy, r - (major ? 14 : 9), deg);
      const p2 = polarToXY(cx, cy, r - 4, deg);
      ticks += `<line x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}" stroke="${major ? "rgba(148,163,184,0.4)" : "rgba(148,163,184,0.14)"}" stroke-width="${major ? 1.5 : 1}" />`;
    }

    const activeArc =
      isOn && targetT != null
        ? `<path d="${describeArc(cx, cy, r, startDeg, Math.max(startDeg + 2, targetDeg))}" fill="none" stroke="${accent}" stroke-width="10" stroke-linecap="round" style="filter: drop-shadow(0 0 8px ${glow});" />`
        : "";

    let indoorMarker = "";
    if (indoorDeg != null) {
      const ip = polarToXY(cx, cy, r, indoorDeg);
      indoorMarker = `<circle cx="${ip.x.toFixed(1)}" cy="${ip.y.toFixed(1)}" r="6" fill="#ffffff" stroke="#38bdf8" stroke-width="3" />`;
    }

    const diffStr =
      indoorT != null && targetT != null
        ? `较设定 ${indoorT - targetT >= 0 ? "+" : ""}${fmtNum(indoorT - targetT, 1)}°C`
        : "";

    svg.innerHTML = `
      <circle cx="${cx}" cy="${cy}" r="${r - 18}" fill="rgba(6,9,15,0.68)" stroke="rgba(148,163,184,0.14)" stroke-width="1" />
      <path d="${describeArc(cx, cy, r, startDeg, endDeg)}" fill="none" stroke="rgba(148,163,184,0.13)" stroke-width="10" stroke-linecap="round" />
      ${ticks}
      ${activeArc}
      ${indoorMarker}
      <text x="${cx}" y="${cy - 28}" fill="#94a3b8" font-size="11" font-weight="500" text-anchor="middle">设定温度</text>
      <text x="${cx}" y="${cy + 12}" fill="#f8fafc" font-size="42" font-weight="700" text-anchor="middle" class="tabular">${targetT != null ? fmtNum(targetT, 1) + "°" : "--"}</text>
      <text x="${cx}" y="${cy + 34}" fill="#38bdf8" font-size="12" font-weight="600" text-anchor="middle">室内 ${indoorT != null ? fmtNum(indoorT, 1) + "°C" : "--"}</text>
      <text x="${cx}" y="${cy + 51}" fill="#64748b" font-size="10.5" text-anchor="middle">${esc(diffStr)}</text>
      <text x="${cx - 64}" y="${cy + 84}" fill="#64748b" font-size="10" text-anchor="middle">16°</text>
      <text x="${cx + 64}" y="${cy + 84}" fill="#64748b" font-size="10" text-anchor="middle">30°</text>
    `;

    $("specOutdoor").textContent = ac.outdoor_temp != null ? `${fmtNum(ac.outdoor_temp, 1)}°C` : "--";
    $("specIndoor").textContent = ac.indoor_temp != null ? `${fmtNum(ac.indoor_temp, 1)}°C` : "--";
    if (ac.indoor_temp != null && ac.outdoor_temp != null) {
      $("specDelta").textContent = `内外温差 Δ ${fmtNum(Math.abs(ac.indoor_temp - ac.outdoor_temp), 1)}°C`;
    } else {
      $("specDelta").textContent = "温差 --";
    }
  }

  /* ---------------- Card B: Real-time Wattage Gauge ---------------- */
  function renderPowerGaugeCard(d) {
    const ac = d.ac_stats || {};
    const w = ac.realtime_power_w != null ? Number(ac.realtime_power_w) : null;

    const pill = $("acPowerZonePill");
    if (w == null) {
      pill.className = "pill pill-muted";
      pill.textContent = "待采样";
    } else if (w < 30) {
      pill.className = "pill pill-muted";
      pill.textContent = "待机";
    } else if (w <= 500) {
      pill.className = "pill pill-ok";
      pill.textContent = "低频节能";
    } else if (w <= 1200) {
      pill.className = "pill pill-warn";
      pill.textContent = "中载运行";
    } else {
      pill.className = "pill pill-err";
      pill.textContent = "高载 / 辅热";
    }

    const svg = $("acPowerGaugeSvg");
    const cx = 120, cy = 114, r = 84;
    const startDeg = -110, endDeg = 110;
    const maxW = Math.max(2000, w ? Math.ceil((w * 1.25) / 200) * 200 : 2000);
    const wToDeg = (v) => startDeg + Math.max(0, Math.min(1, v / maxW)) * (endDeg - startDeg);
    const curDeg = w != null ? wToDeg(w) : startDeg;

    let ticks = "";
    for (let i = 0; i <= 20; i++) {
      const deg = startDeg + (i / 20) * (endDeg - startDeg);
      const major = i % 5 === 0;
      const p1 = polarToXY(cx, cy, r + (major ? 10 : 7), deg);
      const p2 = polarToXY(cx, cy, r + 14, deg);
      ticks += `<line x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}" stroke="${major ? "rgba(148,163,184,0.4)" : "rgba(148,163,184,0.16)"}" stroke-width="${major ? 1.5 : 1}" />`;
    }

    const activeArc =
      w != null && w > 0
        ? `<path d="${describeArc(cx, cy, r, startDeg, Math.max(startDeg + 1, curDeg))}" fill="none" stroke="url(#acPwrGrad)" stroke-width="11" stroke-linecap="round" style="filter: drop-shadow(0 0 6px rgba(167,139,250,0.5));" />`
        : "";
    const tip = polarToXY(cx, cy, r, curDeg);
    const tipDot = w != null ? `<circle cx="${tip.x.toFixed(1)}" cy="${tip.y.toFixed(1)}" r="5.5" fill="#fff" stroke="#a78bfa" stroke-width="3" />` : "";

    svg.innerHTML = `
      <defs>
        <linearGradient id="acPwrGrad" x1="0%" y1="100%" x2="100%" y2="0%">
          <stop offset="0%" stop-color="#34d399" />
          <stop offset="45%" stop-color="#a78bfa" />
          <stop offset="80%" stop-color="#f59e0b" />
          <stop offset="100%" stop-color="#fb7185" />
        </linearGradient>
      </defs>
      ${ticks}
      <path d="${describeArc(cx, cy, r, startDeg, endDeg)}" fill="none" stroke="rgba(148,163,184,0.13)" stroke-width="11" stroke-linecap="round" />
      ${activeArc}
      ${tipDot}
      <text x="${cx}" y="${cy - 8}" fill="#e9d5ff" font-size="33" font-weight="700" text-anchor="middle" class="tabular">${w != null ? fmtNum(w, 0) : "--"}</text>
      <text x="${cx}" y="${cy + 14}" fill="#94a3b8" font-size="12" text-anchor="middle">W${w != null ? " · " + fmtNum(w / 1000, 3) + " kW" : ""}</text>
      <text x="${cx}" y="${cy + 31}" fill="#64748b" font-size="10.5" text-anchor="middle">量程 0 – ${maxW} W</text>
    `;

    $("acAvg24W").textContent = ac.avg_24h_power_w != null ? `${fmtNum(ac.avg_24h_power_w, 0)} W` : "--";
    $("acPeak24W").textContent = ac.peak_24h_power_w != null ? `峰值 ${fmtNum(ac.peak_24h_power_w, 0)} W` : "峰值 --";
    $("acTotalKwh").textContent = ac.total_energy_kwh != null ? `${fmtNum(ac.total_energy_kwh, 2)} 度` : "--";
    $("acConsumed24").textContent = ac.consumed_24h_kwh != null ? `近24h +${fmtNum(ac.consumed_24h_kwh, 2)} 度` : "近24h --";
    $("acIntervalRate").textContent = ac.latest_ac_rate != null ? `${fmtNum(ac.latest_ac_rate, 2)} 度/h` : "--";
  }

  /* ---------------- Card C: Fan Visualizer, PMV Scale & Health Chips ---------------- */
  function renderEnvironmentCard(d) {
    const ac = d.ac_stats || {};
    const cfg = d.ac_config_status || {};
    const raw = d.latest_raw_attributes || {};

    $("acIpChip").textContent = ac.ip_address || cfg.ip_address || "--";

    // Fan speed 10-bar segmented meter
    const fan = ac.fan_speed != null ? Number(ac.fan_speed) : 0;
    const isOn = ac.power_on === true;
    $("fanSpeedText").textContent = ac.fan_speed != null ? (isOn ? `${fan}%` : `待机 (${fan}%)`) : "--";
    const litCount = isOn ? Math.max(1, Math.round((Math.min(100, fan) / 100) * 10)) : 0;
    let barsHtml = "";
    for (let i = 1; i <= 10; i++) {
      const h = 34 + i * 6.6;
      barsHtml += `<div class="fan-bar ${i <= litCount ? "lit" : ""}" style="height:${h.toFixed(0)}%;"></div>`;
    }
    $("fanBars").innerHTML = barsHtml;

    // PMV scale (-3 .. +3)
    const pmv = raw.pmv;
    if (pmv != null && !Number.isNaN(Number(pmv))) {
      const num = Number(pmv);
      const pct = Math.max(3, Math.min(97, ((num + 3.5) / 7) * 100));
      $("pmvMarker").style.left = `${pct}%`;
      $("pmvValueText").textContent = `${num > 0 ? "+" : ""}${fmtNum(num, 1)}`;
    } else {
      $("pmvMarker").style.left = "50%";
      $("pmvValueText").textContent = "--";
    }

    // Diagnostic Health Chips
    const errCode = raw.error_code;
    const dust = raw.full_dust;
    const disp = raw.screen_display;
    const tone = raw.prompt_tone;
    $("healthChips").innerHTML = `
      <div class="health-chip"><span>故障码</span><strong class="${errCode === 0 ? "ok" : errCode != null ? "err" : ""}">${errCode === 0 ? "0 正常" : errCode ?? "--"}</strong></div>
      <div class="health-chip"><span>滤网</span><strong class="${dust === false ? "ok" : dust === true ? "err" : ""}">${dust === true ? "需清洗" : dust === false ? "正常" : "--"}</strong></div>
      <div class="health-chip"><span>屏显</span><strong>${disp === true ? "开启" : disp === false ? "关闭" : "--"}</strong></div>
      <div class="health-chip"><span>提示音</span><strong>${tone === true ? "开启" : tone === false ? "静音" : "--"}</strong></div>
    `;
  }

  /* ---------------- HiDPI Smooth Charts ---------------- */
  function prepareCanvas(canvas) {
    const rect = canvas.getBoundingClientRect();
    const dpr = Math.min(window.devicePixelRatio || 1, 2);
    const width = Math.max(100, Math.floor(rect.width));
    const height = Math.max(100, Math.floor(rect.height));
    if (canvas.width !== Math.floor(width * dpr) || canvas.height !== Math.floor(height * dpr)) {
      canvas.width = Math.floor(width * dpr);
      canvas.height = Math.floor(height * dpr);
    }
    const ctx = canvas.getContext("2d");
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, width, height);
    return { ctx, width, height };
  }

  function splitByTimeGap(pts, maxGapSec = 7200) {
    if (!pts.length) return [];
    const segs = [[pts[0]]];
    for (let i = 1; i < pts.length; i++) {
      if (pts[i].ts != null && pts[i - 1].ts != null && pts[i].ts - pts[i - 1].ts > maxGapSec) {
        segs.push([pts[i]]);
      } else {
        segs[segs.length - 1].push(pts[i]);
      }
    }
    return segs;
  }

  function traceSmoothPath(ctx, pts) {
    const n = pts.length;
    if (!n) return;
    ctx.moveTo(pts[0].x, pts[0].y);
    if (n === 1) return;
    if (n === 2) {
      ctx.lineTo(pts[1].x, pts[1].y);
      return;
    }
    // Fritsch-Carlson monotone cubic Hermite interpolation (no loops, no overshoot)
    const dx = new Array(n - 1);
    const d = new Array(n - 1);
    for (let i = 0; i < n - 1; i++) {
      dx[i] = Math.max(0.5, pts[i + 1].x - pts[i].x);
      d[i] = (pts[i + 1].y - pts[i].y) / dx[i];
    }
    const m = new Array(n);
    m[0] = d[0];
    m[n - 1] = d[n - 2];
    for (let i = 1; i < n - 1; i++) {
      if (d[i - 1] * d[i] <= 0) {
        m[i] = 0;
      } else {
        m[i] = (d[i - 1] + d[i]) / 2;
      }
    }
    for (let i = 0; i < n - 1; i++) {
      if (Math.abs(d[i]) < 1e-9) {
        m[i] = 0;
        m[i + 1] = 0;
      } else {
        const a = m[i] / d[i];
        const b = m[i + 1] / d[i];
        const s = a * a + b * b;
        if (s > 9) {
          const tau = 3 / Math.sqrt(s);
          m[i] = tau * a * d[i];
          m[i + 1] = tau * b * d[i];
        }
      }
    }
    for (let i = 0; i < n - 1; i++) {
      const h = (pts[i + 1].x - pts[i].x) / 3;
      ctx.bezierCurveTo(
        pts[i].x + h,
        pts[i].y + m[i] * h,
        pts[i + 1].x - h,
        pts[i + 1].y - m[i + 1] * h,
        pts[i + 1].x,
        pts[i + 1].y
      );
    }
  }

  function niceMax(val) {
    if (val <= 0) return 1;
    const exp = Math.pow(10, Math.floor(Math.log10(val)));
    const norm = val / exp;
    let nice = 10;
    if (norm <= 1.2) nice = 1.2;
    else if (norm <= 1.5) nice = 1.5;
    else if (norm <= 2) nice = 2;
    else if (norm <= 3) nice = 3;
    else if (norm <= 4) nice = 4;
    else if (norm <= 5) nice = 5;
    else if (norm <= 6) nice = 6;
    else if (norm <= 8) nice = 8;
    return nice * exp;
  }

  function drawGridAndAxes(ctx, pad, plotW, plotH, yMin, yMax, unitLabel, xLabels) {
    const ticks = 4;
    ctx.font = '11px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
    ctx.textBaseline = "middle";
    for (let i = 0; i <= ticks; i++) {
      const ratio = i / ticks;
      const y = pad.top + plotH * (1 - ratio);
      const val = yMin + (yMax - yMin) * ratio;
      ctx.strokeStyle = i === 0 ? "rgba(148, 163, 184, 0.22)" : "rgba(148, 163, 184, 0.085)";
      ctx.lineWidth = 1;
      ctx.beginPath();
      ctx.moveTo(pad.left, y);
      ctx.lineTo(pad.left + plotW, y);
      ctx.stroke();

      ctx.fillStyle = "#64748b";
      ctx.textAlign = "right";
      ctx.fillText(val >= 100 ? val.toFixed(0) : val.toFixed(1), pad.left - 8, y);
    }
    if (unitLabel) {
      ctx.fillStyle = "#64748b";
      ctx.textAlign = "left";
      ctx.fillText(unitLabel, pad.left, pad.top - 13);
    }
    ctx.fillStyle = "#64748b";
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    for (const lbl of xLabels) {
      ctx.fillText(lbl.text, lbl.x, pad.top + plotH + 9);
    }
  }

  function positionTooltip(tooltipEl, wrapEl, px, py) {
    tooltipEl.classList.remove("hidden");
    const wrapW = wrapEl.clientWidth;
    const ttW = tooltipEl.offsetWidth || 210;
    const ttH = tooltipEl.offsetHeight || 95;
    let left = px + 14;
    if (left + ttW > wrapW - 8) left = px - ttW - 14;
    if (left < 8) left = 8;
    let top = py - ttH / 2;
    if (top < 8) top = 8;
    if (top + ttH > wrapEl.clientHeight - 8) top = wrapEl.clientHeight - ttH - 8;
    tooltipEl.style.left = `${left}px`;
    tooltipEl.style.top = `${top}px`;
  }

  function getChartWindow(chartKey, dataMinTs, dataMaxTs) {
    const rawSpan = Math.max(dataMaxTs - dataMinTs, 1);
    const v = state.view[chartKey];
    if (!v) {
      return { minTs: dataMinTs, maxTs: dataMaxTs, isZoomed: false, dataMinTs, dataMaxTs };
    }
    let minTs = Math.max(dataMinTs, v.minTs);
    let maxTs = Math.min(dataMaxTs, v.maxTs);
    if (maxTs - minTs < Math.min(300, rawSpan)) {
      const mid = (minTs + maxTs) / 2;
      const half = Math.min(300, rawSpan) / 2;
      minTs = Math.max(dataMinTs, mid - half);
      maxTs = Math.min(dataMaxTs, minTs + half * 2);
    }
    const isZoomed = (minTs > dataMinTs + 1) || (maxTs < dataMaxTs - 1);
    if (!isZoomed) {
      state.view[chartKey] = null;
      return { minTs: dataMinTs, maxTs: dataMaxTs, isZoomed: false, dataMinTs, dataMaxTs };
    }
    return { minTs, maxTs, isZoomed: true, dataMinTs, dataMaxTs };
  }

  function syncZoomResetButton(canvas, chartKey, rerenderFn, isZoomed) {
    const wrap = canvas.parentElement;
    if (!wrap) return;
    let btn = wrap.querySelector(`.chart-zoom-reset[data-chart="${chartKey}"]`);
    if (!btn) {
      btn = document.createElement("button");
      btn.type = "button";
      btn.className = "chart-zoom-reset hidden";
      btn.dataset.chart = chartKey;
      btn.textContent = "↺ 重置缩放";
      btn.addEventListener("click", (ev) => {
        ev.stopPropagation();
        state.view[chartKey] = null;
        if (state.data) rerenderFn(state.data, -1);
      });
      wrap.appendChild(btn);
    }
    btn.classList.toggle("hidden", !isZoomed);
  }

  function buildTimeTicks(minTs, maxTs, xAt, count = 5) {
    const span = maxTs - minTs;
    if (span <= 0) {
      const dt = new Date(minTs * 1000);
      return [{ x: xAt(minTs), text: `${String(dt.getHours()).padStart(2, "0")}:${String(dt.getMinutes()).padStart(2, "0")}` }];
    }
    const showDate = span > 36 * 3600;
    const labels = [];
    const n = Math.max(2, count);
    for (let i = 0; i < n; i++) {
      const ts = minTs + (span * i) / (n - 1);
      const dt = new Date(ts * 1000);
      const mm = String(dt.getMonth() + 1).padStart(2, "0");
      const dd = String(dt.getDate()).padStart(2, "0");
      const hh = String(dt.getHours()).padStart(2, "0");
      const mi = String(dt.getMinutes()).padStart(2, "0");
      labels.push({ x: xAt(ts), text: showDate ? `${mm}/${dd} ${hh}:${mi}` : `${hh}:${mi}` });
    }
    return labels;
  }

  function drawDayHighlights(ctx, pad, plotW, plotH, minTs, maxTs, xAt) {
    if (maxTs <= minTs) return;
    const nowDt = new Date();
    const todayKey = `${nowDt.getFullYear()}-${String(nowDt.getMonth() + 1).padStart(2, "0")}-${String(nowDt.getDate()).padStart(2, "0")}`;

    const startDt = new Date(minTs * 1000);
    startDt.setHours(0, 0, 0, 0);

    ctx.save();
    ctx.beginPath();
    ctx.rect(pad.left, pad.top, plotW, plotH);
    ctx.clip();

    const cur = new Date(startDt.getTime());
    while (cur.getTime() / 1000 <= maxTs) {
      const d0 = cur.getTime() / 1000;
      const next = new Date(cur.getTime());
      next.setDate(next.getDate() + 1);
      const d1 = next.getTime() / 1000;

      const dayIndex = Math.floor(d0 / 86400);
      const x0 = Math.max(pad.left, xAt(d0));
      const x1 = Math.min(pad.left + plotW, xAt(d1));
      if (x1 > x0 && dayIndex % 2 !== 0) {
        ctx.fillStyle = "rgba(148, 163, 184, 0.045)";
        ctx.fillRect(x0, pad.top, x1 - x0, plotH);
      }

      if (d0 >= minTs && d0 <= maxTs) {
        const bx = xAt(d0);
        if (bx >= pad.left + 2 && bx <= pad.left + plotW - 2) {
          ctx.strokeStyle = "rgba(56, 189, 248, 0.30)";
          ctx.lineWidth = 1;
          ctx.setLineDash([4, 4]);
          ctx.beginPath();
          ctx.moveTo(bx, pad.top);
          ctx.lineTo(bx, pad.top + plotH);
          ctx.stroke();
          ctx.setLineDash([]);
        }
      }

      const bandW = x1 - x0;
      if (bandW >= 46) {
        const mStr = String(cur.getMonth() + 1).padStart(2, "0");
        const dStr = String(cur.getDate()).padStart(2, "0");
        const key = `${cur.getFullYear()}-${mStr}-${dStr}`;
        const isToday = key === todayKey;
        const label = isToday ? `今天 ${mStr}/${dStr}` : `${mStr}/${dStr}`;
        ctx.font = '600 10px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
        const tw = ctx.measureText(label).width;
        const pillW = tw + 10;
        const pillX = Math.min(pad.left + plotW - pillW - 4, Math.max(pad.left + 4, x0 + 6));
        const pillY = pad.top + 4;
        ctx.fillStyle = isToday ? "rgba(14, 165, 233, 0.22)" : "rgba(15, 23, 42, 0.72)";
        ctx.strokeStyle = isToday ? "rgba(56, 189, 248, 0.55)" : "rgba(148, 163, 184, 0.22)";
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.roundRect(pillX, pillY, pillW, 16, 4);
        ctx.fill();
        ctx.stroke();
        ctx.fillStyle = isToday ? "#7dd3fc" : "#94a3b8";
        ctx.textAlign = "left";
        ctx.textBaseline = "middle";
        ctx.fillText(label, pillX + 5, pillY + 8.5);
      }

      cur.setTime(next.getTime());
    }
    ctx.restore();
  }

  function drawAcStateBands(ctx, pad, plotW, plotH, minTs, maxTs, xAt, acSamples, acIntervalSec = 30) {
    const valid = (acSamples || []).filter((a) => a.power_on !== null && a.power_on !== undefined);
    if (!valid.length || maxTs <= minTs) return;

    const posGaps = [];
    for (let i = 1; i < valid.length; i++) {
      const dt = valid[i].ts - valid[i - 1].ts;
      if (dt > 0) posGaps.push(dt);
    }
    posGaps.sort((a, b) => a - b);
    const p75Gap = posGaps.length ? posGaps[Math.floor(posGaps.length * 0.75)] : acIntervalSec;
    const maxGap = Math.max(acIntervalSec * 6, p75Gap * 3, 1800);
    const halfPad = Math.max(acIntervalSec / 2, Math.min(p75Gap / 2, 300), 15);

    const intervals = [];
    let cur = null;
    for (let i = 0; i < valid.length; i++) {
      const a = valid[i];
      const on = Boolean(a.power_on);
      const mode = a.mode;
      if (!cur) {
        cur = { startTs: a.ts - halfPad, endTs: a.ts + halfPad, lastTs: a.ts, on, mode };
        continue;
      }
      const dt = a.ts - cur.lastTs;
      if (dt <= maxGap) {
        if (cur.on === on && (!on || cur.mode === mode)) {
          cur.endTs = a.ts + halfPad;
          cur.lastTs = a.ts;
        } else {
          const mid = (cur.lastTs + a.ts) / 2;
          cur.endTs = mid;
          intervals.push(cur);
          cur = { startTs: mid, endTs: a.ts + halfPad, lastTs: a.ts, on, mode };
        }
      } else {
        intervals.push(cur);
        cur = { startTs: a.ts - halfPad, endTs: a.ts + halfPad, lastTs: a.ts, on, mode };
      }
    }
    if (cur) intervals.push(cur);
    if (!intervals.length) return;

    ctx.save();
    ctx.beginPath();
    ctx.rect(pad.left, pad.top, plotW, plotH);
    ctx.clip();

    for (const seg of intervals) {
      const sTs = Math.max(minTs, seg.startTs);
      const eTs = Math.min(maxTs, seg.endTs);
      if (eTs <= sTs) continue;
      const x0 = xAt(sTs);
      const w = Math.max(1.5, xAt(eTs) - x0);
      if (seg.on) {
        const isHeat = seg.mode === 4;
        const isCool = seg.mode === 2;
        const bg = isHeat
          ? "rgba(245, 158, 11, 0.085)"
          : isCool
            ? "rgba(56, 189, 248, 0.085)"
            : "rgba(16, 185, 129, 0.085)";
        const bar = isHeat
          ? "rgba(245, 158, 11, 0.85)"
          : isCool
            ? "rgba(56, 189, 248, 0.85)"
            : "rgba(16, 185, 129, 0.85)";
        ctx.fillStyle = bg;
        ctx.fillRect(x0, pad.top, w, plotH);
        ctx.fillStyle = bar;
        ctx.fillRect(x0, pad.top + plotH - 4, w, 4);
      } else {
        ctx.fillStyle = "rgba(100, 116, 139, 0.28)";
        ctx.fillRect(x0, pad.top + plotH - 3, w, 3);
      }
    }
    ctx.restore();
  }

  function renderPowerChart(d, hoverIndex = -1) {
    const canvas = $("acPowerChart");
    const emptyEl = $("acPowerEmpty");
    const points = (d.ac_samples || []).filter((s) => s.realtime_power_w != null);
    state.charts.power = { points };
    if (!points.length) {
      prepareCanvas(canvas);
      emptyEl.classList.remove("hidden");
      return;
    }
    emptyEl.classList.add("hidden");

    const { ctx, width, height } = prepareCanvas(canvas);
    const pad = { top: 26, right: 18, bottom: 28, left: 52 };
    const plotW = width - pad.left - pad.right;
    const plotH = height - pad.top - pad.bottom;

    const dataMinTs = points[0].ts;
    const dataMaxTs = points[points.length - 1].ts;
    const { minTs, maxTs, isZoomed } = getChartWindow("power", dataMinTs, dataMaxTs);
    syncZoomResetButton(canvas, "power", renderPowerChart, isZoomed);

    const visPoints = points.filter((p) => p.ts >= minTs && p.ts <= maxTs);
    const maxP = Math.max(...(visPoints.length ? visPoints : points).map((p) => Number(p.realtime_power_w)), 120);
    const yMax = niceMax(maxP * 1.25);
    const tsSpan = maxTs - minTs;
    const xAt = (ts, idx = 0) =>
      tsSpan > 0 ? pad.left + ((ts - minTs) / tsSpan) * plotW : pad.left + (points.length === 1 ? plotW / 2 : (idx / (points.length - 1)) * plotW);
    const yAt = (v) => pad.top + plotH * (1 - v / Math.max(yMax, 1));

    state.charts.power.viewport = {
      pad,
      plotW,
      plotH,
      sidePad: 0,
      usableW: plotW,
      minTs,
      maxTs,
      dataMinTs,
      dataMaxTs,
    };

    const acIntervalSec = d.sampling?.ac_interval_seconds ?? 30;
    drawDayHighlights(ctx, pad, plotW, plotH, minTs, maxTs, xAt);
    drawAcStateBands(ctx, pad, plotW, plotH, minTs, maxTs, xAt, d.ac_samples || [], acIntervalSec);

    const xLabels = buildTimeTicks(minTs, maxTs, xAt, 5);
    drawGridAndAxes(ctx, pad, plotW, plotH, 0, yMax, "功率 (W)", xLabels);

    const allCoords = points.map((p, idx) => ({
      x: xAt(p.ts, idx),
      y: yAt(Number(p.realtime_power_w)),
      ts: p.ts,
      p,
      v: Number(p.realtime_power_w),
    }));
    const coords = allCoords.filter((c) => c.x >= pad.left - 4 && c.x <= pad.left + plotW + 4);
    state.charts.power.coords = coords;

    const segments = splitByTimeGap(allCoords, Math.max(acIntervalSec * 6, 300));

    ctx.save();
    ctx.beginPath();
    ctx.rect(pad.left, pad.top, plotW, plotH);
    ctx.clip();

    segments.forEach((seg, sIdx) => {
      if (sIdx > 0) {
        const prevEnd = segments[sIdx - 1][segments[sIdx - 1].length - 1];
        ctx.save();
        ctx.strokeStyle = "rgba(167, 139, 250, 0.35)";
        ctx.lineWidth = 1.4;
        ctx.setLineDash([4, 5]);
        ctx.beginPath();
        ctx.moveTo(prevEnd.x, prevEnd.y);
        ctx.lineTo(seg[0].x, seg[0].y);
        ctx.stroke();
        ctx.restore();
      }
      if (seg.length > 1) {
        const grad = ctx.createLinearGradient(0, pad.top, 0, pad.top + plotH);
        grad.addColorStop(0, "rgba(167, 139, 250, 0.34)");
        grad.addColorStop(1, "rgba(167, 139, 250, 0.0)");
        ctx.fillStyle = grad;
        ctx.beginPath();
        ctx.moveTo(seg[0].x, pad.top + plotH);
        ctx.lineTo(seg[0].x, seg[0].y);
        traceSmoothPath(ctx, seg);
        ctx.lineTo(seg[seg.length - 1].x, pad.top + plotH);
        ctx.closePath();
        ctx.fill();

        ctx.save();
        ctx.strokeStyle = "#a78bfa";
        ctx.lineWidth = 2.4;
        ctx.shadowColor = "rgba(167, 139, 250, 0.55)";
        ctx.shadowBlur = 7;
        ctx.beginPath();
        traceSmoothPath(ctx, seg);
        ctx.stroke();
        ctx.restore();
      }
    });
    ctx.restore();

    // Average line
    const avgW = d.ac_stats?.avg_24h_power_w;
    if (avgW != null && avgW > 0 && avgW <= yMax) {
      const ay = yAt(avgW);
      ctx.save();
      ctx.strokeStyle = "rgba(226, 232, 240, 0.35)";
      ctx.setLineDash([5, 4]);
      ctx.beginPath();
      ctx.moveTo(pad.left, ay);
      ctx.lineTo(pad.left + plotW, ay);
      ctx.stroke();
      ctx.restore();
      ctx.fillStyle = "#94a3b8";
      ctx.font = '10.5px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
      ctx.textAlign = "right";
      ctx.textBaseline = "bottom";
      ctx.fillText(`24h 均值 ${fmtNum(avgW, 0)} W`, pad.left + plotW - 4, ay - 3);
    }

    coords.forEach((c, idx) => {
      if (coords.length <= 42 || idx === hoverIndex) {
        ctx.fillStyle = idx === hoverIndex ? "#ffffff" : c.p.power_on ? "#ddd6fe" : "#64748b";
        ctx.beginPath();
        ctx.arc(c.x, c.y, idx === hoverIndex ? 5 : 3.2, 0, Math.PI * 2);
        ctx.fill();
      }
    });

    if (hoverIndex >= 0 && coords[hoverIndex]) {
      const c = coords[hoverIndex];
      ctx.save();
      ctx.strokeStyle = "rgba(148, 163, 184, 0.35)";
      ctx.setLineDash([3, 3]);
      ctx.beginPath();
      ctx.moveTo(c.x, pad.top);
      ctx.lineTo(c.x, pad.top + plotH);
      ctx.stroke();
      ctx.restore();
    }
  }

  function renderTempChart(d, hoverIndex = -1) {
    const canvas = $("acTempChart");
    const emptyEl = $("acTempEmpty");
    const points = (d.ac_samples || []).filter(
      (s) => s.indoor_temp != null || s.outdoor_temp != null || s.target_temp != null
    );
    state.charts.temp = { points };
    if (!points.length) {
      prepareCanvas(canvas);
      emptyEl.classList.remove("hidden");
      return;
    }
    emptyEl.classList.add("hidden");

    const { ctx, width, height } = prepareCanvas(canvas);
    const pad = { top: 28, right: 18, bottom: 28, left: 50 };
    const plotW = width - pad.left - pad.right;
    const plotH = height - pad.top - pad.bottom;

    const dataMinTs = points[0].ts;
    const dataMaxTs = points[points.length - 1].ts;
    const { minTs, maxTs, isZoomed } = getChartWindow("temp", dataMinTs, dataMaxTs);
    syncZoomResetButton(canvas, "temp", renderTempChart, isZoomed);

    const visPoints = points.filter((p) => p.ts >= minTs && p.ts <= maxTs);
    const yBasis = visPoints.length ? visPoints : points;
    const allT = [];
    yBasis.forEach((p) => {
      if (p.indoor_temp != null) allT.push(Number(p.indoor_temp));
      if (p.target_temp != null) allT.push(Number(p.target_temp));
      if (p.outdoor_temp != null) allT.push(Number(p.outdoor_temp));
    });
    const minT = Math.min(...allT);
    const maxT = Math.max(...allT);
    const spanT = Math.max(maxT - minT, 4);
    const yMin = Math.floor(minT - spanT * 0.14);
    const yMax = Math.ceil(maxT + spanT * 0.14);

    const tsSpan = maxTs - minTs;
    const xAt = (ts, idx = 0) =>
      tsSpan > 0 ? pad.left + ((ts - minTs) / tsSpan) * plotW : pad.left + (points.length === 1 ? plotW / 2 : (idx / (points.length - 1)) * plotW);
    const yAt = (v) => pad.top + plotH * (1 - (v - yMin) / Math.max(yMax - yMin, 1));

    state.charts.temp.viewport = {
      pad,
      plotW,
      plotH,
      sidePad: 0,
      usableW: plotW,
      minTs,
      maxTs,
      dataMinTs,
      dataMaxTs,
    };

    const acIntervalSec = d.sampling?.ac_interval_seconds ?? 30;
    drawDayHighlights(ctx, pad, plotW, plotH, minTs, maxTs, xAt);
    drawAcStateBands(ctx, pad, plotW, plotH, minTs, maxTs, xAt, d.ac_samples || [], acIntervalSec);

    const xLabels = buildTimeTicks(minTs, maxTs, xAt, 5);
    drawGridAndAxes(ctx, pad, plotW, plotH, yMin, yMax, "温度 (°C)", xLabels);

    // Thermal band fill between indoor & outdoor (clipped)
    const bothPts = points.filter((p) => p.indoor_temp != null && p.outdoor_temp != null);
    if (bothPts.length > 1) {
      ctx.save();
      ctx.beginPath();
      ctx.rect(pad.left, pad.top, plotW, plotH);
      ctx.clip();
      const bandGrad = ctx.createLinearGradient(0, pad.top, 0, pad.top + plotH);
      bandGrad.addColorStop(0, "rgba(56, 189, 248, 0.12)");
      bandGrad.addColorStop(1, "rgba(167, 139, 250, 0.08)");
      ctx.fillStyle = bandGrad;
      ctx.beginPath();
      bothPts.forEach((p, idx) => {
        const x = xAt(p.ts, idx);
        const y = yAt(Number(p.indoor_temp));
        if (idx === 0) ctx.moveTo(x, y);
        else ctx.lineTo(x, y);
      });
      for (let i = bothPts.length - 1; i >= 0; i--) {
        ctx.lineTo(xAt(bothPts[i].ts, i), yAt(Number(bothPts[i].outdoor_temp)));
      }
      ctx.closePath();
      ctx.fill();
      ctx.restore();
    }

    // Legend
    const legend = [
      { label: "室内", color: "#38bdf8", dash: false },
      { label: "设定", color: "#f59e0b", dash: true },
      { label: "室外", color: "#a78bfa", dash: false },
    ];
    let lx = pad.left + plotW;
    ctx.font = '11px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
    ctx.textBaseline = "middle";
    for (let i = legend.length - 1; i >= 0; i--) {
      const item = legend[i];
      lx -= ctx.measureText(item.label).width;
      ctx.fillStyle = "#94a3b8";
      ctx.textAlign = "left";
      ctx.fillText(item.label, lx, pad.top - 13);
      lx -= 18;
      ctx.save();
      ctx.strokeStyle = item.color;
      ctx.lineWidth = 2;
      if (item.dash) ctx.setLineDash([4, 3]);
      ctx.beginPath();
      ctx.moveTo(lx, pad.top - 13);
      ctx.lineTo(lx + 13, pad.top - 13);
      ctx.stroke();
      ctx.restore();
      lx -= 12;
    }

    const drawSeries = (key, color, dashed) => {
      const pts = [];
      points.forEach((p, idx) => {
        if (p[key] != null) pts.push({ x: xAt(p.ts, idx), y: yAt(Number(p[key])), ts: p.ts, origIdx: idx });
      });
      if (!pts.length) return;
      const segs = splitByTimeGap(pts, Math.max(acIntervalSec * 6, 300));
      segs.forEach((seg, sIdx) => {
        if (sIdx > 0) {
          const prevEnd = segs[sIdx - 1][segs[sIdx - 1].length - 1];
          ctx.save();
          ctx.strokeStyle = color;
          ctx.globalAlpha = 0.35;
          ctx.lineWidth = 1.4;
          ctx.setLineDash([4, 5]);
          ctx.beginPath();
          ctx.moveTo(prevEnd.x, prevEnd.y);
          ctx.lineTo(seg[0].x, seg[0].y);
          ctx.stroke();
          ctx.restore();
        }
        if (seg.length > 1) {
          ctx.save();
          ctx.strokeStyle = color;
          ctx.lineWidth = dashed ? 1.8 : 2.3;
          if (dashed) ctx.setLineDash([5, 4]);
          ctx.beginPath();
          traceSmoothPath(ctx, seg);
          ctx.stroke();
          ctx.restore();
        }
      });

      pts.forEach((pt) => {
        if (pts.length <= 36 || pt.origIdx === hoverIndex) {
          ctx.fillStyle = pt.origIdx === hoverIndex ? "#ffffff" : color;
          ctx.beginPath();
          ctx.arc(pt.x, pt.y, pt.origIdx === hoverIndex ? 4.8 : 2.7, 0, Math.PI * 2);
          ctx.fill();
        }
      });
    };

    ctx.save();
    ctx.beginPath();
    ctx.rect(pad.left, pad.top, plotW, plotH);
    ctx.clip();
    drawSeries("outdoor_temp", "#a78bfa", false);
    drawSeries("target_temp", "#f59e0b", true);
    drawSeries("indoor_temp", "#38bdf8", false);
    ctx.restore();

    const allCoords = points.map((p, idx) => ({
      x: xAt(p.ts, idx),
      y: yAt(Number(p.indoor_temp ?? p.target_temp ?? p.outdoor_temp ?? 0)),
      p,
    }));
    const coords = allCoords.filter((c) => c.x >= pad.left - 4 && c.x <= pad.left + plotW + 4);
    state.charts.temp.coords = coords;

    if (hoverIndex >= 0 && coords[hoverIndex]) {
      const c = coords[hoverIndex];
      ctx.save();
      ctx.strokeStyle = "rgba(148, 163, 184, 0.35)";
      ctx.setLineDash([3, 3]);
      ctx.beginPath();
      ctx.moveTo(c.x, pad.top);
      ctx.lineTo(c.x, pad.top + plotH);
      ctx.stroke();
      ctx.restore();
    }
  }

  /* ---------------- Switchboard, Device Meta & 58-Attr Inspector ---------------- */
  function renderSwitchboard(d) {
    const raw = d.latest_raw_attributes;
    const grid = $("switchboardGrid");
    if (!raw) {
      grid.innerHTML = '<div class="empty-inline">暂无有效采样数据</div>';
      return;
    }

    let onCount = 0;
    const html = SWITCH_DEFS.map(([key, label, isWarn]) => {
      const val = raw[key];
      const active = val === true;
      if (active) onCount += 1;
      const cls = active ? (isWarn ? "is-warn-on" : "is-on") : "";
      return `
        <div class="switch-tile ${cls}" title="${esc(key)}: ${esc(String(val))}">
          <div class="switch-tile-meta">
            <span class="switch-cn">${esc(label)}</span>
            <span class="switch-key">${esc(key)}</span>
          </div>
          <span class="switch-led"></span>
        </div>
      `;
    }).join("");

    $("switchboardSummary").textContent = `共 ${SWITCH_DEFS.length} 项硬件功能开关 · 当前开启 ${onCount} 项`;
    grid.innerHTML = html;
  }

  function renderDeviceMeta(d) {
    const cfg = d.ac_config_status || {};
    const ac = d.ac_stats || {};
    const items = [
      ["设备名称", ac.device_name || cfg.name || "--"],
      ["设备 ID", cfg.device_id != null ? String(cfg.device_id) : "--"],
      ["型号 / 协议", `${cfg.model || "--"} · V${cfg.protocol ?? 3}`],
      ["序列号 (SN)", cfg.sn || "--"],
      ["当前有效 IP", ac.ip_address || cfg.ip_address || "--"],
      ["DHCP 候选 IP", (cfg.candidate_ips || []).join(" / ") || "--"],
      ["传输链路", `${cfg.transport_mode || "direct"}${cfg.ssh_target ? " · " + cfg.ssh_target : ""}`],
      ["累计有效采样", `${ac.total_samples ?? 0} 次`],
    ];
    $("deviceMetaGrid").innerHTML = items
      .map(
        ([k, v]) => `
        <div class="meta-kv-card">
          <div class="micro-stat-label">${esc(k)}</div>
          <div class="meta-kv-val">${esc(v)}</div>
        </div>
      `
      )
      .join("");
  }

  function formatAttrValue(key, val) {
    if (val === null || val === undefined) return { text: "未上报 (null)", cls: "is-null" };
    if (typeof val === "boolean") return { text: val ? "开启 (true)" : "关闭 (false)", cls: val ? "is-true" : "is-false" };
    if (key === "mode") return { text: MODE_LABELS[val] || String(val), cls: "" };
    if (key === "error_code") return { text: val === 0 ? "0 (正常)" : String(val), cls: val === 0 ? "is-true" : "is-hot" };
    return { text: String(val), cls: "" };
  }

  function renderAttributes(d) {
    const raw = d.latest_raw_attributes;
    const grid = $("attrGroupsGrid");
    const pre = $("rawJsonPre");
    if (!raw) {
      $("attrSummaryDesc").textContent = "暂无有效的原始属性报文";
      grid.innerHTML = '<div class="empty-inline">请先点击顶部「立即采空调」获取一次有效数据</div>';
      pre.textContent = "{}";
      return;
    }

    const totalKeys = Object.keys(raw).length;
    const nonNullKeys = Object.values(raw).filter((v) => v !== null && v !== undefined).length;
    $("attrSummaryDesc").textContent = `全量 ${totalKeys} 项属性：其中 ${nonNullKeys} 项有实时返回，${totalKeys - nonNullKeys} 项为机型未上报底层传感器`;
    pre.textContent = JSON.stringify(raw, null, 2);

    const known = new Set();
    const groups = ATTR_GROUPS.map((g) => ({
      title: g.title,
      entries: g.keys.map(([k, label]) => {
        known.add(k);
        return [k, label, raw[k]];
      }),
    }));

    const extras = Object.keys(raw).filter((k) => !known.has(k));
    if (extras.length) {
      groups.push({ title: "其他扩展属性", entries: extras.map((k) => [k, k, raw[k]]) });
    }

    grid.innerHTML = groups
      .map((g) => {
        const filtered = g.entries.filter(([, , v]) => {
          if (state.attrFilter === "nonnull") return v !== null && v !== undefined;
          if (state.attrFilter === "nullonly") return v === null || v === undefined;
          return true;
        });
        const rowsHtml = filtered.length
          ? filtered
              .map(([k, label, v]) => {
                const f = formatAttrValue(k, v);
                return `
                  <div class="attr-row">
                    <div class="attr-name">
                      <span class="attr-cn">${esc(label)}</span>
                      <span class="attr-key">${esc(k)}</span>
                    </div>
                    <div class="attr-val ${f.cls}">${esc(f.text)}</div>
                  </div>
                `;
              })
              .join("")
          : '<div class="empty-inline" style="padding:16px 0;">当前筛选条件下无字段</div>';

        return `
          <div class="attr-group-card">
            <h3 class="attr-group-title"><span>${esc(g.title)}</span><span>${filtered.length} / ${g.entries.length}</span></h3>
            <div>${rowsHtml}</div>
          </div>
        `;
      })
      .join("");
  }

  function renderTable(d) {
    const rows = d.recent_ac_samples || [];
    const maxW = Math.max(...rows.map((r) => Number(r.realtime_power_w || 0)), 1000);
    $("acTableMeta").textContent = `累计有效采样 ${d.ac_stats?.total_samples ?? 0} 次 · 展示最近 ${rows.length} 条记录`;
    const tbody = $("acDetailTableBody");
    if (!rows.length) {
      tbody.innerHTML = '<tr><td colspan="10" class="empty-cell">暂无空调采样记录</td></tr>';
      return;
    }

    tbody.innerHTML = rows
      .map((r) => {
        const statusHtml = r.ok ? '<span class="pill pill-ok">正常</span>' : `<span class="pill pill-err">${esc(r.error_type || "失败")}</span>`;
        const modeText = r.ok ? (r.power_on ? `${r.mode_name || "开机"}` : "关机") : "--";
        const extras = [];
        if (r.fan_speed != null) extras.push(`风速${r.fan_speed}%`);
        if (r.aux_heating) extras.push("辅热");
        if (r.eco_mode) extras.push("ECO");
        const wPct = r.realtime_power_w != null ? Math.min(100, Math.round((r.realtime_power_w / maxW) * 100)) : 0;
        const pwrHtml =
          r.realtime_power_w != null
            ? `<span class="cell-bar-wrap"><span class="cell-mini-bar"><span class="cell-mini-fill is-violet" style="width:${wPct}%"></span></span>${fmtNum(r.realtime_power_w, 0)} W</span>`
            : "--";
        const note = r.ok ? `${r.source}${r.ip_address ? " · " + r.ip_address : ""}` : `${r.source} · ${r.error_message || ""}`;
        return `
          <tr>
            <td>${esc(fmtShortTime(r.sampled_at))}</td>
            <td>${statusHtml}</td>
            <td>${esc(modeText)}</td>
            <td class="num">${r.target_temp != null ? fmtNum(r.target_temp, 1) + "°C" : "--"}</td>
            <td class="num">${r.indoor_temp != null ? fmtNum(r.indoor_temp, 1) + "°C" : "--"}</td>
            <td class="num">${r.outdoor_temp != null ? fmtNum(r.outdoor_temp, 1) + "°C" : "--"}</td>
            <td class="num">${pwrHtml}</td>
            <td class="num">${r.total_energy_kwh != null ? fmtNum(r.total_energy_kwh, 2) + " 度" : "--"}</td>
            <td class="num">${esc(extras.join(" · ") || "--")}</td>
            <td title="${esc(note)}">${esc(note.length > 36 ? note.slice(0, 36) + "…" : note)}</td>
          </tr>
        `;
      })
      .join("");
  }

  function attachHover(canvasId, tooltipId, chartKey, rerenderFn, formatTooltipFn) {
    const canvas = $(canvasId);
    const tooltip = $(tooltipId);
    const wrap = canvas.parentElement;
    canvas.addEventListener("mousemove", (ev) => {
      const meta = state.charts[chartKey];
      if (!meta?.coords?.length || meta.isDragging) {
        tooltip.classList.add("hidden");
        return;
      }
      const rect = canvas.getBoundingClientRect();
      const mx = ev.clientX - rect.left;
      const my = ev.clientY - rect.top;
      let bestIdx = 0;
      let bestScore = Infinity;
      let bestXDist = Infinity;
      meta.coords.forEach((c, idx) => {
        const dx = Math.abs(c.x - mx);
        const dy = Math.abs(c.y - my);
        const score = dx + dy * 0.35;
        if (score < bestScore) {
          bestScore = score;
          bestXDist = dx;
          bestIdx = idx;
        }
      });
      if (bestXDist > 48) {
        tooltip.classList.add("hidden");
        rerenderFn(state.data, -1);
        return;
      }
      rerenderFn(state.data, bestIdx);
      const hit = meta.coords[bestIdx];
      tooltip.innerHTML = formatTooltipFn(hit);
      positionTooltip(tooltip, wrap, hit.x, hit.y);
    });
    canvas.addEventListener("mouseleave", () => {
      tooltip.classList.add("hidden");
      if (state.data && !state.charts[chartKey]?.isDragging) rerenderFn(state.data, -1);
    });
  }

  function attachZoomPan(canvasId, tooltipId, chartKey, rerenderFn) {
    const canvas = $(canvasId);
    const tooltip = $(tooltipId);
    canvas.classList.add("zoomable");

    canvas.addEventListener(
      "wheel",
      (ev) => {
        const meta = state.charts[chartKey];
        const vp = meta?.viewport;
        if (!vp || vp.dataMaxTs <= vp.dataMinTs) return;
        ev.preventDefault();

        const rect = canvas.getBoundingClientRect();
        const mx = ev.clientX - rect.left;
        const leftEdge = vp.pad.left + (vp.sidePad || 0);
        const effW = Math.max(20, vp.usableW || vp.plotW);
        const ratio = Math.max(0, Math.min(1, (mx - leftEdge) / effW));

        const curSpan = vp.maxTs - vp.minTs;
        const fullSpan = vp.dataMaxTs - vp.dataMinTs;
        const minSpan = Math.min(300, fullSpan);
        const factor = ev.deltaY > 0 ? 1.22 : 0.82;
        const newSpan = Math.max(minSpan, Math.min(fullSpan, curSpan * factor));

        const anchorTs = vp.minTs + ratio * curSpan;
        let newMin = anchorTs - ratio * newSpan;
        let newMax = newMin + newSpan;
        if (newMin < vp.dataMinTs) {
          newMin = vp.dataMinTs;
          newMax = Math.min(vp.dataMaxTs, newMin + newSpan);
        }
        if (newMax > vp.dataMaxTs) {
          newMax = vp.dataMaxTs;
          newMin = Math.max(vp.dataMinTs, newMax - newSpan);
        }

        if (newSpan >= fullSpan - 1) {
          state.view[chartKey] = null;
        } else {
          state.view[chartKey] = { minTs: newMin, maxTs: newMax };
        }
        tooltip.classList.add("hidden");
        if (state.data) rerenderFn(state.data, -1);
      },
      { passive: false }
    );

    let dragStartX = 0;
    let dragStartMin = 0;
    let dragStartMax = 0;
    let dragging = false;

    canvas.addEventListener("mousedown", (ev) => {
      if (ev.button !== 0) return;
      const vp = state.charts[chartKey]?.viewport;
      if (!vp || vp.dataMaxTs <= vp.dataMinTs) return;
      dragging = true;
      dragStartX = ev.clientX;
      dragStartMin = vp.minTs;
      dragStartMax = vp.maxTs;
      state.charts[chartKey].isDragging = true;
      canvas.classList.add("dragging");
      tooltip.classList.add("hidden");
    });

    window.addEventListener("mousemove", (ev) => {
      if (!dragging) return;
      const vp = state.charts[chartKey]?.viewport;
      if (!vp) return;
      const effW = Math.max(20, vp.usableW || vp.plotW);
      const span = dragStartMax - dragStartMin;
      const dx = ev.clientX - dragStartX;
      const dt = -(dx / effW) * span;
      let newMin = dragStartMin + dt;
      let newMax = dragStartMax + dt;
      if (newMin < vp.dataMinTs) {
        newMin = vp.dataMinTs;
        newMax = vp.dataMinTs + span;
      }
      if (newMax > vp.dataMaxTs) {
        newMax = vp.dataMaxTs;
        newMin = vp.dataMaxTs - span;
      }
      state.view[chartKey] = { minTs: newMin, maxTs: newMax };
      if (state.data) rerenderFn(state.data, -1);
    });

    window.addEventListener("mouseup", () => {
      if (!dragging) return;
      dragging = false;
      if (state.charts[chartKey]) state.charts[chartKey].isDragging = false;
      canvas.classList.remove("dragging");
    });

    canvas.addEventListener("dblclick", () => {
      state.view[chartKey] = null;
      tooltip.classList.add("hidden");
      if (state.data) rerenderFn(state.data, -1);
    });
  }

  function bindEvents() {
    document.querySelectorAll(".range-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.range = btn.dataset.range;
        state.view = {};
        document.querySelectorAll(".range-btn").forEach((b) => b.classList.toggle("active", b === btn));
        loadDetail();
      });
    });

    document.querySelectorAll("#attrFilterToggle .toggle-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.attrFilter = btn.dataset.filter;
        document.querySelectorAll("#attrFilterToggle .toggle-btn").forEach((b) => b.classList.toggle("active", b === btn));
        if (state.data) renderAttributes(state.data);
      });
    });

    $("btnSampleAC").addEventListener("click", async () => {
      const btn = $("btnSampleAC");
      btn.disabled = true;
      btn.textContent = "采空调中…";
      try {
        const { ok, body } = await apiFetch("/api/ac/sample", { method: "POST" });
        if (ok) {
          const s = body.sample || {};
          showToast(`空调采样完成：${s.power_on ? s.mode_name : "关机"} · 室内 ${fmtNum(s.indoor_temp, 1)}°C · ${fmtNum(s.realtime_power_w, 0)} W`, "ok");
        } else {
          showToast(body.message || "空调采样失败", "err");
        }
        await loadDetail();
      } finally {
        btn.disabled = false;
        btn.textContent = "立即采空调";
      }
    });

    attachHover("acPowerChart", "acPowerTooltip", "power", renderPowerChart, (hit) => {
      const p = hit.p;
      return `
        <div class="tt-time">${esc(fmtShortTime(p.sampled_at))}</div>
        <div class="tt-row"><span>状态</span><strong>${esc(p.power_on ? "开机 · " + (p.mode_name || "") : "关机")}</strong></div>
        <div class="tt-row"><span>实时功率</span><strong class="violet">${fmtNum(p.realtime_power_w, 0)} W</strong></div>
        ${p.total_energy_kwh != null ? `<div class="tt-row"><span>累计电量</span><strong class="amber">${fmtNum(p.total_energy_kwh, 2)} 度</strong></div>` : ""}
      `;
    });

    attachHover("acTempChart", "acTempTooltip", "temp", renderTempChart, (hit) => {
      const p = hit.p;
      return `
        <div class="tt-time">${esc(fmtShortTime(p.sampled_at))}</div>
        ${p.indoor_temp != null ? `<div class="tt-row"><span>室内温度</span><strong class="cyan">${fmtNum(p.indoor_temp, 1)}°C</strong></div>` : ""}
        ${p.target_temp != null ? `<div class="tt-row"><span>设定温度</span><strong class="amber">${fmtNum(p.target_temp, 1)}°C</strong></div>` : ""}
        ${p.outdoor_temp != null ? `<div class="tt-row"><span>室外温度</span><strong class="violet">${fmtNum(p.outdoor_temp, 1)}°C</strong></div>` : ""}
        ${p.indoor_temp != null && p.outdoor_temp != null ? `<div class="tt-row"><span>内外温差</span><strong>Δ ${fmtNum(Math.abs(p.indoor_temp - p.outdoor_temp), 1)}°C</strong></div>` : ""}
      `;
    });

    attachZoomPan("acPowerChart", "acPowerTooltip", "power", renderPowerChart);
    attachZoomPan("acTempChart", "acTempTooltip", "temp", renderTempChart);

    let resizeTimer = null;
    window.addEventListener("resize", () => {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        if (state.data) {
          renderPowerChart(state.data);
          renderTempChart(state.data);
        }
      }, 120);
    });
  }

  bindEvents();
  loadDetail();
  setInterval(() => {
    if (!document.hidden) loadDetail();
  }, 15000);
})();
