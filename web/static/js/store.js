// Graphite Ledger · Minimal Reactive Store + SWR Cache + Raw Echo Ring Buffer

import { todayISO } from './util/time.js';

const listeners = new Map();
const swrCache = new Map();

function initialTheme() {
  const saved = localStorage.getItem('keeper_theme');
  if (saved === 'paper' || saved === 'light') return 'paper';
  if (saved === 'graphite' || saved === 'dark') return 'graphite';
  return 'graphite';
}

export const state = {
  token: localStorage.getItem('keeper_token') || '',
  theme: initialTheme(), // 'graphite' | 'paper'
  debugL3: localStorage.getItem('keeper_debug_l3') === '1',

  // Routing
  route: 'now',
  subRoute: '',

  // Global Time & Device Lens
  timePreset: localStorage.getItem('keeper_time_preset') || 'today', // 'today' | '24h' | '7d' | '30d' | 'custom'
  dateISO: todayISO(),
  customFrom: null,
  customTo: null,
  deviceId: localStorage.getItem('keeper_device_id') || '',

  // Timeline filters
  mergeGapSec: 60,
  minDurSec: 1,
  onlyActive: false,
  timelineFilterApp: '',

  // Memory filters
  memoryMode: 'gallery', // 'gallery' | 'journal' | 'mixed'
  memoryScope: 'range',  // 'range' | '30d'
  assetKind: '',
  memorySearch: '',
  memoryDateChapter: '',

  // Machines sub-view
  machinesSub: 'devices', // 'devices' | 'telemetry' | 'net' | 'apps'
  netSeriesMetric: 'rtt', // 'rtt' | 'jitter' | 'loss' | 'throughput'
  netSeriesRange: '24h',

  // Focus timer
  activeSession: null,

  // Domain payloads
  status: null,
  devices: [],
  insights: null,
  pickupsTotal: 0,
  ambientEnergy: null,
  blocks: [],
  spineBlocks: [],
  spineSamples: [],
  acRange: '24h',
  energyRange: '24h',
  simBusy: false,
  simRevision: 0,
  simOpen: false,
  sessions: [],
  sessions24h: [],
  assets: [],
  journal: [],
  metrics: {
    cpu: [], mem: [], rx: [], tx: [],
    batLvl: [], batTemp: [], batChg: [], screenOn: [], mobRx: [], mobTx: [],
  },
  netOverview: null,
  netSeries: null,
  netBenchmarks: null,
  netEvents: null,
  netDiagnostics: null,
  routersOverview: null,
  routerMetrics: {},
  fleetOverview: null,
  fleetDiscovery: null,
  fleetManifest: null,
  fleetAudit: [],
  domainSyncPlan: null,
  storageTier: 0,
  storageNamespace: 'keeper',
  storageObjects: [],
  serviceLogViewer: null,
  energyOverview: null,
  acDetail: null,
  acModel: null,
  acModelBaseline: null,
  acSimParams: null,
  acSimLatencyMs: 0,
  cameraOverview: null,
  cameraDateISO: todayISO(),
  cameraSelectedAssetId: '',

  // App metadata cache
  appIcons: new Map(),
  appLabels: new Map(),
  appEntities: [],
  appEntitiesLoaded: false,

  // UI Overlays
  drawerOpen: false,
  drawerStack: [],
  dockOpen: false,
  paletteOpen: false,
  gateOpen: false,
  echoLog: [], // last 50 API requests
};

export function subscribe(key, fn) {
  if (!listeners.has(key)) listeners.set(key, new Set());
  listeners.get(key).add(fn);
  return () => listeners.get(key)?.delete(fn);
}

export function emit(key, payload) {
  listeners.get(key)?.forEach(fn => {
    try { fn(payload); } catch (e) { console.error(e); }
  });
  if (key !== '*') {
    listeners.get('*')?.forEach(fn => {
      try { fn(key, payload); } catch (e) { console.error(e); }
    });
  }
}

export function recordEcho(entry) {
  state.echoLog.unshift(entry);
  if (state.echoLog.length > 50) state.echoLog.length = 50;
  emit('echo', state.echoLog);
}

export function clearEcho() {
  state.echoLog = [];
  emit('echo', state.echoLog);
}

export function swrGet(key, ttlMs) {
  const hit = swrCache.get(key);
  if (!hit) return null;
  if (Date.now() - hit.ts > ttlMs) return null;
  return hit.data;
}

export function swrSet(key, data) {
  swrCache.set(key, { ts: Date.now(), data });
}

export function swrInvalidate(prefix = '') {
  if (!prefix) {
    swrCache.clear();
    return;
  }
  for (const k of swrCache.keys()) {
    if (k.startsWith(prefix)) swrCache.delete(k);
  }
}

export function deviceById(id) {
  return state.devices.find(d => d.id === id) || null;
}

export function isMobileDevice(id) {
  const d = deviceById(id);
  if (d) return d.os === 'android';
  return String(id || '').toLowerCase().startsWith('android');
}

export function resolveApp(processName, deviceId, fallbackTitle) {
  const p = String(processName || 'unknown');
  const lk = p.toLowerCase();
  const label =
    state.appLabels.get(`${deviceId || ''}:${lk}`) ||
    state.appLabels.get(lk) ||
    (p.includes('.') && !lk.endsWith('.exe') && fallbackTitle ? fallbackTitle : p);
  const iconUrl =
    state.appIcons.get(`${deviceId || ''}:${lk}`) ||
    state.appIcons.get(lk) ||
    '';
  return { label, raw: p, iconUrl };
}
