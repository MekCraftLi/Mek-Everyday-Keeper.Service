export const store = {
  token: localStorage.getItem('keeper_token') || '',
  theme: localStorage.getItem('keeper_theme') || 'dark',
  tab: localStorage.getItem('keeper_tab') || 'overview',
  dateISO: '',
  rangeMode: 'day', // 'day' | '7d'
  deviceId: localStorage.getItem('keeper_device_id') || '',
  assetKind: '',
  assetScope: 'range', // 'range' | '30d'
  selectedCategory: '',
  autoRefresh: false,
  refreshTimer: null,

  status: null,
  devices: [],
  insights: null,
  pickupsTotal: 0,
  ambientEnergy: null,
  blocks: [],
  sessions: [],
  sessions24h: [],
  journal: [],
  assets: [],
  metrics: {
    cpu: [],
    mem: [],
    rx: [],
    tx: [],
    batLvl: [],
    batTemp: [],
    batChg: [],
    screenOn: [],
    mobRx: [],
    mobTx: [],
  },
  appIcons: new Map(),
  appLabels: new Map(),
  imgCache: new Map(),

  // Timeline view window
  fullStartMs: 0,
  fullEndMs: 0,
  viewStartMs: 0,
  viewEndMs: 0,
  activeSession: null,
  lbIndex: -1,
  pendingBackfill: null,
};

export async function apiFetch(path, opts = {}) {
  const headers = Object.assign({}, opts.headers || {}, {
    Authorization: 'Bearer ' + store.token,
  });
  if (opts.body && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json';
  }
  const res = await fetch(path, { ...opts, headers });
  if (!res.ok) {
    const txt = await res.text();
    throw new Error(`HTTP ${res.status}: ${txt}`);
  }
  return res.json();
}

export async function fetchImageURL(assetID, thumb = false) {
  const key = `${assetID}:${thumb ? 't' : 'o'}`;
  if (store.imgCache.has(key)) return store.imgCache.get(key);
  const res = await fetch(`/api/v1/assets/${encodeURIComponent(assetID)}${thumb ? '?thumb=1' : ''}`, {
    headers: { Authorization: 'Bearer ' + store.token },
  });
  if (!res.ok) return '';
  const url = URL.createObjectURL(await res.blob());
  store.imgCache.set(key, url);
  return url;
}

export function deviceById(id) {
  return store.devices.find(d => d.id === id) || null;
}

export function isMobileDevice(deviceId) {
  const d = deviceById(deviceId);
  if (d) return d.os === 'android';
  return String(deviceId || '').toLowerCase().startsWith('android');
}

export function resolveApp(processName, deviceId, fallbackTitle) {
  const p = String(processName || 'unknown');
  const lk = p.toLowerCase();
  const label =
    store.appLabels.get(`${deviceId || ''}:${lk}`) ||
    store.appLabels.get(lk) ||
    (p.includes('.') && !lk.endsWith('.exe') && fallbackTitle ? fallbackTitle : p);
  const iconUrl =
    store.appIcons.get(`${deviceId || ''}:${lk}`) ||
    store.appIcons.get(lk) ||
    '';
  return { label, raw: p, iconUrl };
}
