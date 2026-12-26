import { state, emit } from '../store.js';
import { dayDial } from '../viz/instruments.js';

const byId = id => document.getElementById(id);
let required = false;
let clock;

export function openTokenGate(reason = '') {
  const gate = byId('token-gate');
  if (!state.gateOpen) {
    byId('gate-token').value = '';
    byId('gate-token').type = 'password';
    byId('gate-toggle').textContent = '显示';
    byId('gate-toggle').setAttribute('aria-pressed', 'false');
    const tick = () => { byId('gate-clock').innerHTML = dayDial(); };
    tick();
    clock = setInterval(tick, 30000);
  }
  required = !state.token || !!reason;
  state.gateOpen = true;
  byId('gate-title').textContent = state.token ? '更新访问令牌' : '连接日常记录';
  byId('gate-reason').textContent = reason || '输入 Keeper 服务的访问令牌，令牌将保存在此浏览器中。';
  byId('gate-reason').classList.toggle('st-crit', !!reason);
  byId('gate-clear').hidden = !state.token;
  byId('gate-cancel').hidden = required;
  byId('app').inert = true;
  gate.dataset.open = 'true';
  gate.setAttribute('aria-hidden','false');
  byId('gate-token').focus();
}

export function closeTokenGate() {
  clearInterval(clock);
  state.gateOpen = false;
  byId('app').inert = false;
  byId('gate-token').value = '';
  byId('token-gate').dataset.open = 'false';
  byId('token-gate').setAttribute('aria-hidden','true');
}

export function initTokenGate(onAuthenticated) {
  const input = byId('gate-token');
  const toggle = byId('gate-toggle');
  toggle.onclick = () => {
    const show = input.type === 'password';
    input.type = show ? 'text' : 'password';
    toggle.textContent = show ? '隐藏' : '显示';
    toggle.setAttribute('aria-pressed', String(show));
  };
  byId('gate-save').onclick = () => {
    const token = input.value.trim();
    if (!token) {
      byId('gate-reason').textContent = '请先填写访问令牌。';
      input.focus();
      return;
    }
    state.token = token;
    localStorage.setItem('keeper_token', token);
    closeTokenGate();
    emit('token-updated', token);
    onAuthenticated();
  };
  input.onkeydown = e => {
    if (e.key === 'Enter') byId('gate-save').click();
    if (e.key === 'Escape' && !required) closeTokenGate();
  };
  byId('gate-clear').onclick = () => {
    localStorage.removeItem('keeper_token');
    location.reload();
  };
  byId('gate-cancel').onclick = () => { if (!required) closeTokenGate(); };
}
