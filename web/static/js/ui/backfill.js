// Graphite Ledger · Backfill / Manual Activity Label Modal (M4 data-open & .modal-box)

import { state } from '../store.js';
import { backfillSession, deleteSession } from '../api.js';
import { dateISOFromMs } from '../util/time.js';
import { fmtClock, fmtDur, esc } from '../util/format.js';
import { toast } from './toast.js';

let pending = null;
let onDone = null;

function setOpen(el, on) {
  if (!el) return;
  el.setAttribute('data-open', on ? 'true' : 'false');
  el.setAttribute('aria-hidden', on ? 'false' : 'true');
}

function toHHMM(ms) {
  const d = new Date(ms);
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

function parseRange() {
  const sDate = document.getElementById('bf-start-date')?.value || dateISOFromMs(pending?.startMs || Date.now());
  const eDate = document.getElementById('bf-end-date')?.value || sDate;
  const sTime = document.getElementById('bf-start-time')?.value || '12:00';
  const eTime = document.getElementById('bf-end-time')?.value || '12:30';
  const [sy, sm, sd] = sDate.split('-').map(Number);
  const [ey, em, ed] = eDate.split('-').map(Number);
  const [sh, smin] = sTime.split(':').map(Number);
  const [eh, emin] = eTime.split(':').map(Number);
  const startMs = new Date(sy, sm - 1, sd, sh || 0, smin || 0, 0, 0).getTime();
  let endMs = new Date(ey, em - 1, ed, eh || 0, emin || 0, 0, 0).getTime();
  let overnight = false;
  if (endMs <= startMs && sDate === eDate) {
    endMs = new Date(ey, em - 1, ed + 1, eh || 0, emin || 0, 0, 0).getTime();
    overnight = true;
  }
  return { startMs, endMs, overnight };
}

function refreshPreview() {
  const { startMs, endMs, overnight } = parseRange();
  if (pending) { pending.startMs = startMs; pending.endMs = endMs; }
  const dur = endMs - startMs;
  const lbl = document.getElementById('bf-range-label');
  const warnEl = document.getElementById('bf-overlap-warn');
  if (lbl) {
    const sISO = dateISOFromMs(startMs);
    const eISO = dateISOFromMs(endMs);
    lbl.innerHTML = `<span class="num">${fmtDur(dur)}</span> · ${sISO} ${fmtClock(startMs)} → ${eISO} ${fmtClock(endMs)}${overnight ? ' <span class="bf-plus-day">+1 天</span>' : ''}`;
  }
  if (warnEl) {
    const conflicts = (state.sessions || []).filter(s =>
      s.id !== pending?.id && s.start_at < endMs && (s.end_at || Date.now()) > startMs
    );
    if (conflicts.length) {
      warnEl.innerHTML = `<span class="status-shape is-warn" aria-hidden="true"></span><div>与已有会话重叠：${conflicts.slice(0, 2).map(c => esc(c.title)).join('、')}</div>`;
      warnEl.classList.remove('hidden');
    } else {
      warnEl.classList.add('hidden');
    }
  }
}

export function openBackfillModal(startMs, endMs, existing = null) {
  pending = { id: existing?.id || '', startMs, endMs };
  const modal = document.getElementById('backfill-modal');
  if (!modal) return;
  document.getElementById('bf-modal-title').textContent = existing?.id ? '编辑 / 删除时间段标签' : '添加时间段标签';
  document.getElementById('bf-delete')?.classList.toggle('hidden', !existing?.id);
  document.getElementById('bf-title').value = existing?.title || '';
  document.getElementById('bf-project').value = existing?.project || '';
  document.getElementById('bf-tags').value = Array.isArray(existing?.tags) ? existing.tags.join(',') : '';
  document.getElementById('bf-start-date').value = dateISOFromMs(startMs);
  document.getElementById('bf-end-date').value = dateISOFromMs(endMs);
  document.getElementById('bf-start-time').value = toHHMM(startMs);
  document.getElementById('bf-end-time').value = toHHMM(endMs);
  refreshPreview();
  setOpen(modal, true);
  document.getElementById('bf-title').focus({preventScroll:true});
}

export function closeBackfillModal() {
  setOpen(document.getElementById('backfill-modal'), false);
}

export function initBackfillModal(cb) {
  onDone = cb;
  const modal = document.getElementById('backfill-modal');
  document.getElementById('bf-close')?.addEventListener('click', closeBackfillModal);
  document.getElementById('bf-cancel')?.addEventListener('click', closeBackfillModal);
  modal?.addEventListener('click', e => { if (e.target === modal) closeBackfillModal(); });

  ['bf-start-date', 'bf-end-date', 'bf-start-time', 'bf-end-time'].forEach(id => {
    document.getElementById(id)?.addEventListener('change', refreshPreview);
  });

  document.querySelectorAll('#bf-presets [data-preset-title]').forEach(btn => {
    btn.addEventListener('click', () => {
      document.getElementById('bf-title').value = btn.dataset.presetTitle || '';
      if (btn.dataset.presetTag) document.getElementById('bf-tags').value = btn.dataset.presetTag;
    });
  });

  document.getElementById('bf-delete')?.addEventListener('click', async () => {
    if (!pending?.id) return;
    if (!confirm('确认删除该时间段标签？')) return;
    try {
      await deleteSession(pending.id);
      closeBackfillModal();
      toast('已删除时间段标签', 'pass');
      onDone?.();
    } catch (err) {
      toast(`删除失败: ${err.message}`, 'crit');
    }
  });

  document.getElementById('bf-save')?.addEventListener('click', async () => {
    const { startMs, endMs } = parseRange();
    if (endMs <= startMs || endMs - startMs > 24 * 3600 * 1000) {
      toast('时长必须大于 0 且不超过 24 小时', 'warn');
      return;
    }
    const title = document.getElementById('bf-title').value.trim();
    if (!title) { toast('请填写活动名称', 'warn'); return; }
    const project = document.getElementById('bf-project').value.trim();
    const tags = document.getElementById('bf-tags').value.split(',').map(s => s.trim()).filter(Boolean);
    const body = { title, project, tags, start_at: startMs, end_at: endMs, source: 'web_timeline' };
    if (pending?.id) body.id = pending.id;
    try {
      await backfillSession(body);
      closeBackfillModal();
      toast('时间段标签已保存', 'pass');
      onDone?.();
    } catch (err) {
      toast(`保存失败: ${err.message}`, 'crit');
    }
  });
}
