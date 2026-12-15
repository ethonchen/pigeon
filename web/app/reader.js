'use strict';

// ---------- reader ----------

function closeReader() {
  state.current = null;
  state.currentGroup = null;
  state.currentThread = null;
  state.threadMsgs = [];
  state.openMsgId = null;
  state.openMsg = null;
  $('reader-empty').hidden = false;
  const view = $('reader-view');
  view.hidden = true;
  view.innerHTML = '';
  delete view.dataset.groupView;
  delete view.dataset.groupKey;
}

function htmlFrame(html) {
  const dark = document.documentElement.dataset.theme === 'dark';
  const imgSrc = state.allowImages || state.autoLoadImages ? 'data: cid: https: http:' : 'data: cid:';
  const csp = `default-src 'none'; img-src ${imgSrc}; style-src 'unsafe-inline' data:; font-src data: https:`;
  // Light-on-white in the light theme. Dark mode keeps the frame transparent
  // so the pane colour shows through, then inverts it in CSS — the preview
  // background then matches the message list exactly.
  const bg = dark ? 'transparent' : '#fff';
  // The frame is sandboxed without allow-same-origin, so the parent's
  // ::selection rule cannot reach it — it has to be injected here. Dark mode
  // inverts the whole frame in CSS, so this pair is chosen for how it lands
  // *after* invert(0.9) hue-rotate(180deg): #4f46e5 becomes rgb(159,152,255),
  // 7.24:1 on the pane, with white text at 6.97:1. In the light theme it is
  // used as-is and clears 6.29:1 against white.
  const sel = '::selection{background:#4f46e5;color:#fff}';
  const style = `html,body{margin:0;padding:0;background:${bg};color:#1a1d26;` +
    'font:14px/1.7 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}' +
    `img{max-width:100%;height:auto}a{color:#4f46e5}body{padding:2px}${sel}`;
  const doc = '<!doctype html><html><head><meta charset="utf-8">' +
    `<meta http-equiv="Content-Security-Policy" content="${csp}">` +
    `<base target="_blank"><style>${style}</style></head><body>${html}</body></html>`;
  return `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox" title="${esc(t('reader.frameTitle'))}" srcdoc="${esc(doc)}"></iframe>`;
}

function readerBanners(msg) {
  const banners = [];
  if (msg.bodyError) banners.push(`<div class="reader-banner error">${t('reader.bodyError', { error: esc(msg.bodyError) })}</div>`);
  if (msg.bodyHtml && !state.allowImages && !state.autoLoadImages) {
    banners.push(`<div class="reader-banner">${icon('shield', 15)} ${t('reader.imagesBlocked')}<button class="link-btn btn-show-images">${t('reader.showImages')}</button></div>`);
  }
  return banners;
}

function readerMarkup(msg, { embedded = false } = {}) {
  const from = (msg.from && msg.from[0]) || {};
  const fromName = from.name || from.address || t('msg.noSender');
  const to = (msg.to || []).map((a) => a.name || a.address).filter(Boolean).join(', ');
  const cc = (msg.cc || []).map((a) => a.name || a.address).filter(Boolean).join(', ');
  const replyAll = canReplyAll(msg);
  const draft = messageInDrafts(msg);
  const boxes = state.mailboxes.get(msg.accountId) || [];
  const archiveBox = boxes.find((m) => mailboxHasAttr(m, '\\archive'));
  const canArchive = !!archiveBox && archiveBox.id !== msg.mailboxId;
  const restoreBox = messageInTrash(msg) ? (boxes.find(isInbox) || null) : null;
  const moveTargets = boxes.filter((m) => m.id !== msg.mailboxId && !isNoselect(m));
  const hue = (msg.id * 53) % 360;
  const initial = initialOf(fromName);
  const delTitle = messageInTrash(msg) ? t('msg.deletePermanent') : t('msg.delete');
  const hasHtml = !!msg.bodyHtml;
  const banners = readerBanners(msg);
  const body = hasHtml
    ? htmlFrame(msg.bodyHtml)
    : `<pre class="mail-text">${esc(msg.bodyText || t('reader.noBody'))}</pre>`;
  const copyBtn = from.address
    ? `<button type="button" class="copy-addr-btn" data-addr="${esc(from.address)}" title="${esc(t('reader.copyAddress'))}" aria-label="${esc(t('reader.copyAddress'))}">${icon('copy', 13)}</button>`
    : '';
  const addrSpan = from.address && from.name
    ? `<span class="addr" title="${esc(from.address)}">&lt;${esc(from.address)}&gt;</span>`
    : '';
  const nameEl = `<strong title="${esc(fromName)}">${esc(fromName)}</strong>`;
  // The button is grouped with the text it copies so it never lands on a row
  // of its own: beside the address when there is a display name, beside the
  // heading when the address *is* the heading. The row only wraps once name
  // and address stop fitting together, and then the address truncates on its
  // own row the way .reader-to does.
  const head = from.name ? nameEl : '';
  const tail = `${from.name ? addrSpan : nameEl}${copyBtn}`;
  const fromBlock = `<span class="reader-from-line">${head}`
    + `${tail ? `<span class="reader-from-addr">${tail}</span>` : ''}</span>`;
  const atts = Array.isArray(msg.attachments) ? msg.attachments : [];
  const attBlock = atts.length === 0 ? '' : `
    <div class="reader-attachments">
      <div class="reader-att-title">${icon('paperclip', 14)} ${esc(t('reader.attachments', { n: atts.length }))}</div>
      <div class="att-list">
        ${atts.map((a) => `
          <button class="att" data-att="${a.id}" data-name="${esc(a.filename)}" title="${esc(t('reader.download'))}: ${esc(a.filename)}">
            ${icon('file', 16)}
            <span class="att-name">${esc(a.filename)}</span>
            <span class="att-size">${fmtSize(a.size)}</span>
            ${icon('download', 15)}
          </button>`).join('')}
      </div>
    </div>`;
  return `
    <div class="reader-head">
      <div class="reader-top">
        ${embedded ? '' : `<button class="icon-btn only-mobile" id="btn-reader-back" title="${esc(t('reader.backToList'))}" aria-label="${esc(t('reader.backToList'))}">${icon('back', 18)}</button>`}
        <h2 class="reader-subject">${esc(msg.subject || t('msg.noSubject'))}</h2>
        <div class="reader-actions">
          <button class="icon-btn btn-reader-wide" title="${esc(t('reader.widePreview'))} (v)" aria-label="${esc(t('reader.widePreview'))}">${icon('maximize', 17)}</button>
          ${canArchive ? `<button class="icon-btn btn-reader-archive" title="${esc(t('reader.archive'))}" aria-label="${esc(t('reader.archive'))}">${icon('archive', 17)}</button>` : ''}
          ${restoreBox ? `<button class="icon-btn btn-reader-restore" title="${esc(t('reader.restore'))}" aria-label="${esc(t('reader.restore'))}">${icon('undo', 17)}</button>` : ''}
          ${moveTargets.length ? `<details class="move-menu">
            <summary class="icon-btn" title="${esc(t('reader.moveTo'))}" aria-label="${esc(t('reader.moveTo'))}">${icon('folder', 17)}</summary>
            <div class="move-list">
              ${moveTargets.map((m) => `<button type="button" class="move-target" data-mailbox-id="${m.id}">${esc(mailboxLabel(m))}</button>`).join('')}
            </div>
          </details>` : ''}
          <button class="icon-btn btn-reader-delete" title="${esc(delTitle)}" aria-label="${esc(delTitle)}">${icon('trash', 17)}</button>
          <button class="icon-btn${msg.flagged ? ' active' : ''} btn-reader-star" title="${esc(t('msg.star'))}" aria-label="${esc(t('msg.star'))}">${icon('star', 17, !!msg.flagged)}</button>
        </div>
      </div>
      <div class="reader-meta">
        <span class="avatar" style="--hue:${hue}">${esc(initial)}</span>
        <span class="reader-from">
          ${fromBlock}
          <div class="reader-to" title="${esc(to || '—')}">${t('reader.to', { to: esc(to || '—') })}</div>
          ${cc ? `<div class="reader-to reader-cc" title="${esc(cc)}">${t('reader.cc', { cc: esc(cc) })}</div>` : ''}
        </span>
        <span class="reader-date">${fmtFull(msg.date)}</span>
        <div class="reader-reply-group">
          ${draft
            ? `<button type="button" class="ghost-btn reader-reply btn-edit-draft" title="${esc(t('reader.editDraft'))}" aria-label="${esc(t('reader.editDraft'))}">${icon('pen', 14)}<span>${esc(t('reader.editDraft'))}</span></button>`
            : `<button type="button" class="ghost-btn reader-reply btn-reply" title="${esc(t('reader.reply'))}" aria-label="${esc(t('reader.reply'))}">${icon('reply', 14)}<span>${esc(t('reader.reply'))}</span></button>
          ${replyAll ? `<button type="button" class="ghost-btn reader-reply btn-reply-all" title="${esc(t('reader.replyAll'))}" aria-label="${esc(t('reader.replyAll'))}">${icon('replyAll', 14)}<span>${esc(t('reader.replyAll'))}</span></button>` : ''}
          <button type="button" class="ghost-btn reader-reply btn-forward" title="${esc(t('reader.forward'))}" aria-label="${esc(t('reader.forward'))}">${icon('forward', 14)}<span>${esc(t('reader.forward'))}</span></button>
          <button type="button" class="ghost-btn reader-reply btn-forward-attach" title="${esc(t('reader.forwardAsAttachment'))}" aria-label="${esc(t('reader.forwardAsAttachment'))}">${icon('paperclip', 14)}<span>${esc(t('reader.forwardAsAttachment'))}</span></button>`}
        </div>
      </div>
    </div>
    ${banners.join('')}
    <div class="reader-body">${body}</div>
    ${attBlock}
    <div class="reader-foot">
      <span class="chip">${icon(mailboxIcon({ path: msg.mailbox, attrs: [] }), 12)} ${esc(mailboxLabel({ name: msg.mailbox, path: msg.mailbox, attrs: [] }))}</span>
      <span class="chip">${fmtSize(msg.size)}</span>
      ${msg.hasAttachments ? `<span class="chip">${icon('paperclip', 12)} ${esc(t('msg.hasAttachment'))}</span>` : ''}
    </div>`;
}

function bindReaderEvents(root, msg, rerender) {
  rerender = rerender || (() => renderReader(msg));
  root.querySelector('#btn-reader-back')?.addEventListener('click', () => document.body.classList.remove('reading'));
  root.querySelector('.btn-reader-wide')?.addEventListener('click', () => openWidePreview(msg, rerender));
  root.querySelector('.btn-reader-delete')?.addEventListener('click', () => requestDelete(msg.id));
  root.querySelector('.btn-reader-star')?.addEventListener('click', () => toggleStar(msg.id));
  root.querySelector('.btn-reply')?.addEventListener('click', () => openReplyCompose(msg));
  root.querySelector('.btn-reply-all')?.addEventListener('click', () => openReplyCompose(msg, { all: true }));
  root.querySelector('.btn-reader-archive')?.addEventListener('click', () => {
    const box = archiveMailboxFor(msg.accountId);
    if (box) moveMessage(msg, box);
  });
  root.querySelector('.btn-reader-restore')?.addEventListener('click', () => {
    const box = inboxMailboxFor(msg.accountId);
    if (box) moveMessage(msg, box);
  });
  root.querySelectorAll('.move-target').forEach((el) => {
    el.addEventListener('click', () => {
      const box = (state.mailboxes.get(msg.accountId) || []).find((m) => m.id === Number(el.dataset.mailboxId));
      if (box) moveMessage(msg, box);
    });
  });
  root.querySelector('.btn-forward')?.addEventListener('click', () => openForwardCompose(msg));
  root.querySelector('.btn-forward-attach')?.addEventListener('click', () => openForwardAsAttachment(msg));
  root.querySelector('.btn-edit-draft')?.addEventListener('click', () => openDraftCompose(msg));
  root.querySelector('.btn-show-images')?.addEventListener('click', () => {
    state.allowImages = true;
    rerender();
  });
  root.querySelectorAll('.att').forEach((el) => {
    el.addEventListener('click', () => downloadAttachment(el.dataset.att, el.dataset.name));
  });
  root.querySelectorAll('.copy-addr-btn').forEach((el) => {
    el.addEventListener('click', async () => {
      const ok = await copyToClipboard(el.dataset.addr);
      if (!ok) {
        toast(t('reader.copyFailed'), 'error');
        return;
      }
      toast(t('reader.copied'), 'success');
      el.classList.add('copied');
      el.innerHTML = icon('check', 13);
      setTimeout(() => {
        el.classList.remove('copied');
        el.innerHTML = icon('copy', 13);
      }, 1200);
    });
  });
}


// The reader pane is one column of the three-column grid, which squeezes wide
// newsletters and tables. The preview re-renders the same sandboxed body in a
// near-viewport modal instead of widening the pane.
function openWidePreview(msg, rerender) {
  const root = $('modal-root');
  const banners = readerBanners(msg);
  const body = msg.bodyHtml
    ? htmlFrame(msg.bodyHtml)
    : `<pre class="mail-text">${esc(msg.bodyText || t('reader.noBody'))}</pre>`;
  root.innerHTML = `
    <div class="modal-overlay">
      <div class="modal preview-modal" role="dialog" aria-modal="true" aria-labelledby="preview-title">
        <div class="modal-head">
          <h2 id="preview-title">${esc(msg.subject || t('msg.noSubject'))}</h2>
          <button type="button" class="icon-btn" id="preview-close" title="${esc(t('reader.closePreview'))}" aria-label="${esc(t('reader.closePreview'))}">${icon('x', 16)}</button>
        </div>
        ${banners.join('')}
        <div class="modal-body reader-body">${body}</div>
      </div>
    </div>`;
  root.hidden = false;
  const overlay = root.querySelector('.modal-overlay');
  overlay.addEventListener('click', (ev) => {
    if (ev.target === overlay) closeModal();
  });
  $('preview-close').addEventListener('click', closeModal);
  overlay.querySelector('.btn-show-images')?.addEventListener('click', () => {
    state.allowImages = true;
    rerender();
    openWidePreview(msg, rerender);
  });
  $('preview-close').focus();
}

// Clicking inside the sandboxed frame gives keyboard focus to the message
// document, where the page's Esc handler cannot see keydown. Pull focus back to
// the close button so Esc still closes the preview after the user clicks into
// the message.
window.addEventListener('blur', () => {
  const root = $('modal-root');
  if (root.hidden) return;
  const ae = document.activeElement;
  if (ae && ae.tagName === 'IFRAME' && ae.closest('.preview-modal')) {
    setTimeout(() => $('preview-close')?.focus(), 0);
  }
});

// Attachments are fetched only when clicked — message detail carries metadata
// alone, so large files never slow down opening mail.
async function downloadAttachment(id, filename) {
  let res;
  try {
    res = await fetch(`/api/attachments/${id}`, { credentials: 'same-origin' });
  } catch {
    toast(t('reader.attachFailed'), 'error');
    return;
  }
  if (!res.ok) {
    toast(t('reader.attachFailed'), 'error');
    return;
  }
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename || 'attachment';
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

function renderReader(msg, { fade = true } = {}) {
  const view = $('reader-view');
  delete view.dataset.groupView;
  $('reader-empty').hidden = true;
  view.hidden = false;
  view.innerHTML = readerMarkup(msg);
  bindReaderEvents(view, msg);
  if (fade) {
    view.classList.remove('reader-fade');
    void view.offsetWidth;
    view.classList.add('reader-fade');
  }
}

// Cross-fade the swap when the browser supports view transitions; fall back
// to a plain fade-in elsewhere.
function swapReader(msg) {
  if (document.startViewTransition && !matchMedia('(prefers-reduced-motion: reduce)').matches) {
    document.startViewTransition(() => renderReader(msg, { fade: false }));
  } else {
    renderReader(msg);
  }
}

async function openMessage(id) {
  const seq = ++state.readerSeq;
  state.currentGroup = null;
  state.currentThread = null;
  state.threadMsgs = [];
  state.openMsgId = null;
  state.openMsg = null;
  const view = $('reader-view');
  // Keep the previous message on screen while the next one loads instead of
  // blanking the pane — clearing and repainting on every switch reads as a
  // hard flash.
  const switching = !view.hidden && !!state.current && state.current.subject !== undefined;
  state.current = { id };
  state.allowImages = false;
  document.querySelectorAll('.msg.selected').forEach((el) => el.classList.remove('selected'));
  const row = document.querySelector(`.msg[data-id="${id}"]`);
  if (row) {
    row.classList.add('selected');
    row.scrollIntoView({ block: 'nearest' });
  }
  document.body.classList.add('reading');
  $('reader-empty').hidden = true;
  view.hidden = false;
  if (!switching) {
    view.innerHTML = `<div class="reader-loading"><span class="spinner"></span>${esc(t('reader.loading'))}</div>`;
  }
  try {
    const msg = await api(`/api/messages/${id}`);
    if (seq !== state.readerSeq) return;
    state.current = msg;
    swapReader(msg);
    if (!msg.seen) markSeen(msg);
  } catch (err) {
    if (seq !== state.readerSeq) return;
    view.innerHTML = `<div class="reader-loading">${t('reader.loadFailed', { error: esc(err.message) })}</div>`;
  }
}

async function moveSelection(delta) {
  if (!state.sel || !state.messages.length) return;
  if (state.threadView && !isSearching() && !isUnifiedSel() && !isStarredSel()) {
    const list = state.threads;
    if (!list.length) return;
    let idx = state.currentThread ? list.findIndex((t) => t.threadKey === state.currentThread.threadKey) : -1;
    if (idx < 0) idx = delta > 0 ? -1 : list.length;
    if (idx + delta >= list.length) {
      if ($('btn-more').hidden || state.loading) return;
      await loadMore();
      const after = state.threads;
      const last = after[after.length - 1];
      if (last && (!state.currentThread || last.threadKey !== state.currentThread.threadKey)) openThread(last.threadKey);
      return;
    }
    const next = list[idx + delta];
    if (next) openThread(next.threadKey);
    return;
  }
  if (state.groupBySender && !isSearching()) {
    // In grouped mode the arrows step through sender rows; with no group
    // open ArrowDown lands on the first row and ArrowUp on the last.
    const groups = groupMessages();
    if (!groups.length) return;
    let idx = groups.findIndex((g) => g.key === state.currentGroup);
    if (idx < 0) idx = delta > 0 ? -1 : groups.length;
    if (idx + delta >= groups.length) {
      if ($('btn-more').hidden || state.loading) return;
      await loadMore();
      const after = groupMessages();
      const last = after[after.length - 1];
      if (last && last.key !== state.currentGroup) openGroup(last.key);
      return;
    }
    const next = groups[idx + delta];
    if (next) openGroup(next.key);
    return;
  }
  let idx = state.current ? state.messages.findIndex((m) => m.id === state.current.id) : -1;
  if (idx < 0) idx = delta > 0 ? -1 : state.messages.length;
  if (idx + delta >= state.messages.length) {
    if ($('btn-more').hidden || state.loading) return;
    const currentId = state.current.id;
    await loadMore();
    idx = state.messages.findIndex((m) => m.id === currentId);
    if (idx < 0) return;
  }
  const next = state.messages[idx + delta];
  if (next) openMessage(next.id);
}

// ArrowRight from the sender-group column lands on the open group's message
// list, expanding the first message when none is open yet.
let groupEnterSeq = 0;
async function focusOpenGroupMsg() {
  const list = $('reader-view').querySelector('.group-view .gmsg-list');
  if (!list) return;
  const rows = list.querySelectorAll('.gmsg');
  if (!rows.length) return;
  const current = state.openMsgId
    ? list.querySelector(`.gmsg[data-gmid="${state.openMsgId}"]`)
    : null;
  const id = Number((current || rows[0]).dataset.gmid);
  if (!current) {
    const seq = ++groupEnterSeq;
    await toggleGroupMsg(id);
    if (seq !== groupEnterSeq) return;
  }
  const row = document.querySelector(`#reader-view .gmsg[data-gmid="${id}"]`);
  if (!row) return;
  row.focus();
  row.scrollIntoView({ block: 'nearest' });
}

// ArrowUp/ArrowDown inside the focused group's message list: the focused row
// is opened in place, mirroring how the arrows drive the middle column.
let groupFocusSeq = 0;
async function moveGroupMsgFocus(delta) {
  const rows = [...document.querySelectorAll('#reader-view .gmsg-list > .gmsg')];
  if (!rows.length) return;
  const focusEl = document.activeElement && document.activeElement.closest
    ? document.activeElement.closest('.gmsg')
    : null;
  let idx = focusEl ? rows.indexOf(focusEl) : -1;
  if (idx < 0) idx = delta > 0 ? -1 : rows.length;
  const next = rows[idx + delta];
  if (!next) return;
  const id = Number(next.dataset.gmid);
  const seq = ++groupFocusSeq;
  await toggleGroupMsg(id);
  if (seq !== groupFocusSeq) return;
  document.querySelector(`#reader-view .gmsg[data-gmid="${id}"]`)?.focus();
}

function markSeen(msg) {
  api(`/api/messages/${msg.id}/flags`, { method: 'POST', body: { seen: true } })
    .then(() => {
      msg.seen = true;
      const rowMsg = state.messages.find((m) => m.id === msg.id);
      if (rowMsg) rowMsg.seen = true;
      for (const m of state.threadMsgs) if (m.id === msg.id) m.seen = true;
      for (const th of state.threads) {
        const tm = th.messages.find((m) => m.id === msg.id);
        if (!tm) continue;
        tm.seen = true;
        th.unread = Math.max(0, (th.unread || 0) - 1);
      }
      document.querySelector(`.msg[data-id="${msg.id}"]`)?.classList.remove('unread');
      adjustUnread(msg, -1);
      if (state.groupBySender) {
        renderMessages();
        if (state.currentGroup) renderGroupView({ preserve: true });
      }
      if (isThreadView()) {
        renderMessages();
        const summary = $('reader-view').querySelector('.thread-summary');
        if (summary && state.currentThread) summary.textContent = threadSummary(state.currentThread);
      }
    })
    .catch(() => { /* leave unread */ });
}

function adjustUnread(msg, delta) {
  const list = state.mailboxes.get(msg.accountId) || [];
  const mb = list.find((m) => m.id === msg.mailboxId);
  if (mb) mb.unread = Math.max(0, (mb.unread || 0) + delta);
  const acc = state.accounts.find((a) => a.id === msg.accountId);
  if (acc) acc.unread = Math.max(0, (acc.unread || 0) + delta);
  if (isUnifiedSel()) {
    updateMailboxSub();
  } else if (state.sel && state.sel.accountId === msg.accountId && mb && state.sel.mailbox.id === mb.id) {
    state.sel.mailbox = mb;
    updateMailboxSub();
  }
  renderSidebar();
}

