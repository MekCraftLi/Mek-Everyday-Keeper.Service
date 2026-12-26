// Graphite Ledger · Unified ECharts Theme, Instance Manager & Readout-Bar Sync


const instances = new Map();
let resizeObs = null;

function cssVar(name, fallback = '') {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || fallback;
}

export function palette() {
  return {
    bgPanel:   cssVar('--bg-panel', '#181D22'),
    bgRaised:  cssVar('--bg-raised', '#1E242B'),
    fg1:       cssVar('--fg-1', '#ECE6D8'),
    fg2:       cssVar('--fg-2', '#B0A997'),
    fg3:       cssVar('--fg-3', '#8D8676'),
    rule1:     cssVar('--rule-1', 'rgba(236,230,216,.07)'),
    rule2:     cssVar('--rule-2', 'rgba(236,230,216,.13)'),
    rule3:     cssVar('--rule-3', 'rgba(236,230,216,.22)'),
    live:      cssVar('--v-live', '#5FD4C4'),
    history:   cssVar('--v-history', '#D2CBBA'),
    shadow:    cssVar('--v-shadow', '#7FB2E5'),
    raw:       cssVar('--v-raw', '#8D8676'),
    pass:      cssVar('--s-pass', '#7FC79A'),
    warn:      cssVar('--s-warn', '#E8B04B'),
    crit:      cssVar('--s-crit', '#E5583C'),
    muted:     cssVar('--s-muted', '#6E7884'),
    devWin:    cssVar('--dev-win', '#6FB3AD'),
    devPhone:  cssVar('--dev-phone', '#C99A5B'),
    devServer: cssVar('--dev-server', '#7C9CC7'),
    loadAc:    cssVar('--load-ac', '#C47D5E'),
    loadOther: cssVar('--load-other', '#9AA5AE'),
    tIndoor:   cssVar('--t-indoor', '#D99A6C'),
    tOutdoor:  cssVar('--t-outdoor', '#7C9CC7'),
    tTarget:   cssVar('--t-target', '#ECE6D8'),
    mono:      cssVar('--font-mono', 'ui-monospace, monospace'),
    ui:        cssVar('--font-ui', 'system-ui, sans-serif'),
    series: [
      cssVar('--series-1', '#6FB3AD'),
      cssVar('--series-2', '#C99A5B'),
      cssVar('--series-3', '#7C9CC7'),
      cssVar('--series-4', '#C47D5E'),
      cssVar('--series-5', '#94AD6E'),
      cssVar('--series-6', '#B98CA0'),
      cssVar('--series-7', '#9AA5AE'),
      cssVar('--series-8', '#C9B46A'),
    ],
  };
}

export function baseChartOption(overrides = {}) {
  const p = palette();
  return {
    animation: false,
    backgroundColor: 'transparent',
    textStyle: { fontFamily: p.ui, color: p.fg2, fontSize: 12 },
    color: p.series,
    grid: { top: 28, right: 16, bottom: 28, left: 48, containLabel: false },
    tooltip: {
      trigger: 'axis',
      confine: true,
      backgroundColor: p.bgRaised,
      borderColor: p.rule3,
      borderWidth: 1,
      padding: [6, 10],
      textStyle: { color: p.fg1, fontFamily: p.mono, fontSize: 12 },
      axisPointer: {
        type: 'line',
        lineStyle: { color: p.fg2, width: 1, type: 'dashed' },
      },
      extraCssText: 'border-radius:10px;box-shadow:0 8px 24px rgba(0,0,0,.35);',
    },
    ...overrides,
  };
}

export function axisStyle() {
  const p = palette();
  return {
    axisLine: { lineStyle: { color: p.rule2, width: 1 } },
    axisTick: { lineStyle: { color: p.rule2 } },
    axisLabel: { color: p.fg3, fontFamily: p.mono, fontSize: 11, hideOverlap:true },
    splitLine: { lineStyle: { color: p.rule1, type: 'dashed', width: 1 } },
  };
}

export function mountChart(elOrId, option, { readoutEl = null, formatReadout = null, onClick = null, group = null } = {}) {
  const el = typeof elOrId === 'string' ? document.getElementById(elOrId) : elOrId;
  if (!el || !globalThis.echarts) return null;

  for (const [node,chart] of instances) {
    if (!node.isConnected) {
      resizeObs?.unobserve(node);
      chart.dispose();
      instances.delete(node);
    }
  }
  let inst = instances.get(el);
  if (inst && inst.isDisposed?.()) {
    instances.delete(el);
    inst = null;
  }
  if (!inst) {
    inst = globalThis.echarts.init(el, null, { renderer: 'canvas' });
    instances.set(el, inst);
    if (!resizeObs && globalThis.ResizeObserver) {
      resizeObs = new ResizeObserver(entries => {
        for (const entry of entries) {
          const chart = instances.get(entry.target);
          if (chart && !chart.isDisposed?.()) chart.resize();
        }
      });
    }
    resizeObs?.observe(el);
  }

  // Keep legend and tooltip swatches aligned with custom line colors.
  for (const series of option.series || []) {
    if (series.type === 'line' && series.lineStyle?.color && !series.itemStyle) {
      series.itemStyle = {color:series.lineStyle.color};
    }
  }
  inst.setOption(option, { notMerge: true });
  if (option.dataZoom) {
    inst.off('datazoom');
    inst.on('datazoom', event => {
      const {start,end} = event.batch?.[0] || event;
      if (start != null && end != null) el.toggleAttribute('data-zoomed',start>0 || end<100);
    });
  }
  if (group) {
    inst.group = group;
    globalThis.echarts.connect(group);
  }

  // Optional top readout bar binding (Graphite Ledger signature pattern)
  if (readoutEl && formatReadout) {
    inst.off('updateAxisPointer');
    inst.on('updateAxisPointer', ev => {
      const idx = ev.axesInfo?.[0]?.value;
      if (idx !== undefined && idx !== null) {
        const html = formatReadout(idx, ev);
        if (html) readoutEl.innerHTML = html;
      }
    });
  }
  if (onClick) {
    inst.off('click');
    inst.on('click', onClick);
  }
  return inst;
}

export function disposeAllCharts() {
  for (const [el, inst] of instances.entries()) {
    try {
      resizeObs?.unobserve(el);
      inst.dispose();
    } catch {}
  }
  instances.clear();
}

export function resizeAllCharts() {
  for (const [el, inst] of instances.entries()) {
    if (!document.body.contains(el)) {
      try {
        resizeObs?.unobserve(el);
        inst.dispose();
      } catch {}
      instances.delete(el);
      continue;
    }
    try {
      if (!inst.isDisposed?.()) inst.resize();
    } catch {}
  }
}
