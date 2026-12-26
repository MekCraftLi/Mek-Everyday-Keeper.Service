import { esc } from '../util/format.js';

const signals = {
  pass:['✓','通过','v-live'], warn:['!','提醒','s-warn'], block:['×','阻止','s-crit'],
  fail:['×','失败','s-crit'],info:['·','提示','v-shadow'],
};

export function renderRuleChain(decision) {
  const rules = decision.rule_trace || [];
  if (!rules.length) return '<div class="empty-line">暂无判定</div>';
  return `<div class="signals">${rules.map((r,i)=>{
    const [shape,label,color] = signals[r.status] || signals.info;
    return `<button data-rule="${i}" aria-expanded="false" aria-label="${esc(r.name)}，${label}"
      title="${esc(r.name)} · ${label}" style="--signal:var(--${color})">
      <b>${shape}</b><span>${esc(r.id)}</span></button>`;
  }).join('')}</div><div id="rule-info" hidden></div>`;
}

export function wireRules(root,decision) {
  const nodes = root.querySelectorAll('[data-rule]');
  const info = root.querySelector('#rule-info');
  nodes.forEach(node=>node.onclick=()=>{
    const wasOpen = node.getAttribute('aria-expanded')==='true';
    nodes.forEach(btn=>btn.setAttribute('aria-expanded','false'));
    info.hidden = wasOpen;
    if (wasOpen) return;
    node.setAttribute('aria-expanded','true');
    const r = decision.rule_trace[+node.dataset.rule];
    info.innerHTML = `<strong>${esc(r.name)} · ${(signals[r.status] || signals.info)[1]}</strong>
      <p>实测　${esc(r.actual)}</p><p>阈值　${esc(r.threshold)}</p><p>${esc(r.detail)}</p>`;
  });
}
