(() => {
  "use strict";

  const state = {
    range: "7d",
    rateMetric: "power",
    overlayAc: true,
    levelMetric: "balance",
    tableTab: "meter",
    userPickedMetric: false,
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

  function fmtHHMM(iso) {
    if (!iso) return "--";
    return iso.slice(11, 16);
  }

  function fmtDuration(sec) {
    if (!sec || sec <= 0) return "--";
    const m = Math.round(sec / 60);
    if (m < 60) return `${m} 分钟`;
    const h = Math.floor(m / 60);
    const rem = m % 60;
    return rem ? `${h}h ${rem}m` : `${h}h`;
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
    a.download = apiPath.includes("ac/") ? "midea-ac-samples.csv" : "power-meter-samples.csv";
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(blobUrl), 1000);
  });

  /* ---------------- SVG Arc Geometry ---------------- */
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

  /* ---------------- Data Loading ---------------- */
  async function loadOverview() {
    const { ok, body } = await apiFetch(`/api/overview?range=${encodeURIComponent(state.range)}`);
    if (!ok) {
      showToast("加载数据失败，请检查服务日志", "err");
      return;
    }
    state.data = body;

    if (!state.userPickedMetric) {
      const samples = body.samples || [];
      const hasPwr = samples.some((s) => s.power !== null) || body.stats?.current_power !== null;
      const hasBal = samples.some((s) => s.balance !== null) || body.stats?.current_balance !== null;
      state.rateMetric = hasPwr ? "power" : "balance";
      state.levelMetric = hasBal ? "balance" : "power";
      syncToggleButtons();
    }

    renderAll();
  }

  function syncToggleButtons() {
    document.querySelectorAll("#rateMetricToggle .toggle-btn").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.metric === state.rateMetric);
    });
    document.querySelectorAll("#levelMetricToggle .toggle-btn").forEach((btn) => {
      btn.classList.toggle("active", btn.dataset.metric === state.levelMetric);
    });
    document.querySelectorAll("#overlayAcToggle .toggle-btn").forEach((btn) => {
      btn.classList.toggle("active", (btn.dataset.overlay === "on") === state.overlayAc);
    });
    const legendAc = $("legendAcOverlay");
    if (legendAc) legendAc.classList.toggle("hidden", !state.overlayAc);
  }

  /* ---------------- Master Render ---------------- */
  function renderAll() {
    const d = state.data;
    if (!d) return;
    renderHeaderAndBanner(d);
    renderFuelCard(d);
    renderGaugeAndLoadSplit(d);
    renderMiniThermostatCard(d);
    renderRateChart(d);
    renderBalanceChart(d);
    renderDailyChart(d);
    renderAlerts(d);
    renderSamplesTable(d);
    renderACTable(d);
    $("lastRefreshText").textContent = `数据更新于：${fmtShortTime(d.server_time)}`;
  }

  /* ---------------- Header & Setup Banner ---------------- */
  function renderHeaderAndBanner(d) {
    const badge = $("statusBadge");
    const banner = $("alertBanner");
    const cred = d.cred_status || {};
    const stats = d.stats || {};
    const alerts = d.config?.alerts || {};
    const intervalMin = d.config?.sampling?.interval_minutes ?? 90;

    $("samplingIntervalLabel").textContent = `每 ${intervalMin} 分钟采样`;
    updateNextSampleCountdown();

    if (!cred.configured) {
      badge.className = "pill pill-warn";
      badge.innerHTML = '<span class="pill-dot"></span>待配置凭据';
      banner.className = "banner banner-warn";
      banner.innerHTML = `
        <div class="banner-title">尚未检测到有效的抓包凭据文件</div>
        <div class="banner-body">${esc(cred.message || "")} · 路径 <code>${esc(cred.path)}</code></div>
      `;
      return;
    }

    if (stats.last_attempt_ok === false) {
      const isAuth = stats.last_error_type === "auth_error";
      badge.className = "pill pill-err";
      badge.innerHTML = `<span class="pill-dot"></span>${isAuth ? "Token 过期" : "采样异常"}`;
      banner.className = "banner banner-err";
      banner.innerHTML = `
        <div class="banner-title">${isAuth ? "🔑 全房通 Token 已过期，请重新抓包更新 qf.cred.json" : "⚠️ 最近一次电表采样失败"}</div>
        <div class="banner-body">时间：${esc(fmtShortTime(stats.last_attempt_at))} · 详情：${esc(stats.last_error_message || "")}</div>
      `;
      return;
    }

    const rateHot =
      (alerts.max_balance_rate_per_hour != null && stats.latest_balance_rate != null && stats.latest_balance_rate > alerts.max_balance_rate_per_hour) ||
      (alerts.max_power_rate_per_hour != null && stats.latest_power_rate != null && stats.latest_power_rate > alerts.max_power_rate_per_hour);

    if (rateHot) {
      badge.className = "pill pill-err";
      badge.innerHTML = '<span class="pill-dot"></span>用电超限';
    } else if (stats.total_samples === 0) {
      badge.className = "pill pill-muted";
      badge.innerHTML = '<span class="pill-dot"></span>等待采样';
    } else {
      badge.className = "pill pill-ok";
      badge.innerHTML = '<span class="pill-dot pulse"></span>运行正常';
    }
    banner.className = "banner hidden";
    banner.innerHTML = "";
  }

  function updateNextSampleCountdown() {
    const d = state.data;
    if (!d?.stats?.next_sample_ts) return;
    const nowSec = Math.floor(Date.now() / 1000);
    const diff = d.stats.next_sample_ts - nowSec;
    const slotStr = fmtHHMM(d.stats.next_sample_at);
    if (diff <= 0) {
      $("nextSampleInfo").textContent = `下次：${slotStr}（即将触发）`;
      return;
    }
    const mins = Math.ceil(diff / 60);
    const h = Math.floor(mins / 60);
    const m = mins % 60;
    const left = h > 0 ? `${h}h ${m}m` : `${m}m`;
    $("nextSampleInfo").textContent = `下次：${slotStr}（${left}后）`;
  }

  /* ---------------- Card A: Fuel Tank & Runway ---------------- */
  function renderFuelCard(d) {
    const s = d.stats || {};
    const meta = s.meter_meta || {};
    const alerts = d.config?.alerts || {};
    const price = meta.price != null ? Number(meta.price) : 0.8;
    const cutoffKwh = meta.cut_threshold_kwh != null ? Number(meta.cut_threshold_kwh) : 10;
    const warnKwh = alerts.low_power_threshold != null ? Number(alerts.low_power_threshold) : 20;

    $("fuelPriceBadge").textContent = meta.price != null ? `¥${fmtNum(price, 2)} / 度` : "预付费电表";

    const balEl = $("kpiBalance");
    if (s.current_balance != null) {
      balEl.textContent = fmtNum(s.current_balance, 2);
      const isLow = alerts.low_balance_threshold != null && s.current_balance < alerts.low_balance_threshold;
      balEl.className = `hero-number ${isLow ? "val-coral" : "val-cyan"}`;
    } else {
      balEl.textContent = "--";
      balEl.className = "hero-number";
    }

    $("kpiPower").textContent = s.current_power != null ? `${fmtNum(s.current_power, 2)} 度` : "-- 度";
    $("kpiMeterReportTime").textContent = meta.meter_reading_time
      ? `表计上报 ${String(meta.meter_reading_time).slice(5, 16)}`
      : s.last_ok_at
      ? `采样于 ${fmtShortTime(s.last_ok_at)}`
      : "等待上报";

    // Runway Fuel Bar (in kWh)
    const curKwh = s.current_power != null ? Number(s.current_power) : 0;
    const maxSeen = Math.max(
      ...(d.samples || []).map((x) => Number(x.power || 0)),
      curKwh,
      warnKwh * 2,
      60
    );
    const tankCap = Math.ceil((maxSeen * 1.15) / 10) * 10;
    const pct = (v) => Math.max(0, Math.min(100, (v / tankCap) * 100));

    const cutPct = pct(cutoffKwh);
    const warnPct = pct(Math.max(warnKwh, cutoffKwh));
    const curPct = pct(curKwh);

    $("fuelZoneCutoff").style.width = `${cutPct}%`;
    $("fuelZoneWarn").style.left = `${cutPct}%`;
    $("fuelZoneWarn").style.width = `${Math.max(0, warnPct - cutPct)}%`;

    const fillEl = $("fuelBarFill");
    fillEl.style.width = `${curPct}%`;
    fillEl.className = "fuel-bar-fill" + (curKwh <= cutoffKwh ? " is-low" : curKwh <= warnKwh ? " is-warn" : "");

    $("fuelLblCutoff").textContent = `断电 ${cutoffKwh} 度`;
    $("fuelLblWarn").textContent = `预警 ${warnKwh} 度`;
    $("fuelLblCurrent").textContent = s.current_power != null ? `当前 ${fmtNum(curKwh, 1)} / ${tankCap} 度` : "--";

    // Micro stats row
    if (s.current_power != null) {
      const safeKwh = Math.max(0, curKwh - cutoffKwh);
      $("microSafeRemain").textContent = `${fmtNum(safeKwh, 1)} 度`;
      $("microSafeRemain").style.color = safeKwh < 10 ? "var(--coral)" : "var(--green)";
      $("microSafeRemainSub").textContent = `折合 ¥${fmtNum(safeKwh * price, 2)}`;
    } else {
      $("microSafeRemain").textContent = "--";
      $("microSafeRemainSub").textContent = "--";
    }

    if (s.estimated_days_left != null) {
      // Also estimate days to cutoff if avg_daily_power exists
      const safeKwh = s.current_power != null ? Math.max(0, curKwh - cutoffKwh) : null;
      const daysToCutoff = safeKwh != null && s.avg_daily_power > 0.05 ? safeKwh / s.avg_daily_power : s.estimated_days_left;
      $("microEstDays").textContent = `约 ${fmtNum(daysToCutoff, 1)} 天`;
      $("microEstDays").style.color = daysToCutoff < 2 ? "var(--coral)" : daysToCutoff < 5 ? "var(--amber-bright)" : "var(--cyan)";
      const avgParts = [];
      if (s.avg_daily_power != null) avgParts.push(`${fmtNum(s.avg_daily_power, 1)}度/天`);
      if (s.avg_daily_balance != null) avgParts.push(`¥${fmtNum(s.avg_daily_balance, 1)}/天`);
      $("microAvgDaily").textContent = avgParts.join(" · ") || "按近7天均值";
    } else {
      $("microEstDays").textContent = "--";
      $("microAvgDaily").textContent = "待更多样本";
    }

    $("microMeterDay").textContent = meta.day_usage_kwh != null ? `今日 ${fmtNum(meta.day_usage_kwh, 1)} 度` : (s.consumed_24h_power != null ? `24h ${fmtNum(s.consumed_24h_power, 1)} 度` : "--");
    $("microMeterMonth").textContent = meta.month_usage_kwh != null ? `本月 ${fmtNum(meta.month_usage_kwh, 1)} 度` : "--";
  }

  /* ---------------- Card B: Radial Speedometer Gauge + Load Split ---------------- */
  function renderGaugeAndLoadSplit(d) {
    const s = d.stats || {};
    const ac = d.ac_stats || {};
    const alerts = d.config?.alerts || {};
    const usePower = state.rateMetric === "power";
    const curVal = usePower ? s.latest_power_rate : s.latest_balance_rate;
    const altVal = usePower ? s.latest_balance_rate : s.latest_power_rate;
    const thresh = usePower ? alerts.max_power_rate_per_hour : alerts.max_balance_rate_per_hour;
    const unit = usePower ? "度/h" : "元/h";
    const altUnit = usePower ? "元/h" : "度/h";

    const isHot = thresh != null && curVal != null && curVal > thresh;
    const isWarn = !isHot && thresh != null && curVal != null && curVal > thresh * 0.72;
    $("kpiRateCard").classList.toggle("alert-hot", isHot);

    const pill = $("rateStatusPill");
    if (curVal == null) {
      pill.className = "pill pill-muted";
      pill.textContent = "待采样";
    } else if (isHot) {
      pill.className = "pill pill-err";
      pill.textContent = "已超阈值!";
    } else if (isWarn) {
      pill.className = "pill pill-warn";
      pill.textContent = `阈值 ${Math.round((curVal / thresh) * 100)}%`;
    } else {
      pill.className = "pill pill-ok";
      pill.textContent = thresh ? `安全 · 阈值 ${Math.round((curVal / thresh) * 100)}%` : "运行正常";
    }

    // Draw Precision 220° SVG Arc Gauge
    const svg = $("rateGaugeSvg");
    const cx = 120, cy = 114, r = 84;
    const startDeg = -110, endDeg = 110;
    const sweepTotal = endDeg - startDeg;
    const maxScale = Math.max(
      thresh ? Number(thresh) * 1.35 : 2.0,
      curVal ? Number(curVal) * 1.25 : 0,
      1.0
    );
    const valToDeg = (v) => startDeg + Math.max(0, Math.min(1, v / maxScale)) * sweepTotal;

    const curDeg = curVal != null ? valToDeg(curVal) : startDeg;
    const threshDeg = thresh != null ? valToDeg(Number(thresh)) : null;

    // Generate subtle radial ticks
    let ticksHtml = "";
    for (let i = 0; i <= 20; i++) {
      const deg = startDeg + (i / 20) * sweepTotal;
      const major = i % 5 === 0;
      const p1 = polarToXY(cx, cy, r + (major ? 10 : 7), deg);
      const p2 = polarToXY(cx, cy, r + 14, deg);
      ticksHtml += `<line x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}" stroke="${major ? "rgba(148,163,184,0.42)" : "rgba(148,163,184,0.18)"}" stroke-width="${major ? 1.5 : 1}" />`;
    }

    let threshMarkerHtml = "";
    if (threshDeg != null) {
      const tp1 = polarToXY(cx, cy, r - 10, threshDeg);
      const tp2 = polarToXY(cx, cy, r + 16, threshDeg);
      const tlbl = polarToXY(cx, cy, r + 26, threshDeg);
      threshMarkerHtml = `
        <line x1="${tp1.x.toFixed(1)}" y1="${tp1.y.toFixed(1)}" x2="${tp2.x.toFixed(1)}" y2="${tp2.y.toFixed(1)}" stroke="#fb7185" stroke-width="2.2" stroke-linecap="round" />
        <text x="${tlbl.x.toFixed(1)}" y="${tlbl.y.toFixed(1)}" fill="#fb7185" font-size="9.5" font-weight="600" text-anchor="middle" dominant-baseline="middle">限 ${fmtNum(thresh, 1)}</text>
      `;
    }

    const activeColor = isHot ? "#fb7185" : isWarn ? "#f59e0b" : "#38bdf8";
    const activeArc =
      curVal != null && curVal > 0.001
        ? `<path d="${describeArc(cx, cy, r, startDeg, Math.max(startDeg + 1, curDeg))}" fill="none" stroke="url(#rateGrad)" stroke-width="11" stroke-linecap="round" filter="url(#glowCyan)" />`
        : "";
    const tip = polarToXY(cx, cy, r, curDeg);
    const tipDot =
      curVal != null
        ? `<circle cx="${tip.x.toFixed(1)}" cy="${tip.y.toFixed(1)}" r="5.5" fill="#ffffff" stroke="${activeColor}" stroke-width="3" />`
        : "";

    svg.innerHTML = `
      <defs>
        <linearGradient id="rateGrad" x1="0%" y1="100%" x2="100%" y2="0%">
          <stop offset="0%" stop-color="#34d399" />
          <stop offset="50%" stop-color="#38bdf8" />
          <stop offset="82%" stop-color="#f59e0b" />
          <stop offset="100%" stop-color="#fb7185" />
        </linearGradient>
        <filter id="glowCyan" x="-25%" y="-25%" width="150%" height="150%">
          <feGaussianBlur stdDeviation="3.2" result="blur" />
          <feMerge><feMergeNode in="blur" /><feMergeNode in="SourceGraphic" /></feMerge>
        </filter>
      </defs>
      ${ticksHtml}
      <path d="${describeArc(cx, cy, r, startDeg, endDeg)}" fill="none" stroke="rgba(148,163,184,0.13)" stroke-width="11" stroke-linecap="round" />
      ${activeArc}
      ${threshMarkerHtml}
      ${tipDot}
      <text x="${cx}" y="${cy - 8}" fill="${curVal != null ? activeColor : "#94a3b8"}" font-size="31" font-weight="700" text-anchor="middle" class="tabular">${curVal != null ? fmtNum(curVal, 2) : "--"}</text>
      <text x="${cx}" y="${cy + 14}" fill="#94a3b8" font-size="11.5" font-weight="500" text-anchor="middle">${unit}${altVal != null ? " · " + fmtNum(altVal, 2) + " " + altUnit : ""}</text>
      <text x="${cx}" y="${cy + 31}" fill="#64748b" font-size="10.5" text-anchor="middle">${s.peak_24h_power_rate != null ? "24h 峰值 " + fmtNum(usePower ? s.peak_24h_power_rate : s.peak_24h_balance_rate, 2) + " " + unit : "等待更多区间"}</text>
    `;

    // Live Load Split Bar (Total W = AC W + Other W)
    const totalW = s.latest_power_rate != null ? Math.round(s.latest_power_rate * 1000) : null;
    const acW = ac.realtime_power_w != null ? Math.round(ac.realtime_power_w) : null;

    if (totalW != null && totalW > 0) {
      $("loadSplitTotal").textContent = `全屋约 ${totalW} W`;
      if (acW != null) {
        const clampedAc = Math.min(acW, totalW);
        const otherW = Math.max(0, totalW - acW);
        const acPct = Math.round((clampedAc / totalW) * 100);
        $("loadSegAc").style.width = `${acPct}%`;
        $("loadSegOther").style.width = `${100 - acPct}%`;
        $("loadAcVal").textContent = `${acW} W (${acPct}%)`;
        $("loadOtherVal").textContent = `${otherW} W (${100 - acPct}%)`;
      } else {
        $("loadSegAc").style.width = "0%";
        $("loadSegOther").style.width = "100%";
        $("loadAcVal").textContent = "--";
        $("loadOtherVal").textContent = `${totalW} W`;
      }
    } else if (acW != null) {
      $("loadSplitTotal").textContent = `空调 ${acW} W`;
      $("loadSegAc").style.width = "100%";
      $("loadSegOther").style.width = "0%";
      $("loadAcVal").textContent = `${acW} W`;
      $("loadOtherVal").textContent = "待全屋速率";
    } else {
      $("loadSplitTotal").textContent = "--";
      $("loadSegAc").style.width = "0%";
      $("loadSegOther").style.width = "0%";
      $("loadAcVal").textContent = "--";
      $("loadOtherVal").textContent = "--";
    }
  }

  /* ---------------- Card C: Mini Thermostat Widget ---------------- */
  function renderMiniThermostatCard(d) {
    const cfg = d.ac_config_status || {};
    const ac = d.ac_stats || {};
    const card = $("thermoCard");

    $("thermoName").textContent = ac.device_name || cfg.name || "美的空调";

    const isOn = ac.power_on === true;
    const isHeat = isOn && ac.mode === 4;
    const isCool = isOn && ac.mode === 2;

    card.classList.remove("mode-cool", "mode-off");
    if (!isOn) card.classList.add("mode-off");
    else if (isCool) card.classList.add("mode-cool");

    const accent = !isOn ? "#64748b" : isHeat ? "#f59e0b" : isCool ? "#38bdf8" : "#34d399";
    const glow = !isOn ? "rgba(100,116,139,0.2)" : isHeat ? "rgba(245,158,11,0.45)" : isCool ? "rgba(56,189,248,0.45)" : "rgba(52,211,153,0.4)";

    const svg = $("miniThermoSvg");
    const cx = 90, cy = 90, r = 68;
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
      const p1 = polarToXY(cx, cy, r - (major ? 10 : 7), deg);
      const p2 = polarToXY(cx, cy, r - 3, deg);
      ticks += `<line x1="${p1.x.toFixed(1)}" y1="${p1.y.toFixed(1)}" x2="${p2.x.toFixed(1)}" y2="${p2.y.toFixed(1)}" stroke="${major ? "rgba(148,163,184,0.35)" : "rgba(148,163,184,0.13)"}" stroke-width="1.2" />`;
    }

    const activeArc =
      isOn && targetT != null
        ? `<path d="${describeArc(cx, cy, r, startDeg, Math.max(startDeg + 2, targetDeg))}" fill="none" stroke="${accent}" stroke-width="8" stroke-linecap="round" style="filter: drop-shadow(0 0 6px ${glow});" />`
        : "";

    let indoorDot = "";
    if (indoorDeg != null) {
      const ip = polarToXY(cx, cy, r, indoorDeg);
      indoorDot = `<circle cx="${ip.x.toFixed(1)}" cy="${ip.y.toFixed(1)}" r="4.8" fill="#ffffff" stroke="#38bdf8" stroke-width="2.5" />`;
    }

    const modeBadgeText = !cfg.configured
      ? "未配置"
      : ac.last_attempt_ok === false && ac.total_samples === 0
      ? "离线"
      : isOn
      ? `${isHeat ? "🔥 " : isCool ? "❄️ " : ""}${ac.mode_name || "运行"}`
      : ac.power_on === false
      ? "已关机"
      : "待采样";

    svg.innerHTML = `
      <circle cx="${cx}" cy="${cy}" r="${r - 14}" fill="rgba(6,9,15,0.62)" stroke="rgba(148,163,184,0.12)" stroke-width="1" />
      <path d="${describeArc(cx, cy, r, startDeg, endDeg)}" fill="none" stroke="rgba(148,163,184,0.14)" stroke-width="8" stroke-linecap="round" />
      ${ticks}
      ${activeArc}
      ${indoorDot}
      <text x="${cx}" y="${cy - 18}" fill="${accent}" font-size="11.5" font-weight="650" text-anchor="middle">${esc(modeBadgeText)}</text>
      <text x="${cx}" y="${cy + 10}" fill="#f8fafc" font-size="31" font-weight="700" text-anchor="middle" class="tabular">${targetT != null ? fmtNum(targetT, 1) + "°" : "--"}</text>
      <text x="${cx}" y="${cy + 28}" fill="#94a3b8" font-size="11" text-anchor="middle">室内 ${indoorT != null ? fmtNum(indoorT, 1) + "°C" : "--"}</text>
      <text x="${cx}" y="${cy + 58}" fill="#64748b" font-size="10" text-anchor="middle">${ac.fan_speed != null && isOn ? "风速 " + ac.fan_speed + "%" : (ac.ip_address || "")}</text>
    `;

    $("thermoPower").textContent = ac.realtime_power_w != null ? `${fmtNum(ac.realtime_power_w, 0)} W` : "--";
    $("thermoOutdoor").textContent = ac.outdoor_temp != null ? `${fmtNum(ac.outdoor_temp, 1)}°C` : "--";
    $("thermoEnergy").textContent = ac.total_energy_kwh != null ? `${fmtNum(ac.total_energy_kwh, 1)} 度` : "--";
  }

  /* ---------------- HiDPI Canvas & Smooth Curve Helpers ---------------- */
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
    else if (norm <= 2.5) nice = 2.5;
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
      ctx.fillText(val >= 100 ? val.toFixed(0) : val.toFixed(2), pad.left - 9, y);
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
    const ttW = tooltipEl.offsetWidth || 220;
    const ttH = tooltipEl.offsetHeight || 110;
    let left = px + 16;
    if (left + ttW > wrapW - 8) left = px - ttW - 16;
    if (left < 8) left = 8;
    let top = py - ttH / 2;
    if (top < 8) top = 8;
    if (top + ttH > wrapEl.clientHeight - 8) top = wrapEl.clientHeight - ttH - 8;
    tooltipEl.style.left = `${left}px`;
    tooltipEl.style.top = `${top}px`;
  }

  function findNearestAC(acSamples, ts, maxGapSec = 3600) {
    if (!acSamples?.length) return null;
    let best = null;
    let bestDist = Infinity;
    for (const a of acSamples) {
      const dist = Math.abs(a.ts - ts);
      if (dist < bestDist) {
        bestDist = dist;
        best = a;
      }
    }
    return bestDist <= maxGapSec ? best : null;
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

  function buildTimeTicks(minTs, maxTs, xAt, count = 6) {
    const span = maxTs - minTs;
    if (span <= 0) {
      const dt = new Date(minTs * 1000);
      const hh = String(dt.getHours()).padStart(2, "0");
      const mm = String(dt.getMinutes()).padStart(2, "0");
      return [{ x: xAt(minTs), text: `${hh}:${mm}` }];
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
      const text = showDate ? `${mm}/${dd} ${hh}:${mi}` : `${hh}:${mi}`;
      labels.push({ x: xAt(ts), text });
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

      // Draw date pill inside each visible day band if wide enough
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

    // Account for server-side downsampling (max 450 pts) so normal intervals aren't split into slivers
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

  /* ---------------- Chart 1: Dual-Layer Correlated Rate × AC Power ---------------- */
  function renderRateChart(d, hoverIndex = -1) {
    const canvas = $("rateChart");
    const emptyEl = $("rateEmpty");
    const metric = state.rateMetric;
    const field = metric === "power" ? "power_rate_per_hour" : "balance_rate_per_hour";
    const unit = metric === "power" ? "度/h (kW)" : "元/h";
    const price = Number(d.stats?.meter_meta?.price || 0.8);
    const alerts = d.config?.alerts || {};
    const threshold = metric === "power" ? alerts.max_power_rate_per_hour : alerts.max_balance_rate_per_hour;

    const points = (d.samples || []).filter((s) => !s.is_recharge && s[field] !== null && s[field] !== undefined);
    const acRaw = (d.ac_samples || []).filter((a) => a.realtime_power_w != null);
    state.charts.rate = { points, acRaw, metric, field, unit, threshold, price };

    if (!points.length) {
      prepareCanvas(canvas);
      emptyEl.classList.remove("hidden");
      return;
    }
    emptyEl.classList.add("hidden");

    const { ctx, width, height } = prepareCanvas(canvas);
    const pad = { top: 26, right: 20, bottom: 30, left: 56 };
    const plotW = width - pad.left - pad.right;
    const plotH = height - pad.top - pad.bottom;

    const acToSameUnit = (w) => (metric === "power" ? w / 1000 : (w / 1000) * price);

    // Use real time scale so meter bars & AC curve align chronologically + support zoom/pan!
    const allTs = points.map((p) => p.ts);
    if (state.overlayAc && acRaw.length) {
      acRaw.forEach((a) => {
        if (a.ts >= points[0].ts - 3600 && a.ts <= points[points.length - 1].ts + 3600) {
          allTs.push(a.ts);
        }
      });
    }
    const dataMinTs = Math.min(...allTs);
    const dataMaxTs = Math.max(...allTs);
    const { minTs, maxTs, isZoomed } = getChartWindow("rate", dataMinTs, dataMaxTs);
    syncZoomResetButton(canvas, "rate", renderRateChart, isZoomed);

    const visPoints = points.filter((p) => p.ts >= minTs && p.ts <= maxTs);
    const visAc = acRaw.filter((a) => a.ts >= minTs && a.ts <= maxTs);
    const yBasisMeter = visPoints.length ? visPoints : points;
    const yBasisAc = visAc.length ? visAc : acRaw;

    const maxMeter = Math.max(...yBasisMeter.map((p) => Number(p[field])), 0);
    const maxAc = state.overlayAc && yBasisAc.length ? Math.max(...yBasisAc.map((a) => acToSameUnit(Number(a.realtime_power_w)))) : 0;
    const rawTop = Math.max(maxMeter * 1.2, maxAc * 1.25, threshold != null ? Number(threshold) * 1.15 : 0, 0.4);
    const yMin = 0;
    const yMax = niceMax(rawTop);

    const tsSpan = maxTs - minTs;
    const sidePad = isZoomed ? 12 : Math.min(34, plotW * 0.08);
    const usableW = Math.max(20, plotW - sidePad * 2);
    const xAtTs = (ts) =>
      tsSpan > 0
        ? pad.left + sidePad + ((ts - minTs) / tsSpan) * usableW
        : pad.left + plotW / 2;
    const yAt = (v) => pad.top + plotH * (1 - (v - yMin) / Math.max(yMax - yMin, 0.001));

    state.charts.rate.viewport = {
      pad,
      plotW,
      plotH,
      sidePad,
      usableW,
      minTs,
      maxTs,
      dataMinTs,
      dataMaxTs,
    };

    const acIntervalSec = d.config?.sampling?.ac_interval_seconds ?? 30;
    drawDayHighlights(ctx, pad, plotW, plotH, minTs, maxTs, xAtTs);
    drawAcStateBands(ctx, pad, plotW, plotH, minTs, maxTs, xAtTs, d.ac_samples || [], acIntervalSec);

    const xLabels = buildTimeTicks(minTs, maxTs, xAtTs, 6);
    drawGridAndAxes(ctx, pad, plotW, plotH, yMin, yMax, unit, xLabels);

    // Compute clean bar width avoiding overlap
    const gapBasis = visPoints.length >= 2 ? visPoints : points;
    let minGapPx = plotW / Math.max(gapBasis.length, 1);
    for (let i = 1; i < gapBasis.length; i++) {
      const gap = xAtTs(gapBasis[i].ts) - xAtTs(gapBasis[i - 1].ts);
      if (gap > 2 && gap < minGapPx) minGapPx = gap;
    }
    const barW = Math.max(6, Math.min(34, minGapPx * 0.56));

    // Layer 1: Electric Meter Rate Bars (clipped inside plot area)
    ctx.save();
    ctx.beginPath();
    ctx.rect(pad.left, pad.top, plotW, plotH);
    ctx.clip();

    const coords = [];
    for (let i = 0; i < points.length; i++) {
      const p = points[i];
      const v = Number(p[field]);
      const cx = xAtTs(p.ts);
      const y = yAt(v);
      const h = Math.max(3, pad.top + plotH - y);
      const over = threshold != null && v > Number(threshold);
      const active = coords.length === hoverIndex;

      if (cx >= pad.left - barW && cx <= pad.left + plotW + barW) {
        const barGrad = ctx.createLinearGradient(0, y, 0, pad.top + plotH);
        if (over) {
          barGrad.addColorStop(0, active ? "#fda4af" : "rgba(251, 113, 133, 0.92)");
          barGrad.addColorStop(1, "rgba(225, 29, 72, 0.25)");
        } else {
          barGrad.addColorStop(0, active ? "#7dd3fc" : "rgba(56, 189, 248, 0.78)");
          barGrad.addColorStop(1, "rgba(14, 165, 233, 0.16)");
        }
        ctx.fillStyle = barGrad;
        ctx.beginPath();
        const r = Math.min(6, barW / 2, h / 2);
        ctx.roundRect(cx - barW / 2, y, barW, h, [r, r, 0, 0]);
        ctx.fill();

        // Subtle top cap highlight
        ctx.fillStyle = over ? "#fda4af" : "#7dd3fc";
        ctx.fillRect(cx - barW / 2 + 2, y, Math.max(2, barW - 4), 2);
      }

      if (cx >= pad.left - 4 && cx <= pad.left + plotW + 4) {
        const nearAc = findNearestAC(acRaw, p.ts);
        coords.push({ x: cx, y, p, v, over, nearAc });
      }
    }
    ctx.restore();
    state.charts.rate.coords = coords;

    // Layer 2: Synchronized AC Power Monotone Curve Overlay (split across offline gaps)
    if (state.overlayAc && acRaw.length) {
      const acVisible = acRaw.filter((a) => a.ts >= minTs - 1800 && a.ts <= maxTs + 1800);
      const acPts = acVisible.map((a) => ({
        x: xAtTs(a.ts),
        y: yAt(acToSameUnit(Number(a.realtime_power_w))),
        ts: a.ts,
        a,
      }));
      const acIntervalSec = d.config?.sampling?.ac_interval_seconds ?? 30;
      const segments = splitByTimeGap(acPts, Math.max(acIntervalSec * 6, 300));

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
          const acGrad = ctx.createLinearGradient(0, pad.top, 0, pad.top + plotH);
          acGrad.addColorStop(0, "rgba(167, 139, 250, 0.28)");
          acGrad.addColorStop(1, "rgba(167, 139, 250, 0.02)");
          ctx.fillStyle = acGrad;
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
          ctx.shadowColor = "rgba(167, 139, 250, 0.5)";
          ctx.shadowBlur = 7;
          ctx.beginPath();
          traceSmoothPath(ctx, seg);
          ctx.stroke();
          ctx.restore();
        }
      });
      ctx.restore();

      ctx.save();
      ctx.beginPath();
      ctx.rect(pad.left, pad.top, plotW, plotH);
      ctx.clip();
      acPts.forEach((pt) => {
        ctx.fillStyle = "#ddd6fe";
        ctx.beginPath();
        ctx.arc(pt.x, pt.y, 3.2, 0, Math.PI * 2);
        ctx.fill();
        ctx.strokeStyle = "#0f1624";
        ctx.lineWidth = 1.4;
        ctx.stroke();
      });
      ctx.restore();
    }

    // Threshold line
    if (threshold != null && Number(threshold) > 0) {
      const ty = yAt(Number(threshold));
      ctx.save();
      ctx.strokeStyle = "rgba(251, 113, 133, 0.9)";
      ctx.lineWidth = 1.5;
      ctx.setLineDash([6, 4]);
      ctx.beginPath();
      ctx.moveTo(pad.left, ty);
      ctx.lineTo(pad.left + plotW, ty);
      ctx.stroke();
      ctx.restore();

      ctx.fillStyle = "#fb7185";
      ctx.font = '600 11px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
      ctx.textAlign = "right";
      ctx.textBaseline = "bottom";
      ctx.fillText(`飞书告警线 ${fmtNum(threshold, 2)} ${metric === "power" ? "度/h" : "元/h"}`, pad.left + plotW - 4, ty - 5);
    }

    if (hoverIndex >= 0 && coords[hoverIndex]) {
      const c = coords[hoverIndex];
      ctx.save();
      ctx.strokeStyle = "rgba(226, 232, 240, 0.32)";
      ctx.setLineDash([3, 3]);
      ctx.beginPath();
      ctx.moveTo(c.x, pad.top);
      ctx.lineTo(c.x, pad.top + plotH);
      ctx.stroke();
      ctx.restore();
    }
  }

  /* ---------------- Chart 2: Balance / Power Smooth Trend ---------------- */
  function renderBalanceChart(d, hoverIndex = -1) {
    const canvas = $("balanceChart");
    const emptyEl = $("balanceEmpty");
    const metric = state.levelMetric;
    const field = metric === "power" ? "power" : "balance";
    const unit = metric === "power" ? "度" : "元";
    const price = Number(d.stats?.meter_meta?.price || 0.8);
    const alerts = d.config?.alerts || {};
    const lowThresh = metric === "power" ? alerts.low_power_threshold : alerts.low_balance_threshold;
    const cutKwh = d.stats?.meter_meta?.cut_threshold_kwh;
    const cutThresh = cutKwh != null ? (metric === "power" ? Number(cutKwh) : Number(cutKwh) * price) : null;

    const points = (d.samples || []).filter((s) => s[field] !== null && s[field] !== undefined);
    state.charts.balance = { points, metric, field, unit, lowThresh };

    if (!points.length) {
      prepareCanvas(canvas);
      emptyEl.classList.remove("hidden");
      return;
    }
    emptyEl.classList.add("hidden");

    const { ctx, width, height } = prepareCanvas(canvas);
    const pad = { top: 24, right: 18, bottom: 28, left: 54 };
    const plotW = width - pad.left - pad.right;
    const plotH = height - pad.top - pad.bottom;

    const dataMinTs = points[0].ts;
    const dataMaxTs = points[points.length - 1].ts;
    const { minTs, maxTs, isZoomed } = getChartWindow("balance", dataMinTs, dataMaxTs);
    syncZoomResetButton(canvas, "balance", renderBalanceChart, isZoomed);

    const visPoints = points.filter((p) => p.ts >= minTs && p.ts <= maxTs);
    const vals = (visPoints.length ? visPoints : points).map((p) => Number(p[field]));
    let minV = Math.min(...vals);
    let maxV = Math.max(...vals);
    if (lowThresh != null) minV = Math.min(minV, Number(lowThresh) * 0.9);
    if (cutThresh != null) minV = Math.min(minV, Number(cutThresh) * 0.85);
    const span = Math.max(maxV - minV, 3);
    const yMin = Math.max(0, Math.floor((minV - span * 0.1) * 10) / 10);
    const yMax = Math.ceil((maxV + span * 0.12) * 10) / 10;

    const tsSpan = maxTs - minTs;
    const xAt = (ts, idx = 0) =>
      tsSpan > 0 ? pad.left + ((ts - minTs) / tsSpan) * plotW : pad.left + (points.length === 1 ? plotW / 2 : (idx / (points.length - 1)) * plotW);
    const yAt = (v) => pad.top + plotH * (1 - (v - yMin) / Math.max(yMax - yMin, 0.001));

    state.charts.balance.viewport = {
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

    const acIntervalSec = d.config?.sampling?.ac_interval_seconds ?? 30;
    drawDayHighlights(ctx, pad, plotW, plotH, minTs, maxTs, xAt);
    drawAcStateBands(ctx, pad, plotW, plotH, minTs, maxTs, xAt, d.ac_samples || [], acIntervalSec);

    const xLabels = buildTimeTicks(minTs, maxTs, xAt, 5);
    drawGridAndAxes(ctx, pad, plotW, plotH, yMin, yMax, unit, xLabels);

    const allCoords = points.map((p, idx) => ({
      x: xAt(p.ts, idx),
      y: yAt(Number(p[field])),
      p,
      v: Number(p[field]),
    }));
    const coords = allCoords.filter((c) => c.x >= pad.left - 4 && c.x <= pad.left + plotW + 4);
    state.charts.balance.coords = coords;

    const accent = metric === "power" ? "#f59e0b" : "#38bdf8";
    const fillTop = metric === "power" ? "rgba(245, 158, 11, 0.28)" : "rgba(56, 189, 248, 0.28)";

    ctx.save();
    ctx.beginPath();
    ctx.rect(pad.left, pad.top, plotW, plotH);
    ctx.clip();
    if (allCoords.length > 1) {
      const grad = ctx.createLinearGradient(0, pad.top, 0, pad.top + plotH);
      grad.addColorStop(0, fillTop);
      grad.addColorStop(1, "rgba(6, 9, 15, 0)");
      ctx.fillStyle = grad;
      ctx.beginPath();
      ctx.moveTo(allCoords[0].x, pad.top + plotH);
      ctx.lineTo(allCoords[0].x, allCoords[0].y);
      traceSmoothPath(ctx, allCoords);
      ctx.lineTo(allCoords[allCoords.length - 1].x, pad.top + plotH);
      ctx.closePath();
      ctx.fill();

      ctx.save();
      ctx.strokeStyle = accent;
      ctx.lineWidth = 2.4;
      ctx.shadowColor = accent;
      ctx.shadowBlur = 7;
      ctx.beginPath();
      traceSmoothPath(ctx, allCoords);
      ctx.stroke();
      ctx.restore();
    }
    ctx.restore();

    const drawHLine = (val, color, label) => {
      if (val == null || val < yMin || val > yMax) return;
      const ty = yAt(val);
      ctx.save();
      ctx.strokeStyle = color;
      ctx.lineWidth = 1.2;
      ctx.setLineDash([5, 4]);
      ctx.beginPath();
      ctx.moveTo(pad.left, ty);
      ctx.lineTo(pad.left + plotW, ty);
      ctx.stroke();
      ctx.restore();

      ctx.fillStyle = color;
      ctx.font = '600 10.5px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
      ctx.textAlign = "right";
      ctx.textBaseline = "bottom";
      ctx.fillText(label, pad.left + plotW - 4, ty - 3);
    };

    drawHLine(lowThresh != null ? Number(lowThresh) : null, "rgba(245, 158, 11, 0.85)", `预警 ${fmtNum(lowThresh, 0)} ${unit}`);
    drawHLine(cutThresh, "rgba(251, 113, 133, 0.85)", `断电线 ${fmtNum(cutThresh, 0)} ${unit}`);

    coords.forEach((c, idx) => {
      if (c.p.is_recharge) {
        ctx.save();
        ctx.fillStyle = "#34d399";
        ctx.translate(c.x, c.y);
        ctx.rotate(Math.PI / 4);
        ctx.fillRect(-4.5, -4.5, 9, 9);
        ctx.restore();
      } else if (coords.length <= 40 || idx === hoverIndex) {
        ctx.fillStyle = idx === hoverIndex ? "#ffffff" : accent;
        ctx.beginPath();
        ctx.arc(c.x, c.y, idx === hoverIndex ? 5 : 2.8, 0, Math.PI * 2);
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

  /* ---------------- Chart 3: Daily Consumption ---------------- */
  function renderDailyChart(d, hoverIndex = -1) {
    const canvas = $("dailyChart");
    const emptyEl = $("dailyEmpty");
    const daily = d.daily || [];
    const usePower = state.rateMetric === "power" && daily.some((x) => x.power_consumed !== null);
    const field = usePower ? "power_consumed" : "balance_consumed";
    const unit = usePower ? "度/天" : "元/天";
    const valid = daily.filter((x) => x[field] !== null && x[field] !== undefined);
    state.charts.daily = { items: valid, field, unit };

    if (!valid.length) {
      prepareCanvas(canvas);
      emptyEl.classList.remove("hidden");
      return;
    }
    emptyEl.classList.add("hidden");

    const { ctx, width, height } = prepareCanvas(canvas);
    const pad = { top: 26, right: 16, bottom: 28, left: 48 };
    const plotW = width - pad.left - pad.right;
    const plotH = height - pad.top - pad.bottom;

    const maxV = Math.max(...valid.map((x) => Number(x[field])), 0.5);
    const yMax = niceMax(maxV * 1.2);
    const n = valid.length;
    const slotW = plotW / Math.max(n, 1);
    const barW = Math.max(12, Math.min(38, slotW * 0.52));
    const xAt = (i) => pad.left + slotW * (i + 0.5);
    const yAt = (v) => pad.top + plotH * (1 - v / yMax);

    const step = Math.max(1, Math.ceil(n / 6));
    const xLabels = [];
    for (let i = 0; i < n; i += step) {
      xLabels.push({ x: xAt(i), text: valid[i].date.slice(5) });
    }
    drawGridAndAxes(ctx, pad, plotW, plotH, 0, yMax, unit, xLabels);

    const coords = [];
    for (let i = 0; i < n; i++) {
      const item = valid[i];
      const v = Number(item[field]);
      const cx = xAt(i);
      const y = yAt(v);
      const h = Math.max(4, pad.top + plotH - y);

      const g = ctx.createLinearGradient(0, y, 0, pad.top + plotH);
      g.addColorStop(0, i === hoverIndex ? "#fde68a" : "#fbbf24");
      g.addColorStop(1, "rgba(245, 158, 11, 0.2)");
      ctx.fillStyle = g;
      ctx.beginPath();
      ctx.roundRect(cx - barW / 2, y, barW, h, [6, 6, 0, 0]);
      ctx.fill();

      if (n <= 10) {
        ctx.fillStyle = "#e2e8f0";
        ctx.font = '600 11px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
        ctx.textAlign = "center";
        ctx.textBaseline = "bottom";
        ctx.fillText(fmtNum(v, 1), cx, y - 4);
      }

      coords.push({ x: cx, y, item, v });
    }
    state.charts.daily.coords = coords;
  }

  /* ---------------- Alerts & Tables ---------------- */
  function renderAlerts(d) {
    const feishu = d.config?.feishu || {};
    $("feishuStatusDesc").textContent = !feishu.enabled
      ? "飞书推送已暂停（在设置中开启）"
      : feishu.configured
      ? `飞书通道已就绪 · ${feishu.mode === "feishu_app" ? "应用机器人" : "Webhook"}`
      : "未配置飞书凭据";

    const list = $("alertsList");
    const items = d.alerts || [];
    if (!items.length) {
      list.innerHTML = '<div class="empty-inline">暂无告警或测试推送记录</div>';
      return;
    }

    list.innerHTML = items
      .map((a) => {
        const tag = a.delivered
          ? '<span class="pill pill-ok">已送达</span>'
          : '<span class="pill pill-err">失败</span>';
        return `
          <div class="alert-item sev-${esc(a.severity)}">
            <div class="alert-item-head">
              <span class="alert-item-title">${esc(a.title)}</span>
              <span class="alert-item-time">${esc(fmtShortTime(a.created_at))} ${tag}</span>
            </div>
            <div class="alert-item-msg">${esc(a.message)}</div>
            <div class="alert-item-meta">${esc(a.delivery_detail || "")}</div>
          </div>
        `;
      })
      .join("");
  }

  function renderSamplesTable(d) {
    const rows = d.recent_samples || [];
    const alerts = d.config?.alerts || {};
    const maxRate = Math.max(
      ...rows.map((r) => Number(r.power_rate_per_hour || 0)),
      Number(alerts.max_power_rate_per_hour || 1.5),
      0.5
    );
    if (state.tableTab === "meter") {
      $("samplesMeta").textContent = `电表累计 ${d.stats?.total_samples ?? 0} 次有效采样 · 最近 ${rows.length} 条`;
      $("btnExportCsv").href = "/api/export.csv";
    }
    const tbody = $("samplesTableBody");
    if (!rows.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="empty-cell">暂无采样记录</td></tr>';
      return;
    }

    tbody.innerHTML = rows
      .map((r) => {
        const statusHtml = r.ok
          ? r.is_recharge
            ? '<span class="pill pill-ok">充值</span>'
            : '<span class="pill pill-ok">正常</span>'
          : `<span class="pill pill-err">${esc(r.error_type || "失败")}</span>`;

        let consumedHtml = "--";
        let consumedClass = "num";
        if (r.is_recharge) {
          consumedClass = "num recharge-cell";
          consumedHtml = `+¥${fmtNum(r.recharge_balance, 2)}`;
        } else if (r.power_consumed != null || r.balance_consumed != null) {
          consumedHtml = `${r.power_consumed != null ? fmtNum(r.power_consumed, 2) + "度" : ""}${r.balance_consumed != null ? " · ¥" + fmtNum(r.balance_consumed, 2) : ""}`;
        }

        const hot = alerts.max_power_rate_per_hour != null && r.power_rate_per_hour != null && r.power_rate_per_hour > alerts.max_power_rate_per_hour;
        const barPct = r.power_rate_per_hour != null ? Math.min(100, Math.round((r.power_rate_per_hour / maxRate) * 100)) : 0;
        const rateHtml =
          r.power_rate_per_hour != null
            ? `<span class="cell-bar-wrap"><span class="cell-mini-bar"><span class="cell-mini-fill ${hot ? "is-hot" : ""}" style="width:${barPct}%"></span></span>${fmtNum(r.power_rate_per_hour, 2)} 度/h</span>`
            : "--";

        return `
          <tr>
            <td>${esc(fmtShortTime(r.sampled_at))}</td>
            <td>${statusHtml}</td>
            <td class="num">${r.balance != null ? "¥" + fmtNum(r.balance, 2) : "--"}</td>
            <td class="num">${r.power != null ? fmtNum(r.power, 2) + " 度" : "--"}</td>
            <td class="${consumedClass}">${esc(consumedHtml)}</td>
            <td class="num ${hot ? "rate-hot" : ""}">${rateHtml}</td>
            <td><span class="pill pill-muted">${esc(r.source)}</span></td>
          </tr>
        `;
      })
      .join("");
  }

  function renderACTable(d) {
    const rows = d.recent_ac_samples || [];
    const maxW = Math.max(...rows.map((r) => Number(r.realtime_power_w || 0)), 1000);
    if (state.tableTab === "ac") {
      $("samplesMeta").textContent = `空调累计 ${d.ac_stats?.total_samples ?? 0} 次有效采样 · 最近 ${rows.length} 条`;
      $("btnExportCsv").href = "/api/ac/export.csv";
    }
    const tbody = $("acTableBody");
    if (!rows.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="empty-cell">暂无空调采样记录</td></tr>';
      return;
    }

    tbody.innerHTML = rows
      .map((r) => {
        const statusHtml = r.ok ? '<span class="pill pill-ok">正常</span>' : `<span class="pill pill-err">${esc(r.error_type || "失败")}</span>`;
        const modeTxt = r.ok ? (r.power_on ? `${r.mode_name || "开机"}` : "关机") : "--";
        const temps = r.ok
          ? `${r.target_temp != null ? fmtNum(r.target_temp, 0) + "°" : "--"} / ${r.indoor_temp != null ? fmtNum(r.indoor_temp, 1) + "°" : "--"} / ${r.outdoor_temp != null ? fmtNum(r.outdoor_temp, 1) + "°" : "--"}`
          : "--";
        const wPct = r.realtime_power_w != null ? Math.min(100, Math.round((r.realtime_power_w / maxW) * 100)) : 0;
        const pwrHtml =
          r.realtime_power_w != null
            ? `<span class="cell-bar-wrap"><span class="cell-mini-bar"><span class="cell-mini-fill is-violet" style="width:${wPct}%"></span></span>${fmtNum(r.realtime_power_w, 0)} W</span>`
            : "--";

        return `
          <tr>
            <td>${esc(fmtShortTime(r.sampled_at))}</td>
            <td>${statusHtml}</td>
            <td>${esc(modeTxt)}</td>
            <td class="num">${esc(temps)}</td>
            <td class="num">${pwrHtml}</td>
            <td class="num">${r.total_energy_kwh != null ? fmtNum(r.total_energy_kwh, 2) + " 度" : "--"}</td>
            <td><span class="pill pill-muted">${esc(r.source)}</span></td>
          </tr>
        `;
      })
      .join("");
  }

  /* ---------------- Hover Wiring ---------------- */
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
      let bestIdx = 0;
      let bestDist = Infinity;
      meta.coords.forEach((c, idx) => {
        const dist = Math.abs(c.x - mx);
        if (dist < bestDist) {
          bestDist = dist;
          bestIdx = idx;
        }
      });
      if (bestDist > 52) {
        tooltip.classList.add("hidden");
        rerenderFn(state.data, -1);
        return;
      }
      rerenderFn(state.data, bestIdx);
      const hit = meta.coords[bestIdx];
      tooltip.innerHTML = formatTooltipFn(hit, meta);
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

  /* ---------------- Settings Modal ---------------- */
  function syncIntervalChips(val) {
    document.querySelectorAll(".preset-chip[data-interval]").forEach((chip) => {
      chip.classList.toggle("active", Number(chip.dataset.interval) === Number(val));
    });
  }

  function syncAcIntervalChips(val) {
    document.querySelectorAll(".ac-preset-chip").forEach((chip) => {
      chip.classList.toggle("active", Number(chip.dataset.acInterval) === Number(val));
    });
  }

  function openSettings() {
    const cfg = state.data?.config;
    if (!cfg) return;
    const a = cfg.alerts || {};
    const intervalMin = cfg.sampling?.interval_minutes ?? 90;
    const acIntervalSec = cfg.sampling?.ac_interval_seconds ?? 30;
    $("cfgIntervalMinutes").value = intervalMin;
    syncIntervalChips(intervalMin);
    $("cfgAcIntervalSeconds").value = acIntervalSec;
    syncAcIntervalChips(acIntervalSec);
    $("cfgAlertsEnabled").checked = Boolean(a.enabled);
    $("cfgFeishuEnabled").checked = Boolean(cfg.feishu?.enabled);
    $("cfgMaxBalRate").value = a.max_balance_rate_per_hour ?? "";
    $("cfgMaxPwrRate").value = a.max_power_rate_per_hour ?? "";
    $("cfgLowBal").value = a.low_balance_threshold ?? "";
    $("cfgLowPwr").value = a.low_power_threshold ?? "";
    $("cfgCooldown").value = a.cooldown_minutes ?? 180;
    $("cfgConsecErr").value = a.consecutive_error_alert ?? 2;
    $("cfgNotifyAuth").checked = Boolean(a.notify_on_auth_error);
    $("settingsModal").classList.remove("hidden");
  }

  function closeSettings() {
    $("settingsModal").classList.add("hidden");
  }

  async function submitSettings(ev) {
    ev.preventDefault();
    const numOrNull = (id) => {
      const raw = $(id).value.trim();
      return raw === "" ? null : Number(raw);
    };
    const payload = {
      sampling: {
        interval_minutes: Number($("cfgIntervalMinutes").value),
        ac_interval_seconds: Number($("cfgAcIntervalSeconds").value),
      },
      alerts: {
        enabled: $("cfgAlertsEnabled").checked,
        max_balance_rate_per_hour: numOrNull("cfgMaxBalRate"),
        max_power_rate_per_hour: numOrNull("cfgMaxPwrRate"),
        low_balance_threshold: numOrNull("cfgLowBal"),
        low_power_threshold: numOrNull("cfgLowPwr"),
        cooldown_minutes: Number($("cfgCooldown").value),
        consecutive_error_alert: Number($("cfgConsecErr").value),
        notify_on_auth_error: $("cfgNotifyAuth").checked,
      },
      feishu: { enabled: $("cfgFeishuEnabled").checked },
    };

    const { ok, body } = await apiFetch("/api/config", {
      method: "PUT",
      body: JSON.stringify(payload),
    });
    if (!ok) {
      showToast(body.message || "保存失败", "err");
      return;
    }
    closeSettings();
    const ts = body.timer_sync;
    if (ts) {
      showToast(ts.ok ? `设置已保存，${ts.detail}` : ts.detail, ts.ok ? "ok" : "err");
    } else {
      showToast("采样与告警设置已保存并立即生效", "ok");
    }
    await loadOverview();
  }

  /* ---------------- Event Binding ---------------- */
  function bindEvents() {
    document.querySelectorAll(".range-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.range = btn.dataset.range;
        state.view = {};
        document.querySelectorAll(".range-btn").forEach((b) => b.classList.toggle("active", b === btn));
        loadOverview();
      });
    });

    document.querySelectorAll("#rateMetricToggle .toggle-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.userPickedMetric = true;
        state.rateMetric = btn.dataset.metric;
        syncToggleButtons();
        if (state.data) {
          renderGaugeAndLoadSplit(state.data);
          renderRateChart(state.data);
          renderDailyChart(state.data);
        }
      });
    });

    document.querySelectorAll("#overlayAcToggle .toggle-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.overlayAc = btn.dataset.overlay === "on";
        syncToggleButtons();
        if (state.data) renderRateChart(state.data);
      });
    });

    document.querySelectorAll("#levelMetricToggle .toggle-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.userPickedMetric = true;
        state.levelMetric = btn.dataset.metric;
        syncToggleButtons();
        if (state.data) renderBalanceChart(state.data);
      });
    });

    document.querySelectorAll("#tableTabToggle .toggle-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        state.tableTab = btn.dataset.tab;
        document.querySelectorAll("#tableTabToggle .toggle-btn").forEach((b) => b.classList.toggle("active", b === btn));
        $("meterTableWrap").classList.toggle("hidden", state.tableTab !== "meter");
        $("acTableWrap").classList.toggle("hidden", state.tableTab !== "ac");
        if (state.data) {
          renderSamplesTable(state.data);
          renderACTable(state.data);
        }
      });
    });

    $("btnSample").addEventListener("click", async () => {
      const btn = $("btnSample");
      btn.disabled = true;
      btn.textContent = "采样中…";
      try {
        const { ok, body } = await apiFetch("/api/sample", { method: "POST" });
        if (ok) {
          const s = body.sample || {};
          showToast(`采样完成：余额 ¥${fmtNum(s.balance, 2)} · 余量 ${fmtNum(s.power, 2)} 度`, "ok");
        } else {
          showToast(body.message || "采样失败", "err");
        }
        await loadOverview();
      } finally {
        btn.disabled = false;
        btn.textContent = "立即采样";
      }
    });

    $("btnSampleAC").addEventListener("click", async () => {
      const btn = $("btnSampleAC");
      btn.disabled = true;
      btn.textContent = "…";
      try {
        const { ok, body } = await apiFetch("/api/ac/sample", { method: "POST" });
        if (ok) {
          const s = body.sample || {};
          showToast(`空调已刷新：${s.power_on ? s.mode_name : "关机"} · 室内 ${fmtNum(s.indoor_temp, 1)}°C · ${fmtNum(s.realtime_power_w, 0)} W`, "ok");
        } else {
          showToast(body.message || "空调采样失败", "err");
        }
        await loadOverview();
      } finally {
        btn.disabled = false;
        btn.textContent = "↻";
      }
    });

    $("btnTestNotify").addEventListener("click", async () => {
      const btn = $("btnTestNotify");
      btn.disabled = true;
      btn.textContent = "发送中…";
      try {
        const { ok, body } = await apiFetch("/api/test-notify", { method: "POST" });
        showToast(ok ? `飞书测试已送达 (${body.detail})` : `发送失败：${body.detail}`, ok ? "ok" : "err");
        await loadOverview();
      } finally {
        btn.disabled = false;
        btn.textContent = "测试飞书";
      }
    });

    $("btnSettings").addEventListener("click", openSettings);
    $("btnQuickInterval").addEventListener("click", () => {
      openSettings();
      setTimeout(() => $("cfgIntervalMinutes")?.focus(), 40);
    });
    $("btnCloseModal").addEventListener("click", closeSettings);
    $("btnCancelModal").addEventListener("click", closeSettings);
    $("settingsModal").addEventListener("click", (ev) => {
      if (ev.target === $("settingsModal")) closeSettings();
    });
    $("settingsForm").addEventListener("submit", submitSettings);

    document.querySelectorAll(".preset-chip[data-interval]").forEach((chip) => {
      chip.addEventListener("click", () => {
        $("cfgIntervalMinutes").value = chip.dataset.interval;
        syncIntervalChips(chip.dataset.interval);
      });
    });
    $("cfgIntervalMinutes").addEventListener("input", (ev) => syncIntervalChips(ev.target.value));

    document.querySelectorAll(".ac-preset-chip").forEach((chip) => {
      chip.addEventListener("click", () => {
        $("cfgAcIntervalSeconds").value = chip.dataset.acInterval;
        syncAcIntervalChips(chip.dataset.acInterval);
      });
    });
    $("cfgAcIntervalSeconds").addEventListener("input", (ev) => syncAcIntervalChips(ev.target.value));

    attachHover("rateChart", "rateTooltip", "rate", renderRateChart, (hit, meta) => {
      const p = hit.p;
      const ac = hit.nearAc;
      let acHtml = "";
      if (ac && ac.realtime_power_w != null) {
        const meterW = p.power_rate_per_hour != null ? p.power_rate_per_hour * 1000 : null;
        const share = meterW && meterW > 10 ? Math.min(100, Math.round((ac.realtime_power_w / meterW) * 100)) : null;
        acHtml = `
          <div class="tt-divider"></div>
          <div class="tt-row"><span>同期空调</span><strong class="violet">${fmtNum(ac.realtime_power_w, 0)} W${share != null ? ` (${share}%)` : ""}</strong></div>
          <div class="tt-row"><span>空调状态</span><strong>${esc(ac.power_on ? (ac.mode_name || "开机") + " " + fmtNum(ac.target_temp, 0) + "°C" : "关机")} · 室内 ${fmtNum(ac.indoor_temp, 1)}°C</strong></div>
        `;
      }
      return `
        <div class="tt-time">${esc(fmtShortTime(p.sampled_at))}（间隔 ${esc(fmtDuration(p.delta_seconds))}）</div>
        <div class="tt-row"><span>全屋速率</span><strong class="${hit.over ? "hot" : "cyan"}">${fmtNum(hit.v, 3)} ${meta.metric === "power" ? "度/h" : "元/h"}${hit.over ? " · 超限" : ""}</strong></div>
        ${p.power_rate_per_hour != null ? `<div class="tt-row"><span>等效平均负荷</span><strong>${Math.round(p.power_rate_per_hour * 1000)} W</strong></div>` : ""}
        ${p.balance_consumed != null ? `<div class="tt-row"><span>本段消耗</span><strong>¥${fmtNum(p.balance_consumed, 2)} / ${fmtNum(p.power_consumed, 2)} 度</strong></div>` : ""}
        ${acHtml}
      `;
    });

    attachHover("balanceChart", "balanceTooltip", "balance", renderBalanceChart, (hit) => {
      const p = hit.p;
      return `
        <div class="tt-time">${esc(fmtShortTime(p.sampled_at))}</div>
        ${p.balance != null ? `<div class="tt-row"><span>电费余额</span><strong class="cyan">¥${fmtNum(p.balance, 2)}</strong></div>` : ""}
        ${p.power != null ? `<div class="tt-row"><span>剩余电量</span><strong class="amber">${fmtNum(p.power, 2)} 度</strong></div>` : ""}
        ${p.is_recharge ? `<div class="tt-row"><span>检测到充值</span><strong class="good">+¥${fmtNum(p.recharge_balance, 2)}</strong></div>` : ""}
      `;
    });

    attachZoomPan("rateChart", "rateTooltip", "rate", renderRateChart);
    attachZoomPan("balanceChart", "balanceTooltip", "balance", renderBalanceChart);

    attachHover("dailyChart", "dailyTooltip", "daily", renderDailyChart, (hit) => {
      const item = hit.item;
      return `
        <div class="tt-time">${esc(item.date)}</div>
        ${item.power_consumed != null ? `<div class="tt-row"><span>当日耗电</span><strong class="amber">${fmtNum(item.power_consumed, 2)} 度</strong></div>` : ""}
        ${item.balance_consumed != null ? `<div class="tt-row"><span>当日耗费</span><strong class="cyan">¥${fmtNum(item.balance_consumed, 2)}</strong></div>` : ""}
        ${item.peak_power_rate != null ? `<div class="tt-row"><span>峰值功率</span><strong>${Math.round(item.peak_power_rate * 1000)} W</strong></div>` : ""}
        ${item.recharge_balance > 0 ? `<div class="tt-row"><span>当日充值</span><strong class="good">+¥${fmtNum(item.recharge_balance, 2)}</strong></div>` : ""}
      `;
    });

    let resizeTimer = null;
    window.addEventListener("resize", () => {
      clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        if (state.data) {
          renderRateChart(state.data);
          renderBalanceChart(state.data);
          renderDailyChart(state.data);
        }
      }, 120);
    });
  }

  bindEvents();
  loadOverview();
  setInterval(updateNextSampleCountdown, 30000);
  setInterval(() => {
    if (!document.hidden) loadOverview();
  }, 60000);
})();
