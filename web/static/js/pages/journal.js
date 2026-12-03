import { store, apiFetch } from '../api.js';
import { icon } from '../icons.js';
import { esc, fmtClock, fmtDur } from '../utils.js';

export function renderJournal(callbacks) {
  const root = document.getElementById('journal-root');
  if (!root) return;

  const recentApps = (store.insights?.top_apps || []).slice(0, 5);
  const recentAssets = (store.assets || []).slice(0, 4);

  const refChips = [
    ...recentApps.map(a => `<button type="button" class="ref-chip" data-insert="keeper://app/${esc(a.process_name)}">+ ${esc(a.app_label)}</button>`),
    ...recentAssets.map(a => `<button type="button" class="ref-chip" data-insert="keeper://asset/${esc(a.id)}">+ 快照 ${fmtClock(a.captured_at)}</button>`),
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
          <pre class="entry-body">${esc(e.body_md)}</pre>
        </article>
      `).join('')
    : '<div class="muted" style="padding:14px 4px">暂无日记记录。</div>';

  root.innerHTML = `
    <div style="display:flex;flex-direction:column;gap:20px">
      <section class="panel-clean">
        <div class="pane-head">
          <div class="pane-title">${icon('book-open', 15)} <span>撰写多模态工作日记</span></div>
          <span class="subtle" style="font-size:11.5px">自动解析 keeper:// 引用并建立双向图谱</span>
        </div>
        <div class="editor-stack">
          <input id="jrn-title" type="text" placeholder="标题（如：12月3日双端架构重构复盘）" />
          <input id="jrn-tags" type="text" placeholder="标签，逗号分隔（如 dev,review）" />
          ${refChips ? `<div class="quick-refs">${refChips}</div>` : ''}
          <textarea id="jrn-body" rows="7" placeholder="记录今天的关键进展、思考或点击上方标签一键插入应用与截图引用…"></textarea>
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
        <div class="entry-list">${entriesHTML}</div>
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

  root.querySelectorAll('.ref-chip').forEach(chip => {
    chip.onclick = () => {
      const ta = document.getElementById('jrn-body');
      if (!ta) return;
      const ins = chip.dataset.insert || '';
      ta.value = ta.value ? `${ta.value}\n${ins} ` : `${ins} `;
      ta.focus();
    };
  });

  const saveBtn = document.getElementById('btn-save-journal');
  if (saveBtn) {
    saveBtn.onclick = async () => {
      const title = document.getElementById('jrn-title').value.trim();
      const body_md = document.getElementById('jrn-body').value.trim();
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
