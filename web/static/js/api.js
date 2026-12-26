// Graphite Ledger · Unified API Client (Bearer Auth, Raw Echo Logging, Blob LRU, Abort)

import { state, emit, recordEcho } from './store.js';
import { getCachedBlobURL, setCachedBlobURL } from './util/blob-cache.js';

export async function api(path, opts = {}) {
  const method = (opts.method || 'GET').toUpperCase();
  const t0 = performance.now();
  const headers = { ...(opts.headers || {}) };
  if (state.token) {
    headers.Authorization = `Bearer ${state.token}`;
  }
  if (opts.body && !(opts.body instanceof Blob) && !(opts.body instanceof ArrayBuffer) && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json';
  }

  let res;
  let status = 0;
  let sizeBytes = 0;
  let responseData = null;
  let errorText = '';

  try {
    res = await fetch(path, {
      method,
      headers,
      body: opts.body,
      signal: opts.signal,
    });
    status = res.status;

    if (status === 401) {
      errorText = 'HTTP 401: 令牌无效或已过期';
      recordEcho({ ts: Date.now(), method, url: path, status, ms: Math.round(performance.now() - t0), bytes: 0, ok: false, error: errorText });
      emit('auth-401', errorText);
      throw new Error(errorText);
    }
    if (status === 403) {
      errorText = 'HTTP 403: 已认证但无权访问该资源';
      recordEcho({ ts: Date.now(), method, url: path, status, ms: Math.round(performance.now() - t0), bytes: 0, ok: false, error: errorText });
      throw new Error(errorText);
    }
    if (!res.ok) {
      const txt = await res.text().catch(() => '');
      errorText = `HTTP ${status}: ${txt.slice(0, 200)}`;
      recordEcho({ ts: Date.now(), method, url: path, status, ms: Math.round(performance.now() - t0), bytes: txt.length, ok: false, error: errorText });
      throw new Error(errorText);
    }

    if (opts.blob) {
      const blob = await res.blob();
      sizeBytes = blob.size;
      if (!opts.silentEcho) {
        recordEcho({ ts: Date.now(), method, url: path, status, ms: Math.round(performance.now() - t0), bytes: sizeBytes, ok: true, preview: `[Blob ${blob.type || 'binary'} ${sizeBytes}B]` });
      }
      return blob;
    }

    const text = await res.text();
    sizeBytes = text.length;
    responseData = text ? JSON.parse(text) : {};
    if (!opts.silentEcho) {
      recordEcho({ ts: Date.now(), method, url: path, status, ms: Math.round(performance.now() - t0), bytes: sizeBytes, ok: true, data: responseData });
    }
    return responseData;
  } catch (err) {
    if (err.name === 'AbortError') throw err;
    if (!errorText) {
      recordEcho({ ts: Date.now(), method, url: path, status, ms: Math.round(performance.now() - t0), bytes: 0, ok: false, error: err.message });
    }
    throw err;
  }
}

export async function fetchAssetObjectURL(assetId, thumb = false) {
  if (!assetId) return '';
  const key = `${assetId}:${thumb ? 't' : 'o'}`;
  const cached = getCachedBlobURL(key);
  if (cached) return cached;
  try {
    const blob = await api(`/api/v1/assets/${encodeURIComponent(assetId)}${thumb ? '?thumb=1' : ''}`, { blob: true, silentEcho: true });
    return setCachedBlobURL(key, blob);
  } catch {
    return '';
  }
}

export async function downloadAuthCsv(url, filename) {
  const blob = await api(url, { blob: true });
  const blobUrl = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = blobUrl;
  a.download = filename || 'keeper-export.csv';
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(blobUrl), 2000);
}

// Domain API Helpers
export const fetchStatus = () => api('/api/v1/status');
export const fetchDevices = () => api('/api/v1/devices');
export const fetchAppEntities = () => api('/api/v1/query/entities?kind=app_info&limit=1000');

export const fetchInsights = ({ from, to, days = 7, tzOffset, deviceId = '' }) => {
  const dq = deviceId ? `&device_id=${encodeURIComponent(deviceId)}` : '';
  return api(`/api/v1/query/insights?from=${from}&to=${to}&days=${days}&tz_offset_min=${tzOffset}${dq}`);
};

export const fetchTimeline = ({ from, to, mergeGap = 60, minDur = 1, deviceId = '', signal }) => {
  const dq = deviceId ? `&device_id=${encodeURIComponent(deviceId)}` : '';
  return api(`/api/v1/query/timeline?from=${from}&to=${to}&merge_gap_sec=${mergeGap}&min_duration_sec=${minDur}${dq}`, { signal });
};

export const fetchSessions = ({ from, to, limit = 200 }) =>
  api(`/api/v1/sessions?from=${from}&to=${to}&limit=${limit}`);

export const startSession = ({ title, source = 'web' }) =>
  api('/api/v1/sessions/start', { method: 'POST', body: JSON.stringify({ title, source }) });

export const stopSession = () =>
  api('/api/v1/sessions/stop', { method: 'POST', body: '{}' });

export const backfillSession = payload =>
  api('/api/v1/sessions/backfill', { method: 'POST', body: JSON.stringify(payload) });

export const deleteSession = id =>
  api(`/api/v1/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' });

export const fetchAssets = ({ from, to, limit = 300, kind = '', deviceId = '' }) => {
  const kq = kind ? `&kind=${encodeURIComponent(kind)}` : '';
  const dq = deviceId ? `&device_id=${encodeURIComponent(deviceId)}` : '';
  return api(`/api/v1/query/assets?from=${from}&to=${to}&limit=${limit}&with_annotations=true${kq}${dq}`);
};

export const createAnnotation = ({ targetId, kind = 'note', content }) =>
  api('/api/v1/annotations', {
    method: 'POST',
    body: JSON.stringify({ target_type: 'asset', target_id: targetId, kind, content, created_by: 'user' }),
  });

export const fetchJournal = ({ from, to, limit = 50 }) =>
  api(`/api/v1/journal?from=${from}&to=${to}&limit=${limit}`);

export const createJournal = payload =>
  api('/api/v1/journal', { method: 'POST', body: JSON.stringify(payload) });

export const updateJournal = (id, payload) =>
  api(`/api/v1/journal/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(payload) });

export const deleteJournal = id =>
  api(`/api/v1/journal/${encodeURIComponent(id)}`, { method: 'DELETE' });

export const uploadAssetBinary = (ulid, blob, headers) =>
  api(`/api/v1/ingest/assets/${encodeURIComponent(ulid)}`, {
    method: 'PUT',
    body: blob,
    headers,
  });

export const fetchMetric = ({ metric, from, to, step = '60s', deviceId = '' }) => {
  const dq = deviceId ? `&device_id=${encodeURIComponent(deviceId)}` : '';
  return api(`/api/v1/query/metrics?metric=${encodeURIComponent(metric)}&from=${from}&to=${to}&step=${encodeURIComponent(step)}${dq}`);
};

export const fetchNetOverview = () => api('/api/v1/net/links/overview');
export const fetchNetSeries = (range = '24h') => api(`/api/v1/net/links/series?range=${encodeURIComponent(range)}`);
export const fetchNetBenchmarks = (limit = 30) => api(`/api/v1/net/links/benchmarks?limit=${limit}`);
export const fetchNetEvents = (limit = 50) => api(`/api/v1/net/links/events?limit=${limit}`);
export const fetchNetDiagnostics = () => api('/api/v1/net/links/diagnostics');

export const fetchRoutersOverview = () => api('/api/v1/routers/overview');
export const triggerRouterProbe = () => api('/api/v1/routers/probe', { method: 'POST', body: '{}' });

export const fetchEnergyOverview = (range = '7d') => api(`/api/v1/energy/overview?range=${encodeURIComponent(range)}`);
export const triggerMeterSample = () => api('/api/v1/energy/sample', { method: 'POST', body: '{}' });
export const testFeishuNotify = () => api('/api/v1/energy/test-notify', { method: 'POST', body: '{}' });
export const putEnergyConfig = patch => api('/api/v1/energy/config', { method: 'PUT', body: JSON.stringify(patch) });

export const fetchAcDetail = (range = '24h') => api(`/api/v1/energy/ac/detail?range=${encodeURIComponent(range)}`);
export const triggerAcSample = () => api('/api/v1/energy/ac/sample', { method: 'POST', body: '{}' });
export const submitAcFeedback = payload => api('/api/v1/energy/ac/feedback', { method: 'POST', body: JSON.stringify(payload) });
export const fetchAcModel = (params = {}, signal = undefined) => {
  const qs = new URLSearchParams();
  Object.entries(params || {}).forEach(([k, v]) => {
    if (v !== null && v !== undefined && v !== '') qs.set(k, String(v));
  });
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return api(`/api/v1/energy/ac/model${suffix}`, { signal });
};

export const fetchCameraOverview = (date = '') => {
  const qs = date ? `?date=${encodeURIComponent(date)}` : '';
  return api(`/api/v1/camera/overview${qs}`);
};
export const fetchCameraBattery = (hours = 6) => api(`/api/v1/camera/battery?hours=${encodeURIComponent(hours)}`);
export const synthesizeCameraVideo = (date, cleanup = true) => api('/api/v1/camera/video', {
  method: 'POST',
  body: JSON.stringify({ date, cleanup }),
});
export const triggerCameraProbe = () => api('/api/v1/camera/probe', { method: 'POST', body: '{}' });
export const triggerCameraCapture = () => api('/api/v1/camera/capture', { method: 'POST', body: '{}' });
export const sendCameraControl = payload => api('/api/v1/camera/control', { method: 'POST', body: JSON.stringify(payload) });
export const putCameraConfig = cfg => api('/api/v1/camera/config', { method: 'PUT', body: JSON.stringify(cfg) });

// Unified MEK Fleet Spec Maintainer & Public 3-Tier Storage Gateway APIs
export const fetchFleetOverview = () => api('/api/v1/fleet/overview');
export const probeFleetNode = id => api(`/api/v1/fleet/nodes/${encodeURIComponent(id)}/probe`, { method: 'POST', body: '{}' });
export const syncFleetNode = id => api(`/api/v1/fleet/nodes/${encodeURIComponent(id)}/sync`, { method: 'POST', body: '{}' });
export const upsertFleetNode = (id, node) => api(`/api/v1/fleet/nodes/${encodeURIComponent(id)}`, { method: 'PUT', body: JSON.stringify(node) });
export const fetchFleetDiscovery = () => api('/api/v1/fleet/discovery');
export const controlFleetService = (id, action, confirm = false) =>
  api(`/api/v1/fleet/services/${encodeURIComponent(id)}/action`, {
    method: 'POST',
    body: JSON.stringify({ action, confirm }),
  });
export const fetchFleetServiceLogs = (id, lines = 80) =>
  api(`/api/v1/fleet/services/${encodeURIComponent(id)}/logs?lines=${encodeURIComponent(lines)}`);
export const syncFleetDomains = (apply = false) =>
  api('/api/v1/fleet/domains/sync', { method: 'POST', body: JSON.stringify({ apply }) });
export const controlMekNet = (action, linkId = '') =>
  api('/api/v1/fleet/net/control', { method: 'POST', body: JSON.stringify({ action, link_id: linkId }) });
export const fetchFleetManifest = () => api('/api/v1/fleet/manifest');
export const renderFleetManifest = () => api('/api/v1/fleet/manifest/render', { method: 'POST', body: '{}' });
export const fetchFleetAudit = (limit = 50) => api(`/api/v1/fleet/audit?limit=${encodeURIComponent(limit)}`);
export const fetchStorageList = (tier, namespace) =>
  api(`/api/v1/storage/list?tier=${encodeURIComponent(tier)}&namespace=${encodeURIComponent(namespace)}`);
export const runStorageBackup = (jobId = 'hub-control-plane') =>
  api('/api/v1/storage/backup', { method: 'POST', body: JSON.stringify({ job_id: jobId }) });
export const runStorageHygiene = (dryRun = true) =>
  api('/api/v1/storage/hygiene', { method: 'POST', body: JSON.stringify({ dry_run: dryRun }) });
