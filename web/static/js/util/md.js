import { esc } from './format.js';

const SAFE_ASSET_ID = /^[A-Za-z0-9_-]{6,64}$/;

// Minimal safe Markdown renderer supporting headings, lists, blockquotes, code,
// bold/italic, safe links, hr, and keeper://asset + keeper://app inline embeds.
export function renderJournalMarkdown(md, resolveAppFn) {
  const lines = String(md || '').replace(/\r\n/g, '\n').split('\n');
  const out = [];
  let inCode = false;
  let codeBuf = [];
  let inList = false;

  const flushList = () => {
    if (inList) {
      out.push('</ul>');
      inList = false;
    }
  };

  const inline = raw => {
    let s = esc(raw);
    // Inline code first
    s = s.replace(/`([^`]+)`/g, (_, c) => `<code class="md-code">${c}</code>`);
    // keeper://asset or keeper://screenshot image syntax
    s = s.replace(
      /!\[([^\]]*)\]\(keeper:\/\/(?:asset|screenshot)\/([A-Za-z0-9_-]+)\)/g,
      (_, alt, id) => {
        if (!SAFE_ASSET_ID.test(id)) return esc(alt || id);
        const cap = alt || `快照 ${id.slice(-6)}`;
        return `<figure class="jrn-inline-fig"><img class="jrn-inline-img" data-asset-id="${id}" alt="${cap}" /><figcaption>${cap}</figcaption></figure>`;
      }
    );
    // Bare keeper://asset/<id>
    s = s.replace(
      /(^|[\s(])keeper:\/\/(?:asset|screenshot)\/([A-Za-z0-9_-]+)/g,
      (_, lead, id) => {
        if (!SAFE_ASSET_ID.test(id)) return `${lead}${id}`;
        return `${lead}<figure class="jrn-inline-fig"><img class="jrn-inline-img" data-asset-id="${id}" alt="快照 ${id.slice(-6)}" /><figcaption class="num">keeper://asset/${id.slice(-8)}</figcaption></figure>`;
      }
    );
    // keeper://app/<process> pill
    s = s.replace(
      /keeper:\/\/app\/([A-Za-z0-9._-]+)/g,
      (_, proc) => {
        const info = resolveAppFn ? resolveAppFn(proc) : { label: proc, iconUrl: '' };
        const ico = info.iconUrl ? `<img class="app-pill-ico" src="${info.iconUrl}" alt="" />` : '';
        return `<button type="button" class="app-ref-pill" data-app-proc="${esc(proc)}">${ico}<span>${esc(info.label || proc)}</span></button>`;
      }
    );
    // Standard safe http(s) links
    s = s.replace(
      /\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g,
      (_, text, href) => `<a href="${href}" target="_blank" rel="noopener noreferrer">${text}</a>`
    );
    // Bold & italic
    s = s.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
    s = s.replace(/\*([^*]+)\*/g, '<em>$1</em>');
    return s;
  };

  for (const line of lines) {
    if (line.trim().startsWith('```')) {
      if (inCode) {
        out.push(`<pre class="md-pre"><code>${esc(codeBuf.join('\n'))}</code></pre>`);
        codeBuf = [];
        inCode = false;
      } else {
        flushList();
        inCode = true;
      }
      continue;
    }
    if (inCode) {
      codeBuf.push(line);
      continue;
    }
    const trim = line.trim();
    if (!trim) {
      flushList();
      continue;
    }
    if (/^---+$/.test(trim)) {
      flushList();
      out.push('<hr class="md-hr" />');
      continue;
    }
    const hMatch = trim.match(/^(#{1,3})\s+(.+)$/);
    if (hMatch) {
      flushList();
      const lvl = hMatch[1].length + 2;
      out.push(`<h${lvl} class="md-h">${inline(hMatch[2])}</h${lvl}>`);
      continue;
    }
    if (trim.startsWith('> ')) {
      flushList();
      out.push(`<blockquote class="md-quote">${inline(trim.slice(2))}</blockquote>`);
      continue;
    }
    if (/^[-*]\s+/.test(trim)) {
      if (!inList) {
        out.push('<ul class="md-list">');
        inList = true;
      }
      out.push(`<li>${inline(trim.replace(/^[-*]\s+/, ''))}</li>`);
      continue;
    }
    flushList();
    out.push(`<p class="md-p">${inline(line)}</p>`);
  }
  flushList();
  if (inCode) {
    out.push(`<pre class="md-pre"><code>${esc(codeBuf.join('\n'))}</code></pre>`);
  }
  return out.join('\n');
}
