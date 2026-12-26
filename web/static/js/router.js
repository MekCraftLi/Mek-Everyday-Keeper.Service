// Hash Router (#/now, #/days, #/memory, #/machines/*, #/home/*)

import { state, emit } from './store.js';

const LEGACY_MAP = {
  overview: 'now',
  timeline: 'days',
  gallery: 'memory',
  journal: 'memory',
  telemetry: 'machines/telemetry',
  netlinks: 'machines/net',
  energy: 'home/energy',
  ac: 'home/lab',
  camera: 'home/camera',
};


export function parseHash(rawHash = window.location.hash) {
  if (rawHash === '#workspace-main') rawHash = '';
  let cleaned = String(rawHash || '').replace(/^#\/?/, '').trim();
  if (!cleaned) cleaned = localStorage.getItem('keeper_route') || 'now';
  if (LEGACY_MAP[cleaned]) cleaned = LEGACY_MAP[cleaned];
  const parts = cleaned.split('/').filter(Boolean);
  const top = parts[0] || 'now';
  let sub = parts[1] || '';

  if (top === 'machines') {
    if (!['devices', 'services', 'telemetry', 'net', 'storage', 'env', 'apps'].includes(sub)) sub = 'devices';
    return { route: 'machines', subRoute: sub };
  }
  if (top === 'home') {
    if (!['energy', 'ac', 'lab', 'camera'].includes(sub)) sub = 'energy';
    return { route: 'home', subRoute: sub };
  }
  if (['now', 'days', 'memory'].includes(top)) {
    return { route: top, subRoute: sub };
  }
  return { route: 'now', subRoute: '' };
}

export function navigate(path) {
  const clean = String(path || 'now').replace(/^#\/?/, '');
  const target = `#/${clean}`;
  if (window.location.hash !== target) {
    window.location.hash = target;
  } else {
    syncRouteFromHash();
  }
}

export function syncRouteFromHash() {
  const { route, subRoute } = parseHash(window.location.hash);
  if (window.location.hash === '#journal') state.memoryMode = 'journal';
  state.route = route;
  state.subRoute = subRoute;
  if (route === 'machines' && subRoute) state.machinesSub = subRoute;
  localStorage.setItem('keeper_route', subRoute ? `${route}/${subRoute}` : route);
  emit('route', { route, subRoute });
}

export function initRouter() {
  window.addEventListener('hashchange', syncRouteFromHash);
  syncRouteFromHash();
}
