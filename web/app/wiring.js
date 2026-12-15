'use strict';

// ---------- wiring ----------

function bindStatic() {
  $('btn-theme').addEventListener('click', () => {
    applyTheme(document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark');
  });
  $('btn-add-account').addEventListener('click', () => showSetup({ first: false }));
  $('btn-settings').addEventListener('click', openSettings);
  $('btn-feedback').addEventListener('click', openFeedback);
  $('settings-close').addEventListener('click', doneSettings);
  $('btn-signout').addEventListener('click', signOutBrowser);
  for (const btn of document.querySelectorAll('[data-settings-tab]')) {
    btn.addEventListener('click', () => switchSettingsTab(btn.dataset.settingsTab));
  }
  $('settings-accounts').addEventListener('change', (ev) => {
    if (ev.target.matches('[data-acct-name]')) saveAccountName(ev.target);
    if (ev.target.matches('[data-acct-signature]')) saveAccountSignature(ev.target);
  });
  $('settings-lock').addEventListener('change', (ev) => {
    if (ev.target.matches('[data-acct-lock]')) toggleAccountLock(ev.target);
  });
  $('settings-remove').addEventListener('click', (ev) => {
    const btn = ev.target.closest('[data-acct-remove]');
    if (btn) requestRemoveAccount(Number(btn.dataset.acctRemove));
  });
  $('btn-toggle-settings-password').addEventListener('click', () => {
    const input = $('settings-password');
    input.type = input.type === 'password' ? 'text' : 'password';
    renderSettingsPwToggle();
  });
  // Every proxy field only previews into state; the whole group is committed
  // by persistSettingsDraft() when Done is pressed. The password input has no
  // change handler on purpose — its value is read straight from the DOM.
  $('settings-proxy-enabled').addEventListener('change', (ev) => {
    state.proxyEnabled = ev.target.checked;
  });
  $('settings-proxy-type').addEventListener('change', (ev) => {
    state.proxyType = ev.target.value;
  });
  $('settings-proxy-host').addEventListener('change', (ev) => {
    state.proxyHost = trimInput(ev.target.value);
  });
  $('settings-proxy-port').addEventListener('change', (ev) => {
    state.proxyPort = Number(ev.target.value) || 0;
  });
  $('settings-proxy-username').addEventListener('change', (ev) => {
    state.proxyUsername = trimInput(ev.target.value);
  });
  $('btn-toggle-proxy-password').addEventListener('click', () => {
    const input = $('settings-proxy-password');
    input.type = input.type === 'password' ? 'text' : 'password';
    renderProxyPwToggle();
  });
  $('btn-proxy-clear-password').addEventListener('click', () => {
    proxyPasswordClear = true;
    $('settings-proxy-password').value = '';
    renderProxyPane();
  });
  $('settings-password').addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') {
      ev.preventDefault();
      doneSettings();
    }
  });
  $('settings-accounts').addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && ev.target.matches('[data-acct-name]')) ev.target.blur();
  });
  $('settings-lang').addEventListener('change', (ev) => {
    changeLang(ev.target.value);
  });
  $('settings-refresh').addEventListener('change', (ev) => setRefreshInterval(Number(ev.target.value)));
  $('settings-server-sync').addEventListener('change', (ev) => {
    state.serverSyncMs = Number(ev.target.value);
  });
  $('settings-notify').addEventListener('change', async (ev) => {
    const input = ev.target;
    if (!input.checked) {
      state.notifyNewMail = false;
      return;
    }
    const ok = await ensureNotificationPermission();
    if (!ok) {
      input.checked = false;
      state.notifyNewMail = false;
      toast(t('settings.notifyDenied'), 'error');
      return;
    }
    state.notifyNewMail = true;
  });
  $('settings-images-banner').addEventListener('change', (ev) => {
    state.autoLoadImages = ev.target.checked;
    if (state.current) renderReader(state.current, { fade: false });
    else if (state.currentGroup) renderGroupView();
    else if (state.currentThread) renderThreadView();
  });
  $('settings-group-sender').addEventListener('change', (ev) => {
    state.groupBySender = ev.target.checked;
    if (state.currentGroup) closeReader();
    renderMessages();
  });
  $('settings-thread-view').addEventListener('change', (ev) => {
    state.threadView = ev.target.checked;
    reloadForThreadView();
  });
  $('settings-unified-inbox').addEventListener('change', async (ev) => {
    state.unifiedInbox = ev.target.checked;
    renderSidebar();
    if (!state.unifiedInbox && isUnifiedSel()) {
      const target = findInbox();
      if (target) await selectMailbox(target.accountId, target.mailbox);
    }
  });
  $('btn-compose').addEventListener('click', openNewCompose);
  $('btn-compose-mobile').addEventListener('click', () => {
    document.body.classList.remove('sidebar-open');
    openNewCompose();
  });
  $('btn-sync').addEventListener('click', (ev) => syncCurrent(ev.currentTarget));
  $('btn-select').addEventListener('click', () => {
    if (state.selectMode) exitSelectMode(); else enterSelectMode();
  });
  $('bulk-cancel').addEventListener('click', exitSelectMode);
  $('bulk-all').addEventListener('change', toggleSelectAll);
  $('bulk-delete').addEventListener('click', () => requestBulkDelete(false));
  $('bulk-delete-permanent').addEventListener('click', () => requestBulkDelete(true));
  $('bulk-archive').addEventListener('click', requestBulkArchive);
  $('btn-more').addEventListener('click', () => loadMore());
  $('btn-menu').addEventListener('click', () => document.body.classList.toggle('sidebar-open'));
  $('sidebar-scrim').addEventListener('click', () => document.body.classList.remove('sidebar-open'));

  $('search-form').addEventListener('submit', (ev) => {
    ev.preventDefault();
    beginSearch();
  });
  $('search-input').addEventListener('keydown', (ev) => {
    if (ev.key !== 'Enter' || ev.isComposing || ev.keyCode === 229) return;
    ev.preventDefault();
    beginSearch();
  });
  $('search-clear').addEventListener('click', () => exitSearch());
  for (const id of ['search-input', 'search-from', 'search-subject', 'search-since', 'search-until', 'search-body']) {
    $(id).addEventListener('input', updateSearchClear);
  }
  $('search-input').addEventListener('focus', updateSearchClear);
  $('search-input').addEventListener('blur', updateSearchClear);
  $('search-clear').innerHTML = icon('x', 16);
  updateSearchClear();

  $('accounts').addEventListener('click', (ev) => {
    const starredEntry = ev.target.closest('[data-starred]');
    if (starredEntry) {
      selectStarred();
      document.body.classList.remove('sidebar-open');
      return;
    }
    const unifiedEntry = ev.target.closest('[data-unified]');
    if (unifiedEntry) {
      selectUnified();
      document.body.classList.remove('sidebar-open');
      return;
    }
    const syncBtn = ev.target.closest('[data-account-sync]');
    if (syncBtn) {
      syncAccount(Number(syncBtn.dataset.accountSync));
      return;
    }
    const head = ev.target.closest('[data-account-toggle]');
    if (head) {
      toggleAccount(Number(head.dataset.accountToggle));
      return;
    }
    const li = ev.target.closest('.mailbox');
    if (!li) return;
    const accountId = Number(li.dataset.account);
    const mailbox = (state.mailboxes.get(accountId) || []).find((m) => m.id === Number(li.dataset.mailbox));
    if (mailbox) selectMailbox(accountId, mailbox);
    document.body.classList.remove('sidebar-open');
  });

  $('accounts').addEventListener('keydown', (ev) => {
    if (ev.key !== 'Enter' && ev.key !== ' ') return;
    const starredEntry = ev.target.closest('[data-starred]');
    if (starredEntry) {
      ev.preventDefault();
      selectStarred();
      return;
    }
    const unifiedEntry = ev.target.closest('[data-unified]');
    if (unifiedEntry) {
      ev.preventDefault();
      selectUnified();
      return;
    }
    const head = ev.target.closest('[data-account-toggle]');
    if (!head) return;
    ev.preventDefault();
    toggleAccount(Number(head.dataset.accountToggle));
  });

  document.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Escape') return;
    if (!$('modal-root').hidden) {
      if (!state.bulkRunning) closeModal();
      return;
    }
    if (!$('settings-overlay').hidden) {
      revertSettingsDraft().finally(closeSettings);
      return;
    }
    if (!$('setup-overlay').hidden && !state.setupFirstRun) {
      hideSetup();
      return;
    }
    const moveMenus = document.querySelectorAll('details.move-menu[open]');
    if (moveMenus.length) {
      ev.preventDefault();
      for (const menu of moveMenus) menu.open = false;
      return;
    }
    if (state.selectMode && !state.bulkRunning) {
      exitSelectMode();
      return;
    }
    if (state.groupSelectMode && !state.bulkRunning) {
      exitGroupSelectMode();
      return;
    }
    if ($('search-form').contains(document.activeElement)) {
      ev.preventDefault();
      if (isSearching()) exitSearch();
      document.activeElement.blur();
      return;
    }
    if (isSearching()) exitSearch();
  });

  document.addEventListener('keydown', (ev) => {
    if (ev.ctrlKey || ev.metaKey || ev.altKey) return;
    if (ev.key !== '/' && ev.key !== 'w' && ev.key !== 'W' && ev.key !== 'v' && ev.key !== 'V') return;
    if (!$('modal-root').hidden || !$('settings-overlay').hidden || !$('setup-overlay').hidden || !$('auth-overlay').hidden || $('app').hidden) return;
    const el = document.activeElement;
    if (el && (el.isContentEditable || el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT')) return;
    if (ev.key === 'v' || ev.key === 'V') {
      const card = el && el.closest ? el.closest('#reader-view .thread-msg') : null;
      const btn = (card && card.querySelector('.btn-reader-wide'))
        || [...document.querySelectorAll('#reader-view .btn-reader-wide')].pop();
      if (!btn) return;
      ev.preventDefault();
      btn.click();
      return;
    }
    ev.preventDefault();
    if (ev.key === '/') $('search-input').focus();
    else openNewCompose();
  });

  document.addEventListener('keydown', (ev) => {
    if ((ev.key !== 'ArrowUp' && ev.key !== 'ArrowDown') || ev.altKey || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
    if (!state.sel) return;
    if (!$('setup-overlay').hidden || !$('settings-overlay').hidden || !$('auth-overlay').hidden || !$('modal-root').hidden) return;
    const el = document.activeElement;
    if (el && (el.isContentEditable || el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT')) return;
    ev.preventDefault();
    if (el && el.closest && el.closest('#reader-view .gmsg-list')) {
      moveGroupMsgFocus(ev.key === 'ArrowDown' ? 1 : -1);
      return;
    }
    moveSelection(ev.key === 'ArrowDown' ? 1 : -1);
  });

  // Left/Right hop between the sender-group column and the open group's
  // message list on the right.
  document.addEventListener('keydown', (ev) => {
    if (ev.key !== 'ArrowLeft' && ev.key !== 'ArrowRight') return;
    if (ev.altKey || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
    if (!state.currentGroup || state.currentThread) return;
    if (!$('setup-overlay').hidden || !$('settings-overlay').hidden || !$('auth-overlay').hidden || !$('modal-root').hidden || $('app').hidden) return;
    const el = document.activeElement;
    if (el && (el.isContentEditable || el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT')) return;
    if (ev.key === 'ArrowLeft') {
      if (!el || !el.closest || !el.closest('#reader-view .gmsg-list')) return;
      ev.preventDefault();
      const row = document.querySelector(`.group-row[data-gkey="${CSS.escape(state.currentGroup)}"]`);
      if (row) {
        row.focus();
        row.scrollIntoView({ block: 'nearest' });
      }
      return;
    }
    ev.preventDefault();
    focusOpenGroupMsg();
  });

  document.addEventListener('keydown', async (ev) => {
    if (ev.key !== 'Enter' && ev.key !== ' ') return;
    if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
    if (!$('setup-overlay').hidden || !$('settings-overlay').hidden || !$('auth-overlay').hidden || !$('modal-root').hidden) return;
    const el = document.activeElement;
    if (!el || !el.classList || !el.classList.contains('gmsg')) return;
    ev.preventDefault();
    const id = Number(el.dataset.gmid);
    if (state.groupSelectMode) toggleGroupMsgSelected(id);
    else await toggleGroupMsg(id);
    document.querySelector(`#reader-view .gmsg[data-gmid="${id}"]`)?.focus();
  });

  document.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Delete' || ev.repeat || ev.altKey || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
    if (!state.sel) return;
    if (!$('setup-overlay').hidden || !$('settings-overlay').hidden || !$('auth-overlay').hidden || !$('modal-root').hidden || $('app').hidden) return;
    const el = document.activeElement;
    if (el && (el.isContentEditable || el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT')) return;
    if (state.selectMode) {
      if (state.selected.size) {
        ev.preventDefault();
        requestBulkDelete(false);
      }
      return;
    }
    if (state.groupSelectMode) {
      if (state.selected.size) {
        ev.preventDefault();
        requestBulkDelete(false);
      }
      return;
    }
    const target = state.current || (state.currentGroup ? state.openMsg : null);
    if (!target) return;
    ev.preventDefault();
    requestDelete(target.id);
  });

  $('message-list').addEventListener('click', (ev) => {
    if (state.selectMode) {
      const groupCheck = ev.target.closest('.group-row .msg-check');
      if (groupCheck) {
        toggleGroupSelected(groupCheck.closest('.group-row').dataset.gkey);
        return;
      }
      const row = ev.target.closest('.msg');
      if (row) {
        toggleSelected(Number(row.dataset.id));
        return;
      }
      // Group rows without a checkbox click keep their normal open behavior.
    }
    const star = ev.target.closest('[data-star]');
    if (star) {
      ev.stopPropagation();
      toggleStar(Number(star.dataset.star));
      return;
    }
    const del = ev.target.closest('[data-del]');
    if (del) {
      ev.stopPropagation();
      requestDelete(Number(del.dataset.del));
      return;
    }
    const thread = ev.target.closest('[data-tkey]');
    if (thread) {
      openThread(thread.dataset.tkey);
      return;
    }
    const group = ev.target.closest('[data-gkey]');
    if (group) {
      openGroup(group.dataset.gkey);
      return;
    }
    const row = ev.target.closest('.msg');
    if (row) openMessage(Number(row.dataset.id));
  });

  $('message-list').addEventListener('keydown', (ev) => {
    if (ev.key !== 'Enter' && ev.key !== ' ') return;
    if (ev.target.closest('button')) return;
    if (state.selectMode) {
      const grow = ev.target.closest('.group-row');
      if (grow) {
        ev.preventDefault();
        toggleGroupSelected(grow.dataset.gkey);
        return;
      }
      const row = ev.target.closest('.msg');
      if (row) {
        ev.preventDefault();
        toggleSelected(Number(row.dataset.id));
      }
      return;
    }
    const group = ev.target.closest('[data-gkey]');
    if (group) {
      ev.preventDefault();
      openGroup(group.dataset.gkey);
      return;
    }
    const thread = ev.target.closest('[data-tkey]');
    if (thread) {
      ev.preventDefault();
      openThread(thread.dataset.tkey);
      return;
    }
    const row = ev.target.closest('.msg');
    if (row) {
      ev.preventDefault();
      openMessage(Number(row.dataset.id));
    }
  });

  $('setup-form').addEventListener('submit', submitSetup);
  $('setup-cancel').addEventListener('click', () => hideSetup());
  $('auth-form').addEventListener('submit', submitAuth);
  $('btn-compose').querySelector('.btn-icon').innerHTML = icon('pen', 15);
  $('btn-compose-mobile').innerHTML = icon('pen', 17);
  $('btn-select').innerHTML = icon('select', 17);
  $('btn-sync').innerHTML = icon('refresh', 17);
  $('btn-menu').innerHTML = icon('menu', 17);
  $('reader-empty').querySelector('.empty-art').innerHTML = icon('mail', 40);

  $('btn-toggle-password').addEventListener('click', () => {
    const input = $('setup-password');
    input.type = input.type === 'password' ? 'text' : 'password';
    renderPwToggle();
  });
  renderPwToggle();

  document.addEventListener('blur', (ev) => {
    const el = ev.target;
    if (!el || el.tagName !== 'INPUT' || !TRIM_INPUT_TYPES.has(el.type)) return;
    const trimmed = trimInput(el.value);
    if (trimmed !== el.value) el.value = trimmed;
  }, true);

  let detectTimer = null;
  $('setup-provider').addEventListener('change', () => {
    clearTimeout(detectTimer);
    renderProvider();
  });
  $('setup-email').addEventListener('input', () => {
    if ($('setup-provider').value !== 'imap') return;
    clearTimeout(detectTimer);
    const value = trimInput($('setup-email').value);
    if (!value.includes('@')) return;
    detectTimer = setTimeout(() => {
      maybeOpenWebmail(value);
      if (value !== state.detectedFor) runDetect(value);
    }, 500);
  });
  $('setup-email').addEventListener('blur', () => {
    if ($('setup-provider').value !== 'imap') return;
    const value = trimInput($('setup-email').value);
    if (!value.includes('@')) return;
    maybeOpenWebmail(value);
    if (value !== state.detectedFor) runDetect(value);
  });
  for (const id of ['setup-imap-host', 'setup-imap-port', 'setup-imap-sec', 'setup-smtp-host', 'setup-smtp-port', 'setup-smtp-sec']) {
    $(id).addEventListener('input', () => { $(id).dataset.auto = '0'; });
  }
}

boot();