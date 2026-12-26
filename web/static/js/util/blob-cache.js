// LRU ObjectURL cache (max 200 entries) with automatic revocation

const MAX_ENTRIES = 200;
const cache = new Map();

export function getCachedBlobURL(key) {
  if (!cache.has(key)) return '';
  const url = cache.get(key);
  cache.delete(key);
  cache.set(key, url);
  return url;
}

export function setCachedBlobURL(key, blob) {
  if (cache.has(key)) {
    const old = cache.get(key);
    cache.delete(key);
    try { URL.revokeObjectURL(old); } catch {}
  }
  const url = URL.createObjectURL(blob);
  cache.set(key, url);
  while (cache.size > MAX_ENTRIES) {
    const oldestKey = cache.keys().next().value;
    const oldestUrl = cache.get(oldestKey);
    cache.delete(oldestKey);
    try { URL.revokeObjectURL(oldestUrl); } catch {}
  }
  return url;
}

export function clearBlobCache() {
  for (const url of cache.values()) {
    try { URL.revokeObjectURL(url); } catch {}
  }
  cache.clear();
}
