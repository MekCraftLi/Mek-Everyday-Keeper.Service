import { store, isMobileDevice, deviceById, fetchImageURL } from '../api.js';
import { icon } from '../icons.js';
import { esc, fmtBytes, fmtClock } from '../utils.js';

export function renderGallery(callbacks) {
  const root = document.getElementById('gallery-root');
  if (!root) return;

  const assets = store.assets || [];

  root.innerHTML = `
    <div class="gallery-bar">
      <div class="pane-title">
        ${icon('image', 16)}
        <span>视觉快照归档</span>
        <span class="badge neutral num">${assets.length} 张</span>
      </div>
      <div class="cmd-controls">
        <div class="segmented" id="gal-kind-seg">
          <button class="seg-btn ${store.assetKind === '' ? 'active' : ''}" data-kind="">全部</button>
          <button class="seg-btn ${store.assetKind === 'screenshot' ? 'active' : ''}" data-kind="screenshot">截屏</button>
          <button class="seg-btn ${store.assetKind === 'photo' ? 'active' : ''}" data-kind="photo">照片</button>
        </div>
        <div class="segmented" id="gal-scope-seg">
          <button class="seg-btn ${store.assetScope === 'range' ? 'active' : ''}" data-scope="range">当前时段</button>
          <button class="seg-btn ${store.assetScope === '30d' ? 'active' : ''}" data-scope="30d">近 30 天</button>
        </div>
      </div>
    </div>
    <div id="gallery-chapters" style="display:flex;flex-direction:column;gap:22px"></div>
  `;

  root.querySelectorAll('#gal-kind-seg .seg-btn').forEach(btn => {
    btn.onclick = () => {
      store.assetKind = btn.dataset.kind;
      callbacks?.reload?.();
    };
  });
  root.querySelectorAll('#gal-scope-seg .seg-btn').forEach(btn => {
    btn.onclick = () => {
      store.assetScope = btn.dataset.scope;
      callbacks?.reload?.();
    };
  });

  const chaptersEl = document.getElementById('gallery-chapters');
  if (!assets.length) {
    chaptersEl.innerHTML = `
      <div class="panel-clean muted" style="text-align:center;padding:36px 20px">
        当前时间范围暂无视觉快照，可点击右上角切换至「近 30 天」浏览历史截屏。
      </div>
    `;
    return;
  }

  // Group assets chronologically by Date + Hour chapter (Immich / Google Photos pattern)
  const groups = new Map();
  for (const a of assets) {
    const d = new Date(a.captured_at);
    const p = n => String(n).padStart(2, '0');
    const key = `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:00`;
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(a);
  }

  for (const [chapterLabel, items] of groups.entries()) {
    const block = document.createElement('section');
    block.className = 'chapter-block';
    block.innerHTML = `
      <div class="chapter-title num">
        ${icon('clock', 13)}
        <span>${esc(chapterLabel)}</span>
        <span class="subtle" style="font-weight:400">${items.length} 张</span>
      </div>
    `;
    const grid = document.createElement('div');
    grid.className = 'chapter-grid';

    for (const a of items) {
      const isMob = isMobileDevice(a.device_id);
      const dev = deviceById(a.device_id);
      const annCnt = (a.annotations || []).length;

      const tile = document.createElement('article');
      tile.className = 'shot-tile';

      const canvas = document.createElement('div');
      canvas.className = 'shot-canvas';
      canvas.onclick = () => callbacks?.openLightbox?.(a.id);
      const img = document.createElement('img');
      img.alt = a.id;
      img.loading = 'lazy';
      fetchImageURL(a.id, true).then(u => { if (u) img.src = u; });
      canvas.appendChild(img);

      const cap = document.createElement('div');
      cap.className = 'shot-caption';
      cap.innerHTML = `
        <div class="shot-line">
          <strong class="num">${fmtClock(a.captured_at)}</strong>
          <span class="badge ${isMob ? 'green' : 'indigo'}">${icon(isMob ? 'smartphone' : 'monitor', 11)} ${esc(dev?.name || a.device_id)}</span>
        </div>
        <div class="shot-line subtle num">
          <span>${a.width || '?'}×${a.height || '?'} · ${fmtBytes(a.size_bytes)}</span>
          <span>${annCnt > 0 ? icon('tag', 11) + ' ' + annCnt : esc(a.kind)}</span>
        </div>
      `;
      tile.appendChild(canvas);
      tile.appendChild(cap);
      grid.appendChild(tile);
    }

    block.appendChild(grid);
    chaptersEl.appendChild(block);
  }
}
