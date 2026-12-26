// Graphite Ledger · Fullscreen Capture Lightbox (M4 data-open & .lightbox-*)

import { state, deviceById, isMobileDevice } from '../store.js';
import { fetchAssetObjectURL, createAnnotation } from '../api.js';
import { esc, fmtDateTime, fmtBytes } from '../util/format.js';
import { toast } from './toast.js';

let lbIndex = -1;
let gallery = [];
let zoomFull = false;
let showInfo = true;
let onAnnotationSaved = null;
let onWriteToJournal = null;

function setOpen(el, on) {
  if (!el) return;
  el.setAttribute('data-open', on ? 'true' : 'false');
  el.setAttribute('aria-hidden', on ? 'false' : 'true');
}

export function openLightboxById(id, customGallery = null) {
  gallery = Array.isArray(customGallery) && customGallery.length ? customGallery : (state.assets || []);
  const idx = gallery.findIndex(a => a.id === id);
  if (idx < 0) gallery = [{id,kind:'日记图片',annotations:[]}];
  lbIndex = Math.max(0,idx);
  zoomFull = false;
  setOpen(document.getElementById('lightbox-modal'), true);
  document.getElementById('lb-close').focus();
  renderLightbox();
}

export function closeLightbox() {
  setOpen(document.getElementById('lightbox-modal'), false);
  lbIndex = -1;
}

async function renderLightbox() {
  const a = gallery[lbIndex];
  if (!a) return;
  const img = document.getElementById('lb-img');
  const titleEl = document.getElementById('lb-title');
  const metaEl = document.getElementById('lb-meta');
  const annEl = document.getElementById('lb-annotations');
  const cntEl = document.getElementById('lb-notes-count');
  const prevBtn = document.getElementById('lb-prev');
  const nextBtn = document.getElementById('lb-next');
  const sideEl = document.getElementById('lb-side');

  if (prevBtn) prevBtn.disabled = lbIndex <= 0;
  if (nextBtn) nextBtn.disabled = lbIndex >= gallery.length - 1;
  if (sideEl) sideEl.classList.toggle('hidden', !showInfo);

  const dev = deviceById(a.device_id);
  const osLabel = dev?.os === 'freertos-bk7252nl' ? 'BK7252NL' : isMobileDevice(a.device_id) ? 'Android' : 'Windows';

  if (titleEl) titleEl.textContent = `快照 · ${lbIndex + 1} / ${gallery.length}`;
  if (cntEl) cntEl.textContent = String((a.annotations || []).length);
  if (metaEl && !a.captured_at) {
    metaEl.textContent = a.kind;
  } else if (metaEl) {
    metaEl.innerHTML = `
      <span>${fmtDateTime(a.captured_at)}</span>
      <span>${esc(dev?.name || a.device_id)} (${osLabel})</span>
      <span>${a.width || '?'}×${a.height || '?'}</span>
      <span>${fmtBytes(a.size_bytes)}</span>
      <span>${esc(a.mime_type || a.kind)}</span>
      <span>tier:${esc(a.storage_tier || 'hot')}</span>
    `;
  }
  if (annEl) {
    annEl.innerHTML = (a.annotations || []).length
      ? a.annotations.map(n => `
          <li class="lb-note">
            <div class="lb-note-meta"><span class="caps">${esc(n.kind || 'note')}</span></div>
            <p>${esc(n.content)}</p>
          </li>
        `).join('')
      : `<li class="muted num" style="font-size:12px">暂无标注</li>`;
  }
  if (img) {
    img.style.maxWidth = zoomFull ? 'none' : '';
    img.style.maxHeight = zoomFull ? 'none' : '';
    img.src = '';
    const url = await fetchAssetObjectURL(a.id, false);
    if (url && gallery[lbIndex]?.id === a.id) img.src = url;
  }

  if (gallery[lbIndex - 1]) fetchAssetObjectURL(gallery[lbIndex - 1].id, false);
  if (gallery[lbIndex + 1]) fetchAssetObjectURL(gallery[lbIndex + 1].id, false);
}

export function initLightbox({ onSaved, onInsertJournal } = {}) {
  onAnnotationSaved = onSaved;
  onWriteToJournal = onInsertJournal;

  document.getElementById('lb-close')?.addEventListener('click', closeLightbox);
  document.getElementById('lb-prev')?.addEventListener('click', () => { if (lbIndex > 0) { lbIndex--; renderLightbox(); } });
  document.getElementById('lb-next')?.addEventListener('click', () => { if (lbIndex < gallery.length - 1) { lbIndex++; renderLightbox(); } });

  document.getElementById('lb-copy-uri')?.addEventListener('click', async () => {
    const a = gallery[lbIndex];
    if (!a) return;
    try {
      await navigator.clipboard.writeText(`keeper://asset/${a.id}`);
      toast('快照引用已复制', 'pass');
    } catch {
      toast(`请手动复制 keeper://asset/${a.id}`,'warn');
    }
  });

  document.getElementById('lb-download')?.addEventListener('click', async () => {
    const a = gallery[lbIndex];
    if (!a) return;
    const url = await fetchAssetObjectURL(a.id, false);
    if (!url) return;
    const link = document.createElement('a');
    link.href = url;
    link.download = `capture-${a.id}.webp`;
    link.click();
  });

  document.getElementById('lb-to-journal')?.addEventListener('click', () => {
    const a = gallery[lbIndex];
    if (!a) return;
    closeLightbox();
    onWriteToJournal?.(a);
  });

  document.getElementById('lb-note-form')?.addEventListener('submit', async e => {
    e.preventDefault();
    const a = gallery[lbIndex];
    const kind = document.getElementById('lb-ann-kind')?.value?.trim() || 'note';
    const contentEl = document.getElementById('lb-ann-content');
    const content = contentEl?.value?.trim() || '';
    if (!a || !content) return;
    try {
      await createAnnotation({ targetId: a.id, kind, content });
      a.annotations = [...(a.annotations || []), { kind, content }];
      if (contentEl) contentEl.value = '';
      renderLightbox();
      toast('标注已保存', 'pass');
      onAnnotationSaved?.();
    } catch (err) {
      toast(`标注失败: ${err.message}`, 'crit');
    }
  });

  window.addEventListener('keydown', e => {
    if (lbIndex < 0) return;
    if (state.gateOpen) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      return closeLightbox();
    }
    if (e.target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName)) return;
    if (e.key === 'ArrowLeft' && lbIndex > 0) { lbIndex--; renderLightbox(); }
    else if (e.key === 'ArrowRight' && lbIndex < gallery.length - 1) { lbIndex++; renderLightbox(); }
    else if (e.key.toLowerCase() === 'z') { zoomFull = !zoomFull; renderLightbox(); }
    else if (e.key === '0') { zoomFull = false; renderLightbox(); }
    else if (e.key.toLowerCase() === 'i') { showInfo = !showInfo; document.getElementById('lb-side')?.classList.toggle('hidden', !showInfo); }
  });
}
