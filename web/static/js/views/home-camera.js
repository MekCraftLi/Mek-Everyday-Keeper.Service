// Home Camera · BK7252NL Hourly Snapshot & Auto-IR Control

import { state } from '../store.js';
import {
  fetchAssetObjectURL, triggerCameraProbe, triggerCameraCapture,
  sendCameraControl, putCameraConfig, fetchCameraBattery, synthesizeCameraVideo,
} from '../api.js';
import {
  esc, numUnit, fmtBytes, fmtClock, fmtRelTime, fmtNumRaw, renderStatusBadge,
} from '../util/format.js';
import { shiftISO, todayISO } from '../util/time.js';
import { readings } from '../viz/instruments.js';
import { renderCameraBatteryChart } from '../viz/charts.js';
import { panelHTML } from '../ui/panel.js';
import { openLightboxById } from '../ui/lightbox.js';
import { toast } from '../ui/toast.js';

let stripFilter = 'all'; // 'all' | 'auto' | 'ir'
let stripHour = null; // null | 0..23
let previewMode = 'snapshot'; // 'live' | 'snapshot'
let batteryHours = 6;
let batteryData = null;
let batteryTimer = null;
let timelapseTimer = null;
let thumbObserver = null;
let streamAbort = null;
let streamReconnectTimer = null;
let streamRetryDelayMs = 1000;
let liveObjectUrl = '';
let videoObjectUrl = '';
let hashListenerBound = false;
let framePlayer = {
  playing: false,
  timer: null,
  idx: 0,
  totalFrames: 0,
  encodedFps: 6,
  playFps: 2,
  video: null,
  cache: new Map(),
  token: 0,
};
let currentTransportMode = 'direct';
let streamStats = {
  active: false,
  connecting: false,
  fps: 0,
  avgMs: 0,
  lastMs: 0,
  kbps: 0,
  frames: 0,
  lastBytes: 0,
  luma: null,
  irOn: false,
  via: '',
  res: '640×480',
  error: '',
};

function transportModeLabel(mode) {
  return mode === 'ssh_tunnel' ? 'SSH 隧道 (ssh_tunnel)' : 'P2P 直连 (direct)';
}

function transportChipText(mode, via = '') {
  if (via === 'direct+udp') return 'P2P UDP 流';
  if (via === 'direct') return 'P2P 直连';
  if (via) return `SSH · ${via}`;
  return mode === 'ssh_tunnel' ? 'SSH 隧道' : 'P2P 直连';
}

function viaTargetLabel(via, trCfg = {}) {
  if (via === 'push') return '主动推送 (push)';
  if (via === 'direct+udp') return 'P2P UDP 流';
  if (via === 'direct') return 'P2P 直连 (f2p-lan)';
  if (via) return via;
  if (trCfg.mode === 'ssh_tunnel') return trCfg.ssh_target || 'SSH 隧道';
  return 'IPIP 直连 (f2p-lan)';
}

function stopTimelapse() {
  if (timelapseTimer) {
    clearInterval(timelapseTimer);
    timelapseTimer = null;
  }
}

function stopLiveStream() {
  if (streamReconnectTimer) {
    clearTimeout(streamReconnectTimer);
    streamReconnectTimer = null;
  }
  if (streamAbort) {
    streamAbort.abort();
    streamAbort = null;
  }
  if (liveObjectUrl) {
    URL.revokeObjectURL(liveObjectUrl);
    liveObjectUrl = '';
  }
  streamStats.active = false;
  streamStats.connecting = false;
}

function stopBatteryTimer() {
  if (batteryTimer) {
    clearInterval(batteryTimer);
    batteryTimer = null;
  }
}

function stopFramePlayback() {
  framePlayer.playing = false;
  if (framePlayer.timer) {
    clearTimeout(framePlayer.timer);
    framePlayer.timer = null;
  }
  const playBtn = document.getElementById('cam-fp-play');
  if (playBtn) playBtn.textContent = '▶ 播放';
}

function stopFramePlayer() {
  stopFramePlayback();
  framePlayer.token += 1;
  if (framePlayer.video) {
    framePlayer.video.pause();
    framePlayer.video.removeAttribute('src');
    framePlayer.video.load();
    framePlayer.video = null;
  }
  for (const bmp of framePlayer.cache.values()) {
    bmp?.close?.();
  }
  framePlayer.cache.clear();
  framePlayer.idx = 0;
  framePlayer.totalFrames = 0;
}

function stopVideoObjectURL() {
  stopFramePlayer();
  if (videoObjectUrl) {
    URL.revokeObjectURL(videoObjectUrl);
    videoObjectUrl = '';
  }
}

function updateFramePlayerHUD() {
  const total = Math.max(1, framePlayer.totalFrames || 1);
  const idx = Math.max(0, Math.min(framePlayer.idx, total - 1));
  const curSec = (idx / (framePlayer.encodedFps || 6)).toFixed(2);
  const totSec = (total / (framePlayer.encodedFps || 6)).toFixed(2);
  const hud = document.getElementById('cam-frame-hud');
  if (hud) hud.textContent = `FRAME ${String(idx + 1).padStart(2, '0')} / ${String(total).padStart(2, '0')} · ${curSec}s / ${totSec}s`;
  const cnt = document.getElementById('cam-fp-counter');
  if (cnt) cnt.textContent = `${idx + 1} / ${total} 帧`;
  const scrub = document.getElementById('cam-fp-scrub');
  if (scrub) {
    scrub.max = String(Math.max(0, total - 1));
    scrub.value = String(idx);
  }
  const playBtn = document.getElementById('cam-fp-play');
  if (playBtn) playBtn.textContent = framePlayer.playing ? '⏸ 暂停' : '▶ 播放';
}

async function seekAndDrawFrame(idx, token) {
  const canvas = document.getElementById('cam-frame-canvas');
  const video = framePlayer.video;
  if (!canvas || !video || token !== framePlayer.token) return;
  const total = Math.max(1, framePlayer.totalFrames || 1);
  const clamped = Math.max(0, Math.min(idx, total - 1));
  framePlayer.idx = clamped;
  updateFramePlayerHUD();

  const ctx = canvas.getContext('2d');
  if (!ctx) return;

  const cached = framePlayer.cache.get(clamped);
  if (cached) {
    ctx.drawImage(cached, 0, 0, canvas.width, canvas.height);
    return;
  }

  const fps = framePlayer.encodedFps || 6;
  const maxT = Math.max(0, (video.duration || 0) - 0.002);
  const targetT = Math.min(Math.max(0, (clamped + 0.25) / fps), maxT);

  if (Math.abs(video.currentTime - targetT) > 0.0005) {
    await new Promise(resolve => {
      let done = false;
      const finish = () => {
        if (done) return;
        done = true;
        video.removeEventListener('seeked', onSeeked);
        resolve();
      };
      const onSeeked = () => finish();
      video.addEventListener('seeked', onSeeked, { once: true });
      setTimeout(finish, 400);
      video.currentTime = targetT;
    });
  }
  if (token !== framePlayer.token) return;

  ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
  if (typeof createImageBitmap === 'function' && framePlayer.cache.size < 240) {
    try {
      const bmp = await createImageBitmap(canvas);
      if (token === framePlayer.token) framePlayer.cache.set(clamped, bmp);
      else bmp.close?.();
    } catch {}
  }
}

function startFramePlayback() {
  if (framePlayer.playing || !framePlayer.video || framePlayer.totalFrames < 2) return;
  framePlayer.playing = true;
  updateFramePlayerHUD();
  const token = framePlayer.token;
  const tick = async () => {
    if (!framePlayer.playing || token !== framePlayer.token) return;
    const nextIdx = (framePlayer.idx + 1) % Math.max(1, framePlayer.totalFrames);
    await seekAndDrawFrame(nextIdx, token);
    if (!framePlayer.playing || token !== framePlayer.token) return;
    const delayMs = Math.max(40, Math.round(1000 / (framePlayer.playFps || 2)));
    framePlayer.timer = setTimeout(tick, delayMs);
  };
  const delayMs = Math.max(40, Math.round(1000 / (framePlayer.playFps || 2)));
  framePlayer.timer = setTimeout(tick, delayMs);
}

function bindFramePlayerControls() {
  const token = framePlayer.token;
  const stepTo = idx => {
    stopFramePlayback();
    seekAndDrawFrame(idx, token);
  };
  document.getElementById('cam-fp-first')?.addEventListener('click', () => stepTo(0));
  document.getElementById('cam-fp-prev')?.addEventListener('click', () => {
    const total = Math.max(1, framePlayer.totalFrames || 1);
    stepTo((framePlayer.idx - 1 + total) % total);
  });
  document.getElementById('cam-fp-next')?.addEventListener('click', () => {
    const total = Math.max(1, framePlayer.totalFrames || 1);
    stepTo((framePlayer.idx + 1) % total);
  });
  document.getElementById('cam-fp-last')?.addEventListener('click', () => {
    stepTo(Math.max(0, (framePlayer.totalFrames || 1) - 1));
  });
  document.getElementById('cam-fp-play')?.addEventListener('click', () => {
    if (framePlayer.playing) stopFramePlayback();
    else startFramePlayback();
  });
  document.getElementById('cam-fp-scrub')?.addEventListener('input', e => {
    stepTo(Number(e.currentTarget.value) || 0);
  });
  document.querySelectorAll('[data-fp-fps]').forEach(btn => {
    btn.addEventListener('click', () => {
      const fps = Number(btn.dataset.fpFps) || 2;
      framePlayer.playFps = fps;
      document.querySelectorAll('[data-fp-fps]').forEach(b => b.classList.toggle('active', b === btn));
    });
  });
  document.getElementById('cam-frame-player')?.addEventListener('keydown', e => {
    if (e.key === 'ArrowLeft') {
      e.preventDefault();
      const total = Math.max(1, framePlayer.totalFrames || 1);
      stepTo((framePlayer.idx - 1 + total) % total);
    } else if (e.key === 'ArrowRight') {
      e.preventDefault();
      const total = Math.max(1, framePlayer.totalFrames || 1);
      stepTo((framePlayer.idx + 1) % total);
    } else if (e.key === ' ') {
      e.preventDefault();
      if (framePlayer.playing) stopFramePlayback();
      else startFramePlayback();
    } else if (e.key === 'Home') {
      e.preventDefault();
      stepTo(0);
    } else if (e.key === 'End') {
      e.preventDefault();
      stepTo(Math.max(0, (framePlayer.totalFrames || 1) - 1));
    }
  });
}

async function loadDayVideo(dateISO, dayVideo) {
  const canvas = document.getElementById('cam-frame-canvas');
  if (!canvas || !dateISO) return;
  stopVideoObjectURL();
  const token = framePlayer.token;
  framePlayer.encodedFps = Number(dayVideo?.fps) > 0 ? Number(dayVideo.fps) : 6;
  framePlayer.totalFrames = Number(dayVideo?.frame_count) > 0 ? Number(dayVideo.frame_count) : 0;

  const headers = {};
  if (state.token) headers.Authorization = `Bearer ${state.token}`;
  try {
    const res = await fetch(`/api/v1/camera/video.mp4?date=${encodeURIComponent(dateISO)}`, { headers });
    if (!res.ok || token !== framePlayer.token) return;
    const blob = await res.blob();
    if (token !== framePlayer.token) return;
    const url = URL.createObjectURL(blob);
    videoObjectUrl = url;
    const dl = document.getElementById('cam-video-download');
    if (dl) {
      dl.href = url;
      dl.download = `camera-${dateISO}.mp4`;
    }

    // Offscreen decoder video (not mounted in DOM; rendered frame-by-frame onto canvas)
    const decoder = document.createElement('video');
    decoder.muted = true;
    decoder.playsInline = true;
    decoder.preload = 'auto';
    decoder.src = url;
    framePlayer.video = decoder;

    await new Promise((resolve, reject) => {
      decoder.addEventListener('loadeddata', resolve, { once: true });
      decoder.addEventListener('error', () => reject(new Error('decode error')), { once: true });
    });
    if (token !== framePlayer.token) return;

    canvas.width = decoder.videoWidth || 640;
    canvas.height = decoder.videoHeight || 480;
    if (!framePlayer.totalFrames) {
      framePlayer.totalFrames = Math.max(1, Math.round((decoder.duration || 0) * framePlayer.encodedFps));
    }
    bindFramePlayerControls();
    await seekAndDrawFrame(0, token);
  } catch {
    const hud = document.getElementById('cam-frame-hud');
    if (hud) hud.textContent = '解码失败';
  }
}

function ensureHashTeardown() {
  if (hashListenerBound) return;
  hashListenerBound = true;
  globalThis.addEventListener('hashchange', () => {
    const h = globalThis.location.hash || '';
    if (!h.startsWith('#/home/camera') && !h.startsWith('#/camera')) {
      stopLiveStream();
      stopTimelapse();
      stopBatteryTimer();
      stopVideoObjectURL();
    }
  });
}

function concatBytes(a, b) {
  if (!a || a.length === 0) return b;
  const out = new Uint8Array(a.length + b.length);
  out.set(a, 0);
  out.set(b, a.length);
  return out;
}

function findSequence(buf, seq, from = 0) {
  const limit = buf.length - seq.length;
  outer: for (let i = from; i <= limit; i++) {
    for (let j = 0; j < seq.length; j++) {
      if (buf[i + j] !== seq[j]) continue outer;
    }
    return i;
  }
  return -1;
}

function renderSpecChips(chips) {
  return chips.map(([label, cls]) => `<span class="chip-tag ${cls || ''}">${esc(label)}</span>`).join('');
}

function batteryPctFromMV(mv, charging = false) {
  if (mv == null) return null;
  const curve = charging
    ? [
        [2500, 0],
        [2760, 5],
        [2805, 15],
        [2840, 40],
        [2875, 65],
        [2905, 88],
        [2924, 100],
      ]
    : [
        [1612, 0],
        [2348, 5],
        [2452, 10],
        [2502, 20],
        [2542, 30],
        [2562, 40],
        [2582, 50],
        [2608, 60],
        [2644, 70],
        [2670, 80],
        [2684, 90],
        [2740, 100],
      ];
  if (mv <= curve[0][0]) return 0;
  const last = curve[curve.length - 1];
  if (mv >= last[0]) return 100;
  for (let i = 1; i < curve.length; i++) {
    if (mv <= curve[i][0]) {
      const [loMv, loPct] = curve[i - 1];
      const [hiMv, hiPct] = curve[i];
      return Math.round(loPct + ((mv - loMv) * (hiPct - loPct)) / (hiMv - loMv));
    }
  }
  return 100;
}

function updateLiveDOM() {
  const badgeEl = document.getElementById('cam-live-badge');
  const fpsEl = document.getElementById('cam-fps-val');
  const msEl = document.getElementById('cam-ms-val');
  const rateEl = document.getElementById('cam-rate-val');
  const lumaEl = document.getElementById('cam-luma-val');
  const metaEl = document.getElementById('cam-viewport-meta');
  const rightEl = document.getElementById('cam-viewport-right');
  const capEl = document.getElementById('cam-hero-caption');
  const clkEl = document.getElementById('cam-hero-clock');
  const btnEl = document.getElementById('cam-live-btn');

  if (btnEl) {
    btnEl.textContent = previewMode === 'live' ? '暂停实时' : '实时预览';
  }
  if (previewMode !== 'live') return;

  if (badgeEl) {
    if (streamStats.error) {
      badgeEl.className = 'badge badge-warn';
      badgeEl.textContent = '实时中断';
    } else if (streamStats.active) {
      badgeEl.className = 'badge badge-live';
      badgeEl.textContent = `LIVE · ${streamStats.fps.toFixed(1)} fps`;
    } else {
      badgeEl.className = 'badge badge-shadow';
      badgeEl.textContent = '连接实时流…';
    }
  }
  if (clkEl && streamStats.active) {
    clkEl.textContent = `${streamStats.fps.toFixed(1)} fps`;
  }
  if (fpsEl) {
    fpsEl.innerHTML = streamStats.active
      ? numUnit(streamStats.fps, 'fps', 1)
      : (streamStats.connecting ? '<span class="muted">连接中</span>' : '—');
  }
  if (msEl) {
    msEl.innerHTML = streamStats.active && streamStats.avgMs > 0
      ? numUnit(streamStats.avgMs, 'ms', 0)
      : '—';
  }
  if (rateEl) {
    rateEl.innerHTML = streamStats.active && streamStats.kbps > 0
      ? numUnit(streamStats.kbps, 'KB/s', 1)
      : '—';
  }
  if (lumaEl && streamStats.luma != null) {
    lumaEl.textContent = fmtNumRaw(streamStats.luma, 1);
  }
  if (metaEl) {
    if (streamStats.error) {
      metaEl.textContent = '实时流中断';
    } else if (streamStats.active) {
      metaEl.innerHTML = `<span class="cam-vp-dot"></span>LIVE <span class="muted">${esc(streamStats.res)}</span>`;
    } else {
      metaEl.textContent = '连接中…';
    }
  }
  if (rightEl) {
    rightEl.textContent = streamStats.active ? `${streamStats.frames} 帧` : '实时画面';
  }
  if (capEl) {
    if (streamStats.error) {
      capEl.innerHTML = renderSpecChips([
        ['实时流中断', 'warn'],
        [streamStats.error.slice(0, 36), ''],
      ]);
    } else if (streamStats.active) {
      capEl.innerHTML = renderSpecChips([
        [streamStats.res, ''],
        ['MJPEG', 'live'],
        [transportChipText(currentTransportMode, streamStats.via), ''],
        [`${fmtBytes(streamStats.lastBytes)}/帧`, ''],
        [`${streamStats.frames} 帧`, ''],
        [streamStats.irOn ? '红外 开' : '红外 关', streamStats.irOn ? 'ir' : ''],
      ]);
    } else {
      capEl.innerHTML = renderSpecChips([
        [transportChipText(currentTransportMode), ''],
        ['连接中…', ''],
      ]);
    }
  }
}

async function startLiveStream() {
  stopLiveStream();
  previewMode = 'live';
  const ctrl = new AbortController();
  streamAbort = ctrl;
  streamStats = {
    active: false,
    connecting: true,
    fps: 0,
    avgMs: 0,
    lastMs: 0,
    kbps: 0,
    frames: 0,
    lastBytes: 0,
    luma: null,
    irOn: false,
    via: '',
    res: '640×480',
    error: '',
  };
  updateLiveDOM();

  const headers = {};
  if (state.token) headers.Authorization = `Bearer ${state.token}`;

  const boundaryBytes = new TextEncoder().encode('--frame\r\n');
  const headerEndBytes = new TextEncoder().encode('\r\n\r\n');
  const decoder = new TextDecoder();
  const win = []; // { ts, bytes, capMs }

  try {
    const res = await fetch('/api/v1/camera/stream', { headers, signal: ctrl.signal });
    if (!res.ok || !res.body) {
      let msg = `HTTP ${res.status}`;
      try {
        const errJson = await res.json();
        if (errJson?.error) msg = errJson.error;
      } catch {}
      throw new Error(msg);
    }

    const reader = res.body.getReader();
    let buf = new Uint8Array(0);

    while (!ctrl.signal.aborted) {
      const { value, done } = await reader.read();
      if (done) break;
      if (value && value.length) {
        buf = concatBytes(buf, value);
      }

      while (true) {
        const bIdx = findSequence(buf, boundaryBytes, 0);
        if (bIdx < 0) {
          if (buf.length > 512 * 1024) buf = buf.slice(buf.length - 64);
          break;
        }
        const hStart = bIdx + boundaryBytes.length;
        const hEnd = findSequence(buf, headerEndBytes, hStart);
        if (hEnd < 0) {
          if (bIdx > 0) buf = buf.slice(bIdx);
          break;
        }

        const hdrText = decoder.decode(buf.subarray(hStart, hEnd));
        let contentLen = 0;
        let capMs = 0;
        let luma = null;
        let irOn = false;
        let w = 640;
        let h = 480;
        let via = '';
        for (const line of hdrText.split('\r\n')) {
          const idx = line.indexOf(':');
          if (idx <= 0) continue;
          const k = line.slice(0, idx).trim().toLowerCase();
          const v = line.slice(idx + 1).trim();
          if (k === 'content-length') contentLen = Number.parseInt(v, 10) || 0;
          else if (k === 'x-capture-ms') capMs = Number.parseInt(v, 10) || 0;
          else if (k === 'x-mean-luma' && v) luma = Number.parseFloat(v);
          else if (k === 'x-ir-on') irOn = v === 'true';
          else if (k === 'x-width') w = Number.parseInt(v, 10) || 640;
          else if (k === 'x-height') h = Number.parseInt(v, 10) || 480;
          else if (k === 'x-via-target') via = v;
        }

        const bodyStart = hEnd + headerEndBytes.length;
        if (contentLen <= 0 || buf.length < bodyStart + contentLen) {
          if (bIdx > 0) buf = buf.slice(bIdx);
          break;
        }

        const jpeg = buf.slice(bodyStart, bodyStart + contentLen);
        buf = buf.slice(bodyStart + contentLen);

        const blobUrl = URL.createObjectURL(new Blob([jpeg], { type: 'image/jpeg' }));
        const img = document.getElementById('cam-hero-img');
        if (img) {
          img.src = blobUrl;
        }
        if (liveObjectUrl) {
          URL.revokeObjectURL(liveObjectUrl);
        }
        liveObjectUrl = blobUrl;

        const now = performance.now();
        win.push({ ts: now, bytes: contentLen, capMs });
        while (win.length > 2 && now - win[0].ts > 2000) {
          win.shift();
        }
        let fps = 0;
        let kbps = 0;
        let avgMs = capMs;
        if (win.length >= 2) {
          const spanSec = Math.max((now - win[0].ts) / 1000, 0.05);
          fps = (win.length - 1) / spanSec;
          const totalBytes = win.slice(1).reduce((s, x) => s + x.bytes, 0);
          kbps = (totalBytes / 1024) / spanSec;
          avgMs = win.reduce((s, x) => s + x.capMs, 0) / win.length;
        } else if (capMs > 0) {
          fps = 1000 / capMs;
          kbps = (contentLen / 1024) * fps;
        }

        streamRetryDelayMs = 1000;
        streamStats = {
          active: true,
          connecting: false,
          fps,
          avgMs,
          lastMs: capMs,
          kbps,
          frames: streamStats.frames + 1,
          lastBytes: contentLen,
          luma: Number.isFinite(luma) ? luma : streamStats.luma,
          irOn,
          via: via || streamStats.via,
          res: `${w}×${h}`,
          error: '',
        };
        updateLiveDOM();
      }
    }
  } catch (err) {
    if (ctrl.signal.aborted) return;
    streamStats.active = false;
    streamStats.connecting = false;
    streamStats.error = err?.message || '连接断开';
    updateLiveDOM();
  } finally {
    if (streamAbort === ctrl) {
      streamAbort = null;
      streamStats.connecting = false;
      if (!ctrl.signal.aborted && previewMode === 'live' && document.getElementById('cam-hero-img')) {
        const delay = streamRetryDelayMs;
        streamRetryDelayMs = Math.min(streamRetryDelayMs * 2, 8000);
        streamReconnectTimer = setTimeout(() => {
          streamReconnectTimer = null;
          if (previewMode === 'live' && !streamAbort && document.getElementById('cam-hero-img')) {
            startLiveStream();
          }
        }, delay);
      }
    }
  }
}

function irModeLabel(mode) {
  if (mode === 'always_on') return '常开';
  if (mode === 'always_off') return '关闭';
  return '自动';
}

function irReasonLabel(reason) {
  const map = {
    night_schedule: '夜间时段',
    dark_luma: '暗光补光',
    always_on: '红外常开',
    always_off: '红外关闭',
    daylight: '自然光',
    off: '自然光',
  };
  return map[reason] || reason || '—';
}

function hydrateCamThumbs(container) {
  thumbObserver?.disconnect();
  const imgs = container.querySelectorAll('img[data-cam-thumb]');
  if (!imgs.length) return;
  const load = async img => {
    const id = img.dataset.camThumb;
    if (!id || img.dataset.loaded) return;
    img.dataset.loaded = '1';
    const url = await fetchAssetObjectURL(id, true);
    if (url) img.src = url;
  };
  if (globalThis.IntersectionObserver) {
    const obs = new IntersectionObserver(entries => {
      for (const e of entries) {
        if (e.isIntersecting) {
          obs.unobserve(e.target);
          load(e.target);
        }
      }
    }, { rootMargin: '160px' });
    thumbObserver = obs;
    imgs.forEach(img => obs.observe(img));
  } else {
    imgs.forEach(load);
  }
}

async function loadHeroImage(assetId) {
  const img = document.getElementById('cam-hero-img');
  if (!img || !assetId) return;
  img.dataset.assetId = assetId;
  const url = await fetchAssetObjectURL(assetId, false);
  if (url && img.dataset.assetId === assetId) {
    img.src = url;
  }
}

function updateBatteryPanelDOM(res) {
  const curEl = document.getElementById('cam-bh-cur');
  const minEl = document.getElementById('cam-bh-min');
  const maxEl = document.getElementById('cam-bh-max');
  const rateEl = document.getElementById('cam-bh-rate');
  const cntEl = document.getElementById('cam-bh-cnt');
  const chartEl = document.getElementById('cam-batt-chart');
  if (!res) return;

  if (curEl) curEl.innerHTML = res.current_mv != null ? numUnit(res.current_mv, 'mV', 0) : '—';
  if (minEl) minEl.innerHTML = res.min_mv != null ? numUnit(res.min_mv, 'mV', 0) : '—';
  if (maxEl) maxEl.innerHTML = res.max_mv != null ? numUnit(res.max_mv, 'mV', 0) : '—';
  if (cntEl) cntEl.innerHTML = numUnit(res.count || 0, '点', 0);
  if (rateEl) {
    if (res.rate_mv_per_h != null) {
      const r = res.rate_mv_per_h;
      const sign = r > 0 ? '+' : '';
      rateEl.className = `num ${r > 2 ? 'v-live' : r < -2 ? 'st-warn' : ''}`;
      rateEl.innerHTML = `${sign}${fmtNumRaw(r, 1)}<span class="unit">mV/h</span>`;
    } else {
      rateEl.className = 'num muted';
      rateEl.textContent = '采样中';
    }
  }
  if (chartEl) {
    if (res.points && res.points.length) {
      renderCameraBatteryChart('cam-batt-chart', res.points);
    } else {
      chartEl.innerHTML = `<div class="empty-line num">暂无电压历史样本（每 30s 自动采样）</div>`;
    }
  }
}

async function refreshBatteryHistory() {
  try {
    const res = await fetchCameraBattery(batteryHours);
    batteryData = res;
    updateBatteryPanelDOM(res);
  } catch (err) {
    const chartEl = document.getElementById('cam-batt-chart');
    if (chartEl && !batteryData) {
      chartEl.innerHTML = `<div class="empty-line num">加载电压历史失败: ${esc(err.message)}</div>`;
    }
  }
}

function startBatteryTimer() {
  stopBatteryTimer();
  batteryTimer = setInterval(() => {
    const h = globalThis.location.hash || '';
    if (!h.startsWith('#/home/camera') && !h.startsWith('#/camera')) {
      stopBatteryTimer();
      return;
    }
    refreshBatteryHistory();
  }, 30000);
}

export function renderHomeCameraView(root, ctx) {
  ensureHashTeardown();
  stopTimelapse();
  const ov = state.cameraOverview;
  if (!ov) {
    root.innerHTML = `<div class="grid-12">${panelHTML({
      title: '相机状态', iconName: 'camera', span: 12,
      body: `<div class="empty-line num">正在加载相机数据…</div>`,
    })}</div>`;
    return;
  }

  const st = ov.status || {};
  const cfg = ov.config || {};
  const irCfg = cfg.ir || {};
  const schCfg = cfg.schedule || {};
  const trCfg = cfg.transport || {};
  currentTransportMode = trCfg.mode || 'direct';
  const slots = ov.slots || [];
  const daySnaps = ov.day_snapshots || [];
  const recent = ov.recent_attempts || [];
  const dateISO = ov.date || state.cameraDateISO || todayISO();

  const daySnapsAsc = daySnaps.slice().reverse();
  let selectedSnap = daySnaps.find(s => s.asset_id === state.cameraSelectedAssetId)
    || daySnaps[0]
    || null;
  if (!selectedSnap && st.last_asset_id) {
    selectedSnap = {
      asset_id: st.last_asset_id,
      captured_at: st.last_capture_at,
      size_bytes: 0,
      width: 640,
      height: 480,
      trigger: 'hourly',
    };
  }
  const activeAssetId = selectedSnap?.asset_id || '';
  if (activeAssetId) state.cameraSelectedAssetId = activeAssetId;

  const isLive = previewMode === 'live' && cfg.enabled !== false;
  const heroTime = isLive
    ? (streamStats.active ? `${streamStats.fps.toFixed(1)} fps` : 'LIVE')
    : (selectedSnap?.captured_at ? fmtClock(selectedSnap.captured_at) : '--:--');
  const nextClock = st.next_hourly_at ? fmtClock(st.next_hourly_at) : '已暂停';
  const battMV = st.battery_mv != null ? st.battery_mv : null;
  const battV = battMV != null ? (battMV / 1000) : null;
  const battPct = st.battery_pct != null ? st.battery_pct : batteryPctFromMV(battMV, !!st.charging);
  const battCls = st.charging ? 'charging' : (battPct == null ? '' : battPct >= 50 ? '' : battPct >= 20 ? 'warn' : 'crit');
  const heapKiB = st.free_heap != null ? Math.round(st.free_heap / 1024) : null;
  const okSummary = st.today_expected ? `${st.today_ok}/${st.today_expected}` : `${st.today_ok || 0}`;

  const heroSpecChips = isLive
    ? (streamStats.active
        ? [
            [streamStats.res, ''],
            ['MJPEG', 'live'],
            [transportChipText(currentTransportMode, streamStats.via), ''],
            [`${fmtBytes(streamStats.lastBytes)}/帧`, ''],
            [`${streamStats.frames} 帧`, ''],
            [streamStats.irOn ? '红外 开' : '红外 关', streamStats.irOn ? 'ir' : ''],
          ]
        : [[transportChipText(currentTransportMode), ''], ['连接中…', '']])
    : (selectedSnap
        ? [
            [`${selectedSnap.width || 640}×${selectedSnap.height || 480}`, ''],
            ['JPEG', ''],
            [selectedSnap.size_bytes ? fmtBytes(selectedSnap.size_bytes) : '—', ''],
            [selectedSnap.trigger === 'manual' ? '手动抓拍' : '定时自动', ''],
          ]
        : [[`${cfg.ip_address || '192.168.2.143'}:${cfg.port || 4242}`, ''], ['待抓拍', '']]);

  const heroPanel = panelHTML({
    title: '相机状态',
    iconName: 'camera',
    cls: 'cam-hero',
    span: 12,
    actions: `
      <button class="btn btn-xs" id="cam-live-btn">${isLive ? '暂停实时' : '实时预览'}</button>
      <button class="btn btn-xs" id="cam-probe-now">探测连接</button>
      <button class="btn btn-xs" id="cam-make-video" ${daySnaps.length === 0 ? 'disabled' : ''}>合成 H.264</button>
      <button class="btn btn-xs" id="cam-timelapse-btn" ${daySnapsAsc.length < 2 ? 'disabled' : ''}>延时回放</button>
      <button class="btn-primary btn-xs" id="cam-capture-now" ${st.busy ? 'disabled' : ''}>${st.busy ? '抓拍中…' : '立即抓拍'}</button>
    `,
    body: `
      <div class="cam-stage">
        <div class="cam-main">
          <span>${esc(st.name || cfg.name || '室内定时相机')}</span>
          <div class="cam-clock num" id="cam-hero-clock">${esc(heroTime)}</div>
          <div class="ac-badges">
            ${renderStatusBadge(st.online ? 'active' : 'offline', st.online ? '在线' : '离线')}
            ${isLive
              ? `<span class="badge badge-live" id="cam-live-badge">${streamStats.active ? `LIVE · ${streamStats.fps.toFixed(1)} fps` : '连接实时流…'}</span>`
              : (selectedSnap?.ir_used
                  ? `<span class="badge badge-shadow">红外 · ${esc(irReasonLabel(selectedSnap.ir_reason))}</span>`
                  : `<span class="muted">${selectedSnap ? esc(irReasonLabel(selectedSnap.ir_reason || 'daylight')) : '暂无照片'}</span>`)}
            ${st.last_error ? `<span class="badge badge-warn" title="${esc(st.last_error)}">连接异常</span>` : ''}
          </div>
          <div class="cam-spec-chips num" id="cam-hero-caption">
            ${renderSpecChips(heroSpecChips)}
          </div>
        </div>

        <div class="cam-viewport" id="cam-hero-viewport" role="button" tabindex="0" aria-label="点击放大查看照片">
          ${(isLive || activeAssetId)
            ? `<img id="cam-hero-img" alt="室内相机画面" ${!isLive && activeAssetId ? `data-asset-id="${esc(activeAssetId)}"` : ''} />
               <div class="cam-viewport-bar num">
                 <span class="cam-vp-left" id="cam-viewport-meta">${isLive
                   ? (streamStats.active ? `<span class="cam-vp-dot"></span>LIVE <span class="muted">${esc(streamStats.res)}</span>` : '连接中…')
                   : `${esc(dateISO)} · ${esc(heroTime)}`}</span>
                 <span id="cam-viewport-right">${isLive ? (streamStats.active ? `${streamStats.frames} 帧` : '实时画面') : '点击放大'}</span>
               </div>`
            : `<div class="cam-viewport-empty">今日暂无抓拍照片<br><span class="num muted">${esc(cfg.ip_address || '192.168.2.143')}:${esc(cfg.port || 4242)}</span></div>`}
        </div>

        <div class="cam-side">
          <div class="cam-batt-widget">
            <div class="cam-batt-head">
              <span class="cam-batt-title">
                <span>电量</span>
                ${st.charging != null
                  ? `<span class="badge ${st.charging ? 'badge-live' : ''}">${st.charging ? 'USB 充电' : '电池'}</span>`
                  : ''}
              </span>
              <span class="cam-batt-vals num">
                <strong>${battPct != null ? numUnit(battPct, '%', 0) : '—'}</strong>
                <span class="muted">${battV != null ? numUnit(battV, 'V', 2) : '—'}</span>
              </span>
            </div>
            <div class="cam-batt-track" title="${battMV != null ? `${battMV} mV` : '未知电压'}">
              <div class="cam-batt-fill ${battCls}" style="width:${battPct != null ? Math.max(battPct, battPct > 0 ? 4 : 0) : 0}%"></div>
            </div>
          </div>
          <div class="readings">
            <div><dt>帧率</dt><dd class="num v-live" id="cam-fps-val">${isLive ? (streamStats.active ? numUnit(streamStats.fps, 'fps', 1) : '<span class="muted">连接中</span>') : '<span class="muted">抓拍</span>'}</dd></div>
            <div><dt>帧耗时</dt><dd class="num" id="cam-ms-val">${isLive ? (streamStats.active && streamStats.avgMs > 0 ? numUnit(streamStats.avgMs, 'ms', 0) : '—') : (selectedSnap?.capture_ms ? numUnit(selectedSnap.capture_ms, 'ms', 0) : '—')}</dd></div>
            <div><dt>码率</dt><dd class="num" id="cam-rate-val">${isLive && streamStats.active && streamStats.kbps > 0 ? numUnit(streamStats.kbps, 'KB/s', 1) : '—'}</dd></div>
            <div><dt>亮度</dt><dd class="num" id="cam-luma-val">${isLive && streamStats.luma != null ? fmtNumRaw(streamStats.luma, 1) : (selectedSnap?.mean_luma != null ? fmtNumRaw(selectedSnap.mean_luma, 1) : '—')}</dd></div>
            <div><dt>信号</dt><dd class="num v-shadow">${st.rssi != null ? numUnit(st.rssi, 'dBm', 0) : '—'}</dd></div>
            <div><dt>内存</dt><dd class="num">${heapKiB != null ? numUnit(heapKiB, 'KiB', 0) : '—'}</dd></div>
          </div>
          <div class="cam-ir-ctrl">
            <span>红外策略</span>
            <div class="seg-group" role="group" aria-label="红外补光策略">
              ${[
                ['auto', '自动'],
                ['always_on', '常开'],
                ['always_off', '关闭'],
              ].map(([m, lbl]) => `
                <button type="button" class="seg-btn ${(irCfg.mode || 'auto') === m ? 'active' : ''}" data-ir-mode="${m}">${lbl}</button>
              `).join('')}
            </div>
          </div>
        </div>
      </div>

      <div class="ac-foot">
        ${readings([
          ['今日采样', okSummary],
          ['成功率', st.today_success_pct != null ? numUnit(st.today_success_pct, '%', 0) : '—', st.today_success_pct >= 90 ? 'v-live' : ''],
          ['30天抓拍', numUnit(st.month_count || 0, '张', 0)],
          ['30天占用', fmtBytes(st.month_bytes || 0)],
          ['下次抓拍', nextClock],
        ])}
        <div class="ac-badges">
          <button type="button" class="badge cam-badge-btn ${schCfg.hourly_enabled ? 'badge-live' : 'muted'}" id="cam-toggle-hourly">
            ${schCfg.interval_minutes || 10}m 定时 ${schCfg.hourly_enabled ? '开' : '关'}
          </button>
          <button type="button" class="badge cam-badge-btn ${st.ir_on ? 'badge-shadow' : 'muted'}" id="cam-toggle-ir-pin" title="立即切换 GPIO7 红外补光灯">
            红外 GPIO7 ${st.ir_on == null ? '—' : st.ir_on ? '开' : '关'}
          </button>
          <button type="button" class="badge cam-badge-btn ${st.led_on ? 'badge-live' : 'muted'}" id="cam-toggle-led-pin" title="立即切换 GPIO22 蓝色指示灯">
            指示灯 ${st.led_on == null ? '—' : st.led_on ? '开' : '关'}
          </button>
        </div>
      </div>
    `,
  });

  const batteryPanel = panelHTML({
    title: '电池电压趋势与充放速度',
    iconName: 'activity',
    span: 12,
    badge: `<span class="badge badge-live">30s 采样</span>`,
    actions: `
      <div class="seg-group" role="group" aria-label="电压时间范围">
        ${[
          [1, '1h'],
          [6, '6h'],
          [24, '24h'],
          [168, '7d'],
        ].map(([h, lbl]) => `
          <button type="button" class="seg-btn ${batteryHours === h ? 'active' : ''}" data-batt-hours="${h}">${lbl}</button>
        `).join('')}
      </div>
      <button type="button" class="btn btn-xs" id="cam-batt-refresh">刷新</button>
    `,
    body: `
      <div class="readings" style="margin-bottom:12px">
        <div><dt>当前电压</dt><dd class="num" id="cam-bh-cur">${batteryData?.current_mv != null ? numUnit(batteryData.current_mv, 'mV', 0) : '—'}</dd></div>
        <div><dt>观测最低</dt><dd class="num" id="cam-bh-min">${batteryData?.min_mv != null ? numUnit(batteryData.min_mv, 'mV', 0) : '—'}</dd></div>
        <div><dt>观测最高</dt><dd class="num" id="cam-bh-max">${batteryData?.max_mv != null ? numUnit(batteryData.max_mv, 'mV', 0) : '—'}</dd></div>
        <div><dt>充放速度</dt><dd class="num" id="cam-bh-rate">—</dd></div>
        <div><dt>样本数</dt><dd class="num" id="cam-bh-cnt">${batteryData ? numUnit(batteryData.count || 0, '点', 0) : '—'}</dd></div>
      </div>
      <div id="cam-batt-chart" style="height:240px"></div>
    `,
  });

  const dayVideo = ov.day_video || null;
  const videoRatio = dayVideo && dayVideo.raw_bytes > 0
    ? `${((1 - dayVideo.size_bytes / dayVideo.raw_bytes) * 100).toFixed(0)}%`
    : '—';
  const videoPanel = dayVideo ? panelHTML({
    title: '每日 H.264 归档视频',
    iconName: 'camera',
    span: 12,
    badge: `<span class="badge badge-live">H.264 · ${esc(dayVideo.date)}</span>`,
    actions: `
      <a class="btn btn-xs" id="cam-video-download" download="camera-${esc(dayVideo.date)}.mp4">下载 MP4</a>
      <button type="button" class="btn-primary btn-xs" id="cam-video-append" ${daySnaps.length === 0 ? 'disabled' : ''}>增量合成并清理</button>
    `,
    body: `
      <div class="readings" style="margin-bottom:14px">
        <div><dt>编码</dt><dd class="num">H.264</dd></div>
        <div><dt>总帧数</dt><dd class="num">${numUnit(dayVideo.frame_count || 0, '帧', 0)}</dd></div>
        <div><dt>时长</dt><dd class="num">${numUnit(dayVideo.duration_sec || 0, 's', 1)}</dd></div>
        <div><dt>视频体积</dt><dd class="num v-live">${fmtBytes(dayVideo.size_bytes || 0)}</dd></div>
        <div><dt>原图体积</dt><dd class="num">${fmtBytes(dayVideo.raw_bytes || 0)}</dd></div>
        <div><dt>节省空间</dt><dd class="num v-live">${esc(videoRatio)}</dd></div>
      </div>
      <div class="cam-frame-player" id="cam-frame-player" tabindex="0">
        <div class="cam-video-wrap">
          <canvas id="cam-frame-canvas"></canvas>
          <div class="cam-frame-hud num" id="cam-frame-hud">加载中…</div>
        </div>
        <div class="cam-frame-bar">
          <div class="cam-frame-btns">
            <button type="button" class="btn btn-xs" id="cam-fp-first" title="首帧 (Home)">|&lt;</button>
            <button type="button" class="btn btn-xs" id="cam-fp-prev" title="上一帧 (←)">‹ -1</button>
            <button type="button" class="btn-primary btn-xs" id="cam-fp-play" title="播放/暂停 (Space)">▶ 播放</button>
            <button type="button" class="btn btn-xs" id="cam-fp-next" title="下一帧 (→)">+1 ›</button>
            <button type="button" class="btn btn-xs" id="cam-fp-last" title="末帧 (End)">&gt;|</button>
          </div>
          <input type="range" class="cam-frame-scrub" id="cam-fp-scrub" min="0" max="${Math.max(0, (dayVideo.frame_count || 1) - 1)}" step="1" value="0" aria-label="帧进度" />
          <div class="cam-frame-meta">
            <span class="num" id="cam-fp-counter">1 / ${dayVideo.frame_count || 1} 帧</span>
            <div class="seg-group" id="cam-fp-fps">
              ${[1, 2, 4, 6, 12].map(f => `<button type="button" class="seg-btn ${f === framePlayer.playFps ? 'active' : ''}" data-fp-fps="${f}">${f}fps</button>`).join('')}
            </div>
          </div>
        </div>
      </div>
    `,
  }) : '';

  const intervalMin = schCfg.interval_minutes || 10;
  const filteredSnaps = daySnapsAsc.filter(s => {
    if (stripFilter === 'auto') return s.trigger !== 'manual';
    if (stripFilter === 'ir') return !!s.ir_used;
    return true;
  });
  const hourCounts = new Array(24).fill(0);
  filteredSnaps.forEach(s => {
    const h = Number.isInteger(s.hour) ? s.hour : new Date(s.captured_at).getHours();
    if (h >= 0 && h < 24) hourCounts[h]++;
  });
  const visibleSnaps = stripHour == null
    ? filteredSnaps
    : filteredSnaps.filter(s => {
        const h = Number.isInteger(s.hour) ? s.hour : new Date(s.captured_at).getHours();
        return h === stripHour;
      });
  const stripBadge = schCfg.hourly_enabled
    ? `${daySnapsAsc.length} 张 · 每 ${intervalMin}m`
    : `${daySnapsAsc.length} 张`;
  const stripPanel = panelHTML({
    title: '今日采样胶片带',
    iconName: 'clock',
    span: 12,
    badge: `<span class="muted num">${esc(stripBadge)}</span>`,
    actions: `
      <div class="seg-group">
        <button type="button" class="seg-btn ${stripFilter === 'all' ? 'active' : ''}" data-cam-filter="all">全部 (${daySnapsAsc.length})</button>
        <button type="button" class="seg-btn ${stripFilter === 'auto' ? 'active' : ''}" data-cam-filter="auto">仅定时</button>
        <button type="button" class="seg-btn ${stripFilter === 'ir' ? 'active' : ''}" data-cam-filter="ir">夜间红外</button>
      </div>
      <div class="dates">
        <button type="button" class="btn btn-xs" id="cam-prev-day" aria-label="前一天">‹</button>
        <input type="date" id="cam-date-input" class="input-sm" value="${esc(dateISO)}" max="${esc(todayISO())}" aria-label="选择日期" />
        <button type="button" class="btn btn-xs" id="cam-next-day" aria-label="后一天" ${dateISO >= todayISO() ? 'disabled' : ''}>›</button>
      </div>
    `,
    body: `
      <div class="cam-hour-bar num" aria-label="按小时筛选">
        ${hourCounts.map((cnt, h) => {
          const isSel = stripHour === h;
          const lbl = String(h).padStart(2, '0');
          return `
            <button type="button" class="cam-hour-pill ${cnt > 0 ? 'has' : ''} ${isSel ? 'active' : ''}" data-cam-hour="${h}" ${cnt === 0 ? 'disabled' : ''} title="${lbl}:00 采样 ${cnt} 张">
              <span>${lbl}</span>
              <span class="cam-hour-cnt">${cnt > 0 ? cnt : '·'}</span>
            </button>
          `;
        }).join('')}
      </div>
      ${visibleSnaps.length
        ? `<div class="cam-strip-scroll"><div class="cam-strip-grid" id="cam-strip-grid">
            ${visibleSnaps.map(s => {
              const isSel = s.asset_id === activeAssetId;
              const clock = fmtClock(s.captured_at);
              return `
                <button type="button" class="cam-slot ${isSel ? 'active' : ''}" data-slot-asset="${esc(s.asset_id)}" data-slot-hour="${s.hour}">
                  <img data-cam-thumb="${esc(s.asset_id)}" alt="${esc(clock)} 抓拍" />
                  ${s.ir_used ? `<span class="cam-slot-ir">IR</span>` : ''}
                  ${s.trigger === 'manual' ? `<span class="cam-slot-tag">手动</span>` : ''}
                  <span class="cam-slot-overlay num">
                    <span>${esc(clock)}</span>
                    <span>${s.size_bytes ? fmtBytes(s.size_bytes) : ''}</span>
                  </span>
                </button>
              `;
            }).join('')}
          </div></div>`
        : `<div class="empty-line num">${stripHour != null ? `${String(stripHour).padStart(2, '0')}:00 时段暂无符合条件的照片` : '该日期暂无符合条件的照片'}</div>`}
    `,
  });

  const connPanel = panelHTML({
    title: '硬件连接与自动红外配置',
    collapsible: true,
    span: 7,
    badge: renderStatusBadge(st.online ? 'pass' : 'warn', st.online ? `fw ${st.firmware_ver || 'v0.3.0'}` : '待连接'),
    body: `
      <div class="cam-hw-grid num">
        <div class="cam-hw-cell"><span>协议</span><span>BK RPC v1</span></div>
        <div class="cam-hw-cell"><span>传感器</span><span>GC0312 (${esc(st.sensor_chip || '0xb310')})</span></div>
        <div class="cam-hw-cell"><span>分辨率</span><span>${esc(st.sensor_res || '640x480')}</span></div>
        <div class="cam-hw-cell"><span>设备 ID</span><span>${esc(st.device_id || cfg.device_id || 'cam-bk7252nl-01')}</span></div>
        <div class="cam-hw-cell"><span>LAN 地址</span><span>${esc(st.ip || cfg.ip_address || '192.168.2.143')}:${esc(cfg.port || 4242)}</span></div>
        <div class="cam-hw-cell"><span>传输方式</span><span>${esc(transportModeLabel(trCfg.mode || 'direct'))}</span></div>
        <div class="cam-hw-cell"><span>当前通道</span><span>${esc(viaTargetLabel(st.via_target, trCfg))}</span></div>
        <div class="cam-hw-cell"><span>工作模式</span><span>${schCfg.push_mode !== false ? '推送休眠 (Push)' : '主动轮询 (Poll)'}</span></div>
        <div class="cam-hw-cell"><span>探测网段</span><span>${esc(cfg.probe_range || '—')}</span></div>
        <div class="cam-hw-cell"><span>电池电压</span><span>${battV != null ? `${battV.toFixed(2)} V (${battPct}%)` : '—'}</span></div>
        <div class="cam-hw-cell"><span>可用内存</span><span>${heapKiB != null ? `${heapKiB} KiB` : '—'}</span></div>
        <div class="cam-hw-cell"><span>最近探测</span><span>${st.last_probe_at ? fmtRelTime(st.last_probe_at) : '—'}</span></div>
        <div class="cam-hw-cell"><span>候选 IP</span><span>${esc((cfg.candidate_ips || []).join(', ') || '—')}</span></div>
        <div class="cam-hw-cell full"><span>备选 SSH</span><span class="cam-hw-pills">${(trCfg.fallback_ssh_targets || []).length
          ? trCfg.fallback_ssh_targets.map(t => `<span class="chip-tag">${esc(t)}</span>`).join('')
          : '—'}</span></div>
      </div>
      <div class="sub-divider"></div>
      <form class="cfg-grid" id="cam-conn-form">
        <label class="cfg-field">主目标 IP
          <input type="text" name="ip_address" value="${esc(cfg.ip_address || '192.168.2.143')}" placeholder="192.168.2.143" />
        </label>
        <label class="cfg-field">RPC 端口
          <input type="number" name="port" min="1" max="65535" value="${esc(cfg.port || 4242)}" />
        </label>
        <label class="cfg-field">传输方式
          <select name="transport_mode">
            <option value="direct" ${(trCfg.mode || 'direct') === 'direct' ? 'selected' : ''}>P2P 直连 (direct)</option>
            <option value="ssh_tunnel" ${trCfg.mode === 'ssh_tunnel' ? 'selected' : ''}>SSH 隧道 (ssh_tunnel)</option>
          </select>
        </label>
        <label class="cfg-field">连接超时 (秒)
          <input type="number" name="connect_timeout" min="1" max="30" value="${esc(trCfg.connect_timeout || 8)}" />
        </label>
        <label class="cfg-field">探测网段 (DHCP)
          <input type="text" name="probe_range" value="${esc(cfg.probe_range || '192.168.2.140-192.168.2.149')}" placeholder="192.168.2.140-192.168.2.149" />
        </label>
        <label class="cfg-field">候选 IP (逗号分隔)
          <input type="text" name="candidate_ips" value="${esc((cfg.candidate_ips || []).join(', '))}" placeholder="192.168.2.143, 192.168.2.215" />
        </label>
        <label class="cfg-field">主 SSH 中转 (可选)
          <input type="text" name="ssh_target" value="${esc(trCfg.ssh_target || '')}" placeholder="直连模式留空" />
        </label>
        <label class="cfg-field">备选 SSH 节点
          <input type="text" name="fallback_ssh_targets" value="${esc((trCfg.fallback_ssh_targets || []).join(', '))}" placeholder="Jiaha@192.168.2.2, Jiaha@192.168.2.3" />
        </label>
        <div class="cfg-checks">
          <label><input type="checkbox" name="push_mode" ${schCfg.push_mode !== false ? 'checked' : ''} /> 推送休眠模式（仅唤醒主动推送）</label>
        </div>
        <button type="submit" class="btn-primary btn-xs">保存连接</button>
      </form>
      <div class="sub-divider"></div>
      <form class="cfg-grid" id="cam-ir-form">
        <label class="cfg-field">拍照周期 (分)
          <input type="number" name="interval_minutes" min="1" max="1440" value="${esc(schCfg.interval_minutes ?? 10)}" />
        </label>
        <label class="cfg-field">夜间开始 (时)
          <input type="number" name="night_start_hour" min="0" max="23" value="${esc(irCfg.night_start_hour ?? 19)}" />
        </label>
        <label class="cfg-field">夜间结束 (时)
          <input type="number" name="night_end_hour" min="0" max="23" value="${esc(irCfg.night_end_hour ?? 7)}" />
        </label>
        <label class="cfg-field">暗光阈值
          <input type="number" name="dark_luma_threshold" min="0" max="200" step="1" value="${esc(irCfg.dark_luma_threshold ?? 38)}" />
        </label>
        <div class="cfg-checks">
          <label><input type="checkbox" name="ir_auto_enabled" ${irCfg.auto_enabled ? 'checked' : ''} /> 自动红外</label>
          <label><input type="checkbox" name="turn_off_after_capture" ${irCfg.turn_off_after_capture ? 'checked' : ''} /> 拍后关灯</label>
          <label><input type="checkbox" name="auto_archive_h264" ${schCfg.auto_archive_h264 !== false ? 'checked' : ''} /> 每日 H.264 归档并清理原图</label>
        </div>
        <button type="submit" class="btn-primary btn-xs">保存策略</button>
      </form>
    `,
  });

  const detailPanel = panelHTML({
    title: '抓拍明细',
    collapsible: true,
    span: 5,
    badge: `<span class="muted">${recent.length} 条</span>`,
    body: recent.length
      ? `<div class="table-scroll" style="max-height:360px">
          <table class="data-table compact">
            <thead><tr><th>时间</th><th>方式</th><th>红外</th><th class="right">亮度</th><th class="right">体积</th><th class="right">耗时</th></tr></thead>
            <tbody>
              ${recent.map(r => `
                <tr class="${r.success ? '' : 'row-crit'}" ${r.asset_id ? `data-rec-asset="${esc(r.asset_id)}"` : ''}>
                  <td class="num muted">${esc(fmtClock(r.ts))}</td>
                  <td>${r.trigger === 'manual' ? '手动' : '定时'}</td>
                  <td>${r.ir_used ? `<span class="badge-shadow">IR</span>` : '<span class="muted">关</span>'}</td>
                  <td class="right num">${r.mean_luma != null ? fmtNumRaw(r.mean_luma, 1) : '—'}</td>
                  <td class="right num">${r.success ? fmtBytes(r.size_bytes) : '<span class="badge badge-warn">失败</span>'}</td>
                  <td class="right num">${r.success ? `${r.capture_ms}ms` : esc((r.error || '超时').slice(0, 18))}</td>
                </tr>
              `).join('')}
            </tbody>
          </table>
        </div>`
      : `<div class="empty-line num">暂无抓拍记录</div>`,
  });

  root.innerHTML = `<div class="grid-12">${heroPanel}${batteryPanel}${videoPanel}${stripPanel}${connPanel}${detailPanel}</div>`;

  // Hydrate hero & strip images; auto-start live preview if active
  if (isLive) {
    if (!streamAbort) startLiveStream();
    else updateLiveDOM();
  } else if (activeAssetId) {
    loadHeroImage(activeAssetId);
  }
  if (dayVideo) {
    loadDayVideo(dayVideo.date, dayVideo);
  }
  hydrateCamThumbs(root);
  if (batteryData) updateBatteryPanelDOM(batteryData);
  refreshBatteryHistory();
  startBatteryTimer();

  const openCamLightbox = targetId => {
    if (!targetId) return;
    const lbItems = daySnaps.map(s => ({
      id: s.asset_id,
      device_id: st.device_id || cfg.device_id || 'cam-bk7252nl-01',
      captured_at: s.captured_at,
      width: s.width || 640,
      height: s.height || 480,
      size_bytes: s.size_bytes,
      mime_type: 'image/jpeg',
      kind: 'camera_snapshot',
      storage_tier: 'hot',
      annotations: [],
    }));
    openLightboxById(targetId, lbItems);
  };

  // Hero click -> lightbox (in snapshot mode)
  const vp = document.getElementById('cam-hero-viewport');
  if (vp && !isLive && activeAssetId) {
    vp.onclick = () => openCamLightbox(state.cameraSelectedAssetId || activeAssetId);
    vp.onkeydown = e => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        vp.click();
      }
    };
  }

  // Live preview toggle button
  document.getElementById('cam-live-btn')?.addEventListener('click', () => {
    stopTimelapse();
    if (previewMode === 'live') {
      previewMode = 'snapshot';
      stopLiveStream();
      renderHomeCameraView(root, ctx);
    } else {
      previewMode = 'live';
      renderHomeCameraView(root, ctx);
    }
  });

  // Strip click -> switch to snapshot mode & select hero; double-click -> lightbox
  root.querySelectorAll('.cam-slot[data-slot-asset]').forEach(btn => {
    btn.onclick = () => {
      stopTimelapse();
      previewMode = 'snapshot';
      stopLiveStream();
      state.cameraSelectedAssetId = btn.dataset.slotAsset;
      renderHomeCameraView(root, ctx);
    };
    btn.ondblclick = () => openCamLightbox(btn.dataset.slotAsset);
  });

  // Filter buttons
  root.querySelectorAll('[data-cam-filter]').forEach(btn => {
    btn.onclick = () => {
      stripFilter = btn.dataset.camFilter;
      stripHour = null;
      renderHomeCameraView(root, ctx);
    };
  });

  // Hour pills filter
  root.querySelectorAll('[data-cam-hour]').forEach(btn => {
    btn.onclick = () => {
      const h = Number(btn.dataset.camHour);
      stripHour = stripHour === h ? null : h;
      renderHomeCameraView(root, ctx);
    };
  });

  // Battery history range & refresh
  root.querySelectorAll('[data-batt-hours]').forEach(btn => {
    btn.onclick = () => {
      batteryHours = Number(btn.dataset.battHours) || 6;
      root.querySelectorAll('[data-batt-hours]').forEach(el => {
        el.classList.toggle('active', Number(el.dataset.battHours) === batteryHours);
      });
      refreshBatteryHistory();
    };
  });
  document.getElementById('cam-batt-refresh')?.addEventListener('click', () => refreshBatteryHistory());

  // Date controls
  const reloadDate = nextDate => {
    if (!nextDate) return;
    stripHour = null;
    state.cameraDateISO = nextDate;
    state.cameraSelectedAssetId = '';
    ctx.reloadCamera(nextDate);
  };
  document.getElementById('cam-prev-day')?.addEventListener('click', () => reloadDate(shiftISO(dateISO, -1)));
  document.getElementById('cam-next-day')?.addEventListener('click', () => reloadDate(shiftISO(dateISO, 1)));
  document.getElementById('cam-date-input')?.addEventListener('change', e => reloadDate(e.target.value));

  // Probe button
  document.getElementById('cam-probe-now')?.addEventListener('click', async e => {
    const btn = e.currentTarget;
    btn.disabled = true;
    btn.textContent = '探测中…';
    stopLiveStream();
    try {
      await triggerCameraProbe();
      toast('相机连接正常，遥测已更新', 'pass');
      await ctx.reloadCamera(dateISO);
    } catch (err) {
      toast(`探测失败: ${err.message}`, 'warn');
      await ctx.reloadCamera(dateISO);
    }
  });

  // Synthesize H.264 video & clean up JPEGs
  const handleSynthesize = async e => {
    const btn = e.currentTarget;
    btn.disabled = true;
    const prevText = btn.textContent;
    btn.textContent = '编码中…';
    try {
      const res = await synthesizeCameraVideo(dateISO, true);
      const v = res?.video;
      toast(`H.264 合成完成 (${v?.frame_count || 0} 帧 · ${fmtBytes(v?.size_bytes || 0)}，已清理原图)`, 'pass');
      state.cameraSelectedAssetId = '';
      await ctx.reloadCamera(dateISO);
    } catch (err) {
      toast(`合成失败: ${err.message}`, 'crit');
      btn.disabled = false;
      btn.textContent = prevText;
    }
  };
  document.getElementById('cam-make-video')?.addEventListener('click', handleSynthesize);
  document.getElementById('cam-video-append')?.addEventListener('click', handleSynthesize);

  // Capture button
  document.getElementById('cam-capture-now')?.addEventListener('click', async e => {
    const btn = e.currentTarget;
    btn.disabled = true;
    btn.textContent = '抓拍中…';
    stopLiveStream();
    try {
      const res = await triggerCameraCapture();
      if (res?.record?.asset_id) {
        state.cameraSelectedAssetId = res.record.asset_id;
        state.cameraDateISO = todayISO();
      }
      toast(`抓拍完成 (${fmtBytes(res?.record?.size_bytes || 0)}${res?.record?.ir_used ? ' · 已自动补光' : ''})`, 'pass');
      await ctx.reloadCamera(state.cameraDateISO);
    } catch (err) {
      toast(`抓拍失败: ${err.message}`, 'crit');
      await ctx.reloadCamera(dateISO);
    }
  });

  // Timelapse playback across today's captured hours
  document.getElementById('cam-timelapse-btn')?.addEventListener('click', e => {
    const btn = e.currentTarget;
    if (timelapseTimer) {
      stopTimelapse();
      btn.textContent = '延时回放';
      return;
    }
    if (daySnapsAsc.length < 2) return;
    previewMode = 'snapshot';
    stopLiveStream();
    let idx = 0;
    btn.textContent = '停止回放';
    const step = () => {
      const sl = daySnapsAsc[idx % daySnapsAsc.length];
      idx++;
      state.cameraSelectedAssetId = sl.asset_id;
      const clk = document.getElementById('cam-hero-clock');
      const meta = document.getElementById('cam-viewport-meta');
      const clock = fmtClock(sl.captured_at);
      if (clk) clk.textContent = clock;
      if (meta) meta.textContent = `${dateISO} · ${clock}${sl.ir_used ? ' · IR' : ''}`;
      loadHeroImage(sl.asset_id);
      root.querySelectorAll('.cam-slot[data-slot-asset]').forEach(el => {
        el.classList.toggle('active', el.dataset.slotAsset === sl.asset_id);
      });
    };
    step();
    timelapseTimer = setInterval(step, 700);
  });

  // IR strategy segmented buttons
  root.querySelectorAll('[data-ir-mode]').forEach(btn => {
    btn.onclick = async () => {
      const mode = btn.dataset.irMode;
      try {
        await sendCameraControl({ ir_mode: mode, ir_auto_enabled: mode === 'auto' });
        toast(`红外策略已切换为「${irModeLabel(mode)}」`, 'pass');
        await ctx.reloadCamera(dateISO);
      } catch (err) {
        toast(`切换失败: ${err.message}`, 'crit');
      }
    };
  });

  // Quick toggle badges in footer
  document.getElementById('cam-toggle-hourly')?.addEventListener('click', async () => {
    try {
      const next = !schCfg.hourly_enabled;
      await sendCameraControl({ hourly_enabled: next });
      toast(`定时自动拍照已${next ? '开启' : '暂停'}`, 'pass');
      await ctx.reloadCamera(dateISO);
    } catch (err) {
      toast(`操作失败: ${err.message}`, 'crit');
    }
  });

  document.getElementById('cam-toggle-ir-pin')?.addEventListener('click', async () => {
    try {
      const next = !st.ir_on;
      await sendCameraControl({ ir_level: next });
      toast(`红外补光灯 (GPIO7) 已${next ? '打开' : '关闭'}`, 'pass');
      await ctx.reloadCamera(dateISO);
    } catch (err) {
      toast(`控制红外灯失败: ${err.message}`, 'crit');
    }
  });

  document.getElementById('cam-toggle-led-pin')?.addEventListener('click', async () => {
    try {
      const next = !st.led_on;
      await sendCameraControl({ led_level: next });
      toast(`蓝色指示灯 (GPIO22) 已${next ? '打开' : '关闭'}`, 'pass');
      await ctx.reloadCamera(dateISO);
    } catch (err) {
      toast(`控制指示灯失败: ${err.message}`, 'crit');
    }
  });

  // Active connection & probe config submit
  document.getElementById('cam-conn-form')?.addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.currentTarget);
    const parseCSV = raw => String(raw || '').split(/[\s,]+/).map(s => s.trim()).filter(Boolean);
    const ipAddr = String(fd.get('ip_address') || '').trim() || '192.168.2.143';
    const candList = parseCSV(fd.get('candidate_ips'));
    if (!candList.includes(ipAddr)) candList.unshift(ipAddr);
    const nextCfg = {
      ...cfg,
      ip_address: ipAddr,
      port: Number(fd.get('port')) || 4242,
      probe_range: String(fd.get('probe_range') || '').trim() || '192.168.2.140-192.168.2.149',
      candidate_ips: candList,
      transport: {
        ...trCfg,
        mode: String(fd.get('transport_mode') || 'direct').trim(),
        connect_timeout: Number(fd.get('connect_timeout')) || 8,
        ssh_target: String(fd.get('ssh_target') || '').trim(),
        fallback_ssh_targets: parseCSV(fd.get('fallback_ssh_targets')),
      },
      schedule: {
        ...schCfg,
        push_mode: fd.get('push_mode') === 'on',
      },
    };
    try {
      await putCameraConfig(nextCfg);
      toast('连接与探测配置已保存', 'pass');
      await ctx.reloadCamera(dateISO);
    } catch (err) {
      toast(`保存连接配置失败: ${err.message}`, 'crit');
    }
  });

  // IR config form submit
  document.getElementById('cam-ir-form')?.addEventListener('submit', async e => {
    e.preventDefault();
    const fd = new FormData(e.currentTarget);
    try {
      await sendCameraControl({
        interval_minutes: Number(fd.get('interval_minutes')) || 10,
        auto_archive_h264: fd.get('auto_archive_h264') === 'on',
        night_start_hour: Number(fd.get('night_start_hour')),
        night_end_hour: Number(fd.get('night_end_hour')),
        dark_luma_threshold: Number(fd.get('dark_luma_threshold')),
        ir_auto_enabled: fd.get('ir_auto_enabled') === 'on',
        turn_off_after_capture: fd.get('turn_off_after_capture') === 'on',
      });
      toast('自动红外策略已保存', 'pass');
      await ctx.reloadCamera(dateISO);
    } catch (err) {
      toast(`保存失败: ${err.message}`, 'crit');
    }
  });
}
