(() => {
  const energyState = {
    range: '7d',
    overview: null,
  };

  function num(v, d = 2, fallback = '--') {
    if (v === null || v === undefined || Number.isNaN(Number(v))) return fallback;
    return Number(v).toFixed(d);
  }

  function showEnergyBanner(msg, isWarn = false) {
    const el = document.getElementById('en-banner');
    if (!el) return;
    if (!msg) {
      el.classList.add('hidden');
      el.textContent = '';
      return;
    }
    el.textContent = msg;
    el.style.borderColor = isWarn ? 'var(--amber)' : 'var(--red)';
    el.classList.remove('hidden');
  }

  function setStatusPill(id, text, cls) {
    const el = document.getElementById(id);
    if (!el) return;
    el.className = `status-pill ${cls || ''}`.trim();
    el.textContent = text;
  }

  function renderRateGauge(rate, threshold) {
    const svg = document.getElementById('en-rate-gauge');
    if (!svg) return;
    const maxVal = Math.max(3.0, (threshold || 2.0) * 1.6, (rate || 0) * 1.2);
    const ratio = Math.max(0, Math.min(1, (rate || 0) / maxVal));
    const thrRatio = Math.max(0, Math.min(1, (threshold || 2.0) / maxVal));

    const arcPath = (r, a0, a1) => {
      const cx = 120, cy = 105;
      const rad = a => (a * Math.PI) / 180;
      const x0 = cx + r * Math.cos(rad(a0)), y0 = cy + r * Math.sin(rad(a0));
      const x1 = cx + r * Math.cos(rad(a1)), y1 = cy + r * Math.sin(rad(a1));
      const large = Math.abs(a1 - a0) > 180 ? 1 : 0;
      return `M ${x0.toFixed(1)} ${y0.toFixed(1)} A ${r} ${r} 0 ${large} 1 ${x1.toFixed(1)} ${y1.toFixed(1)}`;
    };

    const endDeg = -180 + ratio * 180;
    const thrDeg = -180 + thrRatio * 180;
    const over = threshold && rate !== null && rate > threshold;
    const color = over ? '#ef4444' : '#38bdf8';
    const tx = 120 + 84 * Math.cos((thrDeg * Math.PI) / 180);
    const ty = 105 + 84 * Math.sin((thrDeg * Math.PI) / 180);

    svg.innerHTML = `
      <path d="${arcPath(84, -180, 0)}" fill="none" stroke="#1e293b" stroke-width="14" stroke-linecap="round"/>
      ${rate !== null && rate !== undefined ? `<path d="${arcPath(84, -180, endDeg)}" fill="none" stroke="${color}" stroke-width="14" stroke-linecap="round"/>` : ''}
      <circle cx="${tx.toFixed(1)}" cy="${ty.toFixed(1)}" r="4" fill="#f59e0b"/>
      <text x="120" y="84" text-anchor="middle" fill="#f8fafc" font-size="22" font-weight="700">${rate !== null && rate !== undefined ? num(rate, 2) : '--'}</text>
      <text x="120" y="102" text-anchor="middle" fill="#94a3b8" font-size="11">度/小时 (警戒 ${num(threshold, 1)})</text>
    `;
  }

  function renderAcDial(ac) {
    const svg = document.getElementById('en-ac-dial');
    if (!svg) return;
    const on = ac && ac.power_on === true;
    const target = ac && ac.target_temp !== undefined && ac.target_temp !== null ? `${num(ac.target_temp, 1)}°C` : '--';
    const mode = (ac && ac.mode_name) || '离线';
    const stroke = on ? (ac.mode === 4 ? '#f59e0b' : '#38bdf8') : '#334155';
    svg.innerHTML = `
      <circle cx="90" cy="68" r="54" fill="none" stroke="#1e293b" stroke-width="10"/>
      <circle cx="90" cy="68" r="54" fill="none" stroke="${stroke}" stroke-width="10" stroke-dasharray="${on ? '265 340' : '90 340'}" transform="rotate(135 90 68)" stroke-linecap="round"/>
      <text x="90" y="64" text-anchor="middle" fill="#f8fafc" font-size="21" font-weight="700">${on ? target : '关机'}</text>
      <text x="90" y="84" text-anchor="middle" fill="#94a3b8" font-size="11">${esc(mode)}</text>
      <text x="90" y="128" text-anchor="middle" fill="#64748b" font-size="10">${ac && ac.ip_address ? esc(ac.ip_address) : ''}</text>
    `;
  }

  function renderPolyChart(elId, metaId, series, opts = {}) {
    const el = document.getElementById(elId);
    const metaEl = document.getElementById(metaId);
    if (!el) return;
    const validSeries = series.map(s => ({
      ...s,
      pts: (s.points || []).filter(p => p.v !== null && p.v !== undefined && !Number.isNaN(Number(p.v))),
    })).filter(s => s.pts.length > 0);

    if (!validSeries.length) {
      el.innerHTML = '<div class="muted small" style="padding:16px">暂无采样数据</div>';
      if (metaEl) metaEl.textContent = '';
      return;
    }

    let minT = Infinity, maxT = -Infinity, minV = Infinity, maxV = -Infinity;
    for (const s of validSeries) {
      for (const p of s.pts) {
        if (p.ts < minT) minT = p.ts;
        if (p.ts > maxT) maxT = p.ts;
        if (p.v < minV) minV = p.v;
        if (p.v > maxV) maxV = p.v;
      }
    }
    if (opts.threshold !== null && opts.threshold !== undefined) {
      maxV = Math.max(maxV, opts.threshold);
    }
    if (opts.minZero) minV = Math.min(0, minV);
    if (maxV <= minV) maxV = minV + 1;
    const padV = (maxV - minV) * 0.1;
    minV -= opts.minZero ? 0 : padV;
    maxV += padV;

    const W = 520, H = 180, padL = 42, padR = 12, padT = 14, padB = 24;
    const xOf = ts => maxT === minT ? padL + (W - padL - padR) / 2 : padL + ((ts - minT) / (maxT - minT)) * (W - padL - padR);
    const yOf = v => H - padB - ((v - minV) / (maxV - minV)) * (H - padT - padB);

    const lines = validSeries.map(s => {
      const coords = s.pts.map(p => `${xOf(p.ts).toFixed(1)},${yOf(p.v).toFixed(1)}`).join(' ');
      return `<polyline fill="none" stroke="${s.color}" stroke-width="2" ${s.dashed ? 'stroke-dasharray="4,4"' : ''} points="${coords}" />`;
    }).join('');

    let thrLine = '';
    if (opts.threshold !== null && opts.threshold !== undefined) {
      const ty = yOf(opts.threshold).toFixed(1);
      thrLine = `<line x1="${padL}" y1="${ty}" x2="${W - padR}" y2="${ty}" stroke="#ef4444" stroke-dasharray="4,3" stroke-width="1"/>`;
    }

    const fmtT = ts => new Date(ts * 1000).toLocaleString([], { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
    el.innerHTML = `
      <svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none">
        <line x1="${padL}" y1="${H - padB}" x2="${W - padR}" y2="${H - padB}" stroke="#334155" stroke-width="1"/>
        <text x="${padL - 4}" y="${padT + 4}" text-anchor="end" fill="#94a3b8" font-size="10">${maxV.toFixed(1)}</text>
        <text x="${padL - 4}" y="${H - padB}" text-anchor="end" fill="#94a3b8" font-size="10">${minV.toFixed(1)}</text>
        <text x="${padL}" y="${H - 6}" fill="#64748b" font-size="10">${fmtT(minT)}</text>
        <text x="${W - padR}" y="${H - 6}" text-anchor="end" fill="#64748b" font-size="10">${fmtT(maxT)}</text>
        ${thrLine}
        ${lines}
      </svg>
    `;
    if (metaEl) {
      metaEl.textContent = validSeries.map(s => {
        const last = s.pts[s.pts.length - 1];
        return `${s.label}: ${Number(last.v).toFixed(opts.dec ?? 2)}${opts.unit || ''}`;
      }).join(' · ');
    }
  }

  function renderEnergy(ov) {
    energyState.overview = ov;
    const st = ov.stats || {};
    const ac = ov.ac_stats || {};
    const cfg = ov.config || {};
    const alertsCfg = cfg.alerts || {};
    const sampCfg = cfg.sampling || {};

    if (!ov.cred_status?.configured) {
      setStatusPill('en-status-pill', '电表未配置凭据', 'warn');
      showEnergyBanner(ov.cred_status?.error || '缺少电表凭据文件', true);
    } else if (st.last_attempt_ok === false) {
      setStatusPill('en-status-pill', `异常: ${st.last_error_type || 'err'}`, 'err');
      showEnergyBanner(`最近电表采样失败：${st.last_error_message || ''}`, false);
    } else {
      setStatusPill('en-status-pill', `运行正常 · 每${sampCfg.interval_minutes || 30}m`, 'ok');
      showEnergyBanner('');
    }

    document.getElementById('en-next-sample').textContent = st.next_sample_at
      ? `下次电表采样：${new Date(st.next_sample_at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`
      : '下次电表采样：--';

    const meta = st.meter_meta || {};
    document.getElementById('en-price-badge').textContent = meta.price ? `¥${meta.price}/度` : '电表';
    document.getElementById('en-balance').textContent = st.current_balance !== null && st.current_balance !== undefined ? `¥${num(st.current_balance, 2)}` : '--';
    document.getElementById('en-power').textContent = st.current_power !== null && st.current_power !== undefined ? `${num(st.current_power, 2)} 度` : '-- 度';
    document.getElementById('en-meter-time').textContent = meta.meter_reading_time ? `表计上报：${meta.meter_reading_time}` : (st.last_ok_at ? `采样：${new Date(st.last_ok_at).toLocaleString()}` : '--');

    const cut = Number(meta.cut_threshold_kwh ?? 10);
    const curPwr = Number(st.current_power ?? 0);
    const safeRemain = Math.max(0, curPwr - cut);
    document.getElementById('en-safe-remain').textContent = `距断电(${cut}度)余量：${num(safeRemain, 1)} 度`;
    document.getElementById('en-fuel-fill').style.width = `${Math.max(0, Math.min(100, (curPwr / Math.max(cut * 4, 60)) * 100))}%`;

    document.getElementById('en-est-days').textContent = st.estimated_days_left ? `${num(st.estimated_days_left, 1)} 天` : '--';
    document.getElementById('en-avg-daily').textContent = st.avg_daily_power ? `${num(st.avg_daily_power, 2)} 度 / ¥${num(st.avg_daily_balance, 2)}` : '--';
    document.getElementById('en-24h-consumed').textContent = st.consumed_24h_power !== null && st.consumed_24h_power !== undefined ? `${num(st.consumed_24h_power, 2)} 度` : '--';

    const ratePwr = st.latest_power_rate ?? null;
    const rateThr = alertsCfg.max_power_rate_per_hour ?? 2.0;
    renderRateGauge(ratePwr, rateThr);
    setStatusPill('en-rate-pill', ratePwr !== null && ratePwr > rateThr ? '偏高警戒' : '速率正常', ratePwr !== null && ratePwr > rateThr ? 'err' : 'ok');

    const totalWatts = ratePwr !== null ? ratePwr * 1000 : null;
    const acWatts = ac.realtime_power_w ?? null;
    if (totalWatts !== null && totalWatts > 0) {
      const acPct = acWatts !== null ? Math.max(0, Math.min(100, (acWatts / totalWatts) * 100)) : 0;
      document.getElementById('en-load-total').textContent = `${totalWatts.toFixed(0)} W`;
      document.getElementById('en-load-ac').style.width = `${acPct.toFixed(1)}%`;
      document.getElementById('en-load-other').style.width = `${(100 - acPct).toFixed(1)}%`;
      document.getElementById('en-load-ac-lbl').textContent = `空调：${acWatts !== null ? acWatts.toFixed(0) + 'W' : '--'}`;
      document.getElementById('en-load-other-lbl').textContent = `其他：${acWatts !== null ? Math.max(0, totalWatts - acWatts).toFixed(0) + 'W' : '--'}`;
    } else {
      document.getElementById('en-load-total').textContent = '--';
      document.getElementById('en-load-ac-lbl').textContent = `空调：${acWatts !== null ? acWatts.toFixed(0) + 'W' : '--'}`;
      document.getElementById('en-load-other-lbl').textContent = '其他：--';
    }

    document.getElementById('en-ac-name').textContent = ac.device_name || '壁挂式空调';
    setStatusPill('en-ac-pill', ac.last_attempt_ok === false ? (ac.last_error_type || '离线') : (ac.power_on ? '运行中' : '待机/关'), ac.last_attempt_ok === false ? 'warn' : (ac.power_on ? 'ok' : ''));
    renderAcDial(ac);
    document.getElementById('en-ac-watts').textContent = acWatts !== null ? `${acWatts.toFixed(0)} W` : '--';
    document.getElementById('en-ac-temps').textContent = `${ac.indoor_temp !== undefined && ac.indoor_temp !== null ? num(ac.indoor_temp, 1) : '--'} / ${ac.outdoor_temp !== undefined && ac.outdoor_temp !== null ? num(ac.outdoor_temp, 1) : '--'}°C`;
    document.getElementById('en-ac-kwh').textContent = `${ac.total_energy_kwh !== undefined && ac.total_energy_kwh !== null ? num(ac.total_energy_kwh, 2) : '--'} / ${ac.consumed_24h_kwh !== undefined && ac.consumed_24h_kwh !== null ? num(ac.consumed_24h_kwh, 2) : '--'}`;

    const samples = ov.samples || [];
    renderPolyChart('en-chart-balance', 'en-chart-bal-meta', [
      { label: '余额(¥)', color: '#38bdf8', points: samples.map(s => ({ ts: s.ts, v: s.balance })) },
      { label: '电量(度)', color: '#22c55e', points: samples.map(s => ({ ts: s.ts, v: s.power })) },
    ], { minZero: true, dec: 2 });

    renderPolyChart('en-chart-rate', 'en-chart-rate-meta', [
      { label: '度/h', color: '#f59e0b', points: samples.filter(s => s.is_recharge === 0).map(s => ({ ts: s.ts, v: s.power_rate_per_hour })) },
      { label: '元/h', color: '#38bdf8', points: samples.filter(s => s.is_recharge === 0).map(s => ({ ts: s.ts, v: s.balance_rate_per_hour })) },
    ], { minZero: true, threshold: rateThr, dec: 3 });

    const acSamples = ov.ac_samples || [];
    renderPolyChart('en-chart-ac-power', 'en-chart-ac-w-meta', [
      { label: '功率', color: '#a855f7', points: acSamples.map(s => ({ ts: s.ts, v: s.realtime_power_w })) },
    ], { minZero: true, unit: 'W', dec: 0 });

    renderPolyChart('en-chart-ac-temp', 'en-chart-ac-t-meta', [
      { label: '室内', color: '#38bdf8', points: acSamples.map(s => ({ ts: s.ts, v: s.indoor_temp })) },
      { label: '设定', color: '#f59e0b', dashed: true, points: acSamples.map(s => ({ ts: s.ts, v: s.target_temp })) },
      { label: '室外', color: '#a855f7', points: acSamples.map(s => ({ ts: s.ts, v: s.outdoor_temp })) },
    ], { unit: '°C', dec: 1 });

    // Daily table
    const daily = (ov.daily || []).slice().reverse();
    document.getElementById('en-daily-table').innerHTML = daily.length ? `
      <table>
        <thead><tr><th>日期</th><th>电费消耗</th><th>电量消耗</th><th>峰值速率</th><th>月末余量</th></tr></thead>
        <tbody>${daily.map(d => `
          <tr>
            <td>${esc(d.date)}</td>
            <td>¥${num(d.balance_consumed, 2)}</td>
            <td>${num(d.power_consumed, 2)} 度</td>
            <td>${num(d.peak_power_rate, 2)} 度/h</td>
            <td>¥${num(d.end_balance, 2)} / ${num(d.end_power, 1)}度</td>
          </tr>`).join('')}</tbody>
      </table>` : '<div class="muted small">暂无每日统计</div>';

    // Alerts table
    const alerts = ov.alerts || [];
    document.getElementById('en-alerts-table').innerHTML = alerts.length ? `
      <table>
        <thead><tr><th>时间</th><th>类型</th><th>标题</th><th>推送</th></tr></thead>
        <tbody>${alerts.map(a => `
          <tr>
            <td>${new Date(a.ts * 1000).toLocaleString()}</td>
            <td><span class="tag-pill">${esc(a.alert_type)}</span></td>
            <td title="${esc(a.message)}">${esc(a.title)}</td>
            <td>${a.delivered ? '✅' : '❌'}</td>
          </tr>`).join('')}</tbody>
      </table>` : '<div class="muted small">暂无告警记录</div>';

    // Recent Meter samples
    const recM = ov.recent_samples || [];
    document.getElementById('en-meter-table').innerHTML = recM.length ? `
      <table>
        <thead><tr><th>时间</th><th>状态</th><th>余额</th><th>电量</th><th>速率</th><th>来源</th></tr></thead>
        <tbody>${recM.map(r => `
          <tr>
            <td>${new Date(r.ts * 1000).toLocaleString()}</td>
            <td>${r.ok ? '✅' : `❌ ${esc(r.error_type || '')}`}</td>
            <td>${r.balance !== null && r.balance !== undefined ? '¥' + num(r.balance, 2) : '-'}</td>
            <td>${r.power !== null && r.power !== undefined ? num(r.power, 2) : '-'}</td>
            <td>${r.is_recharge ? '⚡充值' : (r.power_rate_per_hour !== null && r.power_rate_per_hour !== undefined ? num(r.power_rate_per_hour, 2) + '度/h' : '-')}</td>
            <td>${esc(r.source)}</td>
          </tr>`).join('')}</tbody>
      </table>` : '<div class="muted small">暂无电表记录</div>';

    // Recent AC samples
    const recAc = ov.recent_ac_samples || [];
    document.getElementById('en-ac-table').innerHTML = recAc.length ? `
      <table>
        <thead><tr><th>时间</th><th>状态/模式</th><th>设定/室/外</th><th>功率</th><th>累计</th></tr></thead>
        <tbody>${recAc.map(r => `
          <tr>
            <td>${new Date(r.ts * 1000).toLocaleString()}</td>
            <td>${r.ok ? esc(r.mode_name || '-') : `❌ ${esc(r.error_type || '')}`}</td>
            <td>${num(r.target_temp, 1, '-')}/${num(r.indoor_temp, 1, '-')}/${num(r.outdoor_temp, 1, '-')}°C</td>
            <td>${r.realtime_power_w !== null && r.realtime_power_w !== undefined ? num(r.realtime_power_w, 0) + 'W' : '-'}</td>
            <td>${r.total_energy_kwh !== null && r.total_energy_kwh !== undefined ? num(r.total_energy_kwh, 2) + '度' : '-'}</td>
          </tr>`).join('')}</tbody>
      </table>` : '<div class="muted small">暂无空调记录</div>';
  }

  async function loadEnergy() {
    if (!state.token) return;
    const ov = await apiFetch(`/api/v1/energy/overview?range=${encodeURIComponent(energyState.range)}`);
    renderEnergy(ov);
  }

  async function downloadWithAuth(path, filename) {
    const res = await fetch(path, { headers: { Authorization: 'Bearer ' + state.token } });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const url = URL.createObjectURL(await res.blob());
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  function initEnergyUI() {
    document.querySelectorAll('#en-range-group .range-pill').forEach(btn => {
      btn.onclick = () => {
        document.querySelectorAll('#en-range-group .range-pill').forEach(b => b.classList.remove('active'));
        btn.classList.add('active');
        energyState.range = btn.dataset.range;
        loadEnergy().catch(e => showEnergyBanner(e.message));
      };
    });

    document.getElementById('en-btn-sample-meter').onclick = async () => {
      try {
        showEnergyBanner('');
        await apiFetch('/api/v1/energy/sample', { method: 'POST', body: '{}' });
        await loadEnergy();
      } catch (e) {
        showEnergyBanner(e.message);
      }
    };

    document.getElementById('en-btn-sample-ac').onclick = async () => {
      try {
        showEnergyBanner('');
        await apiFetch('/api/v1/energy/ac/sample', { method: 'POST', body: '{}' });
        await loadEnergy();
      } catch (e) {
        showEnergyBanner(e.message);
      }
    };

    document.getElementById('en-btn-export-meter').onclick = () => downloadWithAuth('/api/v1/energy/export.csv', 'power-meter-samples.csv').catch(e => showEnergyBanner(e.message));
    document.getElementById('en-btn-export-ac').onclick = () => downloadWithAuth('/api/v1/energy/ac/export.csv', 'midea-ac-samples.csv').catch(e => showEnergyBanner(e.message));

    const closeModal = () => document.getElementById('energy-settings-modal').classList.add('hidden');
    document.getElementById('en-set-close').onclick = closeModal;
    document.getElementById('en-set-close-bg').onclick = closeModal;

    document.getElementById('en-btn-settings').onclick = () => {
      const cfg = energyState.overview?.config || {};
      const a = cfg.alerts || {};
      const s = cfg.sampling || {};
      document.getElementById('en-cfg-alerts').checked = !!a.enabled;
      document.getElementById('en-cfg-meter-min').value = s.interval_minutes ?? 30;
      document.getElementById('en-cfg-ac-sec').value = s.ac_interval_seconds ?? 30;
      document.getElementById('en-cfg-max-pwr-rate').value = a.max_power_rate_per_hour ?? '';
      document.getElementById('en-cfg-max-bal-rate').value = a.max_balance_rate_per_hour ?? '';
      document.getElementById('en-cfg-low-bal').value = a.low_balance_threshold ?? '';
      document.getElementById('en-cfg-low-pwr').value = a.low_power_threshold ?? '';
      document.getElementById('en-cfg-cd').value = a.cooldown_minutes ?? 180;
      document.getElementById('en-cfg-err-cnt').value = a.consecutive_error_alert ?? 2;
      document.getElementById('energy-settings-modal').classList.remove('hidden');
    };

    document.getElementById('en-cfg-test-notify').onclick = async () => {
      try {
        const res = await apiFetch('/api/v1/energy/test-notify', { method: 'POST', body: '{}' });
        alert(res.detail || '推送测试成功');
      } catch (e) {
        alert('推送测试失败: ' + e.message);
      }
    };

    document.getElementById('en-cfg-save').onclick = async () => {
      const numOrNull = id => {
        const v = document.getElementById(id).value.trim();
        return v === '' ? null : Number(v);
      };
      try {
        await apiFetch('/api/v1/energy/config', {
          method: 'PUT',
          body: JSON.stringify({
            sampling: {
              interval_minutes: Number(document.getElementById('en-cfg-meter-min').value),
              ac_interval_seconds: Number(document.getElementById('en-cfg-ac-sec').value),
            },
            alerts: {
              enabled: document.getElementById('en-cfg-alerts').checked,
              max_power_rate_per_hour: numOrNull('en-cfg-max-pwr-rate'),
              max_balance_rate_per_hour: numOrNull('en-cfg-max-bal-rate'),
              low_balance_threshold: numOrNull('en-cfg-low-bal'),
              low_power_threshold: numOrNull('en-cfg-low-pwr'),
              cooldown_minutes: Number(document.getElementById('en-cfg-cd').value),
              consecutive_error_alert: Number(document.getElementById('en-cfg-err-cnt').value),
            },
          }),
        });
        closeModal();
        await loadEnergy();
      } catch (e) {
        alert('保存失败: ' + e.message);
      }
    };
  }

  window.loadEnergy = loadEnergy;
  initEnergyUI();
  if (state.token) loadEnergy().catch(() => {});
})();
