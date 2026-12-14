'use strict';

function openNewCompose({ draft = null, forward = null, files = [], inlineForward = true, to = '', subject = '', bodyHtml = '' } = {}) {
  if (!state.accounts.length) {
    toast(t('newMail.noAccount'), 'error');
    showSetup({ first: false });
    return;
  }
  const preferredId = draft ? draft.accountId : forward ? forward.accountId : null;
  const activeId = preferredId && state.accounts.some((a) => a.id === preferredId)
    ? preferredId
    : state.sel && state.accounts.some((a) => a.id === state.sel.accountId)
      ? state.sel.accountId
      : state.accounts[0].id;
  const fromOptions = state.accounts.map((acc) => (
    `<option value="${acc.id}"${acc.id === activeId ? ' selected' : ''}>${esc(formatAccountOption(acc))}</option>`
  )).join('');

  const attachments = [];
  const root = $('modal-root');
  root.innerHTML = `
    <div class="modal-overlay">
      <div class="modal wide" role="dialog" aria-modal="true" aria-labelledby="compose-title">
        <div class="modal-head">
          <h2 id="compose-title">${esc(draft ? t('compose.editTitle') : forward ? t('compose.forwardTitle') : t('newMail.title'))}</h2>
          <button type="button" class="icon-btn" id="compose-close" title="${esc(t('common.cancel'))}" aria-label="${esc(t('common.cancel'))}">${icon('x', 16)}</button>
        </div>
        <form id="compose-form" novalidate>
          <div class="modal-body form">
            <label><span>${esc(t('newMail.from'))}</span>
              <select id="compose-from">${fromOptions}</select>
            </label>
            <label><span>${esc(t('compose.to'))}</span>
              <input id="compose-to" type="text" placeholder="${esc(t('newMail.toPlaceholder'))}" autocomplete="off" spellcheck="false">
            </label>
            <div class="field-group">
              <div class="field-head">
                <label for="compose-cc">${esc(t('compose.cc'))}</label>
                <div class="field-head-actions">
                  <button type="button" class="field-add-btn" id="compose-cc-add" title="${esc(t('compose.addCc'))}" aria-label="${esc(t('compose.addCc'))}">${icon('plus', 13)}<span>${esc(t('compose.addCc'))}</span></button>
                  <button type="button" class="field-add-btn" id="compose-bcc-toggle" title="${esc(t('newMail.showBcc'))}" aria-label="${esc(t('newMail.showBcc'))}">${icon('plus', 13)}<span>${esc(t('newMail.showBcc'))}</span></button>
                </div>
              </div>
              <div id="compose-cc-list" class="cc-input-list">
                <input id="compose-cc" class="compose-cc-input" type="text" placeholder="${esc(t('compose.ccPlaceholder'))}" autocomplete="off" spellcheck="false">
              </div>
            </div>
            <div class="field-group" id="compose-bcc-group" hidden>
              <div class="field-head">
                <label for="compose-bcc">${esc(t('newMail.bcc'))}</label>
                <button type="button" class="field-add-btn" id="compose-bcc-add" title="${esc(t('newMail.addBcc'))}" aria-label="${esc(t('newMail.addBcc'))}">${icon('plus', 13)}<span>${esc(t('newMail.addBcc'))}</span></button>
              </div>
              <div id="compose-bcc-list" class="cc-input-list">
                <input id="compose-bcc" class="compose-bcc-input" type="text" placeholder="${esc(t('newMail.bccPlaceholder'))}" autocomplete="off" spellcheck="false">
              </div>
            </div>
            <label><span>${esc(t('compose.subject'))}</span>
              <input id="compose-subject" type="text" placeholder="${esc(t('newMail.subjectPlaceholder'))}">
            </label>
            <div class="field-group compose-body-group">
              <label for="compose-text">${esc(t('compose.body'))}</label>
              ${composeEditorMarkup('compose-text', t('newMail.bodyPlaceholder'))}
            </div>
            <div id="compose-attachments" class="compose-atts" hidden></div>
          </div>
          <div class="modal-foot">
            <input type="file" id="compose-files" multiple hidden>
            <button type="button" class="text-btn compose-attach-btn" id="compose-attach" title="${esc(t('compose.attach'))}" aria-label="${esc(t('compose.attach'))}">${icon('paperclip', 15)}<span>${esc(t('compose.attach'))}</span></button>
            <button type="button" class="text-btn" id="compose-save-draft" title="${COMPOSE_MOD}+S">${esc(t('compose.saveDraft'))}</button>
            <button type="button" class="text-btn" id="compose-cancel">${esc(t('common.cancel'))}</button>
            <button type="submit" class="primary-btn" id="compose-send" title="${COMPOSE_MOD}+Enter">${esc(t('compose.send'))}</button>
          </div>
        </form>
      </div>
    </div>`;
  root.hidden = false;
  for (const id of ['compose-to', 'compose-cc', 'compose-bcc']) attachAutocomplete($(id));
  const editor = $('compose-text');
  setupComposeEditor(editor);
  if (draft) {
    $('compose-to').value = (draft.to || []).map((a) => a.address || a.name).filter(Boolean).join(', ');
    const draftCc = (draft.cc || []).map((a) => a.address || a.name).filter(Boolean).join(', ');
    if (draftCc) $('compose-cc').value = draftCc;
    $('compose-subject').value = draft.subject || '';
    editor.innerHTML = draft.bodyHtml ? sanitizeHtml(draft.bodyHtml) : textToHtml(draft.bodyText || '');
    focusEditorStart(editor);
  } else if (forward) {
    $('compose-subject').value = fwdSubject(forward.subject);
    if (inlineForward) editor.innerHTML = buildForwardBody(forward);
    $('compose-to').focus();
  } else {
    const sigMarkup = sigMarkupForAccount(activeId);
    editor.innerHTML = sigMarkup ? EMPTY_EDITABLE_LINE + sigMarkup : '';
    if (bodyHtml) {
      editor.insertAdjacentHTML('afterbegin', bodyHtml + EMPTY_EDITABLE_LINE);
      focusEditorStart(editor);
    } else {
      $('compose-to').focus();
    }
    if (to) $('compose-to').value = to;
    if (subject) $('compose-subject').value = subject;
  }

  const attBox = $('compose-attachments');
  const fileInput = $('compose-files');
  const attachBtn = $('compose-attach');
  const ccListBox = $('compose-cc-list');
  const ccAddBtn = $('compose-cc-add');
  const bccToggleBtn = $('compose-bcc-toggle');
  const bccGroup = $('compose-bcc-group');
  const bccListBox = $('compose-bcc-list');
  const bccAddBtn = $('compose-bcc-add');
  const modal = root.querySelector('.modal');
  bindComposeShortcuts(modal, { formId: 'compose-form', sendId: 'compose-send', saveDraftId: 'compose-save-draft' });

  function appendAddressRow(listBox, inputClass, placeholder, removeLabel) {
    if ($('compose-send')?.disabled) return;
    const row = document.createElement('div');
    row.className = 'cc-extra-row';
    row.innerHTML = `
      <input class="${inputClass}" type="text" placeholder="${esc(placeholder)}" autocomplete="off" spellcheck="false">
      <button type="button" class="icon-btn cc-remove-btn" title="${esc(removeLabel)}" aria-label="${esc(removeLabel)}">${icon('x', 14)}</button>`;
    listBox.appendChild(row);
    attachAutocomplete(row.querySelector('input'));
    row.querySelector('input')?.focus();
  }

  ccAddBtn.addEventListener('click', () => {
    appendAddressRow(ccListBox, 'compose-cc-input', t('compose.ccExtraPlaceholder'), t('compose.removeCc'));
  });
  bccToggleBtn.addEventListener('click', () => {
    if ($('compose-send')?.disabled) return;
    bccGroup.hidden = false;
    bccToggleBtn.hidden = true;
    $('compose-bcc').focus();
  });
  bccAddBtn.addEventListener('click', () => {
    appendAddressRow(bccListBox, 'compose-bcc-input', t('newMail.bccExtraPlaceholder'), t('newMail.removeBcc'));
  });
  for (const listBox of [ccListBox, bccListBox]) {
    listBox.addEventListener('click', (ev) => {
      const btn = ev.target.closest('.cc-remove-btn');
      if (!btn || btn.disabled) return;
      btn.closest('.cc-extra-row')?.remove();
    });
  }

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
    if ($('compose-send')?.disabled) return;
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
    if ($('compose-send')?.disabled || !ev.dataTransfer?.types?.includes('Files')) return;
    ev.preventDefault();
    dragDepth++;
    modal.classList.add('dragging');
  });
  modal.addEventListener('dragover', (ev) => {
    if ($('compose-send')?.disabled || !ev.dataTransfer?.types?.includes('Files')) return;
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
    if (ev.target === overlay) closeModal();
  });
  $('compose-close').addEventListener('click', closeModal);
  $('compose-cancel').addEventListener('click', closeModal);

  const sendBtn = $('compose-send');
  const cancelBtn = $('compose-cancel');
  const saveDraftBtn = $('compose-save-draft');
  const fromSelect = $('compose-from');

  fromSelect.addEventListener('change', () => {
    const el = $('compose-text');
    if (!el) return;
    const sigHtml = sigMarkupForAccount(Number(fromSelect.value));
    const sigEl = el.querySelector('.compose-sig');
    if (sigEl) {
      if (sigHtml) sigEl.outerHTML = sigHtml;
      else sigEl.remove();
    } else if (sigHtml) {
      const spacer = editorText(el).trim() ? '' : EMPTY_EDITABLE_LINE;
      el.insertAdjacentHTML('beforeend', spacer + sigHtml);
    }
  });

  function setBusy(busy, action = 'send') {
    sendBtn.disabled = busy;
    cancelBtn.disabled = busy;
    saveDraftBtn.disabled = busy;
    attachBtn.disabled = busy;
    fromSelect.disabled = busy || !!draft;
    ccAddBtn.disabled = busy;
    bccToggleBtn.disabled = busy;
    bccAddBtn.disabled = busy;
    document.querySelectorAll('#compose-form .cc-remove-btn').forEach((b) => { b.disabled = busy; });
    document.querySelectorAll('#compose-attachments .compose-att-remove').forEach((b) => { b.disabled = busy; });
    sendBtn.textContent = busy && action !== 'draft' ? t('compose.sending') : t('compose.send');
    saveDraftBtn.textContent = busy && action === 'draft' ? t('compose.savingDraft') : t('compose.saveDraft');
  }

  if (draft) fromSelect.disabled = true;

  saveDraftBtn.addEventListener('click', () => {
    if (sendBtn.disabled) return;
    const accountId = Number(fromSelect.value);
    if (!accountId) {
      toast(t('newMail.noAccount'), 'error');
      return;
    }
    saveDraft(accountId, async () => {
      const collected = await collectNewComposePayload(attachments);
      return collected ? collected.payload : null;
    }, { draftMsg: draft, setBusy });
  });
  $('compose-form').addEventListener('submit', (ev) => submitNewCompose(attachments, ev, setBusy, draft));

  const restoreFrom = draft || (inlineForward ? forward : null);
  if (restoreFrom && Array.isArray(restoreFrom.attachments) && restoreFrom.attachments.length) {
    (async () => {
      for (const att of restoreFrom.attachments) {
        if (!$('compose-form')) return;
        try {
          const res = await fetch(`/api/attachments/${att.id}`, { credentials: 'same-origin' });
          if (!res.ok) throw new Error(String(res.status));
          const blob = await res.blob();
          attachments.push(new File([blob], att.filename, {
            type: att.contentType || blob.type || 'application/octet-stream',
          }));
        } catch {
          toast(t('compose.attachRestoreFailed', { name: att.filename }), 'error');
        }
        if ($('compose-form')) renderAttachments();
      }
    })();
  }
  if (files.length) addFiles(files);
}

async function collectNewComposePayload(attachments) {
  const toList = uniqueAddresses(parseAddressList($('compose-to').value));
  $('compose-to').value = toList.join(', ');

  const collectAddresses = (selector) => {
    const raw = [];
    for (const input of document.querySelectorAll(selector)) {
      const parsed = parseAddressList(input.value);
      input.value = parsed.join(', ');
      raw.push(...parsed);
    }
    return uniqueAddresses(raw);
  };
  const ccList = collectAddresses('#compose-cc-list .compose-cc-input');
  const bccList = collectAddresses('#compose-bcc-list .compose-bcc-input');

  const subject = trimInput($('compose-subject').value);
  $('compose-subject').value = subject;
  const body = collectEditorBody($('compose-text'));
  const payload = { to: toList, subject, text: body.text || '' };
  if (body.html) payload.html = body.html;
  if (ccList.length) payload.cc = ccList;
  if (bccList.length) payload.bcc = bccList;
  if (attachments.length) {
    const encoded = await encodeAttachments(attachments);
    if (!encoded) return null;
    if (encoded.length) payload.attachments = encoded;
  }
  return { payload, hasRecipient: toList.length + ccList.length + bccList.length > 0 };
}

async function submitNewCompose(attachments, ev, setBusy, draftMsg = null) {
  ev.preventDefault();
  const fromSelect = $('compose-from');
  const accountId = Number(fromSelect.value);
  if (!accountId) {
    toast(t('newMail.noAccount'), 'error');
    return;
  }
  if ($('compose-send').disabled) return;
  setBusy(true, 'send');
  const collected = await collectNewComposePayload(attachments);
  if (!collected) {
    setBusy(false);
    return;
  }
  if (!collected.hasRecipient) {
    setBusy(false);
    toast(t('newMail.noRecipient'), 'error');
    $('compose-to').focus();
    return;
  }
  try {
    await api(`/api/accounts/${accountId}/send`, { method: 'POST', body: collected.payload });
    toast(t('newMail.sent'), 'success');
    closeModal();
    if (draftMsg) {
      try {
        await api(`/api/messages/${draftMsg.id}?permanent=true`, { method: 'DELETE' });
        forgetDraft(draftMsg);
      } catch {
        // Sent already succeeded; dropping the stale draft is best-effort
      }
    }
    syncSentCopy(accountId);
    if (draftMsg) syncDrafts(accountId);
  } catch (err) {
    toast(t('compose.sendFailed', { error: err.message }), 'error');
    setBusy(false);
  }
}

const FEEDBACK_EMAIL = 'dw_wang126@126.com';
const FEEDBACK_ISSUES_URL = 'https://github.com/mars-base/pigeon/issues/new/choose';
const FEEDBACK_SITE_URL = 'https://mail-pigeon.pages.dev/';

function openFeedback() {
  const root = $('modal-root');
  root.innerHTML = `
    <div class="modal-overlay">
      <div class="modal" role="dialog" aria-modal="true" aria-labelledby="feedback-title">
        <div class="modal-head">
          <h2 id="feedback-title">${esc(t('feedback.title'))}</h2>
          <button type="button" class="icon-btn" id="feedback-close" title="${esc(t('common.cancel'))}" aria-label="${esc(t('common.cancel'))}">${icon('x', 16)}</button>
        </div>
        <div class="modal-body">
          <p class="hint">${esc(t('feedback.intro'))}</p>
          <div class="feedback-actions">
            <a class="feedback-link" id="feedback-github" href="${FEEDBACK_ISSUES_URL}" target="_blank" rel="noopener">
              <span class="feedback-link-label">${esc(t('feedback.github'))}</span>
              <span class="feedback-link-url">${esc(FEEDBACK_ISSUES_URL)}</span>
            </a>
            <button type="button" class="feedback-link" id="feedback-mail">
              <span class="feedback-link-label">${esc(t('feedback.mail'))}</span>
              <span class="feedback-link-url">${esc(FEEDBACK_EMAIL)}</span>
            </button>
            <a class="feedback-link" id="feedback-docs" href="${FEEDBACK_SITE_URL}" target="_blank" rel="noopener">
              <span class="feedback-link-label">${esc(t('feedback.docs'))}</span>
              <span class="feedback-link-url">${esc(FEEDBACK_SITE_URL)}</span>
            </a>
          </div>
        </div>
      </div>
    </div>`;
  root.hidden = false;
  const overlay = root.querySelector('.modal-overlay');
  overlay.addEventListener('click', (ev) => {
    if (ev.target === overlay) closeModal();
  });
  $('feedback-close').addEventListener('click', closeModal);
  $('feedback-mail').addEventListener('click', () => {
    closeModal();
    openNewCompose({
      to: FEEDBACK_EMAIL,
      subject: t('feedback.mailSubject'),
      bodyHtml: textToHtml(`----\nPigeon ${state.version}\nBrowser: ${navigator.userAgent}`),
    });
  });
  $('feedback-github').focus();
}

