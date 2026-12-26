// Graphite Ledger · Command Palette (⌘K / Ctrl+K, M4 data-open & .palette-item)

import { state } from '../store.js';
import { toast } from './toast.js';
import { esc } from '../util/format.js';

let commandsProvider = () => [];
let selectedIdx = 0;
let filtered = [];

function setOpen(el, on) {
  if (!el) return;
  el.setAttribute('data-open', on ? 'true' : 'false');
  el.setAttribute('aria-hidden', on ? 'false' : 'true');
}

export function openPalette() {
  const modal = document.getElementById('cmd-palette');
  const input = document.getElementById('cmd-input');
  if (!modal || !input) return;
  state.paletteOpen = true;
  setOpen(modal, true);
  input.value = '';
  selectedIdx = 0;
  renderList('');
  setTimeout(() => input.focus(), 20);
}

export function closePalette() {
  state.paletteOpen = false;
  setOpen(document.getElementById('cmd-palette'), false);
}

async function execute(cmd) {
  closePalette();
  try {
    await cmd?.run?.();
  } catch (err) {
    toast(err.message, 'crit');
  }
}

function renderList(query) {
  const host = document.getElementById('cmd-list');
  const cnt = document.getElementById('palette-count');
  if (!host) return;
  const q = String(query || '').trim().toLowerCase();
  const all = commandsProvider();
  filtered = q
    ? all.filter(c => `${c.group} ${c.label} ${c.keywords || ''}`.toLowerCase().includes(q))
    : all;
  if (selectedIdx >= filtered.length) selectedIdx = Math.max(0, filtered.length - 1);
  if (cnt) cnt.textContent = `共 ${filtered.length} 条`;

  if (!filtered.length) {
    host.innerHTML = `<div class="empty-line num">无匹配命令</div>`;
    return;
  }

  let curGroup = '';
  const parts = [];
  filtered.forEach((cmd, idx) => {
    if (cmd.group !== curGroup) {
      curGroup = cmd.group;
      parts.push(`<div class="palette-group-label">${esc(curGroup)}</div>`);
    }
    parts.push(`
      <button type="button" class="palette-item" role="option" aria-selected="${idx === selectedIdx ? 'true' : 'false'}" data-pal-idx="${idx}">
        <span class="pi-num num">${esc(cmd.code || '·')}</span>
        <span class="pi-label">${esc(cmd.label)}</span>
        ${cmd.shortcut ? `<span class="pi-hint">${esc(cmd.shortcut)}</span>` : ''}
      </button>
    `);
  });
  host.innerHTML = parts.join('');
  host.querySelector('[aria-selected=true]')?.scrollIntoView({block:'nearest'});
  host.querySelectorAll('.palette-item').forEach(btn => {
    btn.onclick = () => {
      const cmd = filtered[Number(btn.dataset.palIdx)];
      execute(cmd);
    };
  });
}

export function initPalette(getCommands) {
  commandsProvider = getCommands;
  const modal = document.getElementById('cmd-palette');
  const input = document.getElementById('cmd-input');
  document.getElementById('btn-palette')?.addEventListener('click', openPalette);
  modal?.addEventListener('click', e => {
    if (e.target === modal) closePalette();
  });

  input?.addEventListener('input', () => {
    selectedIdx = 0;
    renderList(input.value);
  });
  input?.addEventListener('keydown', e => {
    if (e.key === 'Escape') {
      e.preventDefault();
      closePalette();
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      selectedIdx = Math.min(filtered.length - 1, selectedIdx + 1);
      renderList(input.value);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      selectedIdx = Math.max(0, selectedIdx - 1);
      renderList(input.value);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      const cmd = filtered[selectedIdx];
      execute(cmd);
    }
  });
}
