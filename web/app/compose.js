'use strict';

// ---------- reply compose ----------

const MAX_QUOTE_CHARS = 20000;
const MAX_ATTACH_BYTES = 25 * 1024 * 1024;

function readFileBase64(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const res = String(reader.result || '');
      const idx = res.indexOf(',');
      resolve(idx >= 0 ? res.slice(idx + 1) : '');
    };
    reader.onerror = () => reject(reader.error || new Error('read failed'));
    reader.readAsDataURL(file);
  });
}

// Base64-encode the picked files for the send/draft payload; null means a
// file failed and the toast is already shown.
async function encodeAttachments(files) {
  const encoded = [];
  for (const file of files) {
    let content;
    try {
      content = await readFileBase64(file);
    } catch {
      toast(t('compose.attachReadFailed', { name: file.name }), 'error');
      return null;
    }
    const item = { filename: file.name, content };
    if (file.type) item.contentType = file.type;
    encoded.push(item);
  }
  return encoded;
}

function parseAddressList(raw) {
  const out = [];
  const pushSegment = (seg) => {
    const addr = trimInput(seg);
    if (!addr) return;
    if (!/[<>"]/.test(addr)) {
      const parts = addr.split(/\s+/).filter(Boolean);
      if (parts.length > 1 && parts.every((p) => p.includes('@'))) {
        out.push(...parts);
        return;
      }
    }
    out.push(addr);
  };
  let cur = '';
  let inQuote = false;
  for (const ch of String(raw ?? '')) {
    if (ch === '"') inQuote = !inQuote;
    if (!inQuote && (ch === ',' || ch === '，' || ch === ';' || ch === '；')) {
      pushSegment(cur);
      cur = '';
    } else {
      cur += ch;
    }
  }
  pushSegment(cur);
  return out;
}

function uniqueAddresses(list, exclude = new Set()) {
  const out = [];
  const seen = new Set(exclude);
  for (const item of list || []) {
    const addr = trimInput(typeof item === 'string' ? item : item?.address);
    if (!addr) continue;
    const key = addr.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(addr);
  }
  return out;
}

// attachAutocomplete suggests recipients from the local mail history for the
// token after the last address separator (comma, semicolon or whitespace).
function attachAutocomplete(input) {
  if (!input || input.dataset.acBound) return;
  input.dataset.acBound = '1';
  const parent = input.parentElement;
  if (!parent) return;
  if (getComputedStyle(parent).position === 'static') parent.style.position = 'relative';
  const menu = document.createElement('div');
  menu.className = 'ac-menu';
  menu.hidden = true;
  parent.appendChild(menu);
  let items = [];
  let active = -1;
  let seq = 0;
  let timer = 0;

  const closeMenu = () => {
    menu.hidden = true;
    menu.innerHTML = '';
    items = [];
    active = -1;
  };

  const tokenStart = () => {
    const raw = input.value;
    let inQuote = false;
    let start = 0;
    for (let i = 0; i < raw.length; i++) {
      const ch = raw[i];
      if (ch === '"') inQuote = !inQuote;
      if (!inQuote && (ch === ',' || ch === '，' || ch === ';' || ch === '；' || /\s/.test(ch))) start = i + 1;
    }
    return start;
  };

  const renderMenu = () => {
    if (!items.length) {
      closeMenu();
      return;
    }
    menu.innerHTML = items.map((c, i) => `
      <button type="button" class="ac-item${i === active ? ' active' : ''}" data-idx="${i}">
        <span class="ac-name">${esc(c.name || c.address)}</span>
        ${c.name ? `<span class="ac-addr">${esc(c.address)}</span>` : ''}
      </button>`).join('');
    menu.hidden = false;
  };

  const choose = (contact) => {
    if (!contact) return;
    const start = tokenStart();
    const name = String(contact.name || '');
    const quoted = /[,;，；"]/.test(name) ? `"${name.replace(/"/g, '')}"` : name;
    const display = quoted ? `${quoted} <${contact.address}>` : contact.address;
    input.value = input.value.slice(0, start) + display + ', ';
    closeMenu();
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
  };

  input.addEventListener('input', () => {
    clearTimeout(timer);
    const q = input.value.slice(tokenStart()).trim();
    if (!q) {
      closeMenu();
      return;
    }
    timer = setTimeout(async () => {
      const mine = ++seq;
      try {
        const res = await api(`/api/contacts?q=${encodeURIComponent(q)}&limit=8`);
        if (mine !== seq) return;
        items = Array.isArray(res) ? res : [];
        active = items.length ? 0 : -1;
        renderMenu();
      } catch {
        closeMenu();
      }
    }, 150);
  });

  input.addEventListener('keydown', (ev) => {
    if (menu.hidden || !items.length) return;
    if (ev.key === 'ArrowDown') {
      ev.preventDefault();
      active = (active + 1) % items.length;
      renderMenu();
    } else if (ev.key === 'ArrowUp') {
      ev.preventDefault();
      active = (active - 1 + items.length) % items.length;
      renderMenu();
    } else if ((ev.key === 'Enter' || ev.key === 'Tab') && !ev.ctrlKey && !ev.metaKey) {
      ev.preventDefault();
      choose(items[active]);
    } else if (ev.key === 'Escape') {
      ev.preventDefault();
      ev.stopPropagation();
      closeMenu();
    }
  });

  input.addEventListener('blur', () => setTimeout(closeMenu, 120));
  menu.addEventListener('mousedown', (ev) => ev.preventDefault());
  menu.addEventListener('click', (ev) => {
    const btn = ev.target.closest('.ac-item');
    if (btn) choose(items[Number(btn.dataset.idx)]);
  });
}

function computeReplyRecipients(msg, { all = false } = {}) {
  if (!all) {
    const primary = trimInput(msg.replyTo?.[0]?.address || msg.from?.[0]?.address);
    return { to: primary ? [primary] : [], cc: [] };
  }
  const acct = state.accounts.find((a) => a.id === msg.accountId);
  const self = trimInput(acct?.email).toLowerCase();
  const selfSet = self ? new Set([self]) : new Set();

  let to = uniqueAddresses(msg.replyTo);
  if (to.length === 0) to = uniqueAddresses(msg.from, selfSet);
  if (to.length === 0) to = uniqueAddresses(msg.to, selfSet);
  if (to.length === 0) to = uniqueAddresses(msg.from);

  const ccExclude = new Set(selfSet);
  for (const addr of to) ccExclude.add(addr.toLowerCase());
  const cc = uniqueAddresses([...(msg.to || []), ...(msg.cc || [])], ccExclude);
  return { to, cc };
}

function canReplyAll(msg) {
  const { to, cc } = computeReplyRecipients(msg, { all: true });
  return cc.length > 0 || to.length > 1;
}

function replySubject(subject) {
  const s = (subject || '').trim();
  if (!s) return 'Re: ';
  return /^re:\s*/i.test(s) ? s : 'Re: ' + s;
}

// ---------- rich-text compose editor ----------

// Tags that are dropped along with their content: scripts and stylesheets
// would leak into the page, and inactive form/embed elements carry no mail body.
const SANITIZE_DROP = new Set(['SCRIPT', 'STYLE', 'HEAD', 'TITLE', 'META', 'LINK', 'BASE', 'IFRAME', 'OBJECT', 'EMBED', 'FORM', 'INPUT', 'TEXTAREA', 'SELECT', 'BUTTON', 'VIDEO', 'AUDIO', 'SOURCE', 'SVG', 'MATH', 'TEMPLATE', 'NOSCRIPT', 'CANVAS']);

// Layout tags survive so a forwarded newsletter keeps its pictures and grid;
// everything else is unwrapped to its children.
const SANITIZE_TAGS = new Set(['P', 'BR', 'DIV', 'B', 'STRONG', 'I', 'EM', 'U', 'S', 'STRIKE', 'A', 'UL', 'OL', 'LI', 'BLOCKQUOTE', 'H1', 'H2', 'H3', 'IMG', 'TABLE', 'THEAD', 'TBODY', 'TFOOT', 'TR', 'TD', 'TH', 'CAPTION', 'COLGROUP', 'COL', 'SPAN', 'FONT', 'CENTER', 'HR', 'PRE', 'CODE', 'SMALL', 'SUP', 'SUB', 'DL', 'DT', 'DD', 'FIGURE', 'FIGCAPTION', 'ADDRESS']);

const SANITIZE_ATTRS = {
  A: new Set(['href', 'title']),
  IMG: new Set(['src', 'alt', 'width', 'height', 'title']),
  TABLE: new Set(['width', 'border', 'cellpadding', 'cellspacing', 'align', 'bgcolor']),
  TD: new Set(['width', 'height', 'colspan', 'rowspan', 'align', 'valign', 'bgcolor']),
  TH: new Set(['width', 'height', 'colspan', 'rowspan', 'align', 'valign', 'bgcolor']),
  TR: new Set(['height', 'align', 'valign', 'bgcolor']),
  COL: new Set(['width', 'span']),
  COLGROUP: new Set(['width', 'span']),
  FONT: new Set(['color', 'face', 'size']),
};
const SANITIZE_NO_ATTRS = new Set();

function textToHtml(text) {
  return esc(String(text ?? '')).replace(/\r\n?/g, '\n').replace(/\n/g, '<br>');
}

// External HTML (drafts, forwarded mail, pasted markup) is reduced to a small
// whitelist so nothing executable or page-breaking reaches the send path.
function sanitizeHtml(html) {
  const doc = new DOMParser().parseFromString(String(html ?? ''), 'text/html');
  const cleanStyle = (value) => value
    .replace(/position\s*:[^;]*;?/gi, '')
    .replace(/(?:behavior|expression)\s*:[^;]*;?/gi, '')
    .trim();
  const walk = (node) => {
    for (const child of [...node.childNodes]) {
      if (child.nodeType === Node.TEXT_NODE) continue;
      if (child.nodeType !== Node.ELEMENT_NODE) {
        child.remove();
        continue;
      }
      if (SANITIZE_DROP.has(child.tagName)) {
        child.remove();
        continue;
      }
      walk(child);
      if (!SANITIZE_TAGS.has(child.tagName)) {
        child.replaceWith(...child.childNodes);
        continue;
      }
      if (child.tagName === 'IMG') {
        let src = (child.getAttribute('src') || '').trim();
        if (src.startsWith('//')) src = 'https:' + src;
        // cid: pictures live in the original message's MIME parts and cannot
        // follow the HTML, so the alt text is the most we can keep.
        if (!/^(https?:|data:image\/)/i.test(src)) {
          child.replaceWith(child.getAttribute('alt') || '');
          continue;
        }
        child.setAttribute('src', src);
      }
      const allowed = SANITIZE_ATTRS[child.tagName] || SANITIZE_NO_ATTRS;
      for (const attr of [...child.attributes]) {
        const name = attr.name.toLowerCase();
        if (name === 'style') {
          const style = cleanStyle(attr.value);
          if (style) child.setAttribute('style', style);
          else child.removeAttribute('style');
          continue;
        }
        const keep =
          allowed.has(name) ||
          (child.tagName === 'DIV' && name === 'class' && attr.value === 'compose-sig') ||
          (child.tagName === 'DIV' && name === 'contenteditable' && attr.value === 'false') ||
          (child.tagName === 'BLOCKQUOTE' && name === 'class' && attr.value === 'compose-quote');
        if (!keep) child.removeAttribute(attr.name);
      }
      if (child.tagName === 'A') {
        const href = (child.getAttribute('href') || '').trim();
        if (!/^(https?:|mailto:)/i.test(href)) child.removeAttribute('href');
      }
    }
  };
  walk(doc.body);
  return doc.body.innerHTML;
}

const COMPOSE_MOD = /Mac|iPad|iPhone/.test(navigator.platform || '') ? '⌘' : 'Ctrl';

// Compose keyboard shortcuts: the modifier+Enter / modifier+S chords trigger
// the same submit and click paths as the footer buttons, so field validation
// and busy-state guards keep working unchanged.
function bindComposeShortcuts(modal, { formId, sendId, saveDraftId }) {
  modal.addEventListener('keydown', (ev) => {
    if (!(ev.ctrlKey || ev.metaKey) || ev.altKey || ev.shiftKey) return;
    if (ev.key === 'Enter') {
      ev.preventDefault();
      if (!$(sendId).disabled) $(formId).requestSubmit();
    } else if (ev.key === 's' || ev.key === 'S') {
      ev.preventDefault();
      if (!$(saveDraftId).disabled) $(saveDraftId).click();
    }
  });
}

function composeEditorMarkup(id, placeholder) {
  const btn = (cmd, label, title, cls) =>
    `<button type="button" class="tb-btn" data-cmd="${cmd}" title="${esc(title)}" aria-label="${esc(title)}"><span class="${cls}">${esc(label)}</span></button>`;
  const ibtn = (cmd, name, title, arg = '') =>
    `<button type="button" class="tb-btn" data-cmd="${cmd}"${arg ? ` data-arg="${arg}"` : ''} title="${esc(title)}" aria-label="${esc(title)}">${icon(name, 15)}</button>`;
  const block = (arg, name, title) => ibtn('formatBlock', name, title, arg);
  const sep = '<span class="tb-sep" aria-hidden="true"></span>';
  return `
    <div class="compose-field">
      <div class="compose-toolbar" role="toolbar">
        ${block('H1', 'heading1', t('compose.heading1'))}
        ${block('H2', 'heading2', t('compose.heading2'))}
        ${block('H3', 'heading3', t('compose.heading3'))}
        ${sep}
        ${btn('bold', 'B', t('compose.bold'), 'tb-bold')}
        ${btn('italic', 'I', t('compose.italic'), 'tb-italic')}
        ${btn('underline', 'U', t('compose.underline'), 'tb-underline')}
        ${ibtn('strikeThrough', 'strikethrough', t('compose.strikethrough'))}
        ${sep}
        ${btn('insertUnorderedList', '•', t('compose.bulletList'), 'tb-list')}
        ${btn('insertOrderedList', '1.', t('compose.numberedList'), 'tb-list')}
        ${ibtn('indent', 'indentIncrease', t('compose.indent'))}
        ${ibtn('outdent', 'indentDecrease', t('compose.outdent'))}
        ${sep}
        ${ibtn('justifyLeft', 'alignLeft', t('compose.alignLeft'))}
        ${ibtn('justifyCenter', 'alignCenter', t('compose.alignCenter'))}
        ${ibtn('justifyRight', 'alignRight', t('compose.alignRight'))}
        ${sep}
        ${block('BLOCKQUOTE', 'quote', t('compose.quote'))}
        ${block('PRE', 'code', t('compose.codeBlock'))}
        ${ibtn('insertHorizontalRule', 'minus', t('compose.horizontalRule'))}
        ${ibtn('superscript', 'superscript', t('compose.superscript'))}
        ${ibtn('subscript', 'subscript', t('compose.subscript'))}
        ${sep}
        ${ibtn('createLink', 'link2', t('compose.link'))}
        ${ibtn('removeFormat', 'eraser', t('compose.clearFormat'))}
        <button type="button" class="tb-btn tb-maximize" data-compose-maximize title="${esc(t('compose.maximize'))}" aria-label="${esc(t('compose.maximize'))}">${icon('maximize', 15)}</button>
      </div>
      <div class="compose-editor" id="${id}" contenteditable="true" role="textbox" aria-multiline="true" spellcheck="true" data-placeholder="${esc(placeholder)}"></div>
    </div>`;
}

const COMPOSE_BLOCK_TAGS = new Set(['P', 'DIV', 'H1', 'H2', 'H3', 'BLOCKQUOTE', 'PRE', 'LI']);

function composeSelectionNode(el) {
  const sel = window.getSelection();
  if (!sel || !sel.rangeCount) return null;
  let node = sel.getRangeAt(0).startContainer;
  if (node && node.nodeType === Node.TEXT_NODE) node = node.parentNode;
  return node && el.contains(node) ? node : null;
}

// formatBlock does not toggle: applying the same tag twice nests instead of
// reverting, so the block under the caret decides whether a press sets or
// clears the format.
function composeBlockTag(el) {
  for (let n = composeSelectionNode(el); n && n !== el; n = n.parentNode) {
    if (COMPOSE_BLOCK_TAGS.has(n.tagName)) return n.tagName;
  }
  return '';
}

function composeInsideTag(el, tag) {
  for (let n = composeSelectionNode(el); n && n !== el; n = n.parentNode) {
    if (n.tagName === tag) return true;
  }
  return false;
}

function setupComposeEditor(el) {
  if (el.dataset.rtReady) return;
  el.dataset.rtReady = '1';
  try {
    document.execCommand('styleWithCSS', false, false);
  } catch {
    // Older engines ignore the command; they already emit tag-based markup.
  }
  el.addEventListener('paste', (ev) => {
    ev.preventDefault();
    const text = ev.clipboardData?.getData('text/plain') || '';
    if (text) document.execCommand('insertText', false, text);
  });
  const bar = el.closest('.compose-field')?.querySelector('.compose-toolbar');
  if (!bar) return;
  // Keep the editor selection alive while a toolbar button is pressed.
  bar.addEventListener('mousedown', (ev) => ev.preventDefault());
  bar.addEventListener('click', (ev) => {
    const maxBtn = ev.target.closest('[data-compose-maximize]');
    if (maxBtn) {
      const modal = el.closest('.modal');
      if (!modal) return;
      const on = modal.classList.toggle('maximized');
      maxBtn.innerHTML = icon(on ? 'minimize' : 'maximize', 15);
      const label = t(on ? 'compose.restore' : 'compose.maximize');
      maxBtn.title = label;
      maxBtn.setAttribute('aria-label', label);
      return;
    }
    const btn = ev.target.closest('[data-cmd]');
    if (!btn) return;
    const cmd = btn.dataset.cmd;
    el.focus();
    if (cmd === 'createLink') {
      let url = (window.prompt(t('compose.linkPrompt'), 'https://') || '').trim();
      if (!url || url === 'https://') return;
      if (!/^(https?:|mailto:)/i.test(url)) url = 'https://' + url;
      document.execCommand('createLink', false, url);
      return;
    }
    if (cmd === 'formatBlock') {
      const arg = btn.dataset.arg;
      const current = composeBlockTag(el);
      const nested = arg === 'BLOCKQUOTE' && composeInsideTag(el, 'BLOCKQUOTE');
      if (nested) document.execCommand('outdent', false, null);
      else document.execCommand('formatBlock', false, current === arg ? 'P' : arg);
      return;
    }
    // undefined, not null: Chromium turns a null argument into an id attribute
    // on the inserted <hr>.
    document.execCommand(cmd, false, btn.dataset.arg || undefined);
  });
}

function editorText(el) {
  return (el.innerText || '').replace(/\u00a0/g, ' ').replace(/\n+$/, '');
}

function collectEditorBody(el) {
  const text = editorText(el);
  if (!text.trim()) return {};
  return { text, html: el.innerHTML };
}

function sigMarkupForAccount(accountId) {
  const acc = state.accounts.find((a) => a.id === accountId);
  const sig = (acc?.signature || '').trim();
  return sig ? `<div class="compose-sig" contenteditable="false">${textToHtml(sig)}</div>` : '';
}

// A signature-only editor has no editable line for the caret, so the browser
// refuses to place one; this empty block keeps typing above the signature.
const EMPTY_EDITABLE_LINE = '<div><br></div>';

function focusEditorStart(el) {
  el.focus();
  const range = document.createRange();
  range.selectNodeContents(el);
  range.collapse(true);
  const sel = window.getSelection();
  sel.removeAllRanges();
  sel.addRange(range);
  el.scrollTop = 0;
}

function buildReplyQuoteHtml(msg) {
  let raw = (msg.bodyText || '').replace(/\r\n?/g, '\n');
  if (!raw.trim()) return '';
  if (raw.length > MAX_QUOTE_CHARS) {
    raw = raw.slice(0, MAX_QUOTE_CHARS) + '\n' + t('compose.quoteTruncated');
  }
  const from = msg.from?.[0];
  const fromLabel = from ? (from.name ? `${from.name} <${from.address}>` : from.address) : '';
  const marker = t('compose.quoteMarker', { date: fmtFull(msg.date), from: fromLabel });
  return `<blockquote class="compose-quote">${textToHtml(marker)}<br>${textToHtml(raw)}</blockquote>`;
}

function openReplyCompose(msg, { all = false } = {}) {
  const { to, cc } = computeReplyRecipients(msg, { all });
  const subject = replySubject(msg.subject);
  const quoteHtml = buildReplyQuoteHtml(msg);
  const attachments = [];
  const title = all ? t('compose.titleAll') : t('compose.title');
  const root = $('modal-root');
  root.innerHTML = `
    <div class="modal-overlay">
      <div class="modal wide" role="dialog" aria-modal="true" aria-labelledby="reply-title">
        <div class="modal-head">
          <h2 id="reply-title">${esc(title)}</h2>
          <button type="button" class="icon-btn" id="reply-close" title="${esc(t('common.cancel'))}" aria-label="${esc(t('common.cancel'))}">${icon('x', 16)}</button>
        </div>
        <form id="reply-form" novalidate>
          <div class="modal-body form">
            <label><span>${esc(t('compose.to'))}</span>
              <input id="reply-to" type="text" value="${esc(to.join(', '))}" autocomplete="off" spellcheck="false">
            </label>
            <div class="field-group">
              <div class="field-head">
                <label for="reply-cc">${esc(t('compose.cc'))}</label>
                <button type="button" class="field-add-btn" id="reply-cc-add" title="${esc(t('compose.addCc'))}" aria-label="${esc(t('compose.addCc'))}">${icon('plus', 13)}<span>${esc(t('compose.addCc'))}</span></button>
              </div>
              <div id="reply-cc-list" class="cc-input-list">
                <input id="reply-cc" class="reply-cc-input" type="text" value="${esc(cc.join(', '))}" placeholder="${esc(t('compose.ccPlaceholder'))}" autocomplete="off" spellcheck="false">
              </div>
            </div>
            <label><span>${esc(t('compose.subject'))}</span>
              <input id="reply-subject" type="text" value="${esc(subject)}">
            </label>
            <div class="field-group compose-body-group">
              <label for="reply-text">${esc(t('compose.body'))}</label>
              ${composeEditorMarkup('reply-text', t('newMail.bodyPlaceholder'))}
            </div>
            <div id="reply-attachments" class="compose-atts" hidden></div>
          </div>
          <div class="modal-foot">
            <input type="file" id="reply-files" multiple hidden>
            <button type="button" class="text-btn compose-attach-btn" id="reply-attach" title="${esc(t('compose.attach'))}" aria-label="${esc(t('compose.attach'))}">${icon('paperclip', 15)}<span>${esc(t('compose.attach'))}</span></button>
            <button type="button" class="text-btn" id="reply-save-draft" title="${COMPOSE_MOD}+S">${esc(t('compose.saveDraft'))}</button>
            <button type="button" class="text-btn" id="reply-cancel">${esc(t('common.cancel'))}</button>
            <button type="submit" class="primary-btn" id="reply-send" title="${COMPOSE_MOD}+Enter">${esc(t('compose.send'))}</button>
          </div>
        </form>
      </div>
    </div>`;
  const editor = $('reply-text');
  const sigMarkup = sigMarkupForAccount(msg.accountId);
  editor.innerHTML = (sigMarkup && !quoteHtml ? EMPTY_EDITABLE_LINE : '') + sigMarkup + quoteHtml;
  root.hidden = false;
  for (const id of ['reply-to', 'reply-cc']) attachAutocomplete($(id));
  setupComposeEditor(editor);
  focusEditorStart(editor);

  const attBox = $('reply-attachments');
  const fileInput = $('reply-files');
  const attachBtn = $('reply-attach');
  const ccListBox = $('reply-cc-list');
  const ccAddBtn = $('reply-cc-add');
  const modal = root.querySelector('.modal');

  ccAddBtn.addEventListener('click', () => {
    if ($('reply-send')?.disabled) return;
    const row = document.createElement('div');
    row.className = 'cc-extra-row';
    row.innerHTML = `
      <input class="reply-cc-input" type="text" placeholder="${esc(t('compose.ccExtraPlaceholder'))}" autocomplete="off" spellcheck="false">
      <button type="button" class="icon-btn cc-remove-btn" title="${esc(t('compose.removeCc'))}" aria-label="${esc(t('compose.removeCc'))}">${icon('x', 14)}</button>`;
    ccListBox.appendChild(row);
    attachAutocomplete(row.querySelector('input'));
    row.querySelector('input')?.focus();
  });
  ccListBox.addEventListener('click', (ev) => {
    const btn = ev.target.closest('.cc-remove-btn');
    if (!btn || btn.disabled) return;
    btn.closest('.cc-extra-row')?.remove();
  });
  bindComposeShortcuts(modal, { formId: 'reply-form', sendId: 'reply-send', saveDraftId: 'reply-save-draft' });

  function renderAttachments() {
    if (!attachments.length) {
      attBox.hidden = true;
      attBox.innerHTML = '';
      return;
    }
    const total = attachments.reduce((sum, f) => sum + f.size, 0);
    attBox.hidden = false;
    attBox.innerHTML = `
      <div class="compose-att-summary">${esc(t('compose.attachSummary', { n: attachments.length, size: fmtSize(total), limit: fmtSize(MAX_ATTACH_BYTES) }))}</div>
      <div class="att-list">
        ${attachments.map((f, i) => `
          <span class="compose-att" title="${esc(f.name)}">
            ${icon('file', 14)}
            <span class="att-name">${esc(f.name)}</span>
            <span class="att-size">${fmtSize(f.size)}</span>
            <button type="button" class="compose-att-remove" data-att-idx="${i}" title="${esc(t('compose.removeAttach'))}" aria-label="${esc(t('compose.removeAttach'))}">${icon('x', 13)}</button>
          </span>`).join('')}
      </div>`;
  }

  function addFiles(fileList) {
    if ($('reply-send')?.disabled) return;
    let total = attachments.reduce((sum, f) => sum + f.size, 0);
    let overflow = false;
    for (const file of Array.from(fileList || [])) {
      if (total + file.size > MAX_ATTACH_BYTES) {
        overflow = true;
        continue;
      }
      attachments.push(file);
      total += file.size;
    }
    if (overflow) toast(t('compose.attachTooLarge', { limit: fmtSize(MAX_ATTACH_BYTES) }), 'error');
    renderAttachments();
  }

  attachBtn.addEventListener('click', () => fileInput.click());
  fileInput.addEventListener('change', () => {
    addFiles(fileInput.files);
    fileInput.value = '';
  });
  attBox.addEventListener('click', (ev) => {
    const btn = ev.target.closest('.compose-att-remove');
    if (!btn || btn.disabled) return;
    attachments.splice(Number(btn.dataset.attIdx), 1);
    renderAttachments();
  });

  let dragDepth = 0;
  modal.addEventListener('dragenter', (ev) => {
    if ($('reply-send')?.disabled || !ev.dataTransfer?.types?.includes('Files')) return;
    ev.preventDefault();
    dragDepth++;
    modal.classList.add('dragging');
  });
  modal.addEventListener('dragover', (ev) => {
    if ($('reply-send')?.disabled || !ev.dataTransfer?.types?.includes('Files')) return;
    ev.preventDefault();
    ev.dataTransfer.dropEffect = 'copy';
  });
  modal.addEventListener('dragleave', () => {
    if (dragDepth > 0 && --dragDepth === 0) modal.classList.remove('dragging');
  });
  modal.addEventListener('drop', (ev) => {
    ev.preventDefault();
    dragDepth = 0;
    modal.classList.remove('dragging');
    if (ev.dataTransfer?.files?.length) addFiles(ev.dataTransfer.files);
  });

  const overlay = root.querySelector('.modal-overlay');
  overlay.addEventListener('click', (ev) => {
    if (ev.target === overlay) closeReplyCompose();
  });
  $('reply-close').addEventListener('click', closeReplyCompose);
  $('reply-cancel').addEventListener('click', closeReplyCompose);

  const sendBtn = $('reply-send');
  const cancelBtn = $('reply-cancel');
  const saveDraftBtn = $('reply-save-draft');

  function setBusy(busy, action = 'send') {
    sendBtn.disabled = busy;
    cancelBtn.disabled = busy;
    attachBtn.disabled = busy;
    saveDraftBtn.disabled = busy;
    ccAddBtn.disabled = busy;
    document.querySelectorAll('#reply-cc-list .cc-remove-btn').forEach((b) => { b.disabled = busy; });
    document.querySelectorAll('#reply-attachments .compose-att-remove').forEach((b) => { b.disabled = busy; });
    sendBtn.textContent = busy && action !== 'draft' ? t('compose.sending') : t('compose.send');
    saveDraftBtn.textContent = busy && action === 'draft' ? t('compose.savingDraft') : t('compose.saveDraft');
  }

  saveDraftBtn.addEventListener('click', () => {
    if (sendBtn.disabled) return;
    saveDraft(msg.accountId, async () => {
      const collected = await collectReplyPayload(msg, attachments);
      return collected ? collected.payload : null;
    }, { setBusy });
  });
  $('reply-form').addEventListener('submit', (ev) => submitReply(msg, attachments, ev, setBusy));
}

function closeModal() {
  const root = $('modal-root');
  root.hidden = true;
  root.innerHTML = '';
}

function progressModal(title, total, textKey) {
  const root = $('modal-root');
  root.innerHTML = `
    <div class="modal-overlay">
      <div class="modal confirm progress-modal" role="alertdialog" aria-modal="true" aria-labelledby="progress-title">
        <div class="modal-head"><h2 id="progress-title">${esc(title)}</h2></div>
        <div class="modal-body">
          <p class="confirm-text" id="progress-text"></p>
          <div class="progress-track"><div class="progress-fill" id="progress-fill"></div></div>
        </div>
      </div>
    </div>`;
  root.hidden = false;
  const text = $('progress-text');
  const fill = $('progress-fill');
  const set = (done) => {
    text.textContent = t(textKey, { done, total });
    fill.style.width = (total ? Math.round((done / total) * 100) : 0) + '%';
  };
  set(0);
  return { set, close: closeModal };
}

function closeReplyCompose() {
  closeModal();
}

async function collectReplyPayload(msg, attachments) {
  const toList = parseAddressList($('reply-to').value);
  $('reply-to').value = toList.join(', ');
  const ccRaw = [];
  for (const input of document.querySelectorAll('#reply-cc-list .reply-cc-input')) {
    const parsed = parseAddressList(input.value);
    input.value = parsed.join(', ');
    ccRaw.push(...parsed);
  }
  const ccList = uniqueAddresses(ccRaw);
  const subject = trimInput($('reply-subject').value);
  $('reply-subject').value = subject;
  const body = collectEditorBody($('reply-text'));
  const payload = { to: toList, subject, text: body.text || '' };
  if (body.html) payload.html = body.html;
  if (ccList.length) payload.cc = ccList;
  if (msg.messageId) payload.inReplyTo = msg.messageId;
  if (attachments.length) {
    const encoded = await encodeAttachments(attachments);
    if (!encoded) return null;
    if (encoded.length) payload.attachments = encoded;
  }
  return { payload, toList };
}

async function submitReply(msg, attachments, ev, setBusy) {
  ev.preventDefault();
  if ($('reply-send').disabled) return;
  setBusy(true, 'send');
  const collected = await collectReplyPayload(msg, attachments);
  if (!collected) {
    setBusy(false);
    return;
  }
  if (!collected.toList.length) {
    setBusy(false);
    toast(t('compose.noRecipient'), 'error');
    $('reply-to').focus();
    return;
  }
  try {
    await api(`/api/accounts/${msg.accountId}/send`, { method: 'POST', body: collected.payload });
    toast(t('compose.sent'), 'success');
    closeReplyCompose();
    syncSentCopy(msg.accountId);
  } catch (err) {
    toast(t('compose.sendFailed', { error: err.message }), 'error');
    setBusy(false);
  }
}

async function syncSentCopy(accountId) {
  const acc = state.accounts.find((a) => a.id === accountId);
  const mbs = state.mailboxes.get(accountId) || [];
  const sentMb = mbs.find((m) => acc?.sentMailbox && m.path === acc.sentMailbox)
    || mbs.find((m) => (m.attrs || []).some((a) => a.toLowerCase() === '\\sent'));
  const mailbox = sentMb?.path || acc?.sentMailbox;
  if (!mailbox) return;
  try {
    await api(`/api/accounts/${accountId}/sync`, { method: 'POST', body: { mailbox } });
    await refreshMailboxes(accountId, { silent: true });
    if (state.sel && state.sel.accountId === accountId && state.sel.mailbox.path === mailbox) {
      const mb = (state.mailboxes.get(accountId) || []).find((m) => m.id === state.sel.mailbox.id);
      if (mb) state.sel.mailbox = mb;
      await loadMessages();
    }
  } catch {
    // Sent sync is best-effort after delivery
  }
}

async function syncDrafts(accountId) {
  const mbs = state.mailboxes.get(accountId) || [];
  const draftsMb = mbs.find((m) => (m.attrs || []).some((a) => a.toLowerCase() === '\\drafts'));
  if (!draftsMb) return;
  try {
    await api(`/api/accounts/${accountId}/sync`, { method: 'POST', body: { mailbox: draftsMb.path } });
    await refreshMailboxes(accountId, { silent: true });
    if (state.sel && state.sel.accountId === accountId && state.sel.mailbox.path === draftsMb.path) {
      const mb = (state.mailboxes.get(accountId) || []).find((m) => m.id === state.sel.mailbox.id);
      if (mb) state.sel.mailbox = mb;
      await loadMessages();
    }
  } catch {
    // Draft sync is best-effort
  }
}

// Drop a replaced/sent draft from the cached UI without a server round-trip;
// the draft itself was already deleted remotely by the caller.
function forgetDraft(msg) {
  removeDeletedLocal(msg);
  if (state.openMsgId === msg.id) {
    state.openMsgId = null;
    state.openMsg = null;
    state.readerSeq++;
  }
  if (state.current && state.current.id === msg.id) {
    closeReader();
    document.body.classList.remove('reading');
  }
  renderSidebar();
  updateMailboxSub();
  renderMessages();
  if (state.currentGroup) renderGroupView();
  updateMoreButton();
}

// Persist the open compose modal as a draft. buildPayload runs after the form
// is locked and resolves the request body, or null when it already reported a
// failure (e.g. an unreadable attachment). A draftMsg being edited is deleted
// only after the new revision is stored, so a failure never loses content.
async function saveDraft(accountId, buildPayload, { draftMsg = null, setBusy } = {}) {
  setBusy(true, 'draft');
  try {
    const payload = await buildPayload();
    if (!payload) {
      setBusy(false);
      return;
    }
    await api(`/api/accounts/${accountId}/draft`, { method: 'POST', body: payload });
    if (draftMsg) {
      try {
        await api(`/api/messages/${draftMsg.id}?permanent=true`, { method: 'DELETE' });
        forgetDraft(draftMsg);
      } catch {
        // The new revision is stored; a leftover copy beats losing the draft
      }
    }
    toast(t('compose.draftSaved'), 'success');
    closeModal();
    syncDrafts(accountId);
  } catch (err) {
    toast(err.code === 'no_drafts' ? t('compose.noDrafts') : t('compose.draftFailed', { error: err.message }), 'error');
    setBusy(false);
  }
}

function openDraftCompose(msg) {
  openNewCompose({ draft: msg });
}

function formatAccountOption(acc) {
  return acc.name && acc.name !== acc.email ? `${acc.name} <${acc.email}>` : acc.email;
}

function fwdSubject(subject) {
  const s = (subject || '').trim();
  if (/^fwd?:/i.test(s)) return s;
  return `Fwd: ${s}`.trim();
}

// buildForwardBody returns the quoted-forward HTML block. The original HTML
// body is kept (sanitized) so pictures and layout survive the forward; only
// messages without an HTML part fall back to their plain text.
function buildForwardBody(msg) {
  const from = (msg.from && msg.from[0]) || {};
  const fromLabel = from.name && from.address ? `${from.name} <${from.address}>` : (from.address || from.name || '');
  const to = (msg.to || []).map((a) => a.name || a.address).filter(Boolean).join(', ');
  const lines = [
    t('compose.forwardHeader'),
    `${t('newMail.from')}: ${fromLabel}`,
    `${t('compose.forwardedDate')}: ${fmtFull(msg.date)}`,
    `${t('compose.subject')}: ${msg.subject || ''}`,
    `${t('compose.to')}: ${to}`,
  ];
  const quoted = msg.bodyHtml ? sanitizeHtml(msg.bodyHtml) : textToHtml(msg.bodyText || '');
  return `<blockquote class="compose-quote">${textToHtml(lines.join('\n'))}<br><br>${quoted}</blockquote>`;
}

function openForwardCompose(msg) {
  openNewCompose({ forward: msg });
}

// filenameFromDisposition mirrors the server's RFC 5987 filename format so
// the .eml keeps the sanitized subject name Go picked.
function filenameFromDisposition(header) {
  if (!header) return '';
  const star = /filename\*\s*=\s*utf-8''([^;]+)/i.exec(header);
  if (star) {
    try {
      return decodeURIComponent(star[1].trim().replace(/^"|"$/g, ''));
    } catch {
      return '';
    }
  }
  const plain = /filename\s*=\s*"([^"]+)"/i.exec(header) || /filename\s*=\s*([^;]+)/i.exec(header);
  return plain ? plain[1].trim() : '';
}

async function openForwardAsAttachment(msg) {
  let res;
  try {
    res = await fetch(`/api/messages/${msg.id}/raw`, { credentials: 'same-origin' });
  } catch (err) {
    toast(t('compose.rawFailed', { error: err.message || String(err) }), 'error');
    return;
  }
  if (!res.ok) {
    let detail = String(res.status);
    try {
      const body = await res.json();
      if (body && body.error) detail = body.error;
    } catch {}
    toast(t('compose.rawFailed', { error: detail }), 'error');
    return;
  }
  const blob = await res.blob();
  if (blob.size > MAX_ATTACH_BYTES) {
    toast(t('compose.attachTooLarge', { limit: fmtSize(MAX_ATTACH_BYTES) }), 'error');
    return;
  }
  const name = filenameFromDisposition(res.headers.get('Content-Disposition'))
    || `${(msg.subject || `message-${msg.id}`).replace(/[/\\:*?"<>|\s]+/g, '-').replace(/^-+|-+$/g, '') || `message-${msg.id}`}.eml`;
  const file = new File([blob], name, { type: 'message/rfc822' });
  openNewCompose({ forward: msg, files: [file], inlineForward: false });
}

