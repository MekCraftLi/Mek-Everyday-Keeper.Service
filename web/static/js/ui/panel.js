import { esc } from '../util/format.js';

export const icon = name => `<svg class="icon" aria-hidden="true"><use href="#i-${name}"/></svg>`;

export function panelHTML({
  title, span = 12, badge = '', actions = '', body = '', cls = '', iconName = '',
  collapsible = false, collapsed = true,
}) {
  const tag = collapsible ? 'details' : 'section';
  const head = collapsible ? 'summary' : 'header';
  return `<${tag} class="panel span-${span} ${collapsible ? 'l3-collapsible' : ''} ${cls}" ${collapsible && !collapsed ? 'open' : ''}>
    <${head} class="panel-head">
      <div class="panel-head-left">${iconName ? icon(iconName) : ''}<h2 class="panel-title">${esc(title)}</h2>${badge}</div>
      <div class="panel-actions">${actions}</div>${collapsible ? icon('right') : ''}
    </${head}>
    <div class="panel-body">${body}</div>
  </${tag}>`;
}

export function rawPanel(title, data) {
  return panelHTML({ title, collapsible: true,
    body: `<pre class="raw-pre">${esc(JSON.stringify(data, null, 2))}</pre>` });
}
