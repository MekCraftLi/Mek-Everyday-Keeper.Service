import { store, apiFetch, fetchImageURL } from '../api.js';
import { icon } from '../icons.js';
import { esc, fmtClock, fmtDur } from '../utils.js';

const ULID_CHARS = '0123456789ABCDEFGHJKMNPQRSTVWXYZ';

function newULID(nowMs = Date.now()) {
  let t = Math.max(0, Math.floor(nowMs));
  let timePart = '';
  for (let i = 0; i < 10; i++) {
    timePart = ULID_CHARS[t % 32] + timePart;
    t = Math.floor(t / 32);
  }
  const rand = new Uint8Array(16);
  if (globalThis.crypto?.getRandomValues) {
    globalThis.crypto.getRandomValues(rand);
  } else {
    for (let i = 0; i < 16; i++) rand[i] = Math.floor(Math.random() * 256);
  }
  let randPart = '';
  for (let i = 0; i < 16; i++) {
    randPart += ULID_CHARS[rand[i] % 32];
  }
  return timePart + randPart;
}

async function sha256Hex(buf) {
  if (!globalThis.crypto?.subtle) return '';
  const digest = await globalThis.crypto.subtle.digest('SHA-256', buf);
  return Array.from(new Uint8Array(digest))
    .map(b => b.toString(16).padStart(2, '0'))
    .join('');
}

async function readImageDims(blob) {
  try {
    if (globalThis.createImageBitmap) {
      const bmp = await createImageBitmap(blob);
      const dims = { width: bmp.width, height: bmp.height };
      bmp.close?.();
      return dims;
    }
  } catch {
    // ignore decode failure
  }
  return { width: 0, height: 0 };
}

function insertAtCursor(ta, text) {
  if (!ta) return;
  const start = ta.selectionStart ?? ta.value.length;
  const end = ta.selectionEnd ?? ta.value.length;
  const before = ta.value.slice(0, start);
  const after = ta.value.slice(end);
  const prefix = before && !before.endsWith('\n') ? '\n' : '';
  const suffix = after && !after.startsWith('\n') ? '\n' : '';
  const ins = `${prefix}${text}${suffix}`;
  ta.value = before + ins + after;
  const pos = before.length + ins.length;
  ta.selectionStart = pos;
  ta.selectionEnd = pos;
  ta.focus();
}

function renderJournalBodyHTML(md) {
  const escaped = esc(md || '');
  // Replace Markdown images referencing keeper://asset/<id> or keeper://screenshot/<id>
  let html = escaped.replace(
    /!\[([^\]]*)\]\(keeper:\/\/(?:asset|screenshot)\/([A-Za-z0-9]+)\)/g,
    (_, alt, id) => {
      const label = alt || `截图 ${id.slice(-6)}`;
      return `<figure class="jrn-img-card"><img class="jrn-inline-img" data-asset-id="${id}" alt="${label}" /><figcaption>${label}</figcaption></figure>`;
    },
  );
  // Replace remaining bare keeper://asset/<id> or keeper://screenshot/<id>
  html = html.replace(
    /(^|[\s(])keeper:\/\/(?:asset|screenshot)\/([A-Za-z0-9]+)/g,
    (_, lead, id) =>
      `${lead}<figure class="jrn-img-card"><img class="jrn-inline-img" data-asset-id="${id}" alt="快照 ${id.slice(-6)}" /><figcaption>keeper://asset/${id}</figcaption></figure>`,
  );
  return `<div class="jrn-rich-body"><div class="jrn-p">${html}</div></div>`;
}

function hydrateInlineImages(container, callbacks) {
  if (!container) return;
  container.querySelectorAll('.jrn-inline-img[data-asset-id]').forEach(async img => {
    const id = img.dataset.assetId;
    if (!id) return;
    const thumbUrl = await fetchImageURL(id, true);
    if (thumbUrl) {
      img.src = thumbUrl;
    } else {
      img.alt = `图片加载失败 (${id})`;
    }
    img.onclick = async () => {
      if (store.assets.some(a => a.id === id)) {
        callbacks?.openLightbox?.(id);
        return;
      }
      const fullUrl = await fetchImageURL(id, false);
      if (fullUrl) window.open(fullUrl, '_blank', 'noopener');
    };
  });
}

export function renderJournal(callbacks) {
  const root = document.getElementById('journal-root');
  if (!root) return;

  const recentApps = (store.insights?.top_apps || []).slice(0, 5);
  const recentAssets = (store.assets || []).slice(0, 6);
  const pickerAssets = (store.assets || []).slice(0, 40);

  const refChips = [
    ...recentApps.map(a => `<button type="button" class="ref-chip" data-insert="keeper://app/${esc(a.process_name)}">+ ${esc(a.app_label)}</button>`),
    ...recentAssets.map(a => `<button type="button" class="ref-chip" data-insert="![快照 ${fmtClock(a.captured_at)}](keeper://asset/${esc(a.id)})">+ 快照 ${fmtClock(a.captured_at)}</button>`),
  ].join('');

  const sessionsHTML = (store.sessions || []).length
    ? store.sessions.slice().reverse().map(s => `
        <div class="entry-item">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:8px">
            <strong>${esc(s.title)}</strong>
            <span class="badge indigo">${esc(s.source)}</span>
          </div>
          <div class="subtle num" style="font-size:11.5px;margin-top:4px">
            ${fmtClock(s.start_at)} – ${s.end_at ? fmtClock(s.end_at) : '进行中'}${s.end_at ? ' · ' + fmtDur(s.end_at - s.start_at) : ''}${s.project ? ' · ' + esc(s.project) : ''}
          </div>
        </div>
      `).join('')
    : '<div class="muted" style="padding:14px 4px">当日暂无专注会话，可在左侧栏开启或在时间轴拖拽补录。</div>';

  const entriesHTML = (store.journal || []).length
    ? store.journal.map(e => `
        <article class="entry-item">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap">
            <strong>${esc(e.title || '无标题记录')}</strong>
            <span class="subtle num" style="font-size:11.5px">${new Date(e.occurred_at).toLocaleString()}</span>
          </div>
          ${(e.tags || []).length ? `<div style="margin-top:5px;display:flex;gap:5px;flex-wrap:wrap">${e.tags.map(t => `<span class="badge neutral">${esc(t)}</span>`).join('')}</div>` : ''}
          ${renderJournalBodyHTML(e.body_md)}
        </article>
      `).join('')
    : '<div class="muted" style="padding:14px 4px">暂无日记记录。</div>';

  root.innerHTML = `
    <div style="display:flex;flex-direction:column;gap:20px">
      <section class="panel-clean">
        <div class="pane-head">
          <div class="pane-title">${icon('book-open', 15)} <span>撰写多模态工作日记</span></div>
          <span class="subtle" style="font-size:11.5px">支持 Ctrl+V 粘贴图片、拖拽上传或选取系统截图</span>
        </div>
        <div class="editor-stack">
          <input id="jrn-title" type="text" placeholder="标题（如：12月5日开发与排查复盘）" />
          <input id="jrn-tags" type="text" placeholder="标签，逗号分隔（如 dev,review）" />
          ${refChips ? `<div class="quick-refs">${refChips}</div>` : ''}
          <div class="editor-toolbar">
            <div class="editor-actions">
              <input id="jrn-file-input" type="file" accept="image/*" multiple class="hidden" />
              <button type="button" id="btn-upload-img" class="ghost-btn">${icon('plus', 13)} 粘贴 / 上传图片</button>
              <button type="button" id="btn-pick-shot" class="ghost-btn">${icon('image', 13)} 插入系统截图 (${pickerAssets.length})</button>
              <button type="button" id="btn-toggle-preview" class="ghost-btn">${icon('maximize', 13)} 预览图文</button>
            </div>
            <span id="jrn-upload-status" class="subtle" style="font-size:11.5px"></span>
          </div>
          <div id="jrn-shot-picker" class="jrn-shot-picker hidden">
            <div style="display:flex;justify-content:space-between;align-items:center">
              <span class="subtle" style="font-size:11.5px">点击任意截图插入到正文光标处</span>
              <button type="button" id="btn-close-picker" class="icon-btn" title="收起">${icon('x', 13)}</button>
            </div>
            <div id="jrn-picker-grid" class="jrn-picker-grid"></div>
          </div>
          <textarea id="jrn-body" class="jrn-textarea" rows="7" placeholder="记录今天的关键进展、思考；可直接 Ctrl+V 粘贴剪贴板截图，或拖入图片文件…"></textarea>
          <div id="jrn-preview-box" class="jrn-preview-box hidden"></div>
          <div style="display:flex;justify-content:flex-end">
            <button id="btn-save-journal" class="primary-btn">${icon('plus', 14)} 保存并索引引用</button>
          </div>
        </div>
      </section>

      <section class="panel-clean">
        <div class="pane-head">
          <div class="pane-title">${icon('layers', 15)} <span>历史日记归档</span></div>
          <span class="badge neutral num">${(store.journal || []).length} 篇</span>
        </div>
        <div id="jrn-entries-list" class="entry-list">${entriesHTML}</div>
      </section>
    </div>

    <aside class="panel-clean">
      <div class="pane-head">
        <div class="pane-title">${icon('clock', 15)} <span>专注会话与补录</span></div>
        <span class="badge neutral num">${(store.sessions || []).length} 段</span>
      </div>
      <div class="entry-list">${sessionsHTML}</div>
    </aside>
  `;

  const ta = document.getElementById('jrn-body');
  const statusEl = document.getElementById('jrn-upload-status');
  const previewBox = document.getElementById('jrn-preview-box');
  const pickerEl = document.getElementById('jrn-shot-picker');
  const pickerGrid = document.getElementById('jrn-picker-grid');
  const fileInput = document.getElementById('jrn-file-input');

  function refreshPreview() {
    if (!previewBox || previewBox.classList.contains('hidden')) return;
    previewBox.innerHTML = renderJournalBodyHTML(ta?.value || '');
    hydrateInlineImages(previewBox, callbacks);
  }

  async function uploadAndInsertImages(files) {
    const imgs = Array.from(files || []).filter(f => f && f.type && f.type.startsWith('image/'));
    if (!imgs.length) return;
    if (statusEl) statusEl.textContent = `正在上传 ${imgs.length} 张图片...`;
    try {
      for (const file of imgs) {
        const nowMs = Date.now();
        const assetID = newULID(nowMs);
        const buf = await file.arrayBuffer();
        const sha = await sha256Hex(buf);
        const dims = await readImageDims(file);
        const headers = {
          Authorization: 'Bearer ' + store.token,
          'Content-Type': file.type || 'image/png',
          'X-Device-Id': store.deviceId || 'web-journal',
          'X-Asset-Kind': 'journal_image',
          'X-Captured-At': String(nowMs),
        };
        if (sha) headers['X-Sha256'] = sha;
        if (dims.width > 0) headers['X-Width'] = String(dims.width);
        if (dims.height > 0) headers['X-Height'] = String(dims.height);

        const res = await fetch(`/api/v1/ingest/assets/${encodeURIComponent(assetID)}`, {
          method: 'PUT',
          headers,
          body: buf,
        });
        if (!res.ok) {
          throw new Error(`上传失败 HTTP ${res.status}: ${await res.text()}`);
        }
        const blobUrl = URL.createObjectURL(file);
        store.imgCache.set(`${assetID}:t`, blobUrl);
        store.imgCache.set(`${assetID}:o`, blobUrl);
        store.assets.unshift({
          id: assetID,
          kind: 'journal_image',
          device_id: store.deviceId || 'web-journal',
          mime_type: file.type || 'image/png',
          size_bytes: buf.byteLength,
          width: dims.width || null,
          height: dims.height || null,
          captured_at: nowMs,
          storage_tier: 'hot',
        });

        const rawName = (file.name || '').replace(/\.[^.]+$/, '').trim();
        const alt = rawName && rawName !== 'image' ? rawName : `插图 ${fmtClock(nowMs)}`;
        insertAtCursor(ta, `![${alt}](keeper://asset/${assetID})`);
      }
      if (statusEl) statusEl.textContent = `已插入 ${imgs.length} 张图片`;
      refreshPreview();
    } catch (err) {
      if (statusEl) statusEl.textContent = '';
      callbacks?.showError?.(err.message);
    }
  }

  root.querySelectorAll('.ref-chip').forEach(chip => {
    chip.onclick = () => {
      insertAtCursor(ta, chip.dataset.insert || '');
      refreshPreview();
    };
  });

  document.getElementById('btn-upload-img')?.addEventListener('click', () => fileInput?.click());
  fileInput?.addEventListener('change', () => {
    if (fileInput.files?.length) {
      uploadAndInsertImages(fileInput.files);
      fileInput.value = '';
    }
  });

  if (ta) {
    ta.addEventListener('paste', e => {
      const items = Array.from(e.clipboardData?.items || []);
      const imgFiles = items
        .filter(it => it.kind === 'file' && it.type.startsWith('image/'))
        .map(it => it.getAsFile())
        .filter(Boolean);
      if (imgFiles.length) {
        e.preventDefault();
        uploadAndInsertImages(imgFiles);
      }
    });
    ta.addEventListener('dragover', e => {
      e.preventDefault();
      ta.classList.add('drop-active');
    });
    ta.addEventListener('dragleave', () => ta.classList.remove('drop-active'));
    ta.addEventListener('drop', e => {
      e.preventDefault();
      ta.classList.remove('drop-active');
      if (e.dataTransfer?.files?.length) {
        uploadAndInsertImages(e.dataTransfer.files);
      }
    });
    ta.addEventListener('input', refreshPreview);
  }

  let pickerRendered = false;
  document.getElementById('btn-pick-shot')?.addEventListener('click', () => {
    if (!pickerEl || !pickerGrid) return;
    pickerEl.classList.toggle('hidden');
    if (!pickerRendered && !pickerEl.classList.contains('hidden')) {
      pickerRendered = true;
      if (!pickerAssets.length) {
        pickerGrid.innerHTML = '<div class="muted" style="grid-column:1/-1;padding:8px">当前范围暂无可用截图</div>';
        return;
      }
      pickerGrid.innerHTML = pickerAssets
        .map(
          a => `<button type="button" class="jrn-picker-item" data-id="${esc(a.id)}" data-ts="${a.captured_at}" title="${esc(a.device_id)} · ${fmtClock(a.captured_at)}">
            <img data-pick-id="${esc(a.id)}" alt="" />
            <div class="jrn-picker-cap"><span>${esc(a.device_id)}</span><span class="num">${fmtClock(a.captured_at)}</span></div>
          </button>`,
        )
        .join('');
      pickerGrid.querySelectorAll('img[data-pick-id]').forEach(async img => {
        const u = await fetchImageURL(img.dataset.pickId, true);
        if (u) img.src = u;
      });
      pickerGrid.querySelectorAll('.jrn-picker-item').forEach(btn => {
        btn.onclick = () => {
          const ts = Number(btn.dataset.ts || 0);
          insertAtCursor(ta, `![截图 ${fmtClock(ts)}](keeper://asset/${btn.dataset.id})`);
          refreshPreview();
        };
      });
    }
  });

  document.getElementById('btn-close-picker')?.addEventListener('click', () => {
    pickerEl?.classList.add('hidden');
  });

  document.getElementById('btn-toggle-preview')?.addEventListener('click', () => {
    if (!previewBox) return;
    previewBox.classList.toggle('hidden');
    refreshPreview();
  });

  hydrateInlineImages(document.getElementById('jrn-entries-list'), callbacks);

  const saveBtn = document.getElementById('btn-save-journal');
  if (saveBtn) {
    saveBtn.onclick = async () => {
      const title = document.getElementById('jrn-title').value.trim();
      const body_md = (ta?.value || '').trim();
      const tags = document.getElementById('jrn-tags').value.split(',').map(s => s.trim()).filter(Boolean);
      if (!body_md) return;
      try {
        await apiFetch('/api/v1/journal', {
          method: 'POST',
          body: JSON.stringify({ title, body_md, tags }),
        });
        callbacks?.reload?.();
      } catch (err) {
        callbacks?.showError?.(err.message);
      }
    };
  }
}
