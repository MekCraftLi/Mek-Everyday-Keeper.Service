import { fmtDur, fmtShortClock } from './utils.js';

const instances = new Map();

function themeColors() {
  const isLight = document.documentElement.dataset.theme === 'light';
  return {
    text: isLight ? '#52525b' : '#a1a1aa',
    textStrong: isLight ? '#09090b' : '#f4f4f5',
    grid: isLight ? 'rgba(15,23,42,0.07)' : 'rgba(255,255,255,0.07)',
    tooltipBg: isLight ? '#ffffff' : '#18181c',
    tooltipBorder: isLight ? 'rgba(15,23,42,0.12)' : 'rgba(255,255,255,0.14)',
    desktop: '#6366f1',
    mobile: '#10b981',
  };
}

function getChart(elId) {
  const el = document.getElementById(elId);
  if (!el || !window.echarts) return null;
  let inst = instances.get(elId);
  if (inst && inst.getDom() !== el) {
    inst.dispose();
    inst = null;
  }
  if (!inst) {
    inst = window.echarts.init(el, null, { renderer: 'canvas' });
    instances.set(elId, inst);
    if (window.ResizeObserver) {
      const ro = new ResizeObserver(() => {
        if (!inst.isDisposed()) inst.resize();
      });
      ro.observe(el);
    }
  }
  return inst;
}

export function resizeAllCharts() {
  for (const inst of instances.values()) {
    if (!inst.isDisposed()) inst.resize();
  }
}

export function renderHourlyDualChart(elId, hourlyBuckets) {
  const chart = getChart(elId);
  if (!chart) return;
  const tc = themeColors();
  const hours = hourlyBuckets.map(h => `${String(h.hour).padStart(2, '0')}:00`);
  const pcMin = hourlyBuckets.map(h => Math.round((h.desktop_ms || 0) / 60000));
  const mobMin = hourlyBuckets.map(h => Math.round((h.mobile_ms || 0) / 60000));

  chart.setOption({
    animationDuration: 400,
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: 'shadow' },
      backgroundColor: tc.tooltipBg,
      borderColor: tc.tooltipBorder,
      textStyle: { color: tc.textStrong, fontSize: 12 },
      formatter(params) {
        const idx = params[0]?.dataIndex ?? 0;
        const b = hourlyBuckets[idx] || {};
        return [
          `<div style="font-weight:600;margin-bottom:4px">${hours[idx]} – ${String((idx + 1) % 24).padStart(2, '0')}:00</div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px"><span style="color:${tc.desktop}">桌面端</span><strong>${fmtDur(b.desktop_ms || 0)}</strong></div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px"><span style="color:${tc.mobile}">手机端</span><strong>${fmtDur(b.mobile_ms || 0)}</strong></div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px;margin-top:3px;padding-top:3px;border-top:1px solid ${tc.grid}"><span style="color:${tc.text}">应用切换</span><span>${b.switches || 0} 次</span></div>`,
        ].join('');
      },
    },
    grid: { left: 36, right: 12, top: 20, bottom: 26 },
    xAxis: {
      type: 'category',
      data: hours,
      axisLine: { lineStyle: { color: tc.grid } },
      axisTick: { show: false },
      axisLabel: { color: tc.text, fontSize: 11, interval: 2 },
    },
    yAxis: {
      type: 'value',
      name: '分钟',
      nameTextStyle: { color: tc.text, fontSize: 10, padding: [0, 20, 0, 0] },
      splitLine: { lineStyle: { color: tc.grid } },
      axisLabel: { color: tc.text, fontSize: 11 },
    },
    series: [
      {
        name: '桌面端',
        type: 'bar',
        stack: 'total',
        barMaxWidth: 16,
        itemStyle: { color: tc.desktop, borderRadius: [0, 0, 2, 2] },
        data: pcMin,
      },
      {
        name: '手机端',
        type: 'bar',
        stack: 'total',
        barMaxWidth: 16,
        itemStyle: { color: tc.mobile, borderRadius: [3, 3, 0, 0] },
        data: mobMin,
      },
    ],
  }, true);
}

export function renderDailyTrendChart(elId, dailyBuckets) {
  const chart = getChart(elId);
  if (!chart) return;
  const tc = themeColors();
  const labels = dailyBuckets.map(d => d.date.slice(5));
  const pcHrs = dailyBuckets.map(d => +(d.desktop_ms / 3600000).toFixed(2));
  const mobHrs = dailyBuckets.map(d => +(d.mobile_ms / 3600000).toFixed(2));

  chart.setOption({
    animationDuration: 400,
    tooltip: {
      trigger: 'axis',
      axisPointer: { type: 'shadow' },
      backgroundColor: tc.tooltipBg,
      borderColor: tc.tooltipBorder,
      textStyle: { color: tc.textStrong, fontSize: 12 },
      formatter(params) {
        const idx = params[0]?.dataIndex ?? 0;
        const d = dailyBuckets[idx] || {};
        return [
          `<div style="font-weight:600;margin-bottom:4px">${d.date}${d.top_category ? ' · 主类: ' + d.top_category : ''}</div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px"><span style="color:${tc.desktop}">桌面端</span><strong>${fmtDur(d.desktop_ms || 0)}</strong></div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px"><span style="color:${tc.mobile}">手机端</span><strong>${fmtDur(d.mobile_ms || 0)}</strong></div>`,
          `<div style="display:flex;justify-content:space-between;gap:16px;margin-top:3px;padding-top:3px;border-top:1px solid ${tc.grid}"><span>总活跃</span><strong>${fmtDur(d.total_ms || 0)}</strong></div>`,
        ].join('');
      },
    },
    grid: { left: 36, right: 12, top: 20, bottom: 26 },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: tc.grid } },
      axisTick: { show: false },
      axisLabel: { color: tc.text, fontSize: 11 },
    },
    yAxis: {
      type: 'value',
      name: '小时',
      nameTextStyle: { color: tc.text, fontSize: 10, padding: [0, 20, 0, 0] },
      splitLine: { lineStyle: { color: tc.grid } },
      axisLabel: { color: tc.text, fontSize: 11 },
    },
    series: [
      {
        name: '桌面端',
        type: 'bar',
        stack: 'day',
        barMaxWidth: 28,
        itemStyle: { color: tc.desktop, borderRadius: [0, 0, 2, 2] },
        data: pcHrs,
      },
      {
        name: '手机端',
        type: 'bar',
        stack: 'day',
        barMaxWidth: 28,
        itemStyle: { color: tc.mobile, borderRadius: [4, 4, 0, 0] },
        data: mobHrs,
      },
    ],
  }, true);
}

export function renderCategoryDonut(elId, categories, onSelect) {
  const chart = getChart(elId);
  if (!chart) return;
  const tc = themeColors();
  const totalMs = categories.reduce((a, c) => a + c.duration_ms, 0);

  chart.setOption({
    animationDuration: 450,
    tooltip: {
      trigger: 'item',
      backgroundColor: tc.tooltipBg,
      borderColor: tc.tooltipBorder,
      textStyle: { color: tc.textStrong, fontSize: 12 },
      formatter(p) {
        const c = p.data.raw;
        return `<div style="font-weight:600">${c.label}</div><div>${fmtDur(c.duration_ms)} (${c.share_pct}%) · ${c.app_count} 个应用</div>`;
      },
    },
    title: {
      text: totalMs > 0 ? fmtDur(totalMs) : '无数据',
      subtext: '分类总时长',
      left: 'center',
      top: '41%',
      textStyle: { color: tc.textStrong, fontSize: 17, fontWeight: 700 },
      subtextStyle: { color: tc.text, fontSize: 11 },
    },
    series: [
      {
        type: 'pie',
        radius: ['62%', '84%'],
        avoidLabelOverlap: true,
        padAngle: 2,
        itemStyle: { borderRadius: 5 },
        label: { show: false },
        emphasis: { scaleSize: 5 },
        data: categories.map(c => ({
          name: c.label,
          value: Math.max(1, Math.round(c.duration_ms / 1000)),
          itemStyle: { color: c.color },
          raw: c,
        })),
      },
    ],
  }, true);

  chart.off('click');
  if (onSelect) {
    chart.on('click', params => {
      if (params?.data?.raw?.key) onSelect(params.data.raw.key);
    });
  }
}

export function renderTimeSeriesChart(elId, seriesConfigs, opts = {}) {
  const chart = getChart(elId);
  if (!chart) return;
  const tc = themeColors();

  // Merge unique timestamps across series
  const tsSet = new Set();
  for (const s of seriesConfigs) {
    for (const b of (s.buckets || [])) tsSet.add(b.bucket_ts);
  }
  const sortedTs = Array.from(tsSet).sort((a, b) => a - b);

  if (!sortedTs.length) {
    chart.clear();
    chart.setOption({
      title: {
        text: opts.emptyText || '该时段暂无采样数据',
        left: 'center',
        top: 'middle',
        textStyle: { color: tc.text, fontSize: 12, fontWeight: 400 },
      },
    });
    return;
  }

  const labels = sortedTs.map(t => fmtShortClock(t));
  const series = seriesConfigs.map(s => {
    const map = new Map((s.buckets || []).map(b => [b.bucket_ts, b.avg * (s.scale || 1)]));
    return {
      name: s.name,
      type: s.type || 'line',
      step: s.step || false,
      smooth: s.step ? false : 0.28,
      showSymbol: sortedTs.length <= 20,
      symbolSize: 5,
      lineStyle: { width: 2, color: s.color },
      itemStyle: { color: s.color },
      areaStyle: s.area === false ? undefined : {
        color: new window.echarts.graphic.LinearGradient(0, 0, 0, 1, [
          { offset: 0, color: `${s.color}38` },
          { offset: 1, color: `${s.color}03` },
        ]),
      },
      data: sortedTs.map(t => (map.has(t) ? +map.get(t).toFixed(2) : null)),
      connectNulls: true,
    };
  });

  chart.setOption({
    animationDuration: 350,
    tooltip: {
      trigger: 'axis',
      backgroundColor: tc.tooltipBg,
      borderColor: tc.tooltipBorder,
      textStyle: { color: tc.textStrong, fontSize: 12 },
      valueFormatter: v => (v == null ? '-' : `${Number(v).toFixed(1)}${opts.unit || ''}`),
    },
    legend: series.length > 1 ? {
      top: 0,
      right: 8,
      textStyle: { color: tc.text, fontSize: 11 },
      itemWidth: 10,
      itemHeight: 6,
    } : undefined,
    grid: { left: 42, right: 14, top: series.length > 1 ? 26 : 14, bottom: 24 },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: tc.grid } },
      axisTick: { show: false },
      axisLabel: { color: tc.text, fontSize: 10 },
    },
    yAxis: {
      type: 'value',
      min: opts.min ?? 0,
      max: opts.max ?? null,
      splitLine: { lineStyle: { color: tc.grid } },
      axisLabel: { color: tc.text, fontSize: 10, formatter: `{value}${opts.ySuffix || ''}` },
    },
    series,
  }, true);
}

export function renderEnergyDailyChart(elId, dailyRows, avg30dCost) {
  const chart = getChart(elId);
  if (!chart) return;
  const tc = themeColors();
  const rows = (dailyRows || []).slice();
  const labels = rows.map(r => String(r.date || '').slice(5));
  const costs = rows.map(r => Number((r.balance_consumed || 0).toFixed(2)));
  const kwhs = rows.map(r => Number((r.power_consumed || 0).toFixed(2)));
  const markLine = avg30dCost != null && avg30dCost > 0
    ? {
        symbol: 'none',
        lineStyle: { color: '#f59e0b', type: 'dashed', width: 1.5 },
        label: {
          color: '#f59e0b',
          fontSize: 10,
          formatter: `30日均 ¥${Number(avg30dCost).toFixed(2)}`,
        },
        data: [{ yAxis: Number(avg30dCost) }],
      }
    : undefined;

  chart.setOption({
    animationDuration: 350,
    tooltip: {
      trigger: 'axis',
      backgroundColor: tc.tooltipBg,
      borderColor: tc.tooltipBorder,
      textStyle: { color: tc.textStrong, fontSize: 12 },
      formatter: params => {
        const idx = params[0]?.dataIndex ?? 0;
        const r = rows[idx];
        if (!r) return '';
        return `<strong>${r.date}</strong><br/>电费：¥${Number(r.balance_consumed || 0).toFixed(2)}<br/>用电：${Number(r.power_consumed || 0).toFixed(2)} kWh`;
      },
    },
    legend: {
      right: 8,
      top: 0,
      textStyle: { color: tc.text, fontSize: 11 },
      itemWidth: 10,
      itemHeight: 6,
    },
    grid: { left: 46, right: 44, top: 28, bottom: 26 },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: tc.grid } },
      axisTick: { show: false },
      axisLabel: { color: tc.text, fontSize: 10 },
    },
    yAxis: [
      {
        type: 'value',
        splitLine: { lineStyle: { color: tc.grid } },
        axisLabel: { color: tc.text, fontSize: 10, formatter: '¥{value}' },
      },
      {
        type: 'value',
        splitLine: { show: false },
        axisLabel: { color: tc.text, fontSize: 10, formatter: '{value}度' },
      },
    ],
    series: [
      {
        name: '日电费 (¥)',
        type: 'bar',
        yAxisIndex: 0,
        data: costs,
        barMaxWidth: 18,
        itemStyle: { color: '#6366f1', borderRadius: [4, 4, 0, 0] },
        markLine,
      },
      {
        name: '日用电 (kWh)',
        type: 'line',
        yAxisIndex: 1,
        smooth: true,
        showSymbol: false,
        data: kwhs,
        lineStyle: { color: '#10b981', width: 2 },
        itemStyle: { color: '#10b981' },
      },
    ],
  }, true);
}

export function renderEnergyMeterChart(elId, samples) {
  const chart = getChart(elId);
  if (!chart) return;
  const tc = themeColors();
  const okRows = (samples || []).filter(s => s.ok && (s.balance != null || s.power != null));
  const labels = okRows.map(s => {
    const d = new Date((s.ts || 0) * 1000);
    return `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${fmtShortClock(d.getTime())}`;
  });
  chart.setOption({
    animationDuration: 300,
    tooltip: {
      trigger: 'axis',
      backgroundColor: tc.tooltipBg,
      borderColor: tc.tooltipBorder,
      textStyle: { color: tc.textStrong, fontSize: 12 },
    },
    legend: { right: 8, top: 0, textStyle: { color: tc.text, fontSize: 11 }, itemWidth: 10, itemHeight: 6 },
    grid: { left: 46, right: 44, top: 28, bottom: 26 },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: tc.grid } },
      axisTick: { show: false },
      axisLabel: { color: tc.text, fontSize: 10 },
    },
    yAxis: [
      {
        type: 'value',
        scale: true,
        splitLine: { lineStyle: { color: tc.grid } },
        axisLabel: { color: tc.text, fontSize: 10, formatter: '¥{value}' },
      },
      {
        type: 'value',
        scale: true,
        splitLine: { show: false },
        axisLabel: { color: tc.text, fontSize: 10, formatter: '{value}度' },
      },
    ],
    series: [
      {
        name: '余额 (¥)',
        type: 'line',
        yAxisIndex: 0,
        smooth: true,
        showSymbol: false,
        data: okRows.map(s => s.balance),
        lineStyle: { color: '#f59e0b', width: 2 },
        itemStyle: { color: '#f59e0b' },
        areaStyle: { color: 'rgba(245,158,11,0.12)' },
      },
      {
        name: '余电 (kWh)',
        type: 'line',
        yAxisIndex: 1,
        smooth: true,
        showSymbol: false,
        data: okRows.map(s => s.power),
        lineStyle: { color: '#06b6d4', width: 2 },
        itemStyle: { color: '#06b6d4' },
      },
    ],
  }, true);
}

export function renderEnergyAcChart(elId, acSamples) {
  const chart = getChart(elId);
  if (!chart) return;
  const tc = themeColors();
  const okRows = (acSamples || []).filter(s => s.ok);
  const labels = okRows.map(s => {
    const d = new Date((s.ts || 0) * 1000);
    return `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${fmtShortClock(d.getTime())}`;
  });
  chart.setOption({
    animationDuration: 300,
    tooltip: {
      trigger: 'axis',
      backgroundColor: tc.tooltipBg,
      borderColor: tc.tooltipBorder,
      textStyle: { color: tc.textStrong, fontSize: 12 },
    },
    legend: { right: 8, top: 0, textStyle: { color: tc.text, fontSize: 11 }, itemWidth: 10, itemHeight: 6 },
    grid: { left: 48, right: 44, top: 28, bottom: 26 },
    xAxis: {
      type: 'category',
      data: labels,
      axisLine: { lineStyle: { color: tc.grid } },
      axisTick: { show: false },
      axisLabel: { color: tc.text, fontSize: 10 },
    },
    yAxis: [
      {
        type: 'value',
        min: 0,
        splitLine: { lineStyle: { color: tc.grid } },
        axisLabel: { color: tc.text, fontSize: 10, formatter: '{value}W' },
      },
      {
        type: 'value',
        scale: true,
        splitLine: { show: false },
        axisLabel: { color: tc.text, fontSize: 10, formatter: '{value}°C' },
      },
    ],
    series: [
      {
        name: '功率 (W)',
        type: 'line',
        yAxisIndex: 0,
        smooth: true,
        showSymbol: false,
        data: okRows.map(s => s.realtime_power_w),
        lineStyle: { color: '#6366f1', width: 2 },
        itemStyle: { color: '#6366f1' },
        areaStyle: { color: 'rgba(99,102,241,0.14)' },
      },
      {
        name: '室内温度',
        type: 'line',
        yAxisIndex: 1,
        smooth: true,
        showSymbol: false,
        data: okRows.map(s => s.indoor_temp),
        lineStyle: { color: '#10b981', width: 2 },
        itemStyle: { color: '#10b981' },
      },
      {
        name: '室外温度',
        type: 'line',
        yAxisIndex: 1,
        smooth: true,
        showSymbol: false,
        data: okRows.map(s => s.outdoor_temp),
        lineStyle: { color: '#06b6d4', width: 1.5, type: 'dashed' },
        itemStyle: { color: '#06b6d4' },
      },
    ],
  }, true);
}
