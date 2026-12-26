// Authenticated gallery and Markdown journal.

import { state, resolveApp, deviceById, isMobileDevice } from '../store.js';
import { fetchAssetObjectURL, createJournal, updateJournal, deleteJournal, uploadAssetBinary } from '../api.js';
import { dateISOFromMs } from '../util/time.js';
import { esc, fmtClock, fmtDateTime, fmtBytes } from '../util/format.js';
import { renderJournalMarkdown } from '../util/md.js';
import { newULID, sha256Hex, readImageDims } from '../util/ulid.js';
import { panelHTML } from '../ui/panel.js';
import { openLightboxById } from '../ui/lightbox.js';
import { openAppInspector } from '../ui/drawer.js';
import { toast } from '../ui/toast.js';

let editingJournalId = '';
let showEditor = false;
let pendingDraftInsert = '';

export function queueJournalInsert(mdSnippet) {
  pendingDraftInsert = mdSnippet;
  state.memoryMode = 'journal';
  showEditor = true;
}

let observer;
function hydrateThumbnails(container) {
  observer?.disconnect();
  const imgs = container.querySelectorAll('img[data-asset-thumb]');
  if (!imgs.length) return;
  const loadImg = async img => {
    const id = img.dataset.assetThumb;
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
          loadImg(e.target);
        }
      }
    }, { rootMargin: '180px' });
    observer = obs;
    imgs.forEach(img => obs.observe(img));
  } else {
    imgs.forEach(loadImg);
  }
}

function hydrateJournalEmbeds(container) {
  container.querySelectorAll('.jrn-inline-img[data-asset-id]').forEach(async img => {
    const id = img.dataset.assetId;
    const url = await fetchAssetObjectURL(id, true);
    if (url) img.src = url;
    img.tabIndex = 0;
    img.setAttribute('role','button');
    img.onclick = () => openLightboxById(id);
    img.onkeydown = event => {
      if (event.key === 'Enter' || event.key === ' ') {
        event.preventDefault();
        img.click();
      }
    };
  });
  container.querySelectorAll('.app-ref-pill[data-app-proc]').forEach(btn => {
    btn.onclick = () => openAppInspector(btn.dataset.appProc);
  });
}

export function renderMemoryView(root, ctx) {
  const allAssets = state.assets || [];
  const allJournals = state.journal || [];

  // Build date chapter counts
  const chapterMap = new Map();
  for (const a of allAssets) {
    const d = dateISOFromMs(a.captured_at);
    const entry = chapterMap.get(d) || { assets: 0, journals: 0 };
    entry.assets++;
    chapterMap.set(d, entry);
  }
  for (const j of allJournals) {
    const d = dateISOFromMs(j.occurred_at);
    const entry = chapterMap.get(d) || { assets: 0, journals: 0 };
    entry.journals++;
    chapterMap.set(d, entry);
  }
  const chapters = [...chapterMap.entries()].sort((a, b) => b[0].localeCompare(a[0]));

  const q = state.memorySearch.trim().toLowerCase();
  const filteredAssets = allAssets.filter(a => {
    if (state.memoryDateChapter && dateISOFromMs(a.captured_at) !== state.memoryDateChapter) return false;
    if (state.assetKind && a.kind !== state.assetKind) return false;
    if (q) {
      const text = `${a.device_id} ${a.kind} ${(a.annotations || []).map(n => n.content).join(' ')}`.toLowerCase();
      if (!text.includes(q)) return false;
    }
    return true;
  });

  const filteredJournals = allJournals.filter(j => {
    if (state.memoryDateChapter && dateISOFromMs(j.occurred_at) !== state.memoryDateChapter) return false;
    if (q) {
      const text = `${j.title} ${j.body_md} ${(j.tags || []).join(' ')}`.toLowerCase();
      if (!text.includes(q)) return false;
    }
    return true;
  });

  // Left sticky date chapters
  const sidebarHTML = `
    <aside class="memory-chapters">
      <div class="chapter-head num">按日期</div>
      <button type="button" class="chapter-item ${!state.memoryDateChapter ? 'active' : ''}" data-chapter="">
        <span>全部日期</span>
        <span class="num muted">${allAssets.length}/${allJournals.length}</span>
      </button>
      ${chapters.map(([d, c]) => `
        <button type="button" class="chapter-item ${state.memoryDateChapter === d ? 'active' : ''}" data-chapter="${esc(d)}">
          <span class="num">${esc(d.slice(5))}</span>
          <span class="num muted">${c.assets}图 · ${c.journals}记</span>
        </button>
      `).join('')}
      <div class="chapter-foot">
        <button type="button" class="btn-outline btn-xs" id="mem-toggle-scope">
          ${state.memoryScope === '30d' ? '当前：近 30 天 ✓' : '扩展至近 30 天'}
        </button>
      </div>
    </aside>
  `;

  // Top mode & filter toolbar
  const toolbarHTML = `
    <div class="memory-toolbar">
      <div class="seg-group" role="tablist">
        <button type="button" class="seg-btn ${state.memoryMode === 'gallery' ? 'active' : ''}" data-mem-mode="gallery">快照墙 (${filteredAssets.length})</button>
        <button type="button" class="seg-btn ${state.memoryMode === 'journal' ? 'active' : ''}" data-mem-mode="journal">日记 (${filteredJournals.length})</button>
        <button type="button" class="seg-btn ${state.memoryMode === 'mixed' ? 'active' : ''}" data-mem-mode="mixed">并排</button>
      </div>
      <div class="memory-filters">
        <select id="mem-kind-sel" class="input-sm" aria-label="类型筛选">
          <option value="" ${!state.assetKind ? 'selected' : ''}>全部类型</option>
          <option value="screenshot" ${state.assetKind === 'screenshot' ? 'selected' : ''}>截屏</option>
          <option value="photo" ${state.assetKind === 'photo' ? 'selected' : ''}>照片/附件</option>
        </select>
        <input type="search" id="mem-search" aria-label="搜索记忆" class="input-sm" placeholder="搜索标注、标题或正文…" value="${esc(state.memorySearch)}" />
        <button type="button" class="btn-primary btn-xs" id="mem-new-journal">${showEditor && state.memoryMode !== 'gallery' ? '收起' : '+ 写日记'}</button>
      </div>
    </div>
  `;

  // Journal Editor (Split Markdown + Live Editorial Preview)
  const editEntry = editingJournalId ? allJournals.find(j => j.id === editingJournalId) : null;
  const draftKey = `keeper_jrn_draft_${editingJournalId || 'new'}`;
  const savedDraft = localStorage.getItem(draftKey) ?? editEntry?.body_md ?? '';
  const initialBody = pendingDraftInsert
    ? `${(savedDraft)}${(savedDraft) ? '\n\n' : ''}${pendingDraftInsert}`
    : (savedDraft);
  if (pendingDraftInsert) pendingDraftInsert = '';

  const recentApps = (state.insights?.top_apps || []).slice(0, 6);
  const recentAssets = allAssets.slice(0, 8);

  const editorHTML = showEditor ? panelHTML({
    title: editingJournalId ? '编辑日记条目' : '写日记',
    span: 12,
    actions: `
      <label class="btn-outline btn-xs" style="cursor:pointer">
        上传图片 <input type="file" id="jrn-file-upload" accept="image/*" hidden />
      </label>
      <button type="button" class="btn-outline btn-xs" id="jrn-cancel">取消</button>
      <button type="button" class="btn-primary btn-xs" id="jrn-save">保存日记</button>
    `,
    body: `
      <div class="jrn-meta-row">
        <input type="text" id="jrn-title" aria-label="日记标题" class="input-base" placeholder="日记标题…" value="${esc(editEntry?.title || '')}" />
        <input type="text" id="jrn-tags" aria-label="日记标签" class="input-base" placeholder="标签，逗号分隔（如：产出,复盘）" value="${esc((editEntry?.tags || []).join(', '))}" />
      </div>
      <div class="jrn-quick-refs">
        <span class="muted num" style="font-size:11px">快捷插入：</span>
        ${recentApps.map(a => `<button type="button" class="chip-btn" data-jrn-ins="keeper://app/${esc(a.process_name)}">+ ${esc(a.app_label || a.process_name)}</button>`).join('')}
        ${recentAssets.map(a => `<button type="button" class="chip-btn" data-jrn-ins="![快照 ${fmtClock(a.captured_at)}](keeper://asset/${esc(a.id)})">+ 图 ${fmtClock(a.captured_at)}</button>`).join('')}
      </div>
      <div class="journal-editor">
        <textarea id="jrn-body" aria-label="日记正文" class="jrn-textarea" rows="10" placeholder="支持 Markdown、直接粘贴截图、或点击上方引用最近应用与快照…">${esc(initialBody)}</textarea>
        <div id="jrn-preview" class="jrn-preview journal-prose"></div>
      </div>
    `,
  }) : '';

  // Content views
  const galleryHTML = filteredAssets.length ? `
    <div class="masonry-grid">
      ${filteredAssets.map(a => {
        const isMob = isMobileDevice(a.device_id);
        const dev = deviceById(a.device_id);
        return `
          <button type="button" class="capture-card ${isMob ? 'portrait' : 'landscape'}" data-open-lb="${esc(a.id)}">
            <img data-asset-thumb="${esc(a.id)}" alt="capture ${esc(a.id)}" loading="lazy" />
            <div class="capture-overlay num">
              <span>${fmtClock(a.captured_at)} · ${esc(dev?.name || a.device_id)}</span>
              <span>${a.width || '?'}×${a.height || '?'} · ${fmtBytes(a.size_bytes)}${(a.annotations || []).length ? ` · 标${a.annotations.length}` : ''}</span>
            </div>
          </button>
        `;
      }).join('')}
    </div>
  ` : `<div class="empty-line num">当前筛选条件下暂无快照</div>`;

  const journalHTML = filteredJournals.length ? `
    <div class="journal-feed">
      ${filteredJournals.map(j => `
        <article class="journal-article" data-jrn-id="${esc(j.id)}">
          <header class="journal-art-head">
            <div>
              <div class="num muted" style="font-size:12px">${fmtDateTime(j.occurred_at)}</div>
              <h2 class="journal-art-title">${esc(j.title || '无标题记录')}</h2>
            </div>
            <div class="journal-art-actions">
              <button type="button" class="btn-link btn-xs jrn-edit-btn" data-id="${esc(j.id)}">编辑</button>
              <button type="button" class="btn-link btn-xs st-crit jrn-del-btn" data-id="${esc(j.id)}">删除</button>
            </div>
          </header>
          ${(j.tags || []).length ? `<div class="journal-tags">${j.tags.map(t => `<span class="chip-tag">${esc(t)}</span>`).join('')}</div>` : ''}
          <div class="journal-prose">${renderJournalMarkdown(j.body_md, proc => resolveApp(proc))}</div>
        </article>
      `).join('')}
    </div>
  ` : `<div class="empty-line num">当前时间窗暂无日记条目</div>`;

  let mainContent = '';
  if (state.memoryMode === 'gallery') mainContent = galleryHTML;
  else if (state.memoryMode === 'journal') mainContent = `${editorHTML}${journalHTML}`;
  else mainContent = `${editorHTML}<div class="mixed-split"><div>${journalHTML}</div><div>${galleryHTML}</div></div>`;

  root.innerHTML = `
    <div class="memory-layout">
      ${sidebarHTML}
      <div class="memory-main">
        ${toolbarHTML}
        ${mainContent}
      </div>
    </div>
  `;

  hydrateThumbnails(root);
  hydrateJournalEmbeds(root);

  // Wire controls
  root.querySelectorAll('[data-chapter]').forEach(btn => {
    btn.onclick = () => {
      state.memoryDateChapter = btn.dataset.chapter || '';
      renderMemoryView(root, ctx);
    };
  });
  root.querySelectorAll('[data-mem-mode]').forEach(btn => {
    btn.onclick = () => {
      state.memoryMode = btn.dataset.memMode;
      renderMemoryView(root, ctx);
    };
  });
  root.querySelector('#mem-kind-sel')?.addEventListener('change', e => {
    state.assetKind = e.target.value;
    ctx.reloadAssets();
  });
  root.querySelector('#mem-search')?.addEventListener('input', e => {
    if (e.isComposing) return;
    const pos = e.target.selectionStart;
    state.memorySearch = e.target.value;
    renderMemoryView(root, ctx);
    const input = root.querySelector('#mem-search');
    input.focus({preventScroll:true});
    input.setSelectionRange(pos,pos);
  });
  root.querySelector('#mem-search').oncompositionend = e => {
    e.target.dispatchEvent(new Event('input'));
  };
  root.querySelector('#mem-toggle-scope')?.addEventListener('click', () => {
    state.memoryScope = state.memoryScope === '30d' ? 'range' : '30d';
    state.memoryDateChapter = '';
    ctx.reloadAssets?.();
  });
  root.querySelector('#mem-new-journal')?.addEventListener('click', () => {
    showEditor = !showEditor || state.memoryMode === 'gallery';
    if (!showEditor) editingJournalId = '';
    if (showEditor && state.memoryMode === 'gallery') state.memoryMode = 'journal';
    renderMemoryView(root, ctx);
  });
  root.querySelectorAll('[data-open-lb]').forEach(btn => {
    btn.onclick = () => openLightboxById(btn.dataset.openLb);
  });

  // Journal CRUD & Live Preview
  const ta = root.querySelector('#jrn-body');
  const prev = root.querySelector('#jrn-preview');
  const syncPreview = () => {
    if (!ta || !prev) return;
    prev.innerHTML = renderJournalMarkdown(ta.value, proc => resolveApp(proc));
    hydrateJournalEmbeds(prev);
    localStorage.setItem(draftKey, ta.value);
  };
  if (ta) {
    const title = root.querySelector('#jrn-title');
    const tags = root.querySelector('#jrn-tags');
    let meta;
    try { meta = JSON.parse(localStorage.getItem(draftKey+'_meta')); }
    catch { localStorage.removeItem(draftKey+'_meta'); }
    if (meta) { title.value = meta.title; tags.value = meta.tags; }
    title.oninput = tags.oninput = () => localStorage.setItem(draftKey+'_meta',JSON.stringify({title:title.value,tags:tags.value}));
    syncPreview();
    ta.addEventListener('input', syncPreview);
    ta.addEventListener('keydown', e => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        root.querySelector('#jrn-save')?.click();
      }
    });
    // Paste image support
    ta.addEventListener('paste', async e => {
      const items = [...(e.clipboardData?.items || [])];
      const imgItem = items.find(it => it.type.startsWith('image/'));
      if (!imgItem) return;
      e.preventDefault();
      const file = imgItem.getAsFile();
      if (file) await handleImageUpload(file, ta, syncPreview);
    });
  }

  root.querySelectorAll('[data-jrn-ins]').forEach(btn => {
    btn.onclick = () => {
      if (!ta) return;
      const ins = btn.dataset.jrnIns;
      const pos = ta.selectionStart ?? ta.value.length;
      ta.value = `${ta.value.slice(0, pos)}\n${ins}\n${ta.value.slice(pos)}`;
      syncPreview();
      ta.focus();
    };
  });

  root.querySelector('#jrn-file-upload')?.addEventListener('change', async e => {
    const file = e.target.files?.[0];
    if (file && ta) await handleImageUpload(file, ta, syncPreview);
  });

  root.querySelector('#jrn-cancel')?.addEventListener('click', () => {
    showEditor = false;
    editingJournalId = '';
    renderMemoryView(root, ctx);
  });

  root.querySelector('#jrn-save')?.addEventListener('click', async () => {
    const title = root.querySelector('#jrn-title')?.value?.trim() || '';
    const body_md = ta?.value?.trim() || '';
    const tags = (root.querySelector('#jrn-tags')?.value || '').split(',').map(s => s.trim()).filter(Boolean);
    if (!body_md) {
      toast('请填写日记正文', 'warn');
      return;
    }
    const save = root.querySelector('#jrn-save');
    if (save.disabled) return;
    save.disabled = true;
    try {
      if (editingJournalId) {
        await updateJournal(editingJournalId, { title, body_md, tags, occurred_at:editEntry?.occurred_at });
        toast('日记已更新', 'pass');
      } else {
        await createJournal({ title, body_md, tags });

        toast('日记已保存', 'pass');
      }
      localStorage.removeItem(draftKey);
      localStorage.removeItem(draftKey+'_meta');
      showEditor = false;
      editingJournalId = '';
      ctx.reloadJournal?.();
    } catch (err) {
      save.disabled = false;
      toast(`保存失败: ${err.message}`, 'crit');
    }
  });

  root.querySelectorAll('.jrn-edit-btn').forEach(btn => {
    btn.onclick = () => {
      editingJournalId = btn.dataset.id;
      showEditor = true;
      renderMemoryView(root, ctx);
    };
  });
  root.querySelectorAll('.jrn-del-btn').forEach(btn => {
    btn.onclick = async () => {
      if (!confirm('确认删除该条日记？')) return;
      try {
        await deleteJournal(btn.dataset.id);
        localStorage.removeItem('keeper_jrn_draft_'+btn.dataset.id);
        localStorage.removeItem('keeper_jrn_draft_'+btn.dataset.id+'_meta');
        if (editingJournalId === btn.dataset.id) {
          showEditor = false;
          editingJournalId = '';
        }
        toast('日记已删除', 'pass');
        ctx.reloadJournal?.();
      } catch (err) {
        toast(`删除失败: ${err.message}`, 'crit');
      }
    };
  });
}

async function handleImageUpload(file, ta, syncPreview) {
  try {
    toast('正在上传图片…', 'info', 2000);
    const buf = await file.arrayBuffer();
    const ulid = newULID();
    const sha = await sha256Hex(buf);
    const dims = await readImageDims(file);
    await uploadAssetBinary(ulid, file, {
      'Content-Type': file.type || 'image/png',
      'X-Device-Id': state.deviceId || 'web-upload',
      'X-Asset-Kind': 'photo',
      'X-Captured-At': String(Date.now()),
      'X-Sha256': sha,
      'X-Width': String(dims.width || 0),
      'X-Height': String(dims.height || 0),
    });
    const pos = ta.selectionStart ?? ta.value.length;
    const md = `![${file.name || '图片'}](keeper://asset/${ulid})`;
    ta.value = `${ta.value.slice(0, pos)}\n${md}\n${ta.value.slice(pos)}`;
    syncPreview();
    toast('图片已上传并嵌入正文', 'pass');
  } catch (err) {
    toast(`图片上传失败: ${err.message}`, 'crit');
  }
}
